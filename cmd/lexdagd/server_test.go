package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
)

func TestRF7_LoadConfigAndSigningKey(t *testing.T) {
	kp, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	hexSeed := hex.EncodeToString(kp.PrivateKey.Seed())

	pkcs8, err := x509.MarshalPKCS8PrivateKey(kp.PrivateKey)
	if err != nil {
		t.Fatalf("MarshalPKCS8PrivateKey: %v", err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))

	t.Run("RF-7: ParseSigningKey acepta semilla hex de 64 chars y PEM PKCS#8 y no filtra secreto", func(t *testing.T) {
		gotHex, err := ParseSigningKey(hexSeed)
		if err != nil || !ed25519.PrivateKey.Equal(gotHex, kp.PrivateKey) {
			t.Fatalf("ParseSigningKey(hex) falló: %v", err)
		}
		gotPEM, err := ParseSigningKey(pemKey)
		if err != nil || !ed25519.PrivateKey.Equal(gotPEM, kp.PrivateKey) {
			t.Fatalf("ParseSigningKey(PEM) falló: %v", err)
		}
		badSecret := "secreto-invalido-no-filtrar"
		_, err = ParseSigningKey(badSecret)
		if err == nil || strings.Contains(err.Error(), badSecret) {
			t.Fatalf("error debía existir y no filtrar la clave: %v", err)
		}
	})

	t.Run("RF-7: LoadConfig falla cerrado si faltan variables obligatorias", func(t *testing.T) {
		base := map[string]string{
			"LEXDAG_APP_DSN":              "postgres://lexdag_app:pass@localhost:5432/lexdag?sslmode=disable",
			"LEXDAG_WORKER_DSN":           "postgres://lexdag_worker:pass@localhost:5432/lexdag?sslmode=disable",
			"LEXDAG_SIGNING_KEY":          hexSeed,
			"LEXDAG_ALLOWED_ORIGINS":      "http://localhost:5173",
			"LEXDAG_S3_ENDPOINT":          "http://localhost:9000",
			"LEXDAG_S3_BUCKET":            "lexdag-evidence-test",
			"LEXDAG_S3_ACCESS_KEY_ID":     "minio_test_key",
			"LEXDAG_S3_SECRET_ACCESS_KEY": "minio_test_secret_no_filtrar",
			"LEXDAG_AI_PROVIDER":          "fake",
		}
		getenv := func(m map[string]string) func(string) string {
			return func(k string) string { return m[k] }
		}

		cfg, err := LoadConfig(getenv(base))
		if err != nil {
			t.Fatalf("LoadConfig válido falló: %v", err)
		}
		if cfg.ListenAddr != ":8080" || !cfg.CookieSecure || cfg.EnableDocs || cfg.Argon2MaxConcurrent != 2 {
			t.Fatalf("defaults inesperados: %+v", cfg)
		}
		if cfg.MaxEvidenceBytes != evidence.DefaultMaxEvidenceBytes || cfg.S3.Region != "us-east-1" || !cfg.S3.UsePathStyle || cfg.S3.AutoCreateBucket {
			t.Fatalf("defaults S3 inesperados: max=%d s3=%+v", cfg.MaxEvidenceBytes, cfg.S3)
		}
		if cfg.OutboxConcurrency != outbox.DefaultConcurrency || cfg.OutboxLeaseTTL != outbox.DefaultLeaseTTL {
			t.Fatalf("defaults outbox inesperados: conc=%d lease=%s", cfg.OutboxConcurrency, cfg.OutboxLeaseTTL)
		}

		for _, required := range []string{
			"LEXDAG_APP_DSN",
			"LEXDAG_WORKER_DSN",
			"LEXDAG_SIGNING_KEY",
			"LEXDAG_ALLOWED_ORIGINS",
			"LEXDAG_S3_ENDPOINT",
			"LEXDAG_S3_BUCKET",
			"LEXDAG_S3_ACCESS_KEY_ID",
			"LEXDAG_S3_SECRET_ACCESS_KEY",
			"LEXDAG_AI_PROVIDER",
		} {
			m := make(map[string]string, len(base))
			for k, v := range base {
				if k != required {
					m[k] = v
				}
			}
			if _, err := LoadConfig(getenv(m)); err == nil {
				t.Fatalf("LoadConfig debía fallar si falta %s", required)
			}
		}

		badMax := make(map[string]string, len(base))
		for k, v := range base {
			badMax[k] = v
		}
		badMax["LEXDAG_MAX_EVIDENCE_BYTES"] = "512"
		if _, err := LoadConfig(getenv(badMax)); err == nil {
			t.Fatal("LoadConfig debía rechazar LEXDAG_MAX_EVIDENCE_BYTES < 1 KiB")
		}

		badOutbox := make(map[string]string, len(base))
		for k, v := range base {
			badOutbox[k] = v
		}
		badOutbox["LEXDAG_OUTBOX_CONCURRENCY"] = "99"
		if _, err := LoadConfig(getenv(badOutbox)); err == nil {
			t.Fatal("LoadConfig debía rechazar LEXDAG_OUTBOX_CONCURRENCY > 8")
		}
		badOutbox["LEXDAG_OUTBOX_CONCURRENCY"] = "2"
		badOutbox["LEXDAG_OUTBOX_LEASE_TTL"] = "5s"
		if _, err := LoadConfig(getenv(badOutbox)); err == nil {
			t.Fatal("LoadConfig debía rechazar LEXDAG_OUTBOX_LEASE_TTL < 15s")
		}

		// Validar defaults y reglas fail-fast de LEXDAG_AI_*.
		if cfg.AIProvider != ai.ProviderFake || cfg.GeminiEmbedModel != ai.DefaultGeminiEmbedMod || cfg.GeminiGenModel != ai.DefaultGeminiGenMod || cfg.AITimeout != ai.DefaultRequestTimeout {
			t.Fatalf("defaults AI inesperados: provider=%q embed=%q gen=%q timeout=%s", cfg.AIProvider, cfg.GeminiEmbedModel, cfg.GeminiGenModel, cfg.AITimeout)
		}
		cloneBase := func() map[string]string {
			m := make(map[string]string, len(base))
			for k, v := range base {
				m[k] = v
			}
			return m
		}
		docsOn := cloneBase()
		docsOn["LEXDAG_ENABLE_DOCS"] = "true"
		cfgDocsOn, err := LoadConfig(getenv(docsOn))
		if err != nil || !cfgDocsOn.EnableDocs {
			t.Fatalf("LEXDAG_ENABLE_DOCS=true falló: %v (EnableDocs=%v)", err, cfgDocsOn.EnableDocs)
		}
		badAI := cloneBase()
		badAI["LEXDAG_AI_PROVIDER"] = "openai"
		if _, err := LoadConfig(getenv(badAI)); err == nil {
			t.Fatal("LoadConfig debía rechazar LEXDAG_AI_PROVIDER inválido")
		}
		geminiNoKey := cloneBase()
		geminiNoKey["LEXDAG_AI_PROVIDER"] = "gemini"
		if _, err := LoadConfig(getenv(geminiNoKey)); err == nil {
			t.Fatal("LoadConfig debía exigir LEXDAG_GEMINI_API_KEY cuando LEXDAG_AI_PROVIDER=gemini")
		}
		geminiOK := cloneBase()
		geminiOK["LEXDAG_AI_PROVIDER"] = "gemini"
		geminiOK["LEXDAG_GEMINI_API_KEY"] = "secret-gemini-test-key"
		geminiOK["LEXDAG_AI_TIMEOUT"] = "15s"
		cfgG, err := LoadConfig(getenv(geminiOK))
		if err != nil || cfgG.AIProvider != ai.ProviderGemini || cfgG.AITimeout != 15*time.Second {
			t.Fatalf("LoadConfig gemini válido falló: %v (cfg=%+v)", err, cfgG)
		}
		badTimeout := cloneBase()
		badTimeout["LEXDAG_AI_TIMEOUT"] = "500ms"
		if _, err := LoadConfig(getenv(badTimeout)); err == nil {
			t.Fatal("LoadConfig debía rechazar LEXDAG_AI_TIMEOUT < 2s")
		}
		badTimeout["LEXDAG_AI_TIMEOUT"] = "121s"
		if _, err := LoadConfig(getenv(badTimeout)); err == nil {
			t.Fatal("LoadConfig debía rechazar LEXDAG_AI_TIMEOUT > 120s")
		}
	})
}

