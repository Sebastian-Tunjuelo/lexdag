package pr

import (
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	"github.com/google/uuid"
)

const (
	defaultBranchName = "main"

	StatusOpen   = "open"
	StatusMerged = "merged"
	StatusClosed = "closed"

	CheckDanglingRefs      = "dangling_refs"
	CheckTermRules         = "term_rules"
	CheckRAGContradictions = "rag_contradictions"

	CheckStatusPending = "pending"
	CheckStatusRunning = "running"
	CheckStatusPassed  = "passed"
	CheckStatusFailed  = "failed"
	CheckStatusError   = "error"

	DecisionApproved         = "approved"
	DecisionChangesRequested = "changes_requested"

	defaultListLimit = 50
	maxListLimit     = 100
	maxTitleRunes    = 200
	maxDescRunes     = 4000
	maxNoteRunes     = 500
	maxCommentRunes  = 2000

	auditActionPRCreated        = "pr.created"
	auditActionPRUpdated        = "pr.updated"
	auditActionPRClosed         = "pr.closed"
	auditActionPRSynced            = "pr.synced"
	auditActionPRConflictsResolved = "pr.conflicts_resolved"
	auditActionCitationAdded    = "pr.citation_added"
	auditActionCitationRemoved  = "pr.citation_removed"
	auditActionChecksRetried    = "pr.checks_retried"
	auditActionPRReviewed       = "pr.reviewed"
	auditActionPRMerged         = "pr.merged"
	auditActionAgentForbidden   = "auth.agent_action_forbidden"
	auditActionHumanSessionReq  = "auth.human_session_required"
)

// ServiceOptions configura dependencias opcionales de pr.Service.
type ServiceOptions struct {
	Clock  func() time.Time
	Outbox outbox.Enqueuer // nil en pruebas unitarias v0.2; siempre activo en lexdagd
}

// CreatePRInput define los parámetros para abrir un Pull Request hacia main.
type CreatePRInput struct {
	SourceBranch string
	Title        string
	Description  string
}

// UpdatePRInput define los campos editables o transición a closed de un PR abierto.
type UpdatePRInput struct {
	Title       *string
	Description *string
	Status      *string
}

// ListPRsFilter filtra el listado de PRs de un repositorio.
type ListPRsFilter struct {
	Status string
	Limit  int
}

// AddCitationInput vincula un cambio sustantivo con una evidencia existente.
type AddCitationInput struct {
	TargetKey  string
	EvidenceID uuid.UUID
	Note       string
}

// CreateReviewInput registra una revisión HITL humana sobre el head vigente.
type CreateReviewInput struct {
	CommitHash string
	Decision   string
	Comment    string
}

// MergePRInput contiene los parámetros opcionales para fusionar un PR.
type MergePRInput struct {
	Message string
}

