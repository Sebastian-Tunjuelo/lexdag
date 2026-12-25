-- name: RegisterUserKey :one
INSERT INTO user_keys (
    id, organization_id, user_id, key_id, public_key, label, created_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id, organization_id, user_id, key_id, public_key, label, created_at, revoked_at, revoked_by, revocation_reason;

-- name: GetUserKeyByOrgAndKeyID :one
SELECT id, organization_id, user_id, key_id, public_key, label, created_at, revoked_at, revoked_by, revocation_reason
FROM user_keys
WHERE organization_id = $1 AND key_id = $2;

-- name: GetUserKeyByOrgAndKeyIDForShare :one
SELECT id, organization_id, user_id, key_id, public_key, label, created_at, revoked_at, revoked_by, revocation_reason
FROM user_keys
WHERE organization_id = $1 AND key_id = $2
FOR SHARE;

-- name: ListUserKeysByOrgAndUser :many
SELECT id, organization_id, user_id, key_id, public_key, label, created_at, revoked_at, revoked_by, revocation_reason
FROM user_keys
WHERE organization_id = $1 AND user_id = $2
ORDER BY created_at DESC, key_id ASC;

-- name: ListUserKeysByOrg :many
SELECT id, organization_id, user_id, key_id, public_key, label, created_at, revoked_at, revoked_by, revocation_reason
FROM user_keys
WHERE organization_id = $1
ORDER BY created_at DESC, key_id ASC;

-- name: RevokeUserKey :one
UPDATE user_keys
SET revoked_at = $3,
    revoked_by = $4,
    revocation_reason = $5
WHERE organization_id = $1 AND key_id = $2 AND revoked_at IS NULL
RETURNING id, organization_id, user_id, key_id, public_key, label, created_at, revoked_at, revoked_by, revocation_reason;
