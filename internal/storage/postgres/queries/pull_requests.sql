-- name: GetNextPRNumber :one
SELECT COALESCE(MAX(pr_number), 0)::integer + 1 AS next_pr_number
FROM pull_requests
WHERE organization_id = $1 AND repo_id = $2;

-- name: InsertPullRequest :one
INSERT INTO pull_requests (
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    created_by,
    created_at,
    updated_at
)
VALUES (
    $1, $2, $3, $4, $5, $6, $7, 'main', 'open', $8, $9, $10, $11, $11
)
RETURNING
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at;

-- name: GetPullRequestByOrgRepoAndID :one
SELECT
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at
FROM pull_requests
WHERE organization_id = $1 AND repo_id = $2 AND id = $3;

-- name: GetPullRequestByOrgRepoAndIDForUpdate :one
SELECT
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at
FROM pull_requests
WHERE organization_id = $1 AND repo_id = $2 AND id = $3
FOR UPDATE;

-- name: ListPullRequestsByRepo :many
SELECT
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at
FROM pull_requests
WHERE organization_id = $1 AND repo_id = $2
ORDER BY pr_number DESC
LIMIT $3;

-- name: ListPullRequestsByRepoAndStatus :many
SELECT
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at
FROM pull_requests
WHERE organization_id = $1 AND repo_id = $2 AND status = $3
ORDER BY pr_number DESC
LIMIT $4;

-- name: UpdatePullRequestMetadata :one
UPDATE pull_requests
SET title = $4,
    description = $5,
    updated_at = $6
WHERE organization_id = $1 AND repo_id = $2 AND id = $3 AND status = 'open'
RETURNING
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at;

-- name: ClosePullRequest :one
UPDATE pull_requests
SET status = 'closed',
    title = $4,
    description = $5,
    base_commit_hash = $6,
    head_commit_hash = $7,
    closed_by = $8,
    closed_at = $9,
    updated_at = $9
WHERE organization_id = $1 AND repo_id = $2 AND id = $3 AND status = 'open'
RETURNING
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at;

-- name: UpdatePullRequestSyncHeads :one
UPDATE pull_requests
SET base_commit_hash = $4,
    head_commit_hash = $5,
    updated_at = $6
WHERE organization_id = $1 AND repo_id = $2 AND id = $3 AND status = 'open'
RETURNING
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at;

-- name: MarkPullRequestMerged :one
UPDATE pull_requests
SET status = 'merged',
    base_commit_hash = sqlc.arg(base_commit_hash),
    head_commit_hash = sqlc.arg(head_commit_hash),
    merge_commit_hash = sqlc.arg(merge_commit_hash),
    gate_attestation_hash = sqlc.arg(gate_attestation_hash),
    gate_attestation_json = sqlc.arg(gate_attestation_json)::text::jsonb,
    merged_by = sqlc.arg(merged_by),
    merged_at = sqlc.arg(merged_at),
    updated_at = sqlc.arg(merged_at)
WHERE organization_id = sqlc.arg(organization_id)
  AND repo_id = sqlc.arg(repo_id)
  AND id = sqlc.arg(id)
  AND status = 'open'
RETURNING
    id,
    organization_id,
    repo_id,
    pr_number,
    title,
    description,
    source_branch,
    target_branch,
    status,
    base_commit_hash,
    head_commit_hash,
    merge_commit_hash,
    gate_attestation_hash,
    gate_attestation_json,
    created_by,
    merged_by,
    closed_by,
    created_at,
    updated_at,
    merged_at,
    closed_at;

-- name: InsertPRCitation :one
INSERT INTO pr_citations (
    id,
    organization_id,
    repo_id,
    pr_id,
    target_key,
    evidence_id,
    note,
    created_by,
    created_at
)
VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING
    id,
    organization_id,
    repo_id,
    pr_id,
    target_key,
    evidence_id,
    note,
    created_by,
    created_at;

