package pr

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Service implementa el ciclo de vida de PRs, diff, citas, checks, revisiones HITL,
// sincronización con conflictos y fusión CAS con 4 Merge Gates.
type Service struct {
	pool        *pgxpool.Pool
	signer      ed25519.PrivateKey
	serverKeyID string
	clock       func() time.Time
	outbox      outbox.Enqueuer
}

// NewService crea una instancia de Service validando la clave de firma Ed25519 del servidor.
func NewService(pool *pgxpool.Pool, signer ed25519.PrivateKey, opts ServiceOptions) (*Service, error) {
	if pool == nil {
		return nil, errors.New("pr: pool PostgreSQL nulo")
	}
	if len(signer) != ed25519.PrivateKeySize {
		return nil, errors.New("pr: clave privada Ed25519 del servidor inválida")
	}
	pub, ok := signer.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("pr: no se pudo derivar la clave pública del servidor")
	}
	serverKeyID, err := dag.KeyID(pub)
	if err != nil {
		return nil, fmt.Errorf("pr: error al derivar key_id del servidor: %w", err)
	}
	clock := opts.Clock
	if clock == nil {
		clock = time.Now
	}
	return &Service{
		pool:        pool,
		signer:      signer,
		serverKeyID: serverKeyID,
		clock:       clock,
		outbox:      opts.Outbox,
	}, nil
}

func (s *Service) requiredCheckTypes() []string {
	if s.outbox != nil {
		return []string{CheckDanglingRefs, CheckTermRules, CheckRAGContradictions}
	}
	return []string{CheckDanglingRefs, CheckTermRules}
}

func (s *Service) nowUTC() time.Time {
	return s.clock().UTC().Truncate(time.Microsecond)
}

func validatePRTitleDesc(rawTitle, rawDesc string) (title, desc string, err error) {
	title = strings.TrimSpace(rawTitle)
	if title == "" || len([]rune(title)) > maxTitleRunes {
		return "", "", errValidation("el título del PR debe tener entre 1 y 200 caracteres")
	}
	desc = strings.TrimSpace(rawDesc)
	if len([]rune(desc)) > maxDescRunes {
		return "", "", errValidation("la descripción del PR excede los 4000 caracteres")
	}
	return title, desc, nil
}

