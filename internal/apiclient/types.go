package apiclient

import "time"

// MembershipSummary describe la membresía de un usuario dentro de una organización.
type MembershipSummary struct {
	OrganizationID string `json:"organization_id"`
	OrgSlug        string `json:"org_slug"`
	OrgName        string `json:"org_name"`
	Role           string `json:"role"`
}

// MeResponse es la respuesta de GET /api/v1/auth/me.
type MeResponse struct {
	UserID      string              `json:"user_id"`
	DisplayName string              `json:"display_name"`
	AuthMethod  string              `json:"auth_method"`
	TokenPrefix string              `json:"token_prefix,omitempty"`
	Memberships []MembershipSummary `json:"memberships"`
}

// UserKeySummary expone metadatos públicos de una clave Ed25519 de autor.
type UserKeySummary struct {
	ID               string     `json:"id"`
	OrganizationID   string     `json:"organization_id"`
	UserID           string     `json:"user_id"`
	KeyID            string     `json:"key_id"`
	PublicKeyPEM     string     `json:"public_key_pem"`
	Label            string     `json:"label"`
	CreatedAt        time.Time  `json:"created_at"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	RevokedBy        *string    `json:"revoked_by,omitempty"`
	RevocationReason *string    `json:"revocation_reason,omitempty"`
}

// ServerKeySummary expone metadatos públicos de una clave global del servidor.
type ServerKeySummary struct {
	KeyID        string     `json:"key_id"`
	PublicKeyPEM string     `json:"public_key_pem"`
	Label        string     `json:"label"`
	CreatedAt    time.Time  `json:"created_at"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	IsActive     bool       `json:"is_active"`
}

// RepoSummary expone metadatos de un repositorio contractual.
type RepoSummary struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"organization_id"`
	Slug           string     `json:"slug"`
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	DefaultBranch  string     `json:"default_branch"`
	HeadCommitHash string     `json:"head_commit_hash"`
	CreatedBy      string     `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	ArchivedAt     *time.Time `json:"archived_at,omitempty"`
}

// CreateRepoRequest contiene los parámetros de POST .../repos.
type CreateRepoRequest struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// UpdateRepoRequest contiene los parámetros de PATCH .../repos/{repoId}.
type UpdateRepoRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Archived    *bool   `json:"archived,omitempty"`
}