-- name: ListPRCitationsWithEvidence :many
SELECT
    c.id,
    c.organization_id,
    c.repo_id,
    c.pr_id,
    c.target_key,
    c.evidence_id,
    c.note,
    c.created_by,
    c.created_at,
    e.kind AS evidence_kind,
    e.title AS evidence_title,
    e.content_sha256 AS evidence_sha256
FROM pr_citations c
INNER JOIN evidence_items e
    ON e.organization_id = c.organization_id
   AND e.repo_id = c.repo_id
   AND e.id = c.evidence_id
WHERE c.organization_id = $1 AND c.repo_id = $2 AND c.pr_id = $3
ORDER BY c.target_key ASC, c.created_at ASC, c.id ASC;

-- name: DeletePRCitation :execrows
DELETE FROM pr_citations
WHERE organization_id = $1 AND repo_id = $2 AND pr_id = $3 AND id = $4;

-- name: InsertPRReview :one
INSERT INTO pr_reviews (
    id,
    organization_id,
    repo_id,
    pr_id,
    commit_hash,
    reviewer_id,
    decision,
    comment,
    created_at
)
VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
RETURNING
    id,
    organization_id,
    repo_id,
    pr_id,
    commit_hash,
    reviewer_id,
    decision,
    comment,
    created_at;

-- name: ListPRReviewsByPR :many
SELECT
    id,
    organization_id,
    repo_id,
    pr_id,
    commit_hash,
    reviewer_id,
    decision,
    comment,
    created_at
FROM pr_reviews
WHERE organization_id = $1 AND repo_id = $2 AND pr_id = $3
ORDER BY created_at ASC, id ASC;

-- name: ListPRReviewsByPRAndCommit :many
SELECT
    id,
    organization_id,
    repo_id,
    pr_id,
    commit_hash,
    reviewer_id,
    decision,
    comment,
    created_at
FROM pr_reviews
WHERE organization_id = $1 AND repo_id = $2 AND pr_id = $3 AND commit_hash = $4
ORDER BY created_at ASC, id ASC;

-- name: UpsertPRCheck :one
INSERT INTO pr_checks (
    id,
    organization_id,
    repo_id,
    pr_id,
    head_commit_hash,
    target_commit_hash,
    check_type,
    status,
    critical_count,
    warning_count,
    findings_json,
    summary,
    created_at,
    updated_at
)
VALUES (
    sqlc.arg(id),
    sqlc.arg(organization_id),
    sqlc.arg(repo_id),
    sqlc.arg(pr_id),
    sqlc.arg(head_commit_hash),
    sqlc.arg(target_commit_hash),
    sqlc.arg(check_type),
    sqlc.arg(status),
    sqlc.arg(critical_count),
    sqlc.arg(warning_count),
    sqlc.arg(findings_json)::text::jsonb,
    sqlc.arg(summary),
    sqlc.arg(now_at),
    sqlc.arg(now_at)
)
ON CONFLICT (organization_id, pr_id, head_commit_hash, target_commit_hash, check_type)
DO UPDATE SET
    status = EXCLUDED.status,
    critical_count = EXCLUDED.critical_count,
    warning_count = EXCLUDED.warning_count,
    findings_json = EXCLUDED.findings_json,
    summary = EXCLUDED.summary,
    updated_at = EXCLUDED.updated_at
RETURNING
    id,
    organization_id,
    repo_id,
    pr_id,
    head_commit_hash,
    target_commit_hash,
    check_type,
    status,
    critical_count,
    warning_count,
    findings_json,
    summary,
    created_at,
    updated_at;

-- name: ListPRChecksByPair :many
SELECT
    id,
    organization_id,
    repo_id,
    pr_id,
    head_commit_hash,
    target_commit_hash,
    check_type,
    status,
    critical_count,
    warning_count,
    findings_json,
    summary,
    created_at,
    updated_at
FROM pr_checks
WHERE organization_id = $1
  AND repo_id = $2
  AND pr_id = $3
  AND head_commit_hash = $4
  AND target_commit_hash = $5
ORDER BY check_type ASC;
