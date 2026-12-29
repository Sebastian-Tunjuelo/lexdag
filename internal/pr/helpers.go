package pr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type parsedSnapshot struct {
	commitHash string
	docs       map[string]*clause.Document
	rules      *dag.RuleSet
	rulesYAML  string
}

type termSnapJSON struct {
	Dimension      string `json:"dimension"`
	Currency       string `json:"currency,omitempty"`
	CanonicalUnit  string `json:"canonical_unit"`
	CanonicalValue string `json:"canonical_value"`
}

type clauseSnapJSON struct {
	ID                string   `json:"id"`
	Level             int      `json:"level"`
	ParentID          string   `json:"parent_id,omitempty"`
	Position          int      `json:"position"`
	RawHeading        string   `json:"raw_heading"`
	NormalizedHeading string   `json:"normalized_heading"`
	NormalizedBody    string   `json:"normalized_body"`
	ClauseHash        string   `json:"clause_hash"`
	Links             []string `json:"links"`
}

type preparedCommitDoc struct {
	docKey       string
	title        string
	docType      string
	docTreeHash  string
	preambleHash string
	rawMarkdown  string
	termsJSON    string
	clausesJSON  string
}

type computedCheck struct {
	checkType     string
	status        string
	criticalCount int
	warningCount  int
	findings      []CheckFinding
	findingsJSON  string
	summary       string
}

type loadedPRState struct {
	prRow               db.PullRequest
	sourceHead          string
	targetHead          string
	sourceBranchMissing bool
	graph               dag.MemoryCommitGraph
	commitMeta          map[string]governance.CommitAuthorship
	citations           []db.ListPRCitationsWithEvidenceRow
	reviews             []db.PrReview
	reviewerRoles       map[uuid.UUID]governance.Role
	checks              []db.PrCheck
}

func newUUIDv7() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.New()
	}
	return id
}

func hasScope(orgCtx auth.OrgContext, required governance.Scope) bool {
	for _, sc := range orgCtx.EffectiveScopes {
		if sc == required {
			return true
		}
	}
	return false
}

func auditActorFromOrgCtx(orgCtx auth.OrgContext) (actorType string, actorID, tokenID *uuid.UUID) {
	uid := orgCtx.Principal.UserID
	actorID = &uid
	switch orgCtx.Principal.Method {
	case governance.AuthMethodPATPersonal:
		actorType = "pat_personal"
		tokenID = orgCtx.Principal.TokenID
	case governance.AuthMethodPATAgent:
		actorType = "pat_agent"
		tokenID = orgCtx.Principal.TokenID
	default:
		actorType = "user"
	}
	return actorType, actorID, tokenID
}

func (s *Service) auditAuthRejection(ctx context.Context, orgCtx auth.OrgContext, action, resourceType, resourceID string, meta map[string]any) {
	now := s.nowUTC()
	actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
	if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		_, err := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       action,
			ResourceType: resourceType,
			ResourceID:   resourceID,
			Metadata:     meta,
		})
		return err
	}); err != nil {
		slog.Error("no se pudo registrar rechazo HITL en audit_logs",
			slog.String("org_id", orgCtx.OrganizationID.String()),
			slog.String("action", action),
			slog.String("error", err.Error()),
		)
	}
}

func (s *Service) enforceHumanSession(ctx context.Context, orgCtx auth.OrgContext, required governance.Scope, resourceType, resourceID, op string) error {
	if orgCtx.Principal.Method == governance.AuthMethodPATAgent {
		s.auditAuthRejection(ctx, orgCtx, auditActionAgentForbidden, resourceType, resourceID, map[string]any{
			"operation":      op,
			"required_scope": string(required),
		})
		return errAgentForbidden("los tokens de agente no tienen permitido ejecutar acciones reservadas a humanos")
	}
	if orgCtx.Principal.Method != governance.AuthMethodSession {
		s.auditAuthRejection(ctx, orgCtx, auditActionHumanSessionReq, resourceType, resourceID, map[string]any{
			"operation":      op,
			"required_scope": string(required),
		})
		return errHumanSessionRequired("esta acción requiere una sesión humana activa en la interfaz web")
	}
	if !hasScope(orgCtx, required) {
		return errForbidden(fmt.Sprintf("permisos insuficientes: se requiere el scope %q", required))
	}
	return nil
}