// Create abre una propuesta de cambio rama -> main, calcula checks determinísticos iniciales
// fuera de TX y audita pr.created (sin PII ni título/descripción en audit_logs).
func (s *Service) Create(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in CreatePRInput) (PRDetail, error) {
	sourceBranch := strings.TrimSpace(in.SourceBranch)
	if sourceBranch == "" {
		return PRDetail{}, errValidation("source_branch es obligatorio")
	}
	if sourceBranch == defaultBranchName {
		return PRDetail{}, errValidation("source_branch no puede ser la rama protegida main")
	}
	title, desc, err := validatePRTitleDesc(in.Title, in.Description)
	if err != nil {
		return PRDetail{}, err
	}

	// Lectura inicial de cabezas y grafo para validar divergencia fuera de TX.
	var (
		sourceHead string
		targetHead string
		graph      dag.MemoryCommitGraph
	)
	if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, err := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); err != nil {
			return postgres.MapError(err)
		}
		mainBr, err := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           defaultBranchName,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		srcBr, err := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           sourceBranch,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		targetHead = mainBr.HeadCommitHash
		sourceHead = srcBr.HeadCommitHash
		graph, _, err = loadCommitGraph(ctx, q, orgCtx.OrganizationID, repoID)
		return err
	}); err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return PRDetail{}, errNotFound("repositorio o rama no encontrados")
		}
		return PRDetail{}, err
	}

	if sourceHead == targetHead {
		return PRDetail{}, errValidation("la rama origen no contiene cambios respecto a main")
	}
	lcaHash, lcaErr := dag.FindLCA(graph, sourceHead, targetHead)
	if lcaErr != nil {
		return PRDetail{}, mapDomainError(lcaErr)
	}
	if lcaHash == sourceHead {
		return PRDetail{}, errValidation("la rama origen ya está contenida en main")
	}

	// Cómputo de 3-way merge y checks determinísticos iniciales fuera de TX.
	lcaSnap, srcSnap, tgtSnap, err := s.loadThreeSnapshots(ctx, orgCtx.OrganizationID, repoID, lcaHash, sourceHead, targetHead)
	if err != nil {
		return PRDetail{}, err
	}
	mergeRes, mergeErr := dag.ThreeWayMergeTrees(
		lcaSnap.docs, srcSnap.docs, tgtSnap.docs,
		lcaSnap.rules, srcSnap.rules, tgtSnap.rules,
		lcaSnap.rulesYAML, srcSnap.rulesYAML, tgtSnap.rulesYAML,
	)
	var (
		initialChecks  []computedCheck
		shouldEnqueue  bool
	)
	includeRAG := s.outbox != nil
	switch {
	case mergeErr != nil:
		initialChecks = pendingChecks("verificación pendiente por error en merge 3-way", includeRAG)
	case mergeRes.HasConflicts():
		initialChecks = pendingChecks("verificación pendiente por conflictos de fusión", includeRAG)
	default:
		initialChecks = computeDeterministicChecks(mergeRes)
		if includeRAG {
			initialChecks = append(initialChecks, makeComputedCheck(CheckRAGContradictions, CheckStatusPending, nil, "análisis RAG en cola"))
			shouldEnqueue = true
		}
	}

	now := s.nowUTC()
	prID := newUUIDv7()
	var (
		createdRow    db.PullRequest
		createdChecks []CheckSummary
		shouldNotify  bool
	)
	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, err := q.LockRepositoryForUpdate(ctx, db.LockRepositoryForUpdateParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); err != nil {
			return postgres.MapError(err)
		}
		srcBr, err := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           sourceBranch,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		if srcBr.HeadCommitHash != sourceHead {
			return errNonFastForward("el head de la rama origen cambió concurrentemente")
		}
		nextNum, err := q.GetNextPRNumber(ctx, db.GetNextPRNumberParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
		})
		if err != nil {
			return err
		}
		createdRow, err = q.InsertPullRequest(ctx, db.InsertPullRequestParams{
			ID:             prID,
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			PrNumber:       nextNum,
			Title:          title,
			Description:    desc,
			SourceBranch:   sourceBranch,
			BaseCommitHash: lcaHash,
			HeadCommitHash: sourceHead,
			CreatedBy:      orgCtx.Principal.UserID,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		if err != nil {
			if isUniqueViolation(err) {
				return errConflict("ya existe un PR abierto para esta rama origen")
			}
			return err
		}
		createdChecks, err = upsertChecks(ctx, q, orgCtx.OrganizationID, repoID, prID, sourceHead, targetHead, initialChecks, now)
		if err != nil {
			return err
		}
		if shouldEnqueue {
			payload, err := marshalRAGPayload(repoID, prID, sourceHead, targetHead)
			if err != nil {
				return err
			}
			enqRes, err := s.outbox.EnqueueTx(ctx, q, outbox.EnqueueRequest{
				OrganizationID: orgCtx.OrganizationID,
				JobType:        outbox.JobTypePRCheckRAG,
				DedupeKey:      RAGCheckDedupeKey(prID, sourceHead, targetHead),
				PayloadJSON:    payload,
			}, now)
			if err != nil {
				return err
			}
			shouldNotify = enqRes.Enqueued
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		_, err = postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionPRCreated,
			ResourceType: "pull_request",
			ResourceID:   prID.String(),
			Metadata: map[string]any{
				"repo_id":          repoID.String(),
				"pr_id":            prID.String(),
				"pr_number":        createdRow.PrNumber,
				"source_branch":    sourceBranch,
				"head_commit_hash": sourceHead,
				"base_commit_hash": lcaHash,
			},
		})
		return err
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return PRDetail{}, errNotFound("repositorio no encontrado")
		}
		return PRDetail{}, err
	}
	if shouldNotify {
		s.outbox.Notify()
	}

	return PRDetail{
		PRSummary: mapPRSummary(createdRow, sourceHead, targetHead, false),
		Citations: []CitationSummary{},
		Reviews:   []ReviewSummary{},
		Checks:    createdChecks,
	}, nil
}

