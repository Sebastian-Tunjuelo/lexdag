package outbox

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	outboxInstrumentationName = "github.com/Sebastian-Tunjuelo/lexdag/internal/outbox"
	sweepBatchLimit     int32 = 50
	minWakeupDelay            = 25 * time.Millisecond
	errCodeLeaseExpired       = "LEASE_EXPIRED_MAX_ATTEMPTS"
	errCodeShutdownMax        = "WORKER_SHUTDOWN_MAX_ATTEMPTS"
	errCodeMissingHdlr        = "HANDLER_NOT_REGISTERED"
)

// WorkerConfig configura el comportamiento del WorkerPool resiliente.
type WorkerConfig struct {
	WorkerID        string        // único por instancia; si vacío se genera UUIDv7
	Concurrency     int           // por defecto 2
	LeaseTTL        time.Duration // por defecto 2m
	MaxAttempts     int32         // por defecto 5
	BaseBackoff     time.Duration // por defecto 5s
	MaxBackoff      time.Duration // por defecto 5m
	JitterRatio     float64       // [0, 1], por defecto 0.2
	DisableJitter   bool          // si es true, fuerza jitter a 0 aunque JitterRatio sea 0
	ShutdownTimeout time.Duration // por defecto 5s
	Clock           func() time.Time
	Logger          *slog.Logger
	TracerProvider  trace.TracerProvider
	MeterProvider   metric.MeterProvider
}

// WorkerPool ejecuta trabajos de outbox_jobs con FOR UPDATE SKIP LOCKED,
// notifyCh, drenado al arranque y un único despertar diferido en memoria (cero polling en reposo).
type WorkerPool struct {
	pool   *pgxpool.Pool
	signer ed25519.PrivateKey
	cfg    WorkerConfig

	handlersMu sync.RWMutex
	handlers   map[string]Handler

	notifyCh chan struct{}

	timerMu     sync.Mutex
	wakeupTimer *time.Timer
	timerGen    uint64

	metricsMu   sync.RWMutex
	cachedMP    metric.MeterProvider
	jobsTotal   metric.Int64Counter
	jobDuration metric.Float64Histogram
}

// NewWorkerPool valida la configuración y construye un WorkerPool listo para registrar handlers.
func NewWorkerPool(workerPool *pgxpool.Pool, signer ed25519.PrivateKey, cfg WorkerConfig) (*WorkerPool, error) {
	if workerPool == nil {
		return nil, errors.New("outbox: pool PostgreSQL de worker nulo")
	}
	if len(signer) != ed25519.PrivateKeySize {
		return nil, errors.New("outbox: clave privada Ed25519 inválida")
	}

	resolved := cfg
	resolved.WorkerID = strings.TrimSpace(resolved.WorkerID)
	if resolved.WorkerID == "" {
		resolved.WorkerID = "worker-" + newUUIDv7().String()
	}
	if resolved.Concurrency == 0 {
		resolved.Concurrency = DefaultConcurrency
	}
	if resolved.Concurrency < 1 {
		return nil, fmt.Errorf("outbox: Concurrency (%d) debe ser >= 1", resolved.Concurrency)
	}
	if resolved.LeaseTTL == 0 {
		resolved.LeaseTTL = DefaultLeaseTTL
	}
	if resolved.LeaseTTL <= 0 {
		return nil, fmt.Errorf("outbox: LeaseTTL (%s) debe ser > 0", resolved.LeaseTTL)
	}
	if resolved.MaxAttempts == 0 {
		resolved.MaxAttempts = DefaultMaxAttempts
	}
	if resolved.MaxAttempts < 1 || resolved.MaxAttempts > 20 {
		return nil, fmt.Errorf("outbox: MaxAttempts (%d) debe estar entre 1 y 20", resolved.MaxAttempts)
	}
	if resolved.BaseBackoff == 0 {
		resolved.BaseBackoff = DefaultBaseBackoff
	}
	if resolved.BaseBackoff <= 0 {
		return nil, fmt.Errorf("outbox: BaseBackoff (%s) debe ser > 0", resolved.BaseBackoff)
	}
	if resolved.MaxBackoff == 0 {
		resolved.MaxBackoff = DefaultMaxBackoff
	}
	if resolved.MaxBackoff < resolved.BaseBackoff {
		return nil, fmt.Errorf("outbox: MaxBackoff (%s) no puede ser menor que BaseBackoff (%s)", resolved.MaxBackoff, resolved.BaseBackoff)
	}
	if resolved.JitterRatio < 0 || resolved.JitterRatio > 1 {
		return nil, fmt.Errorf("outbox: JitterRatio (%.3f) debe estar en [0, 1]", resolved.JitterRatio)
	}
	if resolved.DisableJitter {
		resolved.JitterRatio = 0
	} else if resolved.JitterRatio == 0 {
		resolved.JitterRatio = DefaultJitterRatio
	}
	if resolved.ShutdownTimeout == 0 {
		resolved.ShutdownTimeout = DefaultShutdownTimeout
	}
	if resolved.ShutdownTimeout <= 0 {
		return nil, fmt.Errorf("outbox: ShutdownTimeout (%s) debe ser > 0", resolved.ShutdownTimeout)
	}
	if resolved.Clock == nil {
		resolved.Clock = time.Now
	}
	if resolved.Logger == nil {
		resolved.Logger = slog.Default()
	}

	return &WorkerPool{
		pool:     workerPool,
		signer:   signer,
		cfg:      resolved,
		handlers: make(map[string]Handler),
		notifyCh: make(chan struct{}, 1),
	}, nil
}

