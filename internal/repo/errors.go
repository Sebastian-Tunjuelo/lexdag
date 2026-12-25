package repo

import (
	"errors"
	"net/http"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/jackc/pgx/v5/pgconn"
)

const pgUniqueViolationCode = "23505"

// Error representa un error tipado del servicio de repositorios con código estable y estado HTTP.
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

func newError(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}

func errInvalidSignature(msg string) *Error {
	return newError(http.StatusBadRequest, dag.ErrCodeInvalidSignature, msg)
}

func errDuplicateDocKey(msg string) *Error {
	return newError(http.StatusBadRequest, "DUPLICATE_DOC_KEY", msg)
}

func errInvalidRulesFile(msg string) *Error {
	return newError(http.StatusBadRequest, dag.ErrCodeInvalidRulesFile, msg)
}

func errProtectedBranch(msg string) *Error {
	return newError(http.StatusForbidden, "PROTECTED_BRANCH_WRITE_FORBIDDEN", msg)
}

func errAgentForbidden(msg string) *Error {
	return newError(http.StatusForbidden, "AGENT_ACTION_FORBIDDEN", msg)
}

func errForbidden(msg string) *Error {
	return newError(http.StatusForbidden, "FORBIDDEN", msg)
}

func errNotFound(msg string) *Error {
	return newError(http.StatusNotFound, "RESOURCE_NOT_FOUND", msg)
}

func errNonFastForward(msg string) *Error {
	return newError(http.StatusConflict, "NON_FAST_FORWARD", msg)
}

func errConflict(msg string) *Error {
	return newError(http.StatusConflict, "CONFLICT", msg)
}

func errValidation(msg string) *Error {
	return newError(http.StatusUnprocessableEntity, "VALIDATION_ERROR", msg)
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode
}

func mapParseError(err error) error {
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
	return err
}
