package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestRF6_CSRFProxyRateLimitAndHardening(t *testing.T) {
	allowedOrigins := []string{"http://localhost:5173", "https://app.lexdag.test"}

	t.Run("RF-6: CSRF exige Origin permitido y X-LexDAG-CSRF en escrituras con cookie", func(t *testing.T) {
		handler := RequireCSRF(allowedOrigins)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}))

		// Cookie sin Origin ni header CSRF -> 403 CSRF_VALIDATION_FAILED.
		req := httptest.NewRequest(http.MethodPost, "/api/v1/orgs/x/pats", nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "sess"})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertProblemCode(t, rec, http.StatusForbidden, "CSRF_VALIDATION_FAILED")

		// Cookie con Origin válido pero sin X-LexDAG-CSRF -> 403.
		req = httptest.NewRequest(http.MethodPost, "/api/v1/orgs/x/pats", nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "sess"})
		req.Header.Set("Origin", "http://localhost:5173")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertProblemCode(t, rec, http.StatusForbidden, "CSRF_VALIDATION_FAILED")

		// Cookie con Origin malicioso y header válido -> 403.
		req = httptest.NewRequest(http.MethodPost, "/api/v1/orgs/x/pats", nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "sess"})
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set(CSRFHeader, CSRFHeaderValue)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertProblemCode(t, rec, http.StatusForbidden, "CSRF_VALIDATION_FAILED")

		// Cookie con Origin permitido + X-LexDAG-CSRF: 1 -> pasa.
		req = httptest.NewRequest(http.MethodPost, "/api/v1/orgs/x/pats", nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "sess"})
		req.Header.Set("Origin", "https://app.lexdag.test")
		req.Header.Set(CSRFHeader, CSRFHeaderValue)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("esperaba 204, obtuve %d", rec.Code)
		}

		// Authorization presente omite CSRF (flujo PAT).
		req = httptest.NewRequest(http.MethodPost, "/api/v1/orgs/x/invitations", nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "sess"})
		req.Header.Set("Authorization", "Bearer lxd_pat_dummy")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("Bearer debía omitir CSRF, obtuve %d", rec.Code)
		}

		// Sin cookie, login con Origin inválido -> 403 CSRF_VALIDATION_FAILED.
		req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.Header.Set("Origin", "https://evil.example")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertProblemCode(t, rec, http.StatusForbidden, "CSRF_VALIDATION_FAILED")

		// GET con cookie pasa sin CSRF.
		req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "sess"})
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("GET debía omitir CSRF, obtuve %d", rec.Code)
		}
	})

	t.Run("RF-6: ResolveClientIP acepta CF-Connecting-IP solo con X-LexDAG-Proxy-Secret valido", func(t *testing.T) {
		cfg := ProxyConfig{
			SharedSecret:      "super-proxy-secret",
			TrustProxyHeaders: true,
			TrustedHops:       1,
		}

		// Secreto correcto -> confía en CF-Connecting-IP.
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "10.0.0.5:4321"
		req.Header.Set(ProxySecretHeader, "super-proxy-secret")
		req.Header.Set(CFConnectingIPHeader, "203.0.113.42")
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		if got := ResolveClientIP(req, cfg); got != "203.0.113.42" {
			t.Fatalf("esperaba 203.0.113.42, obtuve %s", got)
		}

		// Secreto incorrecto o ausente -> ignora CF-Connecting-IP suplantado y cae a XFF.
		req.Header.Set(ProxySecretHeader, "wrong-secret")
		if got := ResolveClientIP(req, cfg); got != "198.51.100.7" {
			t.Fatalf("CF-Connecting-IP debía ignorarse sin secreto válido; esperaba 198.51.100.7, obtuve %s", got)
		}

		// Sin TrustProxyHeaders ni secreto -> usa RemoteAddr.
		cfgNoTrust := ProxyConfig{SharedSecret: "super-proxy-secret", TrustProxyHeaders: false}
		req.Header.Del(ProxySecretHeader)
		if got := ResolveClientIP(req, cfgNoTrust); got != "10.0.0.5" {
			t.Fatalf("esperaba 10.0.0.5 de RemoteAddr, obtuve %s", got)
		}

		// Múltiples cabeceras X-Forwarded-For (AUD-02): no ignorar la cabecera añadida por el proxy.
		reqMulti := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		reqMulti.RemoteAddr = "10.0.0.5:4321"
		reqMulti.Header.Add("X-Forwarded-For", "198.51.100.99")
		reqMulti.Header.Add("X-Forwarded-For", "203.0.113.42")
		if got := ResolveClientIP(reqMulti, ProxyConfig{TrustProxyHeaders: true, TrustedHops: 1}); got != "203.0.113.42" {
			t.Fatalf("con 2 cabeceras XFF y TrustedHops=1 esperaba 203.0.113.42, obtuve %s", got)
		}
		if got := ResolveClientIP(reqMulti, ProxyConfig{TrustProxyHeaders: true, TrustedHops: 2}); got != "198.51.100.99" {
			t.Fatalf("con 2 cabeceras XFF y TrustedHops=2 esperaba 198.51.100.99, obtuve %s", got)
		}
	})

	t.Run("RF-6: Precedencia Bearer sobre Cookie sin fallback silencioso", func(t *testing.T) {
		// Con servicio nil: si llega un esquema Authorization no Bearer, falla con 401 sin tocar cookie ni BD.
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "cookie-valida"})
		_, provided, err := AuthenticateRequest(req, nil)
		if !provided || err == nil {
			t.Fatalf("esquema Authorization distinto de Bearer debía fallar cerrado sin fallback a cookie: provided=%v err=%v", provided, err)
		}
	})

	t.Run("RF-6: RateLimitByIP responde 429 RATE_LIMIT_EXCEEDED con Retry-After", func(t *testing.T) {
		now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
		limiter := NewRateLimiter(2, 2, func() time.Time { return now })
		handler := RateLimitByIP(limiter, ProxyConfig{})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))

		for i := range 2 {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
			req.RemoteAddr = "192.0.2.10:1234"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("solicitud %d debía pasar, obtuve %d", i+1, rec.Code)
			}
		}

		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
		req.RemoteAddr = "192.0.2.10:1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertProblemCode(t, rec, http.StatusTooManyRequests, "RATE_LIMIT_EXCEEDED")
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("esperaba cabecera Retry-After en respuesta 429")
		}

		// Avanzar el reloj 60s permite de nuevo solicitudes.
		now = now.Add(60 * time.Second)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("tras recarga del bucket debía responder 200, obtuve %d", rec.Code)
		}
	})

	t.Run("RF-6: SecurityHeaders y MaxBodyBytes rechazan cuerpo sobredimensionado", func(t *testing.T) {
		handler := SecurityHeaders(MaxBodyBytes(16)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, err := io.ReadAll(r.Body)
			if err != nil {
				WriteProblem(w, MapError(err))
				return
			}
			w.WriteHeader(http.StatusOK)
		})))

		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(strings.Repeat("a", 64)))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertProblemCode(t, rec, http.StatusRequestEntityTooLarge, "INVALID_REQUEST")

		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("falta X-Content-Type-Options: nosniff")
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatal("falta X-Frame-Options: DENY")
		}
		if rec.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("falta Referrer-Policy: no-referrer")
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("falta Cache-Control: no-store en /api/v1/*")
		}

		// También a través de un endpoint real de Huma v2 (POST /api/v1/auth/login).
		srv, err := NewServer(ServerConfig{
			AllowedOrigins: []string{"http://localhost:5173"},
			MaxBodyBytes:   64,
		}, nil, nil, nil, nil)
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		humaReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString(`{"email":"a@b.test","password":"`+strings.Repeat("x", 128)+`"}`))
		humaReq.Header.Set("Content-Type", "application/json")
		humaRec := httptest.NewRecorder()
		srv.Router.ServeHTTP(humaRec, humaReq)
		assertProblemCode(t, humaRec, http.StatusRequestEntityTooLarge, "INVALID_REQUEST")
	})
}

