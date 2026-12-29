package repo

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultBranchName        = "main"
	maxRepoNameLength        = 120
	maxRepoDescLength        = 500
	genesisCommitMessage     = "Inicialización del repositorio"
	auditActionAgentForb     = "auth.agent_action_forbidden"
	auditActionRepoCreated   = "repo.created"
	auditActionRepoUpdated   = "repo.updated"
	auditActionRepoArchived  = "repo.archived"
	auditActionBranchCreated = "branch.created"
	auditActionBranchDeleted = "branch.deleted"
)

var (
	repoSlugRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	branchNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)
	docKeyRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	hex64Re      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ServiceOptions configura dependencias opcionales de repo.Service.
type ServiceOptions struct {
	Clock func() time.Time
}

// Service implementa las operaciones de claves Ed25519, repositorios, ramas,
// árboles, confirmaciones firmadas y verificación criptográfica histórica.
type Service struct {
	pool        *pgxpool.Pool
	preTenant   *postgres.PreTenantStore
	signer      ed25519.PrivateKey
	serverKeyID string
	clock       func() time.Time
}

// NewService crea una instancia de Service validando la clave de firma del servidor.
func NewService(pool *pgxpool.Pool, signer ed25519.PrivateKey, opts ServiceOptions) (*Service, error) {
	if pool == nil {
		return nil, errors.New("repo: pool PostgreSQL nulo")
	}
	if len(signer) != ed25519.PrivateKeySize {
		return nil, errors.New("repo: clave privada Ed25519 del servidor inválida")
	}
	pub, ok := signer.Public().(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("repo: no se pudo derivar la clave pública del servidor")
	}
	serverKeyID, err := dag.KeyID(pub)
	if err != nil {
		return nil, fmt.Errorf("repo: error al derivar key_id del servidor: %w", err)
	}
	clock := opts.Clock
	if clock == nil {
		clock = time.Now
	}
	return &Service{
		pool:        pool,
		preTenant:   postgres.NewPreTenantStore(pool),
		signer:      signer,
		serverKeyID: serverKeyID,
		clock:       clock,
	}, nil
}

// CreateRepoInput define los parámetros para crear un repositorio contractual.
type CreateRepoInput struct {
	Slug        string
	Name        string
	Description string
}

// UpdateRepoInput define los campos editables de un repositorio.
type UpdateRepoInput struct {
	Name        *string
	Description *string
	Archived    *bool
}

// RepoSummary expone los metadatos públicos de un repositorio y su HEAD vigente en main.
type RepoSummary struct {
	ID             uuid.UUID  `json:"id"`
	OrganizationID uuid.UUID  `json:"organization_id"`
	Slug           string     `json:"slug"`
	Name           string     `json:"name"`
	Description    string     `json:"description"`
	DefaultBranch  string     `json:"default_branch"`
	HeadCommitHash string     `json:"head_commit_hash"`
	CreatedBy      uuid.UUID  `json:"created_by"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	ArchivedAt     *time.Time `json:"archived_at,omitempty"`
}

// CreateBranchInput define el origen de una nueva rama de trabajo.
type CreateBranchInput struct {
	Name           string
	FromBranch     string
	FromCommitHash string
}

// BranchSummary representa un puntero de rama dentro de un repositorio.
type BranchSummary struct {
	OrganizationID uuid.UUID `json:"organization_id"`
	RepoID         uuid.UUID `json:"repo_id"`
	Name           string    `json:"name"`
	HeadCommitHash string    `json:"head_commit_hash"`
	IsProtected    bool      `json:"is_protected"`
	CreatedBy      uuid.UUID `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// IsValidRepoSlug valida el formato de slug de repositorio.
func IsValidRepoSlug(slug string) bool {
	return repoSlugRe.MatchString(slug)
}

// IsValidBranchName valida el formato de nombre de rama (un solo segmento URL).
func IsValidBranchName(name string) bool {
	if !branchNameRe.MatchString(name) {
		return false
	}
	if strings.Contains(name, "..") || strings.HasSuffix(name, ".") {
		return false
	}
	return true
}

func (s *Service) nowUTC() time.Time {
	return s.clock().UTC().Truncate(time.Microsecond)
}

func newUUIDv7() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.New()
	}
	return id
}

