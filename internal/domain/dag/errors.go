package dag

import (
	"fmt"
	"regexp"
)

const (
	// HashVersionV1 identifica el esquema de hashing canónico v1 (ADR-0001).
	HashVersionV1 = "v1"

	// Códigos de error estables (docs/ARQUITECTURA.md §7).
	ErrCodeUnsupportedTermUnit     = "UNSUPPORTED_TERM_UNIT"
	ErrCodeInvalidRulesFile        = "INVALID_RULES_FILE"
	ErrCodeInvalidSignature        = "INVALID_SIGNATURE"
	ErrCodeInvalidDocKey           = "INVALID_DOC_KEY"
	ErrCodeMaxHeadingDepthExceeded = "MAX_HEADING_DEPTH_EXCEEDED"
	ErrCodeMultipleLCADetected     = "MULTIPLE_LCA_DETECTED"
	ErrCodeMergeConflict           = "MERGE_CONFLICT"
	ErrCodeNoCommonAncestor        = "NO_COMMON_ANCESTOR"
	ErrCodeInvalidCommitGraph      = "INVALID_COMMIT_GRAPH"

	// Constantes para hallazgos de evaluación de reglas interdocumento.
	RuleSeverityCritical     = "critical"
	RuleFindingCodeViolation = "TERM_RULE_VIOLATION"
)

var validIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// DomainError representa un error tipado del paquete dag con código estable.
type DomainError struct {
	Code    string
	Message string
	Cause   error
}

// Error implementa la interfaz error.
func (e *DomainError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap permite inspeccionar la causa subyacente con errors.Is / errors.As.
func (e *DomainError) Unwrap() error {
	return e.Cause
}

// Is compara errores *DomainError por su código estable.
func (e *DomainError) Is(target error) bool {
	t, ok := target.(*DomainError)
	if !ok || t == nil {
		return false
	}
	return e.Code == t.Code
}

func newDomainError(code, msg string, cause error) *DomainError {
	return &DomainError{
		Code:    code,
		Message: msg,
		Cause:   cause,
	}
}
