package auth

import (
	"fmt"
	"net/http"
)

// Códigos estables de error usados por internal/auth (docs/ARQUITECTURA.md §7).
const (
	ErrCodeUnauthorized        = "UNAUTHORIZED"
	ErrCodeForbidden           = "FORBIDDEN"
	ErrCodeAgentActionForb     = "AGENT_ACTION_FORBIDDEN"
	ErrCodeHumanSessionReq     = "HUMAN_SESSION_REQUIRED"
	ErrCodeResourceNotFound    = "RESOURCE_NOT_FOUND"
	ErrCodeInvalidRequest      = "INVALID_REQUEST"
	ErrCodeValidationError     = "VALIDATION_ERROR"
	ErrCodeConflict            = "CONFLICT"
	ErrCodeServiceUnavailable  = "SERVICE_UNAVAILABLE"
	ErrCodeInternalError       = "INTERNAL_ERROR"
)

// Error representa un error de autenticación/autorización con estado HTTP y código estable.
type Error struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

// Error implementa la interfaz error.
func (e *Error) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap permite inspeccionar la causa subyacente con errors.Is / errors.As.
func (e *Error) Unwrap() error {
	return e.Cause
}

// Is compara *Error por código estable.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	if !ok || t == nil {
		return false
	}
	return e.Code == t.Code
}

var (
	// ErrHasherBusy indica saturación del semáforo Argon2id o vencimiento del timeout de espera.
	ErrHasherBusy = &Error{
		Status:  http.StatusServiceUnavailable,
		Code:    ErrCodeServiceUnavailable,
		Message: "el servicio de autenticación está temporalmente ocupado; intente nuevamente",
	}
	// ErrUnauthorized indica credenciales ausentes, inválidas, expiradas o revocadas.
	ErrUnauthorized = &Error{
		Status:  http.StatusUnauthorized,
		Code:    ErrCodeUnauthorized,
		Message: "credenciales inválidas o sesión expirada",
	}
	// ErrNotFound indica recurso inexistente o fuera de la organización (anti-IDOR).
	ErrNotFound = &Error{
		Status:  http.StatusNotFound,
		Code:    ErrCodeResourceNotFound,
		Message: "recurso no encontrado",
	}
	// ErrConflict indica conflicto de estado o unicidad.
	ErrConflict = &Error{
		Status:  http.StatusConflict,
		Code:    ErrCodeConflict,
		Message: "conflicto con el estado actual del recurso",
	}
)

func newError(status int, code, msg string, cause error) *Error {
	return &Error{
		Status:  status,
		Code:    code,
		Message: msg,
		Cause:   cause,
	}
}
