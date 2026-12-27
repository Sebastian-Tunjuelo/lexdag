package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/google/uuid"
)

// DirectBackend implementa Backend en proceso para el transporte /mcp de lexdagd.
// Cada operación recupera auth.Principal del contexto, aplica rol_vivo ∩ scopes vía
// authSvc.ResolveOrgAccess y delega en los servicios existentes bajo FORCE RLS.
type DirectBackend struct {
	authSvc     *auth.Service
	repoSvc     *repo.Service
	evidenceSvc *evidence.Service
	prSvc       *pr.Service
	searchSvc   *rag.SearchService
}

// NewDirectBackend construye un DirectBackend conectado a los servicios de dominio en proceso.
func NewDirectBackend(
	authSvc *auth.Service,
	repoSvc *repo.Service,
	evidenceSvc *evidence.Service,
	prSvc *pr.Service,
	searchSvc *rag.SearchService,
) *DirectBackend {
	return &DirectBackend{
		authSvc:     authSvc,
		repoSvc:     repoSvc,
		evidenceSvc: evidenceSvc,
		prSvc:       prSvc,
		searchSvc:   searchSvc,
	}
}

func (b *DirectBackend) resolveOrgCtx(ctx context.Context, required governance.Scope) (auth.OrgContext, error) {
	if b == nil || b.authSvc == nil {
		return auth.OrgContext{}, newToolError("INTERNAL_ERROR", "servicio de autenticación no configurado", nil)
	}
	p, ok := PrincipalFromContext(ctx)
	if !ok || p.TokenOrgID == nil {
		return auth.OrgContext{}, newToolError("UNAUTHORIZED", "autenticación de agente requerida", nil)
	}
	orgCtx, err := b.authSvc.ResolveOrgAccess(ctx, p, *p.TokenOrgID, required, false)
	if err != nil {
		return auth.OrgContext{}, mapServiceError(err)
	}
	return orgCtx, nil
}

func parseUUIDArg(raw, label string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return uuid.Nil, newToolError("INVALID_ARGUMENTS", fmt.Sprintf("%s inválido: se esperaba UUID", label), err)
	}
	return id, nil
}

