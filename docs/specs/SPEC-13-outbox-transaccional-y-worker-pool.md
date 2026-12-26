# SPEC-13 — Outbox Transaccional y Worker Pool Resiliente

| Campo | Valor |
| --- | --- |
| Estado | Implementada |
| Etapa | 13 — Hito `v0.3` (Outbox Transaccional y Worker Pool) |
| Tareas | ENG-130, ENG-131, ENG-132, ENG-133 |
| Referencias | `.agents/CONTEXT.md` §2.3, §2.4, §4, §6, §9 (`D-10`, `D-11`, `D-12`, `D-16`), §11 · `GLOSSARY.md` · `SECURITY.md` · `docs/ARQUITECTURA.md` §1, §2, §3, §5, §6, §7 · `ADR-0004` · `ADR-0005` · `SPEC-06` · `SPEC-10` |
| Aprobada por / fecha | Sebastián Tunjuelo / 2026-12-25 |

## 1. Contexto y objetivo

Al completar el hito `v0.2` (`SPEC-06`..`SPEC-12`), `lexdagd` ejecuta de forma síncrona las verificaciones determinísticas (`dangling_refs` y `term_rules`) sobre las Propuestas de Cambio (`SPEC-10`). Para habilitar en `v0.3` el motor RAG híbrido y la detección asistida de contradicciones (`SPEC-14`) sin bloquear peticiones HTTP, sin introducir infraestructura adicional fuera del free-tier y sin impedir que Neon Free escale a cero, se necesita una cola de trabajos transaccional y resiliente respaldada por PostgreSQL ([`ADR-0005`](../adr/0005-outbox-transaccional-y-worker-pool.md)).

El objetivo de `SPEC-13` es implementar de extremo a extremo:

1. El **esquema transaccional `outbox_jobs`** (explícitamente fuera de RLS según [`ADR-0004`](../adr/0004-aislamiento-multi-tenant-y-rls.md)) y el **rol PostgreSQL de privilegio mínimo `lexdag_worker`** (`NOSUPERUSER`, `NOBYPASSRLS`) con políticas `FORCE ROW LEVEL SECURITY` dedicadas únicamente en las tablas multi-tenant que el worker necesita leer o actualizar.
2. El **motor `internal/outbox`** (`Enqueuer`, `WorkerPool` y despacho tipado de handlers) con `FOR UPDATE SKIP LOCKED`, señalización en memoria `notifyCh`, drenado inmediato al arrancar, despertar diferido en memoria (`time.AfterFunc`) exclusivamente para reintentos con `run_after` futuro o leases activos (**cero timers ni consultas en reposo**), backoff exponencial acotado, fencing simple monotónico con `attempt_count` + `locked_by` atómico con `pr_checks`, transición a `dead_letter` tras 5 intentos (incluyendo recuperación de intentos finales cuyo worker murió) y liberación inmediata de leases en `SIGTERM`.
3. La **integración transaccional con `internal/pr` y `cmd/lexdagd`**: al abrir (`POST .../prs`), sincronizar (`POST .../sync`) o re-disparar verificaciones (`POST .../checks/retry`) sin conflictos de merge, se inserta `pr_checks(rag_contradictions)` en estado `pending` (*fail-closed* en Compuerta 4) y se encola/reencola atómicamente el trabajo `pr_check_rag` en `outbox_jobs`, manteniendo 100 % intacto el contrato OpenAPI 3.1 consumido por `web/` y dejando lista la interfaz `RAGAnalyzer` que `SPEC-14` implementará.

## 2. Alcance

- **Incluye:**
  - Creación del rol `lexdag_worker` (`NOSUPERUSER`, `NOBYPASSRLS`) en `docker/postgres/init/01-roles.sql` y validación fail-fast de `LEXDAG_WORKER_DSN` en `cmd/lexdagd/config.go` + `postgres.VerifyRoleSafety` en `cmd/lexdagd/server.go`.
  - Migraciones incrementales reversibles `goose` (`0010_outbox_jobs.sql` y `0011_outbox_worker_rls_and_grants.sql`) y consultas `sqlc` en `internal/storage/postgres/queries/outbox.sql` (sin `SELECT *` ni `RETURNING *`, usando `::text::jsonb` para compatibilidad con `QueryExecModeSimpleProtocol`).
  - Redacción de [`ADR-0005`](../adr/0005-outbox-transaccional-y-worker-pool.md) en estado `proposed` (pasa a `accepted` al cierre de `v0.3`).
  - Paquete `internal/outbox`: `Enqueuer` (encolado idempotente y `Requeue` explícito), `WorkerPool` (concurrencia acotada, `SKIP LOCKED`, `notifyCh`, drenado al arranque, despertar diferido único vía `time.AfterFunc`, backoff exponencial con jitter acotado, fencing atómico `attempt_count` + `locked_by`, barrido de leases expirados en intento final, `dead_letter` con auditoría `actor_type = 'system'` y liberación ordenada en `SIGTERM` sin fugas de goroutines).
  - Integración en `internal/pr` (`ServiceOptions.Outbox`, constante `CheckRAGContradictions = "rag_contradictions"`, encolado transaccional en `Create`/`Sync`/`RetryChecks`, `RequiredCheckTypes` incluyendo `rag_contradictions` cuando `Outbox != nil`) y handler `PRCheckRAGHandler` sobre una interfaz `RAGAnalyzer` intercambiable (con implementación por defecto `NoopRAGAnalyzer` en `SPEC-13` hasta activar `SPEC-14`).
  - Actualización de `.env.example`, `justfile`, `.github/workflows/ci.yml` y `internal/storage/postgres/integration_test.go` (`wantTables` + pruebas de rol/RLS de `lexdag_worker`), más suite completa `RF-1`..`RF-8` contra PostgreSQL 17 real con `-race`.