func TestRF7_ServerStartupShutdownAndEnsureServerKey(t *testing.T) {
	appDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
	workerDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_WORKER_DSN"))
	require := os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1"
	if appDSN == "" || workerDSN == "" {
		if require {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero faltan LEXDAG_TEST_APP_DSN o LEXDAG_TEST_WORKER_DSN")
		}
		t.Skip("omitida prueba de integración lexdagd: defina LEXDAG_TEST_APP_DSN y LEXDAG_TEST_WORKER_DSN")
	}

	t.Run("RF-7: EnsureServerKey registra clave nueva, rechaza clave revocada y Run soporta shutdown ordenado", func(t *testing.T) {
		ctx := context.Background()
		pool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: appDSN})
		if err != nil {
			t.Fatalf("NewPool: %v", err)
		}
		defer pool.Close()

		store := postgres.NewPreTenantStore(pool)
		kp, err := dag.GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair: %v", err)
		}

		// Registro inicial + re-verificación idempotente.
		now := time.Now().UTC()
		id1, err := EnsureServerKey(ctx, store, kp.PrivateKey, now)
		if err != nil {
			t.Fatalf("EnsureServerKey inicial falló: %v", err)
		}
		id2, err := EnsureServerKey(ctx, store, kp.PrivateKey, now)
		if err != nil || id1 != id2 {
			t.Fatalf("EnsureServerKey idempotente falló: %s vs %s err=%v", id1, id2, err)
		}

		// Arranque y apagado ordenado de Run en puerto efímero.
		runCtx, cancel := context.WithCancel(context.Background())
		readyCh := make(chan string, 1)
		doneCh := make(chan error, 1)
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))

		go func() {
			doneCh <- Run(runCtx, Config{
				ListenAddr:          "127.0.0.1:0",
				AppDSN:              appDSN,
				WorkerDSN:           workerDSN,
				SigningKey:          kp.PrivateKey,
				AllowedOrigins:      []string{"http://localhost:5173"},
				CookieSecure:        false,
				SessionTTL:          24 * time.Hour,
				Argon2MaxConcurrent: 2,
				EnableDocs:          true,
				S3: blobs.S3Config{
					Endpoint:         "http://127.0.0.1:9000",
					Region:           "us-east-1",
					Bucket:           "lexdag-unit-unused",
					AccessKeyID:      "unused_key",
					SecretAccessKey:  "unused_secret",
					UsePathStyle:     true,
					AutoCreateBucket: false,
				},
				MaxEvidenceBytes:  evidence.DefaultMaxEvidenceBytes,
				OutboxConcurrency: outbox.DefaultConcurrency,
				OutboxLeaseTTL:    outbox.DefaultLeaseTTL,
				AIProvider:        ai.ProviderFake,
			}, logger, func(addr string) {
				readyCh <- addr
			})
		}()

		select {
		case addr := <-readyCh:
			resp, err := http.Get("http://" + addr + "/healthz")
			if err != nil {
				cancel()
				t.Fatalf("GET /healthz falló: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				cancel()
				t.Fatalf("esperaba 200 en /healthz, obtuve %d", resp.StatusCode)
			}
			cancel()
		case err := <-doneCh:
			t.Fatalf("Run terminó antes de estar listo: %v", err)
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatal("timeout esperando arranque de lexdagd")
		}

		select {
		case err := <-doneCh:
			if err != nil {
				t.Fatalf("shutdown ordenado retornó error: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timeout esperando shutdown ordenado de lexdagd")
		}

		// Revocar la clave y verificar fallo cerrado.
		if _, err := store.RevokeServerKey(ctx, kp.KeyID, now.Add(time.Second)); err != nil {
			t.Fatalf("RevokeServerKey: %v", err)
		}
		if _, err := EnsureServerKey(ctx, store, kp.PrivateKey, now.Add(2*time.Second)); err == nil {
			t.Fatal("EnsureServerKey debía rechazar clave revocada")
		}
	})
}

