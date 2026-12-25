package evidence

import "net/http"

// Error representa un error tipado del servicio de evidencias con código estable y estado HTTP.
type Error struct {
	Status  int
	Code    string
	Message string
	Cause   error
}

// Error implementa la interfaz error.
func (e *Error) Error() string {
	return e.Message
}

// Unwrap permite inspeccionar la causa subyacente con errors.Is / errors.As.
func (e *Error) Unwrap() error {
	return e.Cause
}

func newError(status int, code, msg string, cause error) *Error {
	return &Error{Status: status, Code: code, Message: msg, Cause: cause}
}

func errValidation(msg string) *Error {
	return newError(http.StatusUnprocessableEntity, "VALIDATION_ERROR", msg, nil)
}

func errNotFound(msg string) *Error {
	return newError(http.StatusNotFound, "RESOURCE_NOT_FOUND", msg, nil)
}

func errBadRequest(msg string) *Error {
	return newError(http.StatusBadRequest, "INVALID_REQUEST", msg, nil)
}

func errPayloadTooLarge(msg string) *Error {
	return newError(http.StatusRequestEntityTooLarge, "INVALID_REQUEST", msg, nil)
}

func errUnavailable(msg string, cause error) *Error {
	return newError(http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", msg, cause)
}

func errInternal(msg string, cause error) *Error {
	return newError(http.StatusInternalServerError, "INTERNAL_ERROR", msg, cause)
}
