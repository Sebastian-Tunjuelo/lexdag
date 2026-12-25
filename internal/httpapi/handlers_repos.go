package httpapi

import (
	"context"
	"net/http"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
)

type createRepoInput struct {
	OrgID string `path:"orgId" doc:"UUID de la organización."`
	Body  struct {
		Slug        string `json:"slug" minLength:"1" maxLength:"64" doc:"Identificador único del repositorio en la organización."`
		Name        string `json:"name" minLength:"1" maxLength:"120" doc:"Nombre legible del repositorio."`
		Description string `json:"description,omitempty" maxLength:"500" doc:"Descripción opcional."`
	}
}

type repoOutput struct {
	Body repo.RepoSummary
}

type listReposInput struct {
	OrgID           string `path:"orgId" doc:"UUID de la organización."`
	IncludeArchived bool   `query:"include_archived" doc:"Incluir repositorios archivados."`
}

type listReposOutput struct {
	Body struct {
		Items []repo.RepoSummary `json:"items"`
	}
}

type getRepoInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
}

type updateRepoInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Body   struct {
		Name        *string `json:"name,omitempty" maxLength:"120" doc:"Nuevo nombre del repositorio."`
		Description *string `json:"description,omitempty" maxLength:"500" doc:"Nueva descripción."`
		Archived    *bool   `json:"archived,omitempty" doc:"Archivar o restaurar el repositorio (requiere admin)."`
	}
}

type createBranchInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Body   struct {
		Name           string `json:"name" minLength:"1" maxLength:"128" doc:"Nombre de la rama (un solo segmento URL)."`
		FromBranch     string `json:"from_branch,omitempty" doc:"Rama origen (por defecto main)."`
		FromCommitHash string `json:"from_commit_hash,omitempty" doc:"Hash de confirmación origen alternativo."`
	}
}

type branchOutput struct {
	Body repo.BranchSummary
}

type listBranchesOutput struct {
	Body struct {
		Items []repo.BranchSummary `json:"items"`
	}
}

type branchPathInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Branch string `path:"branch" doc:"Nombre de la rama."`
}

type treeOutput struct {
	Body repo.TreeManifest
}

type branchDocInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Branch string `path:"branch" doc:"Nombre de la rama."`
	DocKey string `path:"docKey" doc:"Clave canónica del documento."`
}

type documentOutput struct {
	Body repo.DocumentSnapshot
}

type rulesOutput struct {
	Body repo.RulesSnapshot
}

type branchDocBlameInput struct {
	OrgID    string `path:"orgId" doc:"UUID de la organización."`
	RepoID   string `path:"repoId" doc:"UUID del repositorio."`
	Branch   string `path:"branch" doc:"Nombre de la rama."`
	DocKey   string `path:"docKey" doc:"Clave canónica del documento."`
	ClauseID string `query:"clause_id" doc:"ID de cláusula o 'preambulo' para historial detallado (vacío = resumen del documento)."`
	Limit    int    `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Máximo de entradas en modo historial."`
}

type blameOutput struct {
	Body repo.DocumentBlameReport
}

func parseRepoUUID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, MapError(auth.ErrNotFound)
	}
	return id, nil
}

