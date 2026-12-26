package outbox

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type outboxTestFixture struct {
	appPool    *pgxpool.Pool
	workerPool *pgxpool.Pool
	superPool  *pgxpool.Pool
	kp         dag.KeyPair
	orgA       db.Organization
	orgB       db.Organization
	user       db.User
	repoA      uuid.UUID
	prA        uuid.UUID
	c0Hash     string
	c1Hash     string
	now        time.Time
}

func requireOutboxFixture(t *testing.T, tracer pgx.QueryTracer) *outboxTestFixture {
	t.Helper()
	appDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
	workerDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_WORKER_DSN"))
	superDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_SUPERUSER_DSN"))
	require := os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1"
	if appDSN == "" || workerDSN == "" || superDSN == "" {
		if require {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero faltan LEXDAG_TEST_APP_DSN, LEXDAG_TEST_WORKER_DSN o LEXDAG_TEST_SUPERUSER_DSN")
		}
		t.Skip("omitida prueba de integración outbox: defina LEXDAG_TEST_*_DSN")
	}

	ctx := context.Background()
	appPool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: appDSN, MaxConns: 6, SimpleProtocol: true})
	if err != nil {
		t.Fatalf("NewPool(app): %v", err)
	}
	t.Cleanup(appPool.Close)

	wCfg, err := postgres.BuildPoolConfig(postgres.PoolConfig{DSN: workerDSN, MaxConns: 6, SimpleProtocol: true})
	if err != nil {
		t.Fatalf("BuildPoolConfig(worker): %v", err)
	}
	if tracer != nil {
		wCfg.ConnConfig.Tracer = tracer
	}
	workerPool, err := pgxpool.NewWithConfig(ctx, wCfg)
	if err != nil {
		t.Fatalf("pgxpool.NewWithConfig(worker): %v", err)
	}
	if err := workerPool.Ping(ctx); err != nil {
		workerPool.Close()
		t.Fatalf("ping workerPool: %v", err)
	}
	t.Cleanup(workerPool.Close)

	superPool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: superDSN, MaxConns: 2})
	if err != nil {
		t.Fatalf("NewPool(super): %v", err)
	}
	t.Cleanup(superPool.Close)

	// Aislar la cola antes de cada test para que las aserciones de reposo y drenado sean determinísticas.
	if _, err := superPool.Exec(ctx, `TRUNCATE TABLE outbox_jobs`); err != nil {
		t.Fatalf("truncate outbox_jobs: %v", err)
	}

	kp, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	store := postgres.NewPreTenantStore(appPool)
	if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "outbox-test", now); err != nil {
		t.Fatalf("RegisterServerKey: %v", err)
	}

	orgA, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
		ID: uuid.New(), Slug: "obx-a-" + uuid.NewString()[:8], Name: "OBX A",
	})
	if err != nil {
		t.Fatalf("CreateOrganization A: %v", err)
	}
	orgB, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
		ID: uuid.New(), Slug: "obx-b-" + uuid.NewString()[:8], Name: "OBX B",
	})
	if err != nil {
		t.Fatalf("CreateOrganization B: %v", err)
	}
	email := "obx-" + uuid.NewString()[:8] + "@ejemplo.test"
	pw := "hash"
	user, err := store.CreateUser(ctx, db.CreateUserParams{
		ID: uuid.New(), Email: &email, DisplayName: "OBX Test", PasswordHash: &pw, IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	repoA := uuid.New()
	prA := uuid.New()
	c0Hash := strings.Repeat("1", 64)
	c1Hash := strings.Repeat("2", 64)
	sk := kp.KeyID
	sig := strings.Repeat("0", 128)
	tree := strings.Repeat("a", 64)
	if err := postgres.WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
		if _, err := q.CreateRepository(ctx, db.CreateRepositoryParams{
			ID: repoA, OrganizationID: orgA.ID, Slug: "repo-" + uuid.NewString()[:8],
			Name: "Repo A", CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
		}); err != nil {
			return err
		}
		for _, h := range []string{c0Hash, c1Hash} {
			if _, err := q.InsertCommit(ctx, db.InsertCommitParams{
				OrganizationID: orgA.ID, RepoID: repoA, CommitHash: h, Version: "v1",
				RepoTreeHash: tree, ParentHashes: []string{}, AuthorID: user.ID,
				AuthoredAtRfc3339: now.Format(time.RFC3339Nano), ServerReceivedAt: pgtype.Timestamptz{Time: now, Valid: true},
				Message: "init", SignerType: "server", ServerKeyID: &sk, SignatureHex: sig,
			}); err != nil {
				return err
			}
		}
		if _, err := q.InsertPullRequest(ctx, db.InsertPullRequestParams{
			ID: prA, OrganizationID: orgA.ID, RepoID: repoA, PrNumber: 1,
			Title: "PR A", Description: "", SourceBranch: "feat-a",
			BaseCommitHash: c0Hash, HeadCommitHash: c1Hash, CreatedBy: user.ID,
			CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
		}); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("seed orgA PR: %v", err)
	}

	return &outboxTestFixture{
		appPool:    appPool,
		workerPool: workerPool,
		superPool:  superPool,
		kp:         kp,
		orgA:       orgA,
		orgB:       orgB,
		user:       user,
		repoA:      repoA,
		prA:        prA,
		c0Hash:     c0Hash,
		c1Hash:     c1Hash,
		now:        now,
	}
}

