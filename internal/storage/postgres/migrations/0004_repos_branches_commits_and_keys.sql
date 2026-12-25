-- +goose Up

CREATE TABLE user_keys (
    id                uuid PRIMARY KEY,
    organization_id   uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    user_id           uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    key_id            text NOT NULL CHECK (key_id ~ '^[0-9a-f]{64}$'),
    public_key        bytea NOT NULL CHECK (octet_length(public_key) = 32),
    label             text NOT NULL CHECK (btrim(label) <> ''),
    created_at        timestamptz NOT NULL DEFAULT now(),
    revoked_at        timestamptz,
    revoked_by        uuid REFERENCES users(id) ON DELETE RESTRICT,
    revocation_reason text CHECK (revocation_reason IS NULL OR btrim(revocation_reason) <> ''),
    CHECK (revoked_at IS NULL OR revoked_at >= created_at),
    CHECK (revoked_at IS NOT NULL OR (revoked_by IS NULL AND revocation_reason IS NULL)),
    UNIQUE (organization_id, key_id),
    UNIQUE (organization_id, public_key)
);

CREATE INDEX idx_user_keys_org_user ON user_keys (organization_id, user_id);

CREATE TABLE repositories (
    id              uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    slug            text NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9_-]{0,63}$'),
    name            text NOT NULL CHECK (btrim(name) <> ''),
    description     text NOT NULL DEFAULT '',
    default_branch  text NOT NULL DEFAULT 'main' CHECK (default_branch = 'main'),
    created_by      uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    archived_at     timestamptz,
    UNIQUE (organization_id, slug),
    UNIQUE (organization_id, id)
);

CREATE INDEX idx_repositories_org_created ON repositories (organization_id, created_at DESC);

CREATE TABLE commits (
    organization_id       uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id               uuid NOT NULL,
    commit_hash           text NOT NULL CHECK (commit_hash ~ '^[0-9a-f]{64}$'),
    version               text NOT NULL DEFAULT 'v1' CHECK (version ~ '^v[1-9][0-9]*$'),
    repo_tree_hash        text NOT NULL CHECK (repo_tree_hash ~ '^[0-9a-f]{64}$'),
    parent_hashes         text[] NOT NULL DEFAULT '{}'::text[],
    author_id             uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    authored_at_rfc3339   text NOT NULL CHECK (btrim(authored_at_rfc3339) <> ''),
    server_received_at    timestamptz NOT NULL,
    message               text NOT NULL CHECK (btrim(message) <> ''),
    gate_attestation_hash text NOT NULL DEFAULT '' CHECK (gate_attestation_hash = '' OR gate_attestation_hash ~ '^[0-9a-f]{64}$'),
    rules_yaml            text,
    rules_hash            text NOT NULL DEFAULT '' CHECK (rules_hash = '' OR rules_hash ~ '^[0-9a-f]{64}$'),
    signer_type           text NOT NULL CHECK (signer_type IN ('user', 'server')),
    user_key_id           text CHECK (user_key_id IS NULL OR user_key_id ~ '^[0-9a-f]{64}$'),
    server_key_id         text REFERENCES server_keys(key_id) ON DELETE RESTRICT,
    signature_hex         text NOT NULL CHECK (signature_hex ~ '^[0-9a-f]{128}$'),
    CHECK ((rules_yaml IS NULL AND rules_hash = '') OR (rules_yaml IS NOT NULL AND rules_hash ~ '^[0-9a-f]{64}$')),
    CHECK (
        (signer_type = 'user' AND user_key_id IS NOT NULL AND server_key_id IS NULL)
        OR (signer_type = 'server' AND server_key_id IS NOT NULL AND user_key_id IS NULL)
    ),
    PRIMARY KEY (organization_id, repo_id, commit_hash),
    FOREIGN KEY (organization_id, repo_id) REFERENCES repositories(organization_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, user_key_id) REFERENCES user_keys(organization_id, key_id) ON DELETE RESTRICT
);

CREATE INDEX idx_commits_org_repo_received ON commits (organization_id, repo_id, server_received_at DESC);

CREATE TABLE commit_documents (
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id         uuid NOT NULL,
    commit_hash     text NOT NULL,
    doc_key         text NOT NULL CHECK (doc_key ~ '^[a-z0-9][a-z0-9_-]*$'),
    title           text NOT NULL CHECK (btrim(title) <> ''),
    doc_type        text NOT NULL CHECK (btrim(doc_type) <> ''),
    doc_tree_hash   text NOT NULL CHECK (doc_tree_hash ~ '^[0-9a-f]{64}$'),
    preamble_hash   text NOT NULL DEFAULT '' CHECK (preamble_hash = '' OR preamble_hash ~ '^[0-9a-f]{64}$'),
    raw_markdown    text NOT NULL,
    terms_json      jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(terms_json) = 'object'),
    clauses_json    jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(clauses_json) = 'array'),
    PRIMARY KEY (organization_id, repo_id, commit_hash, doc_key),
    FOREIGN KEY (organization_id, repo_id, commit_hash) REFERENCES commits(organization_id, repo_id, commit_hash) ON DELETE RESTRICT
);

CREATE TABLE branches (
    organization_id  uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id          uuid NOT NULL,
    name             text NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9._-]{0,127}$' AND name NOT LIKE '%..%' AND right(name, 1) <> '.'),
    head_commit_hash text NOT NULL CHECK (head_commit_hash ~ '^[0-9a-f]{64}$'),
    is_protected     boolean NOT NULL DEFAULT false,
    created_by       uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (organization_id, repo_id, name),
    FOREIGN KEY (organization_id, repo_id) REFERENCES repositories(organization_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, head_commit_hash) REFERENCES commits(organization_id, repo_id, commit_hash) ON DELETE RESTRICT,
    CHECK (name <> 'main' OR is_protected = true)
);

CREATE INDEX idx_branches_org_repo_head ON branches (organization_id, repo_id, head_commit_hash);

-- +goose Down

DROP TABLE IF EXISTS branches;
DROP TABLE IF EXISTS commit_documents;
DROP TABLE IF EXISTS commits;
DROP TABLE IF EXISTS repositories;
DROP TABLE IF EXISTS user_keys;