// List devuelve los PRs del repositorio filtrables por estado en modo estrictamente solo lectura.
func (s *Service) List(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, filter ListPRsFilter) ([]PRSummary, error) {
	status := strings.TrimSpace(filter.Status)
	if status == "" {
		status = "all"
	}
	switch status {
	case "all", StatusOpen, StatusMerged, StatusClosed:
	default:
		return nil, errValidation("filtro status inválido; use open, merged, closed o all")
	}
	limit := filter.Limit
	if limit == 0 {
		limit = defaultListLimit
	}
	if limit < 1 || limit > maxListLimit {
		return nil, errValidation("limit debe estar entre 1 y 100")
	}

	var items []PRSummary
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, err := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); err != nil {
			return postgres.MapError(err)
		}
		var (
			rows []db.PullRequest
			err  error
		)
		if status == "all" {
			rows, err = q.ListPullRequestsByRepo(ctx, db.ListPullRequestsByRepoParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				Limit:          int32(limit), // #nosec G115 -- acotado a [1, 100]
			})
		} else {
			rows, err = q.ListPullRequestsByRepoAndStatus(ctx, db.ListPullRequestsByRepoAndStatusParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				Status:         status,
				Limit:          int32(limit), // #nosec G115 -- acotado a [1, 100]
			})
		}
		if err != nil {
			return err
		}

		branches, err := q.ListBranchesByRepo(ctx, db.ListBranchesByRepoParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
		})
		if err != nil {
			return err
		}
		branchHeads := make(map[string]string, len(branches))
		for _, b := range branches {
			branchHeads[b.Name] = b.HeadCommitHash
		}

		items = make([]PRSummary, 0, len(rows))
		for _, r := range rows {
			if r.Status == StatusOpen {
				liveSrc, ok := branchHeads[r.SourceBranch]
				items = append(items, mapPRSummary(r, liveSrc, branchHeads[defaultBranchName], !ok))
			} else {
				items = append(items, mapPRSummary(r, r.HeadCommitHash, r.BaseCommitHash, false))
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return nil, errNotFound("repositorio no encontrado")
		}
		return nil, err
	}
	return items, nil
}

// Get devuelve el detalle completo de un PR en modo estrictamente solo lectura (0 escrituras en BD).
func (s *Service) Get(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (PRDetail, error) {
	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, true)
	if err != nil {
		return PRDetail{}, err
	}

	cits := make([]CitationSummary, 0, len(st.citations))
	for _, c := range st.citations {
		cits = append(cits, mapCitationSummary(c))
	}
	revs := make([]ReviewSummary, 0, len(st.reviews))
	for _, r := range st.reviews {
		revs = append(revs, mapReviewSummary(r, st.reviewerRoles))
	}
	snap := buildChecksSnapshot(prID, st.sourceHead, st.targetHead, st.checks, s.requiredCheckTypes())

	var gates *MergeGatesReport
	if st.prRow.Status == StatusOpen {
		rep, _, _, _, gErr := s.evaluateFromLoaded(ctx, orgCtx.OrganizationID, repoID, st)
		if gErr != nil {
			return PRDetail{}, gErr
		}
		gates = &rep
	}

	return PRDetail{
		PRSummary: mapPRSummary(st.prRow, st.sourceHead, st.targetHead, st.sourceBranchMissing),
		Citations: cits,
		Reviews:   revs,
		Checks:    snap.Checks,
		Gates:     gates,
	}, nil
}