func TestRF2_ServerKeysCommand(t *testing.T) {
	appDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
	require := os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1"
	if appDSN == "" {
		if require {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_APP_DSN")
		}
		t.Skip("omitida prueba de integración server-keys: defina LEXDAG_TEST_APP_DSN")
	}

	t.Run("RF-2: lexdagd server-keys list y revoke gestionan server_keys y bloquean arranque tras revocar", func(t *testing.T) {
		ctx := context.Background()
		pool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: appDSN})
		if err != nil {
			t.Fatalf("NewPool: %v", err)
		}
		defer pool.Close()

		store := postgres.NewPreTenantStore(pool)
		kp, err := dag.GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair: %v", err)
		}
		now := time.Now().UTC()
		if _, err := EnsureServerKey(ctx, store, kp.PrivateKey, now); err != nil {
			t.Fatalf("EnsureServerKey: %v", err)
		}

		getenv := func(k string) string {
			if k == "LEXDAG_APP_DSN" {
				return appDSN
			}
			return ""
		}

		var listBuf bytes.Buffer
		if err := RunServerKeysCommand(ctx, []string{"list"}, getenv, &listBuf); err != nil {
			t.Fatalf("server-keys list falló: %v", err)
		}
		if !strings.Contains(listBuf.String(), kp.KeyID) || !strings.Contains(listBuf.String(), "activa") {
			t.Fatalf("salida list inesperada: %s", listBuf.String())
		}

		var revBuf bytes.Buffer
		if err := RunServerKeysCommand(ctx, []string{"revoke", "--key-id", kp.KeyID}, getenv, &revBuf); err != nil {
			t.Fatalf("server-keys revoke falló: %v", err)
		}
		if !strings.Contains(revBuf.String(), kp.KeyID) {
			t.Fatalf("salida revoke inesperada: %s", revBuf.String())
		}

		// Revocar de nuevo debe fallar.
		if err := RunServerKeysCommand(ctx, []string{"revoke", "--key-id", kp.KeyID}, getenv, &revBuf); err == nil {
			t.Fatal("segunda revocación debía fallar")
		}

		// Arrancar con la clave revocada debe fallar cerrado.
		if _, err := EnsureServerKey(ctx, store, kp.PrivateKey, now.Add(time.Minute)); err == nil {
			t.Fatal("EnsureServerKey debía fallar cerrado tras revocar con server-keys revoke")
		}
	})
}

