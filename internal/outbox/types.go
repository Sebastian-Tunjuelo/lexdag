package outbox

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// StatusPending indica un trabajo listo o esperando backoff para ser reclamado.
	StatusPending = "pending"
	// StatusProcessing indica un trabajo actualmente reclamado con lease activo.
	StatusProcessing = "processing"
	// StatusCompleted indica un trabajo finalizado exitosamente (o descartado limpiamente por obsolescencia).
	StatusCompleted = "completed"
	// StatusDeadLetter indica un trabajo agotado o con error permanente.
	StatusDeadLetter = "dead_letter"

	// JobTypePRCheckRAG identifica la verificación asíncrona de contradicciones RAG sobre un PR.
	JobTypePRCheckRAG = "pr_check_rag"

	DefaultConcurrency     = 2
	DefaultLeaseTTL        = 2 * time.Minute
	DefaultMaxAttempts     = 5
	DefaultBaseBackoff     = 5 * time.Second
	DefaultMaxBackoff      = 5 * time.Minute
	DefaultJitterRatio     = 0.2
	DefaultShutdownTimeout = 5 * time.Second

	AuditActionJobDeadLettered = "outbox.job_dead_lettered"

	maxErrorCodeRunes   = 100
	maxErrorDetailRunes = 500
	maxDedupeKeyRunes   = 300
)

// ErrLeaseLost indica que el worker perdió el lease del trabajo (fencing fallido).
var ErrLeaseLost = errors.New("outbox: lease perdido por fencing")

// PermanentError marca un fallo no recuperable que envía el job directo a dead_letter.
type PermanentError struct {
	Code   string
	Detail string
	Err    error
}

// Error implementa la interfaz error.
func (e *PermanentError) Error() string {
	code := SanitizeErrorCode(e.Code)
	detail := SanitizeErrorDetail(e.Detail)
	if detail == "" {
		return code
	}
	return code + ": " + detail
}

// Unwrap permite inspeccionar el error subyacente con errors.Is / errors.As.
func (e *PermanentError) Unwrap() error {
	return e.Err
}

// Job representa una fila de outbox_jobs reclamada por un worker.
type Job struct {
	ID             uuid.UUID
	OrganizationID uuid.UUID
	JobType        string
	DedupeKey      string
	PayloadJSON    []byte
	AttemptCount   int32
	MaxAttempts    int32
	LockedBy       string
	LeaseExpiresAt time.Time
}

// EnqueueRequest describe un trabajo a insertar o reencolar en outbox_jobs.
type EnqueueRequest struct {
	OrganizationID uuid.UUID
	JobType        string
	DedupeKey      string
	PayloadJSON    string
	MaxAttempts    int32 // 0 -> DefaultMaxAttempts (5)
}

// EnqueueResult informa el resultado de EnqueueTx o RequeueTx.
type EnqueueResult struct {
	JobID          uuid.UUID
	Enqueued       bool
	AlreadyRunning bool
}

// Notifier despierta al worker pool de forma no bloqueante tras confirmar la TX.
type Notifier interface {
	Notify()
}

// Enqueuer encapsula el alta/reencolado transaccional sobre *db.Queries de la TX actual.
type Enqueuer interface {
	EnqueueTx(ctx context.Context, q *db.Queries, req EnqueueRequest, now time.Time) (EnqueueResult, error)
	RequeueTx(ctx context.Context, q *db.Queries, req EnqueueRequest, now time.Time) (EnqueueResult, error)
	Notify()
}

// Handler ejecuta un tipo de trabajo:
// 1. OnStart (opcional): corre dentro de TX tenant con fencing antes de Execute (ej. pr_checks -> running).
// 2. Execute: corre FUERA de TX (puede hacer I/O o lecturas cortas con WithTenantTx) y devuelve applyFn.
// 3. applyFn: corre dentro de la TX tenant atómica junto con CompleteJob (fenced).
// 4. OnDeadLetter (opcional): corre dentro de la TX tenant atómica junto con MarkDeadLetter / Sweep.
type Handler interface {
	OnStart(ctx context.Context, q *db.Queries, job Job, now time.Time) error
	Execute(ctx context.Context, workerPool *pgxpool.Pool, job Job) (applyFn func(ctx context.Context, q *db.Queries, now time.Time) error, err error)
	OnDeadLetter(ctx context.Context, q *db.Queries, job Job, errCode, errDetail string, now time.Time) error
}

// SanitizeErrorCode normaliza un código de error seguro de hasta 100 caracteres.
func SanitizeErrorCode(code string) string {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return "JOB_EXECUTION_FAILED"
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	runes := 0
	for _, r := range trimmed {
		if runes >= maxErrorCodeRunes {
			break
		}
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			b.WriteRune(r)
			runes++
		} else if r == ' ' {
			b.WriteByte('_')
			runes++
		}
	}
	if b.Len() == 0 {
		return "JOB_EXECUTION_FAILED"
	}
	return b.String()
}

// SanitizeErrorDetail colapsa saltos de línea/tabs/control y trunca por runas a 500 caracteres.
func SanitizeErrorDetail(detail string) string {
	if detail == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(detail))
	lastSpace := true
	runes := 0
	for _, r := range detail {
		if runes >= maxErrorDetailRunes {
			break
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
				runes++
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
		runes++
	}
	return strings.TrimSpace(b.String())
}

func newUUIDv7() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.New()
	}
	return id
}