- **No incluye (y dónde se cubre):**
  - Generación de embeddings `pgvector`, búsqueda híbrida FTS `'spanish'`/`unaccent` + RRF, cliente Gemini/Fakes y validación anti-*prompt injection* de hallazgos LLM → `SPEC-14` (`ADR-0006`).
  - Métricas OpenTelemetry, spans de tracing del worker y despliegue en Render Free / Neon Free → `SPEC-17`.
  - Cambios en `web/` o en el contrato OpenAPI 3.1 (las vistas `PRChecksTab` y el polling condicional de `SPEC-12` ya soportan `pending`/`running`/`passed`/`failed`/`error`) → sin cambios en esta spec.
  - Colas externas (Redis/SQS/NATS), `LISTEN`/`NOTIFY` sobre PgBouncer o *tickers* periódicos en reposo → descartados por `D-12` y [`ADR-0005`](../adr/0005-outbox-transaccional-y-worker-pool.md).

## 3. Requisitos funcionales

**RF-1 — Rol mínimo `lexdag_worker`, esquema `outbox_jobs` (`0010`–`0011`), RLS dedicado y `sqlc`.**

- **Dado** PostgreSQL 17 inicializado con `docker/postgres/init/01-roles.sql` (roles `lexdag_migrator`, `lexdag_app` y `lexdag_worker`, todos con `NOSUPERUSER NOBYPASSRLS`) y las migraciones `0001..0009`
  **Cuando** se ejecutan `goose up`, `goose down` (revirtiendo `0011` y `0010`) y nuevamente `goose up`, junto con `just sqlc-gen`, `just sqlc-vet` y `just check-guardrails`
  **Entonces**:
  1. `0010_outbox_jobs.sql` crea la tabla `outbox_jobs` fuera de RLS (`ADR-0004`) con restricciones `CHECK` estrictas de máquina de estados (`pending` exige `attempt_count < max_attempts`; `processing` exige `locked_by IS NOT NULL`, `lease_expires_at IS NOT NULL` y `attempt_count >= 1`; `completed` exige `completed_at IS NOT NULL`; `dead_letter` exige `dead_lettered_at IS NOT NULL`), unicidad `(organization_id, dedupe_key)` e índices parciales para filas `pending` y `processing`.
  2. `0011_outbox_worker_rls_and_grants.sql` otorga a `lexdag_worker` únicamente `SELECT, UPDATE` sobre `outbox_jobs` (sin `INSERT`, `DELETE` ni `TRUNCATE`), `SELECT` sobre `repositories`, `branches`, `commits`, `commit_documents` y `pull_requests`, `SELECT, INSERT, UPDATE` sobre `pr_checks` (sin `DELETE`), y `SELECT, INSERT` sobre `audit_logs` (con `REVOKE UPDATE, DELETE, TRUNCATE`), creando políticas `FORCE ROW LEVEL SECURITY` dedicadas `TO lexdag_worker` con `(SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)` en esas 7 tablas multi-tenant; y otorga a `lexdag_app` únicamente `SELECT, INSERT, UPDATE` sobre `outbox_jobs` (sin `DELETE`).
  3. `lexdag_worker` recibe error `permission denied` al intentar consultar o escribir en `users`, `sessions`, `personal_access_tokens`, `invitations`, `user_keys`, `server_keys`, `evidence_items`, `pr_citations` o `pr_reviews`, y recibe `0` filas / error RLS al leer tablas multi-tenant sin fijar `app.org_id` o con un `app.org_id` de otra organización.
  4. `just sqlc-gen`, `just sqlc-vet` y `just check-guardrails` terminan con código `0` y sin diferencias pendientes.

**RF-2 — Encolado transaccional idempotente y reencolado explícito (`Enqueuer`).**

- **Dado** una transacción multi-tenant abierta con `postgres.WithTenantTx` sobre `lexdag_app`
  **Cuando** se invoca `outbox.EnqueueTx` o `outbox.RequeueTx` para un `(organization_id, dedupe_key)`
  **Entonces**:
  1. `EnqueueTx` inserta una fila nueva en `status = 'pending'`, `attempt_count = 0`, `max_attempts = 5`, `run_after = now`; si ya existe una fila para `(organization_id, dedupe_key)` en `pending`, `processing` o `completed`, la operación es idempotente sin duplicar trabajos ni reiniciar un trabajo activo.
  2. Si la transacción que llamó a `EnqueueTx` hace rollback, no queda ninguna fila huérfana en `outbox_jobs`.
  3. `RequeueTx` (usado por `POST .../checks/retry`) respeta cualquier fila en `status = 'processing'` con `lease_expires_at > now` (devolviendo `RequeueAlreadyRunning = true` sin perturbar al worker activo); sobre filas en `pending` con `run_after` futuro adelanta `run_after = now` conservando `attempt_count`; sobre filas en `dead_letter`, `completed` o `processing` con lease expirado reinicia `status = 'pending'`, `attempt_count = 0`, `run_after = now`, limpia `locked_by`/`lease_expires_at`/`last_error_*`/`completed_at`/`dead_lettered_at` y actualiza `payload_json`.

