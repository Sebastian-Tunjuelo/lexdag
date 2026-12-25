package httpapi

import (
	"context"
	"net/http"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/danielgtaylor/huma/v2"
)

type createCommitInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Branch string `path:"branch" doc:"Nombre de la rama destino (no protegida)."`
	Body   struct {
		ExpectedParentHash string                     `json:"expected_parent_hash" minLength:"64" maxLength:"64" doc:"HEAD esperado para compare-and-swap."`
		Message            string                     `json:"message" minLength:"1" maxLength:"500" doc:"Mensaje de la confirmación (sin PII)."`
		Documents          []repo.CommitDocumentInput `json:"documents,omitempty" maxItems:"50" doc:"Documentos canónicos nuevos o actualizados."`
		DeletedDocKeys     []string                   `json:"deleted_doc_keys,omitempty" doc:"Claves de documentos a eliminar explícitamente."`
		RulesYAML          *string                    `json:"rules_yaml,omitempty" doc:"Contenido actualizado de .lexdag/rules.yaml."`
		DeleteRules        bool                       `json:"delete_rules,omitempty" doc:"Eliminar .lexdag/rules.yaml en esta confirmación."`
		Signature          *repo.CommitSignatureInput `json:"signature,omitempty" doc:"Firma Ed25519 del autor; si se omite firma el servidor."`
	}
}

type commitDetailOutput struct {
	Body repo.CommitDetail
}

type listCommitsInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Branch string `query:"branch" doc:"Filtrar ancestros desde HEAD de la rama indicada."`
	Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Máximo de confirmaciones a devolver."`
}

type listCommitsOutput struct {
	Body struct {
		Items []repo.CommitSummary `json:"items"`
	}
}

type commitPathInput struct {
	OrgID      string `path:"orgId" doc:"UUID de la organización."`
	RepoID     string `path:"repoId" doc:"UUID del repositorio."`
	CommitHash string `path:"commitHash" doc:"Hash SHA-256 de la confirmación."`
}

type verifyCommitOutput struct {
	Body repo.CommitVerifyReport
}

func (s *Server) registerCommitRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:   "org-commits-create",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/commits",
		Summary:       "Confirmar cambios firmados sobre una rama no protegida (CAS)",
		Tags:          []string{"Confirmaciones"},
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
	}, func(ctx context.Context, in *createCommitInput) (*commitDetailOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		detail, err := s.repoSvc.CreateCommit(ctx, orgCtx, repoID, in.Branch, repo.CreateCommitInput{
			ExpectedParentHash: in.Body.ExpectedParentHash,
			Message:            in.Body.Message,
			Documents:          in.Body.Documents,
			DeletedDocKeys:     in.Body.DeletedDocKeys,
			RulesYAML:          in.Body.RulesYAML,
			DeleteRules:        in.Body.DeleteRules,
			Signature:          in.Body.Signature,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &commitDetailOutput{Body: detail}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-commits-list",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/commits",
		Summary:      "Listar historial de confirmaciones del repositorio",
		Tags:         []string{"Confirmaciones"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *listCommitsInput) (*listCommitsOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		items, err := s.repoSvc.ListCommits(ctx, orgCtx, repoID, repo.ListCommitsFilter{
			Branch: in.Branch,
			Limit:  in.Limit,
		})
		if err != nil {
			return nil, MapError(err)
		}
		out := &listCommitsOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-commits-get",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}",
		Summary:      "Obtener el detalle y manifiesto de una confirmación",
		Tags:         []string{"Confirmaciones"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *commitPathInput) (*commitDetailOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		detail, err := s.repoSvc.GetCommit(ctx, orgCtx, repoID, in.CommitHash)
		if err != nil {
			return nil, MapError(err)
		}
		return &commitDetailOutput{Body: detail}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-commits-verify",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/commits/{commitHash}/verify",
		Summary:      "Verificar criptográficamente una confirmación en modo histórico (anti-backdating)",
		Tags:         []string{"Confirmaciones"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *commitPathInput) (*verifyCommitOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		report, err := s.repoSvc.VerifyCommit(ctx, orgCtx, repoID, in.CommitHash)
		if err != nil {
			return nil, MapError(err)
		}
		return &verifyCommitOutput{Body: report}, nil
	})
}
