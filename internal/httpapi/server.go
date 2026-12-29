package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	defaultMaxBodyBytes       int64 = 1 << 20   // 1 MiB
	defaultMaxParseBytes      int64 = 512 << 10 // 512 KiB
	defaultIPRatePerMin       = 30
	defaultIPBurst            = 10
	defaultPreAuthIPRateMin   = 120
	defaultPreAuthIPBurst     = 40
	defaultPrRatePerMin       = 120
	defaultPrBurst            = 40
	defaultParseRateMin       = 60
	defaultParseBurst         = 20
	defaultChecksRetryRateMin = 10
	defaultChecksRetryBurst   = 3
	defaultSearchRateMin      = 30
	defaultSearchBurst        = 10
	defaultMCPRateMin         = 60
	defaultMCPBurst           = 20
	defaultMCPPreAuthRateMin  = 60
	defaultMCPPreAuthBurst    = 20
)

// ServerConfig parametriza el servidor HTTP de lexdagd.
type ServerConfig struct {
	AllowedOrigins     []string
	CookieSecure       bool
	EnableDocs         bool
	MaxBodyBytes       int64
	MaxParseBytes      int64
	MaxEvidenceBytes   int64
	Proxy              ProxyConfig
	IPRateLimiter      *RateLimiter
	PreAuthIPLimiter   *RateLimiter
	PrincipalLimiter   *RateLimiter
	ParseRateLimiter   *RateLimiter
	ChecksRetryLimiter *RateLimiter
	SearchRateLimiter  *RateLimiter
	MCPRateLimiter     *RateLimiter
	MCPPreAuthLimiter  *RateLimiter
	MCPEnabled         *bool
	MCPVersion         string
	SearchSvc          *rag.SearchService
	Logger             *slog.Logger
	TracerProvider     trace.TracerProvider
	MeterProvider      metric.MeterProvider
}

// Server agrupa el router chi/v5 y la instancia Huma v2 con OpenAPI 3.1.
type Server struct {
	Router             chi.Router
	API                huma.API
	cfg                ServerConfig
	authSvc            *auth.Service
	repoSvc            *repo.Service
	evidenceSvc        *evidence.Service
	prSvc              *pr.Service
	searchSvc          *rag.SearchService
	ipLimiter          *RateLimiter
	preAuthIPLimiter   *RateLimiter
	principalLimiter   *RateLimiter
	parseLimiter       *RateLimiter
	checksRetryLimiter *RateLimiter
	searchLimiter      *RateLimiter
	mcpLimiter         *RateLimiter
	mcpPreAuthLimiter  *RateLimiter
}

