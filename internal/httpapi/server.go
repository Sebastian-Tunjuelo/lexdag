package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

const (
	defaultMaxBodyBytes  int64 = 1 << 20   // 1 MiB
	defaultMaxParseBytes int64 = 512 << 10 // 512 KiB
	defaultIPRatePerMin        = 30
	defaultIPBurst             = 10
	defaultPrRatePerMin        = 120
	defaultPrBurst             = 40
	defaultParseRateMin        = 60
	defaultParseBurst          = 20
)

// ServerConfig parametriza el servidor HTTP de lexdagd.
type ServerConfig struct {
	AllowedOrigins   []string
	CookieSecure     bool
	EnableDocs       bool
	MaxBodyBytes     int64
	MaxParseBytes    int64
	Proxy            ProxyConfig
	IPRateLimiter    *RateLimiter
	PrincipalLimiter *RateLimiter
	ParseRateLimiter *RateLimiter
}

// Server agrupa el router chi/v5 y la instancia Huma v2 con OpenAPI 3.1.
type Server struct {
	Router           chi.Router
	API              huma.API
	cfg              ServerConfig
	authSvc          *auth.Service
	repoSvc          *repo.Service
	ipLimiter        *RateLimiter
	principalLimiter *RateLimiter
	parseLimiter     *RateLimiter
}

// NewServer construye el servidor HTTP endurecido (chi/v5 + Huma v2, RFC 9457, /healthz, /openapi.json, /docs).
func NewServer(cfg ServerConfig, authSvc *auth.Service, repoSvc *repo.Service) (*Server, error) {
	InstallHumaErrorFactory()

	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultMaxBodyBytes
	}
	if cfg.MaxParseBytes <= 0 {
		cfg.MaxParseBytes = defaultMaxParseBytes
	}
	ipLimiter := cfg.IPRateLimiter
	if ipLimiter == nil {
		ipLimiter = NewRateLimiter(defaultIPRatePerMin, defaultIPBurst, nil)
	}
	principalLimiter := cfg.PrincipalLimiter
	if principalLimiter == nil {
		principalLimiter = NewRateLimiter(defaultPrRatePerMin, defaultPrBurst, nil)
	}
	parseLimiter := cfg.ParseRateLimiter
	if parseLimiter == nil {
		parseLimiter = NewRateLimiter(defaultParseRateMin, defaultParseBurst, nil)
	}

	r := chi.NewRouter()
	r.Use(SecurityHeaders)
	r.Use(MaxBodyBytes(cfg.MaxBodyBytes))
	r.Use(RequireCSRF(cfg.AllowedOrigins))

	// /healthz montado directo en chi sin consultar PostgreSQL (protege reposo de Neon Free).
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})

	humaCfg := huma.DefaultConfig("lexdag API", "0.2.0")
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
		Router:           r,
		API:              api,
		cfg:              cfg,
		authSvc:          authSvc,
		repoSvc:          repoSvc,
		ipLimiter:        ipLimiter,
		principalLimiter: principalLimiter,
		parseLimiter:     parseLimiter,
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

	return s, nil
}