func TestRF5_CloudConfigAndHealthcheck(t *testing.T) {
	kp, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	hexSeed := hex.EncodeToString(kp.PrivateKey.Seed())

	baseEnv := func() map[string]string {
		return map[string]string{
			"LEXDAG_APP_DSN":              "postgres://lexdag_app:pass@localhost:5432/lexdag?sslmode=disable",
			"LEXDAG_WORKER_DSN":           "postgres://lexdag_worker:pass@localhost:5432/lexdag?sslmode=disable",
			"LEXDAG_SIGNING_KEY":          hexSeed,
			"LEXDAG_ALLOWED_ORIGINS":      "http://localhost:5173",
			"LEXDAG_S3_ENDPOINT":          "http://localhost:9000",
			"LEXDAG_S3_BUCKET":            "lexdag-evidence-test",
			"LEXDAG_S3_ACCESS_KEY_ID":     "minio_test_key",
			"LEXDAG_S3_SECRET_ACCESS_KEY": "minio_test_secret",
			"LEXDAG_AI_PROVIDER":          "fake",
		}
	}
	getenv := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	t.Run("RF-5: precedencia PORT en LoadConfig y validación de rango", func(t *testing.T) {
		m := baseEnv()
		m["PORT"] = "9090"
		cfg, err := LoadConfig(getenv(m))
		if err != nil || cfg.ListenAddr != ":9090" {
			t.Fatalf("esperaba ListenAddr=:9090 desde PORT; got=%q err=%v", cfg.ListenAddr, err)
		}

		m["LEXDAG_LISTEN_ADDR"] = "127.0.0.1:7070"
		cfg, err = LoadConfig(getenv(m))
		if err != nil || cfg.ListenAddr != "127.0.0.1:7070" {
			t.Fatalf("LEXDAG_LISTEN_ADDR debe prevalecer sobre PORT; got=%q err=%v", cfg.ListenAddr, err)
		}

		m2 := baseEnv()
		m2["PORT"] = "99999"
		if _, err := LoadConfig(getenv(m2)); err == nil {
			t.Fatal("esperaba error para PORT > 65535")
		}
	})

	t.Run("RF-5: rechazo fail-fast de DSN -pooler. sin SimpleProtocol", func(t *testing.T) {
		m := baseEnv()
		m["LEXDAG_APP_DSN"] = "postgres://lexdag_app:pass@ep-cool-123-pooler.us-east-2.aws.neon.tech/lexdag?sslmode=require"
		if _, err := LoadConfig(getenv(m)); err == nil || !strings.Contains(err.Error(), "LEXDAG_DB_SIMPLE_PROTOCOL") {
			t.Fatalf("debía rechazar -pooler. sin SimpleProtocol; err=%v", err)
		}

		m["LEXDAG_DB_SIMPLE_PROTOCOL"] = "true"
		if _, err := LoadConfig(getenv(m)); err != nil {
			t.Fatalf("debía aceptar -pooler. con SimpleProtocol=true; err=%v", err)
		}

		mWorker := baseEnv()
		mWorker["LEXDAG_WORKER_DSN"] = "postgres://lexdag_worker:pass@ep-cool-123-pooler.us-east-2.aws.neon.tech/lexdag?sslmode=require"
		if _, err := LoadConfig(getenv(mWorker)); err == nil || !strings.Contains(err.Error(), "LEXDAG_WORKER_DSN") {
			t.Fatalf("debía rechazar WORKER -pooler. sin SimpleProtocol; err=%v", err)
		}
	})

	t.Run("RF-5: validación de DB pool, TrustedHops y LogLevel", func(t *testing.T) {
		badCases := []map[string]string{
			{"LEXDAG_DB_MAX_CONNS": "26"},
			{"LEXDAG_WORKER_DB_MAX_CONNS": "11"},
			{"LEXDAG_DB_MAX_CONN_IDLE_TIME": "5m"},
			{"LEXDAG_TRUSTED_PROXY_HOPS": "6"},
			{"LEXDAG_LOG_LEVEL": "trace"},
		}
		for _, patch := range badCases {
			m := baseEnv()
			for k, v := range patch {
				m[k] = v
			}
			if _, err := LoadConfig(getenv(m)); err == nil {
				t.Fatalf("debía fallar para %v", patch)
			}
		}

		m := baseEnv()
		m["LEXDAG_DB_MAX_CONNS"] = "12"
		m["LEXDAG_WORKER_DB_MAX_CONNS"] = "5"
		m["LEXDAG_DB_MAX_CONN_IDLE_TIME"] = "3m"
		m["LEXDAG_TRUSTED_PROXY_HOPS"] = "2"
		m["LEXDAG_LOG_LEVEL"] = "debug"
		cfg, err := LoadConfig(getenv(m))
		if err != nil {
			t.Fatalf("config válida falló: %v", err)
		}
		if cfg.DBMaxConns != 12 || cfg.WorkerDBMaxConns != 5 || cfg.DBMaxConnIdleTime != 3*time.Minute || cfg.TrustedProxyHops != 2 || cfg.LogLevel != slog.LevelDebug {
			t.Fatalf("valores inesperados: %+v", cfg)
		}
	})

	t.Run("RF-5: lexdagd healthcheck 200, 503 y timeout", func(t *testing.T) {
		okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer okSrv.Close()
		var errBuf bytes.Buffer
		if err := RunHealthcheckCommand([]string{"--url", okSrv.URL}, nil, &errBuf); err != nil {
			t.Fatalf("healthcheck 200 falló: %v", err)
		}

		failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer failSrv.Close()
		if err := RunHealthcheckCommand([]string{"--url", failSrv.URL}, nil, &errBuf); err == nil {
			t.Fatal("healthcheck debía fallar con HTTP 503")
		}

		slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(250 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}))
		defer slowSrv.Close()
		if err := RunHealthcheckCommand([]string{"--url", slowSrv.URL, "--timeout", "50ms"}, nil, &errBuf); err == nil {
			t.Fatal("healthcheck debía fallar por timeout")
		}
	})
}