type funcHandler struct {
	onStart      func(ctx context.Context, q *db.Queries, job Job, now time.Time) error
	execute      func(ctx context.Context, pool *pgxpool.Pool, job Job) (func(ctx context.Context, q *db.Queries, now time.Time) error, error)
	onDeadLetter func(ctx context.Context, q *db.Queries, job Job, errCode, errDetail string, now time.Time) error
}

func (h *funcHandler) OnStart(ctx context.Context, q *db.Queries, job Job, now time.Time) error {
	if h.onStart != nil {
		return h.onStart(ctx, q, job, now)
	}
	return nil
}

func (h *funcHandler) Execute(ctx context.Context, pool *pgxpool.Pool, job Job) (func(ctx context.Context, q *db.Queries, now time.Time) error, error) {
	if h.execute != nil {
		return h.execute(ctx, pool, job)
	}
	return nil, nil
}

func (h *funcHandler) OnDeadLetter(ctx context.Context, q *db.Queries, job Job, errCode, errDetail string, now time.Time) error {
	if h.onDeadLetter != nil {
		return h.onDeadLetter(ctx, q, job, errCode, errDetail, now)
	}
	return nil
}

type countingTracer struct {
	count atomic.Int64
}

func (t *countingTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	t.count.Add(1)
	return ctx
}

