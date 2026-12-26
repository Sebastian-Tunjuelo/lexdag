-- name: EnqueueOutboxJob :one
INSERT INTO outbox_jobs (
    id,
    organization_id,
    job_type,
    dedupe_key,
    payload_json,
    status,
    attempt_count,
    max_attempts,
    run_after,
    created_at,
    updated_at
)
VALUES (
    sqlc.arg(id),
    sqlc.arg(organization_id),
    sqlc.arg(job_type),
    sqlc.arg(dedupe_key),
    sqlc.arg(payload_json)::text::jsonb,
    'pending',
    0,
    sqlc.arg(max_attempts),
    sqlc.arg(run_after),
    sqlc.arg(now_at),
    sqlc.arg(now_at)
)
ON CONFLICT (organization_id, dedupe_key) DO NOTHING
RETURNING
    id,
    organization_id,
    job_type,
    dedupe_key,
    payload_json,
    status,
    attempt_count,
    max_attempts,
    run_after,
    locked_by,
    lease_expires_at,
    last_error_code,
    last_error_detail,
    created_at,
    updated_at,
    completed_at,
    dead_lettered_at;

-- name: RequeueOutboxJob :one
INSERT INTO outbox_jobs (
    id,
    organization_id,
    job_type,
    dedupe_key,
    payload_json,
    status,
    attempt_count,
    max_attempts,
    run_after,
    created_at,
    updated_at
)
VALUES (
    sqlc.arg(id),
    sqlc.arg(organization_id),
    sqlc.arg(job_type),
    sqlc.arg(dedupe_key),
    sqlc.arg(payload_json)::text::jsonb,
    'pending',
    0,
    sqlc.arg(max_attempts),
    sqlc.arg(now_at),
    sqlc.arg(now_at),
    sqlc.arg(now_at)
)
ON CONFLICT (organization_id, dedupe_key) DO UPDATE SET
    job_type = EXCLUDED.job_type,
    payload_json = EXCLUDED.payload_json,
    status = 'pending',
    attempt_count = CASE
        WHEN outbox_jobs.status = 'pending' THEN outbox_jobs.attempt_count
        ELSE 0
    END,
    max_attempts = CASE
        WHEN outbox_jobs.status = 'pending' THEN outbox_jobs.max_attempts
        ELSE EXCLUDED.max_attempts
    END,
    run_after = CASE
        WHEN outbox_jobs.status = 'pending' THEN LEAST(outbox_jobs.run_after, EXCLUDED.run_after)
        ELSE EXCLUDED.run_after
    END,
    locked_by = NULL,
    lease_expires_at = NULL,
    last_error_code = CASE
        WHEN outbox_jobs.status = 'pending' THEN outbox_jobs.last_error_code
        ELSE ''
    END,
    last_error_detail = CASE
        WHEN outbox_jobs.status = 'pending' THEN outbox_jobs.last_error_detail
        ELSE ''
    END,
    completed_at = NULL,
    dead_lettered_at = NULL,
    updated_at = EXCLUDED.updated_at
WHERE NOT (
    outbox_jobs.status = 'processing'
    AND outbox_jobs.lease_expires_at IS NOT NULL
    AND outbox_jobs.lease_expires_at > EXCLUDED.updated_at
)
RETURNING
    id,
    organization_id,
    job_type,
    dedupe_key,
    payload_json,
    status,
    attempt_count,
    max_attempts,
    run_after,
    locked_by,
    lease_expires_at,
    last_error_code,
    last_error_detail,
    created_at,
    updated_at,
    completed_at,
    dead_lettered_at;

-- name: GetOutboxJobByOrgAndDedupeKey :one
SELECT
    id,
    organization_id,
    job_type,
    dedupe_key,
    payload_json,
    status,
    attempt_count,
    max_attempts,
    run_after,
    locked_by,
    lease_expires_at,
    last_error_code,
    last_error_detail,
    created_at,
    updated_at,
    completed_at,
    dead_lettered_at
FROM outbox_jobs
WHERE organization_id = $1 AND dedupe_key = $2;

-- name: ClaimNextOutboxJob :one
WITH candidate AS (
    SELECT id
    FROM outbox_jobs
    WHERE (
        status = 'pending'
        AND run_after <= sqlc.arg(now_at)::timestamptz
        AND attempt_count < max_attempts
    )
    OR (
        status = 'processing'
        AND lease_expires_at <= sqlc.arg(now_at)::timestamptz
        AND attempt_count < max_attempts
    )
    ORDER BY
        CASE WHEN status = 'pending' THEN run_after ELSE lease_expires_at END ASC,
        created_at ASC,
        id ASC
    LIMIT 1
    FOR UPDATE SKIP LOCKED
)
UPDATE outbox_jobs AS j
SET status = 'processing',
    attempt_count = j.attempt_count + 1,
    locked_by = sqlc.arg(locked_by),
    lease_expires_at = sqlc.arg(lease_expires_at),
    completed_at = NULL,
    dead_lettered_at = NULL,
    updated_at = sqlc.arg(now_at)::timestamptz
FROM candidate
WHERE j.id = candidate.id
RETURNING
    j.id,
    j.organization_id,
    j.job_type,
    j.dedupe_key,
    j.payload_json,
    j.status,
    j.attempt_count,
    j.max_attempts,
    j.run_after,
    j.locked_by,
    j.lease_expires_at,
    j.last_error_code,
    j.last_error_detail,
    j.created_at,
    j.updated_at,
    j.completed_at,
    j.dead_lettered_at;

