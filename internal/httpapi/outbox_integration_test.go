package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type stubRAGAnalyzer struct {
	mu sync.Mutex
	fn func(ctx context.Context, in pr.RAGAnalysisInput) (pr.RAGAnalysisResult, error)
}

func (s *stubRAGAnalyzer) Analyze(ctx context.Context, in pr.RAGAnalysisInput) (pr.RAGAnalysisResult, error) {
	s.mu.Lock()
	fn := s.fn
	s.mu.Unlock()
	if fn == nil {
		return pr.RAGAnalysisResult{
			Status:   pr.CheckStatusPassed,
			Findings: []pr.CheckFinding{},
			Summary:  "stub no-op",
		}, nil
	}
	return fn(ctx, in)
}

func (s *stubRAGAnalyzer) set(fn func(ctx context.Context, in pr.RAGAnalysisInput) (pr.RAGAnalysisResult, error)) {
	s.mu.Lock()
	s.fn = fn
	s.mu.Unlock()
}

func newOutboxPRTestFixture(t *testing.T, analyzer *stubRAGAnalyzer) (*prTestFixture, *pgxpool.Pool, *pgxpool.Pool, *outbox.WorkerPool) {
	t.Helper()
	workerDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_WORKER_DSN"))
	superDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_SUPERUSER_DSN"))
	if workerDSN == "" || superDSN == "" {
		if os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1" {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero faltan LEXDAG_TEST_WORKER_DSN o LEXDAG_TEST_SUPERUSER_DSN")
		}
		t.Skip("omitida prueba de integración outbox+httpapi: defina LEXDAG_TEST_WORKER_DSN y LEXDAG_TEST_SUPERUSER_DSN")
	}

	f := newIntegrationFixture(t)
	ctx := context.Background()

	workerDBPool, err := postgres.NewPool(ctx, postgres.PoolConfig{
		DSN:            workerDSN,
		MaxConns:       4,
		SimpleProtocol: true,
	})
	if err != nil {
		t.Fatalf("NewPool(worker): %v", err)
	}
	t.Cleanup(workerDBPool.Close)

	superPool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: superDSN, MaxConns: 2})
	if err != nil {
		t.Fatalf("NewPool(super): %v", err)
	}
	t.Cleanup(superPool.Close)

	if _, err := superPool.Exec(ctx, `TRUNCATE TABLE outbox_jobs`); err != nil {
		t.Fatalf("truncate outbox_jobs: %v", err)
	}

	wp, err := outbox.NewWorkerPool(workerDBPool, f.kp.PrivateKey, outbox.WorkerConfig{
		WorkerID:        "httpapi-outbox-worker",
		Concurrency:     2,
		LeaseTTL:        30 * time.Second,
		BaseBackoff:     50 * time.Millisecond,
		MaxBackoff:      150 * time.Millisecond,
		JitterRatio:     0.05,
		ShutdownTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewWorkerPool: %v", err)
	}

	handler, err := pr.NewPRCheckRAGHandler(analyzer)
	if err != nil {
		t.Fatalf("NewPRCheckRAGHandler: %v", err)
	}
	if err := wp.RegisterHandler(outbox.JobTypePRCheckRAG, handler); err != nil {
		t.Fatalf("RegisterHandler: %v", err)
	}

	memStore := blobs.NewMemoryStore()
	evSvc, err := evidence.NewService(f.pool, memStore, f.kp.PrivateKey, evidence.ServiceOptions{
		MaxBytes: 256 << 10,
		Clock: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
	})
	if err != nil {
		t.Fatalf("evidence.NewService: %v", err)
	}

	prSvc, err := pr.NewService(f.pool, f.kp.PrivateKey, pr.ServiceOptions{
		Clock: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
		Outbox: outbox.NewEnqueuer(wp),
	})
	if err != nil {
		t.Fatalf("pr.NewService(outbox): %v", err)
	}

	rl := NewRateLimiter(100, 100, nil)
	srv, err := NewServer(ServerConfig{
		AllowedOrigins:     []string{testOrigin},
		CookieSecure:       false,
		EnableDocs:         true,
		MaxEvidenceBytes:   256 << 10,
		IPRateLimiter:      NewRateLimiter(1000, 1000, nil),
		PreAuthIPLimiter:   NewRateLimiter(1000, 1000, nil),
		PrincipalLimiter:   NewRateLimiter(1000, 1000, nil),
		ParseRateLimiter:   NewRateLimiter(1000, 1000, nil),
		ChecksRetryLimiter: rl,
	}, f.authSvc, f.repoSvc, evSvc, prSvc)
	if err != nil {
		t.Fatalf("NewServer(outbox): %v", err)
	}

	pf := &prTestFixture{
		integrationFixture: f,
		evSvc:              evSvc,
		prSvc:              prSvc,
		prSrv:              srv,
		retryLimiter:       rl,
	}
	return pf, workerDBPool, superPool, wp
}

