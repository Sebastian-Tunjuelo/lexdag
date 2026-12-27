package pr

import (
	"context"
	"encoding/json"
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
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const prInstrumentationName = "github.com/Sebastian-Tunjuelo/lexdag/internal/pr"

func recordPRMergeOutcome(ctx context.Context, outcome string) {
	if c, err := otel.GetMeterProvider().Meter(prInstrumentationName).Int64Counter("lexdag_pr_merges_total"); err == nil {
		c.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome)))
	}
}

func classifyPRMergeErr(err error) string {
	var prErr *Error
	if errors.As(err, &prErr) {
		switch prErr.Code {
		case "MERGE_GATE_BLOCKED":
			return "gate_blocked"
		case "MERGE_CONFLICT":
			return "conflict"
		case "NON_FAST_FORWARD":
			return "non_fast_forward"
		}
	}
	return ""
}

// Sync sincroniza la rama origen de un PR abierto con main mediante 3-way merge fuera de TX.
// Si genera 0 conflictos emite un commit puro del servidor (is_pure_sync=true) con CAS.
// Si detecta conflictos devuelve 409 MERGE_CONFLICT con (base, ours, theirs) sin modificar la rama.
func (s *Service) Sync(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID) (SyncResult, error) {
	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, true)
	if err != nil {
		return SyncResult{}, err
	}
	if st.prRow.Status != StatusOpen {
		return SyncResult{}, errConflict("no se puede sincronizar un PR cerrado o fusionado")
	}
	if st.sourceBranchMissing {
		return SyncResult{}, errConflict("la rama origen fue eliminada; cierre este PR antes de continuar")
	}

	lcaHash, err := dag.FindLCA(st.graph, st.sourceHead, st.targetHead)
	if err != nil {
		return SyncResult{}, mapDomainError(err)
	}

	// Idempotente: main ya es ancestro de source_head.
	if lcaHash == st.targetHead {
		return SyncResult{
			PRID:           prID,
			Synced:         false,
			Status:         "already_up_to_date",
			IsPureSync:     false,
			CommitHash:     st.sourceHead,
			TargetHeadHash: st.targetHead,
			LCACommitHash:  lcaHash,
		}, nil
	}

	lcaSnap, srcSnap, tgtSnap, err := s.loadThreeSnapshots(ctx, orgCtx.OrganizationID, repoID, lcaHash, st.sourceHead, st.targetHead)
	if err != nil {
		return SyncResult{}, err
	}

	mergeRes, err := dag.ThreeWayMergeTrees(
		lcaSnap.docs, srcSnap.docs, tgtSnap.docs,
		lcaSnap.rules, srcSnap.rules, tgtSnap.rules,
		lcaSnap.rulesYAML, srcSnap.rulesYAML, tgtSnap.rulesYAML,
	)
	if err != nil {
		return SyncResult{}, mapDomainError(err)
	}
	if mergeRes.HasConflicts() {
		return SyncResult{}, errMergeConflict(
			fmt.Sprintf("se detectaron %d conflicto(s) al sincronizar con main", len(mergeRes.Conflicts)),
			mergeRes.Conflicts,
		)
	}

	preparedDocs, _, err := serializePreparedDocs(mergeRes)
	if err != nil {
		return SyncResult{}, err
	}
	checks := computeDeterministicChecks(mergeRes)
	if s.outbox != nil {
		checks = append(checks, makeComputedCheck(CheckRAGContradictions, CheckStatusPending, nil, "análisis RAG en cola"))
	}

	now := s.nowUTC()
	authoredAt := now.Format(time.RFC3339Nano)
	syncMsg := fmt.Sprintf("Sincronización automática de %s con main (PR #%d)", st.prRow.SourceBranch, st.prRow.PrNumber)
	signedSync, err := dag.SignCommit(dag.CommitPayload{
		Version:             dag.HashVersionV1,
		RepoTreeHash:        mergeRes.RepoTreeHash,
		ParentHashes:        []string{st.sourceHead, st.targetHead},
		AuthorID:            orgCtx.Principal.UserID.String(),
		TimestampRFC3339UTC: authoredAt,
		Message:             syncMsg,
	}, s.signer)
	if err != nil {
		return SyncResult{}, mapDomainError(err)
	}

	var rulesYAMLPtr *string
	rulesHash := ""
	if mergeRes.HasRules {
		ry := mergeRes.RulesYAML
		rulesYAMLPtr = &ry
		rulesHash = dag.HashRulesV1(*mergeRes.Rules)
	}
	serverKeyID := signedSync.KeyID
	var (
		checkSummaries []CheckSummary
		shouldNotify   bool
	)

	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		prRow, err := q.GetPullRequestByOrgRepoAndIDForUpdate(ctx, db.GetPullRequestByOrgRepoAndIDForUpdateParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             prID,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		if prRow.Status != StatusOpen {
			return errConflict("el PR dejó de estar abierto concurrentemente")
		}

		if _, err := q.InsertCommit(ctx, db.InsertCommitParams{
			OrganizationID:      orgCtx.OrganizationID,
			RepoID:              repoID,
			CommitHash:          signedSync.CommitHash,
			Version:             dag.HashVersionV1,
			RepoTreeHash:        mergeRes.RepoTreeHash,
			ParentHashes:        []string{st.sourceHead, st.targetHead},
			AuthorID:            orgCtx.Principal.UserID,
			AuthoredAtRfc3339:   authoredAt,
			ServerReceivedAt:    pgtype.Timestamptz{Time: now, Valid: true},
			Message:             syncMsg,
			GateAttestationHash: "",
			RulesYaml:           rulesYAMLPtr,
			RulesHash:           rulesHash,
			SignerType:          "server",
			UserKeyID:           nil,
			ServerKeyID:         &serverKeyID,
			SignatureHex:        signedSync.SignatureHex,
			IsPureSync:          true,
		}); err != nil {
			if isUniqueViolation(err) {
				return errNonFastForward("conflicto CAS: la confirmación de sincronización ya existe")
			}
			return err
		}

		for _, d := range preparedDocs {
			if _, err := q.InsertCommitDocument(ctx, db.InsertCommitDocumentParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				CommitHash:     signedSync.CommitHash,
				DocKey:         d.docKey,
				Title:          d.title,
				DocType:        d.docType,
				DocTreeHash:    d.docTreeHash,
				PreambleHash:   d.preambleHash,
				RawMarkdown:    d.rawMarkdown,
				TermsJson:      d.termsJSON,
				ClausesJson:    d.clausesJSON,
			}); err != nil {
				return err
			}
		}

		if _, err := q.UpdateBranchHeadCAS(ctx, db.UpdateBranchHeadCASParams{
			NewHeadCommitHash:  signedSync.CommitHash,
			UpdatedAt:          pgtype.Timestamptz{Time: now, Valid: true},
			OrganizationID:     orgCtx.OrganizationID,
			RepoID:             repoID,
			Name:               prRow.SourceBranch,
			ExpectedParentHash: st.sourceHead,
		}); err != nil {
			if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
				return errNonFastForward("conflicto CAS: la rama origen avanzó concurrentemente")
			}
			return err
		}

		if _, err := q.UpdatePullRequestSyncHeads(ctx, db.UpdatePullRequestSyncHeadsParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             prID,
			BaseCommitHash: st.targetHead,
			HeadCommitHash: signedSync.CommitHash,
			UpdatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		}); err != nil {
			return err
		}

		checkSummaries, err = upsertChecks(ctx, q, orgCtx.OrganizationID, repoID, prID, signedSync.CommitHash, st.targetHead, checks, now)
		if err != nil {
			return err
		}
		if s.outbox != nil {
			payload, err := marshalRAGPayload(repoID, prID, signedSync.CommitHash, st.targetHead)
			if err != nil {
				return err
			}
			enqRes, err := s.outbox.EnqueueTx(ctx, q, outbox.EnqueueRequest{
				OrganizationID: orgCtx.OrganizationID,
				JobType:        outbox.JobTypePRCheckRAG,
				DedupeKey:      RAGCheckDedupeKey(prID, signedSync.CommitHash, st.targetHead),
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
			Action:       auditActionPRSynced,
			ResourceType: "pull_request",
			ResourceID:   prID.String(),
			Metadata: map[string]any{
				"repo_id":          repoID.String(),
				"pr_id":            prID.String(),
				"commit_hash":      signedSync.CommitHash,
				"previous_head":    st.sourceHead,
				"target_head_hash": st.targetHead,
				"is_pure_sync":     true,
			},
		})
		return err
	})
	if err != nil {
		return SyncResult{}, err
	}
	if shouldNotify {
		s.outbox.Notify()
	}

	return SyncResult{
		PRID:           prID,
		Synced:         true,
		Status:         "synced",
		IsPureSync:     true,
		CommitHash:     signedSync.CommitHash,
		TargetHeadHash: st.targetHead,
		LCACommitHash:  lcaHash,
		Checks:         checkSummaries,
	}, nil
}

