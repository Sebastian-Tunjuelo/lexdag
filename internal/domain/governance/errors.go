package governance

import "fmt"

// Códigos de error estables del dominio de gobernanza (docs/ARQUITECTURA.md §7).
const (
	ErrCodeAgentActionForbidden = "AGENT_ACTION_FORBIDDEN"
	ErrCodeHumanSessionRequired = "HUMAN_SESSION_REQUIRED"
	ErrCodeForbidden            = "FORBIDDEN"
	ErrCodeInvalidRequest       = "INVALID_REQUEST"
)

// DomainError representa un error tipado y puro del paquete governance con código estable.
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
