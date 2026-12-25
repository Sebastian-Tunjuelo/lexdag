-- name: InsertEvidenceItem :one
INSERT INTO evidence_items (
    id,
    organization_id,
    repo_id,
    kind,
    title,
    description,
    ref_commit_hash,
    ref_doc_key,
    ref_clause_id,
    blob_key,
    original_filename,
    content_type,
    byte_size,
    content_sha256,
    source_url,
    created_by,
    created_at
)
VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17
)
RETURNING
    id,
    organization_id,
    repo_id,
    kind,
    title,
    description,
    ref_commit_hash,
    ref_doc_key,
    ref_clause_id,
    blob_key,
    original_filename,
    content_type,
    byte_size,
    content_sha256,
    source_url,
    created_by,
    created_at;

-- name: GetEvidenceItemByOrgRepoAndID :one
SELECT
    id,
    organization_id,
    repo_id,
    kind,
    title,
    description,
    ref_commit_hash,
    ref_doc_key,
    ref_clause_id,
    blob_key,
    original_filename,
    content_type,
    byte_size,
    content_sha256,
    source_url,
    created_by,
    created_at
FROM evidence_items
WHERE organization_id = $1 AND repo_id = $2 AND id = $3;

-- name: ListEvidenceItemsByRepo :many
SELECT
    id,
    organization_id,
    repo_id,
    kind,
    title,
    description,
    ref_commit_hash,
    ref_doc_key,
    ref_clause_id,
    blob_key,
    original_filename,
    content_type,
    byte_size,
    content_sha256,
    source_url,
    created_by,
    created_at
FROM evidence_items
WHERE organization_id = $1 AND repo_id = $2
ORDER BY created_at DESC, id DESC
LIMIT $3;

-- name: ListEvidenceItemsByRepoAndKind :many
SELECT
    id,
    organization_id,
    repo_id,
    kind,
    title,
    description,
    ref_commit_hash,
    ref_doc_key,
    ref_clause_id,
    blob_key,
    original_filename,
    content_type,
    byte_size,
    content_sha256,
    source_url,
    created_by,
    created_at
FROM evidence_items
WHERE organization_id = $1 AND repo_id = $2 AND kind = $3
ORDER BY created_at DESC, id DESC
LIMIT $4;
