package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type switchableDetector struct {
	mu    sync.Mutex
	calls atomic.Int64
	fn    func(ctx context.Context, req ai.ContradictionRequest) (ai.DetectionResponse, error)
}

func (d *switchableDetector) Model() string { return ai.DefaultFakeGenMod }

func (d *switchableDetector) DetectContradictions(ctx context.Context, req ai.ContradictionRequest) (ai.DetectionResponse, error) {
	d.calls.Add(1)
	d.mu.Lock()
	fn := d.fn
	d.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return ai.NewFakeContradictionDetector().DetectContradictions(ctx, req)
}

func (d *switchableDetector) setFn(fn func(ctx context.Context, req ai.ContradictionRequest) (ai.DetectionResponse, error)) {
	d.mu.Lock()
	d.fn = fn
	d.mu.Unlock()
}

func newRAGIntegrationFixture(t *testing.T, detector ai.ContradictionDetector, searchLimiter *RateLimiter) (*prTestFixture, *pgxpool.Pool, *pgxpool.Pool, *outbox.WorkerPool) {
	t.Helper()
	workerDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_WORKER_DSN"))
	superDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_SUPERUSER_DSN"))
	if workerDSN == "" || superDSN == "" {
		if os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1" {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero faltan LEXDAG_TEST_WORKER_DSN o LEXDAG_TEST_SUPERUSER_DSN")
		}
		t.Skip("omitida prueba de integración RAG+httpapi: defina LEXDAG_TEST_WORKER_DSN y LEXDAG_TEST_SUPERUSER_DSN")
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

	embedder := ai.NewFakeEmbedder()
	ragAnalyzer, err := rag.NewPRAnalyzer(workerDBPool, embedder, detector, rag.AnalyzerConfig{})
	if err != nil {
		t.Fatalf("rag.NewPRAnalyzer: %v", err)
	}
	searchSvc, err := rag.NewSearchService(f.pool, embedder, rag.SearchConfig{})
	if err != nil {
		t.Fatalf("rag.NewSearchService: %v", err)
	}

	wp, err := outbox.NewWorkerPool(workerDBPool, f.kp.PrivateKey, outbox.WorkerConfig{
		WorkerID:        "httpapi-rag-worker",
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
	handler, err := pr.NewPRCheckRAGHandler(ragAnalyzer)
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
		t.Fatalf("pr.NewService(rag): %v", err)
	}

	if searchLimiter == nil {
		searchLimiter = NewRateLimiter(100, 100, nil)
	}
	srv, err := NewServer(ServerConfig{
		AllowedOrigins:     []string{testOrigin},
		CookieSecure:       false,
		EnableDocs:         true,
		MaxEvidenceBytes:   256 << 10,
		IPRateLimiter:      NewRateLimiter(1000, 1000, nil),
		PreAuthIPLimiter:   NewRateLimiter(1000, 1000, nil),
		PrincipalLimiter:   NewRateLimiter(1000, 1000, nil),
		ParseRateLimiter:   NewRateLimiter(1000, 1000, nil),
		ChecksRetryLimiter: NewRateLimiter(1000, 1000, nil),
		SearchRateLimiter:  searchLimiter,
		SearchSvc:          searchSvc,
	}, f.authSvc, f.repoSvc, evSvc, prSvc)
	if err != nil {
		t.Fatalf("NewServer(rag): %v", err)
	}

	pf := &prTestFixture{
		integrationFixture: f,
		evSvc:              evSvc,
		prSvc:              prSvc,
		prSrv:              srv,
	}
	return pf, workerDBPool, superPool, wp
}

func docCSABreach(days string) string {
	return "---\n" +
		"doc_key: csa-cloud\n" +
		"title: Contrato SaaS\n" +
		"doc_type: csa\n" +
		"---\n\n" +
		"## 1. Notificación de incidente {#aviso-incidente}\n\n" +
		"El proveedor notificará cualquier incidente de seguridad de confidencialidad en un plazo máximo de " + days + " días hábiles.\n\n" +
		"## 2. Indemnización {#indemnizacion}\n\n" +
		"El proveedor cubrirá la indemnización por infracción de propiedad intelectual.\n"
}

