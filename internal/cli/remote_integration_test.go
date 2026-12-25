package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/httpapi"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const remoteTestOrigin = "http://localhost:5173"

type remoteCLIFixture struct {
	pool     *pgxpool.Pool
	store    *postgres.PreTenantStore
	hasher   *auth.PasswordHasher
	kp       dag.KeyPair
	mu       sync.Mutex
	now      time.Time
	authSvc  *auth.Service
	repoSvc  *repo.Service
	evSvc    *evidence.Service
	prSvc    *pr.Service
	srv      *httpapi.Server
	ts       *httptest.Server
	secrets  *MemorySecretStore
	cfgPath  string
	env      map[string]string
	orgA     db.Organization
	orgB     db.Organization
	ownerA   db.User
	ownerB   db.User
	ownerPAT string
	agentPAT string
	orgBPAT  string
	editorA  db.User
	editorP  string
}

func newRemoteCLIFixture(t *testing.T) *remoteCLIFixture {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
	requireDB := os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1"
	if dsn == "" {
		if requireDB {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_APP_DSN")
		}
		t.Skip("omitida prueba de integración CLI remota: defina LEXDAG_TEST_APP_DSN")
	}

	ctx := context.Background()
	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: dsn, MaxConns: 12})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	t.Cleanup(pool.Close)
	store := postgres.NewPreTenantStore(pool)

	kp, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	baseNow := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "cli-remote-test", baseNow); err != nil {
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

	f := &remoteCLIFixture{
		pool:    pool,
		store:   store,
		hasher:  hasher,
		kp:      kp,
		now:     baseNow,
		secrets: NewMemorySecretStore(),
		cfgPath: filepath.Join(t.TempDir(), "lexdag", "config.json"),
		env:     make(map[string]string),
	}
	clock := func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.now
	}

	authSvc, err := auth.NewService(pool, hasher, kp.PrivateKey, auth.ServiceOptions{
		SessionTTL:    24 * time.Hour,
		TouchInterval: 5 * time.Minute,
		Clock:         clock,
	})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	f.authSvc = authSvc

	repoSvc, err := repo.NewService(pool, kp.PrivateKey, repo.ServiceOptions{Clock: clock})
	if err != nil {
		t.Fatalf("repo.NewService: %v", err)
	}
	f.repoSvc = repoSvc

	var blobStore blobs.BlobStore
	endpoint := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_ENDPOINT"))
	bucket := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_BUCKET"))
	accessKey := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_ACCESS_KEY_ID"))
	secretKey := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_SECRET_ACCESS_KEY"))
	region := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_REGION"))
	if endpoint != "" && bucket != "" && accessKey != "" && secretKey != "" {
		s3Store, s3Err := blobs.NewS3Store(ctx, blobs.S3Config{
			Endpoint:        endpoint,
			Region:          region,
			Bucket:          bucket,
			AccessKeyID:     accessKey,
			SecretAccessKey: secretKey,
			UsePathStyle:    true,
		})
		if s3Err != nil {
			t.Fatalf("NewS3Store: %v", s3Err)
		}
		if ensureErr := s3Store.EnsureBucket(ctx); ensureErr != nil {
			t.Fatalf("EnsureBucket: %v", ensureErr)
		}
		blobStore = s3Store
	} else {
		if os.Getenv("LEXDAG_REQUIRE_S3_TESTS") == "1" {
			t.Fatal("LEXDAG_REQUIRE_S3_TESTS=1 pero faltan variables LEXDAG_TEST_S3_*")
		}
		blobStore = blobs.NewMemoryStore()
	}

	evSvc, err := evidence.NewService(pool, blobStore, kp.PrivateKey, evidence.ServiceOptions{
		MaxBytes: 256 << 10,
		Clock:    clock,
	})
	if err != nil {
		t.Fatalf("evidence.NewService: %v", err)
	}
	f.evSvc = evSvc

	prSvc, err := pr.NewService(pool, kp.PrivateKey, pr.ServiceOptions{Clock: clock})
	if err != nil {
		t.Fatalf("pr.NewService: %v", err)
	}
	f.prSvc = prSvc

	srv, err := httpapi.NewServer(httpapi.ServerConfig{
		AllowedOrigins:     []string{remoteTestOrigin},
		CookieSecure:       false,
		EnableDocs:         true,
		MaxEvidenceBytes:   256 << 10,
		IPRateLimiter:      httpapi.NewRateLimiter(1000, 1000, nil),
		PrincipalLimiter:   httpapi.NewRateLimiter(1000, 1000, nil),
		ParseRateLimiter:   httpapi.NewRateLimiter(1000, 1000, nil),
		ChecksRetryLimiter: httpapi.NewRateLimiter(100, 100, nil),
	}, authSvc, repoSvc, evSvc, prSvc)
	if err != nil {
		t.Fatalf("httpapi.NewServer: %v", err)
	}
	f.srv = srv
	f.ts = httptest.NewServer(srv.Router)
	t.Cleanup(f.ts.Close)

	f.orgA = f.createOrg(t, "org-a")
	f.orgB = f.createOrg(t, "org-b")
	f.ownerA = f.createMember(t, f.orgA.ID, "owner-a", governance.RoleOwner)
	f.editorA = f.createMember(t, f.orgA.ID, "editor-a", governance.RoleEditor)
	f.ownerB = f.createMember(t, f.orgB.ID, "owner-b", governance.RoleOwner)

	f.ownerPAT = f.issuePAT(t, f.orgA.ID, f.ownerA, governance.RoleOwner, governance.TokenKindPersonal, []governance.Scope{
		governance.ScopeRepoRead,
		governance.ScopeRepoWrite,
		governance.ScopePRDraft,
		governance.ScopeEvidenceWrite,
		governance.ScopeAdmin,
	})
	f.agentPAT = f.issuePAT(t, f.orgA.ID, f.ownerA, governance.RoleOwner, governance.TokenKindAgent, []governance.Scope{
		governance.ScopeRepoRead,
		governance.ScopeRepoWrite,
		governance.ScopePRDraft,
		governance.ScopeEvidenceWrite,
	})
	f.editorP = f.issuePAT(t, f.orgA.ID, f.editorA, governance.RoleEditor, governance.TokenKindPersonal, []governance.Scope{
		governance.ScopeRepoRead,
		governance.ScopeRepoWrite,
		governance.ScopePRDraft,
		governance.ScopeEvidenceWrite,
	})
	f.orgBPAT = f.issuePAT(t, f.orgB.ID, f.ownerB, governance.RoleOwner, governance.TokenKindPersonal, []governance.Scope{
		governance.ScopeRepoRead,
		governance.ScopeRepoWrite,
		governance.ScopePRDraft,
		governance.ScopeEvidenceWrite,
		governance.ScopeAdmin,
	})

	return f
}

