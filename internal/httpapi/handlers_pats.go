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

type createPATInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
	Body  struct {
		Name      string     `json:"name" minLength:"1" maxLength:"100" doc:"Etiqueta descriptiva del token."`
		Kind      string     `json:"kind" enum:"personal,agent" doc:"Tipo de PAT (personal o agent)."`
		Scopes    []string   `json:"scopes" minItems:"1" doc:"Scopes solicitados."`
		ExpiresAt *time.Time `json:"expires_at,omitempty" doc:"Fecha opcional de expiración RFC 3339."`
	}
}

type createPATOutput struct {
	Body struct {
		PAT   auth.PATSummary `json:"pat"`
		Token string          `json:"token" doc:"Valor en texto plano devuelto una única vez."`
	}
}

type listPATsInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
	All   bool   `query:"all" doc:"Listar todos los PATs de la organización (requiere scope admin)."`
}

type listPATsOutput struct {
	Body struct {
		Items []auth.PATSummary `json:"items"`
	}
}

type revokePATInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
	PatID string `path:"patId" doc:"UUID del PAT a revocar."`
}

func (s *Server) registerPATRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:   "org-pats-create",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/pats",
		Summary:       "Emitir un PAT personal o de agente",
		Tags:          []string{"PATs"},
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, "", WithRequireHumanSession()),
		},
	}, func(ctx context.Context, in *createPATInput) (*createPATOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		scopes := make([]governance.Scope, len(in.Body.Scopes))
		for i, raw := range in.Body.Scopes {
			scopes[i] = governance.Scope(raw)
		}
		created, err := s.authSvc.CreatePAT(ctx, orgCtx, auth.CreatePATInput{
			Name:      in.Body.Name,
			Kind:      governance.TokenKind(in.Body.Kind),
			Scopes:    scopes,
			ExpiresAt: in.Body.ExpiresAt,
		})
		if err != nil {
			return nil, MapError(err)
		}
		out := &createPATOutput{}
		out.Body.PAT = created.PAT
		out.Body.Token = created.Token
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-pats-list",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/pats",
		Summary:      "Listar PATs (sin exponer secretos)",
		Tags:         []string{"PATs"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, "", WithRequireHumanSession()),
		},
	}, func(ctx context.Context, in *listPATsInput) (*listPATsOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		items, err := s.authSvc.ListPATs(ctx, orgCtx, in.All)
		if err != nil {
			return nil, MapError(err)
		}
		out := &listPATsOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:   "org-pats-revoke",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/pats/{patId}",
		Summary:       "Revocar un PAT existente",
		Tags:          []string{"PATs"},
		DefaultStatus: http.StatusNoContent,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, "", WithRequireHumanSession()),
		},
	}, func(ctx context.Context, in *revokePATInput) (*struct{}, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		patID, err := uuid.Parse(in.PatID)
		if err != nil {
			return nil, MapError(auth.ErrNotFound)
		}
		if err := s.authSvc.RevokePAT(ctx, orgCtx, patID); err != nil {
			return nil, MapError(err)
		}
		return nil, nil
	})
}