func (s *Server) registerRepoRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:   "org-repos-create",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/repos",
		Summary:       "Crear un repositorio contractual con commit génesis C0 y rama main protegida",
		Tags:          []string{"Repositorios"},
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
	}, func(ctx context.Context, in *createRepoInput) (*repoOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		created, err := s.repoSvc.CreateRepository(ctx, orgCtx, repo.CreateRepoInput{
			Slug:        in.Body.Slug,
			Name:        in.Body.Name,
			Description: in.Body.Description,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &repoOutput{Body: created}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-repos-list",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos",
		Summary:      "Listar repositorios contractuales de la organización",
		Tags:         []string{"Repositorios"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *listReposInput) (*listReposOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		items, err := s.repoSvc.ListRepositories(ctx, orgCtx, in.IncludeArchived)
		if err != nil {
			return nil, MapError(err)
		}
		out := &listReposOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-repos-get",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}",
		Summary:      "Obtener metadatos de un repositorio y su HEAD vigente en main",
		Tags:         []string{"Repositorios"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *getRepoInput) (*repoOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		item, err := s.repoSvc.GetRepository(ctx, orgCtx, repoID)
		if err != nil {
			return nil, MapError(err)
		}
		return &repoOutput{Body: item}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-repos-update",
		Method:       http.MethodPatch,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}",
		Summary:      "Actualizar metadatos o archivar un repositorio (archivar exige admin)",
		Tags:         []string{"Repositorios"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoWrite),
		},
	}, func(ctx context.Context, in *updateRepoInput) (*repoOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		item, err := s.repoSvc.UpdateRepository(ctx, orgCtx, repoID, repo.UpdateRepoInput{
			Name:        in.Body.Name,
			Description: in.Body.Description,
			Archived:    in.Body.Archived,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &repoOutput{Body: item}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:   "org-branches-create",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/repos/{repoId}/branches",
		Summary:       "Crear una rama de trabajo no protegida",
		Tags:          []string{"Ramas"},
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
	}, func(ctx context.Context, in *createBranchInput) (*branchOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		created, err := s.repoSvc.CreateBranch(ctx, orgCtx, repoID, repo.CreateBranchInput{
			Name:           in.Body.Name,
			FromBranch:     in.Body.FromBranch,
			FromCommitHash: in.Body.FromCommitHash,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &branchOutput{Body: created}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-branches-list",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/branches",
		Summary:      "Listar ramas de un repositorio",
		Tags:         []string{"Ramas"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *getRepoInput) (*listBranchesOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		items, err := s.repoSvc.ListBranches(ctx, orgCtx, repoID)
		if err != nil {
			return nil, MapError(err)
		}
		out := &listBranchesOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-branches-get",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}",
		Summary:      "Obtener una rama por nombre",
		Tags:         []string{"Ramas"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *branchPathInput) (*branchOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		br, err := s.repoSvc.GetBranch(ctx, orgCtx, repoID, in.Branch)
		if err != nil {
			return nil, MapError(err)
		}
		return &branchOutput{Body: br}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:   "org-branches-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}",
		Summary:       "Eliminar una rama no protegida",
		Tags:          []string{"Ramas"},
		DefaultStatus: http.StatusNoContent,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoWrite),
		},
	}, func(ctx context.Context, in *branchPathInput) (*struct{}, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		if err := s.repoSvc.DeleteBranch(ctx, orgCtx, repoID, in.Branch); err != nil {
			return nil, MapError(err)
		}
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-branches-tree",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/tree",
		Summary:      "Obtener el tree manifest de HEAD para firmar commits remotos sin copia local",
		Tags:         []string{"Ramas"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *branchPathInput) (*treeOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		manifest, err := s.repoSvc.GetBranchTree(ctx, orgCtx, repoID, in.Branch)
		if err != nil {
			return nil, MapError(err)
		}
		return &treeOutput{Body: manifest}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-branches-document-get",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}",
		Summary:      "Leer un documento canónico completo desde HEAD de la rama",
		Tags:         []string{"Ramas"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *branchDocInput) (*documentOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		doc, err := s.repoSvc.GetBranchDocument(ctx, orgCtx, repoID, in.Branch, in.DocKey)
		if err != nil {
			return nil, MapError(err)
		}
		return &documentOutput{Body: doc}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-branches-rules-get",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/rules",
		Summary:      "Leer .lexdag/rules.yaml vigente en HEAD de la rama",
		Tags:         []string{"Ramas"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *branchPathInput) (*rulesOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		rules, err := s.repoSvc.GetBranchRules(ctx, orgCtx, repoID, in.Branch)
		if err != nil {
			return nil, MapError(err)
		}
		return &rulesOutput{Body: rules}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-branches-document-blame",
		Method:       http.MethodGet,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/branches/{branch}/documents/{docKey}/blame",
		Summary:      "Consultar atribución por cláusula o historial estructural (invariante ante renumeración)",
		Tags:         []string{"Ramas"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *branchDocBlameInput) (*blameOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		report, err := s.repoSvc.GetDocumentBlame(ctx, orgCtx, repoID, in.Branch, in.DocKey, repo.BlameFilter{
			ClauseID: in.ClauseID,
			Limit:    in.Limit,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &blameOutput{Body: report}, nil
	})
}