func TestRF7_HealthzOpenAPIAndDocs(t *testing.T) {
	t.Run("RF-7: /healthz sin BD, /openapi.json 3.1 con esquemas security y /docs condicional", func(t *testing.T) {
		srv, err := NewServer(ServerConfig{
			AllowedOrigins: []string{"http://localhost:5173"},
			EnableDocs:     true,
		}, nil, nil, nil, nil)
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}

		// /healthz funciona incluso con authSvc == nil (cero consultas a BD).
		rec := httptest.NewRecorder()
		srv.Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
			t.Fatalf("/healthz inesperado: code=%d body=%s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") == "no-store" {
			t.Fatal("/healthz no debería exigir no-store reservado a /api/v1/*")
		}

		// /openapi.json devuelve OpenAPI 3.1 con sessionCookie y bearerAuth.
		rec = httptest.NewRecorder()
		srv.Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("/openapi.json falló: %d", rec.Code)
		}
		var doc struct {
			OpenAPI    string `json:"openapi"`
			Components struct {
				SecuritySchemes map[string]any `json:"securitySchemes"`
			} `json:"components"`
			Paths map[string]any `json:"paths"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("JSON inválido en /openapi.json: %v", err)
		}
		if !strings.HasPrefix(doc.OpenAPI, "3.1") {
			t.Fatalf("esperaba OpenAPI 3.1.x, obtuve %q", doc.OpenAPI)
		}
		if _, ok := doc.Components.SecuritySchemes["sessionCookie"]; !ok {
			t.Fatal("falta securityScheme sessionCookie")
		}
		if _, ok := doc.Components.SecuritySchemes["bearerAuth"]; !ok {
			t.Fatal("falta securityScheme bearerAuth")
		}
		for _, path := range []string{
			"/api/v1/auth/login",
			"/api/v1/auth/logout",
			"/api/v1/auth/me",
			"/api/v1/orgs/{orgId}/pats",
			"/api/v1/orgs/{orgId}/pats/{patId}",
			"/api/v1/orgs/{orgId}/invitations",
			"/api/v1/orgs/{orgId}/invitations/{invitationId}",
			"/api/v1/orgs/{orgId}/invitations/accept",
		} {
			if _, ok := doc.Paths[path]; !ok {
				t.Fatalf("ruta esperada ausente en /openapi.json: %s", path)
			}
		}

		// /docs responde 200 cuando EnableDocs=true.
		rec = httptest.NewRecorder()
		srv.Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("/docs debía responder 200 con EnableDocs=true, obtuve %d", rec.Code)
		}

		// /docs responde 404 cuando EnableDocs=false.
		srvNoDocs, err := NewServer(ServerConfig{
			AllowedOrigins: []string{"http://localhost:5173"},
			EnableDocs:     false,
		}, nil, nil, nil, nil)
		if err != nil {
			t.Fatalf("NewServer no docs: %v", err)
		}
		rec = httptest.NewRecorder()
		srvNoDocs.Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("/docs debía responder 404 con EnableDocs=false, obtuve %d", rec.Code)
		}
	})
}

func TestAUD01_AUD04_RateLimitHardening(t *testing.T) {
	t.Run("AUD-01: variantes de formato UUID comparten bucket y prId no aumenta cardinalidad", func(t *testing.T) {
		now := time.Date(2026, 12, 28, 5, 0, 0, 0, time.UTC)
		orgID := uuid.New()
		actor := auth.Principal{UserID: uuid.New()}
		variants := []string{
			orgID.String(),
			strings.ToUpper(orgID.String()),
			"urn:uuid:" + orgID.String(),
			"{" + orgID.String() + "}",
		}

		searchRL := NewRateLimiter(1, 2, func() time.Time { return now })
		searchRouter := chi.NewRouter()
		searchAPI := humachi.New(searchRouter, huma.DefaultConfig("test", "1.0"))
		huma.Register(searchAPI, huma.Operation{
			OperationID: "test-search-rl",
			Method:      http.MethodPost,
			Path:        "/api/v1/orgs/{orgId}/search",
			Middlewares: huma.Middlewares{
				func(ctx huma.Context, next func(huma.Context)) {
					ctx = huma.WithValue(ctx, ctxKeyPrincipal{}, actor)
					next(ctx)
				},
				humaSearchRateLimit(searchRL),
			},
		}, func(_ context.Context, _ *struct{ OrgID string `path:"orgId"` }) (*struct{}, error) {
			return nil, nil
		})
		for i, v := range variants {
			resp := httptest.NewRecorder()
			searchRouter.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/api/v1/orgs/"+v+"/search", nil))
			if i < 2 && resp.Code != http.StatusNoContent {
				t.Fatalf("search variante %d (%s) debía pasar, obtuve %d", i, v, resp.Code)
			}
			if i >= 2 && resp.Code != http.StatusTooManyRequests {
				t.Fatalf("search variante %d (%s) debía compartir bucket y responder 429, obtuve %d", i, v, resp.Code)
			}
		}

		retryRL := NewRateLimiter(1, 2, func() time.Time { return now })
		retryRouter := chi.NewRouter()
		retryAPI := humachi.New(retryRouter, huma.DefaultConfig("test", "1.0"))
		huma.Register(retryAPI, huma.Operation{
			OperationID: "test-retry-rl",
			Method:      http.MethodPost,
			Path:        "/api/v1/orgs/{orgId}/prs/{prId}/checks/retry",
			Middlewares: huma.Middlewares{
				func(ctx huma.Context, next func(huma.Context)) {
					ctx = huma.WithValue(ctx, ctxKeyPrincipal{}, actor)
					next(ctx)
				},
				humaChecksRetryRateLimit(retryRL),
			},
		}, func(_ context.Context, _ *struct {
			OrgID string `path:"orgId"`
			PRID  string `path:"prId"`
		}) (*struct{}, error) {
			return nil, nil
		})
		for i := range 3 {
			prID := uuid.NewString()
			resp := httptest.NewRecorder()
			retryRouter.ServeHTTP(resp, httptest.NewRequest(http.MethodPost, "/api/v1/orgs/"+variants[i]+"/prs/"+prID+"/checks/retry", nil))
			if i < 2 && resp.Code != http.StatusNoContent {
				t.Fatalf("retry %d debía pasar, obtuve %d", i, resp.Code)
			}
			if i == 2 && resp.Code != http.StatusTooManyRequests {
				t.Fatalf("retry con distintos prId debía compartir bucket y responder 429, obtuve %d", resp.Code)
			}
		}
		// Otra organización sigue teniendo su propio bucket sin verse afectada.
		otherResp := httptest.NewRecorder()
		retryRouter.ServeHTTP(otherResp, httptest.NewRequest(http.MethodPost, "/api/v1/orgs/"+uuid.NewString()+"/prs/"+uuid.NewString()+"/checks/retry", nil))
		if otherResp.Code != http.StatusNoContent {
			t.Fatalf("otra organización no debía ser bloqueada, obtuve %d", otherResp.Code)
		}
	})

	t.Run("AUD-01: RateLimiter desaloja entrada antigua no agotada antes de rechazar", func(t *testing.T) {
		now := time.Date(2026, 12, 28, 5, 0, 0, 0, time.UTC)
		rl := NewRateLimiter(60, 2, func() time.Time { return now })
		rl.maxEntries = 2

		if ok, _ := rl.Allow("k1"); !ok {
			t.Fatal("k1 debía permitirse")
		}
		now = now.Add(time.Second)
		if ok, _ := rl.Allow("k2"); !ok {
			t.Fatal("k2 debía permitirse")
		}
		// k1 aún tiene >= 1 token efectivo (no agotada) y es más antigua que k2.
		if ok, _ := rl.Allow("k3"); !ok {
			t.Fatal("k3 debía permitirse desalojando k1 no agotada")
		}

		// Si todas están agotadas (< 1 token), falla cerrado.
		rlFull := NewRateLimiter(1, 1, func() time.Time { return now })
		rlFull.maxEntries = 2
		if ok, _ := rlFull.Allow("a"); !ok {
			t.Fatal("a debía permitirse")
		}
		if ok, _ := rlFull.Allow("b"); !ok {
			t.Fatal("b debía permitirse")
		}
		if ok, _ := rlFull.Allow("c"); ok {
			t.Fatal("c debía rechazarse fail-closed cuando todas las entradas están agotadas")
		}
	})

	t.Run("AUD-04: pre-auth IP rate limit bloquea ráfagas en /api/v1/* y /mcp antes de tocar BD", func(t *testing.T) {
		now := time.Date(2026, 12, 28, 5, 0, 0, 0, time.UTC)
		srv, err := NewServer(ServerConfig{
			AllowedOrigins:   []string{"http://localhost:5173"},
			PreAuthIPLimiter: NewRateLimiter(1, 2, func() time.Time { return now }),
		}, nil, nil, nil, nil)
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}

		for i := range 2 {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			req.RemoteAddr = "192.0.2.55:1000"
			req.Header.Set("Authorization", "Basic invalid")
			rec := httptest.NewRecorder()
			srv.Router.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("solicitud %d esperaba 401, obtuve %d", i+1, rec.Code)
			}
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		req.RemoteAddr = "192.0.2.55:1000"
		req.Header.Set("Authorization", "Basic invalid")
		rec := httptest.NewRecorder()
		srv.Router.ServeHTTP(rec, req)
		assertProblemCode(t, rec, http.StatusTooManyRequests, "RATE_LIMIT_EXCEEDED")
		if rec.Header().Get("Retry-After") == "" {
			t.Fatal("esperaba Retry-After en 429 pre-auth")
		}

		// /healthz no se ve afectado por el pre-auth limiter de /api/v1/*.
		hRec := httptest.NewRecorder()
		hReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		hReq.RemoteAddr = "192.0.2.55:1000"
		srv.Router.ServeHTTP(hRec, hReq)
		if hRec.Code != http.StatusOK {
			t.Fatalf("/healthz debía seguir respondiendo 200, obtuve %d", hRec.Code)
		}

		// Cadena /mcp: RateLimitByIP precede a RequireMCPAgentAuth.
		mcpPreRL := NewRateLimiter(1, 2, func() time.Time { return now })
		mcpChain := RateLimitByIP(mcpPreRL, ProxyConfig{})(RequireMCPAgentAuth(nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		})))
		for i := range 2 {
			mReq := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			mReq.RemoteAddr = "192.0.2.66:2000"
			mReq.Header.Set("Authorization", "Basic invalid")
			mRec := httptest.NewRecorder()
			mcpChain.ServeHTTP(mRec, mReq)
			if mRec.Code != http.StatusUnauthorized {
				t.Fatalf("/mcp solicitud %d esperaba 401, obtuve %d", i+1, mRec.Code)
			}
		}
		mReq := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		mReq.RemoteAddr = "192.0.2.66:2000"
		mReq.Header.Set("Authorization", "Basic invalid")
		mRec := httptest.NewRecorder()
		mcpChain.ServeHTTP(mRec, mReq)
		assertProblemCode(t, mRec, http.StatusTooManyRequests, "RATE_LIMIT_EXCEEDED")
	})
}

func assertProblemCode(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantCode string) {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("esperaba status %d, obtuve %d (body=%s)", wantStatus, rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		t.Fatalf("esperaba Content-Type application/problem+json, obtuve %q", ct)
	}
	var pd ProblemDetails
	if err := json.Unmarshal(rec.Body.Bytes(), &pd); err != nil {
		t.Fatalf("cuerpo no es RFC 9457 válido: %v (body=%s)", err, rec.Body.String())
	}
	if pd.Code != wantCode {
		t.Fatalf("esperaba code=%q, obtuve %q (detail=%q)", wantCode, pd.Code, pd.Detail)
	}
}