**RF-3 — Reclamo concurrente `FOR UPDATE SKIP LOCKED`, contexto RLS por job y límite de concurrencia.**

- **Dado** múltiples trabajos `pending` pertenecientes a distintas organizaciones (`orgA` y `orgB`) y dos o más workers concurrentes (`WorkerPool` con `Concurrency >= 2`) ejecutándose con el rol `lexdag_worker`
  **Cuando** los workers drenan la cola simultáneamente
  **Entonces**:
  1. Cada trabajo es reclamado por exactamente un worker a la vez gracias a `FOR UPDATE SKIP LOCKED`, incrementando `attempt_count` en `1` y fijando `(locked_by, lease_expires_at = now + lease_ttl)`.
  2. El número de handlers ejecutándose en paralelo nunca supera `Concurrency`.
  3. Antes de ejecutar cualquier acceso a tablas multi-tenant del handler, el worker abre una transacción tenant con `SELECT set_config('app.org_id', $job_org_id, true)` y un intento del handler por leer datos de `orgB` durante un trabajo de `orgA` devuelve `0` filas (aislamiento `FORCE RLS`).
  4. Al completar con éxito, el trabajo pasa a `status = 'completed'` con `completed_at` fijado y `locked_by = NULL`, `lease_expires_at = NULL`, de forma atómica con el efecto persistente del handler (`ApplyResult`).

**RF-4 — Fencing simple monotónico (`attempt_count` + `locked_by`) y recuperación de leases expirados.**

- **Dado** un trabajo reclamado por Worker A (`attempt_count = 1`, `locked_by = workerA`) cuyo handler se retrasa más allá de `lease_expires_at`
  **Cuando** Worker B reclama el mismo trabajo tras vencer el lease (`attempt_count = 2`, `locked_by = workerB`), completa su ejecución y posteriormente Worker A despierta e intenta confirmar su resultado o reportar error
  **Entonces**:
  1. Worker B completa el trabajo y escribe su resultado en `pr_checks` de forma atómica en una sola transacción tenant.
  2. La sentencia de cierre o fallo de Worker A (`WHERE id = $1 AND status = 'processing' AND attempt_count = 1 AND locked_by = 'workerA'`) afecta `0` filas, revierte la transacción de Worker A y **nunca** sobrescribe `pr_checks` ni altera el estado `completed` de Worker B.
  3. Si un trabajo alcanza su intento final (`attempt_count = max_attempts`) y su worker muere sin completar ni liberar lease (`status = 'processing' AND lease_expires_at <= now`), el barrido de drenado (`SweepExpiredFinalAttemptJobs`) lo transiciona atómicamente a `dead_letter` con `last_error_code = 'LEASE_EXPIRED_MAX_ATTEMPTS'`, marca el `pr_check` asociado en `error` y audita `outbox.job_dead_lettered`.

**RF-5 — Cero timers/consultas en reposo, drenado al arranque, `notifyCh` y despertar diferido en memoria (`time.AfterFunc`).**

- **Dado** un `WorkerPool` conectado a PostgreSQL 17 (con observabilidad de consultas ejecutadas y estado de temporizador en memoria)
  **Cuando** se evalúan los escenarios de arranque, reposo, señalización inmediata y backoff diferido
  **Entonces**:
  1. **Drenado al arranque (cold start):** trabajos insertados en `pending` antes de iniciar `WorkerPool.Run` se reclaman y completan inmediatamente al arrancar sin necesidad de recibir `Notify()`.
  2. **Cero actividad en reposo (Neon Free):** una vez vaciada la cola (`GetNextWakeupTime` devuelve `NULL`), el pool desarma cualquier temporizador (`ActiveWakeupTimer() == false`) y ejecuta **0 consultas SQL** mientras permanezca en reposo sin nuevas llamadas a `Notify()`.
  3. **Despertar inmediato:** al llamar `Notify()` tras confirmar una transacción con un nuevo trabajo, el worker despierta de inmediato vía `notifyCh` (sin bloquear al llamador aunque se invoquen múltiples `Notify()` en ráfaga).
  4. **Backoff diferido en memoria:** cuando un handler devuelve un error transitorio con `attempt_count < max_attempts`, el trabajo vuelve a `pending` con `run_after = now + backoff(attempt_count)` y el pool programa exactamente **un** `time.AfterFunc` hasta `min(run_after)`; al cumplirse el plazo el trabajo se reintenta y completa automáticamente, tras lo cual el temporizador vuelve a quedar inactivo (`false`).

**RF-6 — Reintentos exponenciales, `dead_letter` (máx. 5 intentos) y liberación inmediata de leases en `SIGTERM`.**

