package mcpserver

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultBranchName   = "main"
	maxQueryRunes       = 500
	maxSearchLimit      = 20
	defaultSearchLimit  = 10
	maxBlameLimit       = 50
	defaultBlameLimit   = 10
	maxCommitDocs       = 50
	maxCommitMsgRunes   = 500
	maxPRTitleRunes     = 200
	maxPRDescRunes      = 4000
	maxCitationNoteRune = 500
)

var (
	repoSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	docKeyRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	hex64Re    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func boolPtr(b bool) *bool { return &b }

func resolveRepoArg(ctx context.Context, backend Backend, argRepo, defaultRepo string) (string, error) {
	ref := strings.TrimSpace(argRepo)
	if ref == "" {
		ref = strings.TrimSpace(defaultRepo)
	}
	if ref == "" {
		return "", newToolError("INVALID_ARGUMENTS", "debe indicar el parámetro repo (UUID o slug del repositorio)", nil)
	}
	return backend.ResolveRepoID(ctx, ref)
}

func normalizeBranch(branch string) string {
	b := strings.TrimSpace(branch)
	if b == "" {
		return defaultBranchName
	}
	return b
}

func isValidBranchSegment(branch string) bool {
	if branch == "" || branch == "." || branch == ".." {
		return false
	}
	return !strings.ContainsAny(branch, `/\`)
}

// --- 1. search_clauses ---

type searchClausesInput struct {
	Repo   string `json:"repo,omitempty" jsonschema:"UUID o slug del repositorio (opcional si el perfil stdio define repositorio por defecto)."`
	Query  string `json:"query" jsonschema:"Consulta de búsqueda léxica o semántica (1 a 500 caracteres)."`
	Branch string `json:"branch,omitempty" jsonschema:"Rama objetivo (por defecto main)."`
	Mode   string `json:"mode,omitempty" jsonschema:"Modo de búsqueda: hybrid (por defecto), fts o vector."`
	Limit  int    `json:"limit,omitempty" jsonschema:"Número máximo de resultados (1 a 20; por defecto 10)."`
}

type searchClauseItem struct {
	DocKey     string  `json:"doc_key"`
	ClauseID   string  `json:"clause_id"`
	ClauseHash string  `json:"clause_hash"`
	Heading    string  `json:"heading"`
	Snippet    string  `json:"snippet"`
	Score      float64 `json:"score"`
	FTSRank    *int    `json:"fts_rank,omitempty"`
	VectorRank *int    `json:"vector_rank,omitempty"`
}

type searchClausesOutput struct {
	RepoID              string             `json:"repo_id"`
	Branch              string             `json:"branch"`
	CommitHash          string             `json:"commit_hash"`
	Mode                string             `json:"mode"`
	Total               int                `json:"total"`
	UntrustedDataNotice string             `json:"untrusted_data_notice"`
	Results             []searchClauseItem `json:"results"`
}

// --- 2. get_clause ---

type getClauseInput struct {
	Repo         string `json:"repo,omitempty" jsonschema:"UUID o slug del repositorio."`
	DocKey       string `json:"doc_key" jsonschema:"Clave del documento canónico."`
	Branch       string `json:"branch,omitempty" jsonschema:"Rama objetivo (por defecto main)."`
	ClauseID     string `json:"clause_id,omitempty" jsonschema:"Identificador de cláusula (vacío para resumen del documento, 'preambulo' para el preámbulo)."`
	IncludeBlame bool   `json:"include_blame,omitempty" jsonschema:"Incluir historial de atribución blame si es true."`
	BlameLimit   int    `json:"blame_limit,omitempty" jsonschema:"Límite de entradas blame (1 a 50; por defecto 10)."`
}

type clauseDetailOutput struct {
	ID         string   `json:"id"`
	Level      int      `json:"level"`
	ParentID   string   `json:"parent_id,omitempty"`
	Position   int      `json:"position"`
	Heading    string   `json:"heading"`
	Body       string   `json:"body"`
	ClauseHash string   `json:"clause_hash"`
	Links      []string `json:"links"`
}

type clauseOutlineItem struct {
	ID         string `json:"id"`
	Level      int    `json:"level"`
	ParentID   string `json:"parent_id,omitempty"`
	Position   int    `json:"position"`
	Heading    string `json:"heading"`
	ClauseHash string `json:"clause_hash"`
}

type getClauseOutput struct {
	RepoID              string                  `json:"repo_id"`
	Branch              string                  `json:"branch"`
	CommitHash          string                  `json:"commit_hash"`
	DocKey              string                  `json:"doc_key"`
	Title               string                  `json:"title"`
	DocType             string                  `json:"doc_type"`
	Terms               map[string]TermSnapshot `json:"terms"`
	UntrustedDataNotice string                  `json:"untrusted_data_notice"`
	Clause              *clauseDetailOutput     `json:"clause,omitempty"`
	Preamble            string                  `json:"preamble,omitempty"`
	ClausesOutline      []clauseOutlineItem     `json:"clauses_outline,omitempty"`
	Blame               []BlameEntry            `json:"blame,omitempty"`
}

// --- 3. get_pr_status ---

type getPRStatusInput struct {
	Repo string `json:"repo,omitempty" jsonschema:"UUID o slug del repositorio."`
	PRID string `json:"pr_id" jsonschema:"UUID de la Propuesta de Cambio (PR)."`
}

type getPRStatusOutput struct {
	PR                  PRInfo          `json:"pr"`
	DiffSummary         DiffSummaryInfo `json:"diff_summary"`
	Checks              []CheckInfo     `json:"checks"`
	Citations           []CitationInfo  `json:"citations"`
	Gates               MergeGatesInfo  `json:"gates"`
	UntrustedDataNotice string          `json:"untrusted_data_notice"`
	HITLNotice          string          `json:"hitl_notice"`
}

// --- 4. create_draft_commit ---

type createDraftCommitInput struct {
	Repo               string                `json:"repo,omitempty" jsonschema:"UUID o slug del repositorio."`
	Branch             string                `json:"branch" jsonschema:"Rama destino de trabajo (prohibido main)."`
	CreateBranch       bool                  `json:"create_branch,omitempty" jsonschema:"Si es true, crea la rama desde from_branch antes de confirmar."`
	FromBranch         string                `json:"from_branch,omitempty" jsonschema:"Rama base cuando create_branch es true (por defecto main)."`
	ExpectedParentHash string                `json:"expected_parent_hash,omitempty" jsonschema:"Hash SHA-256 esperado de HEAD para CAS (obligatorio si create_branch es false)."`
	Message            string                `json:"message" jsonschema:"Mensaje de la confirmación (1 a 500 caracteres, sin PII)."`
	Documents          []CommitDocumentInput `json:"documents,omitempty" jsonschema:"Documentos Markdown canónicos a crear o actualizar (máx. 50)."`
	DeletedDocKeys     []string              `json:"deleted_doc_keys,omitempty" jsonschema:"Claves de documentos a eliminar."`
	RulesYAML          *string               `json:"rules_yaml,omitempty" jsonschema:"Contenido de .lexdag/rules.yaml actualizado."`
	DeleteRules        bool                  `json:"delete_rules,omitempty" jsonschema:"Eliminar .lexdag/rules.yaml en esta confirmación."`
}

type createDraftCommitOutput struct {
	RepoID        string             `json:"repo_id"`
	Branch        string             `json:"branch"`
	BranchCreated bool               `json:"branch_created"`
	CommitHash    string             `json:"commit_hash"`
	RepoTreeHash  string             `json:"repo_tree_hash"`
	SignerType    string             `json:"signer_type"`
	SignerKeyID   string             `json:"signer_key_id"`
	Documents     []TreeDocumentMeta `json:"documents"`
	HITLNotice    string             `json:"hitl_notice"`
}

// --- 5. open_pull_request ---

type openPRToolInput struct {
	Repo         string `json:"repo,omitempty" jsonschema:"UUID o slug del repositorio."`
	SourceBranch string `json:"source_branch" jsonschema:"Rama de trabajo origen (prohibido main)."`
	Title        string `json:"title" jsonschema:"Título del PR (1 a 200 caracteres)."`
	Description  string `json:"description,omitempty" jsonschema:"Descripción opcional del PR (máx. 4000 caracteres)."`
}

type openPRToolOutput struct {
	PRID                    string      `json:"pr_id"`
	PRNumber                int32       `json:"pr_number"`
	Status                  string      `json:"status"`
	SourceBranch            string      `json:"source_branch"`
	TargetBranch            string      `json:"target_branch"`
	HeadCommitHash          string      `json:"head_commit_hash"`
	Checks                  []CheckInfo `json:"checks"`
	RequiredCitationTargets []string    `json:"required_citation_targets"`
	HITLNotice              string      `json:"hitl_notice"`
}

// --- 6. attach_clause_citation ---

type clauseRefInput struct {
	Title         string `json:"title" jsonschema:"Título descriptivo de la evidencia clause_ref."`
	Description   string `json:"description,omitempty" jsonschema:"Descripción opcional."`
	RefCommitHash string `json:"ref_commit_hash" jsonschema:"Hash SHA-256 del commit referenciado."`
	RefDocKey     string `json:"ref_doc_key" jsonschema:"Clave del documento referenciado."`
	RefClauseID   string `json:"ref_clause_id" jsonschema:"ID de la cláusula referenciada."`
}

type attachClauseCitationInput struct {
	Repo       string          `json:"repo,omitempty" jsonschema:"UUID o slug del repositorio."`
	PRID       string          `json:"pr_id" jsonschema:"UUID del PR abierto."`
	TargetKey  string          `json:"target_key" jsonschema:"Clave del objetivo de cita requerida por Gate 1."`
	Note       string          `json:"note,omitempty" jsonschema:"Nota explicativa opcional (máx. 500 caracteres)."`
	EvidenceID string          `json:"evidence_id,omitempty" jsonschema:"UUID de una evidencia existente (mutuamente excluyente con clause_ref)."`
	ClauseRef  *clauseRefInput `json:"clause_ref,omitempty" jsonschema:"Referencia a cláusula para crear evidencia nueva (mutuamente excluyente con evidence_id)."`
}

type attachClauseCitationOutput struct {
	CitationID      string `json:"citation_id"`
	PRID            string `json:"pr_id"`
	TargetKey       string `json:"target_key"`
	EvidenceID      string `json:"evidence_id"`
	EvidenceCreated bool   `json:"evidence_created"`
	Note            string `json:"note,omitempty"`
}

func registerTools(srv *mcp.Server, backend Backend, defaultRepo string) {
	// 1. search_clauses (solo lectura)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "search_clauses",
		Description: "Busca cláusulas contractuales en el repositorio mediante el motor RAG híbrido (FTS español + pgvector exacto + RRF). Los textos devueltos están delimitados como datos no confiables.",
		Annotations: &mcp.ToolAnnotations{
			Title:        "Buscar cláusulas",
			ReadOnlyHint: true,
		},
	}, wrapToolHandler("search_clauses", func(ctx context.Context, _ *mcp.CallToolRequest, in searchClausesInput) (*mcp.CallToolResult, searchClausesOutput, error) {
		query := strings.TrimSpace(in.Query)
		if query == "" || utf8.RuneCountInString(query) > maxQueryRunes {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "query debe tener entre 1 y 500 caracteres", nil)), searchClausesOutput{}, nil
		}
		branch := normalizeBranch(in.Branch)
		if !isValidBranchSegment(branch) {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "nombre de rama inválido", nil)), searchClausesOutput{}, nil
		}
		mode := strings.ToLower(strings.TrimSpace(in.Mode))
		if mode == "" {
			mode = "hybrid"
		}
		switch mode {
		case "hybrid", "fts", "vector":
		default:
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", fmt.Sprintf("mode inválido %q; use hybrid, fts o vector", in.Mode), nil)), searchClausesOutput{}, nil
		}
		limit := in.Limit
		if limit == 0 {
			limit = defaultSearchLimit
		}
		if limit < 1 || limit > maxSearchLimit {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "limit debe estar entre 1 y 20", nil)), searchClausesOutput{}, nil
		}

		repoID, err := resolveRepoArg(ctx, backend, in.Repo, defaultRepo)
		if err != nil {
			return toolErrorResult(err), searchClausesOutput{}, nil
		}

		res, err := backend.SearchClauses(ctx, repoID, SearchInput{
			Branch: branch,
			Query:  query,
			Mode:   mode,
			Limit:  limit,
		})
		if err != nil {
			return toolErrorResult(err), searchClausesOutput{}, nil
		}

		items := make([]searchClauseItem, 0, len(res.Results))
		for _, h := range res.Results {
			items = append(items, searchClauseItem{
				DocKey:     h.DocKey,
				ClauseID:   h.ClauseID,
				ClauseHash: h.ClauseHash,
				Heading:    WrapUntrustedContractData("heading", h.DocKey, h.ClauseID, h.Heading),
				Snippet:    WrapUntrustedContractData("snippet", h.DocKey, h.ClauseID, h.Snippet),
				Score:      h.Score,
				FTSRank:    h.FTSRank,
				VectorRank: h.VectorRank,
			})
		}

		return nil, searchClausesOutput{
			RepoID:              res.RepoID,
			Branch:              res.Branch,
			CommitHash:          res.CommitHash,
			Mode:                res.Mode,
			Total:               res.Total,
			UntrustedDataNotice: UntrustedDataNotice,
			Results:             items,
		}, nil
	}))

	// 2. get_clause (solo lectura)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_clause",
		Description: "Lee una cláusula específica, el preámbulo o el esquema de cláusulas de un documento canónico en HEAD de la rama, con atribución blame opcional. Todo texto contractual se delimita como dato no confiable.",
		Annotations: &mcp.ToolAnnotations{
			Title:        "Leer cláusula o documento",
			ReadOnlyHint: true,
		},
	}, wrapToolHandler("get_clause", func(ctx context.Context, _ *mcp.CallToolRequest, in getClauseInput) (*mcp.CallToolResult, getClauseOutput, error) {
		docKey := strings.TrimSpace(in.DocKey)
		if !docKeyRe.MatchString(docKey) {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "doc_key inválido", nil)), getClauseOutput{}, nil
		}
		branch := normalizeBranch(in.Branch)
		if !isValidBranchSegment(branch) {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "nombre de rama inválido", nil)), getClauseOutput{}, nil
		}
		clauseID := strings.TrimSpace(in.ClauseID)
		blameLimit := in.BlameLimit
		if in.IncludeBlame {
			if blameLimit == 0 {
				blameLimit = defaultBlameLimit
			}
			if blameLimit < 1 || blameLimit > maxBlameLimit {
				return toolErrorResult(newToolError("INVALID_ARGUMENTS", "blame_limit debe estar entre 1 y 50", nil)), getClauseOutput{}, nil
			}
		}

		repoID, err := resolveRepoArg(ctx, backend, in.Repo, defaultRepo)
		if err != nil {
			return toolErrorResult(err), getClauseOutput{}, nil
		}

		doc, err := backend.GetBranchDocument(ctx, repoID, branch, docKey)
		if err != nil {
			return toolErrorResult(err), getClauseOutput{}, nil
		}

		out := getClauseOutput{
			RepoID:              repoID,
			Branch:              branch,
			CommitHash:          doc.CommitHash,
			DocKey:              doc.DocKey,
			Title:               WrapUntrustedContractData("title", doc.DocKey, "", doc.Title),
			DocType:             doc.DocType,
			Terms:               doc.Terms,
			UntrustedDataNotice: UntrustedDataNotice,
		}

		switch clauseID {
		case "":
			outline := make([]clauseOutlineItem, 0, len(doc.Clauses))
			for _, c := range doc.Clauses {
				outline = append(outline, clauseOutlineItem{
					ID:         c.ID,
					Level:      c.Level,
					ParentID:   c.ParentID,
					Position:   c.Position,
					Heading:    WrapUntrustedContractData("heading", doc.DocKey, c.ID, c.RawHeading),
					ClauseHash: c.ClauseHash,
				})
			}
			out.ClausesOutline = outline
		case "preambulo":
			out.Preamble = WrapUntrustedContractData("preamble", doc.DocKey, "preambulo", extractPreambleBody(doc.RawMarkdown))
		default:
			var found *ClauseSnapshot
			for i := range doc.Clauses {
				if doc.Clauses[i].ID == clauseID {
					found = &doc.Clauses[i]
					break
				}
			}
			if found == nil {
				return toolErrorResult(newToolError("RESOURCE_NOT_FOUND", fmt.Sprintf("cláusula %q no encontrada en %q", clauseID, docKey), nil)), getClauseOutput{}, nil
			}
			out.Clause = &clauseDetailOutput{
				ID:         found.ID,
				Level:      found.Level,
				ParentID:   found.ParentID,
				Position:   found.Position,
				Heading:    WrapUntrustedContractData("heading", doc.DocKey, found.ID, found.RawHeading),
				Body:       WrapUntrustedContractData("body", doc.DocKey, found.ID, found.NormalizedBody),
				ClauseHash: found.ClauseHash,
				Links:      found.Links,
			}
		}

		if in.IncludeBlame {
			blame, blameErr := backend.GetDocumentBlame(ctx, repoID, branch, docKey, clauseID, blameLimit)
			if blameErr != nil {
				return toolErrorResult(blameErr), getClauseOutput{}, nil
			}
			entries := make([]BlameEntry, 0, len(blame.Entries))
			for _, e := range blame.Entries {
				e.RawHeading = WrapUntrustedContractData("heading", doc.DocKey, e.ClauseID, e.RawHeading)
				if e.Message != "" {
					e.Message = WrapUntrustedContractData("commit_message", doc.DocKey, e.ClauseID, e.Message)
				}
				entries = append(entries, e)
			}
			out.Blame = entries
		}

		return nil, out, nil
	}))

	// 3. get_pr_status (solo lectura)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_pr_status",
		Description: "Consulta el estado consolidado de una Propuesta de Cambio (PR): diff estructural, checks, citas vigentes y evaluación en solo lectura de las 4 Compuertas de Fusión.",
		Annotations: &mcp.ToolAnnotations{
			Title:        "Consultar estado de PR",
			ReadOnlyHint: true,
		},
	}, wrapToolHandler("get_pr_status", func(ctx context.Context, _ *mcp.CallToolRequest, in getPRStatusInput) (*mcp.CallToolResult, getPRStatusOutput, error) {
		prID := strings.TrimSpace(in.PRID)
		if prID == "" {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "pr_id es obligatorio", nil)), getPRStatusOutput{}, nil
		}
		repoID, err := resolveRepoArg(ctx, backend, in.Repo, defaultRepo)
		if err != nil {
			return toolErrorResult(err), getPRStatusOutput{}, nil
		}
		bundle, err := backend.GetPRStatus(ctx, repoID, prID)
		if err != nil {
			return toolErrorResult(err), getPRStatusOutput{}, nil
		}

		prInfo := bundle.PR
		prInfo.Title = WrapUntrustedContractData("pr_title", prInfo.ID, "", prInfo.Title)
		if prInfo.Description != "" {
			prInfo.Description = WrapUntrustedContractData("pr_description", prInfo.ID, "", prInfo.Description)
		}
		wrappedCitations := make([]CitationInfo, 0, len(bundle.Citations))
		for _, c := range bundle.Citations {
			cc := c
			if cc.EvidenceTitle != "" {
				cc.EvidenceTitle = WrapUntrustedContractData("evidence_title", cc.EvidenceID, cc.TargetKey, cc.EvidenceTitle)
			}
			if cc.Note != "" {
				cc.Note = WrapUntrustedContractData("citation_note", cc.PRID, cc.TargetKey, cc.Note)
			}
			wrappedCitations = append(wrappedCitations, cc)
		}
		wrappedChecks := wrapCheckFindings(bundle.Checks)
		return nil, getPRStatusOutput{
			PR:                  prInfo,
			DiffSummary:         bundle.DiffSummary,
			Checks:              wrappedChecks,
			Citations:           wrappedCitations,
			Gates:               bundle.Gates,
			UntrustedDataNotice: UntrustedDataNotice,
			HITLNotice:          HITLNotice,
		}, nil
	}))

	// 4. create_draft_commit (autoría en rama no protegida)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "create_draft_commit",
		Description: "Crea una confirmación de borrador firmada por el servidor en una rama de trabajo no protegida (prohibido main). Opcionalmente crea la rama desde from_branch.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Crear confirmación de borrador",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
		},
	}, wrapToolHandler("create_draft_commit", func(ctx context.Context, _ *mcp.CallToolRequest, in createDraftCommitInput) (*mcp.CallToolResult, createDraftCommitOutput, error) {
		branch := strings.TrimSpace(in.Branch)
		if !isValidBranchSegment(branch) {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "nombre de rama inválido", nil)), createDraftCommitOutput{}, nil
		}
		if branch == defaultBranchName {
			return toolErrorResult(newToolError("PROTECTED_BRANCH_WRITE_FORBIDDEN", "no está permitido escribir directamente sobre la rama protegida main", nil)), createDraftCommitOutput{}, nil
		}
		msg := strings.TrimSpace(in.Message)
		if msg == "" || utf8.RuneCountInString(msg) > maxCommitMsgRunes {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "message debe tener entre 1 y 500 caracteres", nil)), createDraftCommitOutput{}, nil
		}
		if len(in.Documents) > maxCommitDocs {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "máximo 50 documentos por confirmación", nil)), createDraftCommitOutput{}, nil
		}
		if !in.CreateBranch && !hex64Re.MatchString(strings.ToLower(strings.TrimSpace(in.ExpectedParentHash))) {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "expected_parent_hash (64 hex) es obligatorio cuando create_branch es false", nil)), createDraftCommitOutput{}, nil
		}

		repoID, err := resolveRepoArg(ctx, backend, in.Repo, defaultRepo)
		if err != nil {
			return toolErrorResult(err), createDraftCommitOutput{}, nil
		}

		expectedParent := strings.ToLower(strings.TrimSpace(in.ExpectedParentHash))
		branchCreated := false
		if in.CreateBranch {
			fromBranch := normalizeBranch(in.FromBranch)
			if !isValidBranchSegment(fromBranch) {
				return toolErrorResult(newToolError("INVALID_ARGUMENTS", "from_branch inválido", nil)), createDraftCommitOutput{}, nil
			}
			br, brErr := backend.CreateBranch(ctx, repoID, branch, fromBranch)
			if brErr != nil {
				return toolErrorResult(brErr), createDraftCommitOutput{}, nil
			}
			expectedParent = br.HeadCommitHash
			branchCreated = true
		}

		res, err := backend.CreateCommit(ctx, repoID, branch, CommitInput{
			ExpectedParentHash: expectedParent,
			Message:            msg,
			Documents:          in.Documents,
			DeletedDocKeys:     in.DeletedDocKeys,
			RulesYAML:          in.RulesYAML,
			DeleteRules:        in.DeleteRules,
		})
		if err != nil {
			return toolErrorResult(err), createDraftCommitOutput{}, nil
		}

		return nil, createDraftCommitOutput{
			RepoID:        repoID,
			Branch:        branch,
			BranchCreated: branchCreated,
			CommitHash:    res.CommitHash,
			RepoTreeHash:  res.RepoTreeHash,
			SignerType:    res.SignerType,
			SignerKeyID:   res.SignerKeyID,
			Documents:     res.Documents,
			HITLNotice:    HITLNotice,
		}, nil
	}))

	// 5. open_pull_request (borrador hacia main)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "open_pull_request",
		Description: "Abre una Propuesta de Cambio (PR) desde una rama de trabajo hacia main disparando verificaciones determinísticas y análisis RAG en segundo plano. No aprueba ni fusiona.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Abrir Propuesta de Cambio",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
		},
	}, wrapToolHandler("open_pull_request", func(ctx context.Context, _ *mcp.CallToolRequest, in openPRToolInput) (*mcp.CallToolResult, openPRToolOutput, error) {
		sourceBranch := strings.TrimSpace(in.SourceBranch)
		if !isValidBranchSegment(sourceBranch) {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "source_branch inválido", nil)), openPRToolOutput{}, nil
		}
		if sourceBranch == defaultBranchName {
			return toolErrorResult(newToolError("PROTECTED_BRANCH_WRITE_FORBIDDEN", "source_branch no puede ser main", nil)), openPRToolOutput{}, nil
		}
		title := strings.TrimSpace(in.Title)
		if title == "" || utf8.RuneCountInString(title) > maxPRTitleRunes {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "title debe tener entre 1 y 200 caracteres", nil)), openPRToolOutput{}, nil
		}
		if utf8.RuneCountInString(in.Description) > maxPRDescRunes {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "description no puede exceder 4000 caracteres", nil)), openPRToolOutput{}, nil
		}

		repoID, err := resolveRepoArg(ctx, backend, in.Repo, defaultRepo)
		if err != nil {
			return toolErrorResult(err), openPRToolOutput{}, nil
		}
		detail, err := backend.OpenPR(ctx, repoID, OpenPRInput{
			SourceBranch: sourceBranch,
			Title:        title,
			Description:  strings.TrimSpace(in.Description),
		})
		if err != nil {
			return toolErrorResult(err), openPRToolOutput{}, nil
		}

		return nil, openPRToolOutput{
			PRID:                    detail.ID,
			PRNumber:                detail.PRNumber,
			Status:                  detail.Status,
			SourceBranch:            detail.SourceBranch,
			TargetBranch:            detail.TargetBranch,
			HeadCommitHash:          detail.HeadCommitHash,
			Checks:                  wrapCheckFindings(detail.Checks),
			RequiredCitationTargets: detail.RequiredCitationTargets,
			HITLNotice:              HITLNotice,
		}, nil
	}))

	// 6. attach_clause_citation (evidencia existente o clause_ref -> cita Gate 1)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "attach_clause_citation",
		Description: "Vincula una cita verificable a un objetivo de Gate 1 en un PR abierto, usando un evidence_id existente o creando una nueva evidencia clause_ref.",
		Annotations: &mcp.ToolAnnotations{
			Title:           "Adjuntar cita verificable a PR",
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
		},
	}, wrapToolHandler("attach_clause_citation", func(ctx context.Context, _ *mcp.CallToolRequest, in attachClauseCitationInput) (*mcp.CallToolResult, attachClauseCitationOutput, error) {
		prID := strings.TrimSpace(in.PRID)
		targetKey := strings.TrimSpace(in.TargetKey)
		if prID == "" || targetKey == "" {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "pr_id y target_key son obligatorios", nil)), attachClauseCitationOutput{}, nil
		}
		if utf8.RuneCountInString(in.Note) > maxCitationNoteRune {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "note no puede exceder 500 caracteres", nil)), attachClauseCitationOutput{}, nil
		}

		hasEvidenceID := strings.TrimSpace(in.EvidenceID) != ""
		hasClauseRef := in.ClauseRef != nil
		if hasEvidenceID == hasClauseRef {
			return toolErrorResult(newToolError("INVALID_ARGUMENTS", "debe indicar exactamente uno de evidence_id o clause_ref", nil)), attachClauseCitationOutput{}, nil
		}

		repoID, err := resolveRepoArg(ctx, backend, in.Repo, defaultRepo)
		if err != nil {
			return toolErrorResult(err), attachClauseCitationOutput{}, nil
		}

		evidenceID := strings.TrimSpace(in.EvidenceID)
		evidenceCreated := false
		if hasClauseRef {
			ev, evErr := backend.CreateClauseRefEvidence(ctx, repoID, ClauseRefEvidenceInput{
				Title:         strings.TrimSpace(in.ClauseRef.Title),
				Description:   strings.TrimSpace(in.ClauseRef.Description),
				RefCommitHash: strings.TrimSpace(in.ClauseRef.RefCommitHash),
				RefDocKey:     strings.TrimSpace(in.ClauseRef.RefDocKey),
				RefClauseID:   strings.TrimSpace(in.ClauseRef.RefClauseID),
			})
			if evErr != nil {
				return toolErrorResult(evErr), attachClauseCitationOutput{}, nil
			}
			evidenceID = ev.ID
			evidenceCreated = true
		}

		cit, err := backend.AddPRCitation(ctx, repoID, prID, AddCitationInput{
			TargetKey:  targetKey,
			EvidenceID: evidenceID,
			Note:       strings.TrimSpace(in.Note),
		})
		if err != nil {
			return toolErrorResult(err), attachClauseCitationOutput{}, nil
		}

		return nil, attachClauseCitationOutput{
			CitationID:      cit.ID,
			PRID:            cit.PRID,
			TargetKey:       cit.TargetKey,
			EvidenceID:      cit.EvidenceID,
			EvidenceCreated: evidenceCreated,
			Note:            cit.Note,
		}, nil
	}))
}

func wrapCheckFindings(checks []CheckInfo) []CheckInfo {
	out := make([]CheckInfo, 0, len(checks))
	for _, c := range checks {
		copied := c
		if copied.Summary != "" {
			copied.Summary = WrapUntrustedContractData("check_summary", c.CheckType, "", copied.Summary)
		}
		if len(c.Findings) > 0 {
			findings := make([]CheckFindingInfo, 0, len(c.Findings))
			for _, f := range c.Findings {
				fc := f
				if fc.SourceExcerpt != "" {
					fc.SourceExcerpt = WrapUntrustedContractData("excerpt", fc.DocKey, fc.ClauseID, fc.SourceExcerpt)
				}
				if fc.RelatedExcerpt != "" {
					fc.RelatedExcerpt = WrapUntrustedContractData("excerpt", fc.RelatedDocKey, fc.RelatedClauseID, fc.RelatedExcerpt)
				}
				if c.CheckType == "rag_contradictions" && fc.Message != "" {
					fc.Message = WrapUntrustedContractData("finding_message", fc.DocKey, fc.ClauseID, fc.Message)
				}
				findings = append(findings, fc)
			}
			copied.Findings = findings
		}
		out = append(out, copied)
	}
	return out
}

func extractPreambleBody(rawMarkdown string) string {
	text := strings.ReplaceAll(rawMarkdown, "\r\n", "\n")
	if strings.HasPrefix(text, "---\n") {
		if idx := strings.Index(text[4:], "\n---"); idx >= 0 {
			rest := text[4+idx+4:]
			if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
				text = rest[nl+1:]
			} else {
				text = ""
			}
		}
	}
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "#") {
			break
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
