-- +goose Up

CREATE TABLE organizations (
    id         uuid PRIMARY KEY,
    slug       text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9][a-z0-9_-]{0,63}$'),
    name       text NOT NULL CHECK (btrim(name) <> ''),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
    id              uuid PRIMARY KEY,
    email           text UNIQUE,
    display_name    text NOT NULL CHECK (btrim(display_name) <> ''),
    password_hash   text,
    is_active       boolean NOT NULL DEFAULT true,
    pseudonymized_at timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CHECK (email IS NULL OR (email = lower(btrim(email)) AND email <> '')),
    CHECK (
        (pseudonymized_at IS NULL AND email IS NOT NULL)
        OR (pseudonymized_at IS NOT NULL AND email IS NULL AND password_hash IS NULL AND is_active = false)
    )
);

CREATE TABLE memberships (
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    role            text NOT NULL CHECK (role IN ('owner', 'approver', 'editor', 'viewer')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, user_id)
);

CREATE INDEX idx_memberships_user_id ON memberships (user_id);

CREATE TABLE sessions (
    id           uuid PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash   bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    expires_at   timestamptz NOT NULL,
    revoked_at   timestamptz,
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    created_at   timestamptz NOT NULL DEFAULT now(),
    CHECK (expires_at > created_at)
);

CREATE INDEX idx_sessions_user_id ON sessions (user_id);
CREATE INDEX idx_sessions_active_expires_at ON sessions (expires_at) WHERE revoked_at IS NULL;

CREATE TABLE personal_access_tokens (
    id              uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    name            text NOT NULL CHECK (btrim(name) <> ''),
    kind            text NOT NULL CHECK (kind IN ('personal', 'agent')),
    token_prefix    text NOT NULL CHECK (btrim(token_prefix) <> ''),
    token_hash      bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    scopes          text[] NOT NULL CHECK (
        cardinality(scopes) > 0
        AND scopes <@ ARRAY['repo:read', 'repo:write', 'pr:draft', 'pr:review', 'pr:merge', 'evidence:write', 'admin']::text[]
    ),
    expires_at      timestamptz,
    revoked_at      timestamptz,
    last_used_at    timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CHECK (kind <> 'agent' OR NOT (scopes && ARRAY['pr:review', 'pr:merge', 'admin']::text[])),
    CHECK (expires_at IS NULL OR expires_at > created_at)
);

CREATE INDEX idx_pats_org_user ON personal_access_tokens (organization_id, user_id);

CREATE TABLE invitations (
    id              uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    email           text NOT NULL CHECK (email = lower(btrim(email)) AND email <> ''),
    role            text NOT NULL CHECK (role IN ('owner', 'approver', 'editor', 'viewer')),
    token_hash      bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    invited_by      uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    expires_at      timestamptz NOT NULL,
    accepted_at     timestamptz,
    accepted_by     uuid REFERENCES users(id) ON DELETE RESTRICT,
    revoked_at      timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CHECK (expires_at > created_at),
    CHECK (NOT (accepted_at IS NOT NULL AND revoked_at IS NOT NULL)),
    CHECK ((accepted_at IS NULL) = (accepted_by IS NULL))
);

CREATE INDEX idx_invitations_org_id ON invitations (organization_id);
CREATE UNIQUE INDEX idx_invitations_org_email_pending
    ON invitations (organization_id, email)
    WHERE accepted_at IS NULL AND revoked_at IS NULL;

-- +goose Down

DROP TABLE IF EXISTS invitations;
DROP TABLE IF EXISTS personal_access_tokens;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS memberships;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS organizations;