func TestRF6_DeploymentArtifactsValidation(t *testing.T) {
	root := filepath.Join("..", "..")
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("no se pudo leer %s: %v", rel, err)
		}
		return string(b)
	}

	t.Run("RF-6: Dockerfile multi-stage distroless nonroot y .dockerignore", func(t *testing.T) {
		df := read("Dockerfile")
		for _, want := range []string{
			"FROM golang:1.27.5-alpine@sha256:",
			"AS builder",
			"FROM gcr.io/distroless/static-debian12:nonroot@sha256:",
			"AS runtime",
			"CGO_ENABLED=0 GOOS=linux go build",
			"USER nonroot:nonroot",
			"EXPOSE 8080",
			`HEALTHCHECK`,
			`"healthcheck"`,
			`ENTRYPOINT ["/usr/local/bin/lexdagd"]`,
		} {
			if !strings.Contains(df, want) {
				t.Fatalf("Dockerfile carece de %q", want)
			}
		}

		di := read(".dockerignore")
		for _, want := range []string{".git", "web/", "datasets/", ".env"} {
			if !strings.Contains(di, want) {
				t.Fatalf(".dockerignore debe excluir %q", want)
			}
		}
	})

	t.Run("RF-6: render.yaml endurecido sin secretos embebidos", func(t *testing.T) {
		ry := read("render.yaml")
		for _, want := range []string{
			"plan: free",
			"healthCheckPath: /healthz",
			"LEXDAG_DB_SIMPLE_PROTOCOL",
			"LEXDAG_COOKIE_SECURE",
			"LEXDAG_TRUST_PROXY_HEADERS",
			"LEXDAG_TRUSTED_PROXY_HOPS",
			"LEXDAG_ENABLE_DOCS",
			"LEXDAG_S3_REGION",
			`value: "auto"`,
			"LEXDAG_S3_AUTO_CREATE_BUCKET",
			"LEXDAG_ALLOW_DEMO_SEED",
			"LEXDAG_ALLOW_EVAL",
			"sync: false",
		} {
			if !strings.Contains(ry, want) {
				t.Fatalf("render.yaml carece de %q", want)
			}
		}
		for _, forbidden := range []string{"lexdag_dev_", "AIza", "glc_eyJ", "-----BEGIN"} {
			if strings.Contains(ry, forbidden) {
				t.Fatalf("render.yaml contiene posible secreto embebido: %q", forbidden)
			}
		}
	})

	t.Run("RF-6: deploy/neon/roles-template.sql, docker-compose.yml otel-lgtm y docs/DESPLIEGUE.md", func(t *testing.T) {
		sql := read("deploy/neon/roles-template.sql")
		for _, want := range []string{"lexdag_migrator", "lexdag_app", "lexdag_worker", "NOSUPERUSER", "NOBYPASSRLS", ":'app_password'"} {
			if !strings.Contains(sql, want) {
				t.Fatalf("roles-template.sql carece de %q", want)
			}
		}
		if strings.Contains(sql, "lexdag_dev_") {
			t.Fatal("roles-template.sql no debe incluir contraseñas de desarrollo")
		}

		dc := read("docker-compose.yml")
		for _, want := range []string{"otel-lgtm:", "grafana/otel-lgtm:", `profiles: ["observability"]`, "/api/health"} {
			if !strings.Contains(dc, want) {
				t.Fatalf("docker-compose.yml carece de %q", want)
			}
		}

		guide := read("docs/DESPLIEGUE.md")
		for _, want := range []string{"-pooler.", "LEXDAG_DB_SIMPLE_PROTOCOL=true", "region=auto", "TraceQL", "PromQL", "LogQL"} {
			if !strings.Contains(guide, want) {
				t.Fatalf("docs/DESPLIEGUE.md carece de %q", want)
			}
		}
	})
}