// WorkerID devuelve el identificador único usado en locked_by por este pool.
func (w *WorkerPool) WorkerID() string {
	return w.cfg.WorkerID
}

// RegisterHandler registra un Handler único para el jobType indicado.
func (w *WorkerPool) RegisterHandler(jobType string, h Handler) error {
	jt := strings.TrimSpace(jobType)
	if jt == "" {
		return errors.New("outbox: jobType vacío al registrar handler")
	}
	if h == nil {
		return errors.New("outbox: handler nulo")
	}
	w.handlersMu.Lock()
	defer w.handlersMu.Unlock()
	if _, exists := w.handlers[jt]; exists {
		return fmt.Errorf("outbox: ya existe un handler registrado para %q", jt)
	}
	w.handlers[jt] = h
	return nil
}

func (w *WorkerPool) getHandler(jobType string) (Handler, bool) {
	w.handlersMu.RLock()
	defer w.handlersMu.RUnlock()
	h, ok := w.handlers[jobType]
	return h, ok
}

// Notify despierta al bucle principal del pool sin bloquear al llamador.
func (w *WorkerPool) Notify() {
	select {
	case w.notifyCh <- struct{}{}:
	default:
	}
}

// ActiveWakeupTimer informa si existe un temporizador time.AfterFunc armado actualmente.
func (w *WorkerPool) ActiveWakeupTimer() bool {
	w.timerMu.Lock()
	defer w.timerMu.Unlock()
	return w.wakeupTimer != nil
}

func (w *WorkerPool) disarmWakeupTimer() {
	w.timerMu.Lock()
	defer w.timerMu.Unlock()
	w.timerGen++
	if w.wakeupTimer != nil {
		w.wakeupTimer.Stop()
		w.wakeupTimer = nil
	}
}

func (w *WorkerPool) armWakeupTimer(delay time.Duration) {
	if delay < minWakeupDelay {
		delay = minWakeupDelay
	}
	w.timerMu.Lock()
	defer w.timerMu.Unlock()
	w.timerGen++
	gen := w.timerGen
	if w.wakeupTimer != nil {
		w.wakeupTimer.Stop()
	}
	w.wakeupTimer = time.AfterFunc(delay, func() {
		w.timerMu.Lock()
		if w.timerGen == gen {
			w.wakeupTimer = nil
		}
		w.timerMu.Unlock()
		w.Notify()
	})
}

