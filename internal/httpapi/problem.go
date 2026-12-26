package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/clause"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/pr"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/rag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/danielgtaylor/huma/v2"
)

// TreeConflictDetail representa un conflicto individual en la extensión RFC 9457 conflicts[].
type TreeConflictDetail struct {
	DocKey string `json:"doc_key" doc:"Documento afectado (vacío si es .lexdag/rules.yaml)."`
	Kind   string `json:"kind" doc:"Tipo de conflicto 3-way merge."`
	Target string `json:"target" doc:"Clave objetivo en conflicto."`
	Base   string `json:"base" doc:"Valor en ancestro común LCA."`
	Ours   string `json:"ours" doc:"Valor en nuestra rama."`
	Theirs string `json:"theirs" doc:"Valor en rama remota (main)."`
}

// GateFailureDetail representa un bloqueo individual en la extensión RFC 9457 failed_gates[].
type GateFailureDetail struct {
	Gate   string `json:"gate" doc:"Compuerta que bloqueó la fusión."`
	Code   string `json:"code" doc:"Código estable del motivo de bloqueo."`
	Detail string `json:"detail" doc:"Descripción en español del bloqueo."`
}

// ProblemDetails implementa el modelo RFC 9457 (application/problem+json) con campo estable code.
type ProblemDetails struct {
	Type        string               `json:"type" format:"uri" default:"about:blank" doc:"URI de referencia al tipo de error."`
	Title       string               `json:"title" doc:"Resumen breve del problema HTTP."`
	Status      int                  `json:"status" doc:"Código de estado HTTP."`
	Detail      string               `json:"detail" doc:"Explicación en español específica de esta ocurrencia."`
	Instance    string               `json:"instance,omitempty" doc:"Identificador de la instancia del error."`
	Code        string               `json:"code" doc:"Código estable UPPER_SNAKE_CASE según docs/ARQUITECTURA.md §7."`
	Errors      []*huma.ErrorDetail  `json:"errors" doc:"Lista opcional de detalles individuales."`
	Conflicts   []TreeConflictDetail `json:"conflicts,omitempty" doc:"Conflictos 3-way merge (solo en 409 MERGE_CONFLICT)."`
	FailedGates []GateFailureDetail  `json:"failed_gates,omitempty" doc:"Compuertas bloqueadas (solo en 422 MERGE_GATE_BLOCKED)."`
}

// Error implementa la interfaz error.
func (p *ProblemDetails) Error() string {
	return p.Detail
}

// GetStatus implementa huma.StatusError.
func (p *ProblemDetails) GetStatus() int {
	return p.Status
}

// ContentType fuerza application/problem+json para respuestas de error JSON (RFC 9457).
func (p *ProblemDetails) ContentType(ct string) string {
	if ct == "application/json" {
		return "application/problem+json"
	}
	return ct
}

var registerHumaErrorOnce sync.Once

// InstallHumaErrorFactory reemplaza huma.NewError una única vez (seguro bajo -race).
func InstallHumaErrorFactory() {
	registerHumaErrorOnce.Do(func() {
		huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
			details := make([]*huma.ErrorDetail, 0, len(errs))
			for _, err := range errs {
				if err == nil {
					continue
				}
				if converted, ok := err.(huma.ErrorDetailer); ok {
					details = append(details, converted.ErrorDetail())
					continue
				}
				details = append(details, &huma.ErrorDetail{Message: err.Error()})
			}
			title := http.StatusText(status)
			if title == "" {
				title = "Error"
			}
			return &ProblemDetails{
				Type:   "about:blank",
				Title:  title,
				Status: status,
				Detail: msg,
				Code:   codeForStatus(status),
				Errors: details,
			}
		}
	})
}

func codeForStatus(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
		return "INVALID_REQUEST"
	case http.StatusUnauthorized:
		return "UNAUTHORIZED"
	case http.StatusForbidden:
		return "FORBIDDEN"
	case http.StatusNotFound:
		return "RESOURCE_NOT_FOUND"
	case http.StatusConflict:
		return "CONFLICT"
	case http.StatusUnprocessableEntity:
		return "VALIDATION_ERROR"
	case http.StatusTooManyRequests:
		return "RATE_LIMIT_EXCEEDED"
	case http.StatusServiceUnavailable:
		return "SERVICE_UNAVAILABLE"
	default:
		return "INTERNAL_ERROR"
	}
}