- **Dado** trabajos con handlers configurados para fallar transitoriamente, fallar permanentemente (`outbox.PermanentError`) o quedar en ejecución al cancelarse el contexto del servidor (`SIGTERM`)
  **Cuando** el `WorkerPool` procesa dichos trabajos y luego recibe cancelación de contexto (`SIGTERM`)
  **Entonces**:
  1. Ante fallos transitorios repetidos, el trabajo se ejecuta exactamente `max_attempts = 5` veces siguiendo backoff exponencial creciente (`BaseBackoff * 2^(attempt-1)` acotado a `MaxBackoff`) y al fallar el 5.º intento transiciona a `status = 'dead_letter'`, registra `dead_lettered_at`, `last_error_code` y `last_error_detail` (sanitizado y acotado a 500 caracteres), marca `pr_checks(rag_contradictions)` en `status = 'error'` (*fail-closed*) y escribe `outbox.job_dead_lettered` en `audit_logs` con `actor_type = 'system'`.
  2. Ante `outbox.PermanentError`, el trabajo salta directamente a `status = 'dead_letter'` sin agotar reintentos innecesarios, aplicando el mismo marcado `error` en `pr_checks` y auditoría `system`.
  3. Al recibir cancelación de contexto (`SIGTERM`) mientras un trabajo está en `status = 'processing'`, el pool cancela su temporizador de despertar y el contexto del handler, espera la salida de las goroutines dentro de `ShutdownTimeout` y libera de inmediato los leases propios con un contexto acotado fresco: filas con `attempt_count < max_attempts` pasan a `status = 'pending'` con `run_after = now` (sin decrementar `attempt_count`, listas para que el siguiente worker las reclame sin esperar el lease de 2 min); filas que ya estaban en `attempt_count >= max_attempts` pasan a `dead_letter`; al terminar `Run`, no quedan goroutines fugadas.

**RF-7 — Integración con `pr.Service`, Compuerta 4 *fail-closed*, `POST .../checks/retry` y wiring en `cmd/lexdagd`.**

- **Dado** `lexdagd` ejecutándose con `LEXDAG_APP_DSN` (`lexdag_app`), `LEXDAG_WORKER_DSN` (`lexdag_worker`), `WorkerPool` y `pr.Service` conectado a `Outbox`
  **Cuando** se abre un PR (`POST .../prs`), se sincroniza (`POST .../sync`), se intenta fusionar antes/después de completar el job, y se dispara `POST .../checks/retry` sobre un job en backoff o `dead_letter`
  **Entonces**:
  1. `POST .../prs` y `POST .../sync` (con 0 conflictos) persisten atómicamente `dangling_refs`, `term_rules`, `pr_checks(rag_contradictions, status='pending')` y el trabajo `pr_check_rag` en `outbox_jobs`, notificando `notifyCh` tras el `Commit`; si existen conflictos de merge en `Create`, `rag_contradictions` queda en `pending` y no se encola un trabajo fútil.
  2. Mientras `rag_contradictions` esté en `pending`, `running` o `error`, `GET .../gates` reporta `ready_to_merge = false` (`CHECKS_UNRESOLVED` o `CHECKS_FAILED`) y `POST .../merge` responde `422 MERGE_GATE_BLOCKED` (*fail-closed*), manteniendo `GET .../checks` y `GET .../gates` 100 % libres de escrituras.
  3. El handler `PRCheckRAGHandler` (ejecutado por `lexdag_worker`) lee el estado del PR bajo `WithTenantTx`, omite limpiamente trabajos obsoletos si el PR dejó de estar `open` o si `(head, target)` ya fue superado, marca `pr_checks(rag_contradictions)` en `running` (con fencing) durante el análisis del `RAGAnalyzer` y actualiza atómicamente `outbox_jobs` → `completed` + `pr_checks` → `passed`/`failed`; cuando pasa con 0 críticos y el resto de compuertas se cumplen, `POST .../merge` completa con `200 OK`.
  4. `POST .../checks/retry` (protegido por RBAC `pr:draft|pr:review` y *rate limit* `429`) recomputa checks determinísticos y, si no hay conflictos, reencola el trabajo `pr_check_rag` (reviviendo un `dead_letter` o adelantando un `run_after` de backoff sin esperar a que venza), dejando `rag_contradictions` en `pending` (salvo si ya hay un lease activo) y notificando `notifyCh`.
  5. `cmd/lexdagd` valida `LEXDAG_WORKER_DSN` de forma *fail-fast* en `LoadConfig`, ejecuta `postgres.VerifyRoleSafety` en ambos pools (`app` y `worker`), arranca `WorkerPool` junto al servidor HTTP y coordina `httpSrv.Shutdown` + `workerPool.Stop` ante `SIGINT`/`SIGTERM`.

**RF-8 — Aislamiento multi-tenant, seguridad de privilegios y verificación de cadena `audit_logs` Ed25519.**