func (w *WorkerPool) nowUTC() time.Time {
	return w.cfg.Clock().UTC().Truncate(time.Microsecond)
}

func (w *WorkerPool) computeBackoff(attempt int32) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := w.cfg.BaseBackoff
	for i := int32(1); i < attempt; i++ {
		if delay >= w.cfg.MaxBackoff/2 {
			delay = w.cfg.MaxBackoff
			break
		}
		delay *= 2
	}
	if delay > w.cfg.MaxBackoff {
		delay = w.cfg.MaxBackoff
	}
	if w.cfg.JitterRatio <= 0 {
		return delay
	}
	maxJitter := time.Duration(float64(delay) * w.cfg.JitterRatio)
	if maxJitter <= 0 {
		return delay
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(maxJitter)+1))
	if err != nil {
		return delay
	}
	return delay + time.Duration(n.Int64())
}

// Run ejecuta el drenado inicial al arranque y atiende notificaciones y despertares diferidos
// hasta que ctx sea cancelado, liberando entonces los leases propios de inmediato.
func (w *WorkerPool) Run(ctx context.Context) error {
	sem := make(chan struct{}, w.cfg.Concurrency)
	doneSlotCh := make(chan struct{}, w.cfg.Concurrency)
	handlerCtx, cancelHandlers := context.WithCancel(ctx)
	var wg sync.WaitGroup

	defer func() {
		w.disarmWakeupTimer()
		cancelHandlers()
	}()

	for ctx.Err() == nil {
		// 1. Barrer intentos finales cuyo lease venció (trabajadores muertos por SIGKILL/OOM).
		if err := w.sweepExpiredFinalAttempts(ctx); err != nil && ctx.Err() == nil {
			w.cfg.Logger.Error("outbox: error al barrer intentos finales expirados",
				slog.String("worker_id", w.cfg.WorkerID),
				slog.String("error", SanitizeErrorDetail(err.Error())),
			)
		}

		// 2. Reclamar trabajos mientras haya slots libres.
		queueEmpty := false
		for len(sem) < cap(sem) {
			if ctx.Err() != nil {
				break
			}
			job, claimed, err := w.claimNextJob(ctx)
			if err != nil {
				if ctx.Err() == nil {
					w.cfg.Logger.Error("outbox: error al reclamar trabajo",
						slog.String("worker_id", w.cfg.WorkerID),
						slog.String("error", SanitizeErrorDetail(err.Error())),
					)
				}
				break
			}
			if !claimed {
				queueEmpty = true
				break
			}

			sem <- struct{}{}
			wg.Add(1)
			go w.executeClaimedJob(handlerCtx, job, sem, doneSlotCh, &wg)
		}

		if ctx.Err() != nil {
			break
		}

		// 3. Si todos los slots están ocupados, esperar a que termine un handler sin consultar BD.
		if len(sem) == cap(sem) {
			select {
			case <-ctx.Done():
			case <-doneSlotCh:
			case <-w.notifyCh:
			}
			continue
		}

		// 4. Programar como máximo un despertar diferido en memoria; si la cola está vacía,
		// desarmar el temporizador para garantizar 0 consultas SQL en reposo (Neon Free).
		w.scheduleNextWakeup(ctx, queueEmpty)

		select {
		case <-ctx.Done():
		case <-w.notifyCh:
		case <-doneSlotCh:
		}
	}

	// Apagado ordenado: cancelar handlers, esperar goroutines dentro de ShutdownTimeout y liberar leases.
	w.disarmWakeupTimer()
	cancelHandlers()

	waitDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(waitDone)
	}()

	waitTimer := time.NewTimer(w.cfg.ShutdownTimeout)
	defer waitTimer.Stop()

	select {
	case <-waitDone:
	case <-waitTimer.C:
		w.cfg.Logger.Warn("outbox: timeout esperando salida de handlers en shutdown",
			slog.String("worker_id", w.cfg.WorkerID),
			slog.Duration("timeout", w.cfg.ShutdownTimeout),
		)
	}

	releaseCtx, releaseCancel := context.WithTimeout(context.Background(), w.cfg.ShutdownTimeout)
	defer releaseCancel()
	w.releaseOwnedLeases(releaseCtx)

	return nil
}

