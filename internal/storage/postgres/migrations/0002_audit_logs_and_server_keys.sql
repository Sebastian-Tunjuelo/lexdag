-- +goose Up

CREATE TABLE server_keys (
    key_id     text PRIMARY KEY CHECK (key_id ~ '^[0-9a-f]{64}$'),
    public_key bytea NOT NULL UNIQUE CHECK (octet_length(public_key) = 32),
    label      text NOT NULL CHECK (btrim(label) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz
);

CREATE TABLE audit_logs (
    id              uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    seq             bigint NOT NULL CHECK (seq >= 1),
    version         smallint NOT NULL CHECK (version >= 1),
    actor_type      text NOT NULL CHECK (actor_type IN ('user', 'pat_personal', 'pat_agent', 'system')),
    actor_id        uuid REFERENCES users(id) ON DELETE RESTRICT,
    token_id        uuid REFERENCES personal_access_tokens(id) ON DELETE RESTRICT,
    action          text NOT NULL CHECK (btrim(action) <> ''),
    resource_type   text NOT NULL CHECK (btrim(resource_type) <> ''),
    resource_id     text NOT NULL CHECK (btrim(resource_id) <> ''),
    metadata        jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(metadata) = 'object'),
    created_at      timestamptz NOT NULL,
    prev_hash       text NOT NULL DEFAULT '' CHECK (
        (seq = 1 AND prev_hash = '')
        OR (seq > 1 AND prev_hash ~ '^[0-9a-f]{64}$')
    ),
    entry_hash      text NOT NULL CHECK (entry_hash ~ '^[0-9a-f]{64}$'),
    server_key_id   text NOT NULL REFERENCES server_keys(key_id) ON DELETE RESTRICT,
    signature_hex   text NOT NULL CHECK (signature_hex ~ '^[0-9a-f]{128}$'),
    CHECK (
        (actor_type = 'system' AND actor_id IS NULL AND token_id IS NULL)
        OR (actor_type = 'user' AND actor_id IS NOT NULL AND token_id IS NULL)
        OR (actor_type IN ('pat_personal', 'pat_agent') AND actor_id IS NOT NULL AND token_id IS NOT NULL)
    ),
    UNIQUE (organization_id, seq),
    UNIQUE (organization_id, entry_hash)
);

CREATE INDEX idx_audit_logs_org_created ON audit_logs (organization_id, created_at DESC);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION prevent_audit_logs_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'audit_logs es inmutable: operación % no permitida', TG_OP
        USING ERRCODE = '55000';
END;
$$;
-- +goose StatementEnd

-- Trigger a nivel sentencia para impedir UPDATE/DELETE silencioso (0 filas) incluso bajo FORCE RLS.
CREATE TRIGGER trg_audit_logs_immutable_stmt
    BEFORE UPDATE OR DELETE ON audit_logs
    FOR EACH STATEMENT
    EXECUTE FUNCTION prevent_audit_logs_mutation();

-- Trigger a nivel fila como defensa en profundidad adicional (incluso para roles con BYPASSRLS).
CREATE TRIGGER trg_audit_logs_immutable
    BEFORE UPDATE OR DELETE ON audit_logs
    FOR EACH ROW
    EXECUTE FUNCTION prevent_audit_logs_mutation();

CREATE TRIGGER trg_audit_logs_no_truncate
    BEFORE TRUNCATE ON audit_logs
    FOR EACH STATEMENT
    EXECUTE FUNCTION prevent_audit_logs_mutation();

-- +goose Down

DROP TRIGGER IF EXISTS trg_audit_logs_no_truncate ON audit_logs;
DROP TRIGGER IF EXISTS trg_audit_logs_immutable ON audit_logs;
DROP TRIGGER IF EXISTS trg_audit_logs_immutable_stmt ON audit_logs;
DROP FUNCTION IF EXISTS prevent_audit_logs_mutation();
DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS server_keys;