-- name: VerifyJobLeaseForUpdate :one
SELECT id
FROM outbox_jobs
WHERE id = sqlc.arg(id)
  AND organization_id = sqlc.arg(organization_id)
  AND status = 'processing'
  AND attempt_count = sqlc.arg(attempt_count)
  AND locked_by = sqlc.arg(locked_by)
  AND lease_expires_at > sqlc.arg(now_at)::timestamptz
FOR UPDATE;

-- name: CompleteOutboxJobFenced :execrows
UPDATE outbox_jobs
SET status = 'completed',
    locked_by = NULL,
    lease_expires_at = NULL,
    completed_at = sqlc.arg(now_at)::timestamptz,
    dead_lettered_at = NULL,
    updated_at = sqlc.arg(now_at)::timestamptz
WHERE id = sqlc.arg(id)
  AND organization_id = sqlc.arg(organization_id)
  AND status = 'processing'
  AND attempt_count = sqlc.arg(attempt_count)
  AND locked_by = sqlc.arg(locked_by);

-- name: FailOutboxJobForRetryFenced :execrows
UPDATE outbox_jobs
SET status = 'pending',
    run_after = sqlc.arg(run_after)::timestamptz,
    locked_by = NULL,
    lease_expires_at = NULL,
    last_error_code = sqlc.arg(last_error_code),
    last_error_detail = sqlc.arg(last_error_detail),
    completed_at = NULL,
    dead_lettered_at = NULL,
    updated_at = sqlc.arg(now_at)::timestamptz
WHERE id = sqlc.arg(id)
  AND organization_id = sqlc.arg(organization_id)
  AND status = 'processing'
  AND attempt_count = sqlc.arg(attempt_count)
  AND attempt_count < max_attempts
  AND locked_by = sqlc.arg(locked_by);

-- name: DeadLetterOutboxJobFenced :execrows
UPDATE outbox_jobs
SET status = 'dead_letter',
    locked_by = NULL,
    lease_expires_at = NULL,
    last_error_code = sqlc.arg(last_error_code),
    last_error_detail = sqlc.arg(last_error_detail),
    completed_at = NULL,
    dead_lettered_at = sqlc.arg(now_at)::timestamptz,
    updated_at = sqlc.arg(now_at)::timestamptz
WHERE id = sqlc.arg(id)
  AND organization_id = sqlc.arg(organization_id)
  AND status = 'processing'
  AND attempt_count = sqlc.arg(attempt_count)
  AND locked_by = sqlc.arg(locked_by);

-- name: SweepExpiredFinalAttemptJobs :many
SELECT
    id,
    organization_id,
    job_type,
    dedupe_key,
    payload_json,
    status,
    attempt_count,
    max_attempts,
    run_after,
    locked_by,
    lease_expires_at,
    last_error_code,
    last_error_detail,
    created_at,
    updated_at,
    completed_at,
    dead_lettered_at
FROM outbox_jobs
WHERE status = 'processing'
  AND attempt_count >= max_attempts
  AND lease_expires_at <= sqlc.arg(now_at)::timestamptz
ORDER BY lease_expires_at ASC, id ASC
LIMIT sqlc.arg(limit_rows);

-- name: ReleaseWorkerLeasesToPending :execrows
UPDATE outbox_jobs
SET status = 'pending',
    run_after = sqlc.arg(now_at)::timestamptz,
    locked_by = NULL,
    lease_expires_at = NULL,
    completed_at = NULL,
    dead_lettered_at = NULL,
    updated_at = sqlc.arg(now_at)::timestamptz
WHERE status = 'processing'
  AND locked_by = sqlc.arg(locked_by)
  AND attempt_count < max_attempts;

-- name: ListWorkerFinalAttemptLeases :many
SELECT
    id,
    organization_id,
    job_type,
    dedupe_key,
    payload_json,
    status,
    attempt_count,
    max_attempts,
    run_after,
    locked_by,
    lease_expires_at,
    last_error_code,
    last_error_detail,
    created_at,
    updated_at,
    completed_at,
    dead_lettered_at
FROM outbox_jobs
WHERE status = 'processing'
  AND locked_by = sqlc.arg(locked_by)
  AND attempt_count >= max_attempts
ORDER BY created_at ASC, id ASC;

-- name: ReleaseWorkerLeasesToDeadLetter :many
UPDATE outbox_jobs
SET status = 'dead_letter',
    locked_by = NULL,
    lease_expires_at = NULL,
    last_error_code = sqlc.arg(last_error_code),
    last_error_detail = sqlc.arg(last_error_detail),
    completed_at = NULL,
    dead_lettered_at = sqlc.arg(now_at)::timestamptz,
    updated_at = sqlc.arg(now_at)::timestamptz
WHERE status = 'processing'
  AND locked_by = sqlc.arg(locked_by)
  AND attempt_count >= max_attempts
RETURNING
    id,
    organization_id,
    job_type,
    dedupe_key,
    payload_json,
    status,
    attempt_count,
    max_attempts,
    run_after,
    locked_by,
    lease_expires_at,
    last_error_code,
    last_error_detail,
    created_at,
    updated_at,
    completed_at,
    dead_lettered_at;

-- name: GetNextOutboxWakeupAt :one
SELECT MIN(next_at)::timestamptz AS next_wakeup_at
FROM (
    SELECT MIN(run_after) AS next_at
    FROM outbox_jobs
    WHERE status = 'pending' AND attempt_count < max_attempts
    UNION ALL
    SELECT MIN(lease_expires_at) AS next_at
    FROM outbox_jobs
    WHERE status = 'processing'
) AS wakeups;
