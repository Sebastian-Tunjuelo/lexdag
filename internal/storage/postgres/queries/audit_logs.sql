-- name: AcquireAuditLock :exec
SELECT pg_advisory_xact_lock(sqlc.arg(lock_key)::bigint);

-- name: GetLatestAuditHead :one
SELECT seq, entry_hash
FROM audit_logs
WHERE organization_id = $1
ORDER BY seq DESC
LIMIT 1;

-- name: InsertAuditLog :one
INSERT INTO audit_logs (
    id,
    organization_id,
    seq,
    version,
    actor_type,
    actor_id,
    token_id,
    action,
    resource_type,
    resource_id,
    metadata,
    created_at,
    prev_hash,
    entry_hash,
    server_key_id,
    signature_hex
)
VALUES (
    sqlc.arg(id),
    sqlc.arg(organization_id),
    sqlc.arg(seq),
    sqlc.arg(version),
    sqlc.arg(actor_type),
    sqlc.arg(actor_id),
    sqlc.arg(token_id),
    sqlc.arg(action),
    sqlc.arg(resource_type),
    sqlc.arg(resource_id),
    sqlc.arg(metadata)::text::jsonb,
    sqlc.arg(created_at),
    sqlc.arg(prev_hash),
    sqlc.arg(entry_hash),
    sqlc.arg(server_key_id),
    sqlc.arg(signature_hex)
)
RETURNING id, organization_id, seq, version, actor_type, actor_id, token_id, action, resource_type, resource_id, metadata, created_at, prev_hash, entry_hash, server_key_id, signature_hex;

-- name: ListAuditLogsByOrg :many
SELECT id, organization_id, seq, version, actor_type, actor_id, token_id, action, resource_type, resource_id, metadata, created_at, prev_hash, entry_hash, server_key_id, signature_hex
FROM audit_logs
WHERE organization_id = $1
ORDER BY seq ASC;
