package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/mcpserver"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpWWWAuthenticate = `Bearer realm="lexdag-mcp"` // #nosec G101 -- cabecera RFC 6750 pública, no es una credencial

// RequireMCPAgentAuth exige exclusivamente Authorization: Bearer <PAT kind=agent> en /mcp (cierre P-3 / D-18).
// Ignora por completo cookies de sesión humana y rechaza PATs kind=personal con 403 FORBIDDEN.
func RequireMCPAgentAuth(authSvc *auth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
			if authHeader == "" {
				w.Header().Set("WWW-Authenticate", mcpWWWAuthenticate)
				WriteProblem(w, NewProblem(
					http.StatusUnauthorized,
					"UNAUTHORIZED",
					"el endpoint /mcp requiere autenticación mediante Authorization: Bearer <PAT kind=agent>",
				))
				return
			}
			scheme, token, found := strings.Cut(authHeader, " ")
			if !found || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
				w.Header().Set("WWW-Authenticate", mcpWWWAuthenticate)
				WriteProblem(w, NewProblem(
					http.StatusUnauthorized,
					"UNAUTHORIZED",
					"cabecera Authorization inválida; se esperaba Bearer <PAT kind=agent>",
				))
				return
			}
			p, err := authSvc.AuthenticatePAT(r.Context(), strings.TrimSpace(token))
			if err != nil {
				w.Header().Set("WWW-Authenticate", mcpWWWAuthenticate)
				WriteProblem(w, MapError(err))
				return
			}
			if p.Method != governance.AuthMethodPATAgent || p.TokenOrgID == nil {
				WriteProblem(w, NewProblem(
					http.StatusForbidden,
					"FORBIDDEN",
					"el endpoint /mcp requiere exclusivamente un PAT de tipo agente (kind=agent, prefijo lxd_agt_)",
				))
				return
			}
			setRequestLogActor(r.Context(), p)
			setRequestLogOrgID(r.Context(), p.TokenOrgID.String())
			ctx := context.WithValue(r.Context(), ctxKeyPrincipal{}, p)
			ctx = mcpserver.WithPrincipal(ctx, p)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func (s *Server) registerMCPRoutes() {
	enabled := true
	if s.cfg.MCPEnabled != nil {
		enabled = *s.cfg.MCPEnabled
	}
	if !enabled || s.authSvc == nil {
		return
	}

	version := strings.TrimSpace(s.cfg.MCPVersion)
	if version == "" {
		version = "1.0.0-dev"
	}

	backend := mcpserver.NewDirectBackend(s.authSvc, s.repoSvc, s.evidenceSvc, s.prSvc, s.searchSvc)
	srv, err := mcpserver.NewServer(backend, mcpserver.ServerConfig{
		Version: version,
	})
	if err != nil {
		panic("httpapi: error al construir servidor MCP: " + err.Error())
	}

	handler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		JSONResponse:               true,
		MaxRequestBodyBytes:        s.cfg.MaxBodyBytes,
		DisableLocalhostProtection: false,
	})

	chain := RateLimitByIP(s.mcpPreAuthLimiter, s.cfg.Proxy)(
		RequireMCPAgentAuth(s.authSvc)(
			RateLimitByPrincipal(s.mcpLimiter)(handler),
		),
	)
	s.Router.Handle("/mcp", chain)
}