// Update modifica title/description (pr:draft) o cierra un PR abierto (pr:draft o pr:review).
func (s *Service) Update(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID, in UpdatePRInput) (PRSummary, error) {
	if in.Title == nil && in.Description == nil && in.Status == nil {
		return PRSummary{}, errValidation("debe proporcionar al menos un campo para actualizar")
	}

	isClosing := false
	if in.Status != nil {
		stVal := strings.TrimSpace(*in.Status)
		switch stVal {
		case StatusClosed:
			isClosing = true
		case StatusMerged:
			return PRSummary{}, errValidation("no está permitido fusionar un PR vía PATCH; use POST .../merge")
		case StatusOpen:
			return PRSummary{}, errValidation("no se admite reabrir un PR vía PATCH")
		default:
			return PRSummary{}, errValidation("estado de PR inválido")
		}
	}

	// Validación de scopes efectivos: editar metadata exige pr:draft; cerrar admite pr:draft o pr:review.
	if (in.Title != nil || in.Description != nil) && !hasScope(orgCtx, governance.ScopePRDraft) {
		return PRSummary{}, errForbidden("se requiere scope pr:draft para editar el título o descripción del PR")
	}
	if isClosing && !hasScope(orgCtx, governance.ScopePRDraft) && !hasScope(orgCtx, governance.ScopePRReview) {
		return PRSummary{}, errForbidden("se requiere scope pr:draft o pr:review para cerrar el PR")
	}

	now := s.nowUTC()
	var (
		updated       db.PullRequest
		liveSource    string
		liveTarget    string
		branchMissing bool
	)

	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		existing, err := q.GetPullRequestByOrgRepoAndIDForUpdate(ctx, db.GetPullRequestByOrgRepoAndIDForUpdateParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             prID,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		if existing.Status != StatusOpen {
			return errConflict("no se pueden modificar propuestas de cambio cerradas o fusionadas")
		}

		title := existing.Title
		if in.Title != nil {
			title = strings.TrimSpace(*in.Title)
		}
		desc := existing.Description
		if in.Description != nil {
			desc = strings.TrimSpace(*in.Description)
		}
		if title, desc, err = validatePRTitleDesc(title, desc); err != nil {
			return err
		}

		mainBr, err := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           defaultBranchName,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		liveTarget = mainBr.HeadCommitHash

		srcBr, err := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           existing.SourceBranch,
		})
		if err != nil {
			if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
				branchMissing = true
				liveSource = existing.HeadCommitHash
			} else {
				return err
			}
		} else {
			liveSource = srcBr.HeadCommitHash
		}

		action := auditActionPRUpdated
		if isClosing {
			action = auditActionPRClosed
			closedBy := orgCtx.Principal.UserID
			updated, err = q.ClosePullRequest(ctx, db.ClosePullRequestParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				ID:             prID,
				Title:          title,
				Description:    desc,
				BaseCommitHash: existing.BaseCommitHash,
				HeadCommitHash: liveSource,
				ClosedBy:       &closedBy,
				ClosedAt:       pgtype.Timestamptz{Time: now, Valid: true},
			})
		} else {
			updated, err = q.UpdatePullRequestMetadata(ctx, db.UpdatePullRequestMetadataParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				ID:             prID,
				Title:          title,
				Description:    desc,
				UpdatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
			})
		}
		if err != nil {
			return err
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		_, err = postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       action,
			ResourceType: "pull_request",
			ResourceID:   prID.String(),
			Metadata: map[string]any{
				"repo_id":   repoID.String(),
				"pr_id":     prID.String(),
				"pr_number": updated.PrNumber,
				"status":    updated.Status,
			},
		})
		return err
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return PRSummary{}, errNotFound("propuesta de cambio no encontrada")
		}
		return PRSummary{}, err
	}

	return mapPRSummary(updated, liveSource, liveTarget, branchMissing), nil
}

