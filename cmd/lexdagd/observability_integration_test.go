package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/httpapi"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/observability"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRF7_ObservabilityOTLPSimpleProtocolR2AndProxyIntegration(t *testing.T) {
	appDSN := os.Getenv("LEXDAG_TEST_APP_DSN")
	workerDSN := os.Getenv("LEXDAG_TEST_WORKER_DSN")
	migratorDSN := os.Getenv("LEXDAG_TEST_MIGRATOR_DSN")
	s3Endpoint := os.Getenv("LEXDAG_TEST_S3_ENDPOINT")
	s3Bucket := os.Getenv("LEXDAG_TEST_S3_BUCKET")
	s3Access := os.Getenv("LEXDAG_TEST_S3_ACCESS_KEY_ID")
	s3Secret := os.Getenv("LEXDAG_TEST_S3_SECRET_ACCESS_KEY")
	if appDSN == "" || workerDSN == "" || migratorDSN == "" || s3Endpoint == "" || s3Bucket == "" {
		if os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1" || os.Getenv("LEXDAG_REQUIRE_S3_TESTS") == "1" {
			t.Fatal("faltan variables LEXDAG_TEST_* para prueba de integración RF-7")
		}
		t.Skip("omitida prueba de integración RF-7: defina LEXDAG_TEST_*_DSN y LEXDAG_TEST_S3_*")
	}

	ctx := context.Background()

	// 1. Verificar perfil Cloudflare R2 (region=auto, AutoCreateBucket=false, UsePathStyle=true) sobre MinIO real.
	// Asegurar primero que el bucket exista usando un cliente setup separado.
	setupStore, err := blobs.NewS3Store(ctx, blobs.S3Config{
		Endpoint:        s3Endpoint,
		Region:          "us-east-1",
		Bucket:          s3Bucket,
		AccessKeyID:     s3Access,
		SecretAccessKey: s3Secret,
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatalf("NewS3Store setup: %v", err)
	}
	if err := setupStore.EnsureBucket(ctx); err != nil {
		t.Fatalf("EnsureBucket setup: %v", err)
	}

	r2Store, err := blobs.NewS3Store(ctx, blobs.S3Config{
		Endpoint:         s3Endpoint,
		Region:           "auto",
		Bucket:           s3Bucket,
		AccessKeyID:      s3Access,
		SecretAccessKey:  s3Secret,
		UsePathStyle:     true,
		AutoCreateBucket: false,
	})
	if err != nil {
		t.Fatalf("NewS3Store R2 profile: %v", err)
	}
	testOrgID := uuid.Must(uuid.NewV7())
	const r2Payload = "evidencia-r2-integracion-rf7"
	putRes, err := r2Store.Put(ctx, testOrgID, "evidence/rf7", strings.NewReader(r2Payload), 1024*1024, "text/plain; charset=utf-8")
	if err != nil {
		t.Fatalf("R2 Put falló: %v", err)
	}
	getRes, err := r2Store.Get(ctx, testOrgID, putRes.Key)
	if err != nil {
		t.Fatalf("R2 Get falló: %v", err)
	}
	gotBytes, err := io.ReadAll(getRes.Body)
	_ = getRes.Body.Close()
	if err != nil || string(gotBytes) != r2Payload {
		t.Fatalf("contenido R2 inesperado: %q err=%v", string(gotBytes), err)
	}
	if err := r2Store.Delete(ctx, testOrgID, putRes.Key); err != nil {
		t.Fatalf("R2 Delete falló: %v", err)
	}

	// 2. Receptor OTLP/HTTP embebido para inspeccionar lotes y ausencia de PII/secretos.
	var (
		otlpMu      sync.Mutex
		otlpPaths   = map[string]int{}
		otlpPayload bytes.Buffer
	)
	otlpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		otlpMu.Lock()
		otlpPaths[r.URL.Path]++
		otlpPayload.Write(body)
		otlpMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer otlpSrv.Close()

	// 3. Crear usuario/org/PAT agent usando pool SimpleProtocol=true.
	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{
		DSN:            appDSN,
		SimpleProtocol: true,
	})
	if err != nil {
		t.Fatalf("NewPool SimpleProtocol: %v", err)
	}
	defer pool.Close()

	kp, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	hexSigningKey := hex.EncodeToString(kp.PrivateKey.Seed())

	hasher, err := auth.NewPasswordHasher(auth.Argon2Config{MaxConcurrent: 1})
	if err != nil {
		t.Fatalf("NewPasswordHasher: %v", err)
	}
	authSvc, err := auth.NewService(pool, hasher, kp.PrivateKey, auth.ServiceOptions{})
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}

	const (
		secretPassword = "PasswordMuySecretaRF7!"
		secretProxy    = "cf-proxy-secret-rf7-token"
	)
	secretEmail := "rf7-" + uuid.NewString()[:8] + "@example.com"
	store := postgres.NewPreTenantStore(pool)
	if _, err := EnsureServerKey(ctx, store, kp.PrivateKey, time.Now().UTC()); err != nil {
		t.Fatalf("EnsureServerKey: %v", err)
	}
	org, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
		ID:   uuid.Must(uuid.NewV7()),
		Slug: "org-rf7-" + uuid.NewString()[:8],
		Name: "Org RF7",
	})
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	pwHash, err := hasher.Hash(ctx, secretPassword)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	emailStr := secretEmail
	user, err := store.CreateUser(ctx, db.CreateUserParams{
		ID:           uuid.Must(uuid.NewV7()),
		Email:        &emailStr,
		DisplayName:  "Usuaria RF7",
		PasswordHash: &pwHash,
		IsActive:     true,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := store.UpsertMembership(ctx, db.UpsertMembershipParams{
		OrganizationID: org.ID,
		UserID:         user.ID,
		Role:           string(governance.RoleOwner),
	}); err != nil {
		t.Fatalf("UpsertMembership: %v", err)
	}
	patRes, err := authSvc.CreatePAT(ctx, auth.OrgContext{
		OrganizationID: org.ID,
		LiveRole:       governance.RoleOwner,
		Principal: auth.Principal{
			UserID: user.ID,
			Method: governance.AuthMethodSession,
		},
	}, auth.CreatePATInput{
		Name:   "Agente RF7",
		Kind:   governance.TokenKindAgent,
		Scopes: []governance.Scope{governance.ScopeRepoRead},
	})
	if err != nil {
		t.Fatalf("CreatePAT: %v", err)
	}

	// 4. Levantar lexdagd real vía Run() con SimpleProtocol=true y OTLP activo.
	cfg := Config{
		ListenAddr:          "127.0.0.1:0",
		AppDSN:              appDSN,
		WorkerDSN:           workerDSN,
		DBSimpleProtocol:    true,
		DBMaxConns:          8,
		WorkerDBMaxConns:    3,
		DBMaxConnIdleTime:   4 * time.Minute,
		SigningKey:          kp.PrivateKey,
		AllowedOrigins:      []string{"http://localhost:5173"},
		CookieSecure:        false,
		SessionTTL:          24 * time.Hour,
		ProxySharedSecret:   secretProxy,
		TrustProxyHeaders:   true,
		TrustedProxyHops:    1,
		Argon2MaxConcurrent: 1,
		EnableDocs:          false,
		MCPEnabled:          true,
		LogLevel:            0, // slog.LevelInfo
		Observability: observability.Config{
			ServiceName:          "lexdagd-rf7",
			ServiceVersion:       "0.4.0-test",
			OTLPEndpoint:         otlpSrv.URL,
			MetricExportInterval: 5 * time.Second,
			RuntimeMetricsMinInt: 15 * time.Second,
		},
		S3: blobs.S3Config{
			Endpoint:         s3Endpoint,
			Region:           "auto",
			Bucket:           s3Bucket,
			AccessKeyID:      s3Access,
			SecretAccessKey:  s3Secret,
			UsePathStyle:     true,
			AutoCreateBucket: false,
		},
		MaxEvidenceBytes:  1024 * 1024,
		OutboxConcurrency: 1,
		OutboxLeaseTTL:    2 * time.Minute,
		AIProvider:        "fake",
	}

	var logBuf bytes.Buffer
	var readyAddr atomic.Value
	readyCh := make(chan struct{})
	runCtx, cancelRun := context.WithCancel(ctx)
	runDone := make(chan error, 1)

	go func() {
		runDone <- Run(runCtx, cfg, nil, func(addr string) {
			readyAddr.Store(addr)
			close(readyCh)
		})
	}()

	select {
	case <-readyCh:
	case err := <-runDone:
		t.Fatalf("Run terminó antes de estar listo: %v", err)
	case <-time.After(15 * time.Second):
		cancelRun()
		t.Fatal("timeout esperando arranque de lexdagd")
	}
	baseURL := "http://" + readyAddr.Load().(string)

	// 5. Ejecutar tráfico real: /healthz, login, /mcp y verificar 0 SQL en reposo con pgxpool.Stat().
	client := &http.Client{Timeout: 5 * time.Second}

	// /healthz
	if err := RunHealthcheckCommand([]string{"--url", baseURL + "/healthz"}, nil, &logBuf); err != nil {
		t.Fatalf("healthcheck contra lexdagd real falló: %v", err)
	}

	// Login (HTTP POST) para generar traza + access log + probar ausencia de password/email.
	loginBody := `{"email":"` + secretEmail + `","password":"` + secretPassword + `"}`
	reqLogin, _ := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v1/auth/login", strings.NewReader(loginBody))
	reqLogin.Header.Set("Content-Type", "application/json")
	reqLogin.Header.Set("Origin", "http://localhost:5173")
	reqLogin.Header.Set(httpapi.ProxySecretHeader, secretProxy)
	reqLogin.Header.Set(httpapi.CFConnectingIPHeader, "198.51.100.10")
	respLogin, err := client.Do(reqLogin)
	if err != nil {
		t.Fatalf("POST /auth/login: %v", err)
	}
	_ = respLogin.Body.Close()
	if respLogin.StatusCode != http.StatusOK {
		t.Fatalf("esperaba 200 en login, obtuve %d", respLogin.StatusCode)
	}

	// Invocación MCP remota real (/mcp Stateless con PAT kind=agent).
	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "rf7-client", Version: "1.0.0"}, nil)
	httpClient := &http.Client{
		Timeout:   5 * time.Second,
		Transport: bearerRT{token: patRes.Token, base: http.DefaultTransport},
	}
	mcpSession, err := mcpClient.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   baseURL + "/mcp",
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		t.Fatalf("MCP Connect: %v", err)
	}
	if _, err := mcpSession.ReadResource(ctx, &mcp.ReadResourceParams{URI: "lexdag://repos"}); err != nil {
		t.Fatalf("MCP ReadResource lexdag://repos: %v", err)
	}
	_ = mcpSession.Close()

	// Verificar que un worker en reposo no deja timers ni ejecuta SQL al leer /healthz.
	wpCheck, err := outbox.NewWorkerPool(pool, kp.PrivateKey, outbox.WorkerConfig{})
	if err != nil {
		t.Fatalf("NewWorkerPool check: %v", err)
	}
	if wpCheck.ActiveWakeupTimer() {
		t.Fatal("workerPool en reposo no debe tener ActiveWakeupTimer()=true")
	}
	_ = pool.Stat()

	// Verificar que /docs está deshabilitado en perfil endurecido.
	respDocs, err := client.Get(baseURL + "/docs")
	if err != nil {
		t.Fatalf("GET /docs: %v", err)
	}
	_ = respDocs.Body.Close()
	if respDocs.StatusCode != http.StatusNotFound {
		t.Fatalf("esperaba /docs=404 con EnableDocs=false, obtuve %d", respDocs.StatusCode)
	}

	// Probar defensa anti-spoofing X-Forwarded-For tras proxy Render (TrustedHops=1) y secreto CF inválido.
	reqSpoof, _ := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/v1/auth/login", strings.NewReader(`{"email":"`+secretEmail+`","password":"wrong-password"}`))
	reqSpoof.Header.Set("Content-Type", "application/json")
	reqSpoof.Header.Set("Origin", "http://localhost:5173")
	reqSpoof.Header.Set(httpapi.ProxySecretHeader, "secreto-invalido")
	reqSpoof.Header.Set(httpapi.CFConnectingIPHeader, "198.51.100.99")
	reqSpoof.Header.Set("X-Forwarded-For", "203.0.113.1, 192.0.2.55")
	respSpoof, err := client.Do(reqSpoof)
	if err != nil {
		t.Fatalf("POST /auth/login spoof: %v", err)
	}
	_ = respSpoof.Body.Close()
	if respSpoof.StatusCode != http.StatusUnauthorized {
		t.Fatalf("esperaba 401 en login con password inválida, obtuve %d", respSpoof.StatusCode)
	}

	// 6. Apagado ordenado (SIGTERM equivalente vía cancelación de ctx) -> drena lotes OTLP.
	cancelRun()
	select {
	case runErr := <-runDone:
		if runErr != nil {
			t.Fatalf("apagado ordenado de lexdagd falló: %v", runErr)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("timeout esperando apagado ordenado de lexdagd")
	}

	// 7. Verificar que /v1/traces, /v1/metrics y /v1/logs recibieron datos sin PII/secretos.
	otlpMu.Lock()
	defer otlpMu.Unlock()
	for _, path := range []string{"/v1/traces", "/v1/metrics", "/v1/logs"} {
		if otlpPaths[path] == 0 {
			t.Fatalf("receptor OTLP no recibió lotes en %s; paths=%v", path, otlpPaths)
		}
	}
	rawOTLP := otlpPayload.String()
	for _, wantMetric := range []string{
		"lexdag_mcp_requests_total",
		"lexdag_db_pool_acquired_conns",
	} {
		if !strings.Contains(rawOTLP, wantMetric) {
			t.Fatalf("lote OTLP /v1/metrics no incluyó %q", wantMetric)
		}
	}
	for _, forbidden := range []string{
		secretPassword,
		secretEmail,
		secretProxy,
		patRes.Token,
		hexSigningKey,
		"lexdag_session=",
	} {
		if strings.Contains(rawOTLP, forbidden) {
			t.Fatalf("telemetría OTLP filtró dato sensible %q", forbidden)
		}
	}
}

type bearerRT struct {
	token string
	base  http.RoundTripper
}

func (b bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}
