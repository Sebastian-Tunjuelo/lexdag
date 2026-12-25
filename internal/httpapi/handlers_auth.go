package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
)

type loginInput struct {
	Body struct {
		Email    string `json:"email" minLength:"3" maxLength:"254" doc:"Correo electrónico del usuario."`
		Password string `json:"password" minLength:"1" maxLength:"128" doc:"Contraseña local."`
	}
}

type loginOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      struct {
		UserID      uuid.UUID                `json:"user_id"`
		DisplayName string                   `json:"display_name"`
		Memberships []auth.MembershipSummary `json:"memberships"`
	}
}

type logoutOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
}

type meOutput struct {
	Body struct {
		UserID      uuid.UUID                `json:"user_id"`
		DisplayName string                   `json:"display_name"`
		AuthMethod  governance.AuthMethod    `json:"auth_method"`
		TokenPrefix string                   `json:"token_prefix,omitempty"`
		Memberships []auth.MembershipSummary `json:"memberships"`
	}
}

func (s *Server) registerAuthRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:  "auth-login",
		Method:       http.MethodPost,
		Path:         "/api/v1/auth/login",
		Summary:      "Iniciar sesión con correo y contraseña",
		Tags:         []string{"Auth"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Middlewares:  huma.Middlewares{HumaRateLimitByIP(s.ipLimiter, s.cfg.Proxy)},
	}, func(ctx context.Context, in *loginInput) (*loginOutput, error) {
		res, err := s.authSvc.Login(ctx, in.Body.Email, in.Body.Password)
		if err != nil {
			return nil, MapError(err)
		}

		maxAge := int(time.Until(res.ExpiresAt).Seconds())
		if maxAge < 0 {
			maxAge = 0
		}

		out := &loginOutput{
			SetCookie: http.Cookie{ // #nosec G124 -- Secure controlado por LEXDAG_COOKIE_SECURE (default true; false solo en HTTP local)
				Name:     auth.SessionCookieName,
				Value:    res.SessionToken,
				Path:     "/",
				Expires:  res.ExpiresAt,
				MaxAge:   maxAge,
				HttpOnly: true,
				Secure:   s.cfg.CookieSecure,
				SameSite: http.SameSiteLaxMode,
			},
		}
		out.Body.UserID = res.UserID
		out.Body.DisplayName = res.DisplayName
		out.Body.Memberships = res.Memberships
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:   "auth-logout",
		Method:        http.MethodPost,
		Path:          "/api/v1/auth/logout",
		Summary:       "Cerrar la sesión humana actual",
		Tags:          []string{"Auth"},
		DefaultStatus: http.StatusNoContent,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
		},
		Middlewares: huma.Middlewares{HumaRequireAuth(s.authSvc, s.principalLimiter)},
	}, func(ctx context.Context, _ *struct{}) (*logoutOutput, error) {
		p, ok := PrincipalFromContext(ctx)
		if !ok || p.Method != governance.AuthMethodSession || p.SessionID == nil {
			return nil, NewProblem(http.StatusUnauthorized, "UNAUTHORIZED", "se requiere una sesión humana válida")
		}
		if err := s.authSvc.Logout(ctx, *p.SessionID); err != nil {
			return nil, MapError(err)
		}
		return &logoutOutput{
			SetCookie: http.Cookie{ // #nosec G124 -- Secure controlado por LEXDAG_COOKIE_SECURE (default true; false solo en HTTP local)
				Name:     auth.SessionCookieName,
				Value:    "",
				Path:     "/",
				MaxAge:   -1,
				Expires:  time.Unix(0, 0).UTC(),
				HttpOnly: true,
				Secure:   s.cfg.CookieSecure,
				SameSite: http.SameSiteLaxMode,
			},
		}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "auth-me",
		Method:       http.MethodGet,
		Path:         "/api/v1/auth/me",
		Summary:      "Consultar el perfil autenticado y sus membresías",
		Tags:         []string{"Auth"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{HumaRequireAuth(s.authSvc, s.principalLimiter)},
	}, func(ctx context.Context, _ *struct{}) (*meOutput, error) {
		p, ok := PrincipalFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		memberships, err := s.authSvc.ListUserMemberships(ctx, p.UserID)
		if err != nil {
			return nil, MapError(err)
		}
		if p.Method != governance.AuthMethodSession && p.TokenOrgID != nil {
			filtered := make([]auth.MembershipSummary, 0, 1)
			for _, m := range memberships {
				if m.OrganizationID == *p.TokenOrgID {
					filtered = append(filtered, m)
				}
			}
			memberships = filtered
		}

		out := &meOutput{}
		out.Body.UserID = p.UserID
		out.Body.DisplayName = p.DisplayName
		out.Body.AuthMethod = p.Method
		out.Body.TokenPrefix = p.TokenPrefix
		out.Body.Memberships = memberships
		return out, nil
	})
}