// GetDiff devuelve el diff estructural y conflictos potenciales en modo estrictamente solo lectura.
func (s *Service) GetDiff(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (PRDiffReport, error) {
	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, true)
	if err != nil {
		return PRDiffReport{}, err
	}
	if st.sourceBranchMissing {
		return PRDiffReport{}, errConflict("la rama origen fue eliminada; cierre este PR antes de continuar")
	}

	lcaHash, err := dag.FindLCA(st.graph, st.sourceHead, st.targetHead)
	if err != nil {
		return PRDiffReport{}, mapDomainError(err)
	}
	lcaSnap, srcSnap, tgtSnap, err := s.loadThreeSnapshots(ctx, orgCtx.OrganizationID, repoID, lcaHash, st.sourceHead, st.targetHead)
	if err != nil {
		return PRDiffReport{}, err
	}

	mergeRes, err := dag.ThreeWayMergeTrees(
		lcaSnap.docs, srcSnap.docs, tgtSnap.docs,
		lcaSnap.rules, srcSnap.rules, tgtSnap.rules,
		lcaSnap.rulesYAML, srcSnap.rulesYAML, tgtSnap.rulesYAML,
	)
	if err != nil {
		return PRDiffReport{}, mapDomainError(err)
	}

	var (
		comparisonBase string
		diff           dag.RepoDiff
		conflicts      = mergeRes.Conflicts
	)
	if conflicts == nil {
		conflicts = []dag.TreeConflict{}
	}
	if mergeRes.HasConflicts() {
		comparisonBase = "lca_vs_source"
		diff, err = dag.DiffTrees(lcaSnap.docs, srcSnap.docs, lcaSnap.rules, srcSnap.rules)
	} else {
		comparisonBase = "target_vs_merged"
		diff, err = dag.DiffTrees(tgtSnap.docs, mergeRes.Documents, tgtSnap.rules, mergeRes.Rules)
	}
	if err != nil {
		return PRDiffReport{}, mapDomainError(err)
	}

	added, removed, modified := mapRepoDiffToDetails(diff)
	substantive := governance.ExtractSubstantiveChanges(diff)
	if substantive == nil {
		substantive = []governance.SubstantiveChange{}
	}

	return PRDiffReport{
		PRID:               prID,
		ComparisonBase:     comparisonBase,
		LCACommitHash:      lcaHash,
		SourceHeadHash:     st.sourceHead,
		TargetHeadHash:     st.targetHead,
		HasConflicts:       mergeRes.HasConflicts(),
		Conflicts:          conflicts,
		AddedDocs:          added,
		RemovedDocs:        removed,
		ModifiedDocs:       modified,
		RulesChanged:       diff.RulesChanged,
		SubstantiveChanges: substantive,
	}, nil
}

// AddCitation añade una cita verificable vinculada a una evidencia del mismo (org_id, repo_id).
func (s *Service) AddCitation(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID, in AddCitationInput) (CitationSummary, error) {
	targetKey := strings.TrimSpace(in.TargetKey)
	if err := governance.ValidateTargetKey(targetKey); err != nil {
		return CitationSummary{}, errValidation(err.Error())
	}
	if in.EvidenceID == uuid.Nil {
		return CitationSummary{}, errValidation("evidence_id es obligatorio")
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > maxNoteRunes {
		return CitationSummary{}, errValidation("la nota de la cita excede los 500 caracteres")
	}

	now := s.nowUTC()
	citID := newUUIDv7()
	var out CitationSummary

	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		prRow, err := q.GetPullRequestByOrgRepoAndIDForUpdate(ctx, db.GetPullRequestByOrgRepoAndIDForUpdateParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             prID,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		if prRow.Status != StatusOpen {
			return errConflict("no se pueden añadir citas a un PR cerrado o fusionado")
		}
		evRow, err := q.GetEvidenceItemByOrgRepoAndID(ctx, db.GetEvidenceItemByOrgRepoAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             in.EvidenceID,
		})
		if err != nil {
			if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
				return errNotFound("evidencia no encontrada en este repositorio")
			}
			return err
		}

		ins, err := q.InsertPRCitation(ctx, db.InsertPRCitationParams{
			ID:             citID,
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			PrID:           prID,
			TargetKey:      targetKey,
			EvidenceID:     in.EvidenceID,
			Note:           note,
			CreatedBy:      orgCtx.Principal.UserID,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		if err != nil {
			if isUniqueViolation(err) {
				return errConflict("la cita duplicada ya existe para ese target_key y evidencia")
			}
			return err
		}

		out = CitationSummary{
			ID:             ins.ID,
			PRID:           ins.PrID,
			TargetKey:      ins.TargetKey,
			EvidenceID:     ins.EvidenceID,
			EvidenceKind:   evRow.Kind,
			EvidenceTitle:  evRow.Title,
			EvidenceSHA256: evRow.ContentSha256,
			Note:           ins.Note,
			CreatedBy:      ins.CreatedBy,
			CreatedAt:      ins.CreatedAt.Time.UTC(),
		}

		// Cero notas libres en audit_logs.metadata.
		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		_, err = postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionCitationAdded,
			ResourceType: "pr_citation",
			ResourceID:   citID.String(),
			Metadata: map[string]any{
				"repo_id":     repoID.String(),
				"pr_id":       prID.String(),
				"target_key":  targetKey,
				"evidence_id": in.EvidenceID.String(),
			},
		})
		return err
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return CitationSummary{}, errNotFound("propuesta de cambio no encontrada")
		}
		return CitationSummary{}, err
	}
	return out, nil
}