- **Dado** dos organizaciones `orgA` y `orgB` operando simultáneamente sobre `lexdagd` (`lexdag_app` + `lexdag_worker`) con eventos de usuario y eventos `system` (`outbox.job_dead_lettered`) intercalados
  **Cuando** el worker procesa trabajos de ambas organizaciones y se auditan permisos y la cadena criptográfica
  **Entonces**:
  1. Un trabajo de `orgA` nunca lee ni modifica `pull_requests`, `commits`, `pr_checks` ni `audit_logs` de `orgB`, incluso ante un `payload_json` manipulado con un `pr_id` o `repo_id` de `orgB` (`FORCE RLS` devuelve `0` filas y el trabajo falla de forma controlada sin fuga de datos).
  2. `postgres.VerifyOrgAuditChain` pasa sin errores en `orgA` y `orgB` verificando la serialización concurrente (`pg_advisory_xact_lock`) y firmas Ed25519 entre `lexdag_app` y `lexdag_worker`, sin contener PII, contenido contractual ni trazas internas en `audit_logs.metadata` ni en `outbox_jobs.last_error_detail`.

## 4. Reglas de negocio

- **Máquina de estados cerrada de `outbox_jobs`:**
  - `pending` → `processing` (reclamo `SKIP LOCKED`, `attempt_count = attempt_count + 1`, `locked_by`, `lease_expires_at`).
  - `processing` → `completed` (éxito con fencing `attempt_count` + `locked_by`, atómico con `ApplyResult`).
  - `processing` → `pending` (fallo transitorio con `attempt_count < max_attempts` y `run_after = now + backoff`, o liberación `SIGTERM` con `attempt_count < max_attempts` y `run_after = now`).
  - `processing` → `dead_letter` (fallo con `attempt_count >= max_attempts`, `PermanentError`, barrido de lease expirado en intento final o `SIGTERM` con `attempt_count >= max_attempts`).
  - `dead_letter` / `completed` / `pending` (con `run_after` futuro) / `processing` (con lease expirado) → `pending` (vía `RequeueTx` explícito desde `POST .../checks/retry`).
- **Política de backoff exponencial:** para el intento fallido `k` (`1 <= k < max_attempts`), `delay = min(BaseBackoff * 2^(k-1), MaxBackoff)`, más jitter uniforme acotado en `[0, delay * JitterRatio]`. Valores por defecto de producción: `BaseBackoff = 5s`, `MaxBackoff = 5m`, `JitterRatio = 0.2`, `MaxAttempts = 5`, `LeaseTTL = 2m`, `Concurrency = 2`.
- **Clave de deduplicación canónica:** para `job_type = "pr_check_rag"`, `dedupe_key = "pr_check:rag_contradictions:" + prID + ":" + headCommitHash + ":" + targetCommitHash`, acotada por `UNIQUE (organization_id, dedupe_key)`.
- **Compuerta 4 y retrocompatibilidad `v0.2`:**
  - Cuando `pr.Service` opera con `Outbox != nil` (siempre en `lexdagd`), `RequiredCheckTypes` es `["dangling_refs", "term_rules", "rag_contradictions"]`; si cualquiera falta para el par vigente `(head, target)` o está en `pending`/`running`/`failed`/`error`, Gate 4 falla cerrado.
  - Cuando `pr.Service` se instancia en pruebas unitarias o heredadas con `Outbox == nil`, mantiene `RequiredCheckTypes = ["dangling_refs", "term_rules"]` sin encolar trabajos.
- **Idempotencia ante cambios rápidos de PR:** si cuando el worker ejecuta `pr_check_rag` el PR ya está `merged`/`closed`, su `source_branch` fue borrada, o las cabezas vivas `(source_head, target_head)` ya no coinciden con el `payload_json`, el handler marca el trabajo como `completed` (omisión limpia sin reintentos y sin contaminar `pr_checks` del nuevo par).
- **Límites Render Free (512 MB) y Neon Free:**
  - Pool `lexdag_worker`: `MaxConns = 4`, `MinConns = 0`, `MaxConnIdleTime = 4m` (`< 5m`), `MaxConnLifetime = 30m`, `SimpleProtocol = cfg.DBSimpleProtocol`.
  - Cero goroutines de polling periódico; máximo 1 temporizador `time.AfterFunc` activo solo cuando hay `run_after` futuro o leases en curso.
  - `payload_json` de `outbox_jobs` almacena exclusivamente UUIDs y hashes SHA-256 hex (nunca texto contractual ni PII).

## 5. Contrato de API / Interfaces

### 5.1 Paquete `internal/outbox`

```go
package outbox

const (
	StatusPending    = "pending"
	StatusProcessing = "processing"
	StatusCompleted  = "completed"
	StatusDeadLetter = "dead_letter"

	JobTypePRCheckRAG = "pr_check_rag"

	DefaultConcurrency     = 2
	DefaultLeaseTTL        = 2 * time.Minute
	DefaultMaxAttempts     = 5
	DefaultBaseBackoff     = 5 * time.Second
	DefaultMaxBackoff      = 5 * time.Minute
	DefaultJitterRatio     = 0.2
	DefaultShutdownTimeout = 5 * time.Second
)

// PermanentError marca un fallo no recuperable que envía el job directo a dead_letter.
type PermanentError struct {
	Code   string
	Detail string
	Err    error
}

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

type EnqueueRequest struct {
	OrganizationID uuid.UUID
	JobType        string
	DedupeKey      string
	PayloadJSON    string
	MaxAttempts    int32 // 0 -> DefaultMaxAttempts (5)
}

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

type WorkerConfig struct {
	WorkerID        string        // único por instancia; si vacío se genera UUIDv7
	Concurrency     int           // por defecto 2
	LeaseTTL        time.Duration // por defecto 2m
	MaxAttempts     int32         // por defecto 5
	BaseBackoff     time.Duration // por defecto 5s
	MaxBackoff      time.Duration // por defecto 5m
	JitterRatio     float64       // [0, 1], por defecto 0.2
	ShutdownTimeout time.Duration // por defecto 5s
	Clock           func() time.Time
	Logger          *slog.Logger
}

type WorkerPool struct { /* workerPool, signer, cfg, handlers, notifyCh, wakeupTimer */ }

func NewWorkerPool(workerPool *pgxpool.Pool, signer ed25519.PrivateKey, cfg WorkerConfig) (*WorkerPool, error)
func (w *WorkerPool) RegisterHandler(jobType string, h Handler) error
func (w *WorkerPool) Notify()
func (w *WorkerPool) Run(ctx context.Context) error
func (w *WorkerPool) ActiveWakeupTimer() bool
```

