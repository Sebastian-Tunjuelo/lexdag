package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/google/uuid"
)

type searchRepoRequestBody struct {
	Query  string `json:"query" minLength:"1" maxLength:"500" doc:"Consulta léxica o semántica sobre las cláusulas de la rama."`
	Branch string `json:"branch,omitempty" maxLength:"128" doc:"Rama objetivo (por defecto main)."`
	Mode   string `json:"mode,omitempty" enum:"hybrid,fts,vector" doc:"Modalidad de recuperación: hybrid (por defecto), fts o vector."`
	Limit  int    `json:"limit,omitempty" minimum:"1" maximum:"20" doc:"Cantidad máxima de resultados (1..20, por defecto 10)."`
}

type searchRepoInput struct {
	OrgID  string `path:"orgId" format:"uuid" doc:"UUID de la organización."`
	RepoID string `path:"repoId" format:"uuid" doc:"UUID del repositorio."`
	Body   searchRepoRequestBody
}

type searchRepoOutput struct {
	Body rag.SearchOutput
}

func humaSearchRateLimit(limiter *RateLimiter) func(huma.Context, func(huma.Context)) {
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
		key := "search:" + orgID + ":" + actorKey
		allowed, retryAfter := limiter.Allow(key)
		if !allowed {
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			WriteProblem(w, NewProblem(
				http.StatusTooManyRequests,
				"RATE_LIMIT_EXCEEDED",
				"demasiadas solicitudes de búsqueda; intente más tarde",
			))
			return
		}
		next(ctx)
	}
}

func (s *Server) registerSearchRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:  "org-repos-search",
		Method:       http.MethodPost,
		Path:         "/api/v1/orgs/{orgId}/repos/{repoId}/search",
		Summary:      "Buscar cláusulas mediante motor RAG híbrido (FTS + pgvector exacto + RRF)",
		Tags:         []string{"Búsqueda"},
		MaxBodyBytes: s.cfg.MaxBodyBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.principalLimiter),
			HumaRequireOrgScope(s.authSvc, governance.ScopeRepoRead),
			humaSearchRateLimit(s.searchLimiter),
		},
	}, func(ctx context.Context, in *searchRepoInput) (*searchRepoOutput, error) {
		orgCtx, ok := OrgContextFromContext(ctx)
		if !ok {
			return nil, MapError(auth.ErrUnauthorized)
		}
		repoID, err := parseRepoUUID(in.RepoID)
		if err != nil {
			return nil, err
		}
		out, err := s.searchSvc.Search(ctx, orgCtx, repoID, rag.SearchInput{
			Branch: in.Body.Branch,
			Query:  in.Body.Query,
			Mode:   in.Body.Mode,
			Limit:  in.Body.Limit,
		})
		if err != nil {
			return nil, MapError(err)
		}
		return &searchRepoOutput{Body: out}, nil
	})
}