func (w *WorkerPool) scheduleNextWakeup(ctx context.Context, queueEmpty bool) {
	q := db.New(w.pool)
	nextAt, err := q.GetNextOutboxWakeupAt(ctx)
	if err != nil {
		if ctx.Err() == nil {
			w.cfg.Logger.Error("outbox: error al consultar próximo despertar",
				slog.String("worker_id", w.cfg.WorkerID),
				slog.String("error", SanitizeErrorDetail(err.Error())),
			)
			if !queueEmpty {
				w.armWakeupTimer(minWakeupDelay)
			}
		}
		return
	}
	if !nextAt.Valid {
		w.disarmWakeupTimer()
		return
	}
	delay := nextAt.Time.UTC().Sub(w.nowUTC())
	if delay < minWakeupDelay {
		delay = minWakeupDelay
	}
	w.armWakeupTimer(delay)
}

func (w *WorkerPool) claimNextJob(ctx context.Context) (Job, bool, error) {
	now := w.nowUTC()
	leaseExp := now.Add(w.cfg.LeaseTTL)
	workerID := w.cfg.WorkerID
	row, err := db.New(w.pool).ClaimNextOutboxJob(ctx, db.ClaimNextOutboxJobParams{
		LockedBy:       &workerID,
		LeaseExpiresAt: pgtype.Timestamptz{Time: leaseExp, Valid: true},
		NowAt:          pgtype.Timestamptz{Time: now, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Job{}, false, nil
		}
		return Job{}, false, err
	}
	return mapDBJob(row), true, nil
}

func mapDBJob(r db.OutboxJob) Job {
	lockedBy := ""
	if r.LockedBy != nil {
		lockedBy = *r.LockedBy
	}
	var leaseExp time.Time
	if r.LeaseExpiresAt.Valid {
		leaseExp = r.LeaseExpiresAt.Time.UTC()
	}
	payload := append([]byte(nil), r.PayloadJson...)
	return Job{
		ID:             r.ID,
		OrganizationID: r.OrganizationID,
		JobType:        r.JobType,
		DedupeKey:      r.DedupeKey,
		PayloadJSON:    payload,
		AttemptCount:   r.AttemptCount,
		MaxAttempts:    r.MaxAttempts,
		LockedBy:       lockedBy,
		LeaseExpiresAt: leaseExp,
	}
}

func (w *WorkerPool) sweepExpiredFinalAttempts(ctx context.Context) error {
	now := w.nowUTC()
	rows, err := db.New(w.pool).SweepExpiredFinalAttemptJobs(ctx, db.SweepExpiredFinalAttemptJobsParams{
		NowAt:     pgtype.Timestamptz{Time: now, Valid: true},
		LimitRows: sweepBatchLimit,
	})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		job := mapDBJob(r)
		if err := w.deadLetterJob(ctx, job, errCodeLeaseExpired, "el lease expiró en el intento final sin completar el trabajo"); err != nil {
			w.cfg.Logger.Error("outbox: error al mover intento final expirado a dead_letter",
				slog.String("job_id", job.ID.String()),
				slog.String("org_id", job.OrganizationID.String()),
				slog.String("error", SanitizeErrorDetail(err.Error())),
			)
		}
	}
	return nil
}