func waitForCheckStatus(t *testing.T, pf *prTestFixture, orgID, repoID, prID string, cookie *http.Cookie, checkType, wantStatus string) pr.CheckSummary {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		rec := pf.doJSON(t, http.MethodGet, "/api/v1/orgs/"+orgID+"/repos/"+repoID+"/prs/"+prID+"/checks", nil, "", cookie, false)
		if rec.Code == http.StatusOK {
			var snap pr.PRChecksSnapshot
			if err := json.Unmarshal(rec.Body.Bytes(), &snap); err == nil {
				for _, ch := range snap.Checks {
					if ch.CheckType == checkType && ch.Status == wantStatus {
						return ch
					}
				}
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("timeout esperando %s=%s en PR %s", checkType, wantStatus, prID)
	return pr.CheckSummary{}
}

func TestRF7AndRF8_OutboxEndToEndAndMultiTenantIsolation(t *testing.T) {
	analyzer := &stubRAGAnalyzer{}
	pf, _, superPool, wp := newOutboxPRTestFixture(t, analyzer)
	ctx := context.Background()

	runCtx, cancelWorker := context.WithCancel(ctx)
	workerDone := make(chan error, 1)
	go func() { workerDone <- wp.Run(runCtx) }()
	t.Cleanup(func() {
		cancelWorker()
		if err := <-workerDone; err != nil {
			t.Errorf("workerPool.Run: %v", err)
		}
	})

	orgA := pf.createOrg(t, "obx-e2e-a")
	orgB := pf.createOrg(t, "obx-e2e-b")

	ownerA, ownerAEmail := pf.createUser(t, "obx-oa", "OwnerPass123!", true)
	approverA, approverAEmail := pf.createUser(t, "obx-aa", "ApprPass123!", true)
	editorA, editorAEmail := pf.createUser(t, "obx-ea", "EditPass123!", true)
	ownerB, ownerBEmail := pf.createUser(t, "obx-ob", "OwnerBPass123!", true)
	editorB, editorBEmail := pf.createUser(t, "obx-eb", "EditBPass123!", true)

	pf.addMember(t, orgA.ID, ownerA.ID, "owner")
	pf.addMember(t, orgA.ID, approverA.ID, "approver")
	pf.addMember(t, orgA.ID, editorA.ID, "editor")
	pf.addMember(t, orgB.ID, ownerB.ID, "owner")
	pf.addMember(t, orgB.ID, editorB.ID, "editor")

	ownerACookie := pf.login(t, ownerAEmail, "OwnerPass123!")
	approverACookie := pf.login(t, approverAEmail, "ApprPass123!")
	editorACookie := pf.login(t, editorAEmail, "EditPass123!")
	ownerBCookie := pf.login(t, ownerBEmail, "OwnerBPass123!")
	editorBCookie := pf.login(t, editorBEmail, "EditBPass123!")

	repoA, genesisA := pf.createRepo(t, orgA.ID.String(), ownerACookie, "repo-obx-a")
	repoB, genesisB := pf.createRepo(t, orgB.ID.String(), ownerBCookie, "repo-obx-b")

	// Sembrar main en orgA y orgB con Noop.
	rulesV1 := sampleRulesYAML
	pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "seed-a", "main")
	seedHeadA := pf.commitBranch(t, orgA.ID.String(), repoA, "seed-a", editorACookie, genesisA, "Seed A", []string{docCSA("v1", "30"), docSLA("15")}, &rulesV1)
	seedPRA := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
		"source_branch": "seed-a",
		"title":         "Seed main A",
	}, "", editorACookie, true)
	if seedPRA.Code != http.StatusCreated {
		t.Fatalf("seed PR A: %d %s", seedPRA.Code, seedPRA.Body.String())
	}
	var seedDetailA pr.PRDetail
	_ = json.Unmarshal(seedPRA.Body.Bytes(), &seedDetailA)
	waitForCheckStatus(t, pf, orgA.ID.String(), repoA, seedDetailA.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)
	evSeedA := pf.createClauseEvidence(t, orgA.ID.String(), repoA, editorACookie, seedHeadA, "csa-cloud", "objeto", "Ev seed A")
	for _, tk := range []string{"doc:csa-cloud", "doc:sla-cloud", "rules:.lexdag/rules.yaml"} {
		rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+seedDetailA.ID.String()+"/citations", map[string]any{
			"target_key": tk, "evidence_id": evSeedA,
		}, "", editorACookie, true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("citar %s: %d %s", tk, rec.Code, rec.Body.String())
		}
	}
	if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+seedDetailA.ID.String()+"/reviews", map[string]any{
		"commit_hash": seedHeadA, "decision": "approved",
	}, "", approverACookie, true); rec.Code != http.StatusCreated {
		t.Fatalf("aprobar seed A: %d %s", rec.Code, rec.Body.String())
	}
	mSeedA := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+seedDetailA.ID.String()+"/merge", map[string]any{}, "", approverACookie, true)
	if mSeedA.Code != http.StatusOK {
		t.Fatalf("merge seed A: %d %s", mSeedA.Code, mSeedA.Body.String())
	}
	var mOutA pr.MergePRResponse
	_ = json.Unmarshal(mSeedA.Body.Bytes(), &mOutA)
	mainHeadA := mOutA.MergeCommitHash

	// PR en orgB para probar aislamiento cross-tenant en RF-8.
	pf.createBranch(t, orgB.ID.String(), repoB, editorBCookie, "feat-b", "main")
	headB := pf.commitBranch(t, orgB.ID.String(), repoB, "feat-b", editorBCookie, genesisB, "Commit B", []string{docCSA("b1", "30")}, nil)
	recPRB := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgB.ID.String()+"/repos/"+repoB+"/prs", map[string]any{
		"source_branch": "feat-b",
		"title":         "PR B",
	}, "", editorBCookie, true)
	if recPRB.Code != http.StatusCreated {
		t.Fatalf("PR B: %d %s", recPRB.Code, recPRB.Body.String())
	}
	var prB pr.PRDetail
	_ = json.Unmarshal(recPRB.Body.Bytes(), &prB)
	waitForCheckStatus(t, pf, orgB.ID.String(), repoB, prB.ID.String(), editorBCookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)

	t.Run("RF-7: Compuerta 4 fail-closed mientras rag_contradictions está pending/running/failed y retry revive dead_letter", func(t *testing.T) {
		release := make(chan struct{})
		entered := make(chan struct{}, 1)
		analyzer.set(func(_ context.Context, _ pr.RAGAnalysisInput) (pr.RAGAnalysisResult, error) {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
			return pr.RAGAnalysisResult{
				Status:   pr.CheckStatusPassed,
				Findings: []pr.CheckFinding{},
				Summary:  "sin contradicciones",
			}, nil
		})

		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-gate4", "main")
		bHead := pf.commitBranch(t, orgA.ID.String(), repoA, "feat-gate4", editorACookie, mainHeadA, "Cambio SLA", []string{docSLA("20")}, nil)

		recPR := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-gate4",
			"title":         "PR Gate 4",
		}, "", editorACookie, true)
		if recPR.Code != http.StatusCreated {
			t.Fatalf("crear PR Gate 4: %d %s", recPR.Code, recPR.Body.String())
		}
		var prDetail pr.PRDetail
		_ = json.Unmarshal(recPR.Body.Bytes(), &prDetail)

		foundPending := false
		for _, ch := range prDetail.Checks {
			if ch.CheckType == pr.CheckRAGContradictions && ch.Status == pr.CheckStatusPending {
				foundPending = true
			}
		}
		if !foundPending {
			t.Fatalf("esperaba rag_contradictions=pending al crear PR: %+v", prDetail.Checks)
		}

		// Citar y aprobar para aislar exclusivamente Compuerta 4.
		evID := pf.createClauseEvidence(t, orgA.ID.String(), repoA, editorACookie, bHead, "csa-cloud", "objeto", "Ev Gate 4")
		if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prDetail.ID.String()+"/citations", map[string]any{
			"target_key": "doc:sla-cloud:term:aviso_previo", "evidence_id": evID,
		}, "", editorACookie, true); rec.Code != http.StatusCreated {
			t.Fatalf("citar: %d %s", rec.Code, rec.Body.String())
		}
		if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prDetail.ID.String()+"/reviews", map[string]any{
			"commit_hash": bHead, "decision": "approved",
		}, "", approverACookie, true); rec.Code != http.StatusCreated {
			t.Fatalf("aprobar: %d %s", rec.Code, rec.Body.String())
		}

		// Esperar a que el worker entre (status=running).
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("timeout esperando inicio del handler RAG")
		}
		waitForCheckStatus(t, pf, orgA.ID.String(), repoA, prDetail.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusRunning)

		// Mientras está running, merge debe responder 422 MERGE_GATE_BLOCKED y gates debe ser read-only.
		gatesRec := pf.doJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prDetail.ID.String()+"/gates", nil, "", editorACookie, false)
		if gatesRec.Code != http.StatusOK {
			close(release)
			t.Fatalf("GET gates: %d %s", gatesRec.Code, gatesRec.Body.String())
		}
		var gates pr.MergeGatesReport
		_ = json.Unmarshal(gatesRec.Body.Bytes(), &gates)
		if gates.ReadyToMerge {
			close(release)
			t.Fatalf("Gate 4 no debe permitir merge mientras rag_contradictions está running: %+v", gates)
		}
		mergeBlocked := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prDetail.ID.String()+"/merge", map[string]any{}, "", approverACookie, true)
		assertProblemCode(t, mergeBlocked, http.StatusUnprocessableEntity, "MERGE_GATE_BLOCKED")

		// Liberar análisis exitoso -> merge 200 OK.
		close(release)
		waitForCheckStatus(t, pf, orgA.ID.String(), repoA, prDetail.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)

		mergeOK := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prDetail.ID.String()+"/merge", map[string]any{}, "", approverACookie, true)
		if mergeOK.Code != http.StatusOK {
			t.Fatalf("merge tras pasar rag_contradictions falló: %d %s", mergeOK.Code, mergeOK.Body.String())
		}
		var mergeOut pr.MergePRResponse
		_ = json.Unmarshal(mergeOK.Body.Bytes(), &mergeOut)
		mainHeadA = mergeOut.MergeCommitHash

		// Probar flujo dead_letter -> POST /checks/retry -> passed, y hallazgo critical -> failed.
		var shouldFail atomic.Bool
		shouldFail.Store(true)
		analyzer.set(func(_ context.Context, _ pr.RAGAnalysisInput) (pr.RAGAnalysisResult, error) {
			if shouldFail.Load() {
				return pr.RAGAnalysisResult{}, &outbox.PermanentError{Code: "MODEL_REJECTED", Detail: "fallo permanente simulado"}
			}
			return pr.RAGAnalysisResult{
				Status: pr.CheckStatusFailed,
				Findings: []pr.CheckFinding{{
					Code:     "RAG_CONTRADICTION",
					Severity: "critical",
					Message:  "contradicción detectada",
				}},
				Summary: "1 contradicción crítica",
			}, nil
		})

		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-retry", "main")
		rHead := pf.commitBranch(t, orgA.ID.String(), repoA, "feat-retry", editorACookie, mainHeadA, "Cambio SLA 25", []string{docSLA("25")}, nil)
		recRetryPR := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-retry",
			"title":         "PR Retry",
		}, "", editorACookie, true)
		if recRetryPR.Code != http.StatusCreated {
			t.Fatalf("crear PR retry: %d %s", recRetryPR.Code, recRetryPR.Body.String())
		}
		var retryPR pr.PRDetail
		_ = json.Unmarshal(recRetryPR.Body.Bytes(), &retryPR)

		waitForCheckStatus(t, pf, orgA.ID.String(), repoA, retryPR.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusError)

		// Ahora cambiar analyzer para retornar hallazgo critical y disparar POST .../checks/retry.
		shouldFail.Store(false)
		retryRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+retryPR.ID.String()+"/checks/retry", map[string]any{}, "", editorACookie, true)
		if retryRec.Code != http.StatusOK {
			t.Fatalf("POST checks/retry: %d %s", retryRec.Code, retryRec.Body.String())
		}

		chFailed := waitForCheckStatus(t, pf, orgA.ID.String(), repoA, retryPR.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusFailed)
		if chFailed.CriticalCount != 1 {
			t.Fatalf("esperaba critical_count=1, obtuve %+v", chFailed)
		}
		_ = rHead

		// Verificar que el merge sigue bloqueado cuando rag_contradictions = failed.
		blockedFailed := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+retryPR.ID.String()+"/merge", map[string]any{}, "", approverACookie, true)
		assertProblemCode(t, blockedFailed, http.StatusUnprocessableEntity, "MERGE_GATE_BLOCKED")
	})

	t.Run("RF-7: PR con conflictos de merge deja rag_contradictions=pending sin encolar trabajo", func(t *testing.T) {
		analyzer.set(nil)
		// Crear dos ramas divergentes desde mainHeadA modificando el mismo término aviso_previo.
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "conf-x", "main")
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "conf-y", "main")
		headX := pf.commitBranch(t, orgA.ID.String(), repoA, "conf-x", editorACookie, mainHeadA, "X cambia SLA", []string{docSLA("26")}, nil)
		pf.commitBranch(t, orgA.ID.String(), repoA, "conf-y", editorACookie, mainHeadA, "Y cambia SLA", []string{docSLA("28")}, nil)

		recX := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "conf-x", "title": "PR conf X",
		}, "", editorACookie, true)
		if recX.Code != http.StatusCreated {
			t.Fatalf("crear PR conf-x: %d %s", recX.Code, recX.Body.String())
		}
		var prX pr.PRDetail
		_ = json.Unmarshal(recX.Body.Bytes(), &prX)
		waitForCheckStatus(t, pf, orgA.ID.String(), repoA, prX.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)
		evX := pf.createClauseEvidence(t, orgA.ID.String(), repoA, editorACookie, headX, "sla-cloud", "disponibilidad", "Ev X")
		if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prX.ID.String()+"/citations", map[string]any{
			"target_key": "doc:sla-cloud:term:aviso_previo", "evidence_id": evX,
		}, "", editorACookie, true); rec.Code != http.StatusCreated {
			t.Fatalf("citar conf-x: %d %s", rec.Code, rec.Body.String())
		}
		if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prX.ID.String()+"/reviews", map[string]any{
			"commit_hash": headX, "decision": "approved",
		}, "", approverACookie, true); rec.Code != http.StatusCreated {
			t.Fatalf("aprobar conf-x: %d %s", rec.Code, rec.Body.String())
		}
		if mX := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prX.ID.String()+"/merge", map[string]any{}, "", approverACookie, true); mX.Code != http.StatusOK {
			t.Fatalf("merge conf-x: %d %s", mX.Code, mX.Body.String())
		}

		// Ahora abrir PR para conf-y (genera conflicto de merge 3-way).
		recY := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "conf-y", "title": "PR conf Y",
		}, "", editorACookie, true)
		if recY.Code != http.StatusCreated {
			t.Fatalf("crear PR conf-y: %d %s", recY.Code, recY.Body.String())
		}
		var prY pr.PRDetail
		_ = json.Unmarshal(recY.Body.Bytes(), &prY)
		var ragStatus string
		for _, ch := range prY.Checks {
			if ch.CheckType == pr.CheckRAGContradictions {
				ragStatus = ch.Status
			}
		}
		if ragStatus != pr.CheckStatusPending {
			t.Fatalf("esperaba rag_contradictions=pending ante conflicto, obtuve %q", ragStatus)
		}
		var jobCount int
		if err := superPool.QueryRow(ctx, `SELECT count(*) FROM outbox_jobs WHERE dedupe_key LIKE $1`, "%"+prY.ID.String()+"%").Scan(&jobCount); err != nil {
			t.Fatalf("contar jobs de prY: %v", err)
		}
		if jobCount != 0 {
			t.Fatalf("no se debía encolar job para PR con conflictos de merge; obtuve %d", jobCount)
		}
	})

	t.Run("RF-7: POST /sync sin conflictos reencola pr_check_rag para el nuevo par y completa a passed", func(t *testing.T) {
		analyzer.set(nil)
		// Crear rama base sync-a (avanza main) y rama sync-b (divergente en otro doc, sin conflicto).
		var mainHead string
		if err := postgres.WithTenantTx(ctx, pf.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			br, err := q.GetBranch(ctx, db.GetBranchParams{
				OrganizationID: orgA.ID, RepoID: uuid.MustParse(repoA), Name: "main",
			})
			if err != nil {
				return err
			}
			mainHead = br.HeadCommitHash
			return nil
		}); err != nil {
			t.Fatalf("leer main head: %v", err)
		}

		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "sync-b", "main")
		pf.commitBranch(t, orgA.ID.String(), repoA, "sync-b", editorACookie, mainHead, "B cambia CSA", []string{docCSA("sync-b", "30")}, nil)
		recPRB := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "sync-b", "title": "PR sync B",
		}, "", editorACookie, true)
		if recPRB.Code != http.StatusCreated {
			t.Fatalf("crear PR sync-b: %d %s", recPRB.Code, recPRB.Body.String())
		}
		var prSyncB pr.PRDetail
		_ = json.Unmarshal(recPRB.Body.Bytes(), &prSyncB)
		waitForCheckStatus(t, pf, orgA.ID.String(), repoA, prSyncB.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)

		// Avanzar main cambiando SLA (sin conflicto con CSA).
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "sync-a", "main")
		headSyncA := pf.commitBranch(t, orgA.ID.String(), repoA, "sync-a", editorACookie, mainHead, "A cambia SLA", []string{docSLA("29")}, nil)
		recPRA := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "sync-a", "title": "PR sync A",
		}, "", editorACookie, true)
		if recPRA.Code != http.StatusCreated {
			t.Fatalf("crear PR sync-a: %d %s", recPRA.Code, recPRA.Body.String())
		}
		var prSyncA pr.PRDetail
		_ = json.Unmarshal(recPRA.Body.Bytes(), &prSyncA)
		waitForCheckStatus(t, pf, orgA.ID.String(), repoA, prSyncA.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)
		evSyncA := pf.createClauseEvidence(t, orgA.ID.String(), repoA, editorACookie, headSyncA, "sla-cloud", "disponibilidad", "Ev sync A")
		if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prSyncA.ID.String()+"/citations", map[string]any{
			"target_key": "doc:sla-cloud:term:aviso_previo", "evidence_id": evSyncA,
		}, "", editorACookie, true); rec.Code != http.StatusCreated {
			t.Fatalf("citar sync-a: %d %s", rec.Code, rec.Body.String())
		}
		if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prSyncA.ID.String()+"/reviews", map[string]any{
			"commit_hash": headSyncA, "decision": "approved",
		}, "", approverACookie, true); rec.Code != http.StatusCreated {
			t.Fatalf("aprobar sync-a: %d %s", rec.Code, rec.Body.String())
		}
		mSyncA := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prSyncA.ID.String()+"/merge", map[string]any{}, "", approverACookie, true)
		if mSyncA.Code != http.StatusOK {
			t.Fatalf("merge sync-a: %d %s", mSyncA.Code, mSyncA.Body.String())
		}
		var mOutSyncA pr.MergePRResponse
		_ = json.Unmarshal(mSyncA.Body.Bytes(), &mOutSyncA)

		// Sincronizar prSyncB con el nuevo main: debe encolar nuevo job para (sync_commit, new_main) y pasar.
		syncRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prSyncB.ID.String()+"/sync", map[string]any{}, "", editorACookie, true)
		if syncRec.Code != http.StatusOK {
			t.Fatalf("POST /sync: %d %s", syncRec.Code, syncRec.Body.String())
		}
		var syncOut pr.SyncResult
		_ = json.Unmarshal(syncRec.Body.Bytes(), &syncOut)
		waitForCheckStatus(t, pf, orgA.ID.String(), repoA, prSyncB.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)

		expectedKey := pr.RAGCheckDedupeKey(prSyncB.ID, syncOut.CommitHash, mOutSyncA.MergeCommitHash)
		row, err := db.New(pf.pool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: orgA.ID, DedupeKey: expectedKey,
		})
		if err != nil || row.Status != outbox.StatusCompleted {
			t.Fatalf("esperaba job completado para sync (%s), obtuve: %+v err=%v", expectedKey, row, err)
		}
	})

	t.Run("RF-8: Aislamiento cross-tenant ante payload manipulado y VerifyOrgAuditChain sin PII", func(t *testing.T) {
		tamperedKey := "tampered-cross-tenant-" + uuid.NewString()
		tamperedPayload := fmt.Sprintf(`{"repo_id":%q,"pr_id":%q,"head_commit_hash":%q,"target_commit_hash":%q}`,
			repoB, prB.ID.String(), headB, genesisB)

		if err := postgres.WithTenantTx(ctx, pf.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := outbox.NewEnqueuer(wp).EnqueueTx(ctx, q, outbox.EnqueueRequest{
				OrganizationID: orgA.ID,
				JobType:        outbox.JobTypePRCheckRAG,
				DedupeKey:      tamperedKey,
				PayloadJSON:    tamperedPayload,
			}, time.Now().UTC())
			return err
		}); err != nil {
			t.Fatalf("enqueue payload manipulado: %v", err)
		}
		wp.Notify()

		// Esperar que el job pase a dead_letter con PR_NOT_FOUND sin tocar prB.
		deadline := time.Now().Add(5 * time.Second)
		var row db.OutboxJob
		for time.Now().Before(deadline) {
			r, err := db.New(pf.pool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
				OrganizationID: orgA.ID, DedupeKey: tamperedKey,
			})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("consultar job manipulado: %v", err)
			}
			if r.Status == outbox.StatusDeadLetter {
				row = r
				break
			}
			time.Sleep(40 * time.Millisecond)
		}
		if row.Status != outbox.StatusDeadLetter || row.LastErrorCode != "PR_NOT_FOUND" {
			t.Fatalf("payload manipulado debía terminar en dead_letter(PR_NOT_FOUND), obtuve: %+v", row)
		}

		// Confirmar que prB de orgB sigue intacto con rag_contradictions=passed.
		waitForCheckStatus(t, pf, orgB.ID.String(), repoB, prB.ID.String(), editorBCookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)

		// Verificar cadenas de auditoría Ed25519 en ambas organizaciones.
		if err := postgres.VerifyOrgAuditChain(ctx, pf.pool, orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgA): %v", err)
		}
		if err := postgres.VerifyOrgAuditChain(ctx, pf.pool, orgB.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgB): %v", err)
		}

		// Verificar ausencia de PII (correos) o texto contractual en audit_logs.metadata y outbox_jobs.last_error_detail.
		emails := []string{ownerAEmail, approverAEmail, editorAEmail, ownerBEmail, editorBEmail}
		for _, orgID := range []uuid.UUID{orgA.ID, orgB.ID} {
			if err := postgres.WithTenantTx(ctx, pf.pool, orgID, func(ctx context.Context, q *db.Queries) error {
				logs, err := q.ListAuditLogsByOrg(ctx, orgID)
				if err != nil {
					return err
				}
				for _, l := range logs {
					meta := strings.ToLower(string(l.Metadata))
					for _, em := range emails {
						if strings.Contains(meta, strings.ToLower(em)) {
							return fmt.Errorf("fuga de PII (%s) en audit_logs.metadata seq=%d", em, l.Seq)
						}
					}
					if strings.Contains(string(l.Metadata), "## 1.") {
						return fmt.Errorf("fuga de contenido contractual en audit_logs.metadata seq=%d", l.Seq)
					}
				}
				return nil
			}); err != nil {
				t.Fatalf("inspección PII org %s: %v", orgID, err)
			}
		}
	})
}