// PRSummary resume una propuesta de cambio en listados y mutaciones.
type PRSummary struct {
	ID                  uuid.UUID  `json:"id"`
	OrganizationID      uuid.UUID  `json:"organization_id"`
	RepoID              uuid.UUID  `json:"repo_id"`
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
	CreatedBy           uuid.UUID  `json:"created_by"`
	MergedBy            *uuid.UUID `json:"merged_by,omitempty"`
	ClosedBy            *uuid.UUID `json:"closed_by,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	MergedAt            *time.Time `json:"merged_at,omitempty"`
	ClosedAt            *time.Time `json:"closed_at,omitempty"`
}

// CitationSummary describe una cita verificable vinculada a una evidencia.
type CitationSummary struct {
	ID             uuid.UUID `json:"id"`
	PRID           uuid.UUID `json:"pr_id"`
	TargetKey      string    `json:"target_key"`
	EvidenceID     uuid.UUID `json:"evidence_id"`
	EvidenceKind   string    `json:"evidence_kind"`
	EvidenceTitle  string    `json:"evidence_title"`
	EvidenceSHA256 string    `json:"evidence_sha256"`
	Note           string    `json:"note"`
	CreatedBy      uuid.UUID `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

// ReviewSummary describe una revisión HITL append-only.
type ReviewSummary struct {
	ID               uuid.UUID `json:"id"`
	PRID             uuid.UUID `json:"pr_id"`
	CommitHash       string    `json:"commit_hash"`
	ReviewerID       uuid.UUID `json:"reviewer_id"`
	ReviewerLiveRole string    `json:"reviewer_live_role,omitempty"`
	Decision         string    `json:"decision"`
	Comment          string    `json:"comment"`
	CreatedAt        time.Time `json:"created_at"`
}

// CheckFinding representa un hallazgo determinístico en pr_checks.findings_json.
type CheckFinding struct {
	Code            string `json:"code"`
	Severity        string `json:"severity"` // "critical" | "warning"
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
	ID               *uuid.UUID     `json:"id,omitempty"`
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

// PRChecksSnapshot resume el estado de checks para el par vigente (head, target).
type PRChecksSnapshot struct {
	PRID             uuid.UUID      `json:"pr_id"`
	HeadCommitHash   string         `json:"head_commit_hash"`
	TargetCommitHash string         `json:"target_commit_hash"`
	AllResolved      bool           `json:"all_resolved"`
	Gate4Status      string         `json:"gate4_status"` // "passed" | "failed" | "unresolved"
	Checks           []CheckSummary `json:"checks"`
}

// RetryChecksResult es la respuesta de POST .../checks/retry.
type RetryChecksResult struct {
	PRChecksSnapshot
	HasMergeConflicts bool `json:"has_merge_conflicts"`
}

// MergeGatesReport expone la evaluación de las 4 compuertas junto con metadatos de PR.
type MergeGatesReport struct {
	PRID             uuid.UUID `json:"pr_id"`
	PRStatus         string    `json:"pr_status"`
	HeadCommitHash   string    `json:"head_commit_hash"`
	TargetCommitHash string    `json:"target_commit_hash"`
	LCACommitHash    string    `json:"lca_commit_hash,omitempty"`
	governance.MergeGatesReport
}

// PRDetail incluye el resumen del PR, citas, revisiones, checks y reporte de compuertas.
type PRDetail struct {
	PRSummary
	Citations []CitationSummary `json:"citations"`
	Reviews   []ReviewSummary   `json:"reviews"`
	Checks    []CheckSummary    `json:"checks"`
	Gates     *MergeGatesReport `json:"gates,omitempty"`
}

// ClauseChangeDetail expone los cambios ortogonales de una cláusula en GET .../diff.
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

// TermChangeDetail expone la diferencia canónica exacta de un término de portada.
type TermChangeDetail struct {
	Key string `json:"key"`
	Old string `json:"old,omitempty"`
	New string `json:"new,omitempty"`
}

// DocDiffDetail resume los cambios estructurales de un documento individual.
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

// PRDiffReport expone el diff estructural y conflictos potenciales en solo lectura.
type PRDiffReport struct {
	PRID               uuid.UUID                      `json:"pr_id"`
	ComparisonBase     string                         `json:"comparison_base"` // "target_vs_merged" | "lca_vs_source"
	LCACommitHash      string                         `json:"lca_commit_hash"`
	SourceHeadHash     string                         `json:"source_head_hash"`
	TargetHeadHash     string                         `json:"target_head_hash"`
	HasConflicts       bool                           `json:"has_conflicts"`
	Conflicts          []dag.TreeConflict             `json:"conflicts"`
	AddedDocs          []string                       `json:"added_docs"`
	RemovedDocs        []string                       `json:"removed_docs"`
	ModifiedDocs       []DocDiffDetail                `json:"modified_docs"`
	RulesChanged       bool                           `json:"rules_changed"`
	SubstantiveChanges []governance.SubstantiveChange `json:"substantive_changes"`
}

// ResolveSyncDocumentInput representa un documento Markdown completo enviado para resolver conflictos.
type ResolveSyncDocumentInput struct {
	Markdown string `json:"markdown"`
}

// ResolveSyncInput define el payload para resolver explícitamente conflictos 3-way de un PR abierto.
type ResolveSyncInput struct {
	ExpectedSourceHead string
	ExpectedTargetHead string
	Message            string
	Documents          []ResolveSyncDocumentInput
	DeletedDocKeys     []string
	RulesYAML          *string
	DeleteRules        bool
}

// SyncResult es la respuesta de POST .../prs/{prId}/sync y .../sync/resolve.
type SyncResult struct {
	PRID           uuid.UUID      `json:"pr_id"`
	Synced         bool           `json:"synced"`
	Status         string         `json:"status"` // "already_up_to_date" | "synced" | "resolved"
	IsPureSync     bool           `json:"is_pure_sync"`
	CommitHash     string         `json:"commit_hash"`
	TargetHeadHash string         `json:"target_head_hash"`
	LCACommitHash  string         `json:"lca_commit_hash"`
	Checks         []CheckSummary `json:"checks,omitempty"`
}

// MergePRResponse es la respuesta de POST .../prs/{prId}/merge.
type MergePRResponse struct {
	PRID                uuid.UUID `json:"pr_id"`
	PRNumber            int32     `json:"pr_number"`
	Merged              bool      `json:"merged"`
	IdempotentReplay    bool      `json:"idempotent_replay"`
	MergeCommitHash     string    `json:"merge_commit_hash"`
	GateAttestationHash string    `json:"gate_attestation_hash"`
	TargetBranch        string    `json:"target_branch"`
	SourceBranch        string    `json:"source_branch"`
	MergedAt            time.Time `json:"merged_at"`
}
