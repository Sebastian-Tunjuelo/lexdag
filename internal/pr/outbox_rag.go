package pr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RAGAnalysisInput entrega al analizador el árbol post-merge ya validado (SPEC-14).
type RAGAnalysisInput struct {
	OrganizationID   uuid.UUID
	RepoID           uuid.UUID
	PRID             uuid.UUID
	HeadCommitHash   string
	TargetCommitHash string
	LCACommitHash    string
	TargetDocs       map[string]*clause.Document
	MergedTree       dag.TreeMergeResult
}

// RAGAnalysisResult resume el resultado del análisis RAG sobre el árbol post-merge.
type RAGAnalysisResult struct {
	Status   string         // "passed" | "failed"
	Findings []CheckFinding // en SPEC-14 solo hallazgos validados contra texto normalizado
	Summary  string
}

// RAGAnalyzer desacopla SPEC-13 (outbox) del motor RAG híbrido + LLM (SPEC-14).
type RAGAnalyzer interface {
	Analyze(ctx context.Context, in RAGAnalysisInput) (RAGAnalysisResult, error)
}

// NoopRAGAnalyzer es la implementación por defecto en SPEC-13 hasta activar SPEC-14.
type NoopRAGAnalyzer struct{}

// Analyze retorna passed sin hallazgos hasta que SPEC-14 conecte el motor RAG real.
func (NoopRAGAnalyzer) Analyze(_ context.Context, _ RAGAnalysisInput) (RAGAnalysisResult, error) {
	return RAGAnalysisResult{
		Status:   CheckStatusPassed,
		Findings: []CheckFinding{},
		Summary:  "análisis RAG en modo no-op (SPEC-13)",
	}, nil
}

// PRCheckRAGPayload contiene únicamente UUIDs y hashes SHA-256 hex (sin texto contractual ni PII).
type PRCheckRAGPayload struct {
	RepoID           uuid.UUID `json:"repo_id"`
	PRID             uuid.UUID `json:"pr_id"`
	HeadCommitHash   string    `json:"head_commit_hash"`
	TargetCommitHash string    `json:"target_commit_hash"`
}

// RAGCheckDedupeKey genera la clave de deduplicación canónica para pr_check_rag.
func RAGCheckDedupeKey(prID uuid.UUID, headHash, targetHash string) string {
	return fmt.Sprintf("pr_check:%s:%s:%s:%s", CheckRAGContradictions, prID.String(), headHash, targetHash)
}

func marshalRAGPayload(repoID, prID uuid.UUID, headHash, targetHash string) (string, error) {
	b, err := json.Marshal(PRCheckRAGPayload{
		RepoID:           repoID,
		PRID:             prID,
		HeadCommitHash:   headHash,
		TargetCommitHash: targetHash,
	})
	if err != nil {
		return "", fmt.Errorf("pr: error al serializar payload de outbox: %w", err)
	}
	return string(b), nil
}

func parseRAGPayload(raw []byte) (PRCheckRAGPayload, error) {
	var p PRCheckRAGPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return PRCheckRAGPayload{}, &outbox.PermanentError{
			Code:   "INVALID_PAYLOAD",
			Detail: "payload_json inválido para pr_check_rag",
			Err:    err,
		}
	}
	if p.RepoID == uuid.Nil || p.PRID == uuid.Nil || len(p.HeadCommitHash) != 64 || len(p.TargetCommitHash) != 64 {
		return PRCheckRAGPayload{}, &outbox.PermanentError{
			Code:   "INVALID_PAYLOAD",
			Detail: "payload_json de pr_check_rag incompleto",
		}
	}
	return p, nil
}

// PRCheckRAGHandler ejecuta el trabajo asíncrono pr_check_rag bajo el rol mínimo lexdag_worker.
type PRCheckRAGHandler struct {
	analyzer RAGAnalyzer
}

// NewPRCheckRAGHandler crea un handler para outbox.JobTypePRCheckRAG.
func NewPRCheckRAGHandler(analyzer RAGAnalyzer) (*PRCheckRAGHandler, error) {
	if analyzer == nil {
		return nil, errors.New("pr: RAGAnalyzer nulo")
	}
	return &PRCheckRAGHandler{analyzer: analyzer}, nil
}