// ListRepos lista los repositorios activos de la organización autenticada.
func (b *DirectBackend) ListRepos(ctx context.Context) ([]RepoInfo, error) {
	if b.repoSvc == nil {
		return nil, newToolError("INTERNAL_ERROR", "servicio de repositorios no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoRead)
	if err != nil {
		return nil, err
	}
	repos, err := b.repoSvc.ListRepositories(ctx, orgCtx, false)
	if err != nil {
		return nil, mapServiceError(err)
	}
	out := make([]RepoInfo, 0, len(repos))
	for _, r := range repos {
		out = append(out, RepoInfo{
			ID:             r.ID.String(),
			Slug:           r.Slug,
			Name:           r.Name,
			Description:    r.Description,
			DefaultBranch:  r.DefaultBranch,
			HeadCommitHash: r.HeadCommitHash,
		})
	}
	return out, nil
}

// ResolveRepoID resuelve un UUID o slug dentro de la organización autenticada.
func (b *DirectBackend) ResolveRepoID(ctx context.Context, repoRef string) (string, error) {
	if b.repoSvc == nil {
		return "", newToolError("INTERNAL_ERROR", "servicio de repositorios no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoRead)
	if err != nil {
		return "", err
	}
	ref := strings.TrimSpace(repoRef)
	if ref == "" {
		return "", newToolError("INVALID_ARGUMENTS", "debe indicar un repositorio (UUID o slug)", nil)
	}
	if parsed, err := uuid.Parse(ref); err == nil {
		return parsed.String(), nil
	}
	if !repoSlugRe.MatchString(ref) {
		return "", newToolError("INVALID_ARGUMENTS", fmt.Sprintf("identificador de repositorio inválido %q (use UUID o slug)", ref), nil)
	}
	repos, err := b.repoSvc.ListRepositories(ctx, orgCtx, false)
	if err != nil {
		return "", mapServiceError(err)
	}
	for _, r := range repos {
		if r.Slug == ref {
			return r.ID.String(), nil
		}
	}
	return "", newToolError("RESOURCE_NOT_FOUND", fmt.Sprintf("repositorio %q no encontrado en la organización", ref), nil)
}

// GetBranchTree obtiene el tree manifest del HEAD de una rama.
func (b *DirectBackend) GetBranchTree(ctx context.Context, repoID, branch string) (TreeManifest, error) {
	if b.repoSvc == nil {
		return TreeManifest{}, newToolError("INTERNAL_ERROR", "servicio de repositorios no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoRead)
	if err != nil {
		return TreeManifest{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return TreeManifest{}, err
	}
	m, err := b.repoSvc.GetBranchTree(ctx, orgCtx, rid, branch)
	if err != nil {
		return TreeManifest{}, mapServiceError(err)
	}
	return TreeManifest{
		RepoID:         m.RepoID.String(),
		Branch:         m.Branch,
		IsProtected:    m.IsProtected,
		HeadCommitHash: m.HeadCommitHash,
		RepoTreeHash:   m.RepoTreeHash,
		RulesHash:      m.RulesHash,
		HasRules:       m.HasRules,
		Documents:      mapRepoTreeDocs(m.Documents),
	}, nil
}

// GetBranchDocument lee un documento canónico completo en HEAD de una rama.
func (b *DirectBackend) GetBranchDocument(ctx context.Context, repoID, branch, docKey string) (DocumentSnapshot, error) {
	if b.repoSvc == nil {
		return DocumentSnapshot{}, newToolError("INTERNAL_ERROR", "servicio de repositorios no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoRead)
	if err != nil {
		return DocumentSnapshot{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return DocumentSnapshot{}, err
	}
	d, err := b.repoSvc.GetBranchDocument(ctx, orgCtx, rid, branch, docKey)
	if err != nil {
		return DocumentSnapshot{}, mapServiceError(err)
	}
	terms := make(map[string]TermSnapshot, len(d.Terms))
	for k, t := range d.Terms {
		terms[k] = TermSnapshot{
			Dimension:      t.Dimension,
			Currency:       t.Currency,
			CanonicalUnit:  t.CanonicalUnit,
			CanonicalValue: t.CanonicalValue,
		}
	}
	clauses := make([]ClauseSnapshot, 0, len(d.Clauses))
	for _, c := range d.Clauses {
		clauses = append(clauses, ClauseSnapshot{
			ID:                c.ID,
			Level:             c.Level,
			ParentID:          c.ParentID,
			Position:          c.Position,
			RawHeading:        c.RawHeading,
			NormalizedHeading: c.NormalizedHeading,
			NormalizedBody:    c.NormalizedBody,
			ClauseHash:        c.ClauseHash,
			Links:             c.Links,
		})
	}
	return DocumentSnapshot{
		CommitHash:   d.CommitHash,
		DocKey:       d.DocKey,
		Title:        d.Title,
		DocType:      d.DocType,
		DocTreeHash:  d.DocTreeHash,
		PreambleHash: d.PreambleHash,
		RawMarkdown:  d.RawMarkdown,
		Terms:        terms,
		Clauses:      clauses,
	}, nil
}

// GetBranchRules lee .lexdag/rules.yaml vigente en HEAD de una rama.
func (b *DirectBackend) GetBranchRules(ctx context.Context, repoID, branch string) (RulesSnapshot, error) {
	if b.repoSvc == nil {
		return RulesSnapshot{}, newToolError("INTERNAL_ERROR", "servicio de repositorios no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoRead)
	if err != nil {
		return RulesSnapshot{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return RulesSnapshot{}, err
	}
	r, err := b.repoSvc.GetBranchRules(ctx, orgCtx, rid, branch)
	if err != nil {
		return RulesSnapshot{}, mapServiceError(err)
	}
	return RulesSnapshot{
		CommitHash: r.CommitHash,
		RulesYAML:  r.RulesYAML,
		RulesHash:  r.RulesHash,
	}, nil
}

// GetDocumentBlame consulta la atribución o historial de una cláusula o documento.
func (b *DirectBackend) GetDocumentBlame(ctx context.Context, repoID, branch, docKey, clauseID string, limit int) (BlameReport, error) {
	if b.repoSvc == nil {
		return BlameReport{}, newToolError("INTERNAL_ERROR", "servicio de repositorios no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoRead)
	if err != nil {
		return BlameReport{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return BlameReport{}, err
	}
	rep, err := b.repoSvc.GetDocumentBlame(ctx, orgCtx, rid, branch, docKey, repo.BlameFilter{
		ClauseID: clauseID,
		Limit:    limit,
	})
	if err != nil {
		return BlameReport{}, mapServiceError(err)
	}
	entries := make([]BlameEntry, 0, len(rep.Entries))
	for _, e := range rep.Entries {
		entries = append(entries, BlameEntry{
			ClauseID:          e.ClauseID,
			RawHeading:        e.RawHeading,
			Level:             e.Level,
			ParentID:          e.ParentID,
			Position:          e.Position,
			ClauseHash:        e.ClauseHash,
			Event:             e.Event,
			CommitHash:        e.CommitHash,
			AuthorID:          e.AuthorID.String(),
			AuthoredAtRFC3339: e.AuthoredAtRFC3339,
			ServerReceivedAt:  e.ServerReceivedAt,
			Message:           e.Message,
			SignerType:        e.SignerType,
			SignerKeyID:       e.SignerKeyID,
		})
	}
	return BlameReport{
		RepoID:         rep.RepoID.String(),
		Branch:         rep.Branch,
		HeadCommitHash: rep.HeadCommitHash,
		DocKey:         rep.DocKey,
		Mode:           rep.Mode,
		ClauseID:       rep.ClauseID,
		Entries:        entries,
	}, nil
}

// SearchClauses ejecuta búsqueda RAG híbrida, fts o vector sobre el HEAD de una rama.
func (b *DirectBackend) SearchClauses(ctx context.Context, repoID string, in SearchInput) (SearchOutput, error) {
	if b.searchSvc == nil {
		return SearchOutput{}, newToolError("SERVICE_UNAVAILABLE", "el servicio de búsqueda RAG no está habilitado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoRead)
	if err != nil {
		return SearchOutput{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return SearchOutput{}, err
	}
	res, err := b.searchSvc.Search(ctx, orgCtx, rid, rag.SearchInput{
		Branch: in.Branch,
		Query:  in.Query,
		Mode:   in.Mode,
		Limit:  in.Limit,
	})
	if err != nil {
		return SearchOutput{}, mapServiceError(err)
	}
	hits := make([]SearchHit, 0, len(res.Results))
	for _, h := range res.Results {
		hits = append(hits, SearchHit{
			DocKey:     h.DocKey,
			ClauseID:   h.ClauseID,
			ClauseHash: h.ClauseHash,
			Heading:    h.Heading,
			Snippet:    h.Snippet,
			Score:      h.Score,
			FTSRank:    h.FTSRank,
			VectorRank: h.VectorRank,
		})
	}
	return SearchOutput{
		RepoID:     res.RepoID.String(),
		Branch:     res.Branch,
		CommitHash: res.CommitHash,
		Mode:       res.Mode,
		Model:      res.Model,
		Total:      res.Total,
		Results:    hits,
	}, nil
}

// CreateBranch crea una rama de trabajo no protegida.
func (b *DirectBackend) CreateBranch(ctx context.Context, repoID, name, fromBranch string) (BranchInfo, error) {
	if b.repoSvc == nil {
		return BranchInfo{}, newToolError("INTERNAL_ERROR", "servicio de repositorios no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoWrite)
	if err != nil {
		return BranchInfo{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return BranchInfo{}, err
	}
	br, err := b.repoSvc.CreateBranch(ctx, orgCtx, rid, repo.CreateBranchInput{
		Name:       name,
		FromBranch: fromBranch,
	})
	if err != nil {
		return BranchInfo{}, mapServiceError(err)
	}
	return BranchInfo{
		RepoID:         br.RepoID.String(),
		Name:           br.Name,
		HeadCommitHash: br.HeadCommitHash,
		IsProtected:    br.IsProtected,
	}, nil
}

// CreateCommit confirma cambios firmados por el servidor sobre una rama no protegida.
func (b *DirectBackend) CreateCommit(ctx context.Context, repoID, branch string, in CommitInput) (CommitResult, error) {
	if b.repoSvc == nil {
		return CommitResult{}, newToolError("INTERNAL_ERROR", "servicio de repositorios no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoWrite)
	if err != nil {
		return CommitResult{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return CommitResult{}, err
	}
	docs := make([]repo.CommitDocumentInput, 0, len(in.Documents))
	for _, d := range in.Documents {
		docs = append(docs, repo.CommitDocumentInput{Markdown: d.Markdown})
	}
	res, err := b.repoSvc.CreateCommit(ctx, orgCtx, rid, branch, repo.CreateCommitInput{
		ExpectedParentHash: in.ExpectedParentHash,
		Message:            in.Message,
		Documents:          docs,
		DeletedDocKeys:     in.DeletedDocKeys,
		RulesYAML:          in.RulesYAML,
		DeleteRules:        in.DeleteRules,
	})
	if err != nil {
		return CommitResult{}, mapServiceError(err)
	}
	return CommitResult{
		CommitHash:   res.CommitHash,
		RepoTreeHash: res.RepoTreeHash,
		SignerType:   res.SignerType,
		SignerKeyID:  res.SignerKeyID,
		Documents:    mapRepoTreeDocs(res.Documents),
	}, nil
}

// OpenPR abre una Propuesta de Cambio (PR) hacia main.
func (b *DirectBackend) OpenPR(ctx context.Context, repoID string, in OpenPRInput) (PRDetail, error) {
	if b.prSvc == nil {
		return PRDetail{}, newToolError("INTERNAL_ERROR", "servicio de PRs no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopePRDraft)
	if err != nil {
		return PRDetail{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return PRDetail{}, err
	}
	detail, err := b.prSvc.Create(ctx, orgCtx, rid, pr.CreatePRInput{
		SourceBranch: in.SourceBranch,
		Title:        in.Title,
		Description:  in.Description,
	})
	if err != nil {
		return PRDetail{}, mapServiceError(err)
	}
	reqTargets := []string{}
	if detail.Gates != nil && len(detail.Gates.Gate1.RequiredTargetKeys) > 0 {
		reqTargets = detail.Gates.Gate1.RequiredTargetKeys
	} else if gates, gErr := b.prSvc.EvaluateGates(ctx, orgCtx, rid, detail.ID); gErr == nil && len(gates.Gate1.RequiredTargetKeys) > 0 {
		reqTargets = gates.Gate1.RequiredTargetKeys
	}
	return PRDetail{
		PRInfo: PRInfo{
			ID:             detail.ID.String(),
			RepoID:         detail.RepoID.String(),
			PRNumber:       detail.PRNumber,
			Title:          detail.Title,
			Description:    detail.Description,
			SourceBranch:   detail.SourceBranch,
			TargetBranch:   detail.TargetBranch,
			Status:         detail.Status,
			BaseCommitHash: detail.BaseCommitHash,
			HeadCommitHash: detail.HeadCommitHash,
		},
		Checks:                  mapPRChecks(detail.Checks),
		RequiredCitationTargets: reqTargets,
	}, nil
}

// GetPRStatus consolida estado, diff estructural, checks, citas y evaluación de las 4 Compuertas de Fusión.
func (b *DirectBackend) GetPRStatus(ctx context.Context, repoID, prID string) (PRStatusBundle, error) {
	if b.prSvc == nil {
		return PRStatusBundle{}, newToolError("INTERNAL_ERROR", "servicio de PRs no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeRepoRead)
	if err != nil {
		return PRStatusBundle{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return PRStatusBundle{}, err
	}
	pid, err := parseUUIDArg(prID, "pr_id")
	if err != nil {
		return PRStatusBundle{}, err
	}
	detail, err := b.prSvc.Get(ctx, orgCtx, rid, pid)
	if err != nil {
		return PRStatusBundle{}, mapServiceError(err)
	}
	diff, err := b.prSvc.GetDiff(ctx, orgCtx, rid, pid)
	if err != nil {
		return PRStatusBundle{}, mapServiceError(err)
	}
	var gates pr.MergeGatesReport
	if detail.Gates != nil {
		gates = *detail.Gates
	} else {
		gates, err = b.prSvc.EvaluateGates(ctx, orgCtx, rid, pid)
		if err != nil {
			return PRStatusBundle{}, mapServiceError(err)
		}
	}

	conflicts := make([]DiffConflictInfo, 0, len(diff.Conflicts))
	for _, c := range diff.Conflicts {
		conflicts = append(conflicts, DiffConflictInfo{
			DocKey: c.DocKey,
			Kind:   string(c.Kind),
			Target: c.Target,
		})
	}
	modKeys := make([]string, 0, len(diff.ModifiedDocs))
	for _, m := range diff.ModifiedDocs {
		modKeys = append(modKeys, m.DocKey)
	}

	citations := make([]CitationInfo, 0, len(detail.Citations))
	for _, c := range detail.Citations {
		citations = append(citations, CitationInfo{
			ID:             c.ID.String(),
			PRID:           c.PRID.String(),
			TargetKey:      c.TargetKey,
			EvidenceID:     c.EvidenceID.String(),
			EvidenceKind:   c.EvidenceKind,
			EvidenceTitle:  c.EvidenceTitle,
			EvidenceSHA256: c.EvidenceSHA256,
			Note:           c.Note,
		})
	}

	failed := make([]GateFailureInfo, 0, len(gates.FailedGates))
	for _, fg := range gates.FailedGates {
		failed = append(failed, GateFailureInfo{
			Gate:   fg.Gate,
			Code:   fg.Code,
			Detail: fg.Detail,
		})
	}

	return PRStatusBundle{
		PR: PRInfo{
			ID:             detail.ID.String(),
			RepoID:         detail.RepoID.String(),
			PRNumber:       detail.PRNumber,
			Title:          detail.Title,
			Description:    detail.Description,
			SourceBranch:   detail.SourceBranch,
			TargetBranch:   detail.TargetBranch,
			Status:         detail.Status,
			BaseCommitHash: detail.BaseCommitHash,
			HeadCommitHash: detail.HeadCommitHash,
		},
		DiffSummary: DiffSummaryInfo{
			ComparisonBase:          diff.ComparisonBase,
			LCACommitHash:           diff.LCACommitHash,
			SourceHeadHash:          diff.SourceHeadHash,
			TargetHeadHash:          diff.TargetHeadHash,
			HasConflicts:            diff.HasConflicts,
			Conflicts:               conflicts,
			AddedDocs:               diff.AddedDocs,
			RemovedDocs:             diff.RemovedDocs,
			ModifiedDocKeys:         modKeys,
			RulesChanged:            diff.RulesChanged,
			SubstantiveChangesCount: len(diff.SubstantiveChanges),
		},
		Checks:    mapPRChecks(detail.Checks),
		Citations: citations,
		Gates: MergeGatesInfo{
			EligibleToMerge:    gates.ReadyToMerge,
			RequiredTargetKeys: gates.Gate1.RequiredTargetKeys,
			CoveredTargetKeys:  gates.Gate1.CoveredTargetKeys,
			MissingTargetKeys:  gates.Gate1.MissingTargetKeys,
			Gates: []GateStatusInfo{
				{Gate: governance.GateCitations, Passed: gates.Gate1.Passed, Detail: fmt.Sprintf("%d/%d objetivos citados", len(gates.Gate1.CoveredTargetKeys), len(gates.Gate1.RequiredTargetKeys))},
				{Gate: governance.GateApprovals, Passed: gates.Gate2.Passed, Detail: fmt.Sprintf("%d aprobador(es) válido(s)", len(gates.Gate2.ValidApprovers))},
				{Gate: governance.GateMergeConflicts, Passed: gates.Gate3.Passed, Detail: fmt.Sprintf("%d conflicto(s)", gates.Gate3.ConflictCount)},
				{Gate: governance.GateChecks, Passed: gates.Gate4.Passed, Detail: fmt.Sprintf("%d/%d checks aprobados, %d crítico(s)", len(gates.Gate4.PassedChecks), len(gates.Gate4.RequiredChecks), gates.Gate4.TotalCriticalHits)},
			},
			FailedGates: failed,
		},
	}, nil
}

// CreateClauseRefEvidence valida tanto evidence:write como pr:draft antes de mutar
// para evitar evidencias huérfanas cuando attach_clause_citation no tiene ambos scopes (RF-3.3).
func (b *DirectBackend) CreateClauseRefEvidence(ctx context.Context, repoID string, in ClauseRefEvidenceInput) (EvidenceInfo, error) {
	if b.evidenceSvc == nil {
		return EvidenceInfo{}, newToolError("INTERNAL_ERROR", "servicio de evidencias no configurado", nil)
	}
	if _, err := b.resolveOrgCtx(ctx, governance.ScopePRDraft); err != nil {
		return EvidenceInfo{}, err
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopeEvidenceWrite)
	if err != nil {
		return EvidenceInfo{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return EvidenceInfo{}, err
	}
	ev, err := b.evidenceSvc.CreateClauseRef(ctx, orgCtx, rid, evidence.CreateClauseRefInput{
		Title:         in.Title,
		Description:   in.Description,
		RefCommitHash: in.RefCommitHash,
		RefDocKey:     in.RefDocKey,
		RefClauseID:   in.RefClauseID,
	})
	if err != nil {
		return EvidenceInfo{}, mapServiceError(err)
	}
	return EvidenceInfo{
		ID:            ev.ID.String(),
		Kind:          ev.Kind,
		Title:         ev.Title,
		ContentSHA256: ev.ContentSHA256,
	}, nil
}

// AddPRCitation vincula una cita verificable a un PR abierto.
func (b *DirectBackend) AddPRCitation(ctx context.Context, repoID, prID string, in AddCitationInput) (CitationInfo, error) {
	if b.prSvc == nil {
		return CitationInfo{}, newToolError("INTERNAL_ERROR", "servicio de PRs no configurado", nil)
	}
	orgCtx, err := b.resolveOrgCtx(ctx, governance.ScopePRDraft)
	if err != nil {
		return CitationInfo{}, err
	}
	rid, err := parseUUIDArg(repoID, "repo_id")
	if err != nil {
		return CitationInfo{}, err
	}
	pid, err := parseUUIDArg(prID, "pr_id")
	if err != nil {
		return CitationInfo{}, err
	}
	eid, err := parseUUIDArg(in.EvidenceID, "evidence_id")
	if err != nil {
		return CitationInfo{}, err
	}
	c, err := b.prSvc.AddCitation(ctx, orgCtx, rid, pid, pr.AddCitationInput{
		TargetKey:  in.TargetKey,
		EvidenceID: eid,
		Note:       in.Note,
	})
	if err != nil {
		return CitationInfo{}, mapServiceError(err)
	}
	return CitationInfo{
		ID:             c.ID.String(),
		PRID:           c.PRID.String(),
		TargetKey:      c.TargetKey,
		EvidenceID:     c.EvidenceID.String(),
		EvidenceKind:   c.EvidenceKind,
		EvidenceTitle:  c.EvidenceTitle,
		EvidenceSHA256: c.EvidenceSHA256,
		Note:           c.Note,
	}, nil
}

func mapRepoTreeDocs(in []repo.TreeDocumentMeta) []TreeDocumentMeta {
	out := make([]TreeDocumentMeta, 0, len(in))
	for _, d := range in {
		out = append(out, TreeDocumentMeta{
			DocKey:       d.DocKey,
			Title:        d.Title,
			DocType:      d.DocType,
			DocTreeHash:  d.DocTreeHash,
			PreambleHash: d.PreambleHash,
		})
	}
	return out
}

func mapPRChecks(in []pr.CheckSummary) []CheckInfo {
	out := make([]CheckInfo, 0, len(in))
	for _, c := range in {
		findings := make([]CheckFindingInfo, 0, len(c.Findings))
		for _, f := range c.Findings {
			findings = append(findings, CheckFindingInfo{
				Code:            f.Code,
				Severity:        f.Severity,
				DocKey:          f.DocKey,
				ClauseID:        f.ClauseID,
				TargetID:        f.TargetID,
				RuleID:          f.RuleID,
				RelatedDocKey:   f.RelatedDocKey,
				RelatedClauseID: f.RelatedClauseID,
				SourceExcerpt:   f.SourceExcerpt,
				RelatedExcerpt:  f.RelatedExcerpt,
				Message:         f.Message,
			})
		}
		out = append(out, CheckInfo{
			CheckType:     c.CheckType,
			Status:        c.Status,
			CriticalCount: c.CriticalCount,
			WarningCount:  c.WarningCount,
			Summary:       c.Summary,
			Findings:      findings,
		})
	}
	return out
}
