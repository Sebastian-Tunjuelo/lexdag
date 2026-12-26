-- +goose Up

CREATE TABLE outbox_jobs (
    id                uuid PRIMARY KEY,
    organization_id   uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    job_type          text NOT NULL CHECK (job_type IN ('pr_check_rag')),
    dedupe_key        text NOT NULL CHECK (btrim(dedupe_key) <> '' AND char_length(dedupe_key) <= 300),
    payload_json      jsonb NOT NULL CHECK (jsonb_typeof(payload_json) = 'object'),
    status            text NOT NULL CHECK (status IN ('pending', 'processing', 'completed', 'dead_letter')),
    attempt_count     integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    max_attempts      integer NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 20),
    run_after         timestamptz NOT NULL DEFAULT now(),
    locked_by         text,
    lease_expires_at  timestamptz,
    last_error_code   text NOT NULL DEFAULT '' CHECK (char_length(last_error_code) <= 100),
    last_error_detail text NOT NULL DEFAULT '' CHECK (char_length(last_error_detail) <= 500),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    completed_at      timestamptz,
    dead_lettered_at  timestamptz,
    CONSTRAINT outbox_jobs_pending_chk CHECK (
        status <> 'pending' OR (
            attempt_count < max_attempts
            AND locked_by IS NULL
            AND lease_expires_at IS NULL
            AND completed_at IS NULL
            AND dead_lettered_at IS NULL
        )
    ),
    CONSTRAINT outbox_jobs_processing_chk CHECK (
        status <> 'processing' OR (
            locked_by IS NOT NULL
            AND btrim(locked_by) <> ''
            AND lease_expires_at IS NOT NULL
            AND attempt_count >= 1
            AND attempt_count <= max_attempts
            AND completed_at IS NULL
            AND dead_lettered_at IS NULL
        )
    ),
    CONSTRAINT outbox_jobs_completed_chk CHECK (
        status <> 'completed' OR (
            completed_at IS NOT NULL
            AND locked_by IS NULL
            AND lease_expires_at IS NULL
            AND dead_lettered_at IS NULL
        )
    ),
    CONSTRAINT outbox_jobs_dead_letter_chk CHECK (
        status <> 'dead_letter' OR (
            dead_lettered_at IS NOT NULL
            AND locked_by IS NULL
            AND lease_expires_at IS NULL
            AND completed_at IS NULL
        )
    ),
    UNIQUE (organization_id, dedupe_key)
);

CREATE INDEX idx_outbox_jobs_claimable_pending
    ON outbox_jobs (run_after ASC, created_at ASC, id ASC)
    WHERE status = 'pending';

CREATE INDEX idx_outbox_jobs_processing_lease
    ON outbox_jobs (lease_expires_at ASC, id ASC)
    WHERE status = 'processing';

CREATE INDEX idx_outbox_jobs_locked_by
    ON outbox_jobs (locked_by)
    WHERE status = 'processing';

-- +goose Down

DROP TABLE IF EXISTS outbox_jobs;