func mapPRSummary(row db.PullRequest, liveSource, liveTarget string, branchMissing bool) PRSummary {
	var mergedAt, closedAt *time.Time
	if row.MergedAt.Valid {
		t := row.MergedAt.Time.UTC()
		mergedAt = &t
	}
	if row.ClosedAt.Valid {
		t := row.ClosedAt.Time.UTC()
		closedAt = &t
	}
	return PRSummary{
		ID:                  row.ID,
		OrganizationID:      row.OrganizationID,
		RepoID:              row.RepoID,
		PRNumber:            row.PrNumber,
		Title:               row.Title,
		Description:         row.Description,
		SourceBranch:        row.SourceBranch,
		TargetBranch:        row.TargetBranch,
		Status:              row.Status,
		BaseCommitHash:      row.BaseCommitHash,
		HeadCommitHash:      row.HeadCommitHash,
		LiveSourceHead:      liveSource,
		LiveTargetHead:      liveTarget,
		SourceBranchMissing: branchMissing,
		MergeCommitHash:     row.MergeCommitHash,
		GateAttestationHash: row.GateAttestationHash,
		CreatedBy:           row.CreatedBy,
		MergedBy:            row.MergedBy,
		ClosedBy:            row.ClosedBy,
		CreatedAt:           row.CreatedAt.Time.UTC(),
		UpdatedAt:           row.UpdatedAt.Time.UTC(),
		MergedAt:            mergedAt,
		ClosedAt:            closedAt,
	}
}

func mapCitationSummary(r db.ListPRCitationsWithEvidenceRow) CitationSummary {
	return CitationSummary{
		ID:             r.ID,
		PRID:           r.PrID,
		TargetKey:      r.TargetKey,
		EvidenceID:     r.EvidenceID,
		EvidenceKind:   r.EvidenceKind,
		EvidenceTitle:  r.EvidenceTitle,
		EvidenceSHA256: r.EvidenceSha256,
		Note:           r.Note,
		CreatedBy:      r.CreatedBy,
		CreatedAt:      r.CreatedAt.Time.UTC(),
	}
}

func mapReviewSummary(r db.PrReview, roleMap map[uuid.UUID]governance.Role) ReviewSummary {
	roleStr := ""
	if role, ok := roleMap[r.ReviewerID]; ok {
		roleStr = string(role)
	}
	return ReviewSummary{
		ID:               r.ID,
		PRID:             r.PrID,
		CommitHash:       r.CommitHash,
		ReviewerID:       r.ReviewerID,
		ReviewerLiveRole: roleStr,
		Decision:         r.Decision,
		Comment:          r.Comment,
		CreatedAt:        r.CreatedAt.Time.UTC(),
	}
}

func mapCheckSummary(r db.PrCheck) CheckSummary {
	findings := []CheckFinding{}
	if len(r.FindingsJson) > 0 {
		_ = json.Unmarshal(r.FindingsJson, &findings)
	}
	if findings == nil {
		findings = []CheckFinding{}
	}
	id := r.ID
	updated := r.UpdatedAt.Time.UTC()
	return CheckSummary{
		ID:               &id,
		CheckType:        r.CheckType,
		HeadCommitHash:   r.HeadCommitHash,
		TargetCommitHash: r.TargetCommitHash,
		Status:           r.Status,
		CriticalCount:    int(r.CriticalCount),
		WarningCount:     int(r.WarningCount),
		Findings:         findings,
		Summary:          r.Summary,
		UpdatedAt:        &updated,
	}
}

func loadCommitGraph(ctx context.Context, q *db.Queries, orgID, repoID uuid.UUID) (dag.MemoryCommitGraph, map[string]governance.CommitAuthorship, error) {
	rows, err := q.ListCommitGraphByRepo(ctx, db.ListCommitGraphByRepoParams{
		OrganizationID: orgID,
		RepoID:         repoID,
	})
	if err != nil {
		return nil, nil, err
	}
	graph := make(dag.MemoryCommitGraph, len(rows))
	meta := make(map[string]governance.CommitAuthorship, len(rows))
	for _, r := range rows {
		parents := r.ParentHashes
		if parents == nil {
			parents = []string{}
		}
		graph[r.CommitHash] = parents
		meta[r.CommitHash] = governance.CommitAuthorship{
			AuthorID:   r.AuthorID.String(),
			IsPureSync: r.IsPureSync,
		}
	}
	return graph, meta, nil
}