// ListCitations lista todas las citas de un PR en solo lectura.
func (s *Service) ListCitations(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) ([]CitationSummary, error) {
	items := []CitationSummary{}
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, err := q.GetPullRequestByOrgRepoAndID(ctx, db.GetPullRequestByOrgRepoAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             prID,
		}); err != nil {
			return postgres.MapError(err)
		}
		rows, err := q.ListPRCitationsWithEvidence(ctx, db.ListPRCitationsWithEvidenceParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			PrID:           prID,
		})
		if err != nil {
			return err
		}
		items = make([]CitationSummary, 0, len(rows))
		for _, r := range rows {
			items = append(items, mapCitationSummary(r))
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return nil, errNotFound("propuesta de cambio no encontrada")
		}
		return nil, err
	}
	return items, nil
}

// DeleteCitation elimina una cita solo si el PR sigue abierto y audita pr.citation_removed.
func (s *Service) DeleteCitation(ctx context.Context, orgCtx auth.OrgContext, repoID, prID, citationID uuid.UUID) error {
	now := s.nowUTC()
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		prRow, err := q.GetPullRequestByOrgRepoAndIDForUpdate(ctx, db.GetPullRequestByOrgRepoAndIDForUpdateParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             prID,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		if prRow.Status != StatusOpen {
			return errConflict("no se pueden eliminar citas de un PR cerrado o fusionado")
		}
		affected, err := q.DeletePRCitation(ctx, db.DeletePRCitationParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			PrID:           prID,
			ID:             citationID,
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			return errNotFound("cita no encontrada")
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		_, err = postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionCitationRemoved,
			ResourceType: "pr_citation",
			ResourceID:   citationID.String(),
			Metadata: map[string]any{
				"repo_id":     repoID.String(),
				"pr_id":       prID.String(),
				"citation_id": citationID.String(),
			},
		})
		return err
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return errNotFound("propuesta de cambio o cita no encontradas")
		}
		return err
	}
	return nil
}

// ListChecks devuelve el estado de checks para el par vigente en modo estrictamente solo lectura.
func (s *Service) ListChecks(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (PRChecksSnapshot, error) {
	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, false)
	if err != nil {
		return PRChecksSnapshot{}, err
	}
	return buildChecksSnapshot(prID, st.sourceHead, st.targetHead, st.checks, s.requiredCheckTypes()), nil
}