func buildGateAttestationPayload(
	orgID, repoID uuid.UUID,
	st loadedPRState,
	lcaHash, mergedRepoTreeHash string,
	validApprovers []string,
) governance.GateAttestationPayload {
	attCitations := make([]governance.AttestedCitation, 0, len(st.citations))
	for _, c := range st.citations {
		attCitations = append(attCitations, governance.AttestedCitation{
			TargetKey:      c.TargetKey,
			EvidenceID:     c.EvidenceID.String(),
			EvidenceSHA256: c.EvidenceSha256,
		})
	}

	latestRevByReviewer := make(map[uuid.UUID]db.PrReview)
	for _, r := range st.reviews {
		if r.CommitHash == st.sourceHead {
			latestRevByReviewer[r.ReviewerID] = r
		}
	}
	attApprovals := make([]governance.AttestedApproval, 0, len(validApprovers))
	for _, approverIDStr := range validApprovers {
		uid, _ := uuid.Parse(approverIDStr)
		rev := latestRevByReviewer[uid]
		attApprovals = append(attApprovals, governance.AttestedApproval{
			ReviewerID:       approverIDStr,
			CommitHash:       rev.CommitHash,
			Role:             string(st.reviewerRoles[uid]),
			CreatedAtRFC3339: rev.CreatedAt.Time.UTC().Format(time.RFC3339Nano),
		})
	}

	attChecks := make([]governance.AttestedCheck, 0, len(st.checks))
	for _, ch := range st.checks {
		attChecks = append(attChecks, governance.AttestedCheck{
			CheckType:     ch.CheckType,
			Status:        ch.Status,
			CriticalCount: int(ch.CriticalCount),
			WarningCount:  int(ch.WarningCount),
		})
	}

	return governance.GateAttestationPayload{
		Version:            "v1",
		OrganizationID:     orgID.String(),
		RepoID:             repoID.String(),
		PRID:               st.prRow.ID.String(),
		PRNumber:           st.prRow.PrNumber,
		SourceHeadHash:     st.sourceHead,
		TargetHeadHash:     st.targetHead,
		LCACommitHash:      lcaHash,
		MergedRepoTreeHash: mergedRepoTreeHash,
		Citations:          attCitations,
		Approvals:          attApprovals,
		Checks:             attChecks,
	}
}