func loadRawSnapshot(ctx context.Context, q *db.Queries, orgID, repoID uuid.UUID, commitHash string) (db.Commit, []db.CommitDocument, error) {
	c, err := q.GetCommit(ctx, db.GetCommitParams{
		OrganizationID: orgID,
		RepoID:         repoID,
		CommitHash:     commitHash,
	})
	if err != nil {
		return db.Commit{}, nil, postgres.MapError(err)
	}
	docs, err := q.ListCommitDocumentsFull(ctx, db.ListCommitDocumentsFullParams{
		OrganizationID: orgID,
		RepoID:         repoID,
		CommitHash:     commitHash,
	})
	if err != nil {
		return db.Commit{}, nil, err
	}
	return c, docs, nil
}

func parseSnapshot(commit db.Commit, docs []db.CommitDocument) (parsedSnapshot, error) {
	parsedDocs := make(map[string]*clause.Document, len(docs))
	for _, d := range docs {
		doc, err := clause.ParseDocument([]byte(d.RawMarkdown))
		if err != nil {
			return parsedSnapshot{}, mapDomainError(err)
		}
		parsedDocs[d.DocKey] = doc
	}
	var (
		rs        *dag.RuleSet
		rulesYAML string
	)
	if commit.RulesYaml != nil {
		parsedRules, err := dag.ParseRules([]byte(*commit.RulesYaml))
		if err != nil {
			return parsedSnapshot{}, mapDomainError(err)
		}
		rs = &parsedRules
		rulesYAML = *commit.RulesYaml
	}
	return parsedSnapshot{
		commitHash: commit.CommitHash,
		docs:       parsedDocs,
		rules:      rs,
		rulesYAML:  rulesYAML,
	}, nil
}

func serializePreparedDocs(res dag.TreeMergeResult) ([]preparedCommitDoc, []string, error) {
	keys := make([]string, 0, len(res.Documents))
	for k := range res.Documents {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]preparedCommitDoc, 0, len(keys))
	for _, k := range keys {
		doc := res.Documents[k]
		hashRes, err := dag.HashDocV1(doc)
		if err != nil {
			return nil, nil, mapDomainError(err)
		}
		termsMap := make(map[string]termSnapJSON, len(hashRes.Terms))
		for tk, tv := range hashRes.Terms {
			termsMap[tk] = termSnapJSON{
				Dimension:      string(tv.Dimension),
				Currency:       tv.Currency,
				CanonicalUnit:  tv.CanonicalUnit,
				CanonicalValue: tv.CanonicalValue,
			}
		}
		clauses := make([]clauseSnapJSON, 0, len(doc.Clauses))
		for _, c := range doc.Clauses {
			links := c.Links
			if links == nil {
				links = []string{}
			}
			clauses = append(clauses, clauseSnapJSON{
				ID:                c.ID,
				Level:             c.Level,
				ParentID:          c.ParentID,
				Position:          c.Position,
				RawHeading:        c.RawHeading,
				NormalizedHeading: c.NormalizedHeading,
				NormalizedBody:    c.NormalizedBody,
				ClauseHash:        hashRes.ClauseHashes[c.ID],
				Links:             links,
			})
		}
		tb, err := json.Marshal(termsMap)
		if err != nil {
			return nil, nil, fmt.Errorf("pr: error al serializar terms_json: %w", err)
		}
		cb, err := json.Marshal(clauses)
		if err != nil {
			return nil, nil, fmt.Errorf("pr: error al serializar clauses_json: %w", err)
		}
		out = append(out, preparedCommitDoc{
			docKey:       doc.Meta.DocKey,
			title:        doc.Meta.Title,
			docType:      doc.Meta.DocType,
			docTreeHash:  hashRes.DocTreeHash,
			preambleHash: hashRes.PreambleHash,
			rawMarkdown:  res.RawMarkdown[k],
			termsJSON:    string(tb),
			clausesJSON:  string(cb),
		})
	}
	return out, keys, nil
}

func makeComputedCheck(checkType, status string, findings []CheckFinding, summary string) computedCheck {
	if findings == nil {
		findings = []CheckFinding{}
	}
	crit, warn := 0, 0
	for _, f := range findings {
		switch f.Severity {
		case "critical":
			crit++
		case "warning":
			warn++
		}
	}
	b, _ := json.Marshal(findings)
	return computedCheck{
		checkType:     checkType,
		status:        status,
		criticalCount: crit,
		warningCount:  warn,
		findings:      findings,
		findingsJSON:  string(b),
		summary:       summary,
	}
}

