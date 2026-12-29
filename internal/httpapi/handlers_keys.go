package httpapi

import (
	"context"
	"net/http"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/danielgtaylor/huma/v2"
)

type registerUserKeyInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
	Body  struct {
		PublicKey string `json:"public_key" minLength:"1" doc:"Clave pública Ed25519 en PEM PKIX o 64 caracteres hexadecimales."`
		Label     string `json:"label" minLength:"1" maxLength:"120" doc:"Etiqueta descriptiva de la clave."`
	}
}

type userKeyOutput struct {
	Body repo.UserKeySummary
}

type listUserKeysInput struct {
	OrgID      string `path:"orgId" doc:"UUID de la organización."`
	All        bool   `query:"all" doc:"Listar claves de toda la organización (para verificación entre compañeros)."`
	ActiveOnly bool   `query:"active_only" doc:"Excluir claves revocadas."`
}

type listUserKeysOutput struct {
	Body struct {
		Items []repo.UserKeySummary `json:"items"`
	}
}

type revokeUserKeyInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
	KeyID string `path:"keyId" doc:"Fingerprint SHA-256 (64 hex) de la clave Ed25519."`
	Body  struct {
		Reason string `json:"reason,omitempty" maxLength:"300" doc:"Motivo opcional de revocación."`
	}
}

type listServerKeysOutput struct {
	Body struct {
		Items []repo.ServerKeySummary `json:"items"`
	}
}

func (s *Server) registerKeyRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:   "org-keys-register",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/keys",
		Summary:       "Registrar una clave pública Ed25519 de autor",
		Tags:          []string{"Claves Ed25519"},
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoWrite),
		},
	}, func(ctx context.Context, in *registerUserKeyInput) (*userKeyOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		created, err := s.repoSvc.RegisterUserKey(ctx, orgCtx, repo.RegisterUserKeyInput{
			PublicKey: in.Body.PublicKey,
			Label:     in.Body.Label,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &userKeyOutput{Body: created}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-keys-list",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/keys",
		Summary:      "Listar claves públicas Ed25519 de la organización",
		Tags:         []string{"Claves Ed25519"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *listUserKeysInput) (*listUserKeysOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		items, err := s.repoSvc.ListUserKeys(ctx, orgCtx, repo.ListUserKeysFilter{
			All:        in.All,
			ActiveOnly: in.ActiveOnly,
		})
		if err != nil {
			return nil, MapError(err)
		}
		out := &listUserKeysOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-keys-revoke",
		Method:       http.MethodPost,
		Path:         "/api/v1/orgs/{orgId}/keys/{keyId}/revoke",
		Summary:      "Revocar una clave pública Ed25519 sin eliminarla",
		Tags:         []string{"Claves Ed25519"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoWrite),
		},
	}, func(ctx context.Context, in *revokeUserKeyInput) (*userKeyOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		revoked, err := s.repoSvc.RevokeUserKey(ctx, orgCtx, in.KeyID, in.Body.Reason)
		if err != nil {
			return nil, MapError(err)
		}
		return &userKeyOutput{Body: revoked}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "server-keys-list",
		Method:       http.MethodGet,
		Path:         "/api/v1/server-keys",
		Summary:      "Listar claves públicas globales del servidor (solo lectura)",
		Tags:         []string{"Claves Ed25519"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
		},
	}, func(ctx context.Context, _ *struct{}) (*listServerKeysOutput, error) {
		items, err := s.repoSvc.ListServerKeys(ctx)
		if err != nil {
			return nil, MapError(err)
		}
		out := &listServerKeysOutput{}
		out.Body.Items = items
		return out, nil
	})
}