// RetryChecks recomputa y persiste los checks determinísticos para el par vigente (head, target).
func (s *Service) RetryChecks(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (RetryChecksResult, error) {
	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, true)
	if err != nil {
		return RetryChecksResult{}, err
	}
	if st.prRow.Status != StatusOpen {
		return RetryChecksResult{}, errConflict("no se pueden re-ejecutar checks en un PR cerrado o fusionado")
	}
	if st.sourceBranchMissing {
		return RetryChecksResult{}, errConflict("la rama origen fue eliminada; cierre este PR antes de continuar")
	}

	lcaHash, lcaErr := dag.FindLCA(st.graph, st.sourceHead, st.targetHead)
	if lcaErr != nil {
		return RetryChecksResult{}, mapDomainError(lcaErr)
	}
	lcaSnap, srcSnap, tgtSnap, err := s.loadThreeSnapshots(ctx, orgCtx.OrganizationID, repoID, lcaHash, st.sourceHead, st.targetHead)
	if err != nil {
		return RetryChecksResult{}, err
	}

	mergeRes, mergeErr := dag.ThreeWayMergeTrees(
		lcaSnap.docs, srcSnap.docs, tgtSnap.docs,
		lcaSnap.rules, srcSnap.rules, tgtSnap.rules,
		lcaSnap.rulesYAML, srcSnap.rulesYAML, tgtSnap.rulesYAML,
	)

	var (
		checks       []computedCheck
		hasConflicts bool
	)
	includeRAG := s.outbox != nil
	switch {
	case mergeErr != nil:
		return RetryChecksResult{}, mapDomainError(mergeErr)
	case mergeRes.HasConflicts():
		hasConflicts = true
		checks = pendingChecks("verificación pendiente por conflictos de fusión", includeRAG)
	default:
		checks = computeDeterministicChecks(mergeRes)
	}

	now := s.nowUTC()
	var (
		persisted    []db.PrCheck
		shouldNotify bool
	)
	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		toUpsert := checks
		if includeRAG && !hasConflicts {
			payload, err := marshalRAGPayload(repoID, prID, st.sourceHead, st.targetHead)
			if err != nil {
				return err
			}
			reqRes, err := s.outbox.RequeueTx(ctx, q, outbox.EnqueueRequest{
				OrganizationID: orgCtx.OrganizationID,
				JobType:        outbox.JobTypePRCheckRAG,
				DedupeKey:      RAGCheckDedupeKey(prID, st.sourceHead, st.targetHead),
				PayloadJSON:    payload,
			}, now)
			if err != nil {
				return err
			}
			if !reqRes.AlreadyRunning {
				toUpsert = append(append([]computedCheck(nil), checks...), makeComputedCheck(CheckRAGContradictions, CheckStatusPending, nil, "análisis RAG en cola"))
				shouldNotify = reqRes.Enqueued
			}
		}
		if _, err := upsertChecks(ctx, q, orgCtx.OrganizationID, repoID, prID, st.sourceHead, st.targetHead, toUpsert, now); err != nil {
			return err
		}
		persisted, err = q.ListPRChecksByPair(ctx, db.ListPRChecksByPairParams{
			OrganizationID:   orgCtx.OrganizationID,
			RepoID:           repoID,
			PrID:             prID,
			HeadCommitHash:   st.sourceHead,
			TargetCommitHash: st.targetHead,
		})
		if err != nil {
			return err
		}
		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		_, err = postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionChecksRetried,
			ResourceType: "pull_request",
			ResourceID:   prID.String(),
			Metadata: map[string]any{
				"repo_id":            repoID.String(),
				"pr_id":              prID.String(),
				"head_commit_hash":   st.sourceHead,
				"target_commit_hash": st.targetHead,
				"has_conflicts":      hasConflicts,
			},
		})
		return err
	})
	if err != nil {
		return RetryChecksResult{}, err
	}
	if shouldNotify {
		s.outbox.Notify()
	}

	return RetryChecksResult{
		PRChecksSnapshot:  buildChecksSnapshot(prID, st.sourceHead, st.targetHead, persisted, s.requiredCheckTypes()),
		HasMergeConflicts: hasConflicts,
	}, nil
}