func checkPRPairStillLive(ctx context.Context, q *db.Queries, orgID uuid.UUID, p PRCheckRAGPayload) (live bool, err error) {
	prRow, err := q.GetPullRequestByOrgRepoAndID(ctx, db.GetPullRequestByOrgRepoAndIDParams{
		OrganizationID: orgID,
		RepoID:         p.RepoID,
		ID:             p.PRID,
	})
	if err != nil {
		if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
			return false, &outbox.PermanentError{
				Code:   "PR_NOT_FOUND",
				Detail: "propuesta de cambio no encontrada en la organización del trabajo",
			}
		}
		return false, err
	}
	if prRow.Status != StatusOpen {
		return false, nil
	}
	mainBr, err := q.GetBranch(ctx, db.GetBranchParams{
		OrganizationID: orgID,
		RepoID:         p.RepoID,
		Name:           defaultBranchName,
	})
	if err != nil {
		if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	srcBr, err := q.GetBranch(ctx, db.GetBranchParams{
		OrganizationID: orgID,
		RepoID:         p.RepoID,
		Name:           prRow.SourceBranch,
	})
	if err != nil {
		if errors.Is(postgres.MapError(err), postgres.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return mainBr.HeadCommitHash == p.TargetCommitHash && srcBr.HeadCommitHash == p.HeadCommitHash, nil
}

// OnStart marca pr_checks(rag_contradictions) como running dentro de la TX tenant protegida por fencing.
func (h *PRCheckRAGHandler) OnStart(ctx context.Context, q *db.Queries, job outbox.Job, now time.Time) error {
	p, err := parseRAGPayload(job.PayloadJSON)
	if err != nil {
		return err
	}
	live, err := checkPRPairStillLive(ctx, q, job.OrganizationID, p)
	if err != nil || !live {
		return err
	}
	chk := makeComputedCheck(CheckRAGContradictions, CheckStatusRunning, nil, "análisis RAG en ejecución")
	_, err = upsertChecks(ctx, q, job.OrganizationID, p.RepoID, p.PRID, p.HeadCommitHash, p.TargetCommitHash, []computedCheck{chk}, now)
	return err
}

// Execute lee el estado del PR en una TX tenant corta, ejecuta el análisis fuera de TX y retorna applyFn.
func (h *PRCheckRAGHandler) Execute(ctx context.Context, workerPool *pgxpool.Pool, job outbox.Job) (func(ctx context.Context, q *db.Queries, now time.Time) error, error) {
	p, err := parseRAGPayload(job.PayloadJSON)
	if err != nil {
		return nil, err
	}

	var (
		stale   bool
		lcaHash string
		lcaC    db.Commit
		srcC    db.Commit
		tgtC    db.Commit
		lcaDocs []db.CommitDocument
		srcDocs []db.CommitDocument
		tgtDocs []db.CommitDocument
	)

	txErr := postgres.WithTenantTx(ctx, workerPool, job.OrganizationID, func(txCtx context.Context, q *db.Queries) error {
		live, liveErr := checkPRPairStillLive(txCtx, q, job.OrganizationID, p)
		if liveErr != nil {
			return liveErr
		}
		if !live {
			stale = true
			return nil
		}

		graph, _, gErr := loadCommitGraph(txCtx, q, job.OrganizationID, p.RepoID)
		if gErr != nil {
			return gErr
		}
		var lcaErr error
		lcaHash, lcaErr = dag.FindLCA(graph, p.HeadCommitHash, p.TargetCommitHash)
		if lcaErr != nil {
			return &outbox.PermanentError{
				Code:   "LCA_ERROR",
				Detail: outbox.SanitizeErrorDetail(lcaErr.Error()),
				Err:    lcaErr,
			}
		}

		lcaC, lcaDocs, gErr = loadRawSnapshot(txCtx, q, job.OrganizationID, p.RepoID, lcaHash)
		if gErr != nil {
			return gErr
		}
		if p.HeadCommitHash == lcaHash {
			srcC, srcDocs = lcaC, lcaDocs
		} else {
			srcC, srcDocs, gErr = loadRawSnapshot(txCtx, q, job.OrganizationID, p.RepoID, p.HeadCommitHash)
			if gErr != nil {
				return gErr
			}
		}
		switch p.TargetCommitHash {
		case lcaHash:
			tgtC, tgtDocs = lcaC, lcaDocs
		case p.HeadCommitHash:
			tgtC, tgtDocs = srcC, srcDocs
		default:
			tgtC, tgtDocs, gErr = loadRawSnapshot(txCtx, q, job.OrganizationID, p.RepoID, p.TargetCommitHash)
			if gErr != nil {
				return gErr
			}
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	if stale {
		// Omisión limpia sin tocar pr_checks del nuevo par.
		return nil, nil
	}

	lcaSnap, err := parseSnapshot(lcaC, lcaDocs)
	if err != nil {
		return nil, err
	}
	srcSnap, err := parseSnapshot(srcC, srcDocs)
	if err != nil {
		return nil, err
	}
	tgtSnap, err := parseSnapshot(tgtC, tgtDocs)
	if err != nil {
		return nil, err
	}

	mergeRes, err := dag.ThreeWayMergeTrees(
		lcaSnap.docs, srcSnap.docs, tgtSnap.docs,
		lcaSnap.rules, srcSnap.rules, tgtSnap.rules,
		lcaSnap.rulesYAML, srcSnap.rulesYAML, tgtSnap.rulesYAML,
	)
	if err != nil {
		return nil, err
	}
	if mergeRes.HasConflicts() {
		chk := makeComputedCheck(CheckRAGContradictions, CheckStatusPending, nil, "verificación pendiente por conflictos de fusión")
		return func(txCtx context.Context, q *db.Queries, now time.Time) error {
			_, upErr := upsertChecks(txCtx, q, job.OrganizationID, p.RepoID, p.PRID, p.HeadCommitHash, p.TargetCommitHash, []computedCheck{chk}, now)
			return upErr
		}, nil
	}

	res, err := h.analyzer.Analyze(ctx, RAGAnalysisInput{
		OrganizationID:   job.OrganizationID,
		RepoID:           p.RepoID,
		PRID:             p.PRID,
		HeadCommitHash:   p.HeadCommitHash,
		TargetCommitHash: p.TargetCommitHash,
		LCACommitHash:    lcaHash,
		TargetDocs:       tgtSnap.docs,
		MergedTree:       mergeRes,
	})
	if err != nil {
		return nil, err
	}

	status := strings.TrimSpace(res.Status)
	if status != CheckStatusPassed && status != CheckStatusFailed {
		return nil, fmt.Errorf("pr: estado RAG inválido %q", res.Status)
	}
	chk := makeComputedCheck(CheckRAGContradictions, status, res.Findings, outbox.SanitizeErrorDetail(res.Summary))
	// Fail-closed: si existen hallazgos críticos, nunca permitir status = 'passed'.
	if chk.status == CheckStatusPassed && chk.criticalCount > 0 {
		chk.status = CheckStatusFailed
	}

	return func(txCtx context.Context, q *db.Queries, now time.Time) error {
		live, liveErr := checkPRPairStillLive(txCtx, q, job.OrganizationID, p)
		if liveErr != nil {
			if permErr := (*outbox.PermanentError)(nil); errors.As(liveErr, &permErr) {
				return nil
			}
			return liveErr
		}
		if !live {
			return nil
		}
		_, upErr := upsertChecks(txCtx, q, job.OrganizationID, p.RepoID, p.PRID, p.HeadCommitHash, p.TargetCommitHash, []computedCheck{chk}, now)
		return upErr
	}, nil
}

// OnDeadLetter marca rag_contradictions en estado error (fail-closed) si el PR sigue vigente en la organización.
func (h *PRCheckRAGHandler) OnDeadLetter(ctx context.Context, q *db.Queries, job outbox.Job, errCode, _ string, now time.Time) error {
	p, err := parseRAGPayload(job.PayloadJSON)
	if err != nil {
		return nil
	}
	live, err := checkPRPairStillLive(ctx, q, job.OrganizationID, p)
	if err != nil {
		var permErr *outbox.PermanentError
		if errors.As(err, &permErr) {
			return nil
		}
		return err
	}
	if !live {
		return nil
	}
	summary := fmt.Sprintf("análisis RAG falló definitivamente (%s)", outbox.SanitizeErrorCode(errCode))
	chk := makeComputedCheck(CheckRAGContradictions, CheckStatusError, nil, summary)
	_, err = upsertChecks(ctx, q, job.OrganizationID, p.RepoID, p.PRID, p.HeadCommitHash, p.TargetCommitHash, []computedCheck{chk}, now)
	return err
}
