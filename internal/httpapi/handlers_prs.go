package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/google/uuid"
)

type createPRInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Body   struct {
		SourceBranch string `json:"source_branch" minLength:"1" maxLength:"128" doc:"Rama origen con cambios respecto a main."`
		Title        string `json:"title" minLength:"1" maxLength:"200" doc:"Título breve de la propuesta de cambio."`
		Description  string `json:"description,omitempty" maxLength:"4000" doc:"Descripción de contexto."`
	}
}

type listPRsInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	Status string `query:"status" default:"all" enum:"open,merged,closed,all" doc:"Filtro por estado."`
	Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"100" doc:"Máximo de resultados."`
}

type prPathInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	PRID   string `path:"prId" doc:"UUID de la propuesta de cambio."`
}

type updatePRInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	PRID   string `path:"prId" doc:"UUID de la propuesta de cambio."`
	Body   struct {
		Title       *string `json:"title,omitempty" maxLength:"200"`
		Description *string `json:"description,omitempty" maxLength:"4000"`
		Status      *string `json:"status,omitempty" doc:"Use 'closed' para cerrar un PR abierto."`
	}
}

type addCitationInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	PRID   string `path:"prId" doc:"UUID de la propuesta de cambio."`
	Body   struct {
		TargetKey  string `json:"target_key" minLength:"1" maxLength:"300" doc:"Clave canónica del cambio sustantivo."`
		EvidenceID string `json:"evidence_id" doc:"UUID de la evidencia en el mismo repositorio."`
		Note       string `json:"note,omitempty" maxLength:"500" doc:"Nota opcional de respaldo."`
	}
}

type deleteCitationInput struct {
	OrgID      string `path:"orgId" doc:"UUID de la organización."`
	RepoID     string `path:"repoId" doc:"UUID del repositorio."`
	PRID       string `path:"prId" doc:"UUID de la propuesta de cambio."`
	CitationID string `path:"citationId" doc:"UUID de la cita."`
}

type createReviewInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	PRID   string `path:"prId" doc:"UUID de la propuesta de cambio."`
	Body   struct {
		CommitHash string `json:"commit_hash" minLength:"64" maxLength:"64" doc:"Head vigente sobre el cual se emite la revisión."`
		Decision   string `json:"decision" enum:"approved,changes_requested" doc:"Decisión de revisión humana."`
		Comment    string `json:"comment,omitempty" maxLength:"2000" doc:"Comentario opcional."`
	}
}

type mergePRInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	PRID   string `path:"prId" doc:"UUID de la propuesta de cambio."`
	Body   *struct {
		Message string `json:"message,omitempty" maxLength:"500" doc:"Mensaje opcional de fusión."`
	}
}

type resolveSyncDocInput struct {
	Markdown string `json:"markdown" minLength:"1" doc:"Contenido Markdown completo del documento resuelto."`
}

type resolveSyncInput struct {
	OrgID  string `path:"orgId" doc:"UUID de la organización."`
	RepoID string `path:"repoId" doc:"UUID del repositorio."`
	PRID   string `path:"prId" doc:"UUID de la propuesta de cambio."`
	Body   struct {
		ExpectedSourceHead string                `json:"expected_source_head" minLength:"64" maxLength:"64" doc:"Head vigente de la rama origen (CAS)."`
		ExpectedTargetHead string                `json:"expected_target_head" minLength:"64" maxLength:"64" doc:"Head vigente de main (CAS)."`
		Message            string                `json:"message" minLength:"1" maxLength:"500" doc:"Mensaje de confirmación de la resolución (sin PII)."`
		Documents          []resolveSyncDocInput `json:"documents,omitempty" maxItems:"50" doc:"Documentos Markdown completos que resuelven conflictos."`
		DeletedDocKeys     []string              `json:"deleted_doc_keys,omitempty" doc:"Claves doc_key eliminadas explícitamente para resolver conflictos."`
		RulesYAML          *string               `json:"rules_yaml,omitempty" doc:"Contenido YAML completo de .lexdag/rules.yaml resuelto."`
		DeleteRules        bool                  `json:"delete_rules,omitempty" doc:"Indica eliminación explícita de .lexdag/rules.yaml."`
	}
}

type prDetailOutput struct{ Body pr.PRDetail }
type prSummaryOutput struct{ Body pr.PRSummary }
type prDiffOutput struct{ Body pr.PRDiffReport }
type prSyncOutput struct{ Body pr.SyncResult }
type prCitationOutput struct{ Body pr.CitationSummary }
type prChecksOutput struct{ Body pr.PRChecksSnapshot }
type prRetryChecksOutput struct{ Body pr.RetryChecksResult }
type prReviewOutput struct{ Body pr.ReviewSummary }
type prGatesOutput struct{ Body pr.MergeGatesReport }
type prMergeOutput struct{ Body pr.MergePRResponse }

type listPRsOutput struct {
	Body struct {
		Items []pr.PRSummary `json:"items"`
	}
}
type listCitationsOutput struct {
	Body struct {
		Items []pr.CitationSummary `json:"items"`
	}
}
type listReviewsOutput struct {
	Body struct {
		Items []pr.ReviewSummary `json:"items"`
	}
}

func parsePRUUID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, NewProblem(http.StatusNotFound, "RESOURCE_NOT_FOUND", "propuesta de cambio no encontrada")
	}
	return id, nil
}

func parseCitationUUID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, NewProblem(http.StatusNotFound, "RESOURCE_NOT_FOUND", "cita no encontrada")
	}
	return id, nil
}

func humaChecksRetryRateLimit(limiter *RateLimiter) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		_, w := humachi.Unwrap(ctx)
		if limiter == nil {
			next(ctx)
			return
		}
		actorKey := "anon"
		if p, ok := PrincipalFromContext(ctx.Context()); ok {
			actorKey = principalRateKey(p)
		}
		orgID := "invalid"
		if orgCtx, ok := OrgContextFromContext(ctx.Context()); ok {
			orgID = orgCtx.OrganizationID.String()
		} else if parsed, err := uuid.Parse(ctx.Param("orgId")); err == nil {
			orgID = parsed.String()
		}
		key := "checks-retry:" + orgID + ":" + actorKey
		allowed, retryAfter := limiter.Allow(key)
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			WriteProblem(w, NewProblem(
				http.StatusTooManyRequests,
				"RATE_LIMIT_EXCEEDED",
				"demasiadas solicitudes de re-ejecución de verificaciones; intente más tarde",
			))
			return
		}
		next(ctx)
	}
}

func (s *Server) registerPRRoutes() {
	sec := []map[string][]string{{"sessionCookie": {}}, {"bearerAuth": {}}}
	basePath := "/api/v1/orgs/{orgId}/repos/{repoId}/prs"

	huma.Register(s.API, huma.Operation{
		OperationID:   "org-prs-create",
		Method:        http.MethodPost,
		Path:          basePath,
		Summary:       "Abrir una propuesta de cambio (PR) rama → main",
		Tags:          []string{"Propuestas de Cambio"},
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security:      sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopePRDraft),
		},
	}, func(ctx context.Context, in *createPRInput) (*prDetailOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		detail, err := s.prSvc.Create(ctx, orgCtx, repoID, pr.CreatePRInput{
			SourceBranch: in.Body.SourceBranch,
			Title:        in.Body.Title,
			Description:  in.Body.Description,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &prDetailOutput{Body: detail}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-list",
		Method:       http.MethodGet,
		Path:         basePath,
		Summary:      "Listar propuestas de cambio del repositorio",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *listPRsInput) (*listPRsOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		items, err := s.prSvc.List(ctx, orgCtx, repoID, pr.ListPRsFilter{
			Status: in.Status,
			Limit:  in.Limit,
		})
		if err != nil {
			return nil, MapError(err)
		}
		out := &listPRsOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-get",
		Method:       http.MethodGet,
		Path:         basePath + "/{prId}",
		Summary:      "Obtener el detalle completo de un PR (solo lectura)",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *prPathInput) (*prDetailOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		detail, err := s.prSvc.Get(ctx, orgCtx, repoID, prID)
		if err != nil {
			return nil, MapError(err)
		}
		return &prDetailOutput{Body: detail}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-update",
		Method:       http.MethodPatch,
		Path:         basePath + "/{prId}",
		Summary:      "Actualizar metadatos o cerrar un PR abierto",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireAnyOrgScope(s.authSvc, governance.ScopePRDraft, governance.ScopePRReview),
		},
	}, func(ctx context.Context, in *updatePRInput) (*prSummaryOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		summary, err := s.prSvc.Update(ctx, orgCtx, repoID, prID, pr.UpdatePRInput{
			Title:       in.Body.Title,
			Description: in.Body.Description,
			Status:      in.Body.Status,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &prSummaryOutput{Body: summary}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-diff",
		Method:       http.MethodGet,
		Path:         basePath + "/{prId}/diff",
		Summary:      "Calcular diff estructural y conflictos 3-way (solo lectura)",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *prPathInput) (*prDiffOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		report, err := s.prSvc.GetDiff(ctx, orgCtx, repoID, prID)
		if err != nil {
			return nil, MapError(err)
		}
		return &prDiffOutput{Body: report}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-sync",
		Method:       http.MethodPost,
		Path:         basePath + "/{prId}/sync",
		Summary:      "Sincronizar rama origen con main (is_pure_sync o 409 MERGE_CONFLICT)",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoWrite),
		},
	}, func(ctx context.Context, in *prPathInput) (*prSyncOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		res, err := s.prSvc.Sync(ctx, orgCtx, repoID, prID)
		if err != nil {
			return nil, MapError(err)
		}
		return &prSyncOutput{Body: res}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-sync-resolve",
		Method:       http.MethodPost,
		Path:         basePath + "/{prId}/sync/resolve",
		Summary:      "Resolver conflictos 3-way de un PR con commit de 2 padres (is_pure_sync=false)",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoWrite),
		},
	}, func(ctx context.Context, in *resolveSyncInput) (*prSyncOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		docs := make([]pr.ResolveSyncDocumentInput, 0, len(in.Body.Documents))
		for _, d := range in.Body.Documents {
			docs = append(docs, pr.ResolveSyncDocumentInput{Markdown: d.Markdown})
		}
		res, err := s.prSvc.ResolveSyncConflicts(ctx, orgCtx, repoID, prID, pr.ResolveSyncInput{
			ExpectedSourceHead: in.Body.ExpectedSourceHead,
			ExpectedTargetHead: in.Body.ExpectedTargetHead,
			Message:            in.Body.Message,
			Documents:          docs,
			DeletedDocKeys:     in.Body.DeletedDocKeys,
			RulesYAML:          in.Body.RulesYAML,
			DeleteRules:        in.Body.DeleteRules,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &prSyncOutput{Body: res}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:   "org-prs-citations-add",
		Method:        http.MethodPost,
		Path:          basePath + "/{prId}/citations",
		Summary:       "Añadir una cita verificable para la Compuerta 1",
		Tags:          []string{"Propuestas de Cambio"},
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security:      sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopePRDraft),
		},
	}, func(ctx context.Context, in *addCitationInput) (*prCitationOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		evID, err := uuid.Parse(in.Body.EvidenceID)
		if err != nil {
			return nil, NewProblem(http.StatusNotFound, "RESOURCE_NOT_FOUND", "evidencia no encontrada")
		}
		cit, err := s.prSvc.AddCitation(ctx, orgCtx, repoID, prID, pr.AddCitationInput{
			TargetKey:  in.Body.TargetKey,
			EvidenceID: evID,
			Note:       in.Body.Note,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &prCitationOutput{Body: cit}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-citations-list",
		Method:       http.MethodGet,
		Path:         basePath + "/{prId}/citations",
		Summary:      "Listar citas verificables de un PR",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *prPathInput) (*listCitationsOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		items, err := s.prSvc.ListCitations(ctx, orgCtx, repoID, prID)
		if err != nil {
			return nil, MapError(err)
		}
		out := &listCitationsOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:   "org-prs-citations-delete",
		Method:        http.MethodDelete,
		Path:          basePath + "/{prId}/citations/{citationId}",
		Summary:       "Eliminar una cita de un PR abierto",
		Tags:          []string{"Propuestas de Cambio"},
		DefaultStatus: http.StatusNoContent,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security:      sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopePRDraft),
		},
	}, func(ctx context.Context, in *deleteCitationInput) (*struct{}, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		citID, err := parseCitationUUID(in.CitationID)
		if err != nil {
			return nil, err
		}
		if err := s.prSvc.DeleteCitation(ctx, orgCtx, repoID, prID, citID); err != nil {
			return nil, MapError(err)
		}
		return nil, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-checks-list",
		Method:       http.MethodGet,
		Path:         basePath + "/{prId}/checks",
		Summary:      "Consultar estado de verificaciones del par vigente (solo lectura)",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *prPathInput) (*prChecksOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		snap, err := s.prSvc.ListChecks(ctx, orgCtx, repoID, prID)
		if err != nil {
			return nil, MapError(err)
		}
		return &prChecksOutput{Body: snap}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-checks-retry",
		Method:       http.MethodPost,
		Path:         basePath + "/{prId}/checks/retry",
		Summary:      "Re-ejecutar explícitamente los checks determinísticos para el par vigente",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireAnyOrgScope(s.authSvc, governance.ScopePRDraft, governance.ScopePRReview),
			humaChecksRetryRateLimit(s.checksRetryLimiter),
		},
	}, func(ctx context.Context, in *prPathInput) (*prRetryChecksOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		res, err := s.prSvc.RetryChecks(ctx, orgCtx, repoID, prID)
		if err != nil {
			return nil, MapError(err)
		}
		return &prRetryChecksOutput{Body: res}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:   "org-prs-reviews-create",
		Method:        http.MethodPost,
		Path:          basePath + "/{prId}/reviews",
		Summary:       "Emitir revisión humana HITL sobre el head vigente (solo sesión web)",
		Tags:          []string{"Propuestas de Cambio"},
		DefaultStatus: http.StatusCreated,
		MaxBodyBytes:  s.cfg.MaxBodyBytes,
		Security:      []map[string][]string{{"sessionCookie": {}}},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopePRReview, WithRequireHumanSession()),
		},
	}, func(ctx context.Context, in *createReviewInput) (*prReviewOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		rev, err := s.prSvc.CreateReview(ctx, orgCtx, repoID, prID, pr.CreateReviewInput{
			CommitHash: in.Body.CommitHash,
			Decision:   in.Body.Decision,
			Comment:    in.Body.Comment,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &prReviewOutput{Body: rev}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-reviews-list",
		Method:       http.MethodGet,
		Path:         basePath + "/{prId}/reviews",
		Summary:      "Listar revisiones HITL de un PR",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *prPathInput) (*listReviewsOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		items, err := s.prSvc.ListReviews(ctx, orgCtx, repoID, prID)
		if err != nil {
			return nil, MapError(err)
		}
		out := &listReviewsOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-gates",
		Method:       http.MethodGet,
		Path:         basePath + "/{prId}/gates",
		Summary:      "Evaluar las 4 compuertas de fusión (solo lectura, fail-closed)",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     sec,
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
		},
	}, func(ctx context.Context, in *prPathInput) (*prGatesOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		rep, err := s.prSvc.EvaluateGates(ctx, orgCtx, repoID, prID)
		if err != nil {
			return nil, MapError(err)
		}
		return &prGatesOutput{Body: rep}, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "org-prs-merge",
		Method:       http.MethodPost,
		Path:         basePath + "/{prId}/merge",
		Summary:      "Fusionar un PR en main con 4 Merge Gates, CAS y atestación (solo sesión web)",
		Tags:         []string{"Propuestas de Cambio"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security:     []map[string][]string{{"sessionCookie": {}}},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopePRMerge, WithRequireHumanSession()),
		},
	}, func(ctx context.Context, in *mergePRInput) (*prMergeOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		prID, err := parsePRUUID(in.PRID)
		if err != nil {
			return nil, err
		}
		msg := ""
		if in.Body != nil {
			msg = in.Body.Message
		}
		res, err := s.prSvc.Merge(ctx, orgCtx, repoID, prID, pr.MergePRInput{Message: msg})
		if err != nil {
			return nil, MapError(err)
		}
		return &prMergeOutput{Body: res}, nil
	})
}