// NewProblem construye un ProblemDetails RFC 9457 con código estable y mensaje en español.
func NewProblem(status int, code, detail string) *ProblemDetails {
	title := http.StatusText(status)
	if title == "" {
		title = "Error"
	}
	if code == "" {
		code = codeForStatus(status)
	}
	return &ProblemDetails{
		Type:   "about:blank",
		Title:  title,
		Status: status,
		Detail: detail,
		Code:   code,
		Errors: []*huma.ErrorDetail{},
	}
}

// MapError traduce errores de auth, governance, storage y HTTP a ProblemDetails sin filtrar trazas internas.
func MapError(err error) *ProblemDetails {
	if err == nil {
		return nil
	}
	var pd *ProblemDetails
	if errors.As(err, &pd) {
		return pd
	}
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		return NewProblem(http.StatusRequestEntityTooLarge, "INVALID_REQUEST", "el cuerpo de la petición excede el tamaño máximo permitido")
	}
	var prErr *pr.Error
	if errors.As(err, &prErr) {
		pd := NewProblem(prErr.Status, prErr.Code, prErr.Message)
		if len(prErr.Conflicts) > 0 {
			pd.Conflicts = make([]TreeConflictDetail, 0, len(prErr.Conflicts))
			for _, c := range prErr.Conflicts {
				pd.Conflicts = append(pd.Conflicts, TreeConflictDetail{
					DocKey: c.DocKey,
					Kind:   string(c.Kind),
					Target: c.Target,
					Base:   c.Base,
					Ours:   c.Ours,
					Theirs: c.Theirs,
				})
			}
		}
		if len(prErr.FailedGates) > 0 {
			pd.FailedGates = make([]GateFailureDetail, 0, len(prErr.FailedGates))
			for _, fg := range prErr.FailedGates {
				pd.FailedGates = append(pd.FailedGates, GateFailureDetail{
					Gate:   fg.Gate,
					Code:   fg.Code,
					Detail: fg.Detail,
				})
			}
		}
		return pd
	}
	var evErr *evidence.Error
	if errors.As(err, &evErr) {
		return NewProblem(evErr.Status, evErr.Code, evErr.Message)
	}
	var repoErr *repo.Error
	if errors.As(err, &repoErr) {
		return NewProblem(repoErr.Status, repoErr.Code, repoErr.Message)
	}
	var parseErr *clause.ParseError
	if errors.As(err, &parseErr) {
		status := http.StatusBadRequest
		if parseErr.Code == clause.ErrCodeDanglingClauseReference {
			status = http.StatusUnprocessableEntity
		}
		return NewProblem(status, parseErr.Code, parseErr.Message)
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
		return NewProblem(status, domErr.Code, domErr.Message)
	}
	var authErr *auth.Error
	if errors.As(err, &authErr) {
		return NewProblem(authErr.Status, authErr.Code, authErr.Message)
	}
	var govErr *governance.DomainError
	if errors.As(err, &govErr) {
		status := http.StatusForbidden
		if govErr.Code == governance.ErrCodeInvalidRequest {
			status = http.StatusBadRequest
		}
		return NewProblem(status, govErr.Code, govErr.Message)
	}
	if errors.Is(err, rag.ErrInvalidInput) {
		return NewProblem(http.StatusUnprocessableEntity, "VALIDATION_ERROR", err.Error())
	}
	if errors.Is(err, rag.ErrRepoNotFound) || errors.Is(err, rag.ErrBranchNotFound) {
		return NewProblem(http.StatusNotFound, "RESOURCE_NOT_FOUND", err.Error())
	}
	if errors.Is(err, rag.ErrProviderUnavailable) {
		return NewProblem(http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE", "el proveedor de IA no está disponible temporalmente")
	}
	if errors.Is(err, postgres.ErrNotFound) {
		return NewProblem(http.StatusNotFound, "RESOURCE_NOT_FOUND", "recurso no encontrado")
	}
	return NewProblem(http.StatusInternalServerError, "INTERNAL_ERROR", "error interno del servidor")
}

// WriteProblem serializa ProblemDetails como application/problem+json.
func WriteProblem(w http.ResponseWriter, p *ProblemDetails) {
	if p == nil {
		return
	}
	if p.Errors == nil {
		p.Errors = []*huma.ErrorDetail{}
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}
