-- name: CreateInvitation :one
INSERT INTO invitations (
    id, organization_id, email, role, token_hash, invited_by, expires_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id, organization_id, email, role, token_hash, invited_by, expires_at, accepted_at, accepted_by, revoked_at, created_at;

-- name: GetInvitationByID :one
SELECT id, organization_id, email, role, token_hash, invited_by, expires_at, accepted_at, accepted_by, revoked_at, created_at
FROM invitations
WHERE organization_id = $1 AND id = $2;

-- name: GetInvitationByTokenHash :one
SELECT id, organization_id, email, role, token_hash, invited_by, expires_at, accepted_at, accepted_by, revoked_at, created_at
FROM invitations
WHERE organization_id = $1 AND token_hash = $2;

-- name: ListInvitationsByOrg :many
SELECT id, organization_id, email, role, token_hash, invited_by, expires_at, accepted_at, accepted_by, revoked_at, created_at
FROM invitations
WHERE organization_id = $1
ORDER BY created_at DESC, id ASC;

-- name: AcceptInvitation :one
UPDATE invitations
SET accepted_at = $3,
    accepted_by = $4
WHERE organization_id = $1
  AND token_hash = $2
  AND accepted_at IS NULL
  AND revoked_at IS NULL
  AND expires_at > $3
RETURNING id, organization_id, email, role, token_hash, invited_by, expires_at, accepted_at, accepted_by, revoked_at, created_at;

-- name: RevokeInvitation :one
UPDATE invitations
SET revoked_at = $3
WHERE organization_id = $1
  AND id = $2
  AND accepted_at IS NULL
  AND revoked_at IS NULL
RETURNING id, organization_id, email, role, token_hash, invited_by, expires_at, accepted_at, accepted_by, revoked_at, created_at;
