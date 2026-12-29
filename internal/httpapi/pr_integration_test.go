package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

type prTestFixture struct {
	*integrationFixture
	evSvc        *evidence.Service
	prSvc        *pr.Service
	prSrv        *Server
	retryLimiter *RateLimiter
}

func newPRTestFixture(t *testing.T, retryRateMin, retryBurst int) *prTestFixture {
	t.Helper()
	f := newIntegrationFixture(t)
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
	})
	if err != nil {
		t.Fatalf("pr.NewService: %v", err)
	}

	if retryRateMin <= 0 {
		retryRateMin = 100
	}
	if retryBurst <= 0 {
		retryBurst = 100
	}
	rl := NewRateLimiter(retryRateMin, retryBurst, nil)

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
		t.Fatalf("NewServer(pr): %v", err)
	}

	return &prTestFixture{
		integrationFixture: f,
		evSvc:              evSvc,
		prSvc:              prSvc,
		prSrv:              srv,
		retryLimiter:       rl,
	}
}

func (pf *prTestFixture) doJSON(t *testing.T, method, path string, payload any, bearer string, cookie *http.Cookie, withCSRF bool) *httptest.ResponseRecorder {
	t.Helper()
	var body []byte
	if payload != nil {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal JSON: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, strings.NewReader(string(body)))
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if withCSRF {
		req.Header.Set("Origin", testOrigin)
		req.Header.Set(CSRFHeader, CSRFHeaderValue)
	}
	rec := httptest.NewRecorder()
	pf.prSrv.Router.ServeHTTP(rec, req)
	return rec
}

func (pf *prTestFixture) createRepo(t *testing.T, orgID string, cookie *http.Cookie, slug string) (repoID string, genesisHash string) {
	t.Helper()
	rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/repos", map[string]any{
		"slug": slug,
		"name": "Repo " + slug,
	}, "", cookie, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("createRepo %s: %d %s", slug, rec.Code, rec.Body.String())
	}
	var out struct {
		ID             string `json:"id"`
		HeadCommitHash string `json:"head_commit_hash"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal repo: %v", err)
	}
	return out.ID, out.HeadCommitHash
}

func (pf *prTestFixture) createBranch(t *testing.T, orgID, repoID string, cookie *http.Cookie, name, fromBranch string) string {
	t.Helper()
	rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/repos/"+repoID+"/branches", map[string]any{
		"name":        name,
		"from_branch": fromBranch,
	}, "", cookie, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("createBranch %s: %d %s", name, rec.Code, rec.Body.String())
	}
	var out struct {
		HeadCommitHash string `json:"head_commit_hash"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal branch: %v", err)
	}
	return out.HeadCommitHash
}

