-- name: InsertCommit :one
INSERT INTO commits (
    organization_id,
    repo_id,
    commit_hash,
    version,
    repo_tree_hash,
    parent_hashes,
    author_id,
    authored_at_rfc3339,
    server_received_at,
    message,
    gate_attestation_hash,
    rules_yaml,
    rules_hash,
    signer_type,
    user_key_id,
    server_key_id,
    signature_hex,
    is_pure_sync
)
VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18
)
RETURNING
    organization_id,
    repo_id,
    commit_hash,
    version,
    repo_tree_hash,
    parent_hashes,
    author_id,
    authored_at_rfc3339,
    server_received_at,
    message,
    gate_attestation_hash,
    rules_yaml,
    rules_hash,
    signer_type,
    user_key_id,
    server_key_id,
    signature_hex,
    is_pure_sync;

-- name: GetCommit :one
SELECT
    organization_id,
    repo_id,
    commit_hash,
    version,
    repo_tree_hash,
    parent_hashes,
    author_id,
    authored_at_rfc3339,
    server_received_at,
    message,
    gate_attestation_hash,
    rules_yaml,
    rules_hash,
    signer_type,
    user_key_id,
    server_key_id,
    signature_hex,
    is_pure_sync
FROM commits
WHERE organization_id = $1 AND repo_id = $2 AND commit_hash = $3;

-- name: ListCommitsByRepo :many
SELECT
    organization_id,
    repo_id,
    commit_hash,
    version,
    repo_tree_hash,
    parent_hashes,
    author_id,
    authored_at_rfc3339,
    server_received_at,
    message,
    gate_attestation_hash,
    rules_yaml,
    rules_hash,
    signer_type,
    user_key_id,
    server_key_id,
    signature_hex,
    is_pure_sync
FROM commits
WHERE organization_id = $1 AND repo_id = $2
ORDER BY server_received_at DESC, commit_hash ASC
LIMIT $3;

-- name: ListBranchAncestorCommits :many
WITH RECURSIVE ancestors(commit_hash) AS (
    SELECT sqlc.arg(head_commit_hash)::text
    UNION
    SELECT p.parent_hash
    FROM ancestors a
    INNER JOIN commits c
      ON c.organization_id = sqlc.arg(organization_id)
     AND c.repo_id = sqlc.arg(repo_id)
     AND c.commit_hash = a.commit_hash
    CROSS JOIN LATERAL unnest(c.parent_hashes) AS p(parent_hash)
)
SELECT
    c.organization_id,
    c.repo_id,
    c.commit_hash,
    c.version,
    c.repo_tree_hash,
    c.parent_hashes,
    c.author_id,
    c.authored_at_rfc3339,
    c.server_received_at,
    c.message,
    c.gate_attestation_hash,
    c.rules_yaml,
    c.rules_hash,
    c.signer_type,
    c.user_key_id,
    c.server_key_id,
    c.signature_hex,
    c.is_pure_sync
FROM ancestors a
INNER JOIN commits c
  ON c.organization_id = sqlc.arg(organization_id)
 AND c.repo_id = sqlc.arg(repo_id)
 AND c.commit_hash = a.commit_hash
ORDER BY c.server_received_at DESC, c.commit_hash ASC
LIMIT sqlc.arg(limit_count);

-- name: ListCommitGraphByRepo :many
SELECT
    commit_hash,
    parent_hashes,
    author_id,
    is_pure_sync
FROM commits
WHERE organization_id = $1 AND repo_id = $2;

-- name: InsertCommitDocument :one
INSERT INTO commit_documents (
    organization_id,
    repo_id,
    commit_hash,
    doc_key,
    title,
    doc_type,
    doc_tree_hash,
    preamble_hash,
    raw_markdown,
    terms_json,
    clauses_json
)
VALUES (
    sqlc.arg(organization_id),
    sqlc.arg(repo_id),
    sqlc.arg(commit_hash),
    sqlc.arg(doc_key),
    sqlc.arg(title),
    sqlc.arg(doc_type),
    sqlc.arg(doc_tree_hash),
    sqlc.arg(preamble_hash),
    sqlc.arg(raw_markdown),
    sqlc.arg(terms_json)::text::jsonb,
    sqlc.arg(clauses_json)::text::jsonb
)
RETURNING
    organization_id,
    repo_id,
    commit_hash,
    doc_key,
    title,
    doc_type,
    doc_tree_hash,
    preamble_hash,
    raw_markdown,
    terms_json,
    clauses_json;

-- name: ListCommitDocumentsMeta :many
SELECT
    doc_key,
    title,
    doc_type,
    doc_tree_hash,
    preamble_hash
FROM commit_documents
WHERE organization_id = $1 AND repo_id = $2 AND commit_hash = $3
ORDER BY doc_key ASC;

-- name: ListCommitDocumentsFull :many
SELECT
    organization_id,
    repo_id,
    commit_hash,
    doc_key,
    title,
    doc_type,
    doc_tree_hash,
    preamble_hash,
    raw_markdown,
    terms_json,
    clauses_json
FROM commit_documents
WHERE organization_id = $1 AND repo_id = $2 AND commit_hash = $3
ORDER BY doc_key ASC;

-- name: GetCommitDocument :one
SELECT
    organization_id,
    repo_id,
    commit_hash,
    doc_key,
    title,
    doc_type,
    doc_tree_hash,
    preamble_hash,
    raw_markdown,
    terms_json,
    clauses_json
FROM commit_documents
WHERE organization_id = $1 AND repo_id = $2 AND commit_hash = $3 AND doc_key = $4;

-- name: ListCommitsMetaByRepo :many
SELECT
    commit_hash,
    parent_hashes,
    author_id,
    authored_at_rfc3339,
    server_received_at,
    message,
    signer_type,
    user_key_id,
    server_key_id,
    is_pure_sync
FROM commits
WHERE organization_id = $1 AND repo_id = $2;

-- name: ListCommitDocumentsByDocKey :many
SELECT
    commit_hash,
    doc_key,
    title,
    doc_type,
    doc_tree_hash,
    preamble_hash,
    clauses_json
FROM commit_documents
WHERE organization_id = $1 AND repo_id = $2 AND doc_key = $3;