func hasScope(orgCtx auth.OrgContext, required governance.Scope) bool {
	for _, sc := range orgCtx.EffectiveScopes {
		if sc == required {
			return true
		}
	}
	return false
}

func auditActorFromOrgCtx(orgCtx auth.OrgContext) (actorType string, actorID, tokenID *uuid.UUID) {
	uid := orgCtx.Principal.UserID
	actorID = &uid
	switch orgCtx.Principal.Method {
	case governance.AuthMethodPATPersonal:
		actorType = "pat_personal"
		tokenID = orgCtx.Principal.TokenID
	case governance.AuthMethodPATAgent:
		actorType = "pat_agent"
		tokenID = orgCtx.Principal.TokenID
	default:
		actorType = "user"
	}
	return actorType, actorID, tokenID
}

func (s *Service) auditAgentForbidden(ctx context.Context, orgCtx auth.OrgContext, resourceType, resourceID, attemptedAction string) {
	now := s.nowUTC()
	actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
	if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		_, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionAgentForb,
			ResourceType: resourceType,
			ResourceID:   resourceID,
			Metadata: map[string]any{
				"attempted_action": attemptedAction,
			},
		})
		return auditErr
	}); err != nil {
		slog.Error("no se pudo registrar auth.agent_action_forbidden en audit_logs",
			slog.String("org_id", orgCtx.OrganizationID.String()),
			slog.String("error", err.Error()),
		)
	}
}

func mapRepoSummary(r db.Repository, headHash string) RepoSummary {
	var archivedAt *time.Time
	if r.ArchivedAt.Valid {
		t := r.ArchivedAt.Time.UTC()
		archivedAt = &t
	}
	return RepoSummary{
		ID:             r.ID,
		OrganizationID: r.OrganizationID,
		Slug:           r.Slug,
		Name:           r.Name,
		Description:    r.Description,
		DefaultBranch:  r.DefaultBranch,
		HeadCommitHash: headHash,
		CreatedBy:      r.CreatedBy,
		CreatedAt:      r.CreatedAt.Time.UTC(),
		UpdatedAt:      r.UpdatedAt.Time.UTC(),
		ArchivedAt:     archivedAt,
	}
}

func mapBranchSummary(b db.Branch) BranchSummary {
	return BranchSummary{
		OrganizationID: b.OrganizationID,
		RepoID:         b.RepoID,
		Name:           b.Name,
		HeadCommitHash: b.HeadCommitHash,
		IsProtected:    b.IsProtected,
		CreatedBy:      b.CreatedBy,
		CreatedAt:      b.CreatedAt.Time.UTC(),
		UpdatedAt:      b.UpdatedAt.Time.UTC(),
	}
}

