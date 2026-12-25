package governance

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
)

const (
	// TargetKeyRules es la clave canónica de cita para .lexdag/rules.yaml.
	TargetKeyRules = "rules:.lexdag/rules.yaml"

	maxTargetKeyLen   = 300
	maxTermKeyRunes   = 128
	gateAttestVersion = "v1"
	gateAttestDomain  = "lexdag-gate-attestation-v1"

	// Nombres estables de las 4 compuertas de fusión (D-10).
	GateCitations      = "citations"
	GateApprovals      = "approvals"
	GateMergeConflicts = "merge_conflicts"
	GateChecks         = "checks"

	// Códigos de detalle en FailedGates.
	GateCodeMissingCitation        = "MISSING_CITATION"
	GateCodeMissingApproval        = "MISSING_APPROVAL"
	GateCodeChangesRequested       = "CHANGES_REQUESTED"
	GateCodeMergeConflict          = "MERGE_CONFLICT"
	GateCodeMergeGraphError        = "MERGE_GRAPH_ERROR"
	GateCodeChecksUnresolved       = "CHECKS_UNRESOLVED"
	GateCodeChecksFailed           = "CHECKS_FAILED"
	GateCodeCheckCriticalViolation = "CHECK_CRITICAL_VIOLATION"
)

var (
	validKeyIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	hex64Re      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// SubstantiveChange identifica un cambio sustantivo que exige al menos una cita en Gate 1.
type SubstantiveChange struct {
	TargetKey        string `json:"target_key"`
	DocKey           string `json:"doc_key,omitempty"`
	ClauseID         string `json:"clause_id,omitempty"`
	TermKey          string `json:"term_key,omitempty"`
	ChangeType       string `json:"change_type"` // doc_added|doc_removed|metadata_changed|preamble_changed|term_changed|clause_change|rules_changed
	Added            bool   `json:"added,omitempty"`
	Removed          bool   `json:"removed,omitempty"`
	Modified         bool   `json:"modified,omitempty"`
	MovedCrossParent bool   `json:"moved_cross_parent,omitempty"`
}

// CitationRecord representa una cita vinculada a una evidencia verificable para evaluación de Gate 1.
type CitationRecord struct {
	TargetKey      string
	EvidenceID     string
	EvidenceSHA256 string
}

// ReviewRecord representa una revisión HITL con el rol vivo del revisor al momento de evaluar Gate 2.
type ReviewRecord struct {
	ReviewerID       string
	CommitHash       string
	Decision         string // "approved" | "changes_requested"
	ReviewerLiveRole Role
	CreatedAtRFC3339 string
}

// CheckRecord representa una verificación de calidad registrada para un par (head, target).
type CheckRecord struct {
	CheckType        string
	HeadCommitHash   string
	TargetCommitHash string
	Status           string // pending|running|passed|failed|error
	CriticalCount    int
	WarningCount     int
}

// CommitAuthorship indica el autor y si la confirmación corresponde a una sincronización pura del servidor.
type CommitAuthorship struct {
	AuthorID   string
	IsPureSync bool
}

// GateFailure describe una causa explícita de bloqueo de una compuerta de fusión.
type GateFailure struct {
	Gate   string `json:"gate"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// Gate1Result resume el resultado de la Compuerta 1 (citas verificables).
type Gate1Result struct {
	Passed             bool     `json:"passed"`
	RequiredTargetKeys []string `json:"required_target_keys"`
	CoveredTargetKeys  []string `json:"covered_target_keys"`
	MissingTargetKeys  []string `json:"missing_target_keys"`
}

// Gate2Result resume el resultado de la Compuerta 2 (aprobación humana HITL sobre head vigente).
type Gate2Result struct {
	Passed                  bool     `json:"passed"`
	ValidApprovers          []string `json:"valid_approvers"`
	ChangesRequestedBy      []string `json:"changes_requested_by"`
	IneligibleReviewersSeen []string `json:"ineligible_reviewers_seen"`
	RevokedRoleApprovers    []string `json:"revoked_role_approvers"`
}

// Gate3Result resume el resultado de la Compuerta 3 (cero conflictos 3-way merge).
type Gate3Result struct {
	Passed         bool   `json:"passed"`
	ConflictCount  int    `json:"conflict_count"`
	GraphErrorCode string `json:"graph_error_code,omitempty"`
}

// Gate4Result resume el resultado de la Compuerta 4 (verificaciones resueltas sin críticos).
type Gate4Result struct {
	Passed            bool     `json:"passed"`
	RequiredChecks    []string `json:"required_checks"`
	PassedChecks      []string `json:"passed_checks"`
	UnresolvedChecks  []string `json:"unresolved_checks"`
	FailedChecks      []string `json:"failed_checks"`
	TotalCriticalHits int      `json:"total_critical_hits"`
}

// GateEvaluationInput agrupa todas las entradas necesarias para evaluar las 4 compuertas *fail-closed*.
type GateEvaluationInput struct {
	HeadCommitHash      string
	TargetCommitHash    string
	SubstantiveChanges  []SubstantiveChange
	Citations           []CitationRecord
	ReviewsOnHead       []ReviewRecord // en orden cronológico ascendente (created_at ASC, id ASC)
	IneligibleAuthors   map[string]bool
	MergeConflicts      []dag.TreeConflict
	MergeGraphErrorCode string
	RequiredCheckTypes  []string
	Checks              []CheckRecord
}

// MergeGatesReport contiene el veredicto global y por compuerta.
type MergeGatesReport struct {
	ReadyToMerge bool          `json:"ready_to_merge"`
	Gate1        Gate1Result   `json:"gate1_citations"`
	Gate2        Gate2Result   `json:"gate2_approvals"`
	Gate3        Gate3Result   `json:"gate3_merge_conflicts"`
	Gate4        Gate4Result   `json:"gate4_checks"`
	FailedGates  []GateFailure `json:"failed_gates"`
}

// AttestedCitation representa una cita fijada en la atestación criptográfica del merge.
type AttestedCitation struct {
	TargetKey      string `json:"target_key"`
	EvidenceID     string `json:"evidence_id"`
	EvidenceSHA256 string `json:"evidence_sha256"`
}

// AttestedApproval representa una aprobación humana vigente fijada en la atestación.
type AttestedApproval struct {
	ReviewerID       string `json:"reviewer_id"`
	CommitHash       string `json:"commit_hash"`
	Role             string `json:"role"`
	CreatedAtRFC3339 string `json:"created_at_rfc3339"`
}

// AttestedCheck representa un check resuelto fijado en la atestación.
type AttestedCheck struct {
	CheckType     string `json:"check_type"`
	Status        string `json:"status"`
	CriticalCount int    `json:"critical_count"`
	WarningCount  int    `json:"warning_count"`
}

// GateAttestationPayload es la estructura canónica que alimenta HashGateAttestationV1.
type GateAttestationPayload struct {
	Version            string             `json:"version"`
	OrganizationID     string             `json:"organization_id"`
	RepoID             string             `json:"repo_id"`
	PRID               string             `json:"pr_id"`
	PRNumber           int32              `json:"pr_number"`
	SourceHeadHash     string             `json:"source_head_hash"`
	TargetHeadHash     string             `json:"target_head_hash"`
	LCACommitHash      string             `json:"lca_commit_hash"`
	MergedRepoTreeHash string             `json:"merged_repo_tree_hash"`
	Citations          []AttestedCitation `json:"citations"`
	Approvals          []AttestedApproval `json:"approvals"`
	Checks             []AttestedCheck    `json:"checks"`
}

// ValidateTargetKey valida la gramática canónica de target_key para citas de Gate 1 (SPEC-10 §4).
func ValidateTargetKey(targetKey string) error {
	if targetKey == "" || len(targetKey) > maxTargetKeyLen {
		return newDomainError(ErrCodeInvalidRequest, "target_key debe tener entre 1 y 300 bytes", nil)
	}
	if targetKey == TargetKeyRules {
		return nil
	}
	if !strings.HasPrefix(targetKey, "doc:") {
		return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("target_key inválido %q", targetKey), nil)
	}
	rest := strings.TrimPrefix(targetKey, "doc:")
	docKey, tail, hasTail := strings.Cut(rest, ":")
	if !validKeyIDRe.MatchString(docKey) {
		return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("doc_key inválido en target_key %q", targetKey), nil)
	}
	if !hasTail {
		return nil
	}
	if tail == "meta" || tail == "preambulo" {
		return nil
	}
	if clauseID, ok := strings.CutPrefix(tail, "clause:"); ok {
		if !validKeyIDRe.MatchString(clauseID) {
			return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("clause_id inválido en target_key %q", targetKey), nil)
		}
		return nil
	}
	if termKey, ok := strings.CutPrefix(tail, "term:"); ok {
		if termKey == "" || strings.TrimSpace(termKey) == "" {
			return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("term_key vacío en target_key %q", targetKey), nil)
		}
		if len([]rune(termKey)) > maxTermKeyRunes {
			return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("term_key excede %d caracteres en target_key %q", maxTermKeyRunes, targetKey), nil)
		}
		for _, r := range termKey {
			if unicode.IsControl(r) || r == '\n' || r == '\r' {
				return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("term_key contiene caracteres de control en target_key %q", targetKey), nil)
			}
		}
		return nil
	}
	return newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("target_key inválido %q", targetKey), nil)
}

// ExtractSubstantiveChanges transforma un RepoDiff en la lista ordenada y deduplicada de cambios
// sustantivos que requieren cita verificable en Gate 1. Excluye el reordenamiento puro de hermanas
// bajo el mismo padre (Moved && OldParent == NewParent && !Modified && !Added && !Removed).
func ExtractSubstantiveChanges(diff dag.RepoDiff) []SubstantiveChange {
	byKey := make(map[string]SubstantiveChange)

	for _, docKey := range diff.AddedDocs {
		tk := "doc:" + docKey
		byKey[tk] = SubstantiveChange{
			TargetKey:  tk,
			DocKey:     docKey,
			ChangeType: "doc_added",
			Added:      true,
		}
	}
	for _, docKey := range diff.RemovedDocs {
		tk := "doc:" + docKey
		byKey[tk] = SubstantiveChange{
			TargetKey:  tk,
			DocKey:     docKey,
			ChangeType: "doc_removed",
			Removed:    true,
		}
	}

	modKeys := make([]string, 0, len(diff.ModifiedDocs))
	for k := range diff.ModifiedDocs {
		modKeys = append(modKeys, k)
	}
	sort.Strings(modKeys)

	for _, docKey := range modKeys {
		dd := diff.ModifiedDocs[docKey]
		if dd.MetadataChanged {
			tk := "doc:" + docKey + ":meta"
			byKey[tk] = SubstantiveChange{
				TargetKey:  tk,
				DocKey:     docKey,
				ChangeType: "metadata_changed",
				Modified:   true,
			}
		}
		if dd.PreambleChanged {
			tk := "doc:" + docKey + ":preambulo"
			byKey[tk] = SubstantiveChange{
				TargetKey:  tk,
				DocKey:     docKey,
				ChangeType: "preamble_changed",
				Modified:   true,
			}
		}
		for _, tc := range dd.TermChanges {
			tk := "doc:" + docKey + ":term:" + tc.Key
			byKey[tk] = SubstantiveChange{
				TargetKey:  tk,
				DocKey:     docKey,
				TermKey:    tc.Key,
				ChangeType: "term_changed",
				Added:      tc.Old == nil && tc.New != nil,
				Removed:    tc.Old != nil && tc.New == nil,
				Modified:   tc.Old != nil && tc.New != nil,
			}
		}

		clauseIDs := make([]string, 0, len(dd.Clauses))
		for cid := range dd.Clauses {
			clauseIDs = append(clauseIDs, cid)
		}
		sort.Strings(clauseIDs)

		for _, cid := range clauseIDs {
			cc := dd.Clauses[cid]
			movedCrossParent := cc.Moved && cc.OldParent != cc.NewParent
			if !cc.Added && !cc.Removed && !cc.Modified && !movedCrossParent {
				continue
			}
			tk := "doc:" + docKey + ":clause:" + cid
			byKey[tk] = SubstantiveChange{
				TargetKey:        tk,
				DocKey:           docKey,
				ClauseID:         cid,
				ChangeType:       "clause_change",
				Added:            cc.Added,
				Removed:          cc.Removed,
				Modified:         cc.Modified,
				MovedCrossParent: movedCrossParent,
			}
		}
	}

	if diff.RulesChanged {
		byKey[TargetKeyRules] = SubstantiveChange{
			TargetKey:  TargetKeyRules,
			ChangeType: "rules_changed",
			Modified:   true,
		}
	}

	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]SubstantiveChange, 0, len(keys))
	for _, k := range keys {
		out = append(out, byKey[k])
	}
	return out
}

func collectAncestorSet(graph dag.CommitGraph, start string) (map[string]struct{}, error) {
	const (
		unvisited uint8 = 0
		visiting  uint8 = 1
		visited   uint8 = 2
	)
	if start == "" {
		return nil, newDomainError(dag.ErrCodeInvalidCommitGraph, "hash de confirmación vacío", nil)
	}
	type frame struct {
		node    string
		parents []string
		nextIdx int
	}
	colors := make(map[string]uint8)
	anc := make(map[string]struct{})

	startParents, ok := graph.Parents(start)
	if !ok {
		return nil, newDomainError(dag.ErrCodeInvalidCommitGraph, fmt.Sprintf("confirmación ausente en el grafo: %q", start), nil)
	}
	colors[start] = visiting
	anc[start] = struct{}{}
	stack := []frame{{node: start, parents: startParents}}

	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		if top.nextIdx >= len(top.parents) {
			colors[top.node] = visited
			stack = stack[:len(stack)-1]
			continue
		}
		p := top.parents[top.nextIdx]
		top.nextIdx++
		if p == "" {
			return nil, newDomainError(dag.ErrCodeInvalidCommitGraph, fmt.Sprintf("padre vacío en confirmación %q", top.node), nil)
		}
		switch colors[p] {
		case visiting:
			return nil, newDomainError(dag.ErrCodeInvalidCommitGraph, fmt.Sprintf("ciclo detectado en el grafo (%q -> %q)", top.node, p), nil)
		case visited:
			continue
		default:
			pParents, pOK := graph.Parents(p)
			if !pOK {
				return nil, newDomainError(dag.ErrCodeInvalidCommitGraph, fmt.Sprintf("confirmación padre ausente en el grafo: %q", p), nil)
			}
			colors[p] = visiting
			anc[p] = struct{}{}
			stack = append(stack, frame{node: p, parents: pParents})
		}
	}
	return anc, nil
}

// ResolveApproverEligibility determina el conjunto de autores inelegibles para aprobar un PR
// recorriendo ancestors(sourceHead) \ ancestors(targetHead) y excluyendo exclusivamente commits
// con IsPureSync == true (D-10).
func ResolveApproverEligibility(
	graph dag.CommitGraph,
	sourceHead, targetHead string,
	commitMeta map[string]CommitAuthorship,
) (map[string]bool, error) {
	if graph == nil {
		return nil, newDomainError(dag.ErrCodeInvalidCommitGraph, "grafo de confirmaciones nulo", nil)
	}
	sourceAnc, err := collectAncestorSet(graph, sourceHead)
	if err != nil {
		return nil, err
	}
	targetAnc, err := collectAncestorSet(graph, targetHead)
	if err != nil {
		return nil, err
	}

	ineligible := make(map[string]bool)
	for commitHash := range sourceAnc {
		if _, inTarget := targetAnc[commitHash]; inTarget {
			continue
		}
		meta, ok := commitMeta[commitHash]
		if !ok || strings.TrimSpace(meta.AuthorID) == "" {
			return nil, newDomainError(
				dag.ErrCodeInvalidCommitGraph,
				fmt.Sprintf("metadatos de autoría ausentes para la confirmación %q", commitHash),
				nil,
			)
		}
		if !meta.IsPureSync {
			ineligible[meta.AuthorID] = true
		}
	}
	return ineligible, nil
}

func defaultRequiredChecks() []string {
	return []string{"dangling_refs", "term_rules"}
}

// EvaluateMergeGates evalúa las 4 Compuertas de Fusión de forma estrictamente fail-closed (D-10).
func EvaluateMergeGates(in GateEvaluationInput) MergeGatesReport {
	var failures []GateFailure

	// --- Compuerta 1: Citas verificables ---
	citedTargets := make(map[string]bool, len(in.Citations))
	for _, c := range in.Citations {
		if strings.TrimSpace(c.TargetKey) != "" && strings.TrimSpace(c.EvidenceID) != "" {
			citedTargets[c.TargetKey] = true
		}
	}

	reqSet := make(map[string]struct{}, len(in.SubstantiveChanges))
	for _, ch := range in.SubstantiveChanges {
		if strings.TrimSpace(ch.TargetKey) != "" {
			reqSet[ch.TargetKey] = struct{}{}
		}
	}
	reqTargets := make([]string, 0, len(reqSet))
	for tk := range reqSet {
		reqTargets = append(reqTargets, tk)
	}
	sort.Strings(reqTargets)

	covered := make([]string, 0, len(reqTargets))
	missing := make([]string, 0)
	for _, tk := range reqTargets {
		if citedTargets[tk] {
			covered = append(covered, tk)
		} else {
			missing = append(missing, tk)
		}
	}
	g1 := Gate1Result{
		Passed:             len(missing) == 0,
		RequiredTargetKeys: reqTargets,
		CoveredTargetKeys:  covered,
		MissingTargetKeys:  missing,
	}
	if !g1.Passed {
		failures = append(failures, GateFailure{
			Gate:   GateCitations,
			Code:   GateCodeMissingCitation,
			Detail: fmt.Sprintf("faltan citas verificables para: %s", strings.Join(missing, ", ")),
		})
	}

	// --- Compuerta 2: Aprobación humana HITL en head vigente ---
	latestByReviewer := make(map[string]ReviewRecord)
	for _, rev := range in.ReviewsOnHead {
		if in.HeadCommitHash == "" || rev.CommitHash != in.HeadCommitHash {
			continue
		}
		if strings.TrimSpace(rev.ReviewerID) == "" {
			continue
		}
		latestByReviewer[rev.ReviewerID] = rev
	}

	reviewerIDs := make([]string, 0, len(latestByReviewer))
	for rid := range latestByReviewer {
		reviewerIDs = append(reviewerIDs, rid)
	}
	sort.Strings(reviewerIDs)

	validApprovers := make([]string, 0)
	changesRequestedBy := make([]string, 0)
	ineligibleSeen := make([]string, 0)
	revokedRoleApprovers := make([]string, 0)

	for _, rid := range reviewerIDs {
		rev := latestByReviewer[rid]
		if !slices.Contains(RoleScopes(rev.ReviewerLiveRole), ScopePRReview) {
			if rev.Decision == "approved" {
				revokedRoleApprovers = append(revokedRoleApprovers, rid)
			}
			continue
		}
		if rev.Decision == "changes_requested" {
			changesRequestedBy = append(changesRequestedBy, rid)
			continue
		}
		if rev.Decision == "approved" {
			if in.IneligibleAuthors != nil && in.IneligibleAuthors[rid] {
				ineligibleSeen = append(ineligibleSeen, rid)
				continue
			}
			validApprovers = append(validApprovers, rid)
		}
	}

	g2 := Gate2Result{
		Passed:                  len(validApprovers) >= 1 && len(changesRequestedBy) == 0,
		ValidApprovers:          validApprovers,
		ChangesRequestedBy:      changesRequestedBy,
		IneligibleReviewersSeen: ineligibleSeen,
		RevokedRoleApprovers:    revokedRoleApprovers,
	}
	if len(changesRequestedBy) > 0 {
		failures = append(failures, GateFailure{
			Gate:   GateApprovals,
			Code:   GateCodeChangesRequested,
			Detail: "existen solicitudes de cambio vigentes sobre la confirmación head actual",
		})
	}
	if len(validApprovers) == 0 {
		failures = append(failures, GateFailure{
			Gate:   GateApprovals,
			Code:   GateCodeMissingApproval,
			Detail: "se requiere al menos una aprobación humana vigente de un aprobador elegible con rol activo sobre el head actual",
		})
	}

	// --- Compuerta 3: Cero conflictos 3-way merge ---
	g3 := Gate3Result{
		Passed:         in.MergeGraphErrorCode == "" && len(in.MergeConflicts) == 0,
		ConflictCount:  len(in.MergeConflicts),
		GraphErrorCode: in.MergeGraphErrorCode,
	}
	if in.MergeGraphErrorCode != "" {
		failures = append(failures, GateFailure{
			Gate:   GateMergeConflicts,
			Code:   GateCodeMergeGraphError,
			Detail: fmt.Sprintf("error al calcular el merge 3-way: %s", in.MergeGraphErrorCode),
		})
	} else if len(in.MergeConflicts) > 0 {
		failures = append(failures, GateFailure{
			Gate:   GateMergeConflicts,
			Code:   GateCodeMergeConflict,
			Detail: fmt.Sprintf("existen %d conflicto(s) de fusión pendientes de resolver", len(in.MergeConflicts)),
		})
	}

	// --- Compuerta 4: Checks determinísticos resueltos sin críticos ---
	reqChecksInput := in.RequiredCheckTypes
	if len(reqChecksInput) == 0 {
		reqChecksInput = defaultRequiredChecks()
	}
	reqCheckSet := make(map[string]struct{}, len(reqChecksInput))
	for _, ct := range reqChecksInput {
		if strings.TrimSpace(ct) != "" {
			reqCheckSet[ct] = struct{}{}
		}
	}
	reqChecks := make([]string, 0, len(reqCheckSet))
	for ct := range reqCheckSet {
		reqChecks = append(reqChecks, ct)
	}
	sort.Strings(reqChecks)

	pairChecks := make(map[string]CheckRecord)
	for _, ch := range in.Checks {
		if in.HeadCommitHash == "" || in.TargetCommitHash == "" {
			continue
		}
		if ch.HeadCommitHash != in.HeadCommitHash || ch.TargetCommitHash != in.TargetCommitHash {
			continue
		}
		pairChecks[ch.CheckType] = ch
	}

	allCheckTypesSet := make(map[string]struct{}, len(reqChecks)+len(pairChecks))
	for _, ct := range reqChecks {
		allCheckTypesSet[ct] = struct{}{}
	}
	for ct := range pairChecks {
		allCheckTypesSet[ct] = struct{}{}
	}
	allCheckTypes := make([]string, 0, len(allCheckTypesSet))
	for ct := range allCheckTypesSet {
		allCheckTypes = append(allCheckTypes, ct)
	}
	sort.Strings(allCheckTypes)

	passedChecks := make([]string, 0, len(reqChecks))
	unresolvedChecks := make([]string, 0)
	failedChecks := make([]string, 0)
	totalCritical := 0

	for _, ct := range allCheckTypes {
		ch, ok := pairChecks[ct]
		if !ok {
			unresolvedChecks = append(unresolvedChecks, ct)
			continue
		}
		if ch.CriticalCount > 0 {
			totalCritical += ch.CriticalCount
		}
		switch ch.Status {
		case "passed":
			if ch.CriticalCount > 0 {
				failedChecks = append(failedChecks, ct)
			} else {
				passedChecks = append(passedChecks, ct)
			}
		case "failed", "error":
			failedChecks = append(failedChecks, ct)
		default:
			unresolvedChecks = append(unresolvedChecks, ct)
		}
	}

	g4 := Gate4Result{
		Passed:            len(unresolvedChecks) == 0 && len(failedChecks) == 0 && totalCritical == 0,
		RequiredChecks:    reqChecks,
		PassedChecks:      passedChecks,
		UnresolvedChecks:  unresolvedChecks,
		FailedChecks:      failedChecks,
		TotalCriticalHits: totalCritical,
	}
	if len(unresolvedChecks) > 0 {
		failures = append(failures, GateFailure{
			Gate:   GateChecks,
			Code:   GateCodeChecksUnresolved,
			Detail: fmt.Sprintf("verificaciones sin resolver para el par vigente: %s", strings.Join(unresolvedChecks, ", ")),
		})
	}
	if len(failedChecks) > 0 {
		failures = append(failures, GateFailure{
			Gate:   GateChecks,
			Code:   GateCodeChecksFailed,
			Detail: fmt.Sprintf("verificaciones fallidas: %s", strings.Join(failedChecks, ", ")),
		})
	}
	if totalCritical > 0 {
		failures = append(failures, GateFailure{
			Gate:   GateChecks,
			Code:   GateCodeCheckCriticalViolation,
			Detail: fmt.Sprintf("se detectaron %d hallazgo(s) crítico(s) en las verificaciones", totalCritical),
		})
	}

	if failures == nil {
		failures = []GateFailure{}
	}

	return MergeGatesReport{
		ReadyToMerge: g1.Passed && g2.Passed && g3.Passed && g4.Passed,
		Gate1:        g1,
		Gate2:        g2,
		Gate3:        g3,
		Gate4:        g4,
		FailedGates:  failures,
	}
}

func writeUint64(h hash.Hash, v uint64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	_, _ = h.Write(buf[:])
}

func writeField(h hash.Hash, s string) {
	writeUint64(h, uint64(len(s)))
	_, _ = h.Write([]byte(s))
}

func writeNonNegInt(h hash.Hash, v int) {
	if v < 0 {
		writeUint64(h, 0)
		return
	}
	writeUint64(h, uint64(v))
}

// HashGateAttestationV1 calcula el SHA-256 canónico hex de la atestación de Merge Gates (v1),
// invariante ante el orden de entrada de citas, aprobaciones y checks.
func HashGateAttestationV1(payload GateAttestationPayload) (string, error) {
	if payload.Version != gateAttestVersion {
		return "", newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("versión de atestación no soportada: %q", payload.Version), nil)
	}
	if strings.TrimSpace(payload.OrganizationID) == "" || strings.TrimSpace(payload.RepoID) == "" || strings.TrimSpace(payload.PRID) == "" {
		return "", newDomainError(ErrCodeInvalidRequest, "organization_id, repo_id y pr_id son obligatorios en la atestación", nil)
	}
	if payload.PRNumber < 1 {
		return "", newDomainError(ErrCodeInvalidRequest, "pr_number debe ser >= 1 en la atestación", nil)
	}
	for name, val := range map[string]string{
		"source_head_hash":      payload.SourceHeadHash,
		"target_head_hash":      payload.TargetHeadHash,
		"lca_commit_hash":       payload.LCACommitHash,
		"merged_repo_tree_hash": payload.MergedRepoTreeHash,
	} {
		if !hex64Re.MatchString(val) {
			return "", newDomainError(ErrCodeInvalidRequest, fmt.Sprintf("%s debe ser SHA-256 hex de 64 caracteres", name), nil)
		}
	}
	if len(payload.Approvals) == 0 {
		return "", newDomainError(ErrCodeInvalidRequest, "la atestación requiere al menos una aprobación humana", nil)
	}
	if len(payload.Checks) == 0 {
		return "", newDomainError(ErrCodeInvalidRequest, "la atestación requiere al menos una verificación", nil)
	}

	citations := make([]AttestedCitation, len(payload.Citations))
	copy(citations, payload.Citations)
	sort.Slice(citations, func(i, j int) bool {
		a, b := citations[i], citations[j]
		if a.TargetKey != b.TargetKey {
			return a.TargetKey < b.TargetKey
		}
		if a.EvidenceID != b.EvidenceID {
			return a.EvidenceID < b.EvidenceID
		}
		return a.EvidenceSHA256 < b.EvidenceSHA256
	})

	approvals := make([]AttestedApproval, len(payload.Approvals))
	copy(approvals, payload.Approvals)
	sort.Slice(approvals, func(i, j int) bool {
		a, b := approvals[i], approvals[j]
		if a.ReviewerID != b.ReviewerID {
			return a.ReviewerID < b.ReviewerID
		}
		if a.CommitHash != b.CommitHash {
			return a.CommitHash < b.CommitHash
		}
		if a.Role != b.Role {
			return a.Role < b.Role
		}
		return a.CreatedAtRFC3339 < b.CreatedAtRFC3339
	})

	checks := make([]AttestedCheck, len(payload.Checks))
	copy(checks, payload.Checks)
	sort.Slice(checks, func(i, j int) bool {
		a, b := checks[i], checks[j]
		if a.CheckType != b.CheckType {
			return a.CheckType < b.CheckType
		}
		if a.Status != b.Status {
			return a.Status < b.Status
		}
		if a.CriticalCount != b.CriticalCount {
			return a.CriticalCount < b.CriticalCount
		}
		return a.WarningCount < b.WarningCount
	})

	h := sha256.New()
	writeField(h, gateAttestDomain)
	writeField(h, payload.Version)
	writeField(h, payload.OrganizationID)
	writeField(h, payload.RepoID)
	writeField(h, payload.PRID)
	writeNonNegInt(h, int(payload.PRNumber))
	writeField(h, payload.SourceHeadHash)
	writeField(h, payload.TargetHeadHash)
	writeField(h, payload.LCACommitHash)
	writeField(h, payload.MergedRepoTreeHash)

	writeNonNegInt(h, len(citations))
	for _, c := range citations {
		writeField(h, c.TargetKey)
		writeField(h, c.EvidenceID)
		writeField(h, c.EvidenceSHA256)
	}

	writeNonNegInt(h, len(approvals))
	for _, a := range approvals {
		writeField(h, a.ReviewerID)
		writeField(h, a.CommitHash)
		writeField(h, a.Role)
		writeField(h, a.CreatedAtRFC3339)
	}

	writeNonNegInt(h, len(checks))
	for _, ch := range checks {
		writeField(h, ch.CheckType)
		writeField(h, ch.Status)
		writeNonNegInt(h, ch.CriticalCount)
		writeNonNegInt(h, ch.WarningCount)
	}

	return hex.EncodeToString(h.Sum(nil)), nil
}
