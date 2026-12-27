package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

const (
	// CSRFHeader es el header propio exigido en escrituras autenticadas por cookie.
	CSRFHeader = "X-LexDAG-CSRF"
	// CSRFHeaderValue es el valor esperado del header CSRF.
	CSRFHeaderValue = "1"
)

type ctxKeyPrincipal struct{}
type ctxKeyOrgContext struct{}

// PrincipalFromContext extrae el Principal autenticado del contexto.
func PrincipalFromContext(ctx context.Context) (auth.Principal, bool) {
	p, ok := ctx.Value(ctxKeyPrincipal{}).(auth.Principal)
	return p, ok
}

// OrgContextFromContext extrae el OrgContext autorizado del contexto.
func OrgContextFromContext(ctx context.Context) (auth.OrgContext, bool) {
	oc, ok := ctx.Value(ctxKeyOrgContext{}).(auth.OrgContext)
	return oc, ok
}

// SecurityHeaders añade cabeceras HTTP defensivas y Cache-Control: no-store en /api/v1/*.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/v1/") || r.URL.Path == "/mcp" {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// MaxBodyBytes limita el tamaño máximo del cuerpo de la petición con http.MaxBytesReader.
func MaxBodyBytes(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limit > 0 && r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// NormalizeOrigin normaliza un origen HTTP(S) a scheme://host[:port] en minúsculas.
func NormalizeOrigin(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	if u.Path != "" && u.Path != "/" {
		return ""
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}

func buildAllowedOriginSet(origins []string) map[string]struct{} {
	set := make(map[string]struct{}, len(origins))
	for _, raw := range origins {
		if norm := NormalizeOrigin(raw); norm != "" {
			set[norm] = struct{}{}
		}
	}
	return set
}

// RequireCSRF valida Origin y X-LexDAG-CSRF: 1 en métodos inseguros autenticados por cookie.
// Omite CSRF si Authorization está presente (flujo Bearer/PAT).
// Si no hay cookie pero sí Origin, valida que Origin esté en la allowlist (ej. POST /auth/login).
func RequireCSRF(allowedOrigins []string) func(http.Handler) http.Handler {
	allowed := buildAllowedOriginSet(allowedOrigins)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}

			// /mcp jamás acepta cookies de sesión humana; su middleware exige exclusivamente
			// Authorization: Bearer <PAT kind=agent> (401 + WWW-Authenticate si falta).
			if r.URL.Path == "/mcp" {
				next.ServeHTTP(w, r)
				return
			}

			// Bearer / Authorization omite CSRF (la autenticación decidirá si es válido).
			if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
				next.ServeHTTP(w, r)
				return
			}

			originRaw := r.Header.Get("Origin")
			originNorm := NormalizeOrigin(originRaw)
			_, cookieErr := r.Cookie(auth.SessionCookieName)
			hasSessionCookie := cookieErr == nil

			if hasSessionCookie {
				_, okOrigin := allowed[originNorm]
				if originNorm == "" || !okOrigin || r.Header.Get(CSRFHeader) != CSRFHeaderValue {
					WriteProblem(w, NewProblem(
						http.StatusForbidden,
						"CSRF_VALIDATION_FAILED",
						"validación CSRF fallida: origen o cabecera de protección inválidos",
					))
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			if strings.TrimSpace(originRaw) != "" {
				if _, okOrigin := allowed[originNorm]; originNorm == "" || !okOrigin {
					WriteProblem(w, NewProblem(
						http.StatusForbidden,
						"CSRF_VALIDATION_FAILED",
						"validación CSRF fallida: origen no permitido",
					))
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

// RateLimitByIP aplica el limitador por dirección IP resuelta de forma segura.
func RateLimitByIP(limiter *RateLimiter, proxyCfg ProxyConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := ResolveClientIP(r, proxyCfg)
			allowed, retryAfter := limiter.Allow("ip:" + ip)
			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				WriteProblem(w, NewProblem(
					http.StatusTooManyRequests,
					"RATE_LIMIT_EXCEEDED",
					"demasiadas solicitudes; intente nuevamente más tarde",
				))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// HumaRateLimitByIP envuelve RateLimitByIP para operaciones individuales de Huma v2.
func HumaRateLimitByIP(limiter *RateLimiter, proxyCfg ProxyConfig) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		r, w := humachi.Unwrap(ctx)
		ip := ResolveClientIP(r, proxyCfg)
		allowed, retryAfter := limiter.Allow("ip:" + ip)
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			WriteProblem(w, NewProblem(
				http.StatusTooManyRequests,
				"RATE_LIMIT_EXCEEDED",
				"demasiadas solicitudes; intente nuevamente más tarde",
			))
			return
		}
		next(ctx)
	}
}

// RateLimitByPrincipal aplica el limitador por token_id (si es PAT) o user_id (si es sesión).
func RateLimitByPrincipal(limiter *RateLimiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFromContext(r.Context())
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			key := principalRateKey(p)
			allowed, retryAfter := limiter.Allow(key)
			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				WriteProblem(w, NewProblem(
					http.StatusTooManyRequests,
					"RATE_LIMIT_EXCEEDED",
					"demasiadas solicitudes; intente nuevamente más tarde",
				))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func principalRateKey(p auth.Principal) string {
	if p.TokenID != nil {
		return "tok:" + p.TokenID.String()
	}
	return "usr:" + p.UserID.String()
}

// AuthenticateRequest resuelve credenciales con precedencia estricta Bearer > Cookie
// (sin fallback silencioso a cookie cuando llega un header Authorization).
func AuthenticateRequest(r *http.Request, authSvc *auth.Service) (auth.Principal, bool, error) {
	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); authHeader != "" {
		scheme, token, found := strings.Cut(authHeader, " ")
		if !found || !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(token) == "" {
			return auth.Principal{}, true, auth.ErrUnauthorized
		}
		p, err := authSvc.AuthenticatePAT(r.Context(), strings.TrimSpace(token))
		return p, true, err
	}

	cookie, err := r.Cookie(auth.SessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return auth.Principal{}, false, nil
	}
	p, err := authSvc.AuthenticateSession(r.Context(), cookie.Value)
	return p, true, err
}

// RequireAuth exige sesión opaca o PAT válido (middleware chi exportado para SPEC-08+).
func RequireAuth(authSvc *auth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, provided, err := AuthenticateRequest(r, authSvc)
			if err != nil {
				WriteProblem(w, MapError(err))
				return
			}
			if !provided {
				WriteProblem(w, MapError(auth.ErrUnauthorized))
				return
			}
			setRequestLogActor(r.Context(), p)
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyPrincipal{}, p)))
		})
	}
}