// CreateRepository crea atómicamente un repositorio, su confirmación génesis C0 firmada por el servidor
// y la rama protegida main apuntando a C0.
func (s *Service) CreateRepository(ctx context.Context, orgCtx auth.OrgContext, in CreateRepoInput) (RepoSummary, error) {
	slug := strings.TrimSpace(in.Slug)
	if !IsValidRepoSlug(slug) {
		return RepoSummary{}, errValidation("el slug del repositorio debe coincidir con ^[a-z0-9][a-z0-9_-]{0,63}$")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > maxRepoNameLength {
		return RepoSummary{}, errValidation("el nombre del repositorio debe tener entre 1 y 120 caracteres")
	}
	desc := strings.TrimSpace(in.Description)
	if len([]rune(desc)) > maxRepoDescLength {
		return RepoSummary{}, errValidation("la descripción del repositorio excede los 500 caracteres")
	}

	emptyTreeHash, err := dag.HashTreeV1(nil, "")
	if err != nil {
		return RepoSummary{}, mapParseError(err)
	}
	now := s.nowUTC()
	authoredAt := now.Format(time.RFC3339Nano)
	genesisSigned, err := dag.SignCommit(dag.CommitPayload{
		Version:             dag.HashVersionV1,
		RepoTreeHash:        emptyTreeHash,
		ParentHashes:        []string{},
		AuthorID:            orgCtx.Principal.UserID.String(),
		TimestampRFC3339UTC: authoredAt,
		Message:             genesisCommitMessage,
	}, s.signer)
	if err != nil {
		return RepoSummary{}, mapParseError(err)
	}

	repoID := newUUIDv7()
	serverKeyID := genesisSigned.KeyID
	var created db.Repository

	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var repoErr error
		created, repoErr = q.CreateRepository(ctx, db.CreateRepositoryParams{
			ID:             repoID,
			OrganizationID: orgCtx.OrganizationID,
			Slug:           slug,
			Name:           name,
			Description:    desc,
			CreatedBy:      orgCtx.Principal.UserID,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		if repoErr != nil {
			if isUniqueViolation(repoErr) {
				return errConflict("ya existe un repositorio con ese slug en esta organización")
			}
			return repoErr
		}

		if _, commitErr := q.InsertCommit(ctx, db.InsertCommitParams{
			OrganizationID:      orgCtx.OrganizationID,
			RepoID:              repoID,
			CommitHash:          genesisSigned.CommitHash,
			Version:             dag.HashVersionV1,
			RepoTreeHash:        emptyTreeHash,
			ParentHashes:        []string{},
			AuthorID:            orgCtx.Principal.UserID,
			AuthoredAtRfc3339:   authoredAt,
			ServerReceivedAt:    pgtype.Timestamptz{Time: now, Valid: true},
			Message:             genesisCommitMessage,
			GateAttestationHash: "",
			RulesYaml:           nil,
			RulesHash:           "",
			SignerType:          "server",
			UserKeyID:           nil,
			ServerKeyID:         &serverKeyID,
			SignatureHex:        genesisSigned.SignatureHex,
		}); commitErr != nil {
			return commitErr
		}

		if _, brErr := q.CreateBranch(ctx, db.CreateBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           defaultBranchName,
			HeadCommitHash: genesisSigned.CommitHash,
			IsProtected:    true,
			CreatedBy:      orgCtx.Principal.UserID,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		}); brErr != nil {
			return brErr
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionRepoCreated,
			ResourceType: "repository",
			ResourceID:   repoID.String(),
			Metadata: map[string]any{
				"repo_id":     repoID.String(),
				"slug":        slug,
				"commit_hash": genesisSigned.CommitHash,
			},
		}); auditErr != nil {
			return auditErr
		}
		return nil
	})
	if err != nil {
		return RepoSummary{}, err
	}

	return mapRepoSummary(created, genesisSigned.CommitHash), nil
}

// ListRepositories lista los repositorios de la organización con su HEAD vigente en main.
func (s *Service) ListRepositories(ctx context.Context, orgCtx auth.OrgContext, includeArchived bool) ([]RepoSummary, error) {
	var summaries []RepoSummary
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if includeArchived {
			rows, listErr := q.ListAllRepositoriesByOrg(ctx, orgCtx.OrganizationID)
			if listErr != nil {
				return listErr
			}
			summaries = make([]RepoSummary, 0, len(rows))
			for _, r := range rows {
				summaries = append(summaries, mapRepoSummary(db.Repository{
					ID:             r.ID,
					OrganizationID: r.OrganizationID,
					Slug:           r.Slug,
					Name:           r.Name,
					Description:    r.Description,
					DefaultBranch:  r.DefaultBranch,
					CreatedBy:      r.CreatedBy,
					CreatedAt:      r.CreatedAt,
					UpdatedAt:      r.UpdatedAt,
					ArchivedAt:     r.ArchivedAt,
				}, r.DefaultBranchHeadHash))
			}
			return nil
		}

		rows, listErr := q.ListActiveRepositoriesByOrg(ctx, orgCtx.OrganizationID)
		if listErr != nil {
			return listErr
		}
		summaries = make([]RepoSummary, 0, len(rows))
		for _, r := range rows {
			summaries = append(summaries, mapRepoSummary(db.Repository{
				ID:             r.ID,
				OrganizationID: r.OrganizationID,
				Slug:           r.Slug,
				Name:           r.Name,
				Description:    r.Description,
				DefaultBranch:  r.DefaultBranch,
				CreatedBy:      r.CreatedBy,
				CreatedAt:      r.CreatedAt,
				UpdatedAt:      r.UpdatedAt,
				ArchivedAt:     r.ArchivedAt,
			}, r.DefaultBranchHeadHash))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return summaries, nil
}

// GetRepository obtiene un repositorio por ID junto con el HEAD vigente de su rama main.
func (s *Service) GetRepository(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID) (RepoSummary, error) {
	var summary RepoSummary
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		r, getErr := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		})
		if getErr != nil {
			return postgres.MapError(getErr)
		}
		headHash := ""
		if br, brErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         r.ID,
			Name:           r.DefaultBranch,
		}); brErr == nil {
			headHash = br.HeadCommitHash
		} else if !errors.Is(postgres.MapError(brErr), postgres.ErrNotFound) {
			return brErr
		}
		summary = mapRepoSummary(r, headHash)
		return nil
	})
	if err != nil {
		return RepoSummary{}, err
	}
	return summary, nil
}