func (t *countingTracer) TraceQueryEnd(_ context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {}

func TestRF2_EnqueuerIdempotencyRollbackAndRequeue(t *testing.T) {
	f := requireOutboxFixture(t, nil)
	ctx := context.Background()
	enq := NewEnqueuer(nil)
	dedupe := "pr_check:rag_contradictions:" + uuid.NewString()

	t.Run("RF-2: EnqueueTx es idempotente y rollback no deja filas huérfanas", func(t *testing.T) {
		rollbackKey := "rollback-" + uuid.NewString()
		sentinel := errors.New("rollback intencional")
		err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID,
				JobType:        JobTypePRCheckRAG,
				DedupeKey:      rollbackKey,
				PayloadJSON:    `{"v":1}`,
			}, f.now); err != nil {
				return err
			}
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("esperaba sentinel, obtuve %v", err)
		}
		if _, err := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: rollbackKey,
		}); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("rollback dejó fila huérfana: %v", err)
		}

		var res1, res2 EnqueueResult
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			var err error
			res1, err = enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID,
				JobType:        JobTypePRCheckRAG,
				DedupeKey:      dedupe,
				PayloadJSON:    `{"step":1}`,
			}, f.now)
			if err != nil {
				return err
			}
			res2, err = enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID,
				JobType:        JobTypePRCheckRAG,
				DedupeKey:      dedupe,
				PayloadJSON:    `{"step":2}`,
			}, f.now.Add(time.Second))
			return err
		}); err != nil {
			t.Fatalf("EnqueueTx idempotente: %v", err)
		}
		if !res1.Enqueued || res2.Enqueued || res1.JobID != res2.JobID {
			t.Fatalf("idempotencia inesperada: res1=%+v res2=%+v", res1, res2)
		}
	})

	t.Run("RF-2: RequeueTx respeta lease activo, adelanta backoff preservando attempt_count y revive dead_letter", func(t *testing.T) {
		if _, err := f.superPool.Exec(ctx, `TRUNCATE TABLE outbox_jobs`); err != nil {
			t.Fatalf("truncate outbox_jobs: %v", err)
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		// 1. Lease activo: no perturba.
		activeKey := "active-" + uuid.NewString()
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: activeKey, PayloadJSON: `{"v":1}`,
			}, now)
			return err
		}); err != nil {
			t.Fatalf("enqueue active: %v", err)
		}
		wID := "worker-active"
		if _, err := db.New(f.workerPool).ClaimNextOutboxJob(ctx, db.ClaimNextOutboxJobParams{
			LockedBy:       &wID,
			LeaseExpiresAt: pgtype.Timestamptz{Time: now.Add(2 * time.Minute), Valid: true},
			NowAt:          pgtype.Timestamptz{Time: now, Valid: true},
		}); err != nil {
			t.Fatalf("claim active: %v", err)
		}
		var reqRes EnqueueResult
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			var err error
			reqRes, err = enq.RequeueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: activeKey, PayloadJSON: `{"v":2}`,
			}, now.Add(10*time.Second))
			return err
		}); err != nil {
			t.Fatalf("RequeueTx active: %v", err)
		}
		if reqRes.Enqueued || !reqRes.AlreadyRunning {
			t.Fatalf("RequeueTx debía respetar lease activo: %+v", reqRes)
		}

		// 2. Backoff futuro en pending: adelanta run_after conservando attempt_count.
		futureTime := now.Add(10 * time.Minute)
		jobActive, _ := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: activeKey,
		})
		if _, err := db.New(f.workerPool).FailOutboxJobForRetryFenced(ctx, db.FailOutboxJobForRetryFencedParams{
			RunAfter:        pgtype.Timestamptz{Time: futureTime, Valid: true},
			LastErrorCode:   "TEMP",
			LastErrorDetail: "fallo temporal",
			NowAt:           pgtype.Timestamptz{Time: now, Valid: true},
			ID:              jobActive.ID,
			OrganizationID:  f.orgA.ID,
			AttemptCount:    1,
			LockedBy:        &wID,
		}); err != nil {
			t.Fatalf("fail for retry: %v", err)
		}
		retryNow := now.Add(time.Second)
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			var err error
			reqRes, err = enq.RequeueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: activeKey, PayloadJSON: `{"v":3}`,
			}, retryNow)
			return err
		}); err != nil {
			t.Fatalf("RequeueTx backoff: %v", err)
		}
		if !reqRes.Enqueued {
			t.Fatalf("RequeueTx debía adelantar backoff: %+v", reqRes)
		}
		afterBackoff, _ := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: activeKey,
		})
		if afterBackoff.AttemptCount != 1 || afterBackoff.RunAfter.Time.After(retryNow) {
			t.Fatalf("esperaba attempt_count=1 y run_after<=retryNow, obtuve attempt=%d run_after=%s", afterBackoff.AttemptCount, afterBackoff.RunAfter.Time)
		}

		// 3. Dead letter: reinicia status=pending, attempt_count=0 y limpia errores.
		if _, err := f.superPool.Exec(ctx, `UPDATE outbox_jobs SET status = 'dead_letter', dead_lettered_at = $1, last_error_code = 'DEAD', last_error_detail = 'boom' WHERE id = $2`, now, jobActive.ID); err != nil {
			t.Fatalf("forzar dead_letter: %v", err)
		}
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			var err error
			reqRes, err = enq.RequeueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: activeKey, PayloadJSON: `{"v":4}`,
			}, now.Add(2*time.Second))
			return err
		}); err != nil {
			t.Fatalf("RequeueTx dead_letter: %v", err)
		}
		revived, _ := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: activeKey,
		})
		if revived.Status != StatusPending || revived.AttemptCount != 0 || revived.DeadLetteredAt.Valid || revived.LastErrorCode != "" {
			t.Fatalf("dead_letter no se reinició limpiamente: %+v", revived)
		}
	})
}

