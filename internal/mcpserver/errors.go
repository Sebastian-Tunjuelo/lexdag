package mcpserver

import (
	"errors"
	"fmt"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/apiclient"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ToolError transporta errores de negocio/validación con código estable UPPER_SNAKE_CASE.
type ToolError struct {
	Code    string
	Message string
	Cause   error
}

// Error implementa la interfaz error.
func (e *ToolError) Error() string {
	if e.Code == "" {
		return e.Message
	}
	return fmt.Sprintf("[%s] %s", e.Code, e.Message)
}

// Unwrap expone la causa subyacente para errors.Is / errors.As.
func (e *ToolError) Unwrap() error {
	return e.Cause
}

func newToolError(code, msg string, cause error) *ToolError {
	return &ToolError{
		Code:    code,
		Message: msg,
		Cause:   cause,
	}
}

func toolErrorResult(err error) *mcp.CallToolResult {
	var te *ToolError
	if !errors.As(err, &te) {
		te = mapServiceError(err)
	}
	code := te.Code
	if code == "" {
		code = "INTERNAL_ERROR"
	}
	msg := te.Message
	if msg == "" {
		msg = "error al procesar la solicitud"
	}
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: fmt.Sprintf("[%s] %s", code, msg)},
		},
	}
}

func isNotFoundToolError(err error) bool {
	var te *ToolError
	if errors.As(err, &te) {
		return te.Code == "RESOURCE_NOT_FOUND"
	}
	mapped := mapServiceError(err)
	return mapped.Code == "RESOURCE_NOT_FOUND"
}

func isInvalidArgsToolError(err error) bool {
	var te *ToolError
	if errors.As(err, &te) {
		return te.Code == "INVALID_ARGUMENTS"
	}
	mapped := mapServiceError(err)
	return mapped.Code == "INVALID_ARGUMENTS"
}

func mapServiceError(err error) *ToolError {
	if err == nil {
		return nil
	}
	var te *ToolError
	if errors.As(err, &te) {
		return te
	}
	var apiErr *apiclient.APIError
	if errors.As(err, &apiErr) {
		code := apiErr.Code
		if code == "" {
			code = "INTERNAL_ERROR"
		}
		detail := apiErr.Detail
		if detail == "" {
			detail = fmt.Sprintf("error HTTP %d del servidor", apiErr.Status)
		}
		return newToolError(code, detail, apiErr)
	}
	var localErr *apiclient.LocalError
	if errors.As(err, &localErr) {
		code := localErr.Code
		if code == "" {
			code = "INTERNAL_ERROR"
		}
		return newToolError(code, localErr.Message, localErr)
	}
	var prErr *pr.Error
	if errors.As(err, &prErr) {
		return newToolError(prErr.Code, prErr.Message, prErr)
	}
	var evErr *evidence.Error
	if errors.As(err, &evErr) {
		return newToolError(evErr.Code, evErr.Message, evErr)
	}
	var repoErr *repo.Error
	if errors.As(err, &repoErr) {
		return newToolError(repoErr.Code, repoErr.Message, repoErr)
	}
	var parseErr *clause.ParseError
	if errors.As(err, &parseErr) {
		return newToolError(parseErr.Code, parseErr.Message, parseErr)
	}
	var domErr *dag.DomainError
	if errors.As(err, &domErr) {
		return newToolError(domErr.Code, domErr.Message, domErr)
	}
	var authErr *auth.Error
	if errors.As(err, &authErr) {
		return newToolError(authErr.Code, authErr.Message, authErr)
	}
	var govErr *governance.DomainError
	if errors.As(err, &govErr) {
		return newToolError(govErr.Code, govErr.Message, govErr)
	}
	if errors.Is(err, rag.ErrInvalidInput) {
		return newToolError("VALIDATION_ERROR", err.Error(), err)
	}
	if errors.Is(err, rag.ErrRepoNotFound) || errors.Is(err, rag.ErrBranchNotFound) {
		return newToolError("RESOURCE_NOT_FOUND", "recurso no encontrado", err)
	}
	if errors.Is(err, rag.ErrProviderUnavailable) {
		return newToolError("SERVICE_UNAVAILABLE", "el proveedor de IA no está disponible temporalmente", err)
	}
	if errors.Is(err, postgres.ErrNotFound) {
		return newToolError("RESOURCE_NOT_FOUND", "recurso no encontrado", err)
	}
	return newToolError("INTERNAL_ERROR", "error interno del servidor", err)
}
