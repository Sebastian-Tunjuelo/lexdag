package pr

import (
	"errors"
	"net/http"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/jackc/pgx/v5/pgconn"
)

const pgUniqueViolationCode = "23505"

// Error representa un error tipado del servicio de PRs con código estable, estado HTTP
// y extensiones opcionales RFC 9457 (conflicts y failed_gates).
type Error struct {
	Status      int
	Code        string
	Message     string
	Conflicts   []dag.TreeConflict
	FailedGates []governance.GateFailure
	Cause       error
}

// Error implementa la interfaz error.
func (e *Error) Error() string {
	return e.Message
}

// Unwrap permite inspeccionar la causa subyacente con errors.Is / errors.As.
func (e *Error) Unwrap() error {
	return e.Cause
}

func newError(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

func errValidation(msg string) *Error {
	return newError(http.StatusUnprocessableEntity, "VALIDATION_ERROR", msg)
}

func errNotFound(msg string) *Error {
	return newError(http.StatusNotFound, "RESOURCE_NOT_FOUND", msg)
}

func errConflict(msg string) *Error {
	return newError(http.StatusConflict, "CONFLICT", msg)
}

func errNonFastForward(msg string) *Error {
	return newError(http.StatusConflict, "NON_FAST_FORWARD", msg)
}

func errForbidden(msg string) *Error {
	return newError(http.StatusForbidden, "FORBIDDEN", msg)
}

func errAgentForbidden(msg string) *Error {
	return newError(http.StatusForbidden, "AGENT_ACTION_FORBIDDEN", msg)
}

func errHumanSessionRequired(msg string) *Error {
	return newError(http.StatusForbidden, "HUMAN_SESSION_REQUIRED", msg)
}

func errMergeConflict(msg string, conflicts []dag.TreeConflict) *Error {
	return &Error{
		Status:    http.StatusConflict,
		Code:      dag.ErrCodeMergeConflict,
		Message:   msg,
		Conflicts: conflicts,
	}
}

func errMergeGateBlocked(msg string, failed []governance.GateFailure) *Error {
	return &Error{
		Status:      http.StatusUnprocessableEntity,
		Code:        "MERGE_GATE_BLOCKED",
		Message:     msg,
		FailedGates: failed,
	}
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode
}

func mapDomainError(err error) error {
	if err == nil {
		return nil
	}
	var parseErr *clause.ParseError
	if errors.As(err, &parseErr) {
		status := http.StatusBadRequest
		if parseErr.Code == clause.ErrCodeDanglingClauseReference {
			status = http.StatusUnprocessableEntity
		}
		return &Error{
			Status:  status,
			Code:    parseErr.Code,
			Message: parseErr.Message,
			Cause:   err,
		}
	}
	var domErr *dag.DomainError
	if errors.As(err, &domErr) {
		status := http.StatusBadRequest
		switch domErr.Code {
		case dag.ErrCodeMultipleLCADetected, dag.ErrCodeNoCommonAncestor, dag.ErrCodeMergeConflict:
			status = http.StatusConflict
		case dag.ErrCodeMaxHeadingDepthExceeded, dag.ErrCodeInvalidCommitGraph:
			status = http.StatusUnprocessableEntity
		}
		return &Error{
			Status:  status,
			Code:    domErr.Code,
			Message: domErr.Message,
			Cause:   err,
		}
	}
	var govErr *governance.DomainError
	if errors.As(err, &govErr) {
		status := http.StatusForbidden
		switch govErr.Code {
		case governance.ErrCodeInvalidRequest, dag.ErrCodeInvalidCommitGraph:
			status = http.StatusUnprocessableEntity
		}
		return &Error{
			Status:  status,
			Code:    govErr.Code,
			Message: govErr.Message,
			Cause:   err,
		}
	}
	return err
}