func TestRF3_ConcurrentSkipLockedAndRLS(t *testing.T) {
	f := requireOutboxFixture(t, nil)
	ctx := context.Background()
	enq := NewEnqueuer(nil)
	const totalJobs = 12
	now := time.Now().UTC().Truncate(time.Microsecond)

	for i := range totalJobs {
		orgID := f.orgA.ID
		if i%2 == 1 {
			orgID = f.orgB.ID
		}
		if err := postgres.WithTenantTx(ctx, f.appPool, orgID, func(ctx context.Context, q *db.Queries) error {
			_, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: orgID,
				JobType:        JobTypePRCheckRAG,
				DedupeKey:      fmt.Sprintf("conc-%d", i),
				PayloadJSON:    fmt.Sprintf(`{"idx":%d}`, i),
			}, now)
			return err
		}); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}

	var (
		mu       sync.Mutex
		seen     = make(map[uuid.UUID]int)
		inFlight atomic.Int32
		maxSeen  atomic.Int32
		doneCnt  atomic.Int32
		allDone  = make(chan struct{})
	)
	handler := &funcHandler{
		execute: func(ctx context.Context, pool *pgxpool.Pool, job Job) (func(context.Context, *db.Queries, time.Time) error, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)

			// Verificar aislamiento RLS dentro del handler: si el job es de orgA, nunca ve repo/PR de orgB y viceversa.
			otherOrg := f.orgB.ID
			if job.OrganizationID == f.orgB.ID {
				otherOrg = f.orgA.ID
			}
			if err := postgres.WithTenantTx(ctx, pool, job.OrganizationID, func(ctx context.Context, q *db.Queries) error {
				if job.OrganizationID == f.orgB.ID {
					if _, err := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
						OrganizationID: otherOrg, ID: f.repoA,
					}); !errors.Is(err, pgx.ErrNoRows) {
						return fmt.Errorf("fuga RLS: orgB vio repoA (%w)", err)
					}
				}
				return nil
			}); err != nil {
				return nil, err
			}

			time.Sleep(25 * time.Millisecond)

			mu.Lock()
			seen[job.ID]++
			mu.Unlock()

			if doneCnt.Add(1) == totalJobs {
				close(allDone)
			}
			return nil, nil
		},
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Dos WorkerPools concurrentes con Concurrency=2 cada uno.
	wp1, err := NewWorkerPool(f.workerPool, f.kp.PrivateKey, WorkerConfig{WorkerID: "w1", Concurrency: 2})
	if err != nil {
		t.Fatalf("NewWorkerPool w1: %v", err)
	}
	wp2, err := NewWorkerPool(f.workerPool, f.kp.PrivateKey, WorkerConfig{WorkerID: "w2", Concurrency: 2})
	if err != nil {
		t.Fatalf("NewWorkerPool w2: %v", err)
	}
	_ = wp1.RegisterHandler(JobTypePRCheckRAG, handler)
	_ = wp2.RegisterHandler(JobTypePRCheckRAG, handler)

	done1 := make(chan error, 1)
	done2 := make(chan error, 1)
	go func() { done1 <- wp1.Run(runCtx) }()
	go func() { done2 <- wp2.Run(runCtx) }()

	select {
	case <-allDone:
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatalf("timeout drenando %d trabajos (completados=%d)", totalJobs, doneCnt.Load())
	}

	cancel()
	if err := <-done1; err != nil {
		t.Fatalf("wp1 Run: %v", err)
	}
	if err := <-done2; err != nil {
		t.Fatalf("wp2 Run: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != totalJobs {
		t.Fatalf("esperaba %d trabajos únicos, obtuve %d", totalJobs, len(seen))
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("trabajo %s ejecutado %d veces (esperaba 1)", id, count)
		}
	}
	if maxSeen.Load() > 4 {
		t.Fatalf("concurrencia total superó 4: %d", maxSeen.Load())
	}
}