// CreateReview registra una revisión HITL (approved o changes_requested) sobre el head vigente.
func (s *Service) CreateReview(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID, in CreateReviewInput) (ReviewSummary, error) {
	// Defensa en profundidad HITL.
	if err := s.enforceHumanSession(ctx, orgCtx, governance.ScopePRReview, "pull_request", prID.String(), "pr.review"); err != nil {
		return ReviewSummary{}, err
	}

	commitHash := strings.ToLower(strings.TrimSpace(in.CommitHash))
	if commitHash == "" {
		return ReviewSummary{}, errValidation("commit_hash es obligatorio")
	}
	decision := strings.TrimSpace(in.Decision)
	if decision != DecisionApproved && decision != DecisionChangesRequested {
		return ReviewSummary{}, errValidation("decision debe ser 'approved' o 'changes_requested'")
	}
	comment := strings.TrimSpace(in.Comment)
	if len([]rune(comment)) > maxCommentRunes {
		return ReviewSummary{}, errValidation("el comentario de la revisión excede los 2000 caracteres")
	}

	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, true)
	if err != nil {
		return ReviewSummary{}, err
	}
	if st.prRow.Status != StatusOpen {
		return ReviewSummary{}, errConflict("no se pueden registrar revisiones sobre un PR cerrado o fusionado")
	}
	if st.sourceBranchMissing {
		return ReviewSummary{}, errConflict("la rama origen fue eliminada; cierre este PR antes de continuar")
	}
	if commitHash != st.sourceHead {
		return ReviewSummary{}, errNonFastForward("commit_hash no coincide con el head vigente de la rama origen")
	}

	ineligible, err := governance.ResolveApproverEligibility(st.graph, st.sourceHead, st.targetHead, st.commitMeta)
	if err != nil {
		return ReviewSummary{}, mapDomainError(err)
	}
	if decision == DecisionApproved && ineligible[orgCtx.Principal.UserID.String()] {
		return ReviewSummary{}, errForbidden("un autor de cambios sustantivos del PR no puede aprobar su propia propuesta")
	}

	now := s.nowUTC()
	revID := newUUIDv7()
	var created db.PrReview
	var liveRole governance.Role

	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		// Bloquear la fila del PR primero (mismo orden que Merge para evitar deadlocks).
		lockedPR, err := q.GetPullRequestByOrgRepoAndIDForUpdate(ctx, db.GetPullRequestByOrgRepoAndIDForUpdateParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             prID,
		})
		if err != nil {
			if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
				return errNotFound("propuesta de cambio no encontrada")
			}
			return err
		}
		if lockedPR.Status != StatusOpen {
			return errConflict("no se pueden registrar revisiones sobre un PR cerrado o fusionado")
		}

		// Re-verificar rol vivo dentro de TX.
		m, err := q.GetMembership(ctx, db.GetMembershipParams{
			OrganizationID: orgCtx.OrganizationID,
			UserID:         orgCtx.Principal.UserID,
		})
		if err != nil {
			if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
				return errNotFound("organización no encontrada")
			}
			return err
		}
		liveRole, err = governance.ParseRole(m.Role)
		if err != nil {
			return err
		}
		if err := governance.Authorize(governance.AccessRequest{
			LiveRole:            liveRole,
			Method:              governance.AuthMethodSession,
			RequiredScope:       governance.ScopePRReview,
			RequireHumanSession: true,
		}); err != nil {
			return mapDomainError(err)
		}

		// Re-verificar que el head de la rama origen no cambió concurrentemente.
		srcBr, err := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           st.prRow.SourceBranch,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		if srcBr.HeadCommitHash != commitHash {
			return errNonFastForward("el head de la rama origen cambió concurrentemente")
		}

		created, err = q.InsertPRReview(ctx, db.InsertPRReviewParams{
			ID:             revID,
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			PrID:           prID,
			CommitHash:     commitHash,
			ReviewerID:     orgCtx.Principal.UserID,
			Decision:       decision,
			Comment:        comment,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		if err != nil {
			return err
		}

		// Cero comentarios libres en audit_logs.metadata.
		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		_, err = postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionPRReviewed,
			ResourceType: "pr_review",
			ResourceID:   revID.String(),
			Metadata: map[string]any{
				"repo_id":     repoID.String(),
				"pr_id":       prID.String(),
				"commit_hash": commitHash,
				"decision":    decision,
			},
		})
		return err
	})
	if err != nil {
		return ReviewSummary{}, err
	}

	return ReviewSummary{
		ID:               created.ID,
		PRID:             created.PrID,
		CommitHash:       created.CommitHash,
		ReviewerID:       created.ReviewerID,
		ReviewerLiveRole: string(liveRole),
		Decision:         created.Decision,
		Comment:          created.Comment,
		CreatedAt:        created.CreatedAt.Time.UTC(),
	}, nil
}

// ListReviews devuelve las revisiones HITL de un PR en modo estrictamente solo lectura.
func (s *Service) ListReviews(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) ([]ReviewSummary, error) {
	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, false)
	if err != nil {
		return nil, err
	}
	items := make([]ReviewSummary, 0, len(st.reviews))
	for _, r := range st.reviews {
		items = append(items, mapReviewSummary(r, st.reviewerRoles))
	}
	return items, nil
}

// EvaluateGates evalúa las 4 Compuertas de Fusión en modo estrictamente solo lectura (0 escrituras en BD).
func (s *Service) EvaluateGates(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (MergeGatesReport, error) {
	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, true)
	if err != nil {
		return MergeGatesReport{}, err
	}
	rep, _, _, _, err := s.evaluateFromLoaded(ctx, orgCtx.OrganizationID, repoID, st)
	if err != nil {
		return MergeGatesReport{}, err
	}
	return rep, nil
}
