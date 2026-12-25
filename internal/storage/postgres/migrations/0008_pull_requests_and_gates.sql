-- +goose Up

ALTER TABLE commits
    ADD COLUMN is_pure_sync boolean NOT NULL DEFAULT false;

ALTER TABLE commits
    ADD CONSTRAINT commits_is_pure_sync_server_two_parents_chk
    CHECK (NOT is_pure_sync OR (signer_type = 'server' AND cardinality(parent_hashes) = 2));

CREATE TABLE pull_requests (
    id                    uuid PRIMARY KEY,
    organization_id       uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id               uuid NOT NULL,
    pr_number             integer NOT NULL CHECK (pr_number >= 1),
    title                 text NOT NULL CHECK (btrim(title) <> '' AND char_length(title) <= 200),
    description           text NOT NULL DEFAULT '' CHECK (char_length(description) <= 4000),
    source_branch         text NOT NULL CHECK (
        source_branch ~ '^[a-z0-9][a-z0-9._-]{0,127}$'
        AND source_branch NOT LIKE '%..%'
        AND right(source_branch, 1) <> '.'
        AND source_branch <> 'main'
    ),
    target_branch         text NOT NULL DEFAULT 'main' CHECK (target_branch = 'main'),
    status                text NOT NULL CHECK (status IN ('open', 'merged', 'closed')),
    base_commit_hash      text NOT NULL CHECK (base_commit_hash ~ '^[0-9a-f]{64}$'),
    head_commit_hash      text NOT NULL CHECK (head_commit_hash ~ '^[0-9a-f]{64}$'),
    merge_commit_hash     text CHECK (merge_commit_hash IS NULL OR merge_commit_hash ~ '^[0-9a-f]{64}$'),
    gate_attestation_hash text CHECK (gate_attestation_hash IS NULL OR gate_attestation_hash ~ '^[0-9a-f]{64}$'),
    gate_attestation_json jsonb CHECK (gate_attestation_json IS NULL OR jsonb_typeof(gate_attestation_json) = 'object'),
    created_by            uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    merged_by             uuid REFERENCES users(id) ON DELETE RESTRICT,
    closed_by             uuid REFERENCES users(id) ON DELETE RESTRICT,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    merged_at             timestamptz,
    closed_at             timestamptz,
    CHECK (
        (
            status = 'open'
            AND merge_commit_hash IS NULL
            AND gate_attestation_hash IS NULL
            AND gate_attestation_json IS NULL
            AND merged_by IS NULL
            AND merged_at IS NULL
            AND closed_by IS NULL
            AND closed_at IS NULL
        )
        OR (
            status = 'merged'
            AND merge_commit_hash IS NOT NULL
            AND gate_attestation_hash IS NOT NULL
            AND gate_attestation_json IS NOT NULL
            AND merged_by IS NOT NULL
            AND merged_at IS NOT NULL
            AND closed_by IS NULL
            AND closed_at IS NULL
        )
        OR (
            status = 'closed'
            AND merge_commit_hash IS NULL
            AND gate_attestation_hash IS NULL
            AND gate_attestation_json IS NULL
            AND merged_by IS NULL
            AND merged_at IS NULL
            AND closed_by IS NOT NULL
            AND closed_at IS NOT NULL
        )
    ),
    UNIQUE (organization_id, repo_id, id),
    UNIQUE (organization_id, repo_id, pr_number),
    FOREIGN KEY (organization_id, repo_id) REFERENCES repositories(organization_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, base_commit_hash) REFERENCES commits(organization_id, repo_id, commit_hash) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, head_commit_hash) REFERENCES commits(organization_id, repo_id, commit_hash) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, merge_commit_hash) REFERENCES commits(organization_id, repo_id, commit_hash) ON DELETE RESTRICT
);

CREATE UNIQUE INDEX uq_pull_requests_open_source_branch
    ON pull_requests (organization_id, repo_id, source_branch)
    WHERE status = 'open';