// Merge ejecuta la fusión idempotente protegida por HITL, las 4 Compuertas de Fusión fail-closed,
// cálculo 3-way fuera de TX, CAS en main y atestación criptográfica gate_attestation_hash.
func (s *Service) Merge(ctx context.Context, orgCtx auth.OrgContext, repoID, prID uuid.UUID, in MergePRInput) (resp MergePRResponse, retErr error) {
	defer func() {
		if retErr != nil {
			if outcome := classifyPRMergeErr(retErr); outcome != "" {
				recordPRMergeOutcome(ctx, outcome)
			}
			return
		}
		if resp.Merged && !resp.IdempotentReplay {
			recordPRMergeOutcome(ctx, "merged")
		}
	}()

	// Barrera HITL ejecutada antes incluso de consultar idempotencia (evita fugas de estado).
	if err := s.enforceHumanSession(ctx, orgCtx, governance.ScopePRMerge, "pull_request", prID.String(), "pr.merge"); err != nil {
		return MergePRResponse{}, err
	}

	st, err := s.loadPRState(ctx, orgCtx.OrganizationID, repoID, prID, true)
	if err != nil {
		return MergePRResponse{}, err
	}

	if st.prRow.Status == StatusMerged {
		return idempotentMergeResponse(st.prRow), nil
	}
	if st.prRow.Status != StatusOpen {
		return MergePRResponse{}, errConflict("no se puede fusionar un PR cerrado")
	}
	if st.sourceBranchMissing {
		return MergePRResponse{}, errConflict("la rama origen fue eliminada; cierre este PR antes de continuar")
	}
	if st.sourceHead == st.targetHead {
		return MergePRResponse{}, errConflict("la rama origen no tiene cambios pendientes respecto a main")
	}

	lcaHash, err := dag.FindLCA(st.graph, st.sourceHead, st.targetHead)
	if err != nil {
		return MergePRResponse{}, mapDomainError(err)
	}
	if lcaHash == st.sourceHead {
		return MergePRResponse{}, errConflict("la rama origen ya está contenida en main")
	}

	ineligible, err := governance.ResolveApproverEligibility(st.graph, st.sourceHead, st.targetHead, st.commitMeta)
	if err != nil {
		return MergePRResponse{}, mapDomainError(err)
	}

	lcaSnap, srcSnap, tgtSnap, err := s.loadThreeSnapshots(ctx, orgCtx.OrganizationID, repoID, lcaHash, st.sourceHead, st.targetHead)
	if err != nil {
		return MergePRResponse{}, err
	}

	mergeRes, err := dag.ThreeWayMergeTrees(
		lcaSnap.docs, srcSnap.docs, tgtSnap.docs,
		lcaSnap.rules, srcSnap.rules, tgtSnap.rules,
		lcaSnap.rulesYAML, srcSnap.rulesYAML, tgtSnap.rulesYAML,
	)
	if err != nil {
		return MergePRResponse{}, mapDomainError(err)
	}
	if mergeRes.HasConflicts() {
		return MergePRResponse{}, errMergeConflict(
			fmt.Sprintf("se detectaron %d conflicto(s) de fusión al intentar fusionar en main", len(mergeRes.Conflicts)),
			mergeRes.Conflicts,
		)
	}

	// Recomputo verificador de checks determinísticos sobre el árbol post-merge para impedir
	// aprobar contra checks manipulados o inconsistentes.
	recomputed := computeDeterministicChecks(mergeRes)
	recomputedByType := make(map[string]computedCheck, len(recomputed))
	for _, rc := range recomputed {
		recomputedByType[rc.checkType] = rc
	}

	diff, err := dag.DiffTrees(tgtSnap.docs, mergeRes.Documents, tgtSnap.rules, mergeRes.Rules)
	if err != nil {
		return MergePRResponse{}, mapDomainError(err)
	}
	substantive := governance.ExtractSubstantiveChanges(diff)

	gateInput := buildGateInputsFromState(st, substantive, ineligible, nil, "", s.requiredCheckTypes())
	report := governance.EvaluateMergeGates(gateInput)
	if !report.ReadyToMerge {
		return MergePRResponse{}, errMergeGateBlocked("una o más compuertas de fusión no están satisfechas", report.FailedGates)
	}

	// Defensa adicional: confirmar que los checks determinísticos recomputados siguen pasando.
	for _, checkType := range []string{CheckDanglingRefs, CheckTermRules} {
		rc := recomputedByType[checkType]
		if rc.status != CheckStatusPassed || rc.criticalCount > 0 {
			return MergePRResponse{}, errMergeGateBlocked(
				"las verificaciones determinísticas recomputadas detectaron hallazgos críticos",
				[]governance.GateFailure{{
					Gate:   governance.GateChecks,
					Code:   governance.GateCodeCheckCriticalViolation,
					Detail: fmt.Sprintf("%s: %s", checkType, rc.summary),
				}},
			)
		}
	}

	// Construir payload canónico y hash de atestación de compuertas.
	attPayload := buildGateAttestationPayload(orgCtx.OrganizationID, repoID, st, lcaHash, mergeRes.RepoTreeHash, report.Gate2.ValidApprovers)
	attHash, err := governance.HashGateAttestationV1(attPayload)
	if err != nil {
		return MergePRResponse{}, mapDomainError(err)
	}
	attJSONBytes, err := json.Marshal(attPayload)
	if err != nil {
		return MergePRResponse{}, fmt.Errorf("pr: error al serializar gate_attestation_json: %w", err)
	}
	attJSON := string(attJSONBytes)

	preparedDocs, _, err := serializePreparedDocs(mergeRes)
	if err != nil {
		return MergePRResponse{}, err
	}

	now := s.nowUTC()
	authoredAt := now.Format(time.RFC3339Nano)
	mergeMsg := strings.TrimSpace(in.Message)
	if mergeMsg == "" {
		mergeMsg = fmt.Sprintf("Fusión PR #%d: %s", st.prRow.PrNumber, st.prRow.SourceBranch)
	}
	if len([]rune(mergeMsg)) > 500 {
		return MergePRResponse{}, errValidation("el mensaje de fusión excede los 500 caracteres")
	}

	signedMerge, err := dag.SignCommit(dag.CommitPayload{
		Version:             dag.HashVersionV1,
		RepoTreeHash:        mergeRes.RepoTreeHash,
		ParentHashes:        []string{st.targetHead, st.sourceHead},
		AuthorID:            orgCtx.Principal.UserID.String(),
		TimestampRFC3339UTC: authoredAt,
		Message:             mergeMsg,
		GateAttestationHash: attHash,
	}, s.signer)
	if err != nil {
		return MergePRResponse{}, mapDomainError(err)
	}

	var rulesYAMLPtr *string
	rulesHash := ""
	if mergeRes.HasRules {
		ry := mergeRes.RulesYAML
		rulesYAMLPtr = &ry
		rulesHash = dag.HashRulesV1(*mergeRes.Rules)
	}
	serverKeyID := signedMerge.KeyID
	var mergedPR db.PullRequest
	idempotentReplay := false

	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		lockedPR, err := q.GetPullRequestByOrgRepoAndIDForUpdate(ctx, db.GetPullRequestByOrgRepoAndIDForUpdateParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			ID:             prID,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		if lockedPR.Status == StatusMerged {
			mergedPR = lockedPR
			idempotentReplay = true
			return nil
		}
		if lockedPR.Status != StatusOpen {
			return errConflict("el PR fue cerrado concurrentemente")
		}

		// Re-verificar rol vivo del fusionador dentro de TX.
		mergerMem, err := q.GetMembership(ctx, db.GetMembershipParams{
			OrganizationID: orgCtx.OrganizationID,
			UserID:         orgCtx.Principal.UserID,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		mergerRole, err := governance.ParseRole(mergerMem.Role)
		if err != nil {
			return err
		}
		if err := governance.Authorize(governance.AccessRequest{
			LiveRole:            mergerRole,
			Method:              governance.AuthMethodSession,
			RequiredScope:       governance.ScopePRMerge,
			RequireHumanSession: true,
		}); err != nil {
			return mapDomainError(err)
		}

		// Re-verificar cabezas vivas de source_branch y main.
		mainBr, err := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           defaultBranchName,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		if mainBr.HeadCommitHash != st.targetHead {
			return errNonFastForward("conflicto CAS: main avanzó concurrentemente")
		}
		srcBr, err := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           lockedPR.SourceBranch,
		})
		if err != nil {
			return errConflict("la rama origen ya no existe")
		}
		if srcBr.HeadCommitHash != st.sourceHead {
			return errNonFastForward("conflicto CAS: la rama origen avanzó concurrentemente")
		}

		// Re-verificar citas, revisiones, checks y roles vivos de aprobadores (cierra TOCTOU).
		liveCits, err := q.ListPRCitationsWithEvidence(ctx, db.ListPRCitationsWithEvidenceParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			PrID:           prID,
		})
		if err != nil {
			return err
		}
		liveRevs, err := q.ListPRReviewsByPR(ctx, db.ListPRReviewsByPRParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			PrID:           prID,
		})
		if err != nil {
			return err
		}
		liveRoles, err := resolveReviewerRoles(ctx, q, orgCtx.OrganizationID, liveRevs)
		if err != nil {
			return err
		}
		liveChecks, err := q.ListPRChecksByPair(ctx, db.ListPRChecksByPairParams{
			OrganizationID:   orgCtx.OrganizationID,
			RepoID:           repoID,
			PrID:             prID,
			HeadCommitHash:   st.sourceHead,
			TargetCommitHash: st.targetHead,
		})
		if err != nil {
			return err
		}
		txState := loadedPRState{
			prRow:         lockedPR,
			sourceHead:    st.sourceHead,
			targetHead:    st.targetHead,
			citations:     liveCits,
			reviews:       liveRevs,
			reviewerRoles: liveRoles,
			checks:        liveChecks,
		}
		txReport := governance.EvaluateMergeGates(buildGateInputsFromState(txState, substantive, ineligible, nil, "", s.requiredCheckTypes()))
		if !txReport.ReadyToMerge {
			return errMergeGateBlocked("las compuertas de fusión cambiaron concurrentemente", txReport.FailedGates)
		}
		txAttPayload := buildGateAttestationPayload(orgCtx.OrganizationID, repoID, txState, lcaHash, mergeRes.RepoTreeHash, txReport.Gate2.ValidApprovers)
		txAttHash, err := governance.HashGateAttestationV1(txAttPayload)
		if err != nil {
			return mapDomainError(err)
		}
		if txAttHash != attHash {
			return errNonFastForward("conflicto CAS: el estado atestado del PR cambió concurrentemente; reintente la fusión")
		}

		// Insertar commit de fusión M y sus documentos antes del CAS sobre main.
		if _, err := q.InsertCommit(ctx, db.InsertCommitParams{
			OrganizationID:      orgCtx.OrganizationID,
			RepoID:              repoID,
			CommitHash:          signedMerge.CommitHash,
			Version:             dag.HashVersionV1,
			RepoTreeHash:        mergeRes.RepoTreeHash,
			ParentHashes:        []string{st.targetHead, st.sourceHead},
			AuthorID:            orgCtx.Principal.UserID,
			AuthoredAtRfc3339:   authoredAt,
			ServerReceivedAt:    pgtype.Timestamptz{Time: now, Valid: true},
			Message:             mergeMsg,
			GateAttestationHash: attHash,
			RulesYaml:           rulesYAMLPtr,
			RulesHash:           rulesHash,
			SignerType:          "server",
			UserKeyID:           nil,
			ServerKeyID:         &serverKeyID,
			SignatureHex:        signedMerge.SignatureHex,
			IsPureSync:          false,
		}); err != nil {
			if isUniqueViolation(err) {
				return errNonFastForward("conflicto CAS: el commit de fusión ya existe")
			}
			return err
		}

		for _, d := range preparedDocs {
			if _, err := q.InsertCommitDocument(ctx, db.InsertCommitDocumentParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				CommitHash:     signedMerge.CommitHash,
				DocKey:         d.docKey,
				Title:          d.title,
				DocType:        d.docType,
				DocTreeHash:    d.docTreeHash,
				PreambleHash:   d.preambleHash,
				RawMarkdown:    d.rawMarkdown,
				TermsJson:      d.termsJSON,
				ClausesJson:    d.clausesJSON,
			}); err != nil {
				return err
			}
		}

		// CAS exclusivo sobre la rama protegida main.
		if _, err := q.UpdateProtectedBranchHeadCAS(ctx, db.UpdateProtectedBranchHeadCASParams{
			NewHeadCommitHash:  signedMerge.CommitHash,
			UpdatedAt:          pgtype.Timestamptz{Time: now, Valid: true},
			OrganizationID:     orgCtx.OrganizationID,
			RepoID:             repoID,
			ExpectedTargetHash: st.targetHead,
		}); err != nil {
			if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
				return errNonFastForward("conflicto CAS: main avanzó concurrentemente")
			}
			return err
		}

		mergedBy := orgCtx.Principal.UserID
		mergedPR, err = q.MarkPullRequestMerged(ctx, db.MarkPullRequestMergedParams{
			OrganizationID:      orgCtx.OrganizationID,
			RepoID:              repoID,
			ID:                  prID,
			BaseCommitHash:      st.targetHead,
			HeadCommitHash:      st.sourceHead,
			MergeCommitHash:     &signedMerge.CommitHash,
			GateAttestationHash: &attHash,
			GateAttestationJson: attJSON,
			MergedBy:            &mergedBy,
			MergedAt:            pgtype.Timestamptz{Time: now, Valid: true},
		})
		if err != nil {
			return err
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		_, err = postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionPRMerged,
			ResourceType: "pull_request",
			ResourceID:   prID.String(),
			Metadata: map[string]any{
				"repo_id":               repoID.String(),
				"pr_id":                 prID.String(),
				"pr_number":             mergedPR.PrNumber,
				"merge_commit_hash":     signedMerge.CommitHash,
				"source_head_hash":      st.sourceHead,
				"target_head_hash":      st.targetHead,
				"gate_attestation_hash": attHash,
			},
		})
		return err
	})
	if err != nil {
		return MergePRResponse{}, err
	}

	if idempotentReplay {
		return idempotentMergeResponse(mergedPR), nil
	}
	return MergePRResponse{
		PRID:                mergedPR.ID,
		PRNumber:            mergedPR.PrNumber,
		Merged:              true,
		IdempotentReplay:    false,
		MergeCommitHash:     signedMerge.CommitHash,
		GateAttestationHash: attHash,
		TargetBranch:        mergedPR.TargetBranch,
		SourceBranch:        mergedPR.SourceBranch,
		MergedAt:            mergedPR.MergedAt.Time.UTC(),
	}, nil
}

func idempotentMergeResponse(row db.PullRequest) MergePRResponse {
	mergeHash := ""
	if row.MergeCommitHash != nil {
		mergeHash = *row.MergeCommitHash
	}
	attHash := ""
	if row.GateAttestationHash != nil {
		attHash = *row.GateAttestationHash
	}
	return MergePRResponse{
		PRID:                row.ID,
		PRNumber:            row.PrNumber,
		Merged:              true,
		IdempotentReplay:    true,
		MergeCommitHash:     mergeHash,
		GateAttestationHash: attHash,
		TargetBranch:        row.TargetBranch,
		SourceBranch:        row.SourceBranch,
		MergedAt:            row.MergedAt.Time.UTC(),
	}
}
