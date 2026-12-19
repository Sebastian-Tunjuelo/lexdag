package clause

import "fmt"

// Códigos de error estables (docs/ARQUITECTURA.md §7).
const (
	ErrCodeInvalidFrontmatter      = "INVALID_FRONTMATTER"
	ErrCodeMissingRequiredMetadata = "MISSING_REQUIRED_METADATA"
	ErrCodeInvalidDocKey           = "INVALID_DOC_KEY"
	ErrCodeMissingClauseID         = "MISSING_CLAUSE_ID"
	ErrCodeInvalidClauseID         = "INVALID_CLAUSE_ID"
	ErrCodeEmptyHeading            = "EMPTY_HEADING"
	ErrCodeDuplicateClauseID       = "DUPLICATE_CLAUSE_ID"
	ErrCodeSetextHeadingForbidden  = "SETEXT_HEADING_FORBIDDEN"
	ErrCodeNestedHeadingForbidden  = "NESTED_HEADING_FORBIDDEN"
	ErrCodeRawHTMLForbidden        = "RAW_HTML_FORBIDDEN"
	ErrCodeUnsafeLinkScheme        = "UNSAFE_LINK_SCHEME"
	ErrCodeDanglingClauseReference = "DANGLING_CLAUSE_REFERENCE"
)

// ParseError representa un error tipado del parser o formateador con código estable.
type ParseError struct {
	Code    string
	Message string
	Cause   error
}

// Error implementa la interfaz error.
func (e *ParseError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap permite inspeccionar la causa subyacente con errors.Is / errors.As.
func (e *ParseError) Unwrap() error {
	return e.Cause
}

// Is compara errores *ParseError por su código estable.
func (e *ParseError) Is(target error) bool {
	t, ok := target.(*ParseError)
	if !ok {
		return false
	}
	return e.Code == t.Code
}

func newParseError(code, msg string, cause error) *ParseError {
	return &ParseError{
		Code:    code,
		Message: msg,
		Cause:   cause,
	}
}
