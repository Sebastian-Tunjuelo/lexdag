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

type createInvitationInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
	Body  struct {
		Email     string     `json:"email" minLength:"3" maxLength:"254" doc:"Correo electrónico del invitado."`
		Role      string     `json:"role" enum:"owner,approver,editor,viewer" doc:"Rol a asignar al aceptar."`
		ExpiresAt *time.Time `json:"expires_at,omitempty" doc:"Expiración opcional RFC 3339 (máximo 30 días)."`
	}
}

type createInvitationOutput struct {
	Body struct {
		Invitation      auth.InvitationSummary `json:"invitation"`
		InvitationToken string                 `json:"invitation_token" doc:"Token en texto plano devuelto una única vez."`
	}
}

type listInvitationsInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
}

type listInvitationsOutput struct {
	Body struct {
		Items []auth.InvitationSummary `json:"items"`
	}
}

type revokeInvitationInput struct {
	OrgID        string `path:"orgId" doc:"UUID de la organización."`
	InvitationID string `path:"invitationId" doc:"UUID de la invitación."`
}

type acceptInvitationInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
	Body  struct {
		Token       string `json:"token" minLength:"1" doc:"Token de invitación en texto plano."`
		DisplayName string `json:"display_name,omitempty" maxLength:"120" doc:"Nombre visible para usuario nuevo."`
		Password    string `json:"password,omitempty" maxLength:"128" doc:"Contraseña para usuario nuevo (10-128 caracteres)."`
	}
}

type acceptInvitationOutput struct {
	Body auth.AcceptedInvitation
}

func (s *Server) registerInvitationRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:   "org-invitations-create",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/invitations",
		Summary:       "Crear una invitación organizacional",
		Tags:          []string{"Invitations"},
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeAdmin),
		},
	}, func(ctx context.Context, in *createInvitationInput) (*createInvitationOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		created, err := s.authSvc.CreateInvitation(ctx, orgCtx, auth.CreateInvitationInput{
			Email:     in.Body.Email,
			Role:      governance.Role(in.Body.Role),
			ExpiresAt: in.Body.ExpiresAt,
		})
		if err != nil {
			return nil, MapError(err)
		}
		out := &createInvitationOutput{}
		out.Body.Invitation = created.Invitation
		out.Body.InvitationToken = created.Token
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-invitations-list",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/invitations",
		Summary:      "Listar invitaciones de la organización",
		Tags:         []string{"Invitations"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeAdmin),
		},
	}, func(ctx context.Context, _ *listInvitationsInput) (*listInvitationsOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		items, err := s.authSvc.ListInvitations(ctx, orgCtx)
		if err != nil {
			return nil, MapError(err)
		}
		out := &listInvitationsOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:   "org-invitations-revoke",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/invitations/{invitationId}",
		Summary:       "Revocar una invitación pendiente",
		Tags:          []string{"Invitations"},
		DefaultStatus: http.StatusNoContent,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeAdmin),
		},
	}, func(ctx context.Context, in *revokeInvitationInput) (*struct{}, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		invID, err := uuid.Parse(in.InvitationID)
		if err != nil {
			return nil, MapError(auth.ErrNotFound)
		}
		if err := s.authSvc.RevokeInvitation(ctx, orgCtx, invID); err != nil {
			return nil, MapError(err)
		}
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-invitations-accept",
		Method:       http.MethodPost,
		Path:         "/api/v1/orgs/{orgId}/invitations/accept",
		Summary:      "Aceptar una invitación (usuario nuevo o existente)",
		Tags:         []string{"Invitations"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Middlewares: huma.Middlewares{
			HumaOptionalAuth(s.authSvc, s.ipLimiter, s.principalLimiter, s.cfg.Proxy),
		},
	}, func(ctx context.Context, in *acceptInvitationInput) (*acceptInvitationOutput, error) {
		orgID, err := uuid.Parse(in.OrgID)
		if err != nil {
			return nil, MapError(auth.ErrNotFound)
		}
		var actor *auth.Principal
		if p, ok := PrincipalFromContext(ctx); ok {
			pCopy := p
			actor = &pCopy
		}
		accepted, err := s.authSvc.AcceptInvitation(ctx, orgID, actor, auth.AcceptInvitationInput{
			Token:       in.Body.Token,
			DisplayName: in.Body.DisplayName,
			Password:    in.Body.Password,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &acceptInvitationOutput{Body: accepted}, nil
	})
}