CREATE INDEX idx_pull_requests_org_repo_status
    ON pull_requests (organization_id, repo_id, status, pr_number DESC);

CREATE TABLE pr_citations (
    id              uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id         uuid NOT NULL,
    pr_id           uuid NOT NULL,
    target_key      text NOT NULL CHECK (btrim(target_key) <> '' AND char_length(target_key) <= 300),
    evidence_id     uuid NOT NULL,
    note            text NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
    created_by      uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, pr_id, target_key, evidence_id),
    FOREIGN KEY (organization_id, repo_id, pr_id) REFERENCES pull_requests(organization_id, repo_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, evidence_id) REFERENCES evidence_items(organization_id, repo_id, id) ON DELETE RESTRICT
);

CREATE INDEX idx_pr_citations_org_pr
    ON pr_citations (organization_id, pr_id, target_key);

CREATE TABLE pr_reviews (
    id              uuid PRIMARY KEY,
    organization_id uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id         uuid NOT NULL,
    pr_id           uuid NOT NULL,
    commit_hash     text NOT NULL CHECK (commit_hash ~ '^[0-9a-f]{64}$'),
    reviewer_id     uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    decision        text NOT NULL CHECK (decision IN ('approved', 'changes_requested')),
    comment         text NOT NULL DEFAULT '' CHECK (char_length(comment) <= 2000),
    created_at      timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (organization_id, repo_id, pr_id) REFERENCES pull_requests(organization_id, repo_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, commit_hash) REFERENCES commits(organization_id, repo_id, commit_hash) ON DELETE RESTRICT
);

CREATE INDEX idx_pr_reviews_org_pr_commit_created
    ON pr_reviews (organization_id, pr_id, commit_hash, created_at DESC, id DESC);

CREATE TABLE pr_checks (
    id                 uuid PRIMARY KEY,
    organization_id    uuid NOT NULL REFERENCES organizations(id) ON DELETE RESTRICT,
    repo_id            uuid NOT NULL,
    pr_id              uuid NOT NULL,
    head_commit_hash   text NOT NULL CHECK (head_commit_hash ~ '^[0-9a-f]{64}$'),
    target_commit_hash text NOT NULL CHECK (target_commit_hash ~ '^[0-9a-f]{64}$'),
    check_type         text NOT NULL CHECK (check_type IN ('dangling_refs', 'term_rules', 'rag_contradictions')),
    status             text NOT NULL CHECK (status IN ('pending', 'running', 'passed', 'failed', 'error')),
    critical_count     integer NOT NULL DEFAULT 0 CHECK (critical_count >= 0),
    warning_count      integer NOT NULL DEFAULT 0 CHECK (warning_count >= 0),
    findings_json      jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(findings_json) = 'array'),
    summary            text NOT NULL DEFAULT '' CHECK (char_length(summary) <= 500),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CHECK (status <> 'passed' OR critical_count = 0),
    UNIQUE (organization_id, pr_id, head_commit_hash, target_commit_hash, check_type),
    FOREIGN KEY (organization_id, repo_id, pr_id) REFERENCES pull_requests(organization_id, repo_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, head_commit_hash) REFERENCES commits(organization_id, repo_id, commit_hash) ON DELETE RESTRICT,
    FOREIGN KEY (organization_id, repo_id, target_commit_hash) REFERENCES commits(organization_id, repo_id, commit_hash) ON DELETE RESTRICT
);

CREATE INDEX idx_pr_checks_org_pr_pair
    ON pr_checks (organization_id, pr_id, head_commit_hash, target_commit_hash);

-- +goose Down

DROP TABLE IF EXISTS pr_checks;
DROP TABLE IF EXISTS pr_reviews;
DROP TABLE IF EXISTS pr_citations;
DROP TABLE IF EXISTS pull_requests;

ALTER TABLE commits DROP CONSTRAINT IF EXISTS commits_is_pure_sync_server_two_parents_chk;
ALTER TABLE commits DROP COLUMN IF EXISTS is_pure_sync;