// NewServer construye el servidor HTTP endurecido (chi/v5 + Huma v2, RFC 9457, /healthz, /openapi.json, /docs).
func NewServer(cfg ServerConfig, authSvc *auth.Service, repoSvc *repo.Service, evidenceSvc *evidence.Service, prSvc *pr.Service) (*Server, error) {
	InstallHumaErrorFactory()

	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultMaxBodyBytes
	}
	if cfg.MaxParseBytes <= 0 {
		cfg.MaxParseBytes = defaultMaxParseBytes
	}
	if cfg.MaxEvidenceBytes <= 0 {
		cfg.MaxEvidenceBytes = evidence.DefaultMaxEvidenceBytes
	}
	ipLimiter := cfg.IPRateLimiter
	if ipLimiter == nil {
		ipLimiter = NewRateLimiter(defaultIPRatePerMin, defaultIPBurst, nil)
	}
	preAuthIPLimiter := cfg.PreAuthIPLimiter
	if preAuthIPLimiter == nil {
		preAuthIPLimiter = NewRateLimiter(defaultPreAuthIPRateMin, defaultPreAuthIPBurst, nil)
	}
	principalLimiter := cfg.PrincipalLimiter
	if principalLimiter == nil {
		principalLimiter = NewRateLimiter(defaultPrRatePerMin, defaultPrBurst, nil)
	}
	parseLimiter := cfg.ParseRateLimiter
	if parseLimiter == nil {
		parseLimiter = NewRateLimiter(defaultParseRateMin, defaultParseBurst, nil)
	}
	checksRetryLimiter := cfg.ChecksRetryLimiter
	if checksRetryLimiter == nil {
		checksRetryLimiter = NewRateLimiter(defaultChecksRetryRateMin, defaultChecksRetryBurst, nil)
	}
	searchLimiter := cfg.SearchRateLimiter
	if searchLimiter == nil {
		searchLimiter = NewRateLimiter(defaultSearchRateMin, defaultSearchBurst, nil)
	}
	mcpLimiter := cfg.MCPRateLimiter
	if mcpLimiter == nil {
		mcpLimiter = NewRateLimiter(defaultMCPRateMin, defaultMCPBurst, nil)
	}
	mcpPreAuthLimiter := cfg.MCPPreAuthLimiter
	if mcpPreAuthLimiter == nil {
		mcpPreAuthLimiter = NewRateLimiter(defaultMCPPreAuthRateMin, defaultMCPPreAuthBurst, nil)
	}

	r := chi.NewRouter()
	r.Use(otelHTTPMiddleware(cfg.TracerProvider, cfg.MeterProvider))
	r.Use(chiRouteAnnotator)
	r.Use(RequestLogger(cfg.Logger))
	r.Use(SecurityHeaders)
	// No se monta MaxBodyBytes en el router raíz para permitir que cada grupo/ruta
	// aplique su límite específico (1 MiB JSON/Huma v2, 512 KiB /parse y /format,
	// y MaxEvidenceBytes + 64 KiB de margen multipart en /evidence/files).
	r.Use(RequireCSRF(cfg.AllowedOrigins))
	// Limitador pre-auth por IP en /api/v1/* para frenar ráfagas con tokens inválidos
	// antes de consultar PostgreSQL (protege reposo de Neon Free y pool de conexiones).
	apiPreAuthMW := RateLimitByIP(preAuthIPLimiter, cfg.Proxy)
	r.Use(func(next http.Handler) http.Handler {
		wrapped := apiPreAuthMW(next)
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/api/v1/") {
				wrapped.ServeHTTP(w, req)
				return
			}
			next.ServeHTTP(w, req)
		})
	})

	// /healthz montado directo en chi sin consultar PostgreSQL (protege reposo de Neon Free).
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	humaCfg := huma.DefaultConfig("lexdag API", "1.0.0")
	humaCfg.OpenAPIPath = "/openapi"
	if cfg.EnableDocs {
		humaCfg.DocsPath = "/docs"
	} else {
		humaCfg.DocsPath = ""
	}
	humaCfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"sessionCookie": {
			Type:        "apiKey",
			In:          "cookie",
			Name:        auth.SessionCookieName,
			Description: "Sesión humana opaca almacenada en base de datos (sin JWT). Escrituras exigen Origin permitido y cabecera X-LexDAG-CSRF: 1.",
		},
		"bearerAuth": {
			Type:         "http",
			Scheme:       "bearer",
			BearerFormat: "PAT",
			Description:  "Personal Access Token (lxd_pat_... o lxd_agt_...) acotado a una única organización.",
		},
	}

	api := humachi.New(r, humaCfg)

	s := &Server{
		Router:             r,
		API:                api,
		cfg:                cfg,
		authSvc:            authSvc,
		repoSvc:            repoSvc,
		evidenceSvc:        evidenceSvc,
		prSvc:              prSvc,
		searchSvc:          cfg.SearchSvc,
		ipLimiter:          ipLimiter,
		preAuthIPLimiter:   preAuthIPLimiter,
		principalLimiter:   principalLimiter,
		parseLimiter:       parseLimiter,
		checksRetryLimiter: checksRetryLimiter,
		searchLimiter:      searchLimiter,
		mcpLimiter:         mcpLimiter,
		mcpPreAuthLimiter:  mcpPreAuthLimiter,
	}

	s.registerAuthRoutes()
	s.registerPATRoutes()
	s.registerInvitationRoutes()
	s.registerParseRoutes()
	if repoSvc != nil {
		s.registerKeyRoutes()
		s.registerRepoRoutes()
		s.registerCommitRoutes()
	}
	if evidenceSvc != nil {
		s.registerEvidenceRoutes()
	}
	if prSvc != nil {
		s.registerPRRoutes()
	}
	if cfg.SearchSvc != nil {
		s.registerSearchRoutes()
	}
	s.registerMCPRoutes()

	return s, nil
}

// BuildOpenAPIJSON serializa de forma determinística el esquema OpenAPI 3.1 completo
// de lexdagd sin requerir PostgreSQL, MinIO ni variables de entorno secretas.
func BuildOpenAPIJSON() ([]byte, error) {
	InstallHumaErrorFactory()

	r := chi.NewRouter()
	humaCfg := huma.DefaultConfig("lexdag API", "1.0.0")
	humaCfg.OpenAPIPath = "/openapi"
	humaCfg.DocsPath = ""
	humaCfg.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"sessionCookie": {
			Type:        "apiKey",
			In:          "cookie",
			Name:        auth.SessionCookieName,
			Description: "Sesión humana opaca almacenada en base de datos (sin JWT). Escrituras exigen Origin permitido y cabecera X-LexDAG-CSRF: 1.",
		},
		"bearerAuth": {
			Type:         "http",
			Scheme:       "bearer",
			BearerFormat: "PAT",
			Description:  "Personal Access Token (lxd_pat_... o lxd_agt_...) acotado a una única organización.",
		},
	}

	s := &Server{
		Router: r,
		API:    humachi.New(r, humaCfg),
		cfg: ServerConfig{
			MaxBodyBytes:     defaultMaxBodyBytes,
			MaxParseBytes:    defaultMaxParseBytes,
			MaxEvidenceBytes: evidence.DefaultMaxEvidenceBytes,
		},
	}

	s.registerAuthRoutes()
	s.registerPATRoutes()
	s.registerInvitationRoutes()
	s.registerParseRoutes()
	s.registerKeyRoutes()
	s.registerRepoRoutes()
	s.registerCommitRoutes()
	s.registerEvidenceRoutes()
	s.registerPRRoutes()
	s.registerSearchRoutes()

	data, err := json.MarshalIndent(s.API.OpenAPI(), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