func (pf *prTestFixture) commitBranch(t *testing.T, orgID, repoID, branch string, cookie *http.Cookie, parentHash, msg string, docs []string, rulesYAML *string) string {
	t.Helper()
	docInputs := make([]map[string]string, 0, len(docs))
	for _, md := range docs {
		docInputs = append(docInputs, map[string]string{"markdown": md})
	}
	payload := map[string]any{
		"expected_parent_hash": parentHash,
		"message":              msg,
		"documents":            docInputs,
	}
	if rulesYAML != nil {
		payload["rules_yaml"] = *rulesYAML
	}
	rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/repos/"+repoID+"/branches/"+branch+"/commits", payload, "", cookie, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("commitBranch %s: %d %s", branch, rec.Code, rec.Body.String())
	}
	var out struct {
		CommitHash string `json:"commit_hash"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal commit: %v", err)
	}
	return out.CommitHash
}

func (pf *prTestFixture) createClauseEvidence(t *testing.T, orgID, repoID string, cookie *http.Cookie, commitHash, docKey, clauseID, title string) string {
	t.Helper()
	rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/repos/"+repoID+"/evidence/clause-refs", map[string]any{
		"title":           title,
		"ref_commit_hash": commitHash,
		"ref_doc_key":     docKey,
		"ref_clause_id":   clauseID,
	}, "", cookie, true)
	if rec.Code != http.StatusCreated {
		t.Fatalf("createClauseEvidence: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("unmarshal evidence: %v", err)
	}
	return out.ID
}

func (pf *prTestFixture) advanceMainViaPR(t *testing.T, orgID, repoID string, editorCookie, approverCookie *http.Cookie, mainHead, branchName string, docs []string, rulesYAML *string, citeTargets []string) string {
	t.Helper()
	pf.createBranch(t, orgID, repoID, editorCookie, branchName, "main")
	bHead := pf.commitBranch(t, orgID, repoID, branchName, editorCookie, mainHead, "Cambio en "+branchName, docs, rulesYAML)

	prRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/repos/"+repoID+"/prs", map[string]any{
		"source_branch": branchName,
		"title":         "PR " + branchName,
	}, "", editorCookie, true)
	if prRec.Code != http.StatusCreated {
		t.Fatalf("crear PR %s: %d %s", branchName, prRec.Code, prRec.Body.String())
	}
	var prOut pr.PRDetail
	_ = json.Unmarshal(prRec.Body.Bytes(), &prOut)

	evID := pf.createClauseEvidence(t, orgID, repoID, editorCookie, bHead, "csa-cloud", "objeto", "Evidencia "+branchName)
	for _, tk := range citeTargets {
		cRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/repos/"+repoID+"/prs/"+prOut.ID.String()+"/citations", map[string]any{
			"target_key":  tk,
			"evidence_id": evID,
		}, "", editorCookie, true)
		if cRec.Code != http.StatusCreated {
			t.Fatalf("citar %s: %d %s", tk, cRec.Code, cRec.Body.String())
		}
	}

	rRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/repos/"+repoID+"/prs/"+prOut.ID.String()+"/reviews", map[string]any{
		"commit_hash": bHead,
		"decision":    "approved",
	}, "", approverCookie, true)
	if rRec.Code != http.StatusCreated {
		t.Fatalf("aprobar PR %s: %d %s", branchName, rRec.Code, rRec.Body.String())
	}

	mRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgID+"/repos/"+repoID+"/prs/"+prOut.ID.String()+"/merge", map[string]any{}, "", approverCookie, true)
	if mRec.Code != http.StatusOK {
		t.Fatalf("merge PR %s: %d %s", branchName, mRec.Code, mRec.Body.String())
	}
	var mOut pr.MergePRResponse
	_ = json.Unmarshal(mRec.Body.Bytes(), &mOut)
	return mOut.MergeCommitHash
}

func TestRF3ToRF8_PullRequestsSyncMergeGatesAndIsolation(t *testing.T) {
	pf := newPRTestFixture(t, 10, 3)
	ctx := context.Background()

	orgA := pf.createOrg(t, "pr-a")
	orgB := pf.createOrg(t, "pr-b")

	ownerA, ownerAEmail := pf.createUser(t, "pr-ownera", "OwnerPass123!", true)
	approverA, approverAEmail := pf.createUser(t, "pr-appra", "ApprPass123!", true)
	editorA, editorAEmail := pf.createUser(t, "pr-edita", "EditPass123!", true)
	viewerA, viewerAEmail := pf.createUser(t, "pr-viewa", "ViewPass123!", true)
	ownerB, ownerBEmail := pf.createUser(t, "pr-ownerb", "OwnerBPass123!", true)

	pf.addMember(t, orgA.ID, ownerA.ID, "owner")
	pf.addMember(t, orgA.ID, approverA.ID, "approver")
	pf.addMember(t, orgA.ID, editorA.ID, "editor")
	pf.addMember(t, orgA.ID, viewerA.ID, "viewer")
	pf.addMember(t, orgB.ID, ownerB.ID, "owner")

	ownerACookie := pf.login(t, ownerAEmail, "OwnerPass123!")
	approverACookie := pf.login(t, approverAEmail, "ApprPass123!")
	editorACookie := pf.login(t, editorAEmail, "EditPass123!")
	viewerACookie := pf.login(t, viewerAEmail, "ViewPass123!")
	ownerBCookie := pf.login(t, ownerBEmail, "OwnerBPass123!")

	agentPAT := pf.createPATViaHTTP(t, editorACookie, orgA.ID.String(), "pr-agent", "agent", []string{"repo:read", "repo:write", "pr:draft"})
	approverPersonalPAT := pf.createPATViaHTTP(t, approverACookie, orgA.ID.String(), "pr-appr-pat", "personal", []string{"repo:read", "repo:write", "pr:review", "pr:merge"})

	repoA, genesisA := pf.createRepo(t, orgA.ID.String(), ownerACookie, "repo-pr-a")
	repoB, _ := pf.createRepo(t, orgB.ID.String(), ownerBCookie, "repo-pr-b")

	// Sembrar main con csa-cloud, sla-cloud y rules.yaml usando un primer PR real.
	rulesV1 := sampleRulesYAML
	mainHead := pf.advanceMainViaPR(t, orgA.ID.String(), repoA, editorACookie, approverACookie, genesisA, "bootstrap-main", []string{docCSA("v1", "30"), docSLA("15")}, &rulesV1, []string{"doc:csa-cloud", "doc:sla-cloud", "rules:.lexdag/rules.yaml"})

	// --- RF-3: Ciclo de vida PR, validaciones y cero escrituras en GET ---
	t.Run("RF-3: Ciclo de vida PR (crear, listar, consultar, editar, cerrar, duplicado open, sin cambios) y cero escrituras en GET", func(t *testing.T) {
		// source_branch = main -> 422 VALIDATION_ERROR.
		rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "main",
			"title":         "Inválido",
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Rama sin cambios respecto a main -> 422 VALIDATION_ERROR.
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "sin-cambios", "main")
		rec = pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "sin-cambios",
			"title":         "Sin cambios",
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Rama con cambios válidos.
		pf.commitBranch(t, orgA.ID.String(), repoA, "sin-cambios", editorACookie, mainHead, "Actualiza SLA", []string{docSLA("20")}, nil)
		rec = pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "sin-cambios",
			"title":         "TITULO_SECRETO_NO_AUDITAR",
			"description":   "DESCRIPCION_SECRETA_NO_AUDITAR",
		}, agentPAT, nil, false)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear PR esperaba 201, obtuve %d: %s", rec.Code, rec.Body.String())
		}
		var created pr.PRDetail
		_ = json.Unmarshal(rec.Body.Bytes(), &created)
		if created.PRNumber != 2 || created.Status != "open" {
			t.Fatalf("PR inesperado: %+v", created.PRSummary)
		}

		// Segundo PR abierto para la misma rama -> 409 CONFLICT.
		rec = pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "sin-cambios",
			"title":         "Duplicado",
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusConflict, "CONFLICT")

		// Transición a merged vía PATCH -> 422 VALIDATION_ERROR.
		rec = pf.doJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+created.ID.String(), map[string]any{
			"status": "merged",
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Contar filas antes de GETs (debe haber cero escrituras en BD).
		var auditBefore, checksBefore int
		_ = postgres.WithTenantTx(ctx, pf.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			rows, _ := q.ListAuditLogsByOrg(ctx, orgA.ID)
			auditBefore = len(rows)
			cks, _ := q.ListPRChecksByPair(ctx, db.ListPRChecksByPairParams{
				OrganizationID: orgA.ID, RepoID: uuid.MustParse(repoA), PrID: created.ID,
				HeadCommitHash: created.HeadCommitHash, TargetCommitHash: mainHead,
			})
			checksBefore = len(cks)
			return nil
		})

		for _, suffix := range []string{"", "/diff", "/checks", "/gates", "/citations", "/reviews"} {
			rGet := pf.doJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+created.ID.String()+suffix, nil, "", viewerACookie, false)
			if rGet.Code != http.StatusOK {
				t.Fatalf("GET %s esperaba 200, obtuve %d: %s", suffix, rGet.Code, rGet.Body.String())
			}
		}
		rList := pf.doJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs?status=open&limit=10", nil, "", viewerACookie, false)
		if rList.Code != http.StatusOK {
			t.Fatalf("GET /prs esperaba 200, obtuve %d", rList.Code)
		}

		var auditAfter, checksAfter int
		_ = postgres.WithTenantTx(ctx, pf.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			rows, _ := q.ListAuditLogsByOrg(ctx, orgA.ID)
			auditAfter = len(rows)
			cks, _ := q.ListPRChecksByPair(ctx, db.ListPRChecksByPairParams{
				OrganizationID: orgA.ID, RepoID: uuid.MustParse(repoA), PrID: created.ID,
				HeadCommitHash: created.HeadCommitHash, TargetCommitHash: mainHead,
			})
			checksAfter = len(cks)
			return nil
		})
		if auditAfter != auditBefore || checksAfter != checksBefore {
			t.Fatalf("GET produjo escrituras inesperadas: audit %d->%d checks %d->%d", auditBefore, auditAfter, checksBefore, checksAfter)
		}

		// Editar y cerrar PR.
		rec = pf.doJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+created.ID.String(), map[string]any{
			"title": "Titulo actualizado",
		}, "", editorACookie, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH title esperaba 200, obtuve %d: %s", rec.Code, rec.Body.String())
		}
		rec = pf.doJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+created.ID.String(), map[string]any{
			"status": "closed",
		}, "", approverACookie, true)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH close esperaba 200, obtuve %d: %s", rec.Code, rec.Body.String())
		}
		// Editar PR cerrado -> 409 CONFLICT.
		rec = pf.doJSON(t, http.MethodPatch, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+created.ID.String(), map[string]any{
			"title": "No permitido",
		}, "", editorACookie, true)
		assertProblemCode(t, rec, http.StatusConflict, "CONFLICT")
	})

	// --- RF-4, RF-5, RF-6, RF-7: Flujo completo con sync puro, citas Gate 1, checks Gate 4, HITL y CAS ---
	t.Run("RF-4 RF-5 RF-6 RF-7: Sync puro, conflictos 409, citas Gate 1 (incl reorder), HITL reviews, degradacion de rol, CAS y atestacion", func(t *testing.T) {
		// Crear rama feat-flow desde mainHead.
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-flow", "main")
		// Cambiar preámbulo, meta (title), término y reordenar cláusulas bajo el mismo padre.
		docFlow := "---\n" +
			"doc_key: sla-cloud\n" +
			"title: Acuerdo SLA Actualizado\n" +
			"doc_type: sla\n" +
			"terms:\n" +
			"  aviso_previo:\n" +
			"    value: 20\n" +
			"    unit: days\n" +
			"---\n\n" +
			"Preámbulo actualizado.\n\n" +
			"## 1. Disponibilidad {#disponibilidad}\n\n" +
			"Disponibilidad mensual 99.9%.\n\n" +
			"## 2. Soporte {#soporte}\n\n" +
			"Soporte estándar.\n\n" +
			"## 3. Escalación {#escalacion}\n\n" +
			"Escalación técnica.\n"
		// Primero agregamos soporte y escalación en main para luego probar reordenamiento puro en feat-flow.
		mainHead = pf.advanceMainViaPR(t, orgA.ID.String(), repoA, editorACookie, approverACookie, mainHead, "seed-sla-clauses", []string{
			"---\ndoc_key: sla-cloud\ntitle: Acuerdo SLA\ndoc_type: sla\nterms:\n  aviso_previo:\n    value: 15\n    unit: days\n---\n\nPreámbulo base.\n\n## 1. Disponibilidad {#disponibilidad}\n\nDisponibilidad mensual 99.9%.\n\n## 2. Soporte {#soporte}\n\nSoporte estándar.\n\n## 3. Escalación {#escalacion}\n\nEscalación técnica.\n",
		}, nil, []string{"doc:sla-cloud:preambulo", "doc:sla-cloud:clause:soporte", "doc:sla-cloud:clause:escalacion"})

		// Reordenar Soporte y Escalación bajo raíz + editar preámbulo, título y término.
		docFlowReordered := "---\n" +
			"doc_key: sla-cloud\n" +
			"title: Acuerdo SLA Actualizado\n" +
			"doc_type: sla\n" +
			"terms:\n" +
			"  aviso_previo:\n" +
			"    value: 20\n" +
			"    unit: days\n" +
			"---\n\n" +
			"Preámbulo actualizado.\n\n" +
			"## 1. Disponibilidad {#disponibilidad}\n\n" +
			"Disponibilidad mensual 99.9%.\n\n" +
			"## 2. Escalación {#escalacion}\n\n" +
			"Escalación técnica.\n\n" +
			"## 3. Soporte {#soporte}\n\n" +
			"Soporte estándar.\n"
		_ = docFlow

		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-sync", "main")
		featHead1 := pf.commitBranch(t, orgA.ID.String(), repoA, "feat-sync", editorACookie, mainHead, "Edita SLA y reordena hermanas", []string{docFlowReordered}, nil)

		prRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-sync",
			"title":         "Cambios SLA con reorder puro",
		}, "", editorACookie, true)
		if prRec.Code != http.StatusCreated {
			t.Fatalf("crear feat-sync PR: %d %s", prRec.Code, prRec.Body.String())
		}
		var prDetail pr.PRDetail
		_ = json.Unmarshal(prRec.Body.Bytes(), &prDetail)
		prBase := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + prDetail.ID.String()

		// RF-4: Sync cuando ya está al día -> 200 idempotente (synced=false).
		sRec := pf.doJSON(t, http.MethodPost, prBase+"/sync", nil, "", editorACookie, true)
		if sRec.Code != http.StatusOK {
			t.Fatalf("sync already_up_to_date: %d %s", sRec.Code, sRec.Body.String())
		}
		var sOut pr.SyncResult
		_ = json.Unmarshal(sRec.Body.Bytes(), &sOut)
		if sOut.Synced || sOut.Status != "already_up_to_date" {
			t.Fatalf("esperaba already_up_to_date, obtuve: %+v", sOut)
		}

		// RF-6: Barreras HITL en POST /reviews.
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead1, "decision": "approved",
		}, agentPAT, nil, false), http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")

		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead1, "decision": "approved",
		}, approverPersonalPAT, nil, false), http.StatusForbidden, "HUMAN_SESSION_REQUIRED")

		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead1, "decision": "approved",
		}, "", approverACookie, false), http.StatusForbidden, "CSRF_VALIDATION_FAILED")

		// Auto-aprobación por editor (no tiene pr:review -> 403 FORBIDDEN).
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead1, "decision": "approved",
		}, "", editorACookie, true), http.StatusForbidden, "FORBIDDEN")

		// Aprobar con approver en H1 (válida temporalmente).
		rOK := pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead1, "decision": "approved", "comment": "COMENTARIO_PRIVADO_NO_AUDITAR",
		}, "", approverACookie, true)
		if rOK.Code != http.StatusCreated {
			t.Fatalf("aprobación H1 esperaba 201, obtuve %d: %s", rOK.Code, rOK.Body.String())
		}

		// Avanzar main en un documento ortogonal (csa-cloud) -> sync puro por APPROVER.
		mainHead = pf.advanceMainViaPR(t, orgA.ID.String(), repoA, editorACookie, approverACookie, mainHead, "main-ortho", []string{docCSA("v2", "35")}, nil, []string{"doc:csa-cloud:meta", "doc:csa-cloud:term:aviso_previo", "doc:csa-cloud:clause:objeto"})

		// RF-5: Como main avanzó sin correr checks para (H1, newMain), Gate 4 reporta unresolved (fail-closed).
		chRec := pf.doJSON(t, http.MethodGet, prBase+"/checks", nil, "", viewerACookie, false)
		var chSnap pr.PRChecksSnapshot
		_ = json.Unmarshal(chRec.Body.Bytes(), &chSnap)
		if chSnap.Gate4Status != "unresolved" {
			t.Fatalf("esperaba Gate4 unresolved tras avanzar main, obtuve: %+v", chSnap)
		}

		// RF-4: Sync ejecutado por approverA (0 conflictos -> commit puro is_pure_sync=true).
		sRec = pf.doJSON(t, http.MethodPost, prBase+"/sync", nil, "", approverACookie, true)
		if sRec.Code != http.StatusOK {
			t.Fatalf("sync puro esperaba 200, obtuve %d: %s", sRec.Code, sRec.Body.String())
		}
		_ = json.Unmarshal(sRec.Body.Bytes(), &sOut)
		if !sOut.Synced || !sOut.IsPureSync || sOut.CommitHash == featHead1 {
			t.Fatalf("sync puro inesperado: %+v", sOut)
		}
		featHead2 := sOut.CommitHash

		// Revisión con hash antiguo H1 -> 409 NON_FAST_FORWARD.
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead1, "decision": "approved",
		}, "", ownerACookie, true), http.StatusConflict, "NON_FAST_FORWARD")

		// RF-6: La aprobación previa sobre H1 dejó de contar tras sync a H2 (Gate 2 bloquea!).
		gRec := pf.doJSON(t, http.MethodGet, prBase+"/gates", nil, "", viewerACookie, false)
		var gRep pr.MergeGatesReport
		_ = json.Unmarshal(gRec.Body.Bytes(), &gRep)
		if gRep.Gate2.Passed {
			t.Fatalf("Gate 2 debía invalidar aprobación de H1 tras sync a H2: %+v", gRep.Gate2)
		}

		// Verificar que el reordenamiento puro (soporte/escalacion) NO exige cita en Gate 1.
		for _, tk := range gRep.Gate1.RequiredTargetKeys {
			if strings.Contains(tk, "soporte") || strings.Contains(tk, "escalacion") {
				t.Fatalf("reordenamiento puro bajo mismo padre NO debía exigir cita: %v", gRep.Gate1.RequiredTargetKeys)
			}
		}

		// RF-5: Agregar citas para meta, preambulo y term (exigidas por Gate 1).
		evID := pf.createClauseEvidence(t, orgA.ID.String(), repoA, editorACookie, featHead2, "sla-cloud", "preambulo", "Respaldo SLA")
		for _, tk := range []string{"doc:sla-cloud:meta", "doc:sla-cloud:preambulo", "doc:sla-cloud:term:aviso_previo"} {
			cRec := pf.doJSON(t, http.MethodPost, prBase+"/citations", map[string]any{
				"target_key": tk, "evidence_id": evID, "note": "NOTA_PRIVADA_NO_AUDITAR",
			}, "", editorACookie, true)
			if cRec.Code != http.StatusCreated {
				t.Fatalf("citar %s: %d %s", tk, cRec.Code, cRec.Body.String())
			}
		}
		// Duplicado -> 409 CONFLICT.
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/citations", map[string]any{
			"target_key": "doc:sla-cloud:meta", "evidence_id": evID,
		}, "", editorACookie, true), http.StatusConflict, "CONFLICT")

		// RF-6: Approver (quien ejecutó el sync puro) CONSERVA elegibilidad y puede aprobar H2!
		rOK2 := pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead2, "decision": "approved",
		}, "", approverACookie, true)
		if rOK2.Code != http.StatusCreated {
			t.Fatalf("approver debía conservar elegibilidad tras sync puro: %d %s", rOK2.Code, rOK2.Body.String())
		}

		// Degradar temporalmente a approverA -> viewer -> Gate 2 bloquea merge (422 MERGE_GATE_BLOCKED).
		pf.addMember(t, orgA.ID, approverA.ID, "viewer")
		mBlocked := pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, "", ownerACookie, true)
		assertProblemCode(t, mBlocked, http.StatusUnprocessableEntity, "MERGE_GATE_BLOCKED")
		// Restaurar approverA -> approver.
		pf.addMember(t, orgA.ID, approverA.ID, "approver")

		// Emitir changes_requested desde ownerA -> Gate 2 bloquea.
		rCR := pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead2, "decision": "changes_requested",
		}, "", ownerACookie, true)
		if rCR.Code != http.StatusCreated {
			t.Fatalf("changes_requested esperaba 201, obtuve %d: %s", rCR.Code, rCR.Body.String())
		}
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, "", ownerACookie, true), http.StatusUnprocessableEntity, "MERGE_GATE_BLOCKED")

		// ownerA reconsidera y aprueba H2.
		rReOK := pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead2, "decision": "approved",
		}, "", ownerACookie, true)
		if rReOK.Code != http.StatusCreated {
			t.Fatalf("re-aprobación ownerA: %d %s", rReOK.Code, rReOK.Body.String())
		}

		// RF-7: Barreras HITL en merge.
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, agentPAT, nil, false), http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, approverPersonalPAT, nil, false), http.StatusForbidden, "HUMAN_SESSION_REQUIRED")
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, "", approverACookie, false), http.StatusForbidden, "CSRF_VALIDATION_FAILED")

		// RF-7: Merge exitoso!
		mRec := pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, "", approverACookie, true)
		if mRec.Code != http.StatusOK {
			t.Fatalf("merge esperaba 200, obtuve %d: %s", mRec.Code, mRec.Body.String())
		}
		var mOut pr.MergePRResponse
		_ = json.Unmarshal(mRec.Body.Bytes(), &mOut)
		if !mOut.Merged || mOut.IdempotentReplay || len(mOut.MergeCommitHash) != 64 || len(mOut.GateAttestationHash) != 64 {
			t.Fatalf("respuesta merge inesperada: %+v", mOut)
		}
		mainHead = mOut.MergeCommitHash

		// Replay idempotente con sesión humana -> 200 idempotent_replay=true con mismo hash.
		mReplay := pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, "", ownerACookie, true)
		if mReplay.Code != http.StatusOK {
			t.Fatalf("merge replay esperaba 200, obtuve %d: %s", mReplay.Code, mReplay.Body.String())
		}
		var mOut2 pr.MergePRResponse
		_ = json.Unmarshal(mReplay.Body.Bytes(), &mOut2)
		if !mOut2.IdempotentReplay || mOut2.MergeCommitHash != mOut.MergeCommitHash || mOut2.GateAttestationHash != mOut.GateAttestationHash {
			t.Fatalf("replay idempotente inesperado: %+v vs %+v", mOut2, mOut)
		}

		// PAT agent/personal siguen bloqueados incluso en PR ya merged (no fuga de estado).
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, agentPAT, nil, false), http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, approverPersonalPAT, nil, false), http.StatusForbidden, "HUMAN_SESSION_REQUIRED")

		// Verificación criptográfica del commit de fusión M y recomputo de gate_attestation_hash.
		vRec := pf.doJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/commits/"+mOut.MergeCommitHash+"/verify", nil, "", viewerACookie, false)
		if vRec.Code != http.StatusOK {
			t.Fatalf("verify commit merge esperaba 200, obtuve %d: %s", vRec.Code, vRec.Body.String())
		}
		var vRep struct {
			Valid bool `json:"valid"`
		}
		_ = json.Unmarshal(vRec.Body.Bytes(), &vRep)
		if !vRep.Valid {
			t.Fatalf("commit de fusión M no superó VerifyCommit: %s", vRec.Body.String())
		}

		var attJSON []byte
		var storedHash string
		if err := postgres.WithTenantTx(ctx, pf.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			row, err := q.GetPullRequestByOrgRepoAndID(ctx, db.GetPullRequestByOrgRepoAndIDParams{
				OrganizationID: orgA.ID, RepoID: uuid.MustParse(repoA), ID: prDetail.ID,
			})
			if err != nil {
				return err
			}
			attJSON = row.GateAttestationJson
			storedHash = *row.GateAttestationHash
			return nil
		}); err != nil {
			t.Fatalf("leer gate_attestation_json: %v", err)
		}
		var attPayload governance.GateAttestationPayload
		if err := json.Unmarshal(attJSON, &attPayload); err != nil {
			t.Fatalf("unmarshal gate_attestation_json: %v", err)
		}
		recomputedHash, err := governance.HashGateAttestationV1(attPayload)
		if err != nil || recomputedHash != storedHash {
			t.Fatalf("gate_attestation_hash no coincide al recomputar: %s != %s (err=%v)", recomputedHash, storedHash, err)
		}

		// RF-5: Rate limit 429 en POST .../checks/retry sobre un PR abierto nuevo con violación term_rules.
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-rule-fail", "main")
		pf.commitBranch(t, orgA.ID.String(), repoA, "feat-rule-fail", editorACookie, mainHead, "Viola regla SLA <= CSA", []string{docSLA("90")}, nil)
		prFailRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-rule-fail",
			"title":         "PR con regla rota",
		}, "", editorACookie, true)
		var prFail pr.PRDetail
		_ = json.Unmarshal(prFailRec.Body.Bytes(), &prFail)
		prFailBase := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + prFail.ID.String()

		// Confirmar Gate 4 failed por term_rules.
		chFailRec := pf.doJSON(t, http.MethodGet, prFailBase+"/checks", nil, "", viewerACookie, false)
		var chFail pr.PRChecksSnapshot
		_ = json.Unmarshal(chFailRec.Body.Bytes(), &chFail)
		if chFail.Gate4Status != "failed" {
			t.Fatalf("esperaba Gate4 failed por term_rules, obtuve: %+v", chFail)
		}

		// Consumir ráfaga=3 y comprobar 429 con Retry-After.
		var lastRetry *httptest.ResponseRecorder
		for i := 0; i < 4; i++ {
			lastRetry = pf.doJSON(t, http.MethodPost, prFailBase+"/checks/retry", nil, "", editorACookie, true)
		}
		assertProblemCode(t, lastRetry, http.StatusTooManyRequests, "RATE_LIMIT_EXCEEDED")
		if lastRetry.Header().Get("Retry-After") == "" {
			t.Fatal("falta cabecera Retry-After en 429 checks/retry")
		}

		// RF-5: Verificar Gate 4 failed por dangling_refs.
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-dangling-ref", "main")
		pf.commitBranch(t, orgA.ID.String(), repoA, "feat-dangling-ref", editorACookie, mainHead, "Referencia rota", []string{
			"---\ndoc_key: doc-dangling\ntitle: Doc Dangling\ndoc_type: nda\n---\n\n## 1. Uno {#uno}\n\nVer [cláusula inexistente](#no-existe).\n",
		}, nil)
		prDangRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-dangling-ref",
			"title":         "PR con referencia rota",
		}, "", editorACookie, true)
		if prDangRec.Code != http.StatusCreated {
			t.Fatalf("crear feat-dangling-ref PR: %d %s", prDangRec.Code, prDangRec.Body.String())
		}
		var prDang pr.PRDetail
		_ = json.Unmarshal(prDangRec.Body.Bytes(), &prDang)
		chDangRec := pf.doJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prDang.ID.String()+"/checks", nil, "", viewerACookie, false)
		var chDang pr.PRChecksSnapshot
		_ = json.Unmarshal(chDangRec.Body.Bytes(), &chDang)
		if chDang.Gate4Status != "failed" {
			t.Fatalf("esperaba Gate4 failed por dangling_refs, obtuve: %+v", chDang)
		}
		foundDangFail := false
		for _, c := range chDang.Checks {
			if c.CheckType == pr.CheckDanglingRefs && c.Status == pr.CheckStatusFailed && c.CriticalCount > 0 {
				foundDangFail = true
			}
		}
		if !foundDangFail {
			t.Fatalf("esperaba check dangling_refs en estado failed con critical_count > 0: %+v", chDang.Checks)
		}
	})

	// --- RF-4: Conflicto 409 MERGE_CONFLICT con (base, ours, theirs) y carrera CAS ---
	t.Run("RF-4 RF-7: 409 MERGE_CONFLICT con (base, ours, theirs) y carrera CAS concurrente en main", func(t *testing.T) {
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "feat-conflict", "main")
		pf.commitBranch(t, orgA.ID.String(), repoA, "feat-conflict", editorACookie, mainHead, "Cambio A en CSA", []string{docCSA("rama-a", "35")}, nil)

		// Avanzar main en la misma cláusula objeto.
		mainHead = pf.advanceMainViaPR(t, orgA.ID.String(), repoA, editorACookie, approverACookie, mainHead, "main-conflict", []string{docCSA("rama-main", "35")}, nil, []string{"doc:csa-cloud:meta", "doc:csa-cloud:clause:objeto"})

		prConfRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "feat-conflict",
			"title":         "PR conflictivo",
		}, "", editorACookie, true)
		var prConf pr.PRDetail
		_ = json.Unmarshal(prConfRec.Body.Bytes(), &prConf)
		prConfBase := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + prConf.ID.String()

		syncConf := pf.doJSON(t, http.MethodPost, prConfBase+"/sync", nil, "", editorACookie, true)
		assertProblemCode(t, syncConf, http.StatusConflict, "MERGE_CONFLICT")
		var pd ProblemDetails
		_ = json.Unmarshal(syncConf.Body.Bytes(), &pd)
		if len(pd.Conflicts) == 0 || pd.Conflicts[0].Base == "" || pd.Conflicts[0].Ours == "" || pd.Conflicts[0].Theirs == "" {
			t.Fatalf("409 MERGE_CONFLICT debe incluir base/ours/theirs: %+v", pd.Conflicts)
		}

		// Merge directo también debe devolver 409 MERGE_CONFLICT.
		mergeConf := pf.doJSON(t, http.MethodPost, prConfBase+"/merge", map[string]any{}, "", approverACookie, true)
		assertProblemCode(t, mergeConf, http.StatusConflict, "MERGE_CONFLICT")

		// Carrera CAS concurrente: 2 PRs independientes listos para fusionar en main al mismo tiempo.
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "race-1", "main")
		r1Head := pf.commitBranch(t, orgA.ID.String(), repoA, "race-1", editorACookie, mainHead, "Doc race 1", []string{
			"---\ndoc_key: doc-race-1\ntitle: Race 1\ndoc_type: nda\n---\n\n## 1. Uno {#uno}\n\nTexto 1.\n",
		}, nil)
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "race-2", "main")
		r2Head := pf.commitBranch(t, orgA.ID.String(), repoA, "race-2", editorACookie, mainHead, "Doc race 2", []string{
			"---\ndoc_key: doc-race-2\ntitle: Race 2\ndoc_type: nda\n---\n\n## 1. Uno {#uno}\n\nTexto 2.\n",
		}, nil)

		prepareRacePR := func(branch, head, docKey string) string {
			pRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
				"source_branch": branch, "title": "PR " + branch,
			}, "", editorACookie, true)
			var d pr.PRDetail
			_ = json.Unmarshal(pRec.Body.Bytes(), &d)
			ev := pf.createClauseEvidence(t, orgA.ID.String(), repoA, editorACookie, head, docKey, "uno", "Ev "+branch)
			pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+d.ID.String()+"/citations", map[string]any{
				"target_key": "doc:" + docKey, "evidence_id": ev,
			}, "", editorACookie, true)
			pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+d.ID.String()+"/reviews", map[string]any{
				"commit_hash": head, "decision": "approved",
			}, "", approverACookie, true)
			return d.ID.String()
		}
		race1ID := prepareRacePR("race-1", r1Head, "doc-race-1")
		race2ID := prepareRacePR("race-2", r2Head, "doc-race-2")

		var wg sync.WaitGroup
		codes := make([]int, 2)
		bodies := make([]string, 2)
		for i, pid := range []string{race1ID, race2ID} {
			wg.Add(1)
			go func(idx int, prID string) {
				defer wg.Done()
				rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+prID+"/merge", map[string]any{}, "", approverACookie, true)
				codes[idx] = rec.Code
				bodies[idx] = rec.Body.String()
			}(i, pid)
		}
		wg.Wait()

		okCount, nffCount := 0, 0
		for i, code := range codes {
			switch code {
			case http.StatusOK:
				okCount++
			case http.StatusConflict:
				if strings.Contains(bodies[i], "NON_FAST_FORWARD") {
					nffCount++
				}
			}
		}
		if okCount != 1 || nffCount != 1 {
			t.Fatalf("carrera CAS esperada: 1x200 y 1x409 NON_FAST_FORWARD; obtuve codes=%v bodies=%v", codes, bodies)
		}

		// Carrera CAS concurrente en POST .../sync sobre la misma rama origen.
		var curMainHead string
		if err := postgres.WithTenantTx(ctx, pf.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			br, err := q.GetBranch(ctx, db.GetBranchParams{OrganizationID: orgA.ID, RepoID: uuid.MustParse(repoA), Name: "main"})
			if err != nil {
				return err
			}
			curMainHead = br.HeadCommitHash
			return nil
		}); err != nil {
			t.Fatalf("leer HEAD de main para sync-race: %v", err)
		}
		pf.createBranch(t, orgA.ID.String(), repoA, editorACookie, "sync-race", "main")
		pf.commitBranch(t, orgA.ID.String(), repoA, "sync-race", editorACookie, curMainHead, "Doc sync race", []string{
			"---\ndoc_key: doc-sync-race\ntitle: Sync Race\ndoc_type: nda\n---\n\n## 1. Uno {#uno}\n\nTexto sync.\n",
		}, nil)
		pf.advanceMainViaPR(t, orgA.ID.String(), repoA, editorACookie, approverACookie, curMainHead, "main-sync-race", []string{
			"---\ndoc_key: doc-main-sync-race\ntitle: Main Sync Race\ndoc_type: nda\n---\n\n## 1. Uno {#uno}\n\nTexto main.\n",
		}, nil, []string{"doc:doc-main-sync-race"})

		prSyncRaceRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs", map[string]any{
			"source_branch": "sync-race",
			"title":         "PR sync race",
		}, "", editorACookie, true)
		if prSyncRaceRec.Code != http.StatusCreated {
			t.Fatalf("crear sync-race PR: %d %s", prSyncRaceRec.Code, prSyncRaceRec.Body.String())
		}
		var prSyncRace pr.PRDetail
		_ = json.Unmarshal(prSyncRaceRec.Body.Bytes(), &prSyncRace)
		syncRacePath := "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + prSyncRace.ID.String() + "/sync"

		var syncWG sync.WaitGroup
		syncCodes := make([]int, 2)
		syncBodies := make([]string, 2)
		for i := 0; i < 2; i++ {
			syncWG.Add(1)
			go func(idx int) {
				defer syncWG.Done()
				rec := pf.doJSON(t, http.MethodPost, syncRacePath, nil, "", editorACookie, true)
				syncCodes[idx] = rec.Code
				syncBodies[idx] = rec.Body.String()
			}(i)
		}
		syncWG.Wait()

		syncOK, syncNFF := 0, 0
		for i, code := range syncCodes {
			switch code {
			case http.StatusOK:
				syncOK++
			case http.StatusConflict:
				if strings.Contains(syncBodies[i], "NON_FAST_FORWARD") {
					syncNFF++
				}
			}
		}
		if syncOK != 1 || syncNFF != 1 {
			t.Fatalf("carrera CAS en sync esperada: 1x200 y 1x409 NON_FAST_FORWARD; obtuve codes=%v bodies=%v", syncCodes, syncBodies)
		}
	})

	// --- RF-8: Aislamiento cross-tenant 404 anti-IDOR y cadena audit_logs Ed25519 sin PII ---
	t.Run("RF-8: Aislamiento cross-tenant 404 anti-IDOR y VerifyOrgAuditChain sin PII ni texto contractual", func(t *testing.T) {
		listRec := pf.doJSON(t, http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs?status=open", nil, "", ownerACookie, false)
		var listOut struct {
			Items []pr.PRSummary `json:"items"`
		}
		_ = json.Unmarshal(listRec.Body.Bytes(), &listOut)
		if len(listOut.Items) == 0 {
			t.Fatal("esperaba PRs abiertos en orgA")
		}
		targetPR := listOut.Items[0].ID.String()

		// ownerB intentando acceder a orgA -> 404 RESOURCE_NOT_FOUND.
		for _, tc := range []struct {
			method string
			path   string
		}{
			{http.MethodGet, "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs"},
			{http.MethodGet, "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + targetPR},
			{http.MethodGet, "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + targetPR + "/diff"},
			{http.MethodGet, "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + targetPR + "/checks"},
			{http.MethodGet, "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + targetPR + "/gates"},
			{http.MethodPost, "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + targetPR + "/sync"},
			{http.MethodPost, "/api/v1/orgs/" + orgA.ID.String() + "/repos/" + repoA + "/prs/" + targetPR + "/merge"},
		} {
			var body any
			if tc.method != http.MethodGet {
				body = map[string]any{}
			}
			rec := pf.doJSON(t, tc.method, tc.path, body, "", ownerBCookie, true)
			assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")
		}

		// Vincular evidencia real de orgB en un PR abierto de orgA -> 404 RESOURCE_NOT_FOUND.
		var genesisB string
		_ = postgres.WithTenantTx(ctx, pf.pool, orgB.ID, func(ctx context.Context, q *db.Queries) error {
			br, err := q.GetBranch(ctx, db.GetBranchParams{OrganizationID: orgB.ID, RepoID: uuid.MustParse(repoB), Name: "main"})
			if err != nil {
				return err
			}
			genesisB = br.HeadCommitHash
			return nil
		})
		pf.createBranch(t, orgB.ID.String(), repoB, ownerBCookie, "ev-b", "main")
		commitB := pf.commitBranch(t, orgB.ID.String(), repoB, "ev-b", ownerBCookie, genesisB, "Doc orgB", []string{docCSA("orgb", "30")}, nil)
		realOrgBEv := pf.createClauseEvidence(t, orgB.ID.String(), repoB, ownerBCookie, commitB, "csa-cloud", "objeto", "Evidencia orgB")
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/repos/"+repoA+"/prs/"+targetPR+"/citations", map[string]any{
			"target_key":  "doc:csa-cloud",
			"evidence_id": realOrgBEv,
		}, "", editorACookie, true), http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// Verificar cadena Ed25519 completa de audit_logs en orgA.
		if err := postgres.VerifyOrgAuditChain(ctx, pf.pool, orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgA) falló: %v", err)
		}

		// Confirmar presencia de acciones esperadas y ausencia total de textos libres/PII.
		seenActions := make(map[string]bool)
		if err := postgres.WithTenantTx(ctx, pf.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			rows, err := q.ListAuditLogsByOrg(ctx, orgA.ID)
			if err != nil {
				return err
			}
			for _, r := range rows {
				seenActions[r.Action] = true
				metaStr := string(r.Metadata)
				for _, secret := range []string{
					"TITULO_SECRETO_NO_AUDITAR",
					"DESCRIPCION_SECRETA_NO_AUDITAR",
					"COMENTARIO_PRIVADO_NO_AUDITAR",
					"NOTA_PRIVADA_NO_AUDITAR",
					ownerAEmail,
					editorAEmail,
					approverAEmail,
				} {
					if strings.Contains(metaStr, secret) {
						t.Fatalf("audit_logs.metadata filtró texto prohibido %q en acción %s", secret, r.Action)
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("inspeccionar audit_logs: %v", err)
		}

		for _, action := range []string{
			"pr.created",
			"pr.updated",
			"pr.closed",
			"pr.synced",
			"pr.citation_added",
			"pr.reviewed",
			"pr.merged",
			"auth.agent_action_forbidden",
			"auth.human_session_required",
		} {
			if !seenActions[action] {
				t.Errorf("acción esperada ausente en audit_logs: %s", action)
			}
		}
	})
}

func TestRF4_LCAErrorsOverHTTP(t *testing.T) {
	pf := newPRTestFixture(t, 10, 3)
	ctx := context.Background()

	org := pf.createOrg(t, "pr-lca-errors")
	const pw = "PasswordSegura2026!"
	owner, ownerEmail := pf.createUser(t, "pr-lca-owner", pw, true)
	pf.addMember(t, org.ID, owner.ID, "owner")
	ownerCookie := pf.login(t, ownerEmail, pw)

	emptyTreeHash, err := dag.HashTreeV1(nil, "")
	if err != nil {
		t.Fatalf("HashTreeV1 vacío: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	insertSyntheticCommit := func(repoID uuid.UUID, parents []string, msg string) string {
		t.Helper()
		ts := now.Format(time.RFC3339Nano)
		now = now.Add(time.Millisecond)
		signed, sErr := dag.SignCommit(dag.CommitPayload{
			Version:             dag.HashVersionV1,
			RepoTreeHash:        emptyTreeHash,
			ParentHashes:        parents,
			AuthorID:            owner.ID.String(),
			TimestampRFC3339UTC: ts,
			Message:             msg,
		}, pf.kp.PrivateKey)
		if sErr != nil {
			t.Fatalf("SignCommit(%s): %v", msg, sErr)
		}
		keyID := signed.KeyID
		if err := postgres.WithTenantTx(ctx, pf.pool, org.ID, func(ctx context.Context, q *db.Queries) error {
			_, insErr := q.InsertCommit(ctx, db.InsertCommitParams{
				OrganizationID:    org.ID,
				RepoID:            repoID,
				CommitHash:        signed.CommitHash,
				Version:           dag.HashVersionV1,
				RepoTreeHash:      emptyTreeHash,
				ParentHashes:      parents,
				AuthorID:          owner.ID,
				AuthoredAtRfc3339: ts,
				ServerReceivedAt:  pgtype.Timestamptz{Time: now, Valid: true},
				Message:           msg,
				SignerType:        "server",
				ServerKeyID:       &keyID,
				SignatureHex:      signed.SignatureHex,
				IsPureSync:        false,
			})
			return insErr
		}); err != nil {
			t.Fatalf("InsertCommit(%s): %v", msg, err)
		}
		return signed.CommitHash
	}

	t.Run("RF-4: 409 NO_COMMON_ANCESTOR sobre rama con commit desconectado", func(t *testing.T) {
		repoIDStr, genesis := pf.createRepo(t, org.ID.String(), ownerCookie, "repo-no-lca")
		repoID := uuid.MustParse(repoIDStr)
		pf.createBranch(t, org.ID.String(), repoIDStr, ownerCookie, "feat-orphan", "main")

		orphanHash := insertSyntheticCommit(repoID, []string{}, "Raíz desconectada")
		if err := postgres.WithTenantTx(ctx, pf.pool, org.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := q.UpdateBranchHeadCAS(ctx, db.UpdateBranchHeadCASParams{
				NewHeadCommitHash:  orphanHash,
				UpdatedAt:          pgtype.Timestamptz{Time: now, Valid: true},
				OrganizationID:     org.ID,
				RepoID:             repoID,
				Name:               "feat-orphan",
				ExpectedParentHash: genesis,
			})
			return err
		}); err != nil {
			t.Fatalf("mover feat-orphan a commit desconectado: %v", err)
		}

		rec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+org.ID.String()+"/repos/"+repoIDStr+"/prs", map[string]any{
			"source_branch": "feat-orphan",
			"title":         "PR sin ancestro común",
		}, "", ownerCookie, true)
		assertProblemCode(t, rec, http.StatusConflict, "NO_COMMON_ANCESTOR")
	})

	t.Run("RF-4: 409 MULTIPLE_LCA_DETECTED en grafo criss-cross (create, diff, sync y merge)", func(t *testing.T) {
		repoIDStr, genesis := pf.createRepo(t, org.ID.String(), ownerCookie, "repo-multi-lca")
		repoID := uuid.MustParse(repoIDStr)

		pf.createBranch(t, org.ID.String(), repoIDStr, ownerCookie, "feat-cc", "main")
		openHead := insertSyntheticCommit(repoID, []string{genesis}, "Divergencia inicial para abrir PR")
		if err := postgres.WithTenantTx(ctx, pf.pool, org.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := q.UpdateBranchHeadCAS(ctx, db.UpdateBranchHeadCASParams{
				NewHeadCommitHash:  openHead,
				UpdatedAt:          pgtype.Timestamptz{Time: now, Valid: true},
				OrganizationID:     org.ID,
				RepoID:             repoID,
				Name:               "feat-cc",
				ExpectedParentHash: genesis,
			})
			return err
		}); err != nil {
			t.Fatalf("mover feat-cc a openHead: %v", err)
		}

		prRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+org.ID.String()+"/repos/"+repoIDStr+"/prs", map[string]any{
			"source_branch": "feat-cc",
			"title":         "PR criss-cross",
		}, "", ownerCookie, true)
		if prRec.Code != http.StatusCreated {
			t.Fatalf("abrir PR criss-cross: %d %s", prRec.Code, prRec.Body.String())
		}
		var prDetail pr.PRDetail
		if err := json.Unmarshal(prRec.Body.Bytes(), &prDetail); err != nil {
			t.Fatalf("unmarshal prDetail: %v", err)
		}

		// Construir DAG criss-cross: genesis -> A, genesis -> B, X=(A,B) en main, Y=(B,A) en feat-cc.
		commitA := insertSyntheticCommit(repoID, []string{genesis}, "Rama A")
		commitB := insertSyntheticCommit(repoID, []string{genesis}, "Rama B")
		commitX := insertSyntheticCommit(repoID, []string{commitA, commitB}, "Merge X (A,B)")
		commitY := insertSyntheticCommit(repoID, []string{commitB, commitA}, "Merge Y (B,A)")

		if err := postgres.WithTenantTx(ctx, pf.pool, org.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := q.UpdateProtectedBranchHeadCAS(ctx, db.UpdateProtectedBranchHeadCASParams{
				NewHeadCommitHash:  commitX,
				UpdatedAt:          pgtype.Timestamptz{Time: now, Valid: true},
				OrganizationID:     org.ID,
				RepoID:             repoID,
				ExpectedTargetHash: genesis,
			}); err != nil {
				return err
			}
			_, err := q.UpdateBranchHeadCAS(ctx, db.UpdateBranchHeadCASParams{
				NewHeadCommitHash:  commitY,
				UpdatedAt:          pgtype.Timestamptz{Time: now, Valid: true},
				OrganizationID:     org.ID,
				RepoID:             repoID,
				Name:               "feat-cc",
				ExpectedParentHash: openHead,
			})
			return err
		}); err != nil {
			t.Fatalf("posicionar ramas en criss-cross: %v", err)
		}

		prBase := "/api/v1/orgs/" + org.ID.String() + "/repos/" + repoIDStr + "/prs/" + prDetail.ID.String()
		assertProblemCode(t, pf.doJSON(t, http.MethodGet, prBase+"/diff", nil, "", ownerCookie, false), http.StatusConflict, "MULTIPLE_LCA_DETECTED")
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/sync", nil, "", ownerCookie, true), http.StatusConflict, "MULTIPLE_LCA_DETECTED")
		assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, "", ownerCookie, true), http.StatusConflict, "MULTIPLE_LCA_DETECTED")

		// También abrir un PR nuevo desde otra rama en Y debe devolver 409 MULTIPLE_LCA_DETECTED.
		pf.createBranch(t, org.ID.String(), repoIDStr, ownerCookie, "feat-cc-2", "feat-cc")
		recNew := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+org.ID.String()+"/repos/"+repoIDStr+"/prs", map[string]any{
			"source_branch": "feat-cc-2",
			"title":         "PR nuevo en criss-cross",
		}, "", ownerCookie, true)
		assertProblemCode(t, recNew, http.StatusConflict, "MULTIPLE_LCA_DETECTED")
	})
}

func TestAUD07_ConcurrentMergeVsReviewAndCitation(t *testing.T) {
	pf := newPRTestFixture(t, 100, 100)
	org := pf.createOrg(t, "aud07-org")
	owner, ownerEmail := pf.createUser(t, "aud07-owner", "OwnerPass123!", true)
	editor, editorEmail := pf.createUser(t, "aud07-editor", "EditPass123!", true)
	approver, approverEmail := pf.createUser(t, "aud07-appr", "ApprPass123!", true)
	pf.addMember(t, org.ID, owner.ID, "owner")
	pf.addMember(t, org.ID, editor.ID, "editor")
	pf.addMember(t, org.ID, approver.ID, "approver")

	ownerCookie := pf.login(t, ownerEmail, "OwnerPass123!")
	editorCookie := pf.login(t, editorEmail, "EditPass123!")
	approverCookie := pf.login(t, approverEmail, "ApprPass123!")

	repoID, genesis := pf.createRepo(t, org.ID.String(), ownerCookie, "repo-aud07")
	pf.createBranch(t, org.ID.String(), repoID, editorCookie, "feat-lock", "main")
	featHead := pf.commitBranch(t, org.ID.String(), repoID, "feat-lock", editorCookie, genesis, "Doc lock", []string{
		"---\ndoc_key: doc-lock\ntitle: Lock\ndoc_type: nda\n---\n\n## 1. Cláusula {#uno}\n\nContenido inicial.\n",
	}, nil)

	prRec := pf.doJSON(t, http.MethodPost, "/api/v1/orgs/"+org.ID.String()+"/repos/"+repoID+"/prs", map[string]any{
		"source_branch": "feat-lock",
		"title":         "PR lock",
	}, "", editorCookie, true)
	if prRec.Code != http.StatusCreated {
		t.Fatalf("crear PR falló: %d %s", prRec.Code, prRec.Body.String())
	}
	var detail pr.PRDetail
	if err := json.Unmarshal(prRec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("unmarshal prDetail: %v", err)
	}
	ev1 := pf.createClauseEvidence(t, org.ID.String(), repoID, editorCookie, featHead, "doc-lock", "uno", "Ev 1")
	ev2 := pf.createClauseEvidence(t, org.ID.String(), repoID, editorCookie, featHead, "doc-lock", "uno", "Ev 2")
	prBase := "/api/v1/orgs/" + org.ID.String() + "/repos/" + repoID + "/prs/" + detail.ID.String()
	citRec := pf.doJSON(t, http.MethodPost, prBase+"/citations", map[string]any{
		"target_key":  "doc:doc-lock",
		"evidence_id": ev1,
	}, "", editorCookie, true)
	if citRec.Code != http.StatusCreated {
		t.Fatalf("añadir cita inicial falló: %d %s", citRec.Code, citRec.Body.String())
	}
	revRec := pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
		"commit_hash": featHead,
		"decision":    "approved",
	}, "", approverCookie, true)
	if revRec.Code != http.StatusCreated {
		t.Fatalf("añadir revisión inicial falló: %d %s", revRec.Code, revRec.Body.String())
	}

	// Carrera simultánea Merge vs CreateReview vs AddCitation.
	var (
		wg        sync.WaitGroup
		mergeRec  *httptest.ResponseRecorder
		revCode   int
		addCode   int
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		mergeRec = pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, "", approverCookie, true)
	}()
	go func() {
		defer wg.Done()
		revCode = pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
			"commit_hash": featHead,
			"decision":    "approved",
		}, "", approverCookie, true).Code
	}()
	go func() {
		defer wg.Done()
		addCode = pf.doJSON(t, http.MethodPost, prBase+"/citations", map[string]any{
			"target_key":  "doc:doc-lock",
			"evidence_id": ev2,
		}, "", editorCookie, true).Code
	}()
	wg.Wait()

	if mergeRec.Code != http.StatusOK {
		if mergeRec.Code == http.StatusConflict && strings.Contains(mergeRec.Body.String(), "NON_FAST_FORWARD") {
			// CAS esperado si CreateReview/AddCitation confirmó entre la atestación y FOR UPDATE; reintentar.
			retryRec := pf.doJSON(t, http.MethodPost, prBase+"/merge", map[string]any{}, "", approverCookie, true)
			if retryRec.Code != http.StatusOK {
				t.Fatalf("reintento de Merge tras NON_FAST_FORWARD debía devolver 200, obtuve %d (body=%s)", retryRec.Code, retryRec.Body.String())
			}
		} else {
			t.Fatalf("Merge debía completarse con 200 o 409 NON_FAST_FORWARD, obtuve %d (body=%s rev=%d add=%d)", mergeRec.Code, mergeRec.Body.String(), revCode, addCode)
		}
	}
	if revCode != http.StatusCreated && revCode != http.StatusConflict {
		t.Fatalf("CreateReview concurrente código inesperado: %d", revCode)
	}
	if addCode != http.StatusCreated && addCode != http.StatusConflict {
		t.Fatalf("AddCitation concurrente código inesperado: %d", addCode)
	}

	// Una vez fusionado, nuevas mutaciones deben rechazarse con 409 CONFLICT por FOR UPDATE.
	assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/reviews", map[string]any{
		"commit_hash": featHead,
		"decision":    "approved",
	}, "", approverCookie, true), http.StatusConflict, "CONFLICT")
	assertProblemCode(t, pf.doJSON(t, http.MethodPost, prBase+"/citations", map[string]any{
		"target_key":  "doc:doc-lock",
		"evidence_id": ev2,
	}, "", editorCookie, true), http.StatusConflict, "CONFLICT")
}
