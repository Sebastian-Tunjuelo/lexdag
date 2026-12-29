package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const testOrigin = "http://localhost:5173"

func requireAppPool(t *testing.T) (*pgxpool.Pool, *postgres.PreTenantStore) {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
	require := os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1"
	if dsn == "" {
		if require {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_APP_DSN")
		}
		t.Skip("omitida prueba de integración HTTP+Postgres: defina LEXDAG_TEST_APP_DSN")
	}
	ctx := context.Background()
	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: dsn, MaxConns: 12})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool, postgres.NewPreTenantStore(pool)
}

type integrationFixture struct {
	pool    *pgxpool.Pool
	store   *postgres.PreTenantStore
	hasher  *auth.PasswordHasher
	kp      dag.KeyPair
	now     time.Time
	mu      sync.Mutex
	authSvc *auth.Service
	repoSvc *repo.Service
	srv     *Server
}

func newIntegrationFixture(t *testing.T) *integrationFixture {
	t.Helper()
	pool, store := requireAppPool(t)
	ctx := context.Background()

	kp, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	baseNow := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "httpapi-test", baseNow); err != nil {
		t.Fatalf("RegisterServerKey: %v", err)
	}

	hasher, err := auth.NewPasswordHasher(auth.Argon2Config{
		MemoryKiB:     8192,
		Time:          1,
		Threads:       1,
		MaxConcurrent: 2,
		AcquireWait:   10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewPasswordHasher: %v", err)
	}

	f := &integrationFixture{
		pool:   pool,
		store:  store,
		hasher: hasher,
		kp:     kp,
		now:    baseNow,
	}

	authSvc, err := auth.NewService(pool, hasher, kp.PrivateKey, auth.ServiceOptions{
		SessionTTL:    24 * time.Hour,
		TouchInterval: 5 * time.Minute,
		Clock: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	f.authSvc = authSvc

	repoSvc, err := repo.NewService(pool, kp.PrivateKey, repo.ServiceOptions{
		Clock: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
	})
	if err != nil {
		t.Fatalf("NewService(repo): %v", err)
	}
	f.repoSvc = repoSvc

	srv, err := NewServer(ServerConfig{
		AllowedOrigins:   []string{testOrigin},
		CookieSecure:     false,
		EnableDocs:       true,
		IPRateLimiter:    NewRateLimiter(1000, 1000, nil),
		PreAuthIPLimiter: NewRateLimiter(1000, 1000, nil),
		PrincipalLimiter: NewRateLimiter(1000, 1000, nil),
		ParseRateLimiter: NewRateLimiter(1000, 1000, nil),
	}, authSvc, repoSvc, nil, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	f.srv = srv
	return f
}

func (f *integrationFixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *integrationFixture) createOrg(t *testing.T, prefix string) db.Organization {
	t.Helper()
	org, err := f.store.CreateOrganization(context.Background(), db.CreateOrganizationParams{
		ID:   uuid.New(),
		Slug: prefix + "-" + uuid.NewString()[:8],
		Name: "Org " + prefix,
	})
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	return org
}

func (f *integrationFixture) createUser(t *testing.T, prefix, password string, active bool) (db.User, string) {
	t.Helper()
	ctx := context.Background()
	email := prefix + "-" + uuid.NewString()[:8] + "@ejemplo.test"
	pwHash, err := f.hasher.Hash(ctx, password)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	u, err := f.store.CreateUser(ctx, db.CreateUserParams{
		ID:           uuid.New(),
		Email:        &email,
		DisplayName:  "Usuario " + prefix,
		PasswordHash: &pwHash,
		IsActive:     active,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return u, email
}

func (f *integrationFixture) doJSON(method, path string, body any, cookie *http.Cookie, bearer string, withCSRF bool) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if withCSRF {
		req.Header.Set("Origin", testOrigin)
		req.Header.Set(CSRFHeader, CSRFHeaderValue)
	}
	rec := httptest.NewRecorder()
	f.srv.Router.ServeHTTP(rec, req)
	return rec
}

func (f *integrationFixture) login(t *testing.T, email, password string) *http.Cookie {
	t.Helper()
	rec := f.doJSON(http.MethodPost, "/api/v1/auth/login", map[string]string{
		"email":    email,
		"password": password,
	}, nil, "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("login falló: status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c
		}
	}
	t.Fatalf("login no devolvió cookie %s", auth.SessionCookieName)
	return nil
}

func TestRF3_LoginMeLogoutAndThrottling(t *testing.T) {
	f := newIntegrationFixture(t)
	ctx := context.Background()

	orgA := f.createOrg(t, "rf3a")
	orgB := f.createOrg(t, "rf3b")
	activeUser, activeEmail := f.createUser(t, "active", "clave-valida-123", true)
	_, inactiveEmail := f.createUser(t, "inactive", "clave-valida-123", false)
	pseudoUser, pseudoEmail := f.createUser(t, "pseudo", "clave-valida-123", true)
	if _, err := f.store.PseudonymizeUser(ctx, pseudoUser.ID, "Anonimizado", f.now); err != nil {
		t.Fatalf("PseudonymizeUser: %v", err)
	}

	if _, err := f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgA.ID, UserID: activeUser.ID, Role: "owner"}); err != nil {
		t.Fatalf("UpsertMembership A: %v", err)
	}
	if _, err := f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgB.ID, UserID: activeUser.ID, Role: "viewer"}); err != nil {
		t.Fatalf("UpsertMembership B: %v", err)
	}

	t.Run("RF-3: Login anti-enumeracion, cookie HttpOnly/SameSite=Lax, /auth/me multi-org con throttling y logout inmediato", func(t *testing.T) {
		// Anti-enumeración: correo inexistente, contraseña errónea, inactivo y pseudonimizado -> 401 UNAUTHORIZED idéntico.
		for _, tc := range []struct{ email, pw string }{
			{"noexiste@ejemplo.test", "clave-valida-123"},
			{activeEmail, "incorrecta"},
			{inactiveEmail, "clave-valida-123"},
			{pseudoEmail, "clave-valida-123"},
		} {
			rec := f.doJSON(http.MethodPost, "/api/v1/auth/login", map[string]string{"email": tc.email, "password": tc.pw}, nil, "", true)
			assertProblemCode(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")
		}

		// Login válido con normalización de correo (mayúsculas y espacios).
		rec := f.doJSON(http.MethodPost, "/api/v1/auth/login", map[string]string{
			"email":    "  " + strings.ToUpper(activeEmail) + "  ",
			"password": "clave-valida-123",
		}, nil, "", true)
		if rec.Code != http.StatusOK {
			t.Fatalf("login válido falló: %d %s", rec.Code, rec.Body.String())
		}
		var sessCookie *http.Cookie
		for _, c := range rec.Result().Cookies() {
			if c.Name == auth.SessionCookieName {
				sessCookie = c
			}
		}
		if sessCookie == nil || !sessCookie.HttpOnly || sessCookie.SameSite != http.SameSiteLaxMode {
			t.Fatalf("cookie de sesión insegura o ausente: %+v", sessCookie)
		}

		// /auth/me multi-org.
		rec = f.doJSON(http.MethodGet, "/api/v1/auth/me", nil, sessCookie, "", false)
		if rec.Code != http.StatusOK {
			t.Fatalf("/auth/me falló: %d %s", rec.Code, rec.Body.String())
		}
		var me struct {
			UserID      uuid.UUID                `json:"user_id"`
			AuthMethod  governance.AuthMethod    `json:"auth_method"`
			Memberships []auth.MembershipSummary `json:"memberships"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil {
			t.Fatalf("json /auth/me: %v", err)
		}
		if me.UserID != activeUser.ID || me.AuthMethod != governance.AuthMethodSession || len(me.Memberships) != 2 {
			t.Fatalf("/auth/me inesperado: %+v", me)
		}

		// Throttling de last_seen_at (no se actualiza antes de 5m; sí tras 6m).
		sessRow1, err := f.store.GetSessionByTokenHash(ctx, auth.HashToken(sessCookie.Value))
		if err != nil {
			t.Fatalf("GetSessionByTokenHash: %v", err)
		}
		f.advance(2 * time.Minute)
		_ = f.doJSON(http.MethodGet, "/api/v1/auth/me", nil, sessCookie, "", false)
		sessRow2, _ := f.store.GetSessionByTokenHash(ctx, auth.HashToken(sessCookie.Value))
		if !sessRow2.LastSeenAt.Time.Equal(sessRow1.LastSeenAt.Time) {
			t.Fatal("last_seen_at no debía actualizarse antes de 5m")
		}
		f.advance(10 * time.Minute)
		_ = f.doJSON(http.MethodGet, "/api/v1/auth/me", nil, sessCookie, "", false)
		sessRow3, _ := f.store.GetSessionByTokenHash(ctx, auth.HashToken(sessCookie.Value))
		if !sessRow3.LastSeenAt.Time.After(sessRow1.LastSeenAt.Time) {
			t.Fatal("last_seen_at debía actualizarse después de 5m")
		}

		// Logout revoca inmediatamente.
		rec = f.doJSON(http.MethodPost, "/api/v1/auth/logout", nil, sessCookie, "", true)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("logout falló: %d %s", rec.Code, rec.Body.String())
		}
		rec = f.doJSON(http.MethodGet, "/api/v1/auth/me", nil, sessCookie, "", false)
		assertProblemCode(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")

		// Sesión expirada devuelve 401 UNAUTHORIZED.
		expCookie := f.login(t, activeEmail, "clave-valida-123")
		f.advance(25 * time.Hour)
		rec = f.doJSON(http.MethodGet, "/api/v1/auth/me", nil, expCookie, "", false)
		assertProblemCode(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")
	})
}

func TestRF4_And_RF8_PATLifecycleAgentCeilingAndAuditChain(t *testing.T) {
	f := newIntegrationFixture(t)
	ctx := context.Background()

	orgA := f.createOrg(t, "rf4a")
	orgB := f.createOrg(t, "rf4b")
	ownerA, ownerAEmail := f.createUser(t, "ownera", "clave-segura-123", true)
	editorA, editorAEmail := f.createUser(t, "editora", "clave-segura-123", true)
	ownerB, ownerBEmail := f.createUser(t, "ownerb", "clave-segura-123", true)

	_, _ = f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgA.ID, UserID: ownerA.ID, Role: "owner"})
	_, _ = f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgA.ID, UserID: editorA.ID, Role: "editor"})
	_, _ = f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgB.ID, UserID: ownerB.ID, Role: "owner"})

	ownerACookie := f.login(t, ownerAEmail, "clave-segura-123")
	editorACookie := f.login(t, editorAEmail, "clave-segura-123")
	ownerBCookie := f.login(t, ownerBEmail, "clave-segura-123")

	t.Run("RF-4: PAT personal y agent, HITL, no-escalacion, rol vivo, aislamiento 404 y auditoria Ed25519", func(t *testing.T) {
		// 1. ownerB en orgA -> 404 anti-IDOR.
		rec := f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/pats", map[string]any{
			"name": "cross", "kind": "personal", "scopes": []string{"repo:read"},
		}, ownerBCookie, "", true)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// 2. agent con pr:merge -> 403 AGENT_ACTION_FORBIDDEN + entrada audit_logs.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/pats", map[string]any{
			"name": "bad-agent", "kind": "agent", "scopes": []string{"repo:read", "pr:merge"},
		}, ownerACookie, "", true)
		assertProblemCode(t, rec, http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")

		// 3. editor intentando escalar admin -> 403 FORBIDDEN.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/pats", map[string]any{
			"name": "escalate", "kind": "personal", "scopes": []string{"admin"},
		}, editorACookie, "", true)
		assertProblemCode(t, rec, http.StatusForbidden, "FORBIDDEN")

		// 4. Crear PAT personal de ownerA y PAT agent de ownerA.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/pats", map[string]any{
			"name": "cli-personal", "kind": "personal", "scopes": []string{"repo:read", "admin"},
		}, ownerACookie, "", true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear PAT personal falló: %d %s", rec.Code, rec.Body.String())
		}
		var createdPersonal struct {
			PAT   auth.PATSummary `json:"pat"`
			Token string          `json:"token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &createdPersonal)
		if !strings.HasPrefix(createdPersonal.Token, auth.PATPrefixPersonal) {
			t.Fatalf("prefijo personal inválido: %s", createdPersonal.Token)
		}

		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/pats", map[string]any{
			"name": "mcp-agent", "kind": "agent", "scopes": []string{"repo:read", "pr:draft"},
		}, ownerACookie, "", true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear PAT agent falló: %d %s", rec.Code, rec.Body.String())
		}
		var createdAgent struct {
			PAT   auth.PATSummary `json:"pat"`
			Token string          `json:"token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &createdAgent)
		if !strings.HasPrefix(createdAgent.Token, auth.PATPrefixAgent) {
			t.Fatalf("prefijo agent inválido: %s", createdAgent.Token)
		}

		// 5. GET /pats nunca expone token ni token_hash.
		rec = f.doJSON(http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/pats", nil, ownerACookie, "", false)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), createdPersonal.Token) || strings.Contains(rec.Body.String(), "token_hash") {
			t.Fatalf("GET /pats inválido o filtró secreto: %d %s", rec.Code, rec.Body.String())
		}

		// 6. POST/GET/DELETE /pats exigen sesión humana: pat_personal -> HUMAN_SESSION_REQUIRED; pat_agent -> AGENT_ACTION_FORBIDDEN.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/pats", map[string]any{
			"name": "sub", "kind": "personal", "scopes": []string{"repo:read"},
		}, nil, createdPersonal.Token, false)
		assertProblemCode(t, rec, http.StatusForbidden, "HUMAN_SESSION_REQUIRED")

		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/pats", map[string]any{
			"name": "sub-agt", "kind": "agent", "scopes": []string{"repo:read"},
		}, nil, createdAgent.Token, false)
		assertProblemCode(t, rec, http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")

		rec = f.doJSON(http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/pats", nil, nil, createdPersonal.Token, false)
		assertProblemCode(t, rec, http.StatusForbidden, "HUMAN_SESSION_REQUIRED")

		rec = f.doJSON(http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/pats", nil, nil, createdAgent.Token, false)
		assertProblemCode(t, rec, http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")

		rec = f.doJSON(http.MethodDelete, "/api/v1/orgs/"+orgA.ID.String()+"/pats/"+createdAgent.PAT.ID.String(), nil, nil, createdPersonal.Token, false)
		assertProblemCode(t, rec, http.StatusForbidden, "HUMAN_SESSION_REQUIRED")

		rec = f.doJSON(http.MethodDelete, "/api/v1/orgs/"+orgA.ID.String()+"/pats/"+createdAgent.PAT.ID.String(), nil, nil, createdAgent.Token, false)
		assertProblemCode(t, rec, http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")

		// 7. pat_agent en endpoint que exige admin -> 403 AGENT_ACTION_FORBIDDEN + audit_logs.
		rec = f.doJSON(http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", nil, nil, createdAgent.Token, false)
		assertProblemCode(t, rec, http.StatusForbidden, "AGENT_ACTION_FORBIDDEN")

		// 8. PAT de orgA en orgB -> 404 anti-IDOR.
		rec = f.doJSON(http.MethodGet, "/api/v1/orgs/"+orgB.ID.String()+"/pats", nil, nil, createdPersonal.Token, false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// 9. Bearer inválido con cookie válida NO hace fallback silencioso a cookie.
		rec = f.doJSON(http.MethodGet, "/api/v1/auth/me", nil, ownerACookie, "lxd_pat_invalido", false)
		assertProblemCode(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")

		// 10. Reflejo inmediato de degradación del rol vivo en memberships.
		_, _ = f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgA.ID, UserID: ownerA.ID, Role: "viewer"})
		rec = f.doJSON(http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", nil, nil, createdPersonal.Token, false)
		assertProblemCode(t, rec, http.StatusForbidden, "FORBIDDEN")
		// Restaurar ownerA.
		_, _ = f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgA.ID, UserID: ownerA.ID, Role: "owner"})

		// Revocar PAT y comprobar 401 inmediato.
		rec = f.doJSON(http.MethodDelete, "/api/v1/orgs/"+orgA.ID.String()+"/pats/"+createdAgent.PAT.ID.String(), nil, ownerACookie, "", true)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("DELETE PAT falló: %d %s", rec.Code, rec.Body.String())
		}
		rec = f.doJSON(http.MethodGet, "/api/v1/auth/me", nil, nil, createdAgent.Token, false)
		assertProblemCode(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")

		// PAT con expiración vencida devuelve 401 UNAUTHORIZED.
		f.mu.Lock()
		expPATAt := f.now.Add(1 * time.Hour)
		f.mu.Unlock()
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/pats", map[string]any{
			"name": "short-lived", "kind": "personal", "scopes": []string{"repo:read"}, "expires_at": expPATAt,
		}, ownerACookie, "", true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear PAT corto falló: %d %s", rec.Code, rec.Body.String())
		}
		var shortPAT struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &shortPAT)
		f.advance(2 * time.Hour)
		rec = f.doJSON(http.MethodGet, "/api/v1/auth/me", nil, nil, shortPAT.Token, false)
		assertProblemCode(t, rec, http.StatusUnauthorized, "UNAUTHORIZED")

		// 12. Verificar integridad criptográfica completa y presencia de todos los eventos esperados en audit_logs (RF-4 y RF-8).
		if err := postgres.VerifyOrgAuditChain(ctx, f.pool, orgA.ID); err != nil {
			t.Fatalf("RF-8: VerifyOrgAuditChain(orgA) falló: %v", err)
		}
		var auditRows []db.AuditLog
		if err := postgres.WithTenantTx(ctx, f.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			var listErr error
			auditRows, listErr = q.ListAuditLogsByOrg(ctx, orgA.ID)
			return listErr
		}); err != nil {
			t.Fatalf("ListAuditLogsByOrg(orgA): %v", err)
		}
		if len(auditRows) != 12 {
			t.Fatalf("esperaba 12 filas en audit_logs de orgA (incluyendo intento bad-agent, human_session_required/agent_action_forbidden en POST/GET/DELETE /pats y pat corto), obtuve %d", len(auditRows))
		}
		if auditRows[0].Action != "auth.agent_action_forbidden" || auditRows[0].ActorType != "user" || auditRows[0].TokenID != nil {
			t.Fatalf("primera fila debía registrar bad-agent con actor_type=user y token_id=nil, obtuve action=%s actor_type=%s token_id=%v", auditRows[0].Action, auditRows[0].ActorType, auditRows[0].TokenID)
		}
		var badAgentMeta map[string]any
		if err := json.Unmarshal(auditRows[0].Metadata, &badAgentMeta); err != nil {
			t.Fatalf("metadata inválida en fila bad-agent: %v", err)
		}
		if badAgentMeta["operation"] != "pat.create" || badAgentMeta["requested_kind"] != "agent" {
			t.Fatalf("metadata inesperada en fila bad-agent: %v", badAgentMeta)
		}
		if auditRows[1].Action != "pat.created" || auditRows[2].Action != "pat.created" ||
			auditRows[3].Action != "auth.human_session_required" || auditRows[3].ActorType != "pat_personal" || auditRows[3].TokenID == nil ||
			auditRows[4].Action != "auth.agent_action_forbidden" || auditRows[4].ActorType != "pat_agent" || auditRows[4].TokenID == nil ||
			auditRows[5].Action != "auth.human_session_required" || auditRows[5].ActorType != "pat_personal" || auditRows[5].TokenID == nil ||
			auditRows[6].Action != "auth.agent_action_forbidden" || auditRows[6].ActorType != "pat_agent" || auditRows[6].TokenID == nil ||
			auditRows[7].Action != "auth.human_session_required" || auditRows[7].ActorType != "pat_personal" || auditRows[7].TokenID == nil ||
			auditRows[8].Action != "auth.agent_action_forbidden" || auditRows[8].ActorType != "pat_agent" || auditRows[8].TokenID == nil ||
			auditRows[9].Action != "auth.agent_action_forbidden" || auditRows[9].ActorType != "pat_agent" || auditRows[9].TokenID == nil ||
			auditRows[10].Action != "pat.revoked" || auditRows[11].Action != "pat.created" {
			got := make([]string, len(auditRows))
			for i, r := range auditRows {
				got[i] = r.Action
			}
			t.Fatalf("secuencia de eventos audit_logs inesperada: %+v", got)
		}
		for _, r := range auditRows {
			metaStr := string(r.Metadata)
			if strings.Contains(metaStr, createdPersonal.Token) || strings.Contains(metaStr, createdAgent.Token) || strings.Contains(metaStr, "token_hash") {
				t.Fatalf("secreto filtrado en audit_logs.metadata: %s", metaStr)
			}
		}
	})
}

func TestRF5_InvitationsUnderForceRLSAndConcurrency(t *testing.T) {
	f := newIntegrationFixture(t)
	ctx := context.Background()

	orgA := f.createOrg(t, "rf5a")
	orgB := f.createOrg(t, "rf5b")
	ownerA, ownerAEmail := f.createUser(t, "ownera", "clave-segura-123", true)
	editorA, editorAEmail := f.createUser(t, "editora", "clave-segura-123", true)
	existingB, existingBEmail := f.createUser(t, "existb", "clave-segura-123", true)

	_, _ = f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgA.ID, UserID: ownerA.ID, Role: "owner"})
	_, _ = f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgA.ID, UserID: editorA.ID, Role: "editor"})
	_, _ = f.store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgB.ID, UserID: existingB.ID, Role: "owner"})

	ownerACookie := f.login(t, ownerAEmail, "clave-segura-123")
	editorACookie := f.login(t, editorAEmail, "clave-segura-123")
	existingBCookie := f.login(t, existingBEmail, "clave-segura-123")

	t.Run("RF-5: Ciclo completo de invitaciones bajo FORCE RLS y concurrencia de un solo uso", func(t *testing.T) {
		// editorA no puede crear invitaciones (403 FORBIDDEN).
		rec := f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", map[string]any{
			"email": "nuevo-" + uuid.NewString()[:8] + "@ejemplo.test", "role": "viewer",
		}, editorACookie, "", true)
		assertProblemCode(t, rec, http.StatusForbidden, "FORBIDDEN")

		// existingB no pertenece a orgA (404 anti-IDOR).
		rec = f.doJSON(http.MethodGet, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", nil, existingBCookie, "", false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// Crear invitación para usuario existente multi-org (existingB).
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", map[string]any{
			"email": existingBEmail, "role": "approver",
		}, ownerACookie, "", true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear invitación falló: %d %s", rec.Code, rec.Body.String())
		}
		var invExist struct {
			Invitation      auth.InvitationSummary `json:"invitation"`
			InvitationToken string                 `json:"invitation_token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &invExist)

		// Duplicar invitación pendiente -> 409 CONFLICT.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", map[string]any{
			"email": existingBEmail, "role": "editor",
		}, ownerACookie, "", true)
		assertProblemCode(t, rec, http.StatusConflict, "CONFLICT")

		// Aceptar con otro usuario (editorA) -> 403 FORBIDDEN.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations/accept", map[string]any{
			"token": invExist.InvitationToken,
		}, editorACookie, "", true)
		assertProblemCode(t, rec, http.StatusForbidden, "FORBIDDEN")

		// Aceptar con orgB equivocada -> 404 anti-IDOR.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgB.ID.String()+"/invitations/accept", map[string]any{
			"token": invExist.InvitationToken,
		}, existingBCookie, "", true)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// PATs (agent y personal) de orgB no deben poder aceptar ni contaminar audit_logs en orgA (404 anti-IDOR).
		var auditBeforeCrossOrg int
		if err := postgres.WithTenantTx(ctx, f.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			rows, listErr := q.ListAuditLogsByOrg(ctx, orgA.ID)
			auditBeforeCrossOrg = len(rows)
			return listErr
		}); err != nil {
			t.Fatalf("ListAuditLogsByOrg antes de cross-org: %v", err)
		}
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgB.ID.String()+"/pats", map[string]any{
			"name": "b-agent", "kind": "agent", "scopes": []string{"repo:read"},
		}, existingBCookie, "", true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear PAT agent orgB falló: %d %s", rec.Code, rec.Body.String())
		}
		var bAgent struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &bAgent)
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgB.ID.String()+"/pats", map[string]any{
			"name": "b-personal", "kind": "personal", "scopes": []string{"repo:read"},
		}, existingBCookie, "", true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear PAT personal orgB falló: %d %s", rec.Code, rec.Body.String())
		}
		var bPersonal struct {
			Token string `json:"token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &bPersonal)

		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations/accept", map[string]any{
			"token": invExist.InvitationToken,
		}, nil, bAgent.Token, false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations/accept", map[string]any{
			"token": invExist.InvitationToken,
		}, nil, bPersonal.Token, false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		var auditAfterCrossOrg int
		if err := postgres.WithTenantTx(ctx, f.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			rows, listErr := q.ListAuditLogsByOrg(ctx, orgA.ID)
			auditAfterCrossOrg = len(rows)
			return listErr
		}); err != nil {
			t.Fatalf("ListAuditLogsByOrg después de cross-org: %v", err)
		}
		if auditAfterCrossOrg != auditBeforeCrossOrg {
			t.Fatalf("PAT de orgB contaminó audit_logs de orgA: antes=%d después=%d", auditBeforeCrossOrg, auditAfterCrossOrg)
		}

		// Aceptación concurrente (10 goroutines) para existingB: exactamente 1 ganador (200 OK).
		const workers = 10
		codes := make(chan int, workers)
		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations/accept", map[string]any{
					"token": invExist.InvitationToken,
				}, existingBCookie, "", true)
				codes <- r.Code
			}()
		}
		wg.Wait()
		close(codes)
		wins := 0
		notFounds := 0
		for c := range codes {
			switch c {
			case http.StatusOK:
				wins++
			case http.StatusNotFound:
				notFounds++
			default:
				t.Fatalf("código inesperado en aceptación concurrente: %d", c)
			}
		}
		if wins != 1 || notFounds != workers-1 {
			t.Fatalf("esperaba 1 ganador y %d 404, obtuve wins=%d notFounds=%d", workers-1, wins, notFounds)
		}

		// Crear y aceptar invitación de usuario nuevo (sin sesión).
		newEmail := "nuevo-" + uuid.NewString()[:8] + "@ejemplo.test"
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", map[string]any{
			"email": newEmail, "role": "editor",
		}, ownerACookie, "", true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear invitación nuevo falló: %d %s", rec.Code, rec.Body.String())
		}
		var invNew struct {
			InvitationToken string `json:"invitation_token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &invNew)

		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations/accept", map[string]any{
			"token":        invNew.InvitationToken,
			"display_name": "Nuevo Editor",
			"password":     "contrasena-larga-123",
		}, nil, "", false)
		if rec.Code != http.StatusOK {
			t.Fatalf("aceptar invitación nuevo falló: %d %s", rec.Code, rec.Body.String())
		}

		// El usuario nuevo puede iniciar sesión inmediatamente.
		_ = f.login(t, newEmail, "contrasena-larga-123")

		// Verificar que metadata de audit_logs no contiene el correo en texto plano y cadena es íntegra.
		if err := postgres.VerifyOrgAuditChain(ctx, f.pool, orgA.ID); err != nil {
			t.Fatalf("RF-8: VerifyOrgAuditChain(orgA) tras invitaciones falló: %v", err)
		}
		if err := postgres.WithTenantTx(ctx, f.pool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			rows, err := q.ListAuditLogsByOrg(ctx, orgA.ID)
			if err != nil {
				return err
			}
			for _, r := range rows {
				if strings.Contains(string(r.Metadata), newEmail) || strings.Contains(string(r.Metadata), existingBEmail) {
					t.Fatalf("PII filtrada en audit_logs.metadata: %s", string(r.Metadata))
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("inspección de metadata audit_logs: %v", err)
		}

		// Revocar invitación pendiente e intentar aceptarla -> 404.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", map[string]any{
			"email": "rev-" + uuid.NewString()[:8] + "@ejemplo.test", "role": "viewer",
		}, ownerACookie, "", true)
		var invRev struct {
			Invitation      auth.InvitationSummary `json:"invitation"`
			InvitationToken string                 `json:"invitation_token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &invRev)
		rec = f.doJSON(http.MethodDelete, "/api/v1/orgs/"+orgA.ID.String()+"/invitations/"+invRev.Invitation.ID.String(), nil, ownerACookie, "", true)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("revocar invitación falló: %d", rec.Code)
		}
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations/accept", map[string]any{
			"token":        invRev.InvitationToken,
			"display_name": "Rechazado",
			"password":     "contrasena-larga-123",
		}, nil, "", false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")

		// Correo malformado en invitación -> 422 VALIDATION_ERROR.
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", map[string]any{
			"email": "@@@", "role": "viewer",
		}, ownerACookie, "", true)
		assertProblemCode(t, rec, http.StatusUnprocessableEntity, "VALIDATION_ERROR")

		// Invitación expirada -> 404 RESOURCE_NOT_FOUND.
		f.mu.Lock()
		expInvAt := f.now.Add(1 * time.Hour)
		f.mu.Unlock()
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations", map[string]any{
			"email": "exp-" + uuid.NewString()[:8] + "@ejemplo.test", "role": "viewer", "expires_at": expInvAt,
		}, ownerACookie, "", true)
		if rec.Code != http.StatusCreated {
			t.Fatalf("crear invitación corta falló: %d %s", rec.Code, rec.Body.String())
		}
		var invExp struct {
			InvitationToken string `json:"invitation_token"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &invExp)
		f.advance(2 * time.Hour)
		rec = f.doJSON(http.MethodPost, "/api/v1/orgs/"+orgA.ID.String()+"/invitations/accept", map[string]any{
			"token":        invExp.InvitationToken,
			"display_name": "Expirado",
			"password":     "contrasena-larga-123",
		}, nil, "", false)
		assertProblemCode(t, rec, http.StatusNotFound, "RESOURCE_NOT_FOUND")
	})
}