func (f *remoteCLIFixture) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *remoteCLIFixture) createOrg(t *testing.T, prefix string) db.Organization {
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

func (f *remoteCLIFixture) createMember(t *testing.T, orgID uuid.UUID, prefix string, role governance.Role) db.User {
	t.Helper()
	ctx := context.Background()
	email := prefix + "-" + uuid.NewString()[:8] + "@ejemplo.test"
	pwHash, err := f.hasher.Hash(ctx, "clave-segura-12345")
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	u, err := f.store.CreateUser(ctx, db.CreateUserParams{
		ID:           uuid.New(),
		Email:        &email,
		DisplayName:  "Usuario " + prefix,
		PasswordHash: &pwHash,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := postgres.WithTenantTx(ctx, f.pool, orgID, func(ctx context.Context, q *db.Queries) error {
		_, err := q.UpsertMembership(ctx, db.UpsertMembershipParams{
			OrganizationID: orgID,
			UserID:         u.ID,
			Role:           string(role),
		})
		return err
	}); err != nil {
		t.Fatalf("UpsertMembership: %v", err)
	}
	return u
}

func (f *remoteCLIFixture) issuePAT(t *testing.T, orgID uuid.UUID, user db.User, role governance.Role, kind governance.TokenKind, scopes []governance.Scope) string {
	t.Helper()
	orgCtx := auth.OrgContext{
		Principal: auth.Principal{
			UserID:      user.ID,
			DisplayName: user.DisplayName,
			Method:      governance.AuthMethodSession,
		},
		OrganizationID:  orgID,
		LiveRole:        role,
		EffectiveScopes: governance.RoleScopes(role),
	}
	res, err := f.authSvc.CreatePAT(context.Background(), orgCtx, auth.CreatePATInput{
		Name:   "cli-test-" + string(kind) + "-" + uuid.NewString()[:6],
		Kind:   kind,
		Scopes: scopes,
	})
	if err != nil {
		t.Fatalf("CreatePAT: %v", err)
	}
	return res.Token
}

func (f *remoteCLIFixture) exec(args []string, stdin string, extraEnv map[string]string) (code int, stdout, stderr string) {
	return f.execWithHTTP(args, stdin, extraEnv, nil)
}

func (f *remoteCLIFixture) execWithHTTP(args []string, stdin string, extraEnv map[string]string, hc *http.Client) (code int, stdout, stderr string) {
	var outBuf, errBuf bytes.Buffer
	deps := Deps{
		Secrets:    f.secrets,
		HTTPClient: hc,
		ConfigPath: f.cfgPath,
		Clock: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
		Getenv: func(k string) string {
			if extraEnv != nil {
				if v, ok := extraEnv[k]; ok {
					return v
				}
			}
			return f.env[k]
		},
	}
	code = ExecuteWithDeps(args, strings.NewReader(stdin), &outBuf, &errBuf, "0.2.0-test", deps)
	return code, outBuf.String(), errBuf.String()
}

func (f *remoteCLIFixture) loginOwner(t *testing.T, defaultRepo string) {
	t.Helper()
	args := []string{"--json", "auth", "login", "--server", f.ts.URL, "--token-stdin"}
	if defaultRepo != "" {
		args = append(args, "--repo", defaultRepo)
	}
	code, stdout, stderr := f.exec(args, f.ownerPAT+"\n", nil)
	if code != 0 {
		t.Fatalf("auth login falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}

func mustUnmarshalJSON(t *testing.T, raw string, dst any) {
	t.Helper()
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		t.Fatalf("JSON inválido: %v\nraw=%s", err, raw)
	}
}

func TestRF2_AuthAndKeysRemote(t *testing.T) {
	t.Run("RF-2: lexdag auth login/status/logout almacena PAT solo en SecretStore sin escribir secreto en config.json, bloquea HTTP no local y gestiona auth keys con bloqueo pat_agent", func(t *testing.T) {
		f := newRemoteCLIFixture(t)

		// HTTP remoto no local debe fallar con exit 2 INSECURE_TRANSPORT.
		code, stdout, _ := f.exec([]string{"--json", "auth", "login", "--server", "http://remoto.ejemplo.test", "--token-stdin"}, f.ownerPAT, nil)
		if code != 2 {
			t.Fatalf("esperaba code=2 para HTTP no local, got %d stdout=%s", code, stdout)
		}
		var errEnv jsonErrorEnvelope
		mustUnmarshalJSON(t, stdout, &errEnv)
		if errEnv.Error.Code != "INSECURE_TRANSPORT" {
			t.Fatalf("esperaba INSECURE_TRANSPORT, got %+v", errEnv)
		}

		// Login exitoso con PAT personal.
		f.loginOwner(t, "")

		// Verificar que config.json NO contiene el secreto PAT.
		rawCfg := readTestFile(t, f.cfgPath)
		if strings.Contains(rawCfg, f.ownerPAT) {
			t.Fatalf("CRÍTICO: config.json contiene el secreto PAT")
		}
		stored, err := f.secrets.Get(keyringService, profileAccount(defaultProfileName))
		if err != nil || stored != f.ownerPAT {
			t.Fatalf("SecretStore no contiene el PAT esperado: err=%v", err)
		}

		// auth status en vivo.
		code, stdout, stderr := f.exec([]string{"--json", "auth", "status"}, "", nil)
		if code != 0 {
			t.Fatalf("auth status falló: code=%d stderr=%s stdout=%s", code, stderr, stdout)
		}
		if strings.Contains(stdout, f.ownerPAT) {
			t.Fatalf("auth status filtró el PAT en stdout")
		}
		var statusResp struct {
			OK               bool   `json:"ok"`
			AuthMethod       string `json:"auth_method"`
			CredentialSource string `json:"credential_source"`
			Role             string `json:"role"`
		}
		mustUnmarshalJSON(t, stdout, &statusResp)
		if !statusResp.OK || statusResp.AuthMethod != "pat_personal" || statusResp.CredentialSource != "keychain" || statusResp.Role != "owner" {
			t.Fatalf("status inesperado: %+v", statusResp)
		}

		// auth status con --org ajena debe fallar con exit 1 FORBIDDEN.
		code, stdout, _ = f.exec([]string{"--json", "--org", f.orgB.ID.String(), "auth", "status"}, "", nil)
		if code != 1 {
			t.Fatalf("auth status con org ajena esperaba code=1, got %d stdout=%s", code, stdout)
		}
		mustUnmarshalJSON(t, stdout, &errEnv)
		if errEnv.Error.Code != "FORBIDDEN" {
			t.Fatalf("esperaba FORBIDDEN en auth status con org ajena, got %+v", errEnv)
		}

		// Generar clave local y probar auth keys register/list/revoke.
		keyPrefix := filepath.Join(t.TempDir(), "autor")
		code, stdout, stderr = f.exec([]string{"--json", "keygen", "--out", keyPrefix}, "", nil)
		if code != 0 {
			t.Fatalf("keygen falló: code=%d stderr=%s", code, stderr)
		}
		var kg keygenResultJSON
		mustUnmarshalJSON(t, stdout, &kg)

		// Con pat_agent -> 403 AGENT_ACTION_FORBIDDEN.
		code, stdout, _ = f.exec([]string{"--json", "auth", "keys", "register", "--public-key", kg.PublicKeyPath, "--label", "agente"}, "", map[string]string{
			"LEXDAG_TOKEN": f.agentPAT,
		})
		if code != 1 {
			t.Fatalf("pat_agent register esperaba code=1, got %d stdout=%s", code, stdout)
		}
		mustUnmarshalJSON(t, stdout, &errEnv)
		if errEnv.Error.Code != "AGENT_ACTION_FORBIDDEN" {
			t.Fatalf("esperaba AGENT_ACTION_FORBIDDEN, got %+v", errEnv)
		}

		// Con PAT personal -> registro, listado y revocación.
		code, stdout, stderr = f.exec([]string{"--json", "auth", "keys", "register", "--public-key", kg.PublicKeyPath, "--label", "laptop"}, "", nil)
		if code != 0 {
			t.Fatalf("auth keys register falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		code, stdout, _ = f.exec([]string{"--json", "auth", "keys", "list", "--active-only"}, "", nil)
		if code != 0 || !strings.Contains(stdout, kg.KeyID) {
			t.Fatalf("auth keys list no incluyó key_id=%s: code=%d stdout=%s", kg.KeyID, code, stdout)
		}
		code, stdout, _ = f.exec([]string{"--json", "auth", "keys", "revoke", kg.KeyID, "--reason", "rotación"}, "", nil)
		if code != 0 || !strings.Contains(stdout, "revoked_at") {
			t.Fatalf("auth keys revoke falló: code=%d stdout=%s", code, stdout)
		}

		// auth logout idempotente.
		for i := 0; i < 2; i++ {
			code, _, stderr = f.exec([]string{"--json", "auth", "logout"}, "", nil)
			if code != 0 {
				t.Fatalf("auth logout #%d falló: code=%d stderr=%s", i+1, code, stderr)
			}
		}
	})
}

func TestRF3_RepoAndBranchRemote(t *testing.T) {
	t.Run("RF-3: lexdag repo create/list/view/update (resolucion slug y uuid) y lexdag branch create/list/view/delete bloqueando borrado de main con PROTECTED_BRANCH_WRITE_FORBIDDEN", func(t *testing.T) {
		f := newRemoteCLIFixture(t)
		f.loginOwner(t, "")

		code, stdout, stderr := f.exec([]string{"--json", "repo", "create", "--slug", "contratos-saas", "--name", "Contratos SaaS"}, "", nil)
		if code != 0 {
			t.Fatalf("repo create falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var createResp struct {
			Repo struct {
				ID             string `json:"id"`
				Slug           string `json:"slug"`
				DefaultBranch  string `json:"default_branch"`
				HeadCommitHash string `json:"head_commit_hash"`
			} `json:"repo"`
		}
		mustUnmarshalJSON(t, stdout, &createResp)
		if createResp.Repo.DefaultBranch != "main" || len(createResp.Repo.HeadCommitHash) != 64 {
			t.Fatalf("repo create inesperado: %+v", createResp.Repo)
		}

		// Resolver por slug y por UUID.
		code, stdout, _ = f.exec([]string{"--json", "repo", "view", "contratos-saas"}, "", nil)
		if code != 0 || !strings.Contains(stdout, createResp.Repo.ID) {
			t.Fatalf("repo view por slug falló: code=%d stdout=%s", code, stdout)
		}
		code, stdout, _ = f.exec([]string{"--json", "repo", "view", createResp.Repo.ID}, "", nil)
		if code != 0 || !strings.Contains(stdout, "contratos-saas") {
			t.Fatalf("repo view por uuid falló: code=%d stdout=%s", code, stdout)
		}

		// Editor no puede archivar.
		code, stdout, _ = f.exec([]string{"--json", "repo", "update", "contratos-saas", "--archive"}, "", map[string]string{
			"LEXDAG_TOKEN": f.editorP,
		})
		if code != 1 || !strings.Contains(stdout, "FORBIDDEN") {
			t.Fatalf("editor --archive esperaba 403 FORBIDDEN, got code=%d stdout=%s", code, stdout)
		}
		// pat_agent no puede archivar.
		code, stdout, _ = f.exec([]string{"--json", "repo", "update", "contratos-saas", "--archive"}, "", map[string]string{
			"LEXDAG_TOKEN": f.agentPAT,
		})
		if code != 1 || !strings.Contains(stdout, "AGENT_ACTION_FORBIDDEN") {
			t.Fatalf("agent --archive esperaba AGENT_ACTION_FORBIDDEN, got code=%d stdout=%s", code, stdout)
		}

		// list y update nombre.
		code, stdout, _ = f.exec([]string{"--json", "repo", "list"}, "", nil)
		if code != 0 || !strings.Contains(stdout, "contratos-saas") {
			t.Fatalf("repo list falló: code=%d stdout=%s", code, stdout)
		}
		code, stdout, _ = f.exec([]string{"--json", "repo", "update", "contratos-saas", "--name", "Contratos Actualizado"}, "", nil)
		if code != 0 || !strings.Contains(stdout, "Contratos Actualizado") {
			t.Fatalf("repo update falló: code=%d stdout=%s", code, stdout)
		}

		// Ramas.
		code, stdout, stderr = f.exec([]string{"--json", "--repo", "contratos-saas", "branch", "create", "feat-cli"}, "", nil)
		if code != 0 {
			t.Fatalf("branch create falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		code, stdout, _ = f.exec([]string{"--json", "--repo", "contratos-saas", "branch", "list"}, "", nil)
		if code != 0 || !strings.Contains(stdout, "feat-cli") {
			t.Fatalf("branch list falló: code=%d stdout=%s", code, stdout)
		}
		code, stdout, _ = f.exec([]string{"--json", "--repo", "contratos-saas", "branch", "view", "feat-cli", "--tree"}, "", nil)
		if code != 0 || !strings.Contains(stdout, "repo_tree_hash") {
			t.Fatalf("branch view --tree falló: code=%d stdout=%s", code, stdout)
		}
		code, stdout, _ = f.exec([]string{"--json", "--repo", "contratos-saas", "branch", "delete", "feat-cli"}, "", nil)
		if code != 0 {
			t.Fatalf("branch delete falló: code=%d stdout=%s", code, stdout)
		}

		// Borrar main -> PROTECTED_BRANCH_WRITE_FORBIDDEN.
		code, stdout, _ = f.exec([]string{"--json", "--repo", "contratos-saas", "branch", "delete", "main"}, "", nil)
		if code != 1 {
			t.Fatalf("branch delete main esperaba code=1, got %d stdout=%s", code, stdout)
		}
		var errEnv jsonErrorEnvelope
		mustUnmarshalJSON(t, stdout, &errEnv)
		if errEnv.Error.Code != "PROTECTED_BRANCH_WRITE_FORBIDDEN" {
			t.Fatalf("esperaba PROTECTED_BRANCH_WRITE_FORBIDDEN, got %+v", errEnv)
		}
	})
}

func TestRF4_CommitSignDeleteAndRules(t *testing.T) {
	t.Run("RF-4: lexdag commit --sign firma Ed25519 via GET /tree con --delete y --rules, rechaza main/NON_FAST_FORWARD/clave revocada y soporta firma de servidor sin --sign", func(t *testing.T) {
		f := newRemoteCLIFixture(t)
		f.loginOwner(t, "contratos-commit")

		code, _, stderr := f.exec([]string{"--json", "repo", "create", "--slug", "contratos-commit", "--name", "Commit Repo"}, "", nil)
		if code != 0 {
			t.Fatalf("repo create falló: %s", stderr)
		}
		code, _, stderr = f.exec([]string{"--json", "branch", "create", "feat-cli"}, "", nil)
		if code != 0 {
			t.Fatalf("branch create falló: %s", stderr)
		}

		tmp := t.TempDir()
		keyPrefix := filepath.Join(tmp, "signer")
		code, stdout, stderr := f.exec([]string{"--json", "keygen", "--out", keyPrefix}, "", nil)
		if code != 0 {
			t.Fatalf("keygen falló: %s", stderr)
		}
		var kg keygenResultJSON
		mustUnmarshalJSON(t, stdout, &kg)

		code, stdout, stderr = f.exec([]string{"--json", "auth", "keys", "register", "--public-key", kg.PublicKeyPath, "--label", "dev"}, "", nil)
		if code != 0 {
			t.Fatalf("auth keys register falló: %s %s", stdout, stderr)
		}

		slaPath := filepath.Join(tmp, "sla-cloud.md")
		csaPath := filepath.Join(tmp, "csa-cloud.md")
		rulesPath := filepath.Join(tmp, "rules.yaml")
		writeTestFile(t, slaPath, "---\ndoc_key: sla-cloud\ntitle: SLA Cloud\ndoc_type: sla\nterms:\n  tope_sla:\n    value: \"100000\"\n    unit: USD\n---\n\n## 1. Disponibilidad {#disponibilidad}\n\n99.9 por ciento mensual.\n")
		writeTestFile(t, csaPath, "---\ndoc_key: csa-cloud\ntitle: CSA Cloud\ndoc_type: csa\nterms:\n  tope_csa:\n    value: \"100000\"\n    unit: USD\n---\n\n## 1. Responsabilidad {#tope-general}\n\nLimite estandar.\n")
		writeTestFile(t, rulesPath, "version: 1\nrules:\n  - id: tope-consistente\n    left:\n      doc_key: sla-cloud\n      term: tope_sla\n    op: \"=\"\n    right:\n      doc_key: csa-cloud\n      term: tope_csa\n    message: \"Los topes deben coincidir\"\n")

		// Commit firmado con dos documentos y reglas.
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "feat-cli", "-m", "alta inicial", "--sign", "--key", kg.PrivateKeyPath, "--rules", rulesPath, slaPath, csaPath}, "", nil)
		if code != 0 {
			t.Fatalf("commit --sign falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var c1 struct {
			Commit struct {
				CommitHash  string `json:"commit_hash"`
				SignerType  string `json:"signer_type"`
				SignerKeyID string `json:"signer_key_id"`
				Documents   []struct {
					DocKey string `json:"doc_key"`
				} `json:"documents"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &c1)
		if c1.Commit.SignerType != "user" || c1.Commit.SignerKeyID != kg.KeyID || len(c1.Commit.Documents) != 2 {
			t.Fatalf("commit --sign inesperado: %+v", c1.Commit)
		}
		if strings.Contains(stdout, "BEGIN PRIVATE KEY") {
			t.Fatalf("commit --sign filtró clave privada")
		}

		// Commit firmado con --delete sobre documento hermano (usando GET .../tree).
		f.advance(time.Second)
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "feat-cli", "-m", "baja csa", "--sign", "--key", kg.PrivateKeyPath, "--delete", "csa-cloud", "--delete-rules"}, "", nil)
		if code != 0 {
			t.Fatalf("commit --delete falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}

		// Commit sin --sign -> firmado por servidor.
		f.advance(time.Second)
		writeTestFile(t, slaPath, "---\ndoc_key: sla-cloud\ntitle: SLA Cloud\ndoc_type: sla\n---\n\n## 1. Disponibilidad {#disponibilidad}\n\n99.95 por ciento mensual.\n")
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "feat-cli", "-m", "ajuste servidor", slaPath}, "", nil)
		if code != 0 {
			t.Fatalf("commit servidor falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var c3 struct {
			Commit struct {
				SignerType string `json:"signer_type"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &c3)
		if c3.Commit.SignerType != "server" {
			t.Fatalf("esperaba signer_type=server, got %q", c3.Commit.SignerType)
		}

		// Commit --sign usando LEXDAG_TOKEN de otro usuario (editorA) con perfil de ownerA activo:
		// debe firmar con author_id de editorA (obtenido vía GET /auth/me), no con profile.UserID.
		f.advance(time.Second)
		editorKeyPrefix := filepath.Join(tmp, "editor-signer")
		code, stdout, stderr = f.exec([]string{"--json", "keygen", "--out", editorKeyPrefix}, "", nil)
		if code != 0 {
			t.Fatalf("keygen editor falló: %s", stderr)
		}
		var ekg keygenResultJSON
		mustUnmarshalJSON(t, stdout, &ekg)
		editorEnv := map[string]string{"LEXDAG_TOKEN": f.editorP}
		code, stdout, stderr = f.exec([]string{"--json", "auth", "keys", "register", "--public-key", ekg.PublicKeyPath, "--label", "editor"}, "", editorEnv)
		if code != 0 {
			t.Fatalf("auth keys register editor falló: %s %s", stdout, stderr)
		}
		writeTestFile(t, slaPath, "---\ndoc_key: sla-cloud\ntitle: SLA Cloud\ndoc_type: sla\n---\n\n## 1. Disponibilidad {#disponibilidad}\n\n99.99 por ciento mensual.\n")
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "feat-cli", "-m", "firmado editor via env", "--sign", "--key", ekg.PrivateKeyPath, slaPath}, "", editorEnv)
		if code != 0 {
			t.Fatalf("commit --sign con LEXDAG_TOKEN de otro usuario falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var cEditor struct {
			Commit struct {
				AuthorID    string `json:"author_id"`
				SignerType  string `json:"signer_type"`
				SignerKeyID string `json:"signer_key_id"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &cEditor)
		if cEditor.Commit.AuthorID != f.editorA.ID.String() || cEditor.Commit.SignerType != "user" || cEditor.Commit.SignerKeyID != ekg.KeyID {
			t.Fatalf("commit --sign con LEXDAG_TOKEN inesperado: %+v", cEditor.Commit)
		}

		// Intento directo sobre main -> PROTECTED_BRANCH_WRITE_FORBIDDEN.
		code, stdout, _ = f.exec([]string{"--json", "commit", "--branch", "main", "-m", "prohibido", slaPath}, "", nil)
		if code != 1 || !strings.Contains(stdout, "PROTECTED_BRANCH_WRITE_FORBIDDEN") {
			t.Fatalf("commit en main esperaba PROTECTED_BRANCH_WRITE_FORBIDDEN, got code=%d stdout=%s", code, stdout)
		}

		// Revocar clave -> commit --sign debe fallar con INVALID_SIGNATURE.
		f.advance(time.Second)
		code, stdout, _ = f.exec([]string{"--json", "auth", "keys", "revoke", kg.KeyID}, "", nil)
		if code != 0 {
			t.Fatalf("revoke falló: code=%d stdout=%s", code, stdout)
		}
		f.advance(time.Second)
		code, stdout, _ = f.exec([]string{"--json", "commit", "--branch", "feat-cli", "-m", "clave revocada", "--sign", "--key", kg.PrivateKeyPath, slaPath}, "", nil)
		if code != 1 || !strings.Contains(stdout, "INVALID_SIGNATURE") {
			t.Fatalf("commit con clave revocada esperaba INVALID_SIGNATURE, got code=%d stdout=%s", code, stdout)
		}

		// NON_FAST_FORWARD al interceptar GET .../tree con un HEAD obsoleto.
		staleHead := c1.Commit.CommitHash
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/tree") {
				req, _ := http.NewRequestWithContext(r.Context(), r.Method, f.ts.URL+r.URL.RequestURI(), nil)
				req.Header.Set("Authorization", r.Header.Get("Authorization"))
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				defer func() { _ = resp.Body.Close() }()
				var m map[string]any
				_ = json.NewDecoder(resp.Body).Decode(&m)
				m["head_commit_hash"] = staleHead
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(m)
				return
			}
			body, _ := io.ReadAll(r.Body)
			req, _ := http.NewRequestWithContext(r.Context(), r.Method, f.ts.URL+r.URL.RequestURI(), bytes.NewReader(body))
			req.Header = r.Header.Clone()
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			for k, vs := range resp.Header {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}))
		defer proxy.Close()

		code, stdout, _ = f.exec([]string{"--json", "--server", proxy.URL, "commit", "--branch", "feat-cli", "-m", "head obsoleto", slaPath}, "", nil)
		if code != 1 || !strings.Contains(stdout, "NON_FAST_FORWARD") {
			t.Fatalf("esperaba NON_FAST_FORWARD, got code=%d stdout=%s", code, stdout)
		}
	})
}

func TestRF5_BlameEndpointAndCLI(t *testing.T) {
	t.Run("RF-5: GET .../blame y lexdag blame atribuyen clausulas ignorando renumeracion ordinal pura, listan historial de clausula y preambulo y aislan cross-tenant con 404", func(t *testing.T) {
		f := newRemoteCLIFixture(t)
		f.loginOwner(t, "blame-repo")

		code, stdout, stderr := f.exec([]string{"--json", "repo", "create", "--slug", "blame-repo", "--name", "Blame Repo"}, "", nil)
		if code != 0 {
			t.Fatalf("repo create falló: %s", stderr)
		}
		var repoResp struct {
			Repo struct {
				ID string `json:"id"`
			} `json:"repo"`
		}
		mustUnmarshalJSON(t, stdout, &repoResp)

		code, _, stderr = f.exec([]string{"--json", "branch", "create", "trabajo"}, "", nil)
		if code != 0 {
			t.Fatalf("branch create falló: %s", stderr)
		}

		tmp := t.TempDir()
		docPath := filepath.Join(tmp, "csa-cloud.md")

		// C1: introduce #preambulo y #tope-general (## 4.1).
		writeTestFile(t, docPath, "---\ndoc_key: csa-cloud\ntitle: CSA\ndoc_type: csa\n---\n\nPreámbulo inicial.\n\n## 4.1 Limitación de responsabilidad {#tope-general}\n\nTexto original del tope.\n")
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "trabajo", "-m", "C1 inicial", docPath}, "", nil)
		if code != 0 {
			t.Fatalf("C1 falló: %s %s", stdout, stderr)
		}
		var c1 struct {
			Commit struct {
				CommitHash string `json:"commit_hash"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &c1)

		// C2: solo reordena/renumera ## 4.1 -> ## 7.1 sin cambiar texto ni encabezado normalizado.
		f.advance(time.Second)
		writeTestFile(t, docPath, "---\ndoc_key: csa-cloud\ntitle: CSA\ndoc_type: csa\n---\n\nPreámbulo inicial.\n\n## 1. Definiciones {#definiciones}\n\nCláusula nueva.\n\n## 7.1 Limitación de responsabilidad {#tope-general}\n\nTexto original del tope.\n")
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "trabajo", "-m", "C2 renumeracion", docPath}, "", nil)
		if code != 0 {
			t.Fatalf("C2 falló: %s %s", stdout, stderr)
		}
		var c2 struct {
			Commit struct {
				CommitHash string `json:"commit_hash"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &c2)

		// Tras C2, atribución de #tope-general DEBE seguir apuntando a C1.
		code, stdout, stderr = f.exec([]string{"--json", "blame", "csa-cloud", "--branch", "trabajo"}, "", nil)
		if code != 0 {
			t.Fatalf("blame tras C2 falló: %s %s", stdout, stderr)
		}
		var blameAfterC2 struct {
			Blame struct {
				Mode    string `json:"mode"`
				Entries []struct {
					ClauseID   string `json:"clause_id"`
					CommitHash string `json:"commit_hash"`
				} `json:"entries"`
			} `json:"blame"`
		}
		mustUnmarshalJSON(t, stdout, &blameAfterC2)
		foundTope := false
		for _, e := range blameAfterC2.Blame.Entries {
			if e.ClauseID == "tope-general" {
				foundTope = true
				if e.CommitHash != c1.Commit.CommitHash {
					t.Fatalf("tras renumeración C2, #tope-general atribuyó a %s en vez de C1 %s", e.CommitHash, c1.Commit.CommitHash)
				}
			}
		}
		if !foundTope {
			t.Fatalf("no se encontró #tope-general en blame tras C2: %+v", blameAfterC2)
		}

		// C3: modifica el cuerpo de #tope-general.
		f.advance(time.Second)
		writeTestFile(t, docPath, "---\ndoc_key: csa-cloud\ntitle: CSA\ndoc_type: csa\n---\n\nPreámbulo inicial.\n\n## 1. Definiciones {#definiciones}\n\nCláusula nueva.\n\n## 7.1 Limitación de responsabilidad {#tope-general}\n\nTexto modificado del tope.\n")
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "trabajo", "-m", "C3 edicion cuerpo", docPath}, "", nil)
		if code != 0 {
			t.Fatalf("C3 falló: %s %s", stdout, stderr)
		}
		var c3 struct {
			Commit struct {
				CommitHash string `json:"commit_hash"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &c3)

		// Tras C3, atribución en modo documento de #tope-general DEBE apuntar a C3.
		code, stdout, stderr = f.exec([]string{"--json", "blame", "csa-cloud", "--branch", "trabajo"}, "", nil)
		if code != 0 {
			t.Fatalf("blame tras C3 falló: %s %s", stdout, stderr)
		}
		var blameAfterC3 struct {
			Blame struct {
				Mode    string `json:"mode"`
				Entries []struct {
					ClauseID   string `json:"clause_id"`
					CommitHash string `json:"commit_hash"`
				} `json:"entries"`
			} `json:"blame"`
		}
		mustUnmarshalJSON(t, stdout, &blameAfterC3)
		foundTope = false
		for _, e := range blameAfterC3.Blame.Entries {
			if e.ClauseID == "tope-general" {
				foundTope = true
				if e.CommitHash != c3.Commit.CommitHash {
					t.Fatalf("tras edición C3, #tope-general atribuyó a %s en vez de C3 %s", e.CommitHash, c3.Commit.CommitHash)
				}
			}
		}
		if !foundTope {
			t.Fatalf("no se encontró #tope-general en blame tras C3: %+v", blameAfterC3)
		}

		// Historial de #tope-general: C3 (modified), C2 (moved), C1 (added).
		code, stdout, stderr = f.exec([]string{"--json", "blame", "csa-cloud", "#tope-general", "--branch", "trabajo"}, "", nil)
		if code != 0 {
			t.Fatalf("blame cláusula falló: %s %s", stdout, stderr)
		}
		var hist struct {
			Blame struct {
				Mode    string `json:"mode"`
				Entries []struct {
					Event      string `json:"event"`
					CommitHash string `json:"commit_hash"`
				} `json:"entries"`
			} `json:"blame"`
		}
		mustUnmarshalJSON(t, stdout, &hist)
		if hist.Blame.Mode != "clause" || len(hist.Blame.Entries) != 3 {
			t.Fatalf("historial inesperado: %+v", hist)
		}
		if hist.Blame.Entries[0].CommitHash != c3.Commit.CommitHash || hist.Blame.Entries[0].Event != "modified" {
			t.Fatalf("evento[0] esperado C3 modified, got %+v", hist.Blame.Entries[0])
		}
		if hist.Blame.Entries[1].CommitHash != c2.Commit.CommitHash || hist.Blame.Entries[1].Event != "moved" {
			t.Fatalf("evento[1] esperado C2 moved, got %+v", hist.Blame.Entries[1])
		}
		if hist.Blame.Entries[2].CommitHash != c1.Commit.CommitHash || hist.Blame.Entries[2].Event != "added" {
			t.Fatalf("evento[2] esperado C1 added, got %+v", hist.Blame.Entries[2])
		}

		// Historial de #preambulo: solo C1 (added).
		code, stdout, _ = f.exec([]string{"--json", "blame", "csa-cloud", "#preambulo", "--branch", "trabajo"}, "", nil)
		if code != 0 {
			t.Fatalf("blame #preambulo falló: %s", stdout)
		}
		mustUnmarshalJSON(t, stdout, &hist)
		if len(hist.Blame.Entries) != 1 || hist.Blame.Entries[0].CommitHash != c1.Commit.CommitHash {
			t.Fatalf("historial #preambulo inesperado: %+v", hist)
		}

		// Cross-tenant orgB -> 404 RESOURCE_NOT_FOUND.
		code, stdout, _ = f.exec([]string{"--json", "--org", f.orgA.ID.String(), "--repo", repoResp.Repo.ID, "blame", "csa-cloud", "--branch", "trabajo"}, "", map[string]string{
			"LEXDAG_TOKEN": f.orgBPAT,
		})
		if code != 1 {
			t.Fatalf("cross-tenant orgB esperaba code=1, got %d stdout=%s", code, stdout)
		}
		// Acceso con orgB y repoID de orgA -> 404 RESOURCE_NOT_FOUND.
		code, stdout, _ = f.exec([]string{"--json", "--org", f.orgB.ID.String(), "--repo", repoResp.Repo.ID, "blame", "csa-cloud", "--branch", "trabajo"}, "", map[string]string{
			"LEXDAG_TOKEN": f.orgBPAT,
		})
		if code != 1 || !strings.Contains(stdout, "RESOURCE_NOT_FOUND") {
			t.Fatalf("cross-tenant RLS esperaba 404 RESOURCE_NOT_FOUND, got code=%d stdout=%s", code, stdout)
		}
	})
}

func TestRF6_EvidenceCLI(t *testing.T) {
	t.Run("RF-6: lexdag evidence add-clause-ref/upload/list/view/download verifica SHA-256 en carga y descarga atomica y falla cerrado ante HASH_MISMATCH", func(t *testing.T) {
		f := newRemoteCLIFixture(t)
		f.loginOwner(t, "ev-repo")

		code, _, stderr := f.exec([]string{"--json", "repo", "create", "--slug", "ev-repo", "--name", "Evidence Repo"}, "", nil)
		if code != 0 {
			t.Fatalf("repo create falló: %s", stderr)
		}
		code, _, stderr = f.exec([]string{"--json", "branch", "create", "feat-ev"}, "", nil)
		if code != 0 {
			t.Fatalf("branch create falló: %s", stderr)
		}

		tmp := t.TempDir()
		docPath := filepath.Join(tmp, "sla-cloud.md")
		writeTestFile(t, docPath, "---\ndoc_key: sla-cloud\ntitle: SLA\ndoc_type: sla\n---\n\n## 1. Disponibilidad {#disp}\n\n99.9 por ciento.\n")
		code, stdout, stderr := f.exec([]string{"--json", "commit", "--branch", "feat-ev", "-m", "commit base", docPath}, "", nil)
		if code != 0 {
			t.Fatalf("commit falló: %s %s", stdout, stderr)
		}
		var cResp struct {
			Commit struct {
				CommitHash string `json:"commit_hash"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &cResp)

		// add-clause-ref.
		code, stdout, stderr = f.exec([]string{"--json", "evidence", "add-clause-ref", "--title", "Ref SLA", "--commit", cResp.Commit.CommitHash, "--doc", "sla-cloud", "--clause", "#disp"}, "", nil)
		if code != 0 {
			t.Fatalf("add-clause-ref falló: %s %s", stdout, stderr)
		}

		// upload attachment.
		attContent := "anexo técnico verificable de evidencia lexdag\n"
		attPath := filepath.Join(tmp, "anexo.txt")
		writeTestFile(t, attPath, attContent)
		sum := sha256.Sum256([]byte(attContent))
		wantSHA := hex.EncodeToString(sum[:])

		code, stdout, stderr = f.exec([]string{"--json", "evidence", "upload", attPath, "--title", "Anexo Técnico"}, "", nil)
		if code != 0 {
			t.Fatalf("evidence upload falló: %s %s", stdout, stderr)
		}
		var evResp struct {
			Evidence struct {
				ID            string `json:"id"`
				ContentSHA256 string `json:"content_sha256"`
			} `json:"evidence"`
		}
		mustUnmarshalJSON(t, stdout, &evResp)
		if evResp.Evidence.ContentSHA256 != wantSHA {
			t.Fatalf("SHA-256 inesperado: got %s want %s", evResp.Evidence.ContentSHA256, wantSHA)
		}

		// list y view (sin blob_key).
		code, stdout, _ = f.exec([]string{"--json", "evidence", "list", "--kind", "attachment"}, "", nil)
		if code != 0 || !strings.Contains(stdout, evResp.Evidence.ID) {
			t.Fatalf("evidence list falló: %d %s", code, stdout)
		}
		code, stdout, _ = f.exec([]string{"--json", "evidence", "view", evResp.Evidence.ID}, "", nil)
		if code != 0 || strings.Contains(stdout, "blob_key") {
			t.Fatalf("evidence view inválido o filtró blob_key: %d %s", code, stdout)
		}

		// download exitoso.
		outPath := filepath.Join(tmp, "descarga.txt")
		code, stdout, stderr = f.exec([]string{"--json", "evidence", "download", evResp.Evidence.ID, "--out", outPath}, "", nil)
		if code != 0 {
			t.Fatalf("evidence download falló: %s %s", stdout, stderr)
		}
		if got := readTestFile(t, outPath); got != attContent {
			t.Fatalf("contenido descargado distinto: %q", got)
		}

		// download sobre archivo alterado en tránsito -> HASH_MISMATCH y sin dejar archivo destino.
		tamperProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			req, _ := http.NewRequestWithContext(r.Context(), r.Method, f.ts.URL+r.URL.RequestURI(), nil)
			req.Header.Set("Authorization", r.Header.Get("Authorization"))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			for k, vs := range resp.Header {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			data, _ := io.ReadAll(resp.Body)
			if strings.HasSuffix(r.URL.Path, "/download") && len(data) > 0 {
				data[0] ^= 0xff
			}
			_, _ = w.Write(data)
		}))
		defer tamperProxy.Close()

		badOut := filepath.Join(tmp, "corrupto.txt")
		code, stdout, _ = f.exec([]string{"--json", "--server", tamperProxy.URL, "evidence", "download", evResp.Evidence.ID, "--out", badOut}, "", nil)
		if code != 1 || !strings.Contains(stdout, "HASH_MISMATCH") {
			t.Fatalf("esperaba HASH_MISMATCH, got code=%d stdout=%s", code, stdout)
		}
		if _, statErr := os.Stat(badOut); !os.IsNotExist(statErr) {
			t.Fatalf("no debería existir %s tras fallo HASH_MISMATCH", badOut)
		}
	})
}

func TestRF7_PRLifecycleAndConflictsCLI(t *testing.T) {
	t.Run("RF-7: lexdag pr create/list/view/update/diff/citation/checks/gates y sync manejan flujo completo y 409 MERGE_CONFLICT sin exponer approve ni merge", func(t *testing.T) {
		f := newRemoteCLIFixture(t)
		f.loginOwner(t, "pr-repo")

		code, stdout, stderr := f.exec([]string{"--json", "repo", "create", "--slug", "pr-repo", "--name", "PR Repo"}, "", nil)
		if code != 0 {
			t.Fatalf("repo create falló: %s", stderr)
		}
		var repoResp struct {
			Repo struct {
				ID string `json:"id"`
			} `json:"repo"`
		}
		mustUnmarshalJSON(t, stdout, &repoResp)
		repoUUID := uuid.MustParse(repoResp.Repo.ID)

		// Preparar commit base en main vía pr/repo service + rama feat-pr.
		orgCtx := auth.OrgContext{
			Principal: auth.Principal{
				UserID:      f.ownerA.ID,
				DisplayName: f.ownerA.DisplayName,
				Method:      governance.AuthMethodSession,
			},
			OrganizationID:  f.orgA.ID,
			LiveRole:        governance.RoleOwner,
			EffectiveScopes: governance.RoleScopes(governance.RoleOwner),
		}
		code, _, stderr = f.exec([]string{"--json", "branch", "create", "feat-pr"}, "", nil)
		if code != 0 {
			t.Fatalf("branch create feat-pr falló: %s", stderr)
		}
		tmp := t.TempDir()
		docPath := filepath.Join(tmp, "sla-cloud.md")
		writeTestFile(t, docPath, "---\ndoc_key: sla-cloud\ntitle: SLA\ndoc_type: sla\n---\n\n## 1. Disponibilidad {#disp}\n\n99.9 por ciento mensual.\n")
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "feat-pr", "-m", "propuesta sla", docPath}, "", nil)
		if code != 0 {
			t.Fatalf("commit feat-pr falló: %s %s", stdout, stderr)
		}
		var cResp struct {
			Commit struct {
				CommitHash string `json:"commit_hash"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &cResp)

		// Crear evidencia para citar.
		code, stdout, stderr = f.exec([]string{"--json", "evidence", "add-clause-ref", "--title", "Soporte", "--commit", cResp.Commit.CommitHash, "--doc", "sla-cloud", "--clause", "disp"}, "", nil)
		if code != 0 {
			t.Fatalf("add-clause-ref falló: %s %s", stdout, stderr)
		}
		var evResp struct {
			Evidence struct {
				ID string `json:"id"`
			} `json:"evidence"`
		}
		mustUnmarshalJSON(t, stdout, &evResp)

		// pr create / list / view (con nota HITL web-only) / update / diff.
		code, stdout, stderr = f.exec([]string{"--json", "pr", "create", "--branch", "feat-pr", "--title", "Agregar SLA"}, "", nil)
		if code != 0 {
			t.Fatalf("pr create falló: %s %s", stdout, stderr)
		}
		var prResp struct {
			PR struct {
				ID string `json:"id"`
			} `json:"pr"`
		}
		mustUnmarshalJSON(t, stdout, &prResp)
		prID := prResp.PR.ID

		code, stdout, _ = f.exec([]string{"--json", "pr", "list"}, "", nil)
		if code != 0 || !strings.Contains(stdout, prID) {
			t.Fatalf("pr list falló: %d %s", code, stdout)
		}
		code, stdout, _ = f.exec([]string{"pr", "view", prID}, "", nil)
		if code != 0 || !strings.Contains(stdout, "interfaz web") {
			t.Fatalf("pr view debe mostrar guía HITL web-only: %d %s", code, stdout)
		}
		code, _, stderr = f.exec([]string{"--json", "pr", "update", prID, "--title", "Agregar SLA v1"}, "", nil)
		if code != 0 {
			t.Fatalf("pr update falló: %s", stderr)
		}
		code, stdout, _ = f.exec([]string{"--json", "pr", "diff", prID}, "", nil)
		if code != 0 || !strings.Contains(stdout, "doc:sla-cloud") {
			t.Fatalf("pr diff falló: %d %s", code, stdout)
		}

		// Citas add/list/remove.
		code, stdout, stderr = f.exec([]string{"--json", "pr", "citation", "add", prID, "--target", "doc:sla-cloud", "--evidence", evResp.Evidence.ID}, "", nil)
		if code != 0 {
			t.Fatalf("citation add falló: %s %s", stdout, stderr)
		}
		var citResp struct {
			Citation struct {
				ID string `json:"id"`
			} `json:"citation"`
		}
		mustUnmarshalJSON(t, stdout, &citResp)
		code, stdout, _ = f.exec([]string{"--json", "pr", "citation", "list", prID}, "", nil)
		if code != 0 || !strings.Contains(stdout, citResp.Citation.ID) {
			t.Fatalf("citation list falló: %d %s", code, stdout)
		}
		code, _, stderr = f.exec([]string{"--json", "pr", "citation", "remove", prID, citResp.Citation.ID}, "", nil)
		if code != 0 {
			t.Fatalf("citation remove falló: %s", stderr)
		}

		// checks (GET) y checks --retry (POST) + gates.
		code, stdout, _ = f.exec([]string{"--json", "pr", "checks", prID}, "", nil)
		if code != 0 || !strings.Contains(stdout, "dangling_refs") {
			t.Fatalf("pr checks falló: %d %s", code, stdout)
		}
		code, stdout, _ = f.exec([]string{"--json", "pr", "checks", prID, "--retry"}, "", nil)
		if code != 0 || !strings.Contains(stdout, "term_rules") {
			t.Fatalf("pr checks --retry falló: %d %s", code, stdout)
		}
		code, stdout, _ = f.exec([]string{"--json", "pr", "gates", prID}, "", nil)
		if code != 0 || !strings.Contains(stdout, "gate1_citations") {
			t.Fatalf("pr gates falló: %d %s", code, stdout)
		}

		// Avanzar main sin conflicto (otro documento) y probar sync limpio -> is_pure_sync: true.
		f.advance(time.Second)
		otherBranch, err := f.repoSvc.CreateBranch(context.Background(), orgCtx, repoUUID, repo.CreateBranchInput{Name: "other-main"})
		if err != nil {
			t.Fatalf("CreateBranch other-main: %v", err)
		}
		otherCommit, err := f.repoSvc.CreateCommit(context.Background(), orgCtx, repoUUID, otherBranch.Name, repo.CreateCommitInput{
			ExpectedParentHash: otherBranch.HeadCommitHash,
			Message:            "nda en main",
			Documents:          []repo.CommitDocumentInput{{Markdown: "---\ndoc_key: nda-mutuo\ntitle: NDA\ndoc_type: nda\n---\n\n## 1. Objeto {#objeto}\n\nConfidencial.\n"}},
		})
		if err != nil {
			t.Fatalf("CreateCommit other-main: %v", err)
		}
		// Mover main a otherCommit para simular avance concurrente de main en la prueba.
		mainBr, brErr := f.repoSvc.GetBranch(context.Background(), orgCtx, repoUUID, "main")
		if brErr != nil {
			t.Fatalf("GetBranch main: %v", brErr)
		}
		if err := postgres.WithTenantTx(context.Background(), f.pool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, casErr := q.UpdateProtectedBranchHeadCAS(ctx, db.UpdateProtectedBranchHeadCASParams{
				NewHeadCommitHash:  otherCommit.CommitHash,
				UpdatedAt:          pgtype.Timestamptz{Time: f.now.UTC(), Valid: true},
				OrganizationID:     f.orgA.ID,
				RepoID:             repoUUID,
				ExpectedTargetHash: mainBr.HeadCommitHash,
			})
			return casErr
		}); err != nil {
			t.Fatalf("avanzar main para sync limpio: %v", err)
		}

		f.advance(time.Second)
		code, stdout, stderr = f.exec([]string{"--json", "pr", "sync", prID}, "", nil)
		if code != 0 {
			t.Fatalf("pr sync limpio falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var syncResp struct {
			Sync struct {
				Synced     bool `json:"synced"`
				IsPureSync bool `json:"is_pure_sync"`
			} `json:"sync"`
		}
		mustUnmarshalJSON(t, stdout, &syncResp)
		if !syncResp.Sync.Synced || !syncResp.Sync.IsPureSync {
			t.Fatalf("pr sync limpio inesperado: %+v", syncResp)
		}

		// Conflicto real 3-way merge -> 409 MERGE_CONFLICT.
		f.advance(time.Second)
		conflictCommit, err := f.repoSvc.CreateCommit(context.Background(), orgCtx, repoUUID, otherBranch.Name, repo.CreateCommitInput{
			ExpectedParentHash: otherCommit.CommitHash,
			Message:            "conflicto sla en main",
			Documents:          []repo.CommitDocumentInput{{Markdown: "---\ndoc_key: sla-cloud\ntitle: SLA\ndoc_type: sla\n---\n\n## 1. Disponibilidad {#disp}\n\n99.5 por ciento mensual (main).\n"}},
		})
		if err != nil {
			t.Fatalf("CreateCommit conflicto: %v", err)
		}
		if err := postgres.WithTenantTx(context.Background(), f.pool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, casErr := q.UpdateProtectedBranchHeadCAS(ctx, db.UpdateProtectedBranchHeadCASParams{
				NewHeadCommitHash:  conflictCommit.CommitHash,
				UpdatedAt:          pgtype.Timestamptz{Time: f.now.UTC(), Valid: true},
				OrganizationID:     f.orgA.ID,
				RepoID:             repoUUID,
				ExpectedTargetHash: otherCommit.CommitHash,
			})
			return casErr
		}); err != nil {
			t.Fatalf("avanzar main conflicto: %v", err)
		}

		code, stdout, _ = f.exec([]string{"--json", "pr", "sync", prID}, "", nil)
		if code != 1 {
			t.Fatalf("pr sync conflicto esperaba code=1, got %d stdout=%s", code, stdout)
		}
		var conflictEnv jsonErrorEnvelope
		mustUnmarshalJSON(t, stdout, &conflictEnv)
		if conflictEnv.Error.Code != "MERGE_CONFLICT" || len(conflictEnv.Error.Conflicts) == 0 {
			t.Fatalf("esperaba MERGE_CONFLICT con conflicts[], got %+v", conflictEnv)
		}
	})
}

func TestRF8_VerifyRemoteCommitIndependent(t *testing.T) {
	t.Run("RF-8: lexdag verify --remote-commit ejecuta doble verificacion servidor + Ed25519 local (incl. clave revocada historica valida y deteccion de firma alterada) preservando modos v0.1", func(t *testing.T) {
		f := newRemoteCLIFixture(t)
		f.loginOwner(t, "verify-repo")

		code, _, stderr := f.exec([]string{"--json", "repo", "create", "--slug", "verify-repo", "--name", "Verify Repo"}, "", nil)
		if code != 0 {
			t.Fatalf("repo create falló: %s", stderr)
		}
		code, _, stderr = f.exec([]string{"--json", "branch", "create", "feat-v"}, "", nil)
		if code != 0 {
			t.Fatalf("branch create falló: %s", stderr)
		}

		tmp := t.TempDir()
		keyPrefix := filepath.Join(tmp, "author")
		code, stdout, stderr := f.exec([]string{"--json", "keygen", "--out", keyPrefix}, "", nil)
		if code != 0 {
			t.Fatalf("keygen falló: %s", stderr)
		}
		var kg keygenResultJSON
		mustUnmarshalJSON(t, stdout, &kg)

		code, stdout, stderr = f.exec([]string{"--json", "auth", "keys", "register", "--public-key", kg.PublicKeyPath, "--label", "hw"}, "", nil)
		if code != 0 {
			t.Fatalf("register key falló: %s %s", stdout, stderr)
		}

		docPath := filepath.Join(tmp, "sla-cloud.md")
		writeTestFile(t, docPath, "---\ndoc_key: sla-cloud\ntitle: SLA\ndoc_type: sla\n---\n\n## 1. Disponibilidad {#disp}\n\n99.9 por ciento.\n")
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "feat-v", "-m", "firmado usuario", "--sign", "--key", kg.PrivateKeyPath, docPath}, "", nil)
		if code != 0 {
			t.Fatalf("commit --sign falló: %s %s", stdout, stderr)
		}
		var userCommit struct {
			Commit struct {
				CommitHash string `json:"commit_hash"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &userCommit)

		// Revocar la clave DESPUÉS de server_received_at.
		f.advance(2 * time.Second)
		code, stdout, _ = f.exec([]string{"--json", "auth", "keys", "revoke", kg.KeyID, "--reason", "rotacion"}, "", nil)
		if code != 0 {
			t.Fatalf("revoke falló: %d %s", code, stdout)
		}

		// verify --remote-commit debe pasar en modo histórico con key_revoked: true.
		code, stdout, stderr = f.exec([]string{"--json", "verify", "--remote-commit", userCommit.Commit.CommitHash}, "", nil)
		if code != 0 {
			t.Fatalf("verify --remote-commit histórico falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
		var vr verifyRemoteCommitResultJSON
		mustUnmarshalJSON(t, stdout, &vr)
		if !vr.Valid || !vr.ServerVerified || !vr.ClientSignatureVerified || !vr.KeyRevoked {
			t.Fatalf("reporte verify remoto inesperado: %+v", vr)
		}

		// Commit firmado por servidor -> también válido.
		f.advance(time.Second)
		writeTestFile(t, docPath, "---\ndoc_key: sla-cloud\ntitle: SLA\ndoc_type: sla\n---\n\n## 1. Disponibilidad {#disp}\n\n99.95 por ciento.\n")
		code, stdout, stderr = f.exec([]string{"--json", "commit", "--branch", "feat-v", "-m", "firmado servidor", docPath}, "", nil)
		if code != 0 {
			t.Fatalf("commit servidor falló: %s %s", stdout, stderr)
		}
		var srvCommit struct {
			Commit struct {
				CommitHash string `json:"commit_hash"`
			} `json:"commit"`
		}
		mustUnmarshalJSON(t, stdout, &srvCommit)
		code, stdout, stderr = f.exec([]string{"--json", "verify", "--remote-commit", srvCommit.Commit.CommitHash}, "", nil)
		if code != 0 {
			t.Fatalf("verify --remote-commit servidor falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}

		// Simular servidor comprometido que devuelve valid:true pero con signature_hex alterada.
		lyingProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			req, _ := http.NewRequestWithContext(r.Context(), r.Method, f.ts.URL+r.URL.RequestURI(), nil)
			req.Header.Set("Authorization", r.Header.Get("Authorization"))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			if r.URL.Path == "/api/v1/orgs/"+f.orgA.ID.String()+"/repos/"+verifyRepoID(t, f)+"/commits/"+srvCommit.Commit.CommitHash {
				var detail map[string]any
				_ = json.NewDecoder(resp.Body).Decode(&detail)
				detail["signature_hex"] = strings.Repeat("0", 128)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(detail)
				return
			}
			for k, vs := range resp.Header {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}))
		defer lyingProxy.Close()

		code, stdout, _ = f.exec([]string{"--json", "--server", lyingProxy.URL, "verify", "--remote-commit", srvCommit.Commit.CommitHash}, "", nil)
		if code != 1 || !strings.Contains(stdout, "INVALID_SIGNATURE") {
			t.Fatalf("cliente debe detectar firma alterada aun con servidor mintiendo valid=true: code=%d stdout=%s", code, stdout)
		}

		// Simular reporte de /verify inconsistente con metadatos de GetCommit -> INVALID_SIGNATURE.
		mismatchProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			req, _ := http.NewRequestWithContext(r.Context(), r.Method, f.ts.URL+r.URL.RequestURI(), nil)
			req.Header.Set("Authorization", r.Header.Get("Authorization"))
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			if strings.HasSuffix(r.URL.Path, "/verify") {
				var report map[string]any
				_ = json.NewDecoder(resp.Body).Decode(&report)
				report["repo_tree_hash"] = strings.Repeat("f", 64)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(report)
				return
			}
			for k, vs := range resp.Header {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, resp.Body)
		}))
		defer mismatchProxy.Close()

		code, stdout, _ = f.exec([]string{"--json", "--server", mismatchProxy.URL, "verify", "--remote-commit", srvCommit.Commit.CommitHash}, "", nil)
		if code != 1 || !strings.Contains(stdout, "INVALID_SIGNATURE") {
			t.Fatalf("cliente debe detectar discrepancia entre /verify y /commits: code=%d stdout=%s", code, stdout)
		}

		// Modo local v0.1 sigue intacto.
		code, stdout, stderr = f.exec([]string{"--json", "verify", docPath}, "", nil)
		if code != 0 || !strings.Contains(stdout, "repo_tree_hash") {
			t.Fatalf("verify local v0.1 falló: code=%d stdout=%s stderr=%s", code, stdout, stderr)
		}
	})
}

func verifyRepoID(t *testing.T, f *remoteCLIFixture) string {
	t.Helper()
	code, stdout, stderr := f.exec([]string{"--json", "repo", "view", "verify-repo"}, "", nil)
	if code != 0 {
		t.Fatalf("repo view verify-repo falló: %s %s", stdout, stderr)
	}
	var resp struct {
		Repo struct {
			ID string `json:"id"`
		} `json:"repo"`
	}
	mustUnmarshalJSON(t, stdout, &resp)
	return resp.Repo.ID
}
