package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const sampleValidDoc = "---\n" +
	"doc_key: csa-cloud\n" +
	"title: Acuerdo de Servicios en la Nube\n" +
	"doc_type: csa\n" +
	"terms:\n" +
	"  aviso_previo:\n" +
	"    value: 30\n" +
	"    unit: days\n" +
	"---\n\n" +
	"Texto introductorio con enlace a [límite](#limite).\n\n" +
	"## 1. Límite de responsabilidad {#limite}\n\n" +
	"El proveedor responde conforme a [inexistente](#no-existe).\n"

const sampleUnformattedDoc = "---\n" +
	"doc_key: sla-cloud\n" +
	"title: SLA\n" +
	"doc_type: sla\n" +
	"---\n\n" +
	"## 1. Disponibilidad del servicio\n\n" +
	"99.9% mensual.\n"

func TestRF7_ParseAndFormatEndpoints(t *testing.T) {
	f := newIntegrationFixture(t)
	org := f.createOrg(t, "parse")
	user, email := f.createUser(t, "parser", "ClaveSegura123!", true)
	f.addMember(t, org.ID, user.ID, "editor")

	// Crear sesión válida y PAT para probar ambos flujos.
	loginCookie := f.login(t, email, "ClaveSegura123!")
	patToken := f.createPATViaHTTP(t, loginCookie, org.ID.String(), "cli-parse", "personal", []string{"repo:read"})

	t.Run("RF-7: /parse y /format exigen auth y CSRF cuando se usa cookie", func(t *testing.T) {
		for _, path := range []string{"/api/v1/parse", "/api/v1/format"} {
			body, _ := json.Marshal(map[string]string{"markdown": sampleValidDoc})
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			f.srv.Router.ServeHTTP(rec, req)
			assertProblemCode(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")

			// Con cookie pero sin cabecera CSRF.
			reqCSRF := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
			reqCSRF.Header.Set("Content-Type", "application/json")
			reqCSRF.AddCookie(loginCookie)
			recCSRF := httptest.NewRecorder()
			f.srv.Router.ServeHTTP(recCSRF, reqCSRF)
			assertProblemCode(t, recCSRF, http.StatusForbidden, "CSRF_VALIDATION_FAILED")
		}
	})

	t.Run("RF-7: /parse devuelve estructura canónica, terms, hashes y dangling_refs y codigos exactos en error", func(t *testing.T) {
		rec := f.sendJSON(t, http.MethodPost, "/api/v1/parse", map[string]string{"markdown": sampleValidDoc}, patToken, nil, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /parse esperaba 200, obtuve %d: %s", rec.Code, rec.Body.String())
		}
		var out struct {
			Meta struct {
				DocKey  string `json:"doc_key"`
				Title   string `json:"title"`
				DocType string `json:"doc_type"`
			} `json:"meta"`
			Terms         map[string]any   `json:"terms"`
			PreambleHash  string           `json:"preamble_hash"`
			PreambleLinks []string         `json:"preamble_links"`
			DocTreeHash   string           `json:"doc_tree_hash"`
			Clauses       []map[string]any `json:"clauses"`
			DanglingRefs  []struct {
				Code         string `json:"code"`
				FromClauseID string `json:"from_clause_id"`
				TargetID     string `json:"target_id"`
			} `json:"dangling_refs"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal /parse: %v", err)
		}
		if out.Meta.DocKey != "csa-cloud" || len(out.DocTreeHash) != 64 || len(out.PreambleHash) != 64 {
			t.Fatalf("respuesta /parse incompleta: %+v", out)
		}
		if len(out.Terms) != 1 || len(out.Clauses) != 1 {
			t.Fatalf("terms/clauses inesperados: %d/%d", len(out.Terms), len(out.Clauses))
		}
		if len(out.DanglingRefs) != 1 || out.DanglingRefs[0].Code != "DANGLING_CLAUSE_REFERENCE" || out.DanglingRefs[0].TargetID != "no-existe" {
			t.Fatalf("dangling_refs inesperados: %+v", out.DanglingRefs)
		}

		// Errores estrictos del parser y terms:.
		cases := []struct {
			name     string
			markdown string
			wantCode string
		}{
			{
				name:     "sin id de cláusula",
				markdown: "---\ndoc_key: a\ntitle: A\ndoc_type: csa\n---\n\n## Sin ID\n",
				wantCode: "MISSING_CLAUSE_ID",
			},
			{
				name:     "HTML crudo",
				markdown: "---\ndoc_key: a\ntitle: A\ndoc_type: csa\n---\n\n## Uno {#uno}\n\n<div>mal</div>\n",
				wantCode: "RAW_HTML_FORBIDDEN",
			},
			{
				name:     "esquema peligroso",
				markdown: "---\ndoc_key: a\ntitle: A\ndoc_type: csa\n---\n\n## Uno {#uno}\n\n[clic](javascript:alert(1))\n",
				wantCode: "UNSAFE_LINK_SCHEME",
			},
			{
				name:     "unidad no soportada",
				markdown: "---\ndoc_key: a\ntitle: A\ndoc_type: csa\nterms:\n  x:\n    value: 10\n    unit: parsecs\n---\n\n## Uno {#uno}\n",
				wantCode: "UNSUPPORTED_TERM_UNIT",
			},
		}
		for _, tc := range cases {
			r := f.sendJSON(t, http.MethodPost, "/api/v1/parse", map[string]string{"markdown": tc.markdown}, patToken, nil, false)
			assertProblemCode(t, r, http.StatusBadRequest, tc.wantCode)
		}
	})

	t.Run("RF-7: /format es idempotente y respeta límite MaxParseBytes (413) y rate limit dedicado (429)", func(t *testing.T) {
		r1 := f.sendJSON(t, http.MethodPost, "/api/v1/format", map[string]string{"markdown": sampleUnformattedDoc}, "", loginCookie, true)
		if r1.Code != http.StatusOK {
			t.Fatalf("POST /format #1 esperaba 200, obtuve %d: %s", r1.Code, r1.Body.String())
		}
		var out1 struct {
			FormattedMarkdown string `json:"formatted_markdown"`
			Changed           bool   `json:"changed"`
		}
		if err := json.Unmarshal(r1.Body.Bytes(), &out1); err != nil {
			t.Fatalf("unmarshal /format #1: %v", err)
		}
		if !out1.Changed || !strings.Contains(out1.FormattedMarkdown, "{#disponibilidad-del-servicio}") {
			t.Fatalf("salida /format #1 inesperada: %+v", out1)
		}

		r2 := f.sendJSON(t, http.MethodPost, "/api/v1/format", map[string]string{"markdown": out1.FormattedMarkdown}, "", loginCookie, true)
		if r2.Code != http.StatusOK {
			t.Fatalf("POST /format #2 esperaba 200, obtuve %d: %s", r2.Code, r2.Body.String())
		}
		var out2 struct {
			FormattedMarkdown string `json:"formatted_markdown"`
			Changed           bool   `json:"changed"`
		}
		if err := json.Unmarshal(r2.Body.Bytes(), &out2); err != nil {
			t.Fatalf("unmarshal /format #2: %v", err)
		}
		if out2.Changed || out2.FormattedMarkdown != out1.FormattedMarkdown {
			t.Fatalf("/format no fue idempotente: %+v", out2)
		}

		// Servidor con MaxParseBytes pequeño y rate limiter dedicado estricto.
		tightSrv, err := NewServer(ServerConfig{
			AllowedOrigins:   []string{testOrigin},
			CookieSecure:     false,
			MaxBodyBytes:     1 << 20,
			MaxParseBytes:    128,
			IPRateLimiter:    NewRateLimiter(1000, 1000, nil),
			PrincipalLimiter: NewRateLimiter(1000, 1000, nil),
			ParseRateLimiter: NewRateLimiter(1, 2, nil),
		}, f.authSvc, f.repoSvc, nil, nil)
		if err != nil {
			t.Fatalf("NewServer tight: %v", err)
		}

		bigBody, _ := json.Marshal(map[string]string{"markdown": strings.Repeat("a", 256)})
		bigReq := httptest.NewRequest(http.MethodPost, "/api/v1/parse", bytes.NewReader(bigBody))
		bigReq.Header.Set("Content-Type", "application/json")
		bigReq.Header.Set("Authorization", "Bearer "+patToken)
		bigRec := httptest.NewRecorder()
		tightSrv.Router.ServeHTTP(bigRec, bigReq)
		assertProblemCode(t, bigRec, http.StatusRequestEntityTooLarge, "INVALID_REQUEST")

		okBody, _ := json.Marshal(map[string]string{"markdown": sampleUnformattedDoc})
		var lastRec *httptest.ResponseRecorder
		for i := 0; i < 3; i++ {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/format", bytes.NewReader(okBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+patToken)
			rec := httptest.NewRecorder()
			tightSrv.Router.ServeHTTP(rec, req)
			lastRec = rec
		}
		assertProblemCode(t, lastRec, http.StatusTooManyRequests, "RATE_LIMIT_EXCEEDED")
		if lastRec.Header().Get("Retry-After") == "" {
			t.Fatal("falta cabecera Retry-After en 429")
		}
	})
}