func (w *WorkerPool) tracer() trace.Tracer {
	if w.cfg.TracerProvider != nil {
		return w.cfg.TracerProvider.Tracer(outboxInstrumentationName)
	}
	return otel.GetTracerProvider().Tracer(outboxInstrumentationName)
}

func (w *WorkerPool) jobMetrics() (metric.Int64Counter, metric.Float64Histogram) {
	mp := w.cfg.MeterProvider
	if mp == nil {
		mp = otel.GetMeterProvider()
	}
	w.metricsMu.RLock()
	if w.cachedMP == mp {
		c, h := w.jobsTotal, w.jobDuration
		w.metricsMu.RUnlock()
		return c, h
	}
	w.metricsMu.RUnlock()

	w.metricsMu.Lock()
	defer w.metricsMu.Unlock()
	if w.cachedMP == mp {
		return w.jobsTotal, w.jobDuration
	}
	meter := mp.Meter(outboxInstrumentationName)
	c, cErr := meter.Int64Counter("lexdag_outbox_jobs_total")
	h, hErr := meter.Float64Histogram("lexdag_outbox_job_duration_seconds")
	if cErr != nil {
		c = nil
	}
	if hErr != nil {
		h = nil
	}
	w.cachedMP = mp
	w.jobsTotal = c
	w.jobDuration = h
	return c, h
}

func (w *WorkerPool) recordJobMetric(ctx context.Context, jobType, outcome string, duration time.Duration) {
	c, h := w.jobMetrics()
	if c != nil {
		c.Add(ctx, 1, metric.WithAttributes(
			attribute.String("job_type", jobType),
			attribute.String("outcome", outcome),
		))
	}
	if h != nil {
		h.Record(ctx, duration.Seconds(), metric.WithAttributes(
			attribute.String("job_type", jobType),
		))
	}
}