func TestRF4_FencingAndExpiredFinalAttemptSweep(t *testing.T) {
	f := requireOutboxFixture(t, nil)
	ctx := context.Background()
	enq := NewEnqueuer(nil)
	now := time.Now().UTC().Truncate(time.Microsecond)

	t.Run("RF-4: Worker A lento pierde fencing tras completar Worker B y no sobrescribe pr_checks", func(t *testing.T) {
		if _, err := f.superPool.Exec(ctx, `TRUNCATE TABLE outbox_jobs`); err != nil {
			t.Fatalf("truncate outbox_jobs: %v", err)
		}
		key := "fence-" + uuid.NewString()
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: key, PayloadJSON: `{"v":1}`,
			}, now.Add(-3*time.Second))
			return err
		}); err != nil {
			t.Fatalf("enqueue fence: %v", err)
		}

		// Worker A reclama (attempt=1, lease vencido en el pasado).
		claimATime := now.Add(-2 * time.Second)
		wA := "worker-a"
		jobA, err := db.New(f.workerPool).ClaimNextOutboxJob(ctx, db.ClaimNextOutboxJobParams{
			LockedBy:       &wA,
			LeaseExpiresAt: pgtype.Timestamptz{Time: now.Add(-time.Second), Valid: true},
			NowAt:          pgtype.Timestamptz{Time: claimATime, Valid: true},
		})
		if err != nil {
			t.Fatalf("claim A: %v", err)
		}

		// Worker B reclama tras expirar el lease (attempt=2).
		wB := "worker-b"
		jobB, err := db.New(f.workerPool).ClaimNextOutboxJob(ctx, db.ClaimNextOutboxJobParams{
			LockedBy:       &wB,
			LeaseExpiresAt: pgtype.Timestamptz{Time: now.Add(2 * time.Minute), Valid: true},
			NowAt:          pgtype.Timestamptz{Time: now, Valid: true},
		})
		if err != nil {
			t.Fatalf("claim B: %v", err)
		}
		if jobA.ID != jobB.ID || jobA.AttemptCount != 1 || jobB.AttemptCount != 2 {
			t.Fatalf("reclamos inesperados: A=(%s,%d) B=(%s,%d)", jobA.ID, jobA.AttemptCount, jobB.ID, jobB.AttemptCount)
		}

		// Worker B completa atómicamente escribiendo pr_checks=passed.
		if err := postgres.WithTenantTx(ctx, f.workerPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			affected, err := q.CompleteOutboxJobFenced(ctx, db.CompleteOutboxJobFencedParams{
				NowAt:          pgtype.Timestamptz{Time: now, Valid: true},
				ID:             jobB.ID,
				OrganizationID: f.orgA.ID,
				AttemptCount:   jobB.AttemptCount,
				LockedBy:       &wB,
			})
			if err != nil || affected != 1 {
				return fmt.Errorf("complete B: affected=%d err=%w", affected, err)
			}
			_, err = q.UpsertPRCheck(ctx, db.UpsertPRCheckParams{
				ID: newUUIDv7(), OrganizationID: f.orgA.ID, RepoID: f.repoA, PrID: f.prA,
				HeadCommitHash: f.c1Hash, TargetCommitHash: f.c0Hash, CheckType: "rag_contradictions",
				Status: "passed", FindingsJson: "[]", Summary: "worker B ok",
				NowAt: pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		}); err != nil {
			t.Fatalf("complete B falló: %v", err)
		}

		// Worker A despierta e intenta completar/sobrescribir pr_checks con status=failed.
		errA := postgres.WithTenantTx(ctx, f.workerPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			affected, err := q.CompleteOutboxJobFenced(ctx, db.CompleteOutboxJobFencedParams{
				NowAt:          pgtype.Timestamptz{Time: now.Add(time.Second), Valid: true},
				ID:             jobA.ID,
				OrganizationID: f.orgA.ID,
				AttemptCount:   jobA.AttemptCount,
				LockedBy:       &wA,
			})
			if err != nil {
				return err
			}
			if affected == 0 {
				return ErrLeaseLost
			}
			_, err = q.UpsertPRCheck(ctx, db.UpsertPRCheckParams{
				ID: newUUIDv7(), OrganizationID: f.orgA.ID, RepoID: f.repoA, PrID: f.prA,
				HeadCommitHash: f.c1Hash, TargetCommitHash: f.c0Hash, CheckType: "rag_contradictions",
				Status: "failed", CriticalCount: 1, FindingsJson: "[]", Summary: "worker A tardío",
				NowAt: pgtype.Timestamptz{Time: now.Add(time.Second), Valid: true},
			})
			return err
		})
		if !errors.Is(errA, ErrLeaseLost) {
			t.Fatalf("Worker A debía recibir ErrLeaseLost, obtuve: %v", errA)
		}

		// Confirmar que pr_checks sigue con el resultado de Worker B.
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			checks, err := q.ListPRChecksByPair(ctx, db.ListPRChecksByPairParams{
				OrganizationID: f.orgA.ID, RepoID: f.repoA, PrID: f.prA,
				HeadCommitHash: f.c1Hash, TargetCommitHash: f.c0Hash,
			})
			if err != nil {
				return err
			}
			if len(checks) != 1 || checks[0].Status != "passed" || checks[0].Summary != "worker B ok" {
				t.Fatalf("pr_checks fue sobrescrito por worker A: %+v", checks)
			}
			return nil
		}); err != nil {
			t.Fatalf("verificar pr_checks: %v", err)
		}
	})

	t.Run("RF-4: SweepExpiredFinalAttemptJobs mueve intento final expirado a dead_letter, pr_checks=error y audit_logs", func(t *testing.T) {
		if _, err := f.superPool.Exec(ctx, `TRUNCATE TABLE outbox_jobs`); err != nil {
			t.Fatalf("truncate outbox_jobs: %v", err)
		}
		key := "sweep-final-" + uuid.NewString()
		var jobID uuid.UUID
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			res, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: key, PayloadJSON: `{"sweep":true}`, MaxAttempts: 1,
			}, now.Add(-3*time.Second))
			jobID = res.JobID
			return err
		}); err != nil {
			t.Fatalf("enqueue sweep: %v", err)
		}
		deadWorker := "dead-worker"
		if _, err := db.New(f.workerPool).ClaimNextOutboxJob(ctx, db.ClaimNextOutboxJobParams{
			LockedBy:       &deadWorker,
			LeaseExpiresAt: pgtype.Timestamptz{Time: now.Add(-time.Second), Valid: true},
			NowAt:          pgtype.Timestamptz{Time: now.Add(-2 * time.Second), Valid: true},
		}); err != nil {
			t.Fatalf("claim sweep: %v", err)
		}

		wp, err := NewWorkerPool(f.workerPool, f.kp.PrivateKey, WorkerConfig{WorkerID: "sweeper", Concurrency: 1})
		if err != nil {
			t.Fatalf("NewWorkerPool: %v", err)
		}
		var dlCalled atomic.Bool
		_ = wp.RegisterHandler(JobTypePRCheckRAG, &funcHandler{
			onDeadLetter: func(ctx context.Context, q *db.Queries, job Job, errCode, _ string, ts time.Time) error {
				dlCalled.Store(true)
				if errCode != errCodeLeaseExpired {
					t.Errorf("error code inesperado: %q", errCode)
				}
				_, err := q.UpsertPRCheck(ctx, db.UpsertPRCheckParams{
					ID: newUUIDv7(), OrganizationID: f.orgA.ID, RepoID: f.repoA, PrID: f.prA,
					HeadCommitHash: f.c1Hash, TargetCommitHash: f.c0Hash, CheckType: "rag_contradictions",
					Status: "error", FindingsJson: "[]", Summary: "lease expirado",
					NowAt: pgtype.Timestamptz{Time: ts, Valid: true},
				})
				return err
			},
		})

		if err := wp.sweepExpiredFinalAttempts(ctx); err != nil {
			t.Fatalf("sweepExpiredFinalAttempts: %v", err)
		}
		if !dlCalled.Load() {
			t.Fatal("OnDeadLetter no fue invocado en sweep")
		}
		row, err := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: key,
		})
		if err != nil || row.ID != jobID || row.Status != StatusDeadLetter || row.LastErrorCode != errCodeLeaseExpired {
			t.Fatalf("estado post-sweep inesperado: %+v err=%v", row, err)
		}
		if err := postgres.VerifyOrgAuditChain(ctx, f.appPool, f.orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain: %v", err)
		}
	})
}