// BranchSummary representa una rama del repositorio.
type BranchSummary struct {
	OrganizationID string    `json:"organization_id"`
	RepoID         string    `json:"repo_id"`
	Name           string    `json:"name"`
	HeadCommitHash string    `json:"head_commit_hash"`
	IsProtected    bool      `json:"is_protected"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// CreateBranchRequest contiene los parámetros de POST .../branches.
type CreateBranchRequest struct {
	Name           string `json:"name"`
	FromBranch     string `json:"from_branch,omitempty"`
	FromCommitHash string `json:"from_commit_hash,omitempty"`
}

// TreeDocumentMeta representa un documento en el tree manifest.
type TreeDocumentMeta struct {
	DocKey       string `json:"doc_key"`
	Title        string `json:"title"`
	DocType      string `json:"doc_type"`
	DocTreeHash  string `json:"doc_tree_hash"`
	PreambleHash string `json:"preamble_hash"`
}

// TreeManifest contiene el estado mínimo del árbol en HEAD.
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

// TermSnapshot representa un término canónico normalizado en respuestas JSON.
type TermSnapshot struct {
	Dimension      string `json:"dimension"`
	Currency       string `json:"currency,omitempty"`
	CanonicalUnit  string `json:"canonical_unit"`
	CanonicalValue string `json:"canonical_value"`
}

// ClauseSnapshot representa una cláusula normalizada y su hash dentro de un documento.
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

// DocumentSnapshot representa un documento completo en HEAD de una rama.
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

// RuleRefSnapshot representa una referencia a término en una regla interdocumento.
type RuleRefSnapshot struct {
	DocKey string `json:"doc_key"`
	Term   string `json:"term"`
}

// RuleSnapshot representa una regla interdocumento validada.
type RuleSnapshot struct {
	ID      string          `json:"id"`
	Left    RuleRefSnapshot `json:"left"`
	Op      string          `json:"op"`
	Right   RuleRefSnapshot `json:"right"`
	Message string          `json:"message"`
}

// RulesSnapshot expone el archivo .lexdag/rules.yaml vigente en HEAD.
type RulesSnapshot struct {
	CommitHash string         `json:"commit_hash"`
	RulesYAML  string         `json:"rules_yaml"`
	RulesHash  string         `json:"rules_hash"`
	Rules      []RuleSnapshot `json:"rules"`
}

// ClauseBlameEntry representa una entrada de atribución o historial de cláusula/preámbulo.
type ClauseBlameEntry struct {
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

// DocumentBlameReport es la respuesta de GET .../documents/{docKey}/blame.
type DocumentBlameReport struct {
	RepoID         string             `json:"repo_id"`
	Branch         string             `json:"branch"`
	HeadCommitHash string             `json:"head_commit_hash"`
	DocKey         string             `json:"doc_key"`
	Mode           string             `json:"mode"`
	ClauseID       string             `json:"clause_id,omitempty"`
	Entries        []ClauseBlameEntry `json:"entries"`
}

// CommitDocumentInput contiene un documento Markdown canónico a confirmar.
type CommitDocumentInput struct {
	Markdown string `json:"markdown"`
}

// CommitSignatureInput transporta la firma Ed25519 calculada en cliente.
type CommitSignatureInput struct {
	Version             string `json:"version"`
	RepoTreeHash        string `json:"repo_tree_hash"`
	CommitHash          string `json:"commit_hash"`
	TimestampRFC3339UTC string `json:"timestamp_rfc3339_utc"`
	KeyID               string `json:"key_id"`
	SignatureHex        string `json:"signature_hex"`
}

// CreateCommitRequest contiene el cuerpo de POST .../commits.
type CreateCommitRequest struct {
	ExpectedParentHash string                `json:"expected_parent_hash"`
	Message            string                `json:"message"`
	Documents          []CommitDocumentInput `json:"documents,omitempty"`
	DeletedDocKeys     []string              `json:"deleted_doc_keys,omitempty"`
	RulesYAML          *string               `json:"rules_yaml,omitempty"`
	DeleteRules        bool                  `json:"delete_rules,omitempty"`
	Signature          *CommitSignatureInput `json:"signature,omitempty"`
}

// CommitSummary resume los metadatos verificables de una confirmación.
type CommitSummary struct {
	CommitHash          string    `json:"commit_hash"`
	Version             string    `json:"version"`
	RepoTreeHash        string    `json:"repo_tree_hash"`
	ParentHashes        []string  `json:"parent_hashes"`
	AuthorID            string    `json:"author_id"`
	AuthoredAtRFC3339   string    `json:"authored_at_rfc3339"`
	ServerReceivedAt    time.Time `json:"server_received_at"`
	Message             string    `json:"message"`
	GateAttestationHash string    `json:"gate_attestation_hash,omitempty"`
	RulesHash           string    `json:"rules_hash,omitempty"`
	SignerType          string    `json:"signer_type"`
	SignerKeyID         string    `json:"signer_key_id"`
	SignatureHex        string    `json:"signature_hex"`
}

// CommitDetail añade el manifiesto de documentos a CommitSummary.
type CommitDetail struct {
	CommitSummary
	Documents []TreeDocumentMeta `json:"documents"`
}

// CommitVerifyReport contiene el reporte de verificación histórica del servidor.
type CommitVerifyReport struct {
	Valid             bool      `json:"valid"`
	CommitHash        string    `json:"commit_hash"`
	RepoTreeHash      string    `json:"repo_tree_hash"`
	SignerType        string    `json:"signer_type"`
	SignerKeyID       string    `json:"signer_key_id"`
	KeyRevoked        bool      `json:"key_revoked"`
	ServerReceivedAt  time.Time `json:"server_received_at"`
	DocumentsVerified int       `json:"documents_verified"`
	FailureCode       string    `json:"failure_code,omitempty"`
	FailureDetail     string    `json:"failure_detail,omitempty"`
}

// EvidenceSummary expone metadatos verificables de una evidencia sin blob_key interno.
type EvidenceSummary struct {
	ID               string    `json:"id"`
	RepoID           string    `json:"repo_id"`
	Kind             string    `json:"kind"`
	Title            string    `json:"title"`
	Description      string    `json:"description"`
	ContentSHA256    string    `json:"content_sha256"`
	RefCommitHash    *string   `json:"ref_commit_hash,omitempty"`
	RefDocKey        *string   `json:"ref_doc_key,omitempty"`
	RefClauseID      *string   `json:"ref_clause_id,omitempty"`
	OriginalFilename *string   `json:"original_filename,omitempty"`
	ContentType      *string   `json:"content_type,omitempty"`
	ByteSize         *int64    `json:"byte_size,omitempty"`
	SourceURL        *string   `json:"source_url,omitempty"`
	Downloadable     bool      `json:"downloadable"`
	CreatedBy        string    `json:"created_by"`
	CreatedAt        time.Time `json:"created_at"`
}

// CreateClauseRefRequest define el cuerpo de POST .../evidence/clause-refs.
type CreateClauseRefRequest struct {
	Title         string `json:"title"`
	Description   string `json:"description,omitempty"`
	RefCommitHash string `json:"ref_commit_hash"`
	RefDocKey     string `json:"ref_doc_key"`
	RefClauseID   string `json:"ref_clause_id"`
}

// UploadEvidenceRequest define los campos de carga multipart a POST .../evidence/files.
type UploadEvidenceRequest struct {
	Kind           string
	Title          string
	Description    string
	SourceURL      string
	ExpectedSHA256 string
	FilePath       string
}

// DownloadResult describe el resultado de una descarga verificada por SHA-256.
type DownloadResult struct {
	ContentSHA256      string `json:"content_sha256"`
	ContentType        string `json:"content_type"`
	ContentDisposition string `json:"content_disposition"`
	ByteSize           int64  `json:"byte_size"`
}

// PRSummary resume una propuesta de cambio.
type PRSummary struct {
	ID                  string     `json:"id"`
	OrganizationID      string     `json:"organization_id"`
	RepoID              string     `json:"repo_id"`
	PRNumber            int32      `json:"pr_number"`
	Title               string     `json:"title"`
	Description         string     `json:"description"`
	SourceBranch        string     `json:"source_branch"`
	TargetBranch        string     `json:"target_branch"`
	Status              string     `json:"status"`
	BaseCommitHash      string     `json:"base_commit_hash"`
	HeadCommitHash      string     `json:"head_commit_hash"`
	LiveSourceHead      string     `json:"live_source_head,omitempty"`
	LiveTargetHead      string     `json:"live_target_head,omitempty"`
	SourceBranchMissing bool       `json:"source_branch_missing,omitempty"`
	MergeCommitHash     *string    `json:"merge_commit_hash,omitempty"`
	GateAttestationHash *string    `json:"gate_attestation_hash,omitempty"`
	CreatedBy           string     `json:"created_by"`
	MergedBy            *string    `json:"merged_by,omitempty"`
	ClosedBy            *string    `json:"closed_by,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	MergedAt            *time.Time `json:"merged_at,omitempty"`
	ClosedAt            *time.Time `json:"closed_at,omitempty"`
}