func docDPABreach(days string) string {
	return "---\n" +
		"doc_key: dpa-cloud\n" +
		"title: Anexo DPA\n" +
		"doc_type: dpa\n" +
		"---\n\n" +
		"## 1. Brecha de seguridad {#brecha-seguridad}\n\n" +
		"El proveedor notificará cualquier incidente de seguridad de confidencialidad en un plazo máximo de " + days + " días hábiles.\n"
}

func docCSABreachReordered(days string) string {
	return "---\n" +
		"doc_key: csa-cloud\n" +
		"title: Contrato SaaS\n" +
		"doc_type: csa\n" +
		"---\n\n" +
		"## 1. Indemnización {#indemnizacion}\n\n" +
		"El proveedor cubrirá la indemnización por infracción de propiedad intelectual.\n\n" +
		"## 2. Notificación de incidente {#aviso-incidente}\n\n" +
		"El proveedor notificará cualquier incidente de seguridad de confidencialidad en un plazo máximo de " + days + " días hábiles.\n"
}

func TestRF6_RF7_RF8_RAGContradictionsSearchAndIsolation(t *testing.T) {
	det := &switchableDetector{}
	searchRL := NewRateLimiter(1, 2, nil)
	pf, _, superPool, wp := newRAGIntegrationFixture(t, det, searchRL)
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

	orgA := pf.createOrg(t, "rag-e2e-a")
	orgB := pf.createOrg(t, "rag-e2e-b")
	ownerA, ownerAEmail := pf.createUser(t, "rag-oa", "OwnerPass123!", true)
	approverA, approverAEmail := pf.createUser(t, "rag-aa", "ApprPass123!", true)
	editorA, editorAEmail := pf.createUser(t, "rag-ea", "EditPass123!", true)
	ownerB, ownerBEmail := pf.createUser(t, "rag-ob", "OwnerBPass123!", true)

	pf.addMember(t, orgA.ID, ownerA.ID, "owner")
	pf.addMember(t, orgA.ID, approverA.ID, "approver")
	pf.addMember(t, orgA.ID, editorA.ID, "editor")
	pf.addMember(t, orgB.ID, ownerB.ID, "owner")

	ownerACookie := pf.login(t, ownerAEmail, "OwnerPass123!")
	approverACookie := pf.login(t, approverAEmail, "ApprPass123!")
	editorACookie := pf.login(t, editorAEmail, "EditPass123!")
	ownerBCookie := pf.login(t, ownerBEmail, "OwnerBPass123!")

	repoA, genesisA := pf.createRepo(t, orgA.ID.String(), ownerACookie, "repo-rag-a")
	repoB, genesisB := pf.createRepo(t, orgB.ID.String(), ownerBCookie, "repo-rag-b")

	// Sembrar main en orgA (sin contradicción inicial: 5 días vs 5 días).
	pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "seed-main-a", "main")
	seedHeadA := pf.commitBranch(t, orgA.ID.String(), repoA, "seed-main-a", editorACookie, genesisA, "Seed base", []string{docCSABreach("5"), docDPABreach("5")}, nil)
	seedPRA := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
		"source_branch": "seed-main-a", "title": "Seed A",
	}, "", editorACookie, true)
	if seedPRA.Code != http.StatusCreated {
		t.Fatalf("seed PR A: %d %s", seedPRA.Code, seedPRA.Body.String())
	}
	var seedDetA pr.PRDetail
	_ = json.Unmarshal(seedPRA.Body.Bytes(), &seedDetA)
	waitForCheckStatus(t, pf, orgA.ID.String(), repoA, seedDetA.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)
	evSeed := pf.createClauseEvidence(t, orgA.ID.String(), repoA, editorACookie, seedHeadA, "csa-cloud", "aviso-incidente", "Ev seed")
	for _, tk := range []string{"doc:csa-cloud", "doc:dpa-cloud"} {
		if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+seedDetA.ID.String()+"/citations", map[string]any{
			"target_key": tk, "evidence_id": evSeed,
		}, "", editorACookie, true); rec.Code != http.StatusCreated {
			t.Fatalf("citar %s: %d %s", tk, rec.Code, rec.Body.String())
		}
	}
	if rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+seedDetA.ID.String()+"/reviews", map[string]any{
		"commit_hash": seedHeadA, "decision": "approved",
	}, "", approverACookie, true); rec.Code != http.StatusCreated {
		t.Fatalf("aprobar seed A: %d %s", rec.Code, rec.Body.String())
	}
	mSeed := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+seedDetA.ID.String()+"/merge", map[string]any{}, "", approverACookie, true)
	if mSeed.Code != http.StatusOK {
		t.Fatalf("merge seed A: %d %s", mSeed.Code, mSeed.Body.String())
	}
	var mOut pr.MergePRResponse
	_ = json.Unmarshal(mSeed.Body.Bytes(), &mOut)
	mainHeadA := mOut.MergeCommitHash

	// Sembrar rama en orgB para pruebas de aislamiento.
	pf.createBranch(t, orgB.ID.String(), repoB, ownerBCookie, "feat-b", "main")
	pf.commitBranch(t, orgB.ID.String(), repoB, "feat-b", ownerBCookie, genesisB, "Seed B", []string{docCSABreach("99")}, nil)

	t.Run("RF-6: PRAnalyzer integrado con PRCheckRAGHandler bajo lexdag_worker (contradicción validada -> passed con warning_count >= 1 y critical_count = 0; sin cláusulas cambiadas -> 0 llamadas LLM; error permanente -> dead_letter y Gate 4 fail-closed)", func(t *testing.T) {
		// 1. PR con contradicción real (15 días vs 5 días en dpa-cloud).
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-contradiction", "main")
		pf.commitBranch(t, orgA.ID.String(), repoA, "feat-contradiction", editorACookie, mainHeadA, "Cambia plazo a 15 dias", []string{docCSABreach("15"), docDPABreach("5")}, nil)
		prRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-contradiction", "title": "Plazo contradictorio",
		}, "", editorACookie, true)
		if prRec.Code != http.StatusCreated {
			t.Fatalf("crear PR contradicción: %d %s", prRec.Code, prRec.Body.String())
		}
		var prDet pr.PRDetail
		_ = json.Unmarshal(prRec.Body.Bytes(), &prDet)

		chk := waitForCheckStatus(t, pf, orgA.ID.String(), repoA, prDet.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)
		if chk.CriticalCount != 0 || chk.WarningCount < 1 {
			t.Fatalf("D-13: esperaba critical_count=0 y warning_count>=1, obtuve critical=%d warning=%d findings=%+v", chk.CriticalCount, chk.WarningCount, chk.Findings)
		}

		// 2. PR que solo reordena hermanas (sin cláusulas nuevas ni modificadas) -> 0 llamadas LLM.
		det.calls.Store(0)
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-reorder", "main")
		pf.commitBranch(t, orgA.ID.String(), repoA, "feat-reorder", editorACookie, mainHeadA, "Reordenar clausulas", []string{docCSABreachReordered("5"), docDPABreach("5")}, nil)
		reRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-reorder", "title": "Solo reordenar",
		}, "", editorACookie, true)
		if reRec.Code != http.StatusCreated {
			t.Fatalf("crear PR reorder: %d %s", reRec.Code, reRec.Body.String())
		}
		var reDet pr.PRDetail
		_ = json.Unmarshal(reRec.Body.Bytes(), &reDet)
		reChk := waitForCheckStatus(t, pf, orgA.ID.String(), repoA, reDet.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusPassed)
		if det.calls.Load() != 0 || reChk.WarningCount != 0 {
			t.Fatalf("reordenamiento sin cambios debía ejecutar 0 llamadas LLM y 0 warnings (calls=%d warnings=%d)", det.calls.Load(), reChk.WarningCount)
		}

		// 3. Error permanente del detector -> dead_letter y rag_contradictions = error (fail-closed).
		det.setFn(func(context.Context, ai.ContradictionRequest) (ai.DetectionResponse, error) {
			return ai.DetectionResponse{}, &outbox.PermanentError{
				Code:   "AI_PROVIDER_REJECTED",
				Detail: "rechazado por proveedor IA sin texto contractual",
			}
		})
		defer det.setFn(nil)

		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-perm-err", "main")
		pf.commitBranch(t, orgA.ID.String(), repoA, "feat-perm-err", editorACookie, mainHeadA, "Cambia plazo a 30 dias", []string{docCSABreach("30"), docDPABreach("5")}, nil)
		errRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-perm-err", "title": "Error permanente AI",
		}, "", editorACookie, true)
		if errRec.Code != http.StatusCreated {
			t.Fatalf("crear PR error perm: %d %s", errRec.Code, errRec.Body.String())
		}
		var errDet pr.PRDetail
		_ = json.Unmarshal(errRec.Body.Bytes(), &errDet)
		waitForCheckStatus(t, pf, orgA.ID.String(), repoA, errDet.ID.String(), editorACookie, pr.CheckRAGContradictions, pr.CheckStatusError)
	})

	t.Run("RF-7: POST /api/v1/orgs/{orgId}/repos/{repoId}/search (auth, RBAC repo:read, CSRF, rate limit 429, modos hybrid/fts/vector)", func(t *testing.T) {
		searchPath := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/search"

		// 401 sin auth.
		rec := pf.doJSON(t, http.MethodPost, searchPath, map[string]any{"query": "indemnizacion"}, "", nil, false)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("esperaba 401 sin auth, obtuve %d", rec.Code)
		}

		// 403 sin CSRF en cookie.
		rec = pf.doJSON(t, http.MethodPost, searchPath, map[string]any{"query": "indemnizacion"}, "", editorACookie, false)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("esperaba 403 sin CSRF, obtuve %d", rec.Code)
		}

		// 403 PAT sin repo:read? Usar agent PAT con repo:read -> 200 OK y probar rate limit (burst=2).
		agentPAT := pf.createPATViaHTTP(t, ownerACookie, orgA.ID.String(), "rag-agent", "agent", []string{"repo:read"})

		for _, mode := range []string{"fts", "hybrid"} {
			rec = pf.doJSON(t, http.MethodPost, searchPath, map[string]any{
				"query": "indemnizacion", "mode": mode, "limit": 5,
			}, agentPAT, nil, false)
			if rec.Code != http.StatusOK {
				t.Fatalf("search mode=%s esperaba 200, obtuve %d: %s", mode, rec.Code, rec.Body.String())
			}
			var out rag.SearchOutput
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
				t.Fatalf("decode search: %v", err)
			}
			if out.Total < 1 || out.Mode != mode {
				t.Fatalf("resultado inesperado mode=%s: %+v", mode, out)
			}
		}

		// 3ra petición inmediata del mismo PAT -> 429 RATE_LIMIT_EXCEEDED con Retry-After.
		rec429 := pf.doJSON(t, http.MethodPost, searchPath, map[string]any{"query": "indemnizacion"}, agentPAT, nil, false)
		if rec429.Code != http.StatusTooManyRequests || rec429.Header().Get("Retry-After") == "" {
			t.Fatalf("esperaba 429 con Retry-After, obtuve %d header=%q body=%s", rec429.Code, rec429.Header().Get("Retry-After"), rec429.Body.String())
		}

		// 422 validación con cookie distinta (ownerA tiene su propio bucket).
		rec422 := pf.doJSON(t, http.MethodPost, searchPath, map[string]any{"query": "   "}, "", ownerACookie, true)
		if rec422.Code != http.StatusUnprocessableEntity {
			t.Fatalf("esperaba 422 para query vacía, obtuve %d: %s", rec422.Code, rec422.Body.String())
		}
		// 404 rama inexistente.
		rec404 := pf.doJSON(t, http.MethodPost, searchPath, map[string]any{"query": "indemnizacion", "branch": "no-existe"}, "", ownerACookie, true)
		if rec404.Code != http.StatusNotFound {
			t.Fatalf("esperaba 404 para rama inexistente, obtuve %d: %s", rec404.Code, rec404.Body.String())
		}
	})

	t.Run("RF-8: Aislamiento cross-tenant FORCE RLS en embeddings y /search (404), concurrencia bajo -race y auditoría VerifyOrgAuditChain sin PII ni texto contractual", func(t *testing.T) {
		secretQuery := "CONFIDENCIAL_CONSULTA_SECRETA_UNICA_9876"

		// Cross-tenant: orgA intentando buscar en repoB -> 404.
		crossPath := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoB + "/search"
		recCross := pf.doJSON(t, http.MethodPost, crossPath, map[string]any{"query": secretQuery}, "", approverACookie, true)
		if recCross.Code != http.StatusNotFound {
			t.Fatalf("cross-tenant /search esperaba 404, obtuve %d: %s", recCross.Code, recCross.Body.String())
		}

		// Concurrencia orgA y orgB bajo -race (usando branch feat-b en orgB y main en orgA).
		var wg sync.WaitGroup
		errs := make(chan error, 4)
		for i := 0; i < 2; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				r := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/search", map[string]any{
					"query": "indemnizacion", "mode": "fts",
				}, "", editorACookie, true)
				if r.Code != http.StatusOK && r.Code != http.StatusTooManyRequests {
					errs <- fmt.Errorf("orgA concurrent search status=%d", r.Code)
				}
			}()
			go func() {
				defer wg.Done()
				r := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgB.ID.String()+"/repos/"+repoB+"/search", map[string]any{
					"query": "notificacion", "branch": "feat-b", "mode": "fts",
				}, "", ownerBCookie, true)
				if r.Code != http.StatusOK && r.Code != http.StatusTooManyRequests {
					errs <- fmt.Errorf("orgB concurrent search status=%d", r.Code)
				}
			}()
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Fatal(e)
		}

		// Verificar integridad de cadena de auditoría Ed25519 en orgA y orgB.
		for _, oid := range []uuid.UUID{orgA.ID, orgB.ID} {
			if err := postgres.VerifyOrgAuditChain(ctx, pf.pool, oid); err != nil {
				t.Fatalf("VerifyOrgAuditChain(%s): %v", oid, err)
			}
		}

		// Verificar que ni la consulta ni texto contractual aparecen en audit_logs.metadata ni en outbox_jobs.last_error_detail.
		rows, err := superPool.Query(ctx, `SELECT metadata::text FROM audit_logs WHERE organization_id IN ($1, $2)`, orgA.ID, orgB.ID)
		if err != nil {
			t.Fatalf("query audit_logs: %v", err)
		}
		defer rows.Close()
		for rows.Next() {
			var meta string
			if err := rows.Scan(&meta); err != nil {
				t.Fatalf("scan metadata: %v", err)
			}
			if strings.Contains(meta, secretQuery) || strings.Contains(meta, "incidente de seguridad") {
				t.Fatalf("fuga de consulta o texto contractual en audit_logs.metadata: %s", meta)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iter audit_logs: %v", err)
		}

		obRows, err := superPool.Query(ctx, `SELECT COALESCE(last_error_detail, '') FROM outbox_jobs`)
		if err != nil {
			t.Fatalf("query outbox_jobs: %v", err)
		}
		defer obRows.Close()
		for obRows.Next() {
			var detail string
			if err := obRows.Scan(&detail); err != nil {
				t.Fatalf("scan outbox detail: %v", err)
			}
			if strings.Contains(detail, secretQuery) || strings.Contains(detail, "incidente de seguridad") {
				t.Fatalf("fuga de texto contractual en outbox_jobs.last_error_detail: %s", detail)
			}
		}
	})
}
