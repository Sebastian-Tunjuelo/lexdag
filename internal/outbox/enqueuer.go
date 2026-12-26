package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// DBEnqueuer implementa Enqueuer sobre transacciones PostgreSQL existentes.
type DBEnqueuer struct {
	notifier Notifier
}

// NewEnqueuer crea un encolador transaccional conectado opcionalmente a un Notifier.
func NewEnqueuer(notifier Notifier) *DBEnqueuer {
	return &DBEnqueuer{notifier: notifier}
}

func validateEnqueueRequest(req EnqueueRequest) (jobType, dedupeKey, payloadJSON string, maxAttempts int32, err error) {
	if req.OrganizationID == uuid.Nil {
		return "", "", "", 0, errors.New("outbox: organization_id es obligatorio")
	}
	jobType = strings.TrimSpace(req.JobType)
	if jobType == "" {
		return "", "", "", 0, errors.New("outbox: job_type es obligatorio")
	}
	dedupeKey = strings.TrimSpace(req.DedupeKey)
	if dedupeKey == "" || len([]rune(dedupeKey)) > maxDedupeKeyRunes {
		return "", "", "", 0, fmt.Errorf("outbox: dedupe_key debe tener entre 1 y %d caracteres", maxDedupeKeyRunes)
	}
	payloadJSON = strings.TrimSpace(req.PayloadJSON)
	if payloadJSON == "" {
		payloadJSON = "{}"
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payloadJSON), &obj); err != nil || obj == nil {
		return "", "", "", 0, errors.New("outbox: payload_json debe ser un objeto JSON válido")
	}
	maxAttempts = req.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = DefaultMaxAttempts
	}
	if maxAttempts < 1 || maxAttempts > 20 {
		return "", "", "", 0, fmt.Errorf("outbox: max_attempts (%d) debe estar entre 1 y 20", maxAttempts)
	}
	return jobType, dedupeKey, payloadJSON, maxAttempts, nil
}

// EnqueueTx inserta un trabajo en outbox_jobs de forma idempotente dentro de la transacción actual.
// Si ya existe un trabajo con la misma clave (organization_id, dedupe_key), no lo duplica ni lo reinicia.
func (e *DBEnqueuer) EnqueueTx(ctx context.Context, q *db.Queries, req EnqueueRequest, now time.Time) (EnqueueResult, error) {
	if q == nil {
		return EnqueueResult{}, errors.New("outbox: queries nulo en EnqueueTx")
	}
	jobType, dedupeKey, payloadJSON, maxAttempts, err := validateEnqueueRequest(req)
	if err != nil {
		return EnqueueResult{}, err
	}
	ts := pgtype.Timestamptz{Time: now.UTC().Truncate(time.Microsecond), Valid: true}

	row, err := q.EnqueueOutboxJob(ctx, db.EnqueueOutboxJobParams{
		ID:             newUUIDv7(),
		OrganizationID: req.OrganizationID,
		JobType:        jobType,
		DedupeKey:      dedupeKey,
		PayloadJson:    payloadJSON,
		MaxAttempts:    maxAttempts,
		RunAfter:       ts,
		NowAt:          ts,
	})
	if err == nil {
		return EnqueueResult{
			JobID:    row.ID,
			Enqueued: true,
		}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return EnqueueResult{}, fmt.Errorf("outbox: error al encolar trabajo: %w", err)
	}

	existing, getErr := q.GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
		OrganizationID: req.OrganizationID,
		DedupeKey:      dedupeKey,
	})
	if getErr != nil {
		return EnqueueResult{}, fmt.Errorf("outbox: error al consultar trabajo existente tras conflicto: %w", getErr)
	}
	alreadyRunning := existing.Status == StatusProcessing &&
		existing.LeaseExpiresAt.Valid &&
		existing.LeaseExpiresAt.Time.After(ts.Time)

	return EnqueueResult{
		JobID:          existing.ID,
		Enqueued:       false,
		AlreadyRunning: alreadyRunning,
	}, nil
}

// RequeueTx reencola explícitamente un trabajo para ejecución inmediata (usado por POST .../checks/retry).
// Respeta cualquier fila en processing con lease vigente; adelanta run_after en pending preservando attempt_count;
// y revive dead_letter, completed o processing con lease expirado reiniciando attempt_count a 0.
func (e *DBEnqueuer) RequeueTx(ctx context.Context, q *db.Queries, req EnqueueRequest, now time.Time) (EnqueueResult, error) {
	if q == nil {
		return EnqueueResult{}, errors.New("outbox: queries nulo en RequeueTx")
	}
	jobType, dedupeKey, payloadJSON, maxAttempts, err := validateEnqueueRequest(req)
	if err != nil {
		return EnqueueResult{}, err
	}
	ts := pgtype.Timestamptz{Time: now.UTC().Truncate(time.Microsecond), Valid: true}

	row, err := q.RequeueOutboxJob(ctx, db.RequeueOutboxJobParams{
		ID:             newUUIDv7(),
		OrganizationID: req.OrganizationID,
		JobType:        jobType,
		DedupeKey:      dedupeKey,
		PayloadJson:    payloadJSON,
		MaxAttempts:    maxAttempts,
		NowAt:          ts,
	})
	if err == nil {
		return EnqueueResult{
			JobID:    row.ID,
			Enqueued: true,
		}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return EnqueueResult{}, fmt.Errorf("outbox: error al reencolar trabajo: %w", err)
	}

	existing, getErr := q.GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
		OrganizationID: req.OrganizationID,
		DedupeKey:      dedupeKey,
	})
	if getErr != nil {
		return EnqueueResult{}, fmt.Errorf("outbox: error al consultar trabajo activo tras RequeueTx: %w", getErr)
	}
	return EnqueueResult{
		JobID:          existing.ID,
		Enqueued:       false,
		AlreadyRunning: true,
	}, nil
}

// Notify despierta de forma no bloqueante al worker pool asociado.
func (e *DBEnqueuer) Notify() {
	if e != nil && e.notifier != nil {
		e.notifier.Notify()
	}
}