// OptionalAuth adjunta Principal al contexto si llegan credenciales; rechaza si llegan credenciales inválidas.
func OptionalAuth(authSvc *auth.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, provided, err := AuthenticateRequest(r, authSvc)
			if err != nil {
				WriteProblem(w, MapError(err))
				return
			}
			if provided {
				setRequestLogActor(r.Context(), p)
				r = r.WithContext(context.WithValue(r.Context(), ctxKeyPrincipal{}, p))
			}
			next.ServeHTTP(w, r)
		})
	}
}

// HumaRequireAuth es el equivalente de RequireAuth como middleware de operación Huma v2.
func HumaRequireAuth(authSvc *auth.Service, principalLimiter *RateLimiter) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		r, w := humachi.Unwrap(ctx)
		p, provided, err := AuthenticateRequest(r, authSvc)
		if err != nil {
			WriteProblem(w, MapError(err))
			return
		}
		if !provided {
			WriteProblem(w, MapError(auth.ErrUnauthorized))
			return
		}
		setRequestLogActor(r.Context(), p)
		if principalLimiter != nil {
			allowed, retryAfter := principalLimiter.Allow(principalRateKey(p))
			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				WriteProblem(w, NewProblem(
					http.StatusTooManyRequests,
					"RATE_LIMIT_EXCEEDED",
					"demasiadas solicitudes; intente nuevamente más tarde",
				))
				return
			}
		}
		next(huma.WithValue(ctx, ctxKeyPrincipal{}, p))
	}
}

// HumaOptionalAuth es el equivalente de OptionalAuth para Huma v2 con rate limit dinámico:
// si hay Principal limita por principal; si es anónimo limita por IP.
func HumaOptionalAuth(authSvc *auth.Service, ipLimiter, principalLimiter *RateLimiter, proxyCfg ProxyConfig) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		r, w := humachi.Unwrap(ctx)
		p, provided, err := AuthenticateRequest(r, authSvc)
		if err != nil {
			WriteProblem(w, MapError(err))
			return
		}
		if provided {
			setRequestLogActor(r.Context(), p)
			if principalLimiter != nil {
				allowed, retryAfter := principalLimiter.Allow(principalRateKey(p))
				if !allowed {
					w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
					WriteProblem(w, NewProblem(
						http.StatusTooManyRequests,
						"RATE_LIMIT_EXCEEDED",
						"demasiadas solicitudes; intente nuevamente más tarde",
					))
					return
				}
			}
			next(huma.WithValue(ctx, ctxKeyPrincipal{}, p))
			return
		}
		if ipLimiter != nil {
			ip := ResolveClientIP(r, proxyCfg)
			allowed, retryAfter := ipLimiter.Allow("ip:" + ip)
			if !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
				WriteProblem(w, NewProblem(
					http.StatusTooManyRequests,
					"RATE_LIMIT_EXCEEDED",
					"demasiadas solicitudes; intente nuevamente más tarde",
				))
				return
			}
		}
		next(ctx)
	}
}

