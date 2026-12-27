package mcpserver

import "time"

// RepoInfo describe un repositorio activo de la organización autenticada.
type RepoInfo struct {
	ID             string `json:"id"`
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	DefaultBranch  string `json:"default_branch"`
	HeadCommitHash string `json:"head_commit_hash"`
}

// TreeDocumentMeta resume un documento dentro del tree manifest de HEAD.
type TreeDocumentMeta struct {
	DocKey       string `json:"doc_key"`
	Title        string `json:"title"`
	DocType      string `json:"doc_type"`
	DocTreeHash  string `json:"doc_tree_hash"`
	PreambleHash string `json:"preamble_hash"`
}

// TreeManifest representa el estado del árbol en HEAD de una rama.
type TreeManifest struct {
	RepoID         string             `json:"repo_id"`
	Branch         string             `json:"branch"`
	IsProtected    bool               `json:"is_protected"`
	HeadCommitHash string             `json:"head_commit_hash"`
	RepoTreeHash   string             `json:"repo_tree_hash"`
	RulesHash      string             `json:"rules_hash"`
	HasRules       bool               `json:"has_rules"`
	Documents      []TreeDocumentMeta `json:"documents"`
}

// TermSnapshot representa un término canónico normalizado.
type TermSnapshot struct {
	Dimension      string `json:"dimension"`
	Currency       string `json:"currency,omitempty"`
	CanonicalUnit  string `json:"canonical_unit"`
	CanonicalValue string `json:"canonical_value"`
}

// ClauseSnapshot representa una cláusula normalizada con su hash.
type ClauseSnapshot struct {
	ID                string   `json:"id"`
	Level             int      `json:"level"`
	ParentID          string   `json:"parent_id,omitempty"`
	Position          int      `json:"position"`
	RawHeading        string   `json:"raw_heading"`
	NormalizedHeading string   `json:"normalized_heading"`
	NormalizedBody    string   `json:"normalized_body"`
	ClauseHash        string   `json:"clause_hash"`
	Links             []string `json:"links"`
}

// DocumentSnapshot representa un documento canónico completo en HEAD.
type DocumentSnapshot struct {
	CommitHash   string                  `json:"commit_hash"`
	DocKey       string                  `json:"doc_key"`
	Title        string                  `json:"title"`
	DocType      string                  `json:"doc_type"`
	DocTreeHash  string                  `json:"doc_tree_hash"`
	PreambleHash string                  `json:"preamble_hash"`
	RawMarkdown  string                  `json:"raw_markdown"`
	Terms        map[string]TermSnapshot `json:"terms"`
	Clauses      []ClauseSnapshot        `json:"clauses"`
}

// RulesSnapshot expone .lexdag/rules.yaml vigente en HEAD.
type RulesSnapshot struct {
	CommitHash string `json:"commit_hash"`
	RulesYAML  string `json:"rules_yaml"`
	RulesHash  string `json:"rules_hash"`
}

// BlameEntry representa una entrada de atribución o historial de cláusula/preámbulo.
type BlameEntry struct {
	ClauseID          string    `json:"clause_id"`
	RawHeading        string    `json:"raw_heading,omitempty"`
	Level             int       `json:"level,omitempty"`
	ParentID          string    `json:"parent_id,omitempty"`
	Position          int       `json:"position,omitempty"`
	ClauseHash        string    `json:"clause_hash"`
	Event             string    `json:"event"`
	CommitHash        string    `json:"commit_hash"`
	AuthorID          string    `json:"author_id"`
	AuthoredAtRFC3339 string    `json:"authored_at_rfc3339"`
	ServerReceivedAt  time.Time `json:"server_received_at"`
	Message           string    `json:"message"`
	SignerType        string    `json:"signer_type"`
	SignerKeyID       string    `json:"signer_key_id"`
}

// BlameReport agrupa el reporte de blame de un documento o cláusula.
type BlameReport struct {
	RepoID         string       `json:"repo_id"`
	Branch         string       `json:"branch"`
	HeadCommitHash string       `json:"head_commit_hash"`
	DocKey         string       `json:"doc_key"`
	Mode           string       `json:"mode"`
	ClauseID       string       `json:"clause_id,omitempty"`
	Entries        []BlameEntry `json:"entries"`
}

