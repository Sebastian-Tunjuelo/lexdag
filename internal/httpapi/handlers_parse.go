package httpapi

import (
	"context"
	"net/http"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/danielgtaylor/huma/v2"
)

type markdownBodyInput struct {
	Body struct {
		Markdown string `json:"markdown" doc:"Contenido Markdown canónico del documento."`
	}
}

type parseMetaResponse struct {
	DocKey  string `json:"doc_key"`
	Title   string `json:"title"`
	DocType string `json:"doc_type"`
}

type danglingRefResponse struct {
	Code         string `json:"code"`
	FromClauseID string `json:"from_clause_id"`
	TargetID     string `json:"target_id"`
}

type parseOutput struct {
	Body struct {
		Meta          parseMetaResponse              `json:"meta"`
		Terms         map[string]repo.TermSnapshot   `json:"terms"`
		Preamble      string                         `json:"preamble"`
		PreambleHash  string                         `json:"preamble_hash"`
		PreambleLinks []string                       `json:"preamble_links"`
		DocTreeHash   string                         `json:"doc_tree_hash"`
		Clauses       []repo.ClauseSnapshot          `json:"clauses"`
		DanglingRefs  []danglingRefResponse          `json:"dangling_refs"`
	}
}

type formatOutput struct {
	Body struct {
		FormattedMarkdown string `json:"formatted_markdown"`
		Changed           bool   `json:"changed"`
	}
}

func (s *Server) registerParseRoutes() {
	huma.Register(s.API, huma.Operation{
		OperationID:  "document-parse",
		Method:       http.MethodPost,
		Path:         "/api/v1/parse",
		Summary:      "Parsear y hashear un documento Markdown canónico (fuente única Go)",
		Tags:         []string{"Parser"},
		MaxBodyBytes: s.cfg.MaxParseBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.parseLimiter),
		},
	}, func(_ context.Context, in *markdownBodyInput) (*parseOutput, error) {
		norm := clause.Normalize([]byte(in.Body.Markdown))
		doc, err := clause.ParseDocument(norm)
		if err != nil {
			return nil, MapError(err)
		}
		res, err := dag.HashDocV1(doc)
		if err != nil {
			return nil, MapError(err)
		}
		dangling := clause.CheckDanglingRefs(doc)

		terms := make(map[string]repo.TermSnapshot, len(res.Terms))
		for k, t := range res.Terms {
			terms[k] = repo.TermSnapshot{
				Dimension:      string(t.Dimension),
				Currency:       t.Currency,
				CanonicalUnit:  t.CanonicalUnit,
				CanonicalValue: t.CanonicalValue,
			}
		}
		clauses := make([]repo.ClauseSnapshot, 0, len(doc.Clauses))
		for _, c := range doc.Clauses {
			links := c.Links
			if links == nil {
				links = []string{}
			}
			clauses = append(clauses, repo.ClauseSnapshot{
				ID:                c.ID,
				Level:             c.Level,
				ParentID:          c.ParentID,
				Position:          c.Position,
				RawHeading:        c.RawHeading,
				NormalizedHeading: c.NormalizedHeading,
				NormalizedBody:    c.NormalizedBody,
				ClauseHash:        res.ClauseHashes[c.ID],
				Links:             links,
			})
		}
		preambleLinks := doc.PreambleLinks
		if preambleLinks == nil {
			preambleLinks = []string{}
		}
		danglingOut := make([]danglingRefResponse, 0, len(dangling))
		for _, ref := range dangling {
			danglingOut = append(danglingOut, danglingRefResponse{
				Code:         ref.Code,
				FromClauseID: ref.FromClauseID,
				TargetID:     ref.TargetID,
			})
		}

		out := &parseOutput{}
		out.Body.Meta = parseMetaResponse{
			DocKey:  doc.Meta.DocKey,
			Title:   doc.Meta.Title,
			DocType: doc.Meta.DocType,
		}
		out.Body.Terms = terms
		out.Body.Preamble = doc.Preamble
		out.Body.PreambleHash = res.PreambleHash
		out.Body.PreambleLinks = preambleLinks
		out.Body.DocTreeHash = res.DocTreeHash
		out.Body.Clauses = clauses
		out.Body.DanglingRefs = danglingOut
		return out, nil
	})

	huma.Register(s.API, huma.Operation{
		OperationID:  "document-format",
		Method:       http.MethodPost,
		Path:         "/api/v1/format",
		Summary:      "Formatear encabezados ATX asignando {#clause-id} de forma idempotente",
		Tags:         []string{"Parser"},
		MaxBodyBytes: s.cfg.MaxParseBytes,
		Security: []map[string][]string{
			{"sessionCookie": {}},
			{"bearerAuth": {}},
		},
		Middlewares: huma.Middlewares{
			HumaRequireAuth(s.authSvc, s.parseLimiter),
		},
	}, func(_ context.Context, in *markdownBodyInput) (*formatOutput, error) {
		formatted, err := clause.FormatIDs([]byte(in.Body.Markdown))
		if err != nil {
			return nil, MapError(err)
		}
		formattedStr := string(formatted)
		out := &formatOutput{}
		out.Body.FormattedMarkdown = formattedStr
		out.Body.Changed = formattedStr != in.Body.Markdown
		return out, nil
	})
}