### 5.2 Extensión en `internal/pr` (sin ruptura de `v0.2` ni OpenAPI)

```go
// internal/pr/types.go y internal/pr/outbox_rag.go
const CheckRAGContradictions = "rag_contradictions"

type ServiceOptions struct {
	Clock  func() time.Time
	Outbox outbox.Enqueuer // nil en pruebas unitarias v0.2; siempre activo en lexdagd
}

// RAGAnalysisInput entrega al analizador el árbol post-merge ya validado (SPEC-14).
type RAGAnalysisInput struct {
	OrganizationID   uuid.UUID
	RepoID           uuid.UUID
	PRID             uuid.UUID
	HeadCommitHash   string
	TargetCommitHash string
	LCACommitHash    string
	MergedTree       dag.TreeMergeResult
}

type RAGAnalysisResult struct {
	Status   string         // "passed" | "failed"
	Findings []CheckFinding // en SPEC-14 solo hallazgos validados contra texto normalizado
	Summary  string
}

// RAGAnalyzer desacopla SPEC-13 (outbox) del motor RAG híbrido + LLM (SPEC-14).
type RAGAnalyzer interface {
	Analyze(ctx context.Context, in RAGAnalysisInput) (RAGAnalysisResult, error)
}

// NoopRAGAnalyzer es la implementación por defecto en SPEC-13 hasta activar SPEC-14.
type NoopRAGAnalyzer struct{}
```

### 5.3 Superficie HTTP y variables de entorno (`cmd/lexdagd`)

- **Endpoints HTTP:** se reutilizan exactamente los contratos REST `Huma v2` de `SPEC-10` sin romper el esquema OpenAPI 3.1 de `web/`:
  - `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs` (`201`): incluye `rag_contradictions` en `status = "pending"` cuando `Outbox != nil`.
  - `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/sync` (`200`): reencola `pr_check_rag` para el nuevo `(new_head, target_head)`.
  - `GET /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/checks` y `GET .../gates` (`200`): estrictamente solo lectura, *fail-closed* si `rag_contradictions` no está `passed` con `critical_count = 0`.
  - `POST /api/v1/orgs/{orgId}/repos/{repoId}/prs/{prId}/checks/retry` (`200` / `429 RATE_LIMIT_EXCEEDED`): recomputa determinísticos + reencola `pr_check_rag` (reviviendo `dead_letter` o acelerando `run_after`) + notifica `notifyCh`.
- **Variables de entorno en `cmd/lexdagd`:**
  - `LEXDAG_WORKER_DSN` (**obligatoria**, DSN PostgreSQL para el rol `lexdag_worker`, validada con `VerifyRoleSafety`).
  - `LEXDAG_OUTBOX_CONCURRENCY` (opcional, entero `1..8`, por defecto `2`).
  - `LEXDAG_OUTBOX_LEASE_TTL` (opcional, duración `15s..15m`, por defecto `2m`).
- **Códigos de error estables HTTP:** todos los códigos HTTP usados (`MERGE_GATE_BLOCKED`, `RATE_LIMIT_EXCEEDED`, `CONFLICT`, `RESOURCE_NOT_FOUND`, `UNAUTHORIZED`, `FORBIDDEN`, `INTERNAL_ERROR`) ya están registrados en `docs/ARQUITECTURA.md` §7; no se requieren códigos nuevos en §7.

## 6. Modelo de datos

Migraciones secuenciales `goose` en `internal/storage/postgres/migrations/` (reversibles con `-- +goose Up` / `-- +goose Down`):

- `0010_outbox_jobs.sql`: crea la tabla `outbox_jobs` y sus índices parciales.
- `0011_outbox_worker_rls_and_grants.sql`: otorga permisos mínimos sobre `outbox_jobs` a `lexdag_app` y `lexdag_worker`, añade políticas `FORCE ROW LEVEL SECURITY` dedicadas `TO lexdag_worker` en las 7 tablas multi-tenant permitidas y revoca cualquier mutación sobre `audit_logs`.

### 6.1 Esquema de `outbox_jobs` y matriz de permisos/RLS