// SearchInput parametriza una consulta RAG sobre una rama.
type SearchInput struct {
	Branch string
	Query  string
	Mode   string
	Limit  int
}

// SearchHit representa una cláusula coincidente devuelta por el motor RAG.
type SearchHit struct {
	DocKey     string  `json:"doc_key"`
	ClauseID   string  `json:"clause_id"`
	ClauseHash string  `json:"clause_hash"`
	Heading    string  `json:"heading"`
	Snippet    string  `json:"snippet"`
	Score      float64 `json:"score"`
	FTSRank    *int    `json:"fts_rank,omitempty"`
	VectorRank *int    `json:"vector_rank,omitempty"`
}

// SearchOutput agrupa los resultados de una búsqueda RAG.
type SearchOutput struct {
	RepoID     string      `json:"repo_id"`
	Branch     string      `json:"branch"`
	CommitHash string      `json:"commit_hash"`
	Mode       string      `json:"mode"`
	Model      string      `json:"model,omitempty"`
	Total      int         `json:"total"`
	Results    []SearchHit `json:"results"`
}

// BranchInfo describe una rama del repositorio.
type BranchInfo struct {
	RepoID         string `json:"repo_id"`
	Name           string `json:"name"`
	HeadCommitHash string `json:"head_commit_hash"`
	IsProtected    bool   `json:"is_protected"`
}

// CommitDocumentInput contiene un documento Markdown canónico a confirmar.
type CommitDocumentInput struct {
	Markdown string `json:"markdown"`
}

// CommitInput agrupa la entrada para crear una confirmación en rama no protegida.
type CommitInput struct {
	ExpectedParentHash string
	Message            string
	Documents          []CommitDocumentInput
	DeletedDocKeys     []string
	RulesYAML          *string
	DeleteRules        bool
}

// CommitResult expone el resultado resumido de una confirmación firmada por el servidor.
type CommitResult struct {
	CommitHash   string             `json:"commit_hash"`
	RepoTreeHash string             `json:"repo_tree_hash"`
	SignerType   string             `json:"signer_type"`
	SignerKeyID  string             `json:"signer_key_id"`
	Documents    []TreeDocumentMeta `json:"documents"`
}

// OpenPRInput parametriza la apertura de una Propuesta de Cambio (PR).
type OpenPRInput struct {
	SourceBranch string
	Title        string
	Description  string
}

// CheckFindingInfo describe un hallazgo de verificación sobre un PR.
type CheckFindingInfo struct {
	Code            string `json:"code"`
	Severity        string `json:"severity"`
	DocKey          string `json:"doc_key,omitempty"`
	ClauseID        string `json:"clause_id,omitempty"`
	TargetID        string `json:"target_id,omitempty"`
	RuleID          string `json:"rule_id,omitempty"`
	RelatedDocKey   string `json:"related_doc_key,omitempty"`
	RelatedClauseID string `json:"related_clause_id,omitempty"`
	SourceExcerpt   string `json:"source_excerpt,omitempty"`
	RelatedExcerpt  string `json:"related_excerpt,omitempty"`
	Message         string `json:"message"`
}

// CheckInfo describe el estado de una verificación individual de PR.
type CheckInfo struct {
	CheckType     string             `json:"check_type"`
	Status        string             `json:"status"`
	CriticalCount int                `json:"critical_count"`
	WarningCount  int                `json:"warning_count"`
	Summary       string             `json:"summary"`
	Findings      []CheckFindingInfo `json:"findings"`
}

// CitationInfo describe una cita verificable asociada a un PR.
type CitationInfo struct {
	ID             string `json:"id"`
	PRID           string `json:"pr_id"`
	TargetKey      string `json:"target_key"`
	EvidenceID     string `json:"evidence_id"`
	EvidenceKind   string `json:"evidence_kind,omitempty"`
	EvidenceTitle  string `json:"evidence_title,omitempty"`
	EvidenceSHA256 string `json:"evidence_sha256,omitempty"`
	Note           string `json:"note,omitempty"`
}

