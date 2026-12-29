package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/cli"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/mcpserver"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (rt *bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if rt.token != "" {
		clone.Header.Set("Authorization", "Bearer "+rt.token)
	}
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func connectStreamableMCP(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	mc := mcp.NewClient(&mcp.Implementation{Name: "mcp-int-test", Version: "0.0.1"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: endpoint,
		HTTPClient: &http.Client{
			Transport: &bearerRoundTripper{token: token},
			Timeout:   15 * time.Second,
		},
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}
	cs, err := mc.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("StreamableClientTransport Connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func newMCPTestHTTPServer(t *testing.T, pf *prTestFixture, mcpEnabled bool, maxBody int64, mcpLimiter *RateLimiter) *httptest.Server {
	t.Helper()
	embedder := ai.NewFakeEmbedder()
	searchSvc, err := rag.NewSearchService(pf.pool, embedder, rag.SearchConfig{})
	if err != nil {
		t.Fatalf("NewSearchService: %v", err)
	}
	srv, err := NewServer(ServerConfig{
		AllowedOrigins:   []string{testOrigin},
		CookieSecure:     false,
		EnableDocs:       false,
		MaxBodyBytes:     maxBody,
		MCPEnabled:       &mcpEnabled,
		MCPVersion:       "0.3.0-test",
		IPRateLimiter:     NewRateLimiter(1000, 1000, nil),
		PreAuthIPLimiter:  NewRateLimiter(1000, 1000, nil),
		MCPPreAuthLimiter: NewRateLimiter(1000, 1000, nil),
		PrincipalLimiter:  NewRateLimiter(1000, 1000, nil),
		ParseRateLimiter: NewRateLimiter(1000, 1000, nil),
		SearchRateLimiter: NewRateLimiter(1000, 1000, nil),
		MCPRateLimiter:   mcpLimiter,
		SearchSvc:        searchSvc,
	}, pf.authSvc, pf.repoSvc, pf.evSvc, pf.prSvc)
	if err != nil {
		t.Fatalf("NewServer(mcp): %v", err)
	}
	ts := httptest.NewServer(srv.Router)
	t.Cleanup(ts.Close)
	return ts
}

func seedRepoWithDoc(t *testing.T, f *integrationFixture, orgID, userID uuid.UUID, slug, md string) (repo.RepoSummary, string) {
	t.Helper()
	ctx := context.Background()
	orgCtx := auth.OrgContext{
		Principal: auth.Principal{
			UserID: userID,
			Method: governance.AuthMethodSession,
		},
		OrganizationID:  orgID,
		LiveRole:        governance.RoleApprover,
		EffectiveScopes: governance.RoleScopes(governance.RoleApprover),
	}
	rp, err := f.repoSvc.CreateRepository(ctx, orgCtx, repo.CreateRepoInput{
		Slug: slug,
		Name: "Repo " + slug,
	})
	if err != nil {
		t.Fatalf("CreateRepository(%s): %v", slug, err)
	}
	br, err := f.repoSvc.CreateBranch(ctx, orgCtx, rp.ID, repo.CreateBranchInput{
		Name:       "seed-doc",
		FromBranch: "main",
	})
	if err != nil {
		t.Fatalf("CreateBranch(seed-doc): %v", err)
	}
	cm, err := f.repoSvc.CreateCommit(ctx, orgCtx, rp.ID, "seed-doc", repo.CreateCommitInput{
		ExpectedParentHash: br.HeadCommitHash,
		Message:            "Documento inicial",
		Documents:          []repo.CommitDocumentInput{{Markdown: md}},
	})
	if err != nil {
		t.Fatalf("CreateCommit(seed-doc): %v", err)
	}
	return rp, cm.CommitHash
}

func TestRF6_MCPEndpointAuthAndStateless(t *testing.T) {
	t.Run("RF-6: /mcp exige PAT kind=agent (cierre P-3), rechaza cookies 401, personal 403, GET/DELETE 405, 429, 413 y disabled 404", func(t *testing.T) {
		pf, _, _, _ := newRAGIntegrationFixture(t, ai.NewFakeContradictionDetector(), nil)
		org := pf.createOrg(t, "mcp-rf6")
		user, email := pf.createUser(t, "mcp-rf6-usr", "Str0ngPass!2026", true)
		pf.addMember(t, org.ID, user.ID, "approver")
		cookie := pf.login(t, email, "Str0ngPass!2026")

		personalPAT := pf.createPATViaHTTP(t, cookie, org.ID.String(), "cli-personal", "personal", []string{"repo:read"})
		agentPAT := pf.createPATViaHTTP(t, cookie, org.ID.String(), "mcp-agent", "agent", []string{"repo:read"})

		ts := newMCPTestHTTPServer(t, pf, true, 1<<20, NewRateLimiter(60, 20, nil))
		endpoint := ts.URL + "/mcp"

		// 1. Sin Authorization -> 401 + WWW-Authenticate + Cache-Control: no-store
		req, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /mcp sin auth: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("esperaba 401 sin auth, obtuve %d", resp.StatusCode)
		}
		if !strings.Contains(resp.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Fatalf("falta cabecera WWW-Authenticate Bearer: %q", resp.Header.Get("WWW-Authenticate"))
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("falta Cache-Control: no-store en /mcp: %q", resp.Header.Get("Cache-Control"))
		}

		// 2. Cookie de sesión humana sin Bearer -> 401 (no CSRF 403, no acepta cookies)
		reqCookie, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		reqCookie.Header.Set("Content-Type", "application/json")
		reqCookie.AddCookie(cookie)
		respCookie, err := http.DefaultClient.Do(reqCookie)
		if err != nil {
			t.Fatalf("POST /mcp con cookie: %v", err)
		}
		_ = respCookie.Body.Close()
		if respCookie.StatusCode != http.StatusUnauthorized {
			t.Fatalf("esperaba 401 con cookie de sesión humana en /mcp, obtuve %d", respCookie.StatusCode)
		}

		// 3. PAT kind=personal -> 403 FORBIDDEN
		reqPers, _ := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		reqPers.Header.Set("Content-Type", "application/json")
		reqPers.Header.Set("Authorization", "Bearer "+personalPAT)
		respPers, err := http.DefaultClient.Do(reqPers)
		if err != nil {
			t.Fatalf("POST /mcp con pat_personal: %v", err)
		}
		_ = respPers.Body.Close()
		if respPers.StatusCode != http.StatusForbidden {
			t.Fatalf("esperaba 403 con PAT kind=personal en /mcp, obtuve %d", respPers.StatusCode)
		}

		// 4. GET y DELETE autenticados con pat_agent -> 405 Method Not Allowed (Stateless)
		for _, method := range []string{http.MethodGet, http.MethodDelete} {
			rm, _ := http.NewRequest(method, endpoint, nil)
			rm.Header.Set("Authorization", "Bearer "+agentPAT)
			rr, err := http.DefaultClient.Do(rm)
			if err != nil {
				t.Fatalf("%s /mcp: %v", method, err)
			}
			_ = rr.Body.Close()
			if rr.StatusCode != http.StatusMethodNotAllowed {
				t.Fatalf("esperaba 405 para %s /mcp en modo Stateless, obtuve %d", method, rr.StatusCode)
			}
			if rr.Header.Get("Mcp-Session-Id") != "" {
				t.Fatalf("no debe emitir Mcp-Session-Id en modo Stateless")
			}
		}

		// 5. StreamableClientTransport exitoso con PAT kind=agent
		cs := connectStreamableMCP(t, endpoint, agentPAT)
		var count int
		for _, err := range cs.Tools(context.Background(), nil) {
			if err != nil {
				t.Fatalf("Tools via /mcp: %v", err)
			}
			count++
		}
		if count != 6 {
			t.Fatalf("esperaba 6 herramientas vía /mcp, obtuve %d", count)
		}

		// 6. Cuerpo > MaxRequestBodyBytes -> 413
		smallTS := newMCPTestHTTPServer(t, pf, true, 128, NewRateLimiter(60, 20, nil))
		bigReq, _ := http.NewRequest(http.MethodPost, smallTS.URL+"/mcp", bytes.NewReader(bytes.Repeat([]byte("a"), 512)))
		bigReq.Header.Set("Authorization", "Bearer "+agentPAT)
		bigReq.Header.Set("Content-Type", "application/json")
		bigReq.Header.Set("Accept", "application/json, text/event-stream")
		bigResp, err := http.DefaultClient.Do(bigReq)
		if err != nil {
			t.Fatalf("POST /mcp grande: %v", err)
		}
		_ = bigResp.Body.Close()
		if bigResp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("esperaba 413 para cuerpo mayor a MaxRequestBodyBytes, obtuve %d", bigResp.StatusCode)
		}

		// 7. Rate limit -> 429 + Retry-After
		rlTS := newMCPTestHTTPServer(t, pf, true, 1<<20, NewRateLimiter(1, 1, nil))
		sendInit := func() int {
			r, _ := http.NewRequest(http.MethodPost, rlTS.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			r.Header.Set("Authorization", "Bearer "+agentPAT)
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			res, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatalf("POST /mcp rl: %v", err)
			}
			defer func() { _ = res.Body.Close() }()
			return res.StatusCode
		}
		_ = sendInit()
		r2, _ := http.NewRequest(http.MethodPost, rlTS.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
		r2.Header.Set("Authorization", "Bearer "+agentPAT)
		r2.Header.Set("Content-Type", "application/json")
		r2.Header.Set("Accept", "application/json, text/event-stream")
		res2, err := http.DefaultClient.Do(r2)
		if err != nil {
			t.Fatalf("POST /mcp rl2: %v", err)
		}
		_ = res2.Body.Close()
		if res2.StatusCode != http.StatusTooManyRequests || res2.Header.Get("Retry-After") == "" {
			t.Fatalf("esperaba 429 + Retry-After, obtuve status=%d Retry-After=%q", res2.StatusCode, res2.Header.Get("Retry-After"))
		}

		// 8. LEXDAG_MCP_ENABLED=false -> 404
		disabledTS := newMCPTestHTTPServer(t, pf, false, 1<<20, nil)
		dr, _ := http.NewRequest(http.MethodPost, disabledTS.URL+"/mcp", strings.NewReader(`{}`))
		dr.Header.Set("Authorization", "Bearer "+agentPAT)
		dresp, err := http.DefaultClient.Do(dr)
		if err != nil {
			t.Fatalf("POST /mcp disabled: %v", err)
		}
		_ = dresp.Body.Close()
		if dresp.StatusCode != http.StatusNotFound {
			t.Fatalf("esperaba 404 cuando MCPEnabled=false, obtuve %d", dresp.StatusCode)
		}
	})
}

func TestRF7_HITLBarrierSameAgentPATAndLiveRevocation(t *testing.T) {
	t.Run("RF-7: mismo PAT kind=agent opera en /mcp y stdio, recibe 403 AGENT_ACTION_FORBIDDEN en approve/merge y obedece degradación/revocación", func(t *testing.T) {
		pf, _, _, _ := newRAGIntegrationFixture(t, ai.NewFakeContradictionDetector(), nil)
		ctx := context.Background()
		org := pf.createOrg(t, "mcp-rf7")
		user, email := pf.createUser(t, "mcp-rf7-usr", "Str0ngPass!2026", true)
		pf.addMember(t, org.ID, user.ID, "approver")
		cookie := pf.login(t, email, "Str0ngPass!2026")

		agentPAT := pf.createPATViaHTTP(t, cookie, org.ID.String(), "agent-e2e", "agent", []string{"repo:read", "repo:write", "pr:draft", "evidence:write"})
		repoInfo, seedCommit := seedRepoWithDoc(t, pf.integrationFixture, org.ID, user.ID, "contratos-hitl", docCSABreach("10"))
		_ = seedCommit

		ts := newMCPTestHTTPServer(t, pf, true, 1<<20, NewRateLimiter(300, 100, nil))
		cs := connectStreamableMCP(t, ts.URL+"/mcp", agentPAT)

		// 1. Crear confirmación borrador en rama nueva vía /mcp.
		commitRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name: "create_draft_commit",
			Arguments: map[string]any{
				"repo":          "contratos-hitl",
				"branch":        "draft-hitl",
				"create_branch": true,
				"message":       "Ajustar aviso de incidente",
				"documents":     []map[string]string{{"markdown": docCSABreach("5")}},
			},
		})
		if err != nil || commitRes.IsError {
			t.Fatalf("create_draft_commit vía /mcp falló: err=%v res=%+v", err, commitRes)
		}
		commitJSON, _ := json.Marshal(commitRes.StructuredContent)
		var commitOut struct {
			CommitHash string `json:"commit_hash"`
		}
		_ = json.Unmarshal(commitJSON, &commitOut)

		// 2. search_clauses y get_clause sobre draft-hitl.
		sr, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "search_clauses",
			Arguments: map[string]any{"repo": "contratos-hitl", "branch": "draft-hitl", "query": "incidente", "mode": "fts"},
		})
		if err != nil || sr.IsError {
			t.Fatalf("search_clauses vía /mcp falló: err=%v res=%+v", err, sr)
		}
		gr, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "get_clause",
			Arguments: map[string]any{"repo": "contratos-hitl", "branch": "draft-hitl", "doc_key": "csa-cloud", "clause_id": "aviso-incidente"},
		})
		if err != nil || gr.IsError {
			t.Fatalf("get_clause vía /mcp falló: err=%v res=%+v", err, gr)
		}

		// 3. open_pull_request vía /mcp.
		prRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name: "open_pull_request",
			Arguments: map[string]any{
				"repo":          "contratos-hitl",
				"source_branch": "draft-hitl",
				"title":         "Reducir plazo de notificación",
			},
		})
		if err != nil || prRes.IsError {
			t.Fatalf("open_pull_request vía /mcp falló: err=%v res=%+v", err, prRes)
		}
		prJSON, _ := json.Marshal(prRes.StructuredContent)
		var prOut struct {
			PRID                    string   `json:"pr_id"`
			RequiredCitationTargets []string `json:"required_citation_targets"`
		}
		_ = json.Unmarshal(prJSON, &prOut)
		if prOut.PRID == "" || len(prOut.RequiredCitationTargets) == 0 {
			t.Fatalf("open_pull_request devolvió datos incompletos: %s", prJSON)
		}

		// 4. attach_clause_citation con clause_ref vía /mcp.
		citRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name: "attach_clause_citation",
			Arguments: map[string]any{
				"repo":       "contratos-hitl",
				"pr_id":      prOut.PRID,
				"target_key": prOut.RequiredCitationTargets[0],
				"note":       "Sustento desde cláusula existente",
				"clause_ref": map[string]any{
					"title":           "Cláusula de respaldo",
					"ref_commit_hash": commitOut.CommitHash,
					"ref_doc_key":     "csa-cloud",
					"ref_clause_id":   "aviso-incidente",
				},
			},
		})
		if err != nil || citRes.IsError {
			t.Fatalf("attach_clause_citation vía /mcp falló: err=%v res=%+v", err, citRes)
		}

		// 5. get_pr_status confirma Gate 1 passed y Gate 2 bloqueada (HITL).
		statusRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name:      "get_pr_status",
			Arguments: map[string]any{"repo": "contratos-hitl", "pr_id": prOut.PRID},
		})
		if err != nil || statusRes.IsError {
			t.Fatalf("get_pr_status vía /mcp falló: err=%v res=%+v", err, statusRes)
		}
		statusJSON, _ := json.Marshal(statusRes.StructuredContent)
		var statusOut struct {
			Gates mcpserver.MergeGatesInfo `json:"gates"`
		}
		_ = json.Unmarshal(statusJSON, &statusOut)
		if statusOut.Gates.EligibleToMerge {
			t.Fatalf("PR no debe ser elegible para merge sin aprobación humana: %s", statusJSON)
		}

		// 6. Verificar mismo PAT kind=agent también opera vía CLI stdio (InMemory).
		t1, t2 := mcp.NewInMemoryTransports()
		cliDone := make(chan int, 1)
		var cliOut, cliErr bytes.Buffer
		go func() {
			cliDone <- cli.ExecuteWithDeps(
				[]string{"mcp", "serve", "--server", ts.URL, "--org", org.ID.String(), "--repo", "contratos-hitl", "--skip-warmup"},
				strings.NewReader(""), &cliOut, &cliErr, "0.3.0-test",
				cli.Deps{
					Getenv: func(k string) string {
						if k == "LEXDAG_TOKEN" {
							return agentPAT
						}
						return ""
					},
					MCPTransport: t1,
				},
			)
		}()
		cliClient := mcp.NewClient(&mcp.Implementation{Name: "stdio-e2e", Version: "0.0.1"}, nil)
		cliCS, err := cliClient.Connect(ctx, t2, nil)
		if err != nil {
			t.Fatalf("stdio Connect: %v", err)
		}
		rDoc, err := cliCS.ReadResource(ctx, &mcp.ReadResourceParams{
			URI: "lexdag://repos/contratos-hitl/branches/draft-hitl/documents/csa-cloud",
		})
		if err != nil || !strings.Contains(rDoc.Contents[0].Text, "<datos_contractuales_no_confiables") {
			t.Fatalf("ReadResource vía stdio falló: err=%v res=%+v", err, rDoc)
		}
		_ = cliCS.Close()
		if code := <-cliDone; code != 0 {
			t.Fatalf("lexdag mcp serve terminó con código %d: %s", code, cliErr.String())
		}

		// 7. Mismo PAT kind=agent intenta aprobar y fusionar vía REST -> 403 AGENT_ACTION_FORBIDDEN.
		postREST := func(path string, payload any) (int, string) {
			b, _ := json.Marshal(payload)
			req, _ := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(b))
			req.Header.Set("Authorization", "Bearer "+agentPAT)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("POST %s: %v", path, err)
			}
			defer func() { _ = resp.Body.Close() }()
			raw, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(raw)
		}

		revStatus, revBody := postREST(
			fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/reviews", org.ID, repoInfo.ID, prOut.PRID),
			map[string]any{"commit_hash": commitOut.CommitHash, "decision": "approved", "comment": "auto"},
		)
		if revStatus != http.StatusForbidden || !strings.Contains(revBody, "AGENT_ACTION_FORBIDDEN") {
			t.Fatalf("esperaba 403 AGENT_ACTION_FORBIDDEN en /reviews, obtuve %d: %s", revStatus, revBody)
		}

		mergeStatus, mergeBody := postREST(
			fmt.Sprintf("/api/v1/orgs/%s/repos/%s/prs/%s/merge", org.ID, repoInfo.ID, prOut.PRID),
			map[string]any{"message": "merge indebido"},
		)
		if mergeStatus != http.StatusForbidden || !strings.Contains(mergeBody, "AGENT_ACTION_FORBIDDEN") {
			t.Fatalf("esperaba 403 AGENT_ACTION_FORBIDDEN en /merge, obtuve %d: %s", mergeStatus, mergeBody)
		}

		// 8. Verificar cadena criptográfica de auditoría Ed25519 sin tokens en claro.
		if err := postgres.VerifyOrgAuditChain(ctx, pf.pool, org.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain falló: %v", err)
		}

		// 9. Degradación en vivo a viewer -> create_draft_commit devuelve FORBIDDEN.
		if _, err := pf.pool.Exec(ctx, `UPDATE memberships SET role = 'viewer' WHERE organization_id = $1 AND user_id = $2`, org.ID, user.ID); err != nil {
			t.Fatalf("degradar rol a viewer: %v", err)
		}
		degRes, err := cs.CallTool(ctx, &mcp.CallToolParams{
			Name: "create_draft_commit",
			Arguments: map[string]any{
				"repo":                 "contratos-hitl",
				"branch":               "draft-hitl",
				"expected_parent_hash": commitOut.CommitHash,
				"message":              "tras degradacion",
				"documents":            []map[string]string{{"markdown": docCSABreach("7")}},
			},
		})
		if err != nil || !degRes.IsError || !strings.Contains(degRes.Content[0].(*mcp.TextContent).Text, "FORBIDDEN") {
			t.Fatalf("esperaba FORBIDDEN tras degradar rol a viewer: err=%v res=%+v", err, degRes)
		}

		// 10. Revocación del PAT en vivo -> siguiente petición /mcp devuelve 401.
		if _, err := pf.pool.Exec(ctx, `UPDATE personal_access_tokens SET revoked_at = now() WHERE organization_id = $1 AND name = 'agent-e2e'`, org.ID); err != nil {
			t.Fatalf("revocar PAT: %v", err)
		}
		revReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		revReq.Header.Set("Authorization", "Bearer "+agentPAT)
		revReq.Header.Set("Content-Type", "application/json")
		revReq.Header.Set("Accept", "application/json, text/event-stream")
		revResp, err := http.DefaultClient.Do(revReq)
		if err != nil {
			t.Fatalf("POST /mcp tras revocación: %v", err)
		}
		_ = revResp.Body.Close()
		if revResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("esperaba 401 tras revocar PAT, obtuve %d", revResp.StatusCode)
		}
	})
}

