package apiclient

import (
	"fmt"
	"strings"
)

const (
	// ErrCodeInsecureTransport indica intento de enviar credenciales por HTTP fuera de loopback sin opt-in.
	ErrCodeInsecureTransport = "INSECURE_TRANSPORT"
	// ErrCodeNetworkError indica un error de red, TLS o respuesta HTTP inesperada.
	ErrCodeNetworkError = "NETWORK_ERROR"
	// ErrCodeHashMismatch indica discrepancia de SHA-256 en descarga o verificación local.
	ErrCodeHashMismatch = "HASH_MISMATCH"
)

// TreeConflictDetail describe un conflicto 3-way merge recibido en RFC 9457 (conflicts[]).
type TreeConflictDetail struct {
	DocKey string `json:"doc_key"`
	Kind   string `json:"kind"`
	Target string `json:"target"`
	Base   string `json:"base"`
	Ours   string `json:"ours"`
	Theirs string `json:"theirs"`
}

// GateFailureDetail describe una compuerta bloqueada recibida en RFC 9457 (failed_gates[]).
type GateFailureDetail struct {
	Gate   string `json:"gate"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// APIError representa una respuesta de error RFC 9457 devuelta por lexdagd.
type APIError struct {
	Status      int
	Code        string
	Detail      string
	RetryAfter  int
	Conflicts   []TreeConflictDetail
	FailedGates []GateFailureDetail
}

// Error implementa la interfaz error.
func (e *APIError) Error() string {
	code := e.Code
	if code == "" {
		code = fmt.Sprintf("HTTP_%d", e.Status)
	}
	if strings.TrimSpace(e.Detail) != "" {
		return fmt.Sprintf("%s (HTTP %d): %s", code, e.Status, e.Detail)
	}
	return fmt.Sprintf("%s (HTTP %d)", code, e.Status)
}

// LocalError representa un fallo local del cliente HTTP (transporte inseguro, red o hash).
type LocalError struct {
	Code    string
	Message string
	Cause   error
}

// Error implementa la interfaz error.
func (e *LocalError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return e.Message
}

// Unwrap expone la causa subyacente para errors.Is / errors.As.
func (e *LocalError) Unwrap() error {
	return e.Cause
}

func newLocalError(code, message string, cause error) *LocalError {
	return &LocalError{
		Code:    code,
		Message: message,
		Cause:   cause,
	}
}