func TestRF5_IdleZeroQueriesColdStartNotifyAndAfterFunc(t *testing.T) {
	tracer := &countingTracer{}
	f := requireOutboxFixture(t, tracer)
	ctx := context.Background()
	enq := NewEnqueuer(nil)
	now := time.Now().UTC().Truncate(time.Microsecond)

	// 1. Insertar trabajo antes de arrancar (cold start).
	coldKey := "cold-" + uuid.NewString()
	if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
		_, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
			OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: coldKey, PayloadJSON: `{"cold":true}`,
		}, now)
		return err
	}); err != nil {
		t.Fatalf("enqueue cold: %v", err)
	}

	var (
		coldDone  = make(chan struct{}, 1)
		retryDone = make(chan struct{}, 1)
		attempts  atomic.Int32
	)
	wp, err := NewWorkerPool(f.workerPool, f.kp.PrivateKey, WorkerConfig{
		WorkerID:    "idle-worker",
		Concurrency: 1,
		BaseBackoff: 150 * time.Millisecond,
		MaxBackoff:  200 * time.Millisecond,
		JitterRatio: 0.05,
	})
	if err != nil {
		t.Fatalf("NewWorkerPool: %v", err)
	}
	_ = wp.RegisterHandler(JobTypePRCheckRAG, &funcHandler{
		execute: func(_ context.Context, _ *pgxpool.Pool, job Job) (func(context.Context, *db.Queries, time.Time) error, error) {
			if job.DedupeKey == coldKey {
				select {
				case coldDone <- struct{}{}:
				default:
				}
				return nil, nil
			}
			if attempts.Add(1) == 1 {
				return nil, errors.New("fallo transitorio para probar AfterFunc")
			}
			select {
			case retryDone <- struct{}{}:
			default:
			}
			return nil, nil
		},
	})

	runCtx, cancel := context.WithCancel(ctx)
	doneCh := make(chan error, 1)
	go func() { doneCh <- wp.Run(runCtx) }()

	// Esperar drenado en cold start sin Notify().
	select {
	case <-coldDone:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("timeout esperando drenado cold start")
	}

	// 2. Verificar reposo: timer inactivo y 0 consultas SQL durante 300ms.
	time.Sleep(150 * time.Millisecond)
	if wp.ActiveWakeupTimer() {
		cancel()
		t.Fatal("ActiveWakeupTimer debía ser false con la cola vacía")
	}
	beforeIdle := tracer.count.Load()
	time.Sleep(300 * time.Millisecond)
	afterIdle := tracer.count.Load()
	if afterIdle != beforeIdle {
		cancel()
		t.Fatalf("el worker ejecutó %d consultas SQL estando en reposo", afterIdle-beforeIdle)
	}

	// 3. Ráfaga no bloqueante de Notify() y reintento diferido en memoria (time.AfterFunc).
	for range 10 {
		wp.Notify()
	}
	retryKey := "afterfunc-" + uuid.NewString()
	if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
		_, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
			OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: retryKey, PayloadJSON: `{"retry":true}`,
		}, time.Now().UTC())
		return err
	}); err != nil {
		cancel()
		t.Fatalf("enqueue retryKey: %v", err)
	}
	wp.Notify()

	select {
	case <-retryDone:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("timeout esperando reintento diferido vía time.AfterFunc")
	}
	if attempts.Load() != 2 {
		cancel()
		t.Fatalf("esperaba 2 intentos, obtuve %d", attempts.Load())
	}

	time.Sleep(150 * time.Millisecond)
	if wp.ActiveWakeupTimer() {
		cancel()
		t.Fatal("ActiveWakeupTimer debía volver a false tras completar el reintento")
	}

	cancel()
	if err := <-doneCh; err != nil {
		t.Fatalf("Run RF-5: %v", err)
	}
}

