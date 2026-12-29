package main

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/httpapi"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/observability"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
)

const (
	httpReadHeaderTimeout = 5 * time.Second
	httpReadTimeout       = 15 * time.Second
	httpWriteTimeout      = 30 * time.Second
	httpIdleTimeout       = 60 * time.Second
	httpMaxHeaderBytes    = 1 << 20
	shutdownTimeout       = 10 * time.Second
	otelShutdownTimeout   = 5 * time.Second
	workerPoolLifetime    = 30 * time.Minute
)

// EnsureServerKey garantiza que la clave pública correspondiente a priv exista activa en server_keys.
// Falla cerrado si key_id está revocado o si la clave pública almacenada no coincide.
func EnsureServerKey(ctx context.Context, store *postgres.PreTenantStore, priv ed25519.PrivateKey, now time.Time) (string, error) {
	if store == nil {
		return "", errors.New("lexdagd: PreTenantStore nulo")
	}
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("lexdagd: clave privada Ed25519 inválida")
	}
	pub, ok := priv.Public().(ed25519.PublicKey)
	if !ok {
		return "", errors.New("lexdagd: no se pudo derivar la clave pública del servidor")
	}
	keyID, err := dag.KeyID(pub)
	if err != nil {
		return "", fmt.Errorf("lexdagd: error al calcular key_id del servidor: %w", err)
	}

	existing, err := store.GetServerKeyByID(ctx, keyID)
	if err != nil {
		if !errors.Is(err, postgres.ErrNotFound) {
			return "", fmt.Errorf("lexdagd: error al consultar server_keys: %w", err)
		}
		if _, regErr := store.RegisterServerKey(ctx, keyID, pub, "lexdagd", now.UTC()); regErr != nil {
			return "", fmt.Errorf("lexdagd: error al registrar clave de servidor: %w", regErr)
		}
		return keyID, nil
	}

	if subtle.ConstantTimeCompare(existing.PublicKey, pub) != 1 {
		return "", errors.New("lexdagd: discrepancia entre clave pública configurada y server_keys")
	}
	if existing.RevokedAt.Valid {
		return "", errors.New("lexdagd: LEXDAG_SIGNING_KEY está revocada en server_keys")
	}
	return keyID, nil
}