func (w *WorkerPool) executeClaimedJob(ctx context.Context, job Job, sem <-chan struct{}, doneSlotCh chan<- struct{}, wg *sync.WaitGroup) {
	defer func() {
		<-sem
		select {
		case doneSlotCh <- struct{}{}:
		default:
		}
		wg.Done()
	}()

	startTime := time.Now()
	ctx, span := w.tracer().Start(ctx, "outbox.job.execute",
		trace.WithAttributes(
			attribute.String("lexdag.job.type", job.JobType),
			attribute.Int("lexdag.job.attempt", int(job.AttemptCount)),
			attribute.String("lexdag.org_id", job.OrganizationID.String()),
		),
	)
	outcome := "completed"
	defer func() {
		span.SetAttributes(attribute.String("lexdag.job.outcome", outcome))
		span.End()
		w.recordJobMetric(ctx, job.JobType, outcome, time.Since(startTime))
	}()

	handler, ok := w.getHandler(job.JobType)
	if !ok {
		if ctx.Err() != nil {
			outcome = "lease_lost"
			return
		}
		outcome = "dead_letter"
		if err := w.deadLetterJob(ctx, job, errCodeMissingHdlr, "no existe handler registrado para el tipo de trabajo"); err != nil {
			w.cfg.Logger.Error("outbox: error al enviar job sin handler a dead_letter",
				slog.String("job_id", job.ID.String()),
				slog.String("error", SanitizeErrorDetail(err.Error())),
			)
		}
		return
	}

	// 1. Fase OnStart dentro de transacción tenant con verificación de lease (fencing).
	startErr := postgres.WithTenantTx(ctx, w.pool, job.OrganizationID, func(txCtx context.Context, q *db.Queries) error {
		now := w.nowUTC()
		workerID := job.LockedBy
		if _, err := q.VerifyJobLeaseForUpdate(txCtx, db.VerifyJobLeaseForUpdateParams{
			ID:             job.ID,
			OrganizationID: job.OrganizationID,
			AttemptCount:   job.AttemptCount,
			LockedBy:       &workerID,
			NowAt:          pgtype.Timestamptz{Time: now, Valid: true},
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrLeaseLost
			}
			return err
		}
		return handler.OnStart(txCtx, q, job, now)
	})
	if startErr != nil {
		if errors.Is(startErr, ErrLeaseLost) || ctx.Err() != nil {
			outcome = "lease_lost"
			return
		}
		span.RecordError(startErr)
		span.SetStatus(codes.Error, "on_start falló")
		outcome = w.handleJobError(ctx, job, startErr)
		return
	}

	// 2. Fase Execute fuera de transacción.
	applyFn, execErr := handler.Execute(ctx, w.pool, job)
	if execErr != nil {
		if errors.Is(execErr, ErrLeaseLost) || ctx.Err() != nil {
			outcome = "lease_lost"
			return
		}
		span.RecordError(execErr)
		span.SetStatus(codes.Error, "execute falló")
		outcome = w.handleJobError(ctx, job, execErr)
		return
	}

	// 3. Cierre atómico con fencing: CompleteOutboxJobFenced + applyFn en la misma TX tenant.
	completeErr := postgres.WithTenantTx(ctx, w.pool, job.OrganizationID, func(txCtx context.Context, q *db.Queries) error {
		now := w.nowUTC()
		workerID := job.LockedBy
		affected, err := q.CompleteOutboxJobFenced(txCtx, db.CompleteOutboxJobFencedParams{
			NowAt:          pgtype.Timestamptz{Time: now, Valid: true},
			ID:             job.ID,
			OrganizationID: job.OrganizationID,
			AttemptCount:   job.AttemptCount,
			LockedBy:       &workerID,
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrLeaseLost
		}
		if applyFn != nil {
			return applyFn(txCtx, q, now)
		}
		return nil
	})
	if completeErr != nil {
		if errors.Is(completeErr, ErrLeaseLost) || ctx.Err() != nil {
			outcome = "lease_lost"
			return
		}
		span.RecordError(completeErr)
		span.SetStatus(codes.Error, "complete falló")
		outcome = w.handleJobError(ctx, job, completeErr)
	}
}

func (w *WorkerPool) handleJobError(ctx context.Context, job Job, jobErr error) string {
	var permErr *PermanentError
	if errors.As(jobErr, &permErr) {
		if err := w.deadLetterJob(ctx, job, permErr.Code, permErr.Detail); err != nil {
			if errors.Is(err, ErrLeaseLost) {
				return "lease_lost"
			}
			w.cfg.Logger.Error("outbox: error al mover PermanentError a dead_letter",
				slog.String("job_id", job.ID.String()),
				slog.String("error", SanitizeErrorDetail(err.Error())),
			)
		}
		return "dead_letter"
	}

	errCode := "JOB_EXECUTION_FAILED"
	errDetail := SanitizeErrorDetail(jobErr.Error())

	if job.AttemptCount >= job.MaxAttempts {
		if err := w.deadLetterJob(ctx, job, errCode, errDetail); err != nil {
			if errors.Is(err, ErrLeaseLost) {
				return "lease_lost"
			}
			w.cfg.Logger.Error("outbox: error al mover trabajo agotado a dead_letter",
				slog.String("job_id", job.ID.String()),
				slog.String("error", SanitizeErrorDetail(err.Error())),
			)
		}
		return "dead_letter"
	}

	now := w.nowUTC()
	runAfter := now.Add(w.computeBackoff(job.AttemptCount))
	workerID := job.LockedBy
	affected, err := db.New(w.pool).FailOutboxJobForRetryFenced(ctx, db.FailOutboxJobForRetryFencedParams{
		RunAfter:        pgtype.Timestamptz{Time: runAfter, Valid: true},
		LastErrorCode:   SanitizeErrorCode(errCode),
		LastErrorDetail: errDetail,
		NowAt:           pgtype.Timestamptz{Time: now, Valid: true},
		ID:              job.ID,
		OrganizationID:  job.OrganizationID,
		AttemptCount:    job.AttemptCount,
		LockedBy:        &workerID,
	})
	if err != nil {
		w.cfg.Logger.Error("outbox: error al reprogramar trabajo para reintento",
			slog.String("job_id", job.ID.String()),
			slog.String("error", SanitizeErrorDetail(err.Error())),
		)
		return "retry"
	}
	if affected == 0 {
		w.cfg.Logger.Warn("outbox: intento de reintento ignorado por fencing",
			slog.String("job_id", job.ID.String()),
			slog.Int("attempt_count", int(job.AttemptCount)),
		)
		return "lease_lost"
	}
	return "retry"
}

func (w *WorkerPool) deadLetterJob(ctx context.Context, job Job, rawCode, rawDetail string) error {
	errCode := SanitizeErrorCode(rawCode)
	errDetail := SanitizeErrorDetail(rawDetail)
	handler, hasHandler := w.getHandler(job.JobType)

	return postgres.WithTenantTx(ctx, w.pool, job.OrganizationID, func(txCtx context.Context, q *db.Queries) error {
		now := w.nowUTC()
		workerID := job.LockedBy
		affected, err := q.DeadLetterOutboxJobFenced(txCtx, db.DeadLetterOutboxJobFencedParams{
			LastErrorCode:   errCode,
			LastErrorDetail: errDetail,
			NowAt:           pgtype.Timestamptz{Time: now, Valid: true},
			ID:              job.ID,
			OrganizationID:  job.OrganizationID,
			AttemptCount:    job.AttemptCount,
			LockedBy:        &workerID,
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			return ErrLeaseLost
		}
		if hasHandler {
			if err := handler.OnDeadLetter(txCtx, q, job, errCode, errDetail, now); err != nil {
				return err
			}
		}
		_, err = postgres.AppendAuditLog(txCtx, q, job.OrganizationID, w.signer, now, postgres.AuditInput{
			ActorType:    "system",
			Action:       AuditActionJobDeadLettered,
			ResourceType: "outbox_job",
			ResourceID:   job.ID.String(),
			Metadata: map[string]any{
				"job_type":      job.JobType,
				"attempt_count": job.AttemptCount,
				"max_attempts":  job.MaxAttempts,
				"error_code":    errCode,
			},
		})
		return err
	})
}

func (w *WorkerPool) releaseOwnedLeases(ctx context.Context) {
	now := w.nowUTC()
	ts := pgtype.Timestamptz{Time: now, Valid: true}
	workerID := w.cfg.WorkerID
	q := db.New(w.pool)

	if _, err := q.ReleaseWorkerLeasesToPending(ctx, db.ReleaseWorkerLeasesToPendingParams{
		NowAt:    ts,
		LockedBy: &workerID,
	}); err != nil {
		w.cfg.Logger.Error("outbox: error al liberar leases propios a pending en shutdown",
			slog.String("worker_id", w.cfg.WorkerID),
			slog.String("error", SanitizeErrorDetail(err.Error())),
		)
	}

	deadRows, err := q.ListWorkerFinalAttemptLeases(ctx, &workerID)
	if err != nil {
		w.cfg.Logger.Error("outbox: error al listar leases finales en shutdown",
			slog.String("worker_id", w.cfg.WorkerID),
			slog.String("error", SanitizeErrorDetail(err.Error())),
		)
		return
	}

	for _, r := range deadRows {
		job := mapDBJob(r)
		if dlErr := w.deadLetterJob(ctx, job, errCodeShutdownMax, "el worker se detuvo durante el intento final del trabajo"); dlErr != nil && !errors.Is(dlErr, ErrLeaseLost) {
			w.cfg.Logger.Error("outbox: error al mover y auditar dead_letter de shutdown",
				slog.String("job_id", job.ID.String()),
				slog.String("error", SanitizeErrorDetail(dlErr.Error())),
			)
		}
	}
}