// CreatePRRequest define el cuerpo de POST .../prs.
type CreatePRRequest struct {
	SourceBranch string `json:"source_branch"`
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
}

// UpdatePRRequest define el cuerpo de PATCH .../prs/{prId}.
type UpdatePRRequest struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Status      *string `json:"status,omitempty"`
}

// CitationSummary describe una cita verificable vinculada a un PR.
type CitationSummary struct {
	ID             string    `json:"id"`
	PRID           string    `json:"pr_id"`
	TargetKey      string    `json:"target_key"`
	EvidenceID     string    `json:"evidence_id"`
	EvidenceKind   string    `json:"evidence_kind"`
	EvidenceTitle  string    `json:"evidence_title"`
	EvidenceSHA256 string    `json:"evidence_sha256"`
	Note           string    `json:"note"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

// AddCitationRequest define el cuerpo de POST .../prs/{prId}/citations.
type AddCitationRequest struct {
	TargetKey  string `json:"target_key"`
	EvidenceID string `json:"evidence_id"`
	Note       string `json:"note,omitempty"`
}

// ReviewSummary describe una revisión humana HITL.
type ReviewSummary struct {
	ID               string    `json:"id"`
	PRID             string    `json:"pr_id"`
	CommitHash       string    `json:"commit_hash"`
	ReviewerID       string    `json:"reviewer_id"`
	ReviewerLiveRole string    `json:"reviewer_live_role,omitempty"`
	Decision         string    `json:"decision"`
	Comment          string    `json:"comment"`
	CreatedAt        time.Time `json:"created_at"`
}

// CheckFinding representa un hallazgo en pr_checks.
type CheckFinding struct {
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

// CheckSummary describe el estado de una verificación individual.
type CheckSummary struct {
	ID               *string        `json:"id,omitempty"`
	CheckType        string         `json:"check_type"`
	HeadCommitHash   string         `json:"head_commit_hash"`
	TargetCommitHash string         `json:"target_commit_hash"`
	Status           string         `json:"status"`
	CriticalCount    int            `json:"critical_count"`
	WarningCount     int            `json:"warning_count"`
	Findings         []CheckFinding `json:"findings"`
	Summary          string         `json:"summary"`
	UpdatedAt        *time.Time     `json:"updated_at,omitempty"`
}

// PRChecksSnapshot resume los checks de un PR para el par vigente.
type PRChecksSnapshot struct {
	PRID             string         `json:"pr_id"`
	HeadCommitHash   string         `json:"head_commit_hash"`
	TargetCommitHash string         `json:"target_commit_hash"`
	AllResolved      bool           `json:"all_resolved"`
	Gate4Status      string         `json:"gate4_status"`
	Checks           []CheckSummary `json:"checks"`
}

// RetryChecksResult es la respuesta de POST .../checks/retry.
type RetryChecksResult struct {
	PRChecksSnapshot
	HasMergeConflicts bool `json:"has_merge_conflicts"`
}

// Gate1Result resume la Compuerta 1 (citas verificables).
type Gate1Result struct {
	Passed             bool     `json:"passed"`
	RequiredTargetKeys []string `json:"required_target_keys"`
	CoveredTargetKeys  []string `json:"covered_target_keys"`
	MissingTargetKeys  []string `json:"missing_target_keys"`
}

// Gate2Result resume la Compuerta 2 (aprobación humana HITL).
type Gate2Result struct {
	Passed                  bool     `json:"passed"`
	ValidApprovers          []string `json:"valid_approvers"`
	ChangesRequestedBy      []string `json:"changes_requested_by"`
	IneligibleReviewersSeen []string `json:"ineligible_reviewers_seen"`
	RevokedRoleApprovers    []string `json:"revoked_role_approvers"`
}

// Gate3Result resume la Compuerta 3 (cero conflictos 3-way merge).
type Gate3Result struct {
	Passed         bool   `json:"passed"`
	ConflictCount  int    `json:"conflict_count"`
	GraphErrorCode string `json:"graph_error_code,omitempty"`
}

// Gate4Result resume la Compuerta 4 (verificaciones sin críticos).
type Gate4Result struct {
	Passed            bool     `json:"passed"`
	RequiredChecks    []string `json:"required_checks"`
	PassedChecks      []string `json:"passed_checks"`
	UnresolvedChecks  []string `json:"unresolved_checks"`
	FailedChecks      []string `json:"failed_checks"`
	TotalCriticalHits int      `json:"total_critical_hits"`
}

// MergeGatesReport expone el resultado de evaluación de las 4 Compuertas de Fusión.
type MergeGatesReport struct {
	PRID             string              `json:"pr_id"`
	PRStatus         string              `json:"pr_status"`
	HeadCommitHash   string              `json:"head_commit_hash"`
	TargetCommitHash string              `json:"target_commit_hash"`
	LCACommitHash    string              `json:"lca_commit_hash,omitempty"`
	ReadyToMerge     bool                `json:"ready_to_merge"`
	Gate1            Gate1Result         `json:"gate1_citations"`
	Gate2            Gate2Result         `json:"gate2_approvals"`
	Gate3            Gate3Result         `json:"gate3_merge_conflicts"`
	Gate4            Gate4Result         `json:"gate4_checks"`
	FailedGates      []GateFailureDetail `json:"failed_gates"`
}

// PRDetail incluye el detalle completo de un PR.
type PRDetail struct {
	PRSummary
	Citations []CitationSummary `json:"citations"`
	Reviews   []ReviewSummary   `json:"reviews"`
	Checks    []CheckSummary    `json:"checks"`
	Gates     *MergeGatesReport `json:"gates,omitempty"`
}

// ClauseChangeDetail expone los cambios ortogonales de una cláusula.
type ClauseChangeDetail struct {
	ID           string `json:"id"`
	Added        bool   `json:"added,omitempty"`
	Removed      bool   `json:"removed,omitempty"`
	Modified     bool   `json:"modified,omitempty"`
	Moved        bool   `json:"moved,omitempty"`
	LevelChanged bool   `json:"level_changed,omitempty"`
	OldPos       int    `json:"old_pos"`
	NewPos       int    `json:"new_pos"`
	OldParent    string `json:"old_parent,omitempty"`
	NewParent    string `json:"new_parent,omitempty"`
	OldLevel     int    `json:"old_level"`
	NewLevel     int    `json:"new_level"`
}

// TermChangeDetail expone la diferencia de un término de portada.
type TermChangeDetail struct {
	Key string `json:"key"`
	Old string `json:"old,omitempty"`
	New string `json:"new,omitempty"`
}

// DocDiffDetail resume cambios estructurales en un documento.
type DocDiffDetail struct {
	DocKey          string               `json:"doc_key"`
	MetadataChanged bool                 `json:"metadata_changed,omitempty"`
	OldTitle        string               `json:"old_title,omitempty"`
	NewTitle        string               `json:"new_title,omitempty"`
	OldDocType      string               `json:"old_doc_type,omitempty"`
	NewDocType      string               `json:"new_doc_type,omitempty"`
	PreambleChanged bool                 `json:"preamble_changed,omitempty"`
	TermChanges     []TermChangeDetail   `json:"term_changes"`
	Clauses         []ClauseChangeDetail `json:"clauses"`
}

// SubstantiveChange identifica un cambio sustantivo que requiere cita en Gate 1.
type SubstantiveChange struct {
	TargetKey        string `json:"target_key"`
	DocKey           string `json:"doc_key,omitempty"`
	ClauseID         string `json:"clause_id,omitempty"`
	TermKey          string `json:"term_key,omitempty"`
	ChangeType       string `json:"change_type"`
	Added            bool   `json:"added,omitempty"`
	Removed          bool   `json:"removed,omitempty"`
	Modified         bool   `json:"modified,omitempty"`
	MovedCrossParent bool   `json:"moved_cross_parent,omitempty"`
}

// PRDiffReport expone el diff estructural y conflictos potenciales de un PR.
type PRDiffReport struct {
	PRID               string               `json:"pr_id"`
	ComparisonBase     string               `json:"comparison_base"`
	LCACommitHash      string               `json:"lca_commit_hash"`
	SourceHeadHash     string               `json:"source_head_hash"`
	TargetHeadHash     string               `json:"target_head_hash"`
	HasConflicts       bool                 `json:"has_conflicts"`
	Conflicts          []TreeConflictDetail `json:"conflicts"`
	AddedDocs          []string             `json:"added_docs"`
	RemovedDocs        []string             `json:"removed_docs"`
	ModifiedDocs       []DocDiffDetail      `json:"modified_docs"`
	RulesChanged       bool                 `json:"rules_changed"`
	SubstantiveChanges []SubstantiveChange  `json:"substantive_changes"`
}

// SyncResult es la respuesta de POST .../prs/{prId}/sync.
type SyncResult struct {
	PRID           string         `json:"pr_id"`
	Synced         bool           `json:"synced"`
	Status         string         `json:"status"`
	IsPureSync     bool           `json:"is_pure_sync"`
	CommitHash     string         `json:"commit_hash"`
	TargetHeadHash string         `json:"target_head_hash"`
	LCACommitHash  string         `json:"lca_commit_hash"`
	Checks         []CheckSummary `json:"checks,omitempty"`
}

type itemsEnvelope[T any] struct {
	Items []T `json:"items"`
}

// SearchRequest parametriza POST /api/v1/orgs/{orgId}/repos/{repoId}/search.
type SearchRequest struct {
	Query  string `json:"query"`
	Branch string `json:"branch,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// SearchHit representa un resultado individual del motor RAG híbrido.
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

// SearchResponse encapsula la respuesta de POST .../search.
type SearchResponse struct {
	RepoID     string      `json:"repo_id"`
	Branch     string      `json:"branch"`
	CommitHash string      `json:"commit_hash"`
	Mode       string      `json:"mode"`
	Model      string      `json:"model,omitempty"`
	IndexedNew int         `json:"indexed_new"`
	Total      int         `json:"total"`
	Results    []SearchHit `json:"results"`
}