// Run inicia telemetría OTel, pools PostgreSQL, valida privilegios/clave de servidor y levanta
// el servidor HTTP hasta que ctx sea cancelado (apagado ordenado: HTTP -> Worker -> OTel -> DB).
func Run(ctx context.Context, cfg Config, logger *slog.Logger, onReady func(addr string)) error {
	otelProvider, err := observability.Setup(ctx, cfg.Observability)
	if err != nil {
		return err
	}
	shutdownOTel := func() error {
		otelCtx, cancel := context.WithTimeout(context.Background(), otelShutdownTimeout)
		defer cancel()
		return otelProvider.Shutdown(otelCtx)
	}
	otelClosed := false
	defer func() {
		if !otelClosed {
			_ = shutdownOTel()
		}
	}()

	if logger == nil {
		logger = observability.NewLogger(os.Stderr, cfg.LogLevel, otelProvider)
	}
	slog.SetDefault(logger)

	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{
		DSN:             cfg.AppDSN,
		MaxConns:        cfg.DBMaxConns,
		MinConns:        0,
		MaxConnIdleTime: cfg.DBMaxConnIdleTime,
		SimpleProtocol:  cfg.DBSimpleProtocol,
	})
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := postgres.VerifyRoleSafety(ctx, pool); err != nil {
		return err
	}

	workerMaxConns := cfg.WorkerDBMaxConns
	if workerMaxConns <= 0 {
		workerMaxConns = defaultWorkerDBMaxConns
	}
	workerIdleTime := cfg.DBMaxConnIdleTime
	if workerIdleTime <= 0 {
		workerIdleTime = defaultDBMaxConnIdleTime
	}
	workerDBPool, err := postgres.NewPool(ctx, postgres.PoolConfig{
		DSN:             cfg.WorkerDSN,
		MaxConns:        workerMaxConns,
		MinConns:        0,
		MaxConnIdleTime: workerIdleTime,
		MaxConnLifetime: workerPoolLifetime,
		SimpleProtocol:  cfg.DBSimpleProtocol,
	})
	if err != nil {
		return err
	}
	defer workerDBPool.Close()

	if err := postgres.VerifyRoleSafety(ctx, workerDBPool); err != nil {
		return err
	}

	poolMeter := postgres.DefaultPoolMeter(otelProvider.MeterProvider())
	appPoolReg, err := postgres.RegisterPoolMetrics(poolMeter, "app", pool)
	if err != nil {
		return err
	}
	defer func() { _ = appPoolReg.Unregister() }()

	workerPoolReg, err := postgres.RegisterPoolMetrics(poolMeter, "worker", workerDBPool)
	if err != nil {
		return err
	}
	defer func() { _ = workerPoolReg.Unregister() }()

	keyID, err := EnsureServerKey(ctx, postgres.NewPreTenantStore(pool), cfg.SigningKey, time.Now().UTC())
	if err != nil {
		return err
	}
	logger.Info("clave de firma del servidor verificada", slog.String("server_key_id", keyID))

	hasher, err := auth.NewPasswordHasher(auth.Argon2Config{
		MaxConcurrent: cfg.Argon2MaxConcurrent,
	})
	if err != nil {
		return err
	}

	authSvc, err := auth.NewService(pool, hasher, cfg.SigningKey, auth.ServiceOptions{
		SessionTTL: cfg.SessionTTL,
	})
	if err != nil {
		return err
	}

	repoSvc, err := repo.NewService(pool, cfg.SigningKey, repo.ServiceOptions{})
	if err != nil {
		return err
	}

	s3Store, err := blobs.NewS3Store(ctx, cfg.S3)
	if err != nil {
		return err
	}
	if cfg.S3.AutoCreateBucket {
		if err := s3Store.EnsureBucket(ctx); err != nil {
			return err
		}
	}

	evidenceSvc, err := evidence.NewService(pool, s3Store, cfg.SigningKey, evidence.ServiceOptions{
		MaxBytes: cfg.MaxEvidenceBytes,
	})
	if err != nil {
		return err
	}

	var (
		embedder ai.Embedder
		detector ai.ContradictionDetector
	)
	aiProvider := cfg.AIProvider
	if aiProvider == "" {
		return errors.New("lexdagd: LEXDAG_AI_PROVIDER es obligatoria")
	}
	switch aiProvider {
	case ai.ProviderFake:
		embedder = ai.NewFakeEmbedder()
		detector = ai.NewFakeContradictionDetector()
	case ai.ProviderGemini:
		gc, gcErr := ai.NewGeminiClient(ctx, ai.GeminiConfig{
			APIKey:     cfg.GeminiAPIKey,
			EmbedModel: cfg.GeminiEmbedModel,
			GenModel:   cfg.GeminiGenModel,
			Timeout:    cfg.AITimeout,
		})
		if gcErr != nil {
			return gcErr
		}
		embedder = gc
		detector = ai.NewGeminiDetectorAdapter(gc)
	default:
		return fmt.Errorf("lexdagd: proveedor IA no soportado: %q", aiProvider)
	}
	logger.Info("proveedor IA inicializado", slog.String("ai_provider", aiProvider), slog.String("embed_model", embedder.Model()), slog.String("gen_model", detector.Model()))

	workerPool, err := outbox.NewWorkerPool(workerDBPool, cfg.SigningKey, outbox.WorkerConfig{
		Concurrency:    cfg.OutboxConcurrency,
		LeaseTTL:       cfg.OutboxLeaseTTL,
		Logger:         logger,
		TracerProvider: otelProvider.TracerProvider(),
		MeterProvider:  otelProvider.MeterProvider(),
	})
	if err != nil {
		return err
	}
	ragAnalyzer, err := rag.NewPRAnalyzer(workerDBPool, embedder, detector, rag.AnalyzerConfig{})
	if err != nil {
		return err
	}
	ragHandler, err := pr.NewPRCheckRAGHandler(ragAnalyzer)
	if err != nil {
		return err
	}
	if err := workerPool.RegisterHandler(outbox.JobTypePRCheckRAG, ragHandler); err != nil {
		return err
	}

	searchSvc, err := rag.NewSearchService(pool, embedder, rag.SearchConfig{})
	if err != nil {
		return err
	}

	prSvc, err := pr.NewService(pool, cfg.SigningKey, pr.ServiceOptions{
		Outbox: outbox.NewEnqueuer(workerPool),
	})
	if err != nil {
		return err
	}

	mcpEnabled := cfg.MCPEnabled
	trustedHops := cfg.TrustedProxyHops
	if trustedHops < 1 {
		trustedHops = defaultTrustedProxyHops
	}
	apiSrv, err := httpapi.NewServer(httpapi.ServerConfig{
		AllowedOrigins:   cfg.AllowedOrigins,
		CookieSecure:     cfg.CookieSecure,
		EnableDocs:       cfg.EnableDocs,
		MCPEnabled:       &mcpEnabled,
		MCPVersion:       version,
		MaxEvidenceBytes: cfg.MaxEvidenceBytes,
		SearchSvc:        searchSvc,
		Logger:           logger,
		TracerProvider:   otelProvider.TracerProvider(),
		MeterProvider:    otelProvider.MeterProvider(),
		Proxy: httpapi.ProxyConfig{
			SharedSecret:      cfg.ProxySharedSecret,
			TrustProxyHeaders: cfg.TrustProxyHeaders,
			TrustedHops:       trustedHops,
		},
	}, authSvc, repoSvc, evidenceSvc, prSvc)
	if err != nil {
		return err
	}

	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, "tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("lexdagd: error al escuchar en %s: %w", cfg.ListenAddr, err)
	}

	httpSrv := &http.Server{
		Handler:           apiSrv.Router,
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout:       httpReadTimeout,
		WriteTimeout:      httpWriteTimeout,
		IdleTimeout:       httpIdleTimeout,
		MaxHeaderBytes:    httpMaxHeaderBytes,
	}

	workerCtx, cancelWorker := context.WithCancel(context.Background())
	workerDoneCh := make(chan error, 1)
	go func() {
		workerDoneCh <- workerPool.Run(workerCtx)
	}()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("lexdagd escuchando", slog.String("addr", ln.Addr().String()))
		if onReady != nil {
			onReady(ln.Addr().String())
		}
		if serveErr := httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
			return
		}
		errCh <- nil
	}()

	select {
	case serveErr := <-errCh:
		cancelWorker()
		if workerErr := <-workerDoneCh; workerErr != nil {
			logger.Error("lexdagd: error al detener outbox worker", slog.String("error", workerErr.Error()))
		}
		return serveErr
	case <-ctx.Done():
		logger.Info("iniciando apagado ordenado de lexdagd")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		// Orden estricto RF-5.6: (a) HTTP -> (b) WorkerPool -> (c) OTel -> (d) pools DB (via defer).
		shutErr := httpSrv.Shutdown(shutdownCtx)
		cancelWorker()
		workerErr := <-workerDoneCh
		httpErr := <-errCh
		// Drenar OTel antes de desregistrar los callbacks de pgxpool.Stat() para incluir la última lectura.
		otelErr := shutdownOTel()
		otelClosed = true
		_ = appPoolReg.Unregister()
		_ = workerPoolReg.Unregister()
		if shutErr != nil {
			return fmt.Errorf("lexdagd: error en shutdown ordenado: %w", shutErr)
		}
		if workerErr != nil {
			return fmt.Errorf("lexdagd: error en shutdown de outbox worker: %w", workerErr)
		}
		if otelErr != nil {
			logger.Warn("error al drenar telemetría OTel durante apagado", slog.String("error", otelErr.Error()))
		}
		return httpErr
	}
}
