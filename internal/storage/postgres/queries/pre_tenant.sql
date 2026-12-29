-- name: CreateOrganization :one
INSERT INTO organizations (id, slug, name)
VALUES ($1, $2, $3)
RETURNING id, slug, name, created_at, updated_at;

-- name: GetOrganizationByID :one
SELECT id, slug, name, created_at, updated_at
FROM organizations
WHERE id = $1;

-- name: GetOrganizationBySlug :one
SELECT id, slug, name, created_at, updated_at
FROM organizations
WHERE slug = $1;

-- name: CreateUser :one
INSERT INTO users (id, email, display_name, password_hash, is_active)
VALUES ($1, $2, $3, $4, $5)
RETURNING id, email, display_name, password_hash, is_active, pseudonymized_at, created_at, updated_at;

-- name: GetUserByID :one
SELECT id, email, display_name, password_hash, is_active, pseudonymized_at, created_at, updated_at
FROM users
WHERE id = $1;

-- name: GetUserByEmail :one
SELECT id, email, display_name, password_hash, is_active, pseudonymized_at, created_at, updated_at
FROM users
WHERE email = $1;

-- name: PseudonymizeUser :one
UPDATE users
SET email = NULL,
    password_hash = NULL,
    display_name = $2,
    is_active = false,
    pseudonymized_at = $3,
    updated_at = $3
WHERE id = $1
RETURNING id, email, display_name, password_hash, is_active, pseudonymized_at, created_at, updated_at;

-- name: UpsertMembership :one
INSERT INTO memberships (organization_id, user_id, role)
VALUES ($1, $2, $3)
ON CONFLICT (organization_id, user_id)
DO UPDATE SET
    role = EXCLUDED.role,
    updated_at = now()
RETURNING organization_id, user_id, role, created_at, updated_at;

-- name: GetMembership :one
SELECT organization_id, user_id, role, created_at, updated_at
FROM memberships
WHERE organization_id = $1 AND user_id = $2;

-- name: ListMembershipsByOrgAndUsers :many
SELECT organization_id, user_id, role, created_at, updated_at
FROM memberships
WHERE organization_id = sqlc.arg(organization_id)
  AND user_id = ANY(sqlc.arg(user_ids)::text[]::uuid[]);

-- name: ListMembershipsByUser :many
SELECT organization_id, user_id, role, created_at, updated_at
FROM memberships
WHERE user_id = $1
ORDER BY created_at ASC, organization_id ASC;

-- name: ListMembershipsByUserWithOrg :many
SELECT m.organization_id, o.slug AS org_slug, o.name AS org_name, m.role, m.created_at, m.updated_at
FROM memberships m
INNER JOIN organizations o ON o.id = m.organization_id
WHERE m.user_id = $1
ORDER BY m.created_at ASC, m.organization_id ASC;

-- name: CreateSession :one
INSERT INTO sessions (id, user_id, token_hash, expires_at)
VALUES ($1, $2, $3, $4)
RETURNING id, user_id, token_hash, expires_at, revoked_at, last_seen_at, created_at;

-- name: GetSessionByTokenHash :one
SELECT id, user_id, token_hash, expires_at, revoked_at, last_seen_at, created_at
FROM sessions
WHERE token_hash = $1;

-- name: TouchSessionLastSeen :exec
UPDATE sessions
SET last_seen_at = $2
WHERE id = $1 AND revoked_at IS NULL;

-- name: RevokeSession :one
UPDATE sessions
SET revoked_at = $2
WHERE id = $1 AND revoked_at IS NULL
RETURNING id, user_id, token_hash, expires_at, revoked_at, last_seen_at, created_at;

-- name: CreatePAT :one
INSERT INTO personal_access_tokens (
    id, organization_id, user_id, name, kind, token_prefix, token_hash, scopes, expires_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING id, organization_id, user_id, name, kind, token_prefix, token_hash, scopes, expires_at, revoked_at, last_used_at, created_at;

-- name: GetPATByTokenHash :one
SELECT id, organization_id, user_id, name, kind, token_prefix, token_hash, scopes, expires_at, revoked_at, last_used_at, created_at
FROM personal_access_tokens
WHERE token_hash = $1;

-- name: GetPATByOrgAndID :one
SELECT id, organization_id, user_id, name, kind, token_prefix, scopes, expires_at, revoked_at, last_used_at, created_at
FROM personal_access_tokens
WHERE organization_id = $1 AND id = $2;

-- name: ListPATsByOrgAndUser :many
SELECT id, organization_id, user_id, name, kind, token_prefix, scopes, expires_at, revoked_at, last_used_at, created_at
FROM personal_access_tokens
WHERE organization_id = $1 AND user_id = $2
ORDER BY created_at DESC, id ASC;

-- name: ListPATsByOrg :many
SELECT id, organization_id, user_id, name, kind, token_prefix, scopes, expires_at, revoked_at, last_used_at, created_at
FROM personal_access_tokens
WHERE organization_id = $1
ORDER BY created_at DESC, id ASC;

-- name: TouchPATLastUsed :exec
UPDATE personal_access_tokens
SET last_used_at = $2
WHERE id = $1 AND revoked_at IS NULL;

-- name: RevokePAT :one
UPDATE personal_access_tokens
SET revoked_at = $3
WHERE organization_id = $1 AND id = $2 AND revoked_at IS NULL
RETURNING id, organization_id, user_id, name, kind, token_prefix, token_hash, scopes, expires_at, revoked_at, last_used_at, created_at;

-- name: RegisterServerKey :one
INSERT INTO server_keys (key_id, public_key, label, created_at)
VALUES ($1, $2, $3, $4)
RETURNING key_id, public_key, label, created_at, revoked_at;

-- name: GetServerKeyByID :one
SELECT key_id, public_key, label, created_at, revoked_at
FROM server_keys
WHERE key_id = $1;

-- name: ListServerKeys :many
SELECT key_id, public_key, label, created_at, revoked_at
FROM server_keys
ORDER BY created_at ASC, key_id ASC;

-- name: RevokeServerKey :one
UPDATE server_keys
SET revoked_at = $2
WHERE key_id = $1 AND revoked_at IS NULL
RETURNING key_id, public_key, label, created_at, revoked_at;