// UpdateRepository actualiza nombre/descripción (repo:write) o archiva/restaura (solo admin, sin pat_agent).
func (s *Service) UpdateRepository(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in UpdateRepoInput) (RepoSummary, error) {
	if in.Archived != nil {
		if orgCtx.Principal.Method == governance.AuthMethodPATAgent {
			s.auditAgentForbidden(ctx, orgCtx, "repository", repoID.String(), "archive")
			return RepoSummary{}, errAgentForbidden("los tokens de agente no tienen permitido archivar repositorios")
		}
		if !hasScope(orgCtx, governance.ScopeAdmin) {
			return RepoSummary{}, errForbidden("se requiere scope admin para archivar o desarchivar repositorios")
		}
	}
	if in.Name == nil && in.Description == nil && in.Archived == nil {
		return RepoSummary{}, errValidation("debe proporcionar al menos un campo para actualizar")
	}

	now := s.nowUTC()
	var summary RepoSummary

	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		existing, getErr := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		})
		if getErr != nil {
			return postgres.MapError(getErr)
		}

		name := existing.Name
		if in.Name != nil {
			trimmed := strings.TrimSpace(*in.Name)
			if trimmed == "" || len([]rune(trimmed)) > maxRepoNameLength {
				return errValidation("el nombre del repositorio debe tener entre 1 y 120 caracteres")
			}
			name = trimmed
		}

		desc := existing.Description
		if in.Description != nil {
			trimmed := strings.TrimSpace(*in.Description)
			if len([]rune(trimmed)) > maxRepoDescLength {
				return errValidation("la descripción del repositorio excede los 500 caracteres")
			}
			desc = trimmed
		}

		archivedAt := existing.ArchivedAt
		action := auditActionRepoUpdated
		if in.Archived != nil {
			if *in.Archived {
				if !archivedAt.Valid {
					archivedAt = pgtype.Timestamptz{Time: now, Valid: true}
				}
				action = auditActionRepoArchived
			} else {
				archivedAt = pgtype.Timestamptz{Valid: false}
			}
		}

		updated, updErr := q.UpdateRepository(ctx, db.UpdateRepositoryParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
			Name:           name,
			Description:    desc,
			ArchivedAt:     archivedAt,
			UpdatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		if updErr != nil {
			return updErr
		}

		headHash := ""
		if br, brErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           updated.DefaultBranch,
		}); brErr == nil {
			headHash = br.HeadCommitHash
		} else if !errors.Is(postgres.MapError(brErr), postgres.ErrNotFound) {
			return brErr
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       action,
			ResourceType: "repository",
			ResourceID:   repoID.String(),
			Metadata: map[string]any{
				"repo_id":  repoID.String(),
				"archived": updated.ArchivedAt.Valid,
			},
		}); auditErr != nil {
			return auditErr
		}

		summary = mapRepoSummary(updated, headHash)
		return nil
	})
	if err != nil {
		return RepoSummary{}, err
	}
	return summary, nil
}