| Tabla | Clasificación RLS y permisos | Columnas y restricciones clave | Índices principales |
| --- | --- | --- | --- |
| `outbox_jobs` | **Excepción explícita fuera de RLS (`ADR-0004`)** · `lexdag_app`: `SELECT, INSERT, UPDATE` (sin `DELETE`, queries siempre filtradas por `organization_id`) · `lexdag_worker`: `SELECT, UPDATE` (sin `INSERT`, `DELETE`, `TRUNCATE`) | `id uuid PK`, `organization_id uuid NOT NULL FK organizations(id)`, `job_type text NOT NULL CHECK (job_type IN ('pr_check_rag'))`, `dedupe_key text NOT NULL CHECK (btrim(dedupe_key) <> '' AND char_length(dedupe_key) <= 300)`, `payload_json jsonb NOT NULL CHECK (jsonb_typeof(payload_json) = 'object')`, `status text NOT NULL CHECK (status IN ('pending','processing','completed','dead_letter'))`, `attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0)`, `max_attempts integer NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 20)`, `run_after timestamptz NOT NULL DEFAULT now()`, `locked_by text`, `lease_expires_at timestamptz`, `last_error_code text NOT NULL DEFAULT '' CHECK (char_length(last_error_code) <= 100)`, `last_error_detail text NOT NULL DEFAULT '' CHECK (char_length(last_error_detail) <= 500)`, `created_at timestamptz NOT NULL DEFAULT now()`, `updated_at timestamptz NOT NULL DEFAULT now()`, `completed_at timestamptz`, `dead_lettered_at timestamptz`. `CHECK` de invariantes de estado: `(status <> 'pending' OR (attempt_count < max_attempts AND locked_by IS NULL AND lease_expires_at IS NULL))`, `(status <> 'processing' OR (locked_by IS NOT NULL AND btrim(locked_by) <> '' AND lease_expires_at IS NOT NULL AND attempt_count >= 1 AND attempt_count <= max_attempts))`, `(status <> 'completed' OR (completed_at IS NOT NULL AND locked_by IS NULL AND lease_expires_at IS NULL))`, `(status <> 'dead_letter' OR (dead_lettered_at IS NOT NULL AND locked_by IS NULL AND lease_expires_at IS NULL))`. | `UNIQUE (organization_id, dedupe_key)`, `idx_outbox_jobs_claimable_pending (run_after ASC, created_at ASC, id ASC) WHERE status = 'pending'`, `idx_outbox_jobs_processing_lease (lease_expires_at ASC, id ASC) WHERE status = 'processing'`, `idx_outbox_jobs_locked_by (locked_by) WHERE status = 'processing'` |
| `repositories`, `branches`, `commits`, `commit_documents`, `pull_requests` *(políticas adicionales)* | **`FORCE RLS`** (ya habilitado) · `lexdag_worker`: solo `SELECT` + política `FOR SELECT TO lexdag_worker` | Sin cambios de columnas | Sin cambios |
| `pr_checks` *(política adicional)* | **`FORCE RLS`** (ya habilitado) · `lexdag_worker`: `SELECT, INSERT, UPDATE` (sin `DELETE`) + política `FOR ALL TO lexdag_worker` | Sin cambios de columnas | Sin cambios |
| `audit_logs` *(políticas adicionales)* | **`FORCE RLS`** (ya habilitado) · `lexdag_worker`: `SELECT, INSERT` (append-only, `REVOKE UPDATE, DELETE, TRUNCATE`) + políticas `FOR SELECT` y `FOR INSERT` `TO lexdag_worker` | Sin cambios de columnas | Sin cambios |

Todas las políticas `TO lexdag_worker` evalúan exactamente `organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid)`.

Consultas `sqlc` nuevas en `internal/storage/postgres/queries/outbox.sql` (enumerando columnas explícitamente y usando `::text::jsonb`): `EnqueueOutboxJob`, `RequeueOutboxJob`, `GetOutboxJobByOrgAndDedupeKey`, `ClaimNextOutboxJob`, `VerifyJobLeaseForUpdate`, `CompleteOutboxJobFenced`, `FailOutboxJobForRetryFenced`, `DeadLetterOutboxJobFenced`, `SweepExpiredFinalAttemptJobs`, `ReleaseWorkerLeasesToPending`, `ReleaseWorkerLeasesToDeadLetter` y `GetNextOutboxWakeupAt`.

## 7. Interfaz

No aplica — esta especificación no añade pantallas ni subcomandos CLI nuevos. La interfaz web existente de `SPEC-12` (`PRChecksTab` y el polling condicional de `PRDetailView` cuando hay checks en `pending`/`running`) y el endpoint `POST .../checks/retry` reflejan automáticamente los estados `pending`, `running`, `passed`, `failed` y `error` de `rag_contradictions` sin modificar el contrato OpenAPI 3.1.

## 8. Seguridad y privacidad