func TestRF6_RetriesPermanentErrorDeadLetterAndGracefulShutdown(t *testing.T) {
	f := requireOutboxFixture(t, nil)
	ctx := context.Background()
	enq := NewEnqueuer(nil)
	now := time.Now().UTC().Truncate(time.Microsecond)

	t.Run("RF-6: 5 fallos transitorios y PermanentError terminan en dead_letter con auditoría system", func(t *testing.T) {
		transKey := "trans-dead-" + uuid.NewString()
		permKey := "perm-dead-" + uuid.NewString()
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: transKey, PayloadJSON: `{"k":"trans"}`,
			}, now); err != nil {
				return err
			}
			_, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: permKey, PayloadJSON: `{"k":"perm"}`,
			}, now)
			return err
		}); err != nil {
			t.Fatalf("enqueue RF-6: %v", err)
		}

		var (
			transAttempts atomic.Int32
			permAttempts  atomic.Int32
		)
		wp, err := NewWorkerPool(f.workerPool, f.kp.PrivateKey, WorkerConfig{
			WorkerID:    "dl-worker",
			Concurrency: 2,
			BaseBackoff: 30 * time.Millisecond,
			MaxBackoff:  60 * time.Millisecond,
			JitterRatio: 0.05,
		})
		if err != nil {
			t.Fatalf("NewWorkerPool: %v", err)
		}
		_ = wp.RegisterHandler(JobTypePRCheckRAG, &funcHandler{
			execute: func(_ context.Context, _ *pgxpool.Pool, job Job) (func(context.Context, *db.Queries, time.Time) error, error) {
				if job.DedupeKey == permKey {
					permAttempts.Add(1)
					return nil, &PermanentError{Code: "PR_NOT_FOUND", Detail: "error permanente de prueba"}
				}
				transAttempts.Add(1)
				return nil, errors.New("fallo transitorio persistente")
			},
		})

		runCtx, cancel := context.WithCancel(ctx)
		doneCh := make(chan error, 1)
		go func() { doneCh <- wp.Run(runCtx) }()

		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			rT, errT := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
				OrganizationID: f.orgA.ID, DedupeKey: transKey,
			})
			rP, errP := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
				OrganizationID: f.orgA.ID, DedupeKey: permKey,
			})
			if errT == nil && errP == nil && rT.Status == StatusDeadLetter && rP.Status == StatusDeadLetter {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		cancel()
		if err := <-doneCh; err != nil {
			t.Fatalf("Run RF-6: %v", err)
		}

		if transAttempts.Load() != 5 || permAttempts.Load() != 1 {
			t.Fatalf("intentos inesperados: trans=%d (esp 5) perm=%d (esp 1)", transAttempts.Load(), permAttempts.Load())
		}
		rowT, _ := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: transKey,
		})
		rowP, _ := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: permKey,
		})
		if rowT.Status != StatusDeadLetter || !rowT.DeadLetteredAt.Valid {
			t.Fatalf("job transitorio no está en dead_letter: %+v", rowT)
		}
		if rowP.Status != StatusDeadLetter || rowP.LastErrorCode != "PR_NOT_FOUND" {
			t.Fatalf("job permanente inesperado: %+v", rowP)
		}
		if err := postgres.VerifyOrgAuditChain(ctx, f.appPool, f.orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain: %v", err)
		}
	})

	t.Run("RF-6: SIGTERM libera leases propios inmediatamente sin decrementar attempt_count y sin fugas de goroutines", func(t *testing.T) {
		if _, err := f.superPool.Exec(ctx, `TRUNCATE TABLE outbox_jobs`); err != nil {
			t.Fatalf("truncate: %v", err)
		}
		kPending := "sigterm-pend-" + uuid.NewString()
		kFinal := "sigterm-final-" + uuid.NewString()
		if err := postgres.WithTenantTx(ctx, f.appPool, f.orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: kPending, PayloadJSON: `{"s":1}`, MaxAttempts: 5,
			}, now); err != nil {
				return err
			}
			_, err := enq.EnqueueTx(ctx, q, EnqueueRequest{
				OrganizationID: f.orgA.ID, JobType: JobTypePRCheckRAG, DedupeKey: kFinal, PayloadJSON: `{"s":2}`, MaxAttempts: 1,
			}, now)
			return err
		}); err != nil {
			t.Fatalf("enqueue sigterm: %v", err)
		}

		started := make(chan struct{}, 2)
		wp, err := NewWorkerPool(f.workerPool, f.kp.PrivateKey, WorkerConfig{
			WorkerID:        "sigterm-worker",
			Concurrency:     2,
			ShutdownTimeout: 3 * time.Second,
		})
		if err != nil {
			t.Fatalf("NewWorkerPool: %v", err)
		}
		_ = wp.RegisterHandler(JobTypePRCheckRAG, &funcHandler{
			execute: func(hCtx context.Context, _ *pgxpool.Pool, _ Job) (func(context.Context, *db.Queries, time.Time) error, error) {
				started <- struct{}{}
				<-hCtx.Done()
				return nil, hCtx.Err()
			},
		})

		runCtx, cancel := context.WithCancel(ctx)
		doneCh := make(chan error, 1)
		go func() { doneCh <- wp.Run(runCtx) }()

		for range 2 {
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				cancel()
				t.Fatal("timeout esperando inicio de handlers para SIGTERM")
			}
		}

		cancel()
		select {
		case err := <-doneCh:
			if err != nil {
				t.Fatalf("Run retornó error en shutdown: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timeout esperando shutdown de WorkerPool")
		}

		rowP, _ := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: kPending,
		})
		if rowP.Status != StatusPending || rowP.AttemptCount != 1 || rowP.LockedBy != nil || rowP.LeaseExpiresAt.Valid {
			t.Fatalf("job < max_attempts no se liberó correctamente en SIGTERM: %+v", rowP)
		}
		rowF, _ := db.New(f.appPool).GetOutboxJobByOrgAndDedupeKey(ctx, db.GetOutboxJobByOrgAndDedupeKeyParams{
			OrganizationID: f.orgA.ID, DedupeKey: kFinal,
		})
		if rowF.Status != StatusDeadLetter || rowF.LastErrorCode != errCodeShutdownMax {
			t.Fatalf("job >= max_attempts no pasó a dead_letter en SIGTERM: %+v", rowF)
		}

		// Verificar que no queden goroutines vivas de internal/outbox (dando margen mínimo al planificador).
		time.Sleep(50 * time.Millisecond)
		buf := make([]byte, 1<<20)
		stack := string(buf[:runtime.Stack(buf, true)])
		if strings.Contains(stack, "(*WorkerPool).executeClaimedJob") || strings.Contains(stack, "(*WorkerPool).Run(") {
			t.Fatalf("se detectaron goroutines fugadas de internal/outbox tras shutdown:\n%s", stack)
		}
	})
}

func TestNewWorkerPoolValidation(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	_ = pub
	if _, err := NewWorkerPool(nil, priv, WorkerConfig{}); err == nil {
		t.Fatal("esperaba error con pool nil")
	}
	if _, err := NewWorkerPool(&pgxpool.Pool{}, ed25519.PrivateKey("short"), WorkerConfig{}); err == nil {
		t.Fatal("esperaba error con clave privada corta")
	}
	if _, err := NewWorkerPool(&pgxpool.Pool{}, priv, WorkerConfig{JitterRatio: 1.5}); err == nil {
		t.Fatal("esperaba error con JitterRatio > 1")
	}
	if _, err := NewWorkerPool(&pgxpool.Pool{}, priv, WorkerConfig{BaseBackoff: 10 * time.Second, MaxBackoff: 5 * time.Second}); err == nil {
		t.Fatal("esperaba error con MaxBackoff < BaseBackoff")
	}
}