// GateFailureInfo resume un bloqueo de una compuerta de fusión.
type GateFailureInfo struct {
	Gate   string `json:"gate"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// GateStatusInfo resume la evaluación individual de una de las 4 Compuertas de Fusión.
type GateStatusInfo struct {
	Gate   string `json:"gate"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail,omitempty"`
}

// MergeGatesInfo agrupa la evaluación completa de las 4 Compuertas de Fusión.
type MergeGatesInfo struct {
	EligibleToMerge       bool              `json:"eligible_to_merge"`
	RequiredTargetKeys    []string          `json:"required_target_keys"`
	CoveredTargetKeys     []string          `json:"covered_target_keys"`
	MissingTargetKeys     []string          `json:"missing_target_keys"`
	Gates                 []GateStatusInfo  `json:"gates"`
	FailedGates           []GateFailureInfo `json:"failed_gates"`
}

// PRInfo resume los metadatos principales de una Propuesta de Cambio.
type PRInfo struct {
	ID             string `json:"id"`
	RepoID         string `json:"repo_id"`
	PRNumber       int32  `json:"pr_number"`
	Title          string `json:"title"`
	Description    string `json:"description,omitempty"`
	SourceBranch   string `json:"source_branch"`
	TargetBranch   string `json:"target_branch"`
	Status         string `json:"status"`
	BaseCommitHash string `json:"base_commit_hash"`
	HeadCommitHash string `json:"head_commit_hash"`
}

// PRDetail es la respuesta al abrir un PR.
type PRDetail struct {
	PRInfo
	Checks                  []CheckInfo `json:"checks"`
	RequiredCitationTargets []string    `json:"required_citation_targets"`
}

// DiffConflictInfo representa un conflicto potencial de 3-way merge.
type DiffConflictInfo struct {
	DocKey string `json:"doc_key,omitempty"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// DiffSummaryInfo resume el diff estructural de un PR.
type DiffSummaryInfo struct {
	ComparisonBase          string             `json:"comparison_base"`
	LCACommitHash           string             `json:"lca_commit_hash"`
	SourceHeadHash          string             `json:"source_head_hash"`
	TargetHeadHash          string             `json:"target_head_hash"`
	HasConflicts            bool               `json:"has_conflicts"`
	Conflicts               []DiffConflictInfo `json:"conflicts"`
	AddedDocs               []string           `json:"added_docs"`
	RemovedDocs             []string           `json:"removed_docs"`
	ModifiedDocKeys         []string           `json:"modified_doc_keys"`
	RulesChanged            bool               `json:"rules_changed"`
	SubstantiveChangesCount int                `json:"substantive_changes_count"`
}

// PRStatusBundle consolida estado, diff, checks, citas y compuertas de un PR.
type PRStatusBundle struct {
	PR          PRInfo          `json:"pr"`
	DiffSummary DiffSummaryInfo `json:"diff_summary"`
	Checks      []CheckInfo     `json:"checks"`
	Citations   []CitationInfo  `json:"citations"`
	Gates       MergeGatesInfo  `json:"gates"`
}

// ClauseRefEvidenceInput define los parámetros para crear una evidencia clause_ref.
type ClauseRefEvidenceInput struct {
	Title         string `json:"title"`
	Description   string `json:"description,omitempty"`
	RefCommitHash string `json:"ref_commit_hash"`
	RefDocKey     string `json:"ref_doc_key"`
	RefClauseID   string `json:"ref_clause_id"`
}

// EvidenceInfo resume una evidencia registrada.
type EvidenceInfo struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Title         string `json:"title"`
	ContentSHA256 string `json:"content_sha256"`
}

// AddCitationInput define los parámetros para vincular una cita a un PR.
type AddCitationInput struct {
	TargetKey  string `json:"target_key"`
	EvidenceID string `json:"evidence_id"`
	Note       string `json:"note,omitempty"`
}