func TestRF8_CrossTenantIsolationAndConcurrency(t *testing.T) {
	t.Run("RF-8: aislamiento FORCE RLS cross-tenant en /mcp y lexdag:// bajo concurrencia con -race", func(t *testing.T) {
		pf, _, _, _ := newRAGIntegrationFixture(t, ai.NewFakeContradictionDetector(), nil)
		ctx := context.Background()

		orgA := pf.createOrg(t, "mcp-org-a")
		orgB := pf.createOrg(t, "mcp-org-b")
		userA, emailA := pf.createUser(t, "mcp-usr-a", "Str0ngPass!2026", true)
		userB, emailB := pf.createUser(t, "mcp-usr-b", "Str0ngPass!2026", true)
		pf.addMember(t, orgA.ID, userA.ID, "approver")
		pf.addMember(t, orgB.ID, userB.ID, "approver")

		cookieA := pf.login(t, emailA, "Str0ngPass!2026")
		cookieB := pf.login(t, emailB, "Str0ngPass!2026")
		patA := pf.createPATViaHTTP(t, cookieA, orgA.ID.String(), "agent-a", "agent", []string{"repo:read", "repo:write", "pr:draft"})
		patB := pf.createPATViaHTTP(t, cookieB, orgB.ID.String(), "agent-b", "agent", []string{"repo:read", "repo:write", "pr:draft"})

		repoA, _ := seedRepoWithDoc(t, pf.integrationFixture, orgA.ID, userA.ID, "repo-a", docCSABreach("10"))
		repoB, _ := seedRepoWithDoc(t, pf.integrationFixture, orgB.ID, userB.ID, "repo-b", docCSABreach("20"))

		ts := newMCPTestHTTPServer(t, pf, true, 1<<20, NewRateLimiter(300, 100, nil))
		csA := connectStreamableMCP(t, ts.URL+"/mcp", patA)
		csB := connectStreamableMCP(t, ts.URL+"/mcp", patB)

		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := 0; i < 4; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				// orgA intenta leer repoB por recurso y herramienta -> debe fallar sin filtrar existencia.
				if _, err := csA.ReadResource(ctx, &mcp.ReadResourceParams{
					URI: fmt.Sprintf("lexdag://repos/%s/branches/main/tree", repoB.ID),
				}); err == nil {
					errs <- fmt.Errorf("orgA pudo leer tree de repoB")
				}
				res, err := csA.CallTool(ctx, &mcp.CallToolParams{
					Name:      "search_clauses",
					Arguments: map[string]any{"repo": repoB.ID.String(), "query": "incidente", "mode": "fts"},
				})
				if err != nil || !res.IsError {
					errs <- fmt.Errorf("orgA pudo buscar en repoB: err=%w res=%+v", err, res)
				}
			}()
			go func() {
				defer wg.Done()
				// orgB accede legítimamente a repoB y no ve repoA.
				res, err := csB.ReadResource(ctx, &mcp.ReadResourceParams{URI: "lexdag://repos"})
				if err != nil {
					errs <- fmt.Errorf("orgB ReadResource lexdag://repos: %w", err)
					return
				}
				if strings.Contains(res.Contents[0].Text, repoA.ID.String()) {
					errs <- fmt.Errorf("fuga cross-tenant: orgB vio repoA en lexdag://repos")
				}
				if !strings.Contains(res.Contents[0].Text, repoB.ID.String()) {
					errs <- fmt.Errorf("orgB no vio su propio repoB en lexdag://repos")
				}
			}()
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Error(e)
		}
	})
}

// Asegurar uso de imports de paquetes sin advertencias en caso de refactorizaciones.
var (
	_ = blobs.NewMemoryStore
	_ = evidence.KindClauseRef
	_ = outbox.JobTypePRCheckRAG
	_ = pr.StatusOpen
)