func pendingChecks(reason string, includeRAG bool) []computedCheck {
	out := []computedCheck{
		makeComputedCheck(CheckDanglingRefs, CheckStatusPending, nil, reason),
		makeComputedCheck(CheckTermRules, CheckStatusPending, nil, reason),
	}
	if includeRAG {
		out = append(out, makeComputedCheck(CheckRAGContradictions, CheckStatusPending, nil, reason))
	}
	return out
}

func computeDeterministicChecks(merged dag.TreeMergeResult) []computedCheck {
	// 1. Referencias colgantes.
	docKeys := make([]string, 0, len(merged.Documents))
	for k := range merged.Documents {
		docKeys = append(docKeys, k)
	}
	sort.Strings(docKeys)

	var refFindings []CheckFinding
	for _, dk := range docKeys {
		missing := clause.CheckDanglingRefs(merged.Documents[dk])
		for _, m := range missing {
			refFindings = append(refFindings, CheckFinding{
				Code:     m.Code,
				Severity: "critical",
				DocKey:   dk,
				ClauseID: m.FromClauseID,
				TargetID: m.TargetID,
				Message:  fmt.Sprintf("en %s (%s): referencia rota a #%s", dk, m.FromClauseID, m.TargetID),
			})
		}
	}
	var refCheck computedCheck
	if len(refFindings) > 0 {
		refCheck = makeComputedCheck(CheckDanglingRefs, CheckStatusFailed, refFindings, fmt.Sprintf("%d referencia(s) interna(s) rota(s)", len(refFindings)))
	} else {
		refCheck = makeComputedCheck(CheckDanglingRefs, CheckStatusPassed, nil, "sin referencias internas rotas")
	}

	// 2. Reglas interdocumento (.lexdag/rules.yaml).
	var ruleCheck computedCheck
	if !merged.HasRules || merged.Rules == nil || len(merged.Rules.Rules) == 0 {
		ruleCheck = makeComputedCheck(CheckTermRules, CheckStatusPassed, nil, "sin reglas interdocumento configuradas")
	} else {
		violations := dag.EvaluateRules(*merged.Rules, merged.Documents)
		if len(violations) > 0 {
			ruleFindings := make([]CheckFinding, 0, len(violations))
			for _, v := range violations {
				ruleFindings = append(ruleFindings, CheckFinding{
					Code:     v.Code,
					Severity: v.Severity,
					RuleID:   v.RuleID,
					Message:  v.Message,
				})
			}
			ruleCheck = makeComputedCheck(CheckTermRules, CheckStatusFailed, ruleFindings, fmt.Sprintf("%d violación(es) de reglas de términos", len(ruleFindings)))
		} else {
			ruleCheck = makeComputedCheck(CheckTermRules, CheckStatusPassed, nil, "todas las reglas interdocumento se cumplen")
		}
	}

	return []computedCheck{refCheck, ruleCheck}
}

