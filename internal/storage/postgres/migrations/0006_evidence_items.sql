-- +goose Up

CREATE TABLE evidence_items (
    id                uuid PRIMARY KEY,
    organization_id   uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id           uuid NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('clause_ref', 'attachment', 'external_url')),
    title             text NOT NULL CHECK (btrim(title) <> '' AND char_length(title) <= 200),
    description       text NOT NULL DEFAULT '' CHECK (char_length(description) <= 2000),
    ref_commit_hash   text CHECK (ref_commit_hash IS NULL OR ref_commit_hash ~ '^[0-9a-f]{64}$'),
    ref_doc_key       text CHECK (ref_doc_key IS NULL OR ref_doc_key ~ '^[a-z0-9][a-z0-9_-]*$'),
    ref_clause_id     text CHECK (ref_clause_id IS NULL OR ref_clause_id ~ '^[a-z0-9][a-z0-9_-]*$'),
    blob_key          text UNIQUE,
    original_filename text CHECK (original_filename IS NULL OR (btrim(original_filename) <> '' AND char_length(original_filename) <= 255)),
    content_type      text CHECK (content_type IS NULL OR content_type IN (
        'application/pdf',
        'image/png',
        'image/jpeg',
        'image/webp',
        'text/plain',
        'text/markdown',
        'text/csv',
        'application/json'
    )),
    byte_size         bigint CHECK (byte_size IS NULL OR byte_size > 0),
    content_sha256    text NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    source_url        text CHECK (source_url IS NULL OR source_url ~ '^https://[^[:space:]]+$'),
    created_by        uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (blob_key IS NULL OR blob_key LIKE (organization_id::text || '/%')),
    CHECK (
        (
            kind = 'clause_ref'
            AND ref_commit_hash IS NOT NULL
            AND ref_doc_key IS NOT NULL
            AND ref_clause_id IS NOT NULL
            AND blob_key IS NULL
            AND original_filename IS NULL
            AND content_type IS NULL
            AND byte_size IS NULL
            AND source_url IS NULL
        )
        OR (
            kind = 'attachment'
            AND ref_commit_hash IS NULL
            AND ref_doc_key IS NULL
            AND ref_clause_id IS NULL
            AND blob_key IS NOT NULL
            AND original_filename IS NOT NULL
            AND content_type IS NOT NULL
            AND byte_size IS NOT NULL
            AND source_url IS NULL
        )
        OR (
            kind = 'external_url'
            AND ref_commit_hash IS NULL
            AND ref_doc_key IS NULL
            AND ref_clause_id IS NULL
            AND blob_key IS NOT NULL
            AND original_filename IS NOT NULL
            AND content_type IS NOT NULL
            AND byte_size IS NOT NULL
            AND source_url IS NOT NULL
        )
    ),
    UNIQUE (organization_id, repo_id, id),
    FOREIGN KEY (organization_id, repo_id) REFERENCES repositories(organization_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, ref_commit_hash, ref_doc_key) REFERENCES commit_documents(organization_id, repo_id, commit_hash, doc_key) ON DELETE RESTRICT
);

CREATE INDEX idx_evidence_items_org_repo_created
    ON evidence_items (organization_id, repo_id, created_at DESC, id DESC);

CREATE INDEX idx_evidence_items_org_repo_kind_created
    ON evidence_items (organization_id, repo_id, kind, created_at DESC, id DESC);

-- +goose Down

DROP TABLE IF EXISTS evidence_items;