- **Principio de mínimo privilegio (`ADR-0004`, `ADR-0005`):** `lexdag_worker` tiene `NOSUPERUSER NOBYPASSRLS`, se valida al arranque con `postgres.VerifyRoleSafety`, no posee permisos sobre tablas de identidad/credenciales ni revisiones HITL y no puede insertar ni borrar filas en `outbox_jobs`.
- **Aislamiento multi-tenant estricto en ejecución:** aunque `outbox_jobs` está fuera de RLS para reclamar trabajos entre organizaciones, toda operación de lectura/escritura del handler en tablas de negocio corre exclusivamente dentro de `postgres.WithTenantTx(ctx, workerPool, job.OrganizationID, ...)` con `SELECT set_config('app.org_id', $1, true)` (nunca `SET LOCAL`).
- **Inmutabilidad de auditoría y cero PII:** `lexdag_worker` solo puede insertar eventos `actor_type = 'system'` en `audit_logs` firmados con Ed25519 (`LEXDAG_SIGNING_KEY`) y serializados por `organization_id` con `pg_advisory_xact_lock`. Ni `outbox_jobs.payload_json`, ni `outbox_jobs.last_error_detail`, ni `audit_logs.metadata`, ni los logs `slog` del worker contienen PII, correos, tokens, claves o contenido contractual.
- **Protección contra abuso y denegación de servicio:** `POST .../checks/retry` mantiene autenticación obligatoria, RBAC (`pr:draft` o `pr:review`), CSRF en sesión web y *rate limit* dedicado (`429 RATE_LIMIT_EXCEEDED` con `Retry-After`), además de deduplicación única por `(organization_id, dedupe_key)` para evitar amplificación de trabajos en `outbox_jobs`.

## 9. Pruebas

| RF | Nivel | Nombre de la prueba |
| -- | ----- | ------------------- |
| RF-1 | Integración (Postgres) + Herramientas | `RF-1: Migraciones goose 0010-0011 up/down/up, CHECK de estados en outbox_jobs, permisos mínimos y RLS de lexdag_worker, denegación en tablas sensibles, sqlc generate/vet y check-guardrails` |
| RF-2 | Integración (Postgres) | `RF-2: EnqueueTx idempotente y atómico con rollback, y RequeueTx respetando leases activos mientras revive dead_letter y acelera backoff` |
| RF-3 | Integración (Postgres + concurrencia) | `RF-3: Reclamo concurrente SKIP LOCKED sin doble ejecución entre múltiples workers, límite Concurrency y aislamiento FORCE RLS por job` |
| RF-4 | Integración (Postgres + concurrencia) | `RF-4: Fencing monotónico (attempt_count + locked_by) rechazando worker lento tras expiración de lease sin sobrescribir pr_checks y barrido SweepExpiredFinalAttemptJobs en intento final` |
| RF-5 | Integración (Postgres) + Unitaria | `RF-5: Drenado al arranque, cero consultas SQL y cero timers activos en reposo (Neon Free), despertar inmediato vía notifyCh y reintento diferido vía time.AfterFunc` |
| RF-6 | Integración (Postgres) + Unitaria | `RF-6: Backoff exponencial acotado, dead_letter tras 5 intentos y ante PermanentError (pr_checks error + audit_logs system), liberación inmediata de leases en SIGTERM sin fugas de goroutines` |
| RF-7 | Integración HTTP + Postgres | `RF-7: Flujo end-to-end PR Create/Sync/RetryChecks con outbox_jobs, Compuerta 4 fail-closed hasta completar rag_contradictions, reactivación de dead_letter vía POST /checks/retry y LoadConfig/Run de lexdagd con LEXDAG_WORKER_DSN` |
| RF-8 | Integración HTTP + Postgres (multi-tenant) | `RF-8: Aislamiento cross-tenant en worker ante payload manipulado y verificación integral VerifyOrgAuditChain con eventos intercalados de lexdag_app y lexdag_worker sin PII` |

## 10. Fuera de alcance y decisiones diferidas

- Implementación real de `RAGAnalyzer` (embeddings `pgvector` 768d exacto + FTS `'spanish'`/`unaccent` + RRF + cliente Gemini/Fakes + validación anti-*prompt injection*) → `SPEC-14` (`ADR-0006`).
- Suite de evaluación RAG con *Full-Context baseline* → `SPEC-15`.
- Instrumentación OpenTelemetry de spans/métricas del `WorkerPool` y validación en Render Free / Neon Free → `SPEC-17`.
- Promoción de [`ADR-0005`](../adr/0005-outbox-transaccional-y-worker-pool.md) de `proposed` a `accepted` → al cerrar `v0.3` (`SPEC-16`).

## 11. Preguntas abiertas

Ninguna a la fecha de esta versión.

## 12. Registro de cambios

| Fecha | Cambio | Motivo |
| ----- | ------ | ------ |
| 2026-12-25 | Creación en estado `En revisión` y redacción de `ADR-0005` (`proposed`) | Tarea `SPEC-13` del taskboard (`v0.3` — Etapa 13) |
| 2026-12-25 | Aprobada por líder humano (Sebastián Tunjuelo) | Aprobación de `SPEC-13` y sus 4 concreciones (`lexdag_worker`, fencing monotónico atómico, cero timers en reposo e integración `pr.Service`/`NoopRAGAnalyzer`); habilita `ENG-130..ENG-133` |
| 2026-12-25 | `Implementada` (`ENG-130..ENG-133`) | Migraciones `0010..0011`, rol `lexdag_worker` con RLS/grants mínimos, `internal/outbox`, integración `internal/pr`/`cmd/lexdagd`, CI y suite `RF-1..RF-8` en verde con `-race` sobre PostgreSQL 17 real (OpenAPI 3.1 sin cambios) |