func upsertChecks(ctx context.Context, q *db.Queries, orgID, repoID, prID uuid.UUID, headHash, targetHash string, checks []computedCheck, now time.Time) ([]CheckSummary, error) {
	ts := pgtype.Timestamptz{Time: now, Valid: true}
	out := make([]CheckSummary, 0, len(checks))
	for _, ch := range checks {
		row, err := q.UpsertPRCheck(ctx, db.UpsertPRCheckParams{
			ID:               newUUIDv7(),
			OrganizationID:   orgID,
			RepoID:           repoID,
			PrID:             prID,
			HeadCommitHash:   headHash,
			TargetCommitHash: targetHash,
			CheckType:        ch.checkType,
			Status:           ch.status,
			CriticalCount:    int32(ch.criticalCount), // #nosec G115 -- conteos acotados
			WarningCount:     int32(ch.warningCount),  // #nosec G115 -- conteos acotados
			FindingsJson:     ch.findingsJSON,
			Summary:          ch.summary,
			NowAt:            ts,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, mapCheckSummary(row))
	}
	return out, nil
}

func buildChecksSnapshot(prID uuid.UUID, headHash, targetHash string, rows []db.PrCheck, required []string) PRChecksSnapshot {
	byType := make(map[string]db.PrCheck, len(rows))
	for _, r := range rows {
		byType[r.CheckType] = r
	}

	allTypesSet := make(map[string]struct{}, len(required)+len(byType))
	for _, ct := range required {
		allTypesSet[ct] = struct{}{}
	}
	for ct := range byType {
		allTypesSet[ct] = struct{}{}
	}
	allTypes := make([]string, 0, len(allTypesSet))
	for ct := range allTypesSet {
		allTypes = append(allTypes, ct)
	}
	sort.Strings(allTypes)

	summaries := make([]CheckSummary, 0, len(allTypes))
	allResolved := true
	hasFailed := false
	for _, ct := range allTypes {
		row, ok := byType[ct]
		if !ok {
			allResolved = false
			summaries = append(summaries, CheckSummary{
				CheckType:        ct,
				HeadCommitHash:   headHash,
				TargetCommitHash: targetHash,
				Status:           CheckStatusPending,
				Findings:         []CheckFinding{},
				Summary:          "verificación pendiente para el par vigente (head, target)",
			})
			continue
		}
		sum := mapCheckSummary(row)
		summaries = append(summaries, sum)
		switch row.Status {
		case CheckStatusPassed:
			if row.CriticalCount > 0 {
				hasFailed = true
			}
		case CheckStatusFailed, CheckStatusError:
			hasFailed = true
		default:
			allResolved = false
		}
	}

	gate4Status := "passed"
	switch {
	case hasFailed:
		gate4Status = "failed"
	case !allResolved:
		gate4Status = "unresolved"
	}

	return PRChecksSnapshot{
		PRID:             prID,
		HeadCommitHash:   headHash,
		TargetCommitHash: targetHash,
		AllResolved:      allResolved,
		Gate4Status:      gate4Status,
		Checks:           summaries,
	}
}

func resolveReviewerRoles(ctx context.Context, q *db.Queries, orgID uuid.UUID, reviews []db.PrReview) (map[uuid.UUID]governance.Role, error) {
	roles := make(map[uuid.UUID]governance.Role)
	if len(reviews) == 0 {
		return roles, nil
	}

	seen := make(map[uuid.UUID]struct{}, len(reviews))
	userIDs := make([]string, 0, len(reviews))
	for _, rev := range reviews {
		if _, ok := seen[rev.ReviewerID]; ok {
			continue
		}
		seen[rev.ReviewerID] = struct{}{}
		userIDs = append(userIDs, rev.ReviewerID.String())
	}

	memberships, err := q.ListMembershipsByOrgAndUsers(ctx, db.ListMembershipsByOrgAndUsersParams{
		OrganizationID: orgID,
		UserIds:        userIDs,
	})
	if err != nil {
		return nil, err
	}
	for _, m := range memberships {
		role, err := governance.ParseRole(m.Role)
		if err != nil {
			return nil, err
		}
		roles[m.UserID] = role
	}
	return roles, nil
}

func (s *Service) loadPRState(ctx context.Context, orgID, repoID, prID uuid.UUID, needGraph bool) (loadedPRState, error) {
	var st loadedPRState
	err := postgres.WithTenantTx(ctx, s.pool, orgID, func(ctx context.Context, q *db.Queries) error {
		prRow, err := q.GetPullRequestByOrgRepoAndID(ctx, db.GetPullRequestByOrgRepoAndIDParams{
			OrganizationID: orgID,
			RepoID:         repoID,
			ID:             prID,
		})
		if err != nil {
			return postgres.MapError(err)
		}
		st.prRow = prRow

		if prRow.Status == StatusOpen {
			mainBr, err := q.GetBranch(ctx, db.GetBranchParams{
				OrganizationID: orgID,
				RepoID:         repoID,
				Name:           defaultBranchName,
			})
			if err != nil {
				return postgres.MapError(err)
			}
			st.targetHead = mainBr.HeadCommitHash

			srcBr, err := q.GetBranch(ctx, db.GetBranchParams{
				OrganizationID: orgID,
				RepoID:         repoID,
				Name:           prRow.SourceBranch,
			})
			if err != nil {
				if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
					st.sourceBranchMissing = true
				} else {
					return err
				}
			} else {
				st.sourceHead = srcBr.HeadCommitHash
			}
		} else {
			st.targetHead = prRow.BaseCommitHash
			st.sourceHead = prRow.HeadCommitHash
		}

		cits, err := q.ListPRCitationsWithEvidence(ctx, db.ListPRCitationsWithEvidenceParams{
			OrganizationID: orgID,
			RepoID:         repoID,
			PrID:           prID,
		})
		if err != nil {
			return err
		}
		st.citations = cits

		revs, err := q.ListPRReviewsByPR(ctx, db.ListPRReviewsByPRParams{
			OrganizationID: orgID,
			RepoID:         repoID,
			PrID:           prID,
		})
		if err != nil {
			return err
		}
		st.reviews = revs

		roles, err := resolveReviewerRoles(ctx, q, orgID, revs)
		if err != nil {
			return err
		}
		st.reviewerRoles = roles

		if st.sourceHead != "" && st.targetHead != "" {
			checks, err := q.ListPRChecksByPair(ctx, db.ListPRChecksByPairParams{
				OrganizationID:   orgID,
				RepoID:           repoID,
				PrID:             prID,
				HeadCommitHash:   st.sourceHead,
				TargetCommitHash: st.targetHead,
			})
			if err != nil {
				return err
			}
			st.checks = checks
		}

		if needGraph {
			graph, meta, err := loadCommitGraph(ctx, q, orgID, repoID)
			if err != nil {
				return err
			}
			st.graph = graph
			st.commitMeta = meta
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return loadedPRState{}, errNotFound("propuesta de cambio no encontrada")
		}
		return loadedPRState{}, err
	}
	return st, nil
}

func (s *Service) loadThreeSnapshots(ctx context.Context, orgID, repoID uuid.UUID, lcaHash, sourceHash, targetHash string) (lcaSnap, sourceSnap, targetSnap parsedSnapshot, err error) {
	var (
		lcaC, srcC, tgtC          db.Commit
		lcaDocs, srcDocs, tgtDocs []db.CommitDocument
	)
	txErr := postgres.WithTenantTx(ctx, s.pool, orgID, func(ctx context.Context, q *db.Queries) error {
		var e error
		lcaC, lcaDocs, e = loadRawSnapshot(ctx, q, orgID, repoID, lcaHash)
		if e != nil {
			return e
		}
		if sourceHash == lcaHash {
			srcC, srcDocs = lcaC, lcaDocs
		} else {
			srcC, srcDocs, e = loadRawSnapshot(ctx, q, orgID, repoID, sourceHash)
			if e != nil {
				return e
			}
		}
		switch targetHash {
		case lcaHash:
			tgtC, tgtDocs = lcaC, lcaDocs
		case sourceHash:
			tgtC, tgtDocs = srcC, srcDocs
		default:
			tgtC, tgtDocs, e = loadRawSnapshot(ctx, q, orgID, repoID, targetHash)
			if e != nil {
				return e
			}
		}
		return nil
	})
	if txErr != nil {
		if errors.Is(txErr, postgres.ErrNotFound) {
			return parsedSnapshot{}, parsedSnapshot{}, parsedSnapshot{}, errNotFound("confirmación no encontrada en el repositorio")
		}
		return parsedSnapshot{}, parsedSnapshot{}, parsedSnapshot{}, txErr
	}

	lcaSnap, err = parseSnapshot(lcaC, lcaDocs)
	if err != nil {
		return parsedSnapshot{}, parsedSnapshot{}, parsedSnapshot{}, err
	}
	sourceSnap, err = parseSnapshot(srcC, srcDocs)
	if err != nil {
		return parsedSnapshot{}, parsedSnapshot{}, parsedSnapshot{}, err
	}
	targetSnap, err = parseSnapshot(tgtC, tgtDocs)
	if err != nil {
		return parsedSnapshot{}, parsedSnapshot{}, parsedSnapshot{}, err
	}
	return lcaSnap, sourceSnap, targetSnap, nil
}

func formatTermSnap(t *dag.CanonicalTerm) string {
	if t == nil {
		return ""
	}
	return strings.TrimSpace(t.CanonicalValue + " " + t.CanonicalUnit)
}

func mapRepoDiffToDetails(diff dag.RepoDiff) (added, removed []string, modified []DocDiffDetail) {
	added = diff.AddedDocs
	if added == nil {
		added = []string{}
	}
	removed = diff.RemovedDocs
	if removed == nil {
		removed = []string{}
	}
	keys := make([]string, 0, len(diff.ModifiedDocs))
	for k := range diff.ModifiedDocs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	modified = make([]DocDiffDetail, 0, len(keys))
	for _, k := range keys {
		dd := diff.ModifiedDocs[k]
		terms := make([]TermChangeDetail, 0, len(dd.TermChanges))
		for _, tc := range dd.TermChanges {
			terms = append(terms, TermChangeDetail{
				Key: tc.Key,
				Old: formatTermSnap(tc.Old),
				New: formatTermSnap(tc.New),
			})
		}
		cids := make([]string, 0, len(dd.Clauses))
		for cid := range dd.Clauses {
			cids = append(cids, cid)
		}
		sort.Strings(cids)
		clauses := make([]ClauseChangeDetail, 0, len(cids))
		for _, cid := range cids {
			cc := dd.Clauses[cid]
			clauses = append(clauses, ClauseChangeDetail{
				ID:           cc.ID,
				Added:        cc.Added,
				Removed:      cc.Removed,
				Modified:     cc.Modified,
				Moved:        cc.Moved,
				LevelChanged: cc.LevelChanged,
				OldPos:       cc.OldPos,
				NewPos:       cc.NewPos,
				OldParent:    cc.OldParent,
				NewParent:    cc.NewParent,
				OldLevel:     cc.OldLevel,
				NewLevel:     cc.NewLevel,
			})
		}
		modified = append(modified, DocDiffDetail{
			DocKey:          k,
			MetadataChanged: dd.MetadataChanged,
			OldTitle:        dd.OldTitle,
			NewTitle:        dd.NewTitle,
			OldDocType:      dd.OldDocType,
			NewDocType:      dd.NewDocType,
			PreambleChanged: dd.PreambleChanged,
			TermChanges:     terms,
			Clauses:         clauses,
		})
	}
	return added, removed, modified
}

func buildGateInputsFromState(
	st loadedPRState,
	substantive []governance.SubstantiveChange,
	ineligible map[string]bool,
	conflicts []dag.TreeConflict,
	graphErrCode string,
	requiredChecks []string,
) governance.GateEvaluationInput {
	cits := make([]governance.CitationRecord, 0, len(st.citations))
	for _, c := range st.citations {
		cits = append(cits, governance.CitationRecord{
			TargetKey:      c.TargetKey,
			EvidenceID:     c.EvidenceID.String(),
			EvidenceSHA256: c.EvidenceSha256,
		})
	}

	revs := make([]governance.ReviewRecord, 0, len(st.reviews))
	for _, r := range st.reviews {
		liveRole := st.reviewerRoles[r.ReviewerID]
		revs = append(revs, governance.ReviewRecord{
			ReviewerID:       r.ReviewerID.String(),
			CommitHash:       r.CommitHash,
			Decision:         r.Decision,
			ReviewerLiveRole: liveRole,
			CreatedAtRFC3339: r.CreatedAt.Time.UTC().Format(time.RFC3339Nano),
		})
	}

	checks := make([]governance.CheckRecord, 0, len(st.checks))
	for _, ch := range st.checks {
		checks = append(checks, governance.CheckRecord{
			CheckType:        ch.CheckType,
			HeadCommitHash:   ch.HeadCommitHash,
			TargetCommitHash: ch.TargetCommitHash,
			Status:           ch.Status,
			CriticalCount:    int(ch.CriticalCount),
			WarningCount:     int(ch.WarningCount),
		})
	}

	return governance.GateEvaluationInput{
		HeadCommitHash:      st.sourceHead,
		TargetCommitHash:    st.targetHead,
		SubstantiveChanges:  substantive,
		Citations:           cits,
		ReviewsOnHead:       revs,
		IneligibleAuthors:   ineligible,
		MergeConflicts:      conflicts,
		MergeGraphErrorCode: graphErrCode,
		RequiredCheckTypes:  requiredChecks,
		Checks:              checks,
	}
}

func (s *Service) evaluateFromLoaded(ctx context.Context, orgID, repoID uuid.UUID, st loadedPRState) (MergeGatesReport, dag.TreeMergeResult, string, []governance.SubstantiveChange, error) {
	if st.sourceBranchMissing {
		rep := governance.EvaluateMergeGates(buildGateInputsFromState(st, nil, nil, nil, "SOURCE_BRANCH_MISSING", s.requiredCheckTypes()))
		return MergeGatesReport{
			PRID:             st.prRow.ID,
			PRStatus:         st.prRow.Status,
			HeadCommitHash:   st.sourceHead,
			TargetCommitHash: st.targetHead,
			MergeGatesReport: rep,
		}, dag.TreeMergeResult{}, "", nil, nil
	}

	lcaHash, lcaErr := dag.FindLCA(st.graph, st.sourceHead, st.targetHead)
	if lcaErr != nil {
		code := dag.ErrCodeInvalidCommitGraph
		var domErr *dag.DomainError
		if errors.As(lcaErr, &domErr) {
			code = domErr.Code
		}
		rep := governance.EvaluateMergeGates(buildGateInputsFromState(st, nil, nil, nil, code, s.requiredCheckTypes()))
		return MergeGatesReport{
			PRID:             st.prRow.ID,
			PRStatus:         st.prRow.Status,
			HeadCommitHash:   st.sourceHead,
			TargetCommitHash: st.targetHead,
			MergeGatesReport: rep,
		}, dag.TreeMergeResult{}, "", nil, nil
	}

	ineligible, eligErr := governance.ResolveApproverEligibility(st.graph, st.sourceHead, st.targetHead, st.commitMeta)
	if eligErr != nil {
		code := dag.ErrCodeInvalidCommitGraph
		var govErr *governance.DomainError
		if errors.As(eligErr, &govErr) {
			code = govErr.Code
		}
		rep := governance.EvaluateMergeGates(buildGateInputsFromState(st, nil, nil, nil, code, s.requiredCheckTypes()))
		return MergeGatesReport{
			PRID:             st.prRow.ID,
			PRStatus:         st.prRow.Status,
			HeadCommitHash:   st.sourceHead,
			TargetCommitHash: st.targetHead,
			LCACommitHash:    lcaHash,
			MergeGatesReport: rep,
		}, dag.TreeMergeResult{}, lcaHash, nil, nil
	}

	lcaSnap, srcSnap, tgtSnap, err := s.loadThreeSnapshots(ctx, orgID, repoID, lcaHash, st.sourceHead, st.targetHead)
	if err != nil {
		return MergeGatesReport{}, dag.TreeMergeResult{}, "", nil, err
	}

	mergeRes, mergeErr := dag.ThreeWayMergeTrees(
		lcaSnap.docs, srcSnap.docs, tgtSnap.docs,
		lcaSnap.rules, srcSnap.rules, tgtSnap.rules,
		lcaSnap.rulesYAML, srcSnap.rulesYAML, tgtSnap.rulesYAML,
	)
	if mergeErr != nil {
		code := dag.ErrCodeInvalidCommitGraph
		var domErr *dag.DomainError
		if errors.As(mergeErr, &domErr) {
			code = domErr.Code
		}
		rep := governance.EvaluateMergeGates(buildGateInputsFromState(st, nil, ineligible, nil, code, s.requiredCheckTypes()))
		return MergeGatesReport{
			PRID:             st.prRow.ID,
			PRStatus:         st.prRow.Status,
			HeadCommitHash:   st.sourceHead,
			TargetCommitHash: st.targetHead,
			LCACommitHash:    lcaHash,
			MergeGatesReport: rep,
		}, dag.TreeMergeResult{}, lcaHash, nil, nil
	}

	var diff dag.RepoDiff
	if mergeRes.HasConflicts() {
		diff, err = dag.DiffTrees(lcaSnap.docs, srcSnap.docs, lcaSnap.rules, srcSnap.rules)
	} else {
		diff, err = dag.DiffTrees(tgtSnap.docs, mergeRes.Documents, tgtSnap.rules, mergeRes.Rules)
	}
	if err != nil {
		return MergeGatesReport{}, dag.TreeMergeResult{}, "", nil, mapDomainError(err)
	}
	substantive := governance.ExtractSubstantiveChanges(diff)

	rep := governance.EvaluateMergeGates(buildGateInputsFromState(st, substantive, ineligible, mergeRes.Conflicts, "", s.requiredCheckTypes()))
	return MergeGatesReport{
		PRID:             st.prRow.ID,
		PRStatus:         st.prRow.Status,
		HeadCommitHash:   st.sourceHead,
		TargetCommitHash: st.targetHead,
		LCACommitHash:    lcaHash,
		MergeGatesReport: rep,
	}, mergeRes, lcaHash, substantive, nil
}