// CreateBranch crea una rama no protegida a partir de from_branch (default main) o from_commit_hash.
func (s *Service) CreateBranch(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, in CreateBranchInput) (BranchSummary, error) {
	branchName := strings.TrimSpace(in.Name)
	if !IsValidBranchName(branchName) {
		return BranchSummary{}, errValidation("el nombre de rama debe coincidir con ^[a-z0-9][a-z0-9._-]{0,127}$ sin '..' ni '.' final")
	}
	if branchName == defaultBranchName {
		return BranchSummary{}, errConflict("la rama main ya existe y está protegida")
	}
	fromBranch := strings.TrimSpace(in.FromBranch)
	fromCommit := strings.ToLower(strings.TrimSpace(in.FromCommitHash))
	if fromBranch != "" && fromCommit != "" {
		return BranchSummary{}, errValidation("from_branch y from_commit_hash son mutuamente excluyentes")
	}
	if fromCommit != "" && !hex64Re.MatchString(fromCommit) {
		return BranchSummary{}, errValidation("from_commit_hash debe ser un hash SHA-256 hexadecimal en minúsculas")
	}

	now := s.nowUTC()
	var created db.Branch

	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, repoErr := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); repoErr != nil {
			return postgres.MapError(repoErr)
		}

		targetCommit := fromCommit
		if targetCommit == "" {
			sourceName := fromBranch
			if sourceName == "" {
				sourceName = defaultBranchName
			}
			srcBr, brErr := q.GetBranch(ctx, db.GetBranchParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				Name:           sourceName,
			})
			if brErr != nil {
				return postgres.MapError(brErr)
			}
			targetCommit = srcBr.HeadCommitHash
		} else {
			if _, cErr := q.GetCommit(ctx, db.GetCommitParams{
				OrganizationID: orgCtx.OrganizationID,
				RepoID:         repoID,
				CommitHash:     targetCommit,
			}); cErr != nil {
				return postgres.MapError(cErr)
			}
		}

		var insErr error
		created, insErr = q.CreateBranch(ctx, db.CreateBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branchName,
			HeadCommitHash: targetCommit,
			IsProtected:    false,
			CreatedBy:      orgCtx.Principal.UserID,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		if insErr != nil {
			if isUniqueViolation(insErr) {
				return errConflict("ya existe una rama con ese nombre en el repositorio")
			}
			return insErr
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionBranchCreated,
			ResourceType: "branch",
			ResourceID:   repoID.String() + ":" + branchName,
			Metadata: map[string]any{
				"repo_id":     repoID.String(),
				"branch":      branchName,
				"commit_hash": targetCommit,
			},
		}); auditErr != nil {
			return auditErr
		}
		return nil
	})
	if err != nil {
		return BranchSummary{}, err
	}

	return mapBranchSummary(created), nil
}

// ListBranches lista todas las ramas de un repositorio.
func (s *Service) ListBranches(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID) ([]BranchSummary, error) {
	var items []BranchSummary
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, repoErr := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             repoID,
		}); repoErr != nil {
			return postgres.MapError(repoErr)
		}
		rows, listErr := q.ListBranchesByRepo(ctx, db.ListBranchesByRepoParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
		})
		if listErr != nil {
			return listErr
		}
		items = make([]BranchSummary, 0, len(rows))
		for _, b := range rows {
			items = append(items, mapBranchSummary(b))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// GetBranch obtiene una rama específica del repositorio.
func (s *Service) GetBranch(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string) (BranchSummary, error) {
	var summary BranchSummary
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		b, getErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if getErr != nil {
			return postgres.MapError(getErr)
		}
		summary = mapBranchSummary(b)
		return nil
	})
	if err != nil {
		return BranchSummary{}, err
	}
	return summary, nil
}

// DeleteBranch elimina una rama no protegida sin alterar las confirmaciones históricas.
func (s *Service) DeleteBranch(ctx context.Context, orgCtx auth.OrgContext, repoID uuid.UUID, branch string) error {
	now := s.nowUTC()
	return postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		existing, getErr := q.GetBranch(ctx, db.GetBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if getErr != nil {
			return postgres.MapError(getErr)
		}
		if existing.IsProtected {
			return errProtectedBranch("no está permitido eliminar una rama protegida")
		}
		affected, delErr := q.DeleteUnprotectedBranch(ctx, db.DeleteUnprotectedBranchParams{
			OrganizationID: orgCtx.OrganizationID,
			RepoID:         repoID,
			Name:           branch,
		})
		if delErr != nil {
			return delErr
		}
		if affected == 0 {
			return errNotFound("rama no encontrada")
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionBranchDeleted,
			ResourceType: "branch",
			ResourceID:   repoID.String() + ":" + branch,
			Metadata: map[string]any{
				"repo_id": repoID.String(),
				"branch":  branch,
			},
		}); auditErr != nil {
			return auditErr
		}
		return nil
	})
}
