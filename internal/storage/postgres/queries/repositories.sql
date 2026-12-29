-- name: CreateRepository :one
INSERT INTO repositories (
    id, organization_id, slug, name, description, default_branch, created_by, created_at, updated_at
)
VALUES ($1, $2, $3, $4, $5, 'main', $6, $7, $7)
RETURNING id, organization_id, slug, name, description, default_branch, created_by, created_at, updated_at, archived_at;

-- name: GetRepositoryByOrgAndID :one
SELECT id, organization_id, slug, name, description, default_branch, created_by, created_at, updated_at, archived_at
FROM repositories
WHERE organization_id = $1 AND id = $2;

-- name: GetRepositoryByOrgAndSlug :one
SELECT id, organization_id, slug, name, description, default_branch, created_by, created_at, updated_at, archived_at
FROM repositories
WHERE organization_id = $1 AND slug = $2;

-- name: ListActiveRepositoriesByOrg :many
SELECT
    r.id,
    r.organization_id,
    r.slug,
    r.name,
    r.description,
    r.default_branch,
    r.created_by,
    r.created_at,
    r.updated_at,
    r.archived_at,
    COALESCE(b.head_commit_hash, '')::text AS default_branch_head_hash
FROM repositories r
LEFT JOIN branches b
  ON b.organization_id = r.organization_id
 AND b.repo_id = r.id
 AND b.name = r.default_branch
WHERE r.organization_id = $1 AND r.archived_at IS NULL
ORDER BY r.created_at DESC, r.id ASC;

-- name: ListAllRepositoriesByOrg :many
SELECT
    r.id,
    r.organization_id,
    r.slug,
    r.name,
    r.description,
    r.default_branch,
    r.created_by,
    r.created_at,
    r.updated_at,
    r.archived_at,
    COALESCE(b.head_commit_hash, '')::text AS default_branch_head_hash
FROM repositories r
LEFT JOIN branches b
  ON b.organization_id = r.organization_id
 AND b.repo_id = r.id
 AND b.name = r.default_branch
WHERE r.organization_id = $1
ORDER BY r.created_at DESC, r.id ASC;

-- name: UpdateRepository :one
UPDATE repositories
SET name = $3,
    description = $4,
    archived_at = $5,
    updated_at = $6
WHERE organization_id = $1 AND id = $2
RETURNING id, organization_id, slug, name, description, default_branch, created_by, created_at, updated_at, archived_at;

-- name: CreateBranch :one
INSERT INTO branches (
    organization_id, repo_id, name, head_commit_hash, is_protected, created_by, created_at, updated_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
RETURNING organization_id, repo_id, name, head_commit_hash, is_protected, created_by, created_at, updated_at;

-- name: GetBranch :one
SELECT organization_id, repo_id, name, head_commit_hash, is_protected, created_by, created_at, updated_at
FROM branches
WHERE organization_id = $1 AND repo_id = $2 AND name = $3;

-- name: ListBranchesByRepo :many
SELECT organization_id, repo_id, name, head_commit_hash, is_protected, created_by, created_at, updated_at
FROM branches
WHERE organization_id = $1 AND repo_id = $2
ORDER BY is_protected DESC, name ASC;

-- name: UpdateBranchHeadCAS :one
UPDATE branches
SET head_commit_hash = sqlc.arg(new_head_commit_hash),
    updated_at = sqlc.arg(updated_at)
WHERE organization_id = sqlc.arg(organization_id)
  AND repo_id = sqlc.arg(repo_id)
  AND name = sqlc.arg(name)
  AND is_protected = false
  AND head_commit_hash = sqlc.arg(expected_parent_hash)
RETURNING organization_id, repo_id, name, head_commit_hash, is_protected, created_by, created_at, updated_at;

-- name: BootstrapProtectedMainHeadCAS :one
-- Exclusiva para el bootstrap inicial en internal/seed sobre main apuntando al commit génesis C0.
UPDATE branches
SET head_commit_hash = sqlc.arg(new_head_commit_hash),
    updated_at = sqlc.arg(updated_at)
WHERE organization_id = sqlc.arg(organization_id)
  AND repo_id = sqlc.arg(repo_id)
  AND name = 'main'
  AND is_protected = true
  AND head_commit_hash = sqlc.arg(expected_genesis_hash)
RETURNING organization_id, repo_id, name, head_commit_hash, is_protected, created_by, created_at, updated_at;

-- name: DeleteUnprotectedBranch :execrows
DELETE FROM branches
WHERE organization_id = $1 AND repo_id = $2 AND name = $3 AND is_protected = false;

-- name: LockRepositoryForUpdate :one
SELECT id, organization_id, slug, name, description, default_branch, created_by, created_at, updated_at, archived_at
FROM repositories
WHERE organization_id = $1 AND id = $2
FOR UPDATE;

-- name: UpdateProtectedBranchHeadCAS :one
-- Exclusiva para pr.Service.Merge sobre la rama protegida main.
UPDATE branches
SET head_commit_hash = sqlc.arg(new_head_commit_hash),
    updated_at = sqlc.arg(updated_at)
WHERE organization_id = sqlc.arg(organization_id)
  AND repo_id = sqlc.arg(repo_id)
  AND name = 'main'
  AND is_protected = true
  AND head_commit_hash = sqlc.arg(expected_target_hash)
RETURNING organization_id, repo_id, name, head_commit_hash, is_protected, created_by, created_at, updated_at;