// OrgScopeOption configura restricciones adicionales en RequireOrgScope.
type OrgScopeOption func(*orgScopeConfig)

type orgScopeConfig struct {
	requireHuman bool
}

// WithRequireHumanSession exige sesión humana opaca (bloquea pat_agent con AGENT_ACTION_FORBIDDEN
// y pat_personal con HUMAN_SESSION_REQUIRED).
func WithRequireHumanSession() OrgScopeOption {
	return func(cfg *orgScopeConfig) {
		cfg.requireHuman = true
	}
}

// RequireOrgScope resuelve pertenencia anti-IDOR en {orgId}, evalúa rol_vivo ∩ scopes
// y aplica barreras de agente / HITL (middleware chi exportado para SPEC-08+).
func RequireOrgScope(authSvc *auth.Service, required governance.Scope, opts ...OrgScopeOption) func(http.Handler) http.Handler {
	var cfg orgScopeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFromContext(r.Context())
			if !ok {
				WriteProblem(w, MapError(auth.ErrUnauthorized))
				return
			}
			orgIDStr := chi.URLParam(r, "orgId")
			orgID, err := uuid.Parse(orgIDStr)
			if err != nil {
				WriteProblem(w, MapError(auth.ErrNotFound))
				return
			}
			orgCtx, err := authSvc.ResolveOrgAccess(r.Context(), p, orgID, required, cfg.requireHuman)
			if err != nil {
				WriteProblem(w, MapError(err))
				return
			}
			setRequestLogOrgID(r.Context(), orgCtx.OrganizationID.String())
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKeyOrgContext{}, orgCtx)))
		})
	}
}

// HumaRequireOrgScope es el equivalente de RequireOrgScope para operaciones Huma v2.
func HumaRequireOrgScope(authSvc *auth.Service, required governance.Scope, opts ...OrgScopeOption) func(huma.Context, func(huma.Context)) {
	var cfg orgScopeConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return func(ctx huma.Context, next func(huma.Context)) {
		_, w := humachi.Unwrap(ctx)
		p, ok := PrincipalFromContext(ctx.Context())
		if !ok {
			WriteProblem(w, MapError(auth.ErrUnauthorized))
			return
		}
		orgIDStr := ctx.Param("orgId")
		orgID, err := uuid.Parse(orgIDStr)
		if err != nil {
			WriteProblem(w, MapError(auth.ErrNotFound))
			return
		}
		orgCtx, err := authSvc.ResolveOrgAccess(ctx.Context(), p, orgID, required, cfg.requireHuman)
		if err != nil {
			WriteProblem(w, MapError(err))
			return
		}
		if r, _ := humachi.Unwrap(ctx); r != nil {
			setRequestLogOrgID(r.Context(), orgCtx.OrganizationID.String())
		}
		next(huma.WithValue(ctx, ctxKeyOrgContext{}, orgCtx))
	}
}

// HumaRequireAnyOrgScope valida pertenencia en {orgId} y permite el paso si el principal
// posee al menos uno de los scopes efectivos indicados.
func HumaRequireAnyOrgScope(authSvc *auth.Service, scopes ...governance.Scope) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		_, w := humachi.Unwrap(ctx)
		p, ok := PrincipalFromContext(ctx.Context())
		if !ok {
			WriteProblem(w, MapError(auth.ErrUnauthorized))
			return
		}
		orgIDStr := ctx.Param("orgId")
		orgID, err := uuid.Parse(orgIDStr)
		if err != nil {
			WriteProblem(w, MapError(auth.ErrNotFound))
			return
		}
		orgCtx, err := authSvc.ResolveOrgAccess(ctx.Context(), p, orgID, "", false)
		if err != nil {
			WriteProblem(w, MapError(err))
			return
		}
		allowed := len(scopes) == 0
		for _, want := range scopes {
			for _, eff := range orgCtx.EffectiveScopes {
				if eff == want {
					allowed = true
					break
				}
			}
			if allowed {
				break
			}
		}
		if !allowed {
			WriteProblem(w, NewProblem(http.StatusForbidden, "FORBIDDEN", "permisos insuficientes para ejecutar esta operación"))
			return
		}
		if r, _ := humachi.Unwrap(ctx); r != nil {
			setRequestLogOrgID(r.Context(), orgCtx.OrganizationID.String())
		}
		next(huma.WithValue(ctx, ctxKeyOrgContext{}, orgCtx))
	}
}
