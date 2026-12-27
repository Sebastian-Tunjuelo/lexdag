package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/google/uuid"
)

// RemoteBackend implementa Backend comunicándose con lexdagd vía apiclient (PAT Bearer, sin cookies).
type RemoteBackend struct {
	client *apiclient.Client
	orgID  string
}

// NewRemoteBackend construye un RemoteBackend acotado a una organización concreta.
func NewRemoteBackend(client *apiclient.Client, orgID string) *RemoteBackend {
	return &RemoteBackend{
		client: client,
		orgID:  strings.TrimSpace(orgID),
	}
}

func (b *RemoteBackend) ensureConfigured() error {
	if b == nil || b.client == nil {
		return newToolError("INTERNAL_ERROR", "cliente remoto no configurado", nil)
	}
	if b.orgID == "" {
		return newToolError("AUTH_NOT_CONFIGURED", "organización no configurada para el servidor MCP", nil)
	}
	return nil
}

// ListRepos lista los repositorios activos de la organización autenticada.
func (b *RemoteBackend) ListRepos(ctx context.Context) ([]RepoInfo, error) {
	if err := b.ensureConfigured(); err != nil {
		return nil, err
	}
	repos, err := b.client.ListRepos(ctx, b.orgID, false)
	if err != nil {
		return nil, mapServiceError(err)
	}
	out := make([]RepoInfo, 0, len(repos))
	for _, r := range repos {
		out = append(out, RepoInfo{
			ID:             r.ID,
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
func (b *RemoteBackend) ResolveRepoID(ctx context.Context, repoRef string) (string, error) {
	if err := b.ensureConfigured(); err != nil {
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
	repos, err := b.client.ListRepos(ctx, b.orgID, false)
	if err != nil {
		return "", mapServiceError(err)
	}
	for _, r := range repos {
		if r.Slug == ref {
			return r.ID, nil
		}
	}
	return "", newToolError("RESOURCE_NOT_FOUND", fmt.Sprintf("repositorio %q no encontrado en la organización", ref), nil)
}

// GetBranchTree obtiene el tree manifest liviano del HEAD de la rama.
func (b *RemoteBackend) GetBranchTree(ctx context.Context, repoID, branch string) (TreeManifest, error) {
	if err := b.ensureConfigured(); err != nil {
		return TreeManifest{}, err
	}
	m, err := b.client.GetBranchTree(ctx, b.orgID, repoID, branch)
	if err != nil {
		return TreeManifest{}, mapServiceError(err)
	}
	docs := make([]TreeDocumentMeta, 0, len(m.Documents))
	for _, d := range m.Documents {
		docs = append(docs, TreeDocumentMeta{
			DocKey:       d.DocKey,
			Title:        d.Title,
			DocType:      d.DocType,
			DocTreeHash:  d.DocTreeHash,
			PreambleHash: d.PreambleHash,
		})
	}
	return TreeManifest{
		RepoID:         m.RepoID,
		Branch:         m.Branch,
		IsProtected:    m.IsProtected,
		HeadCommitHash: m.HeadCommitHash,
		RepoTreeHash:   m.RepoTreeHash,
		RulesHash:      m.RulesHash,
		HasRules:       m.HasRules,
		Documents:      docs,
	}, nil
}

// GetBranchDocument lee un documento canónico completo desde HEAD de la rama.
func (b *RemoteBackend) GetBranchDocument(ctx context.Context, repoID, branch, docKey string) (DocumentSnapshot, error) {
	if err := b.ensureConfigured(); err != nil {
		return DocumentSnapshot{}, err
	}
	d, err := b.client.GetBranchDocument(ctx, b.orgID, repoID, branch, docKey)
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

// GetBranchRules lee .lexdag/rules.yaml vigente en HEAD de la rama.
func (b *RemoteBackend) GetBranchRules(ctx context.Context, repoID, branch string) (RulesSnapshot, error) {
	if err := b.ensureConfigured(); err != nil {
		return RulesSnapshot{}, err
	}
	r, err := b.client.GetBranchRules(ctx, b.orgID, repoID, branch)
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
func (b *RemoteBackend) GetDocumentBlame(ctx context.Context, repoID, branch, docKey, clauseID string, limit int) (BlameReport, error) {
	if err := b.ensureConfigured(); err != nil {
		return BlameReport{}, err
	}
	rep, err := b.client.GetDocumentBlame(ctx, b.orgID, repoID, branch, docKey, clauseID, limit)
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
			AuthorID:          e.AuthorID,
			AuthoredAtRFC3339: e.AuthoredAtRFC3339,
			ServerReceivedAt:  e.ServerReceivedAt,
			Message:           e.Message,
			SignerType:        e.SignerType,
			SignerKeyID:       e.SignerKeyID,
		})
	}
	return BlameReport{
		RepoID:         rep.RepoID,
		Branch:         rep.Branch,
		HeadCommitHash: rep.HeadCommitHash,
		DocKey:         rep.DocKey,
		Mode:           rep.Mode,
		ClauseID:       rep.ClauseID,
		Entries:        entries,
	}, nil
}

// SearchClauses ejecuta una búsqueda RAG sobre una rama remota.
func (b *RemoteBackend) SearchClauses(ctx context.Context, repoID string, in SearchInput) (SearchOutput, error) {
	if err := b.ensureConfigured(); err != nil {
		return SearchOutput{}, err
	}
	resp, err := b.client.Search(ctx, b.orgID, repoID, apiclient.SearchRequest{
		Query:  in.Query,
		Branch: in.Branch,
		Mode:   in.Mode,
		Limit:  in.Limit,
	})
	if err != nil {
		return SearchOutput{}, mapServiceError(err)
	}
	hits := make([]SearchHit, 0, len(resp.Results))
	for _, h := range resp.Results {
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
		RepoID:     resp.RepoID,
		Branch:     resp.Branch,
		CommitHash: resp.CommitHash,
		Mode:       resp.Mode,
		Model:      resp.Model,
		Total:      resp.Total,
		Results:    hits,
	}, nil
}

// CreateBranch crea una rama de trabajo no protegida.
func (b *RemoteBackend) CreateBranch(ctx context.Context, repoID, name, fromBranch string) (BranchInfo, error) {
	if err := b.ensureConfigured(); err != nil {
		return BranchInfo{}, err
	}
	br, err := b.client.CreateBranch(ctx, b.orgID, repoID, apiclient.CreateBranchRequest{
		Name:       name,
		FromBranch: fromBranch,
	})
	if err != nil {
		return BranchInfo{}, mapServiceError(err)
	}
	return BranchInfo{
		RepoID:         br.RepoID,
		Name:           br.Name,
		HeadCommitHash: br.HeadCommitHash,
		IsProtected:    br.IsProtected,
	}, nil
}

// CreateCommit confirma cambios firmados por el servidor sobre una rama no protegida.
func (b *RemoteBackend) CreateCommit(ctx context.Context, repoID, branch string, in CommitInput) (CommitResult, error) {
	if err := b.ensureConfigured(); err != nil {
		return CommitResult{}, err
	}
	docs := make([]apiclient.CommitDocumentInput, 0, len(in.Documents))
	for _, d := range in.Documents {
		docs = append(docs, apiclient.CommitDocumentInput{Markdown: d.Markdown})
	}
	res, err := b.client.CreateCommit(ctx, b.orgID, repoID, branch, apiclient.CreateCommitRequest{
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
	resDocs := make([]TreeDocumentMeta, 0, len(res.Documents))
	for _, d := range res.Documents {
		resDocs = append(resDocs, TreeDocumentMeta{
			DocKey:       d.DocKey,
			Title:        d.Title,
			DocType:      d.DocType,
			DocTreeHash:  d.DocTreeHash,
			PreambleHash: d.PreambleHash,
		})
	}
	return CommitResult{
		CommitHash:   res.CommitHash,
		RepoTreeHash: res.RepoTreeHash,
		SignerType:   res.SignerType,
		SignerKeyID:  res.SignerKeyID,
		Documents:    resDocs,
	}, nil
}

// OpenPR abre una Propuesta de Cambio (PR) hacia main.
func (b *RemoteBackend) OpenPR(ctx context.Context, repoID string, in OpenPRInput) (PRDetail, error) {
	if err := b.ensureConfigured(); err != nil {
		return PRDetail{}, err
	}
	detail, err := b.client.CreatePR(ctx, b.orgID, repoID, apiclient.CreatePRRequest{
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
	} else if gates, gErr := b.client.GetPRGates(ctx, b.orgID, repoID, detail.ID); gErr == nil && len(gates.Gate1.RequiredTargetKeys) > 0 {
		reqTargets = gates.Gate1.RequiredTargetKeys
	}
	return PRDetail{
		PRInfo: PRInfo{
			ID:             detail.ID,
			RepoID:         detail.RepoID,
			PRNumber:       detail.PRNumber,
			Title:          detail.Title,
			Description:    detail.Description,
			SourceBranch:   detail.SourceBranch,
			TargetBranch:   detail.TargetBranch,
			Status:         detail.Status,
			BaseCommitHash: detail.BaseCommitHash,
			HeadCommitHash: detail.HeadCommitHash,
		},
		Checks:                  mapAPIChecks(detail.Checks),
		RequiredCitationTargets: reqTargets,
	}, nil
}

// GetPRStatus consolida estado, diff estructural, checks, citas y evaluación de las 4 Compuertas de Fusión.
func (b *RemoteBackend) GetPRStatus(ctx context.Context, repoID, prID string) (PRStatusBundle, error) {
	if err := b.ensureConfigured(); err != nil {
		return PRStatusBundle{}, err
	}
	detail, err := b.client.GetPR(ctx, b.orgID, repoID, prID)
	if err != nil {
		return PRStatusBundle{}, mapServiceError(err)
	}
	diff, err := b.client.GetPRDiff(ctx, b.orgID, repoID, prID)
	if err != nil {
		return PRStatusBundle{}, mapServiceError(err)
	}

	var gates apiclient.MergeGatesReport
	if detail.Gates != nil {
		gates = *detail.Gates
	} else {
		gates, err = b.client.GetPRGates(ctx, b.orgID, repoID, prID)
		if err != nil {
			return PRStatusBundle{}, mapServiceError(err)
		}
	}

	conflicts := make([]DiffConflictInfo, 0, len(diff.Conflicts))
	for _, c := range diff.Conflicts {
		conflicts = append(conflicts, DiffConflictInfo{
			DocKey: c.DocKey,
			Kind:   c.Kind,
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
			ID:             c.ID,
			PRID:           c.PRID,
			TargetKey:      c.TargetKey,
			EvidenceID:     c.EvidenceID,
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
			ID:             detail.ID,
			RepoID:         detail.RepoID,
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
		Checks:    mapAPIChecks(detail.Checks),
		Citations: citations,
		Gates: MergeGatesInfo{
			EligibleToMerge:    gates.ReadyToMerge,
			RequiredTargetKeys: gates.Gate1.RequiredTargetKeys,
			CoveredTargetKeys:  gates.Gate1.CoveredTargetKeys,
			MissingTargetKeys:  gates.Gate1.MissingTargetKeys,
			Gates: []GateStatusInfo{
				{Gate: "citations", Passed: gates.Gate1.Passed, Detail: fmt.Sprintf("%d/%d objetivos citados", len(gates.Gate1.CoveredTargetKeys), len(gates.Gate1.RequiredTargetKeys))},
				{Gate: "approvals", Passed: gates.Gate2.Passed, Detail: fmt.Sprintf("%d aprobador(es) válido(s)", len(gates.Gate2.ValidApprovers))},
				{Gate: "merge_conflicts", Passed: gates.Gate3.Passed, Detail: fmt.Sprintf("%d conflicto(s)", gates.Gate3.ConflictCount)},
				{Gate: "checks", Passed: gates.Gate4.Passed, Detail: fmt.Sprintf("%d/%d checks aprobados, %d crítico(s)", len(gates.Gate4.PassedChecks), len(gates.Gate4.RequiredChecks), gates.Gate4.TotalCriticalHits)},
			},
			FailedGates: failed,
		},
	}, nil
}

// CreateClauseRefEvidence registra una evidencia clause_ref en el servidor remoto.
func (b *RemoteBackend) CreateClauseRefEvidence(ctx context.Context, repoID string, in ClauseRefEvidenceInput) (EvidenceInfo, error) {
	if err := b.ensureConfigured(); err != nil {
		return EvidenceInfo{}, err
	}
	ev, err := b.client.CreateClauseRefEvidence(ctx, b.orgID, repoID, apiclient.CreateClauseRefRequest{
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
		ID:            ev.ID,
		Kind:          ev.Kind,
		Title:         ev.Title,
		ContentSHA256: ev.ContentSHA256,
	}, nil
}

// AddPRCitation vincula una cita verificable a un PR abierto.
func (b *RemoteBackend) AddPRCitation(ctx context.Context, repoID, prID string, in AddCitationInput) (CitationInfo, error) {
	if err := b.ensureConfigured(); err != nil {
		return CitationInfo{}, err
	}
	c, err := b.client.AddPRCitation(ctx, b.orgID, repoID, prID, apiclient.AddCitationRequest{
		TargetKey:  in.TargetKey,
		EvidenceID: in.EvidenceID,
		Note:       in.Note,
	})
	if err != nil {
		return CitationInfo{}, mapServiceError(err)
	}
	return CitationInfo{
		ID:             c.ID,
		PRID:           c.PRID,
		TargetKey:      c.TargetKey,
		EvidenceID:     c.EvidenceID,
		EvidenceKind:   c.EvidenceKind,
		EvidenceTitle:  c.EvidenceTitle,
		EvidenceSHA256: c.EvidenceSHA256,
		Note:           c.Note,
	}, nil
}

func mapAPIChecks(in []apiclient.CheckSummary) []CheckInfo {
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
