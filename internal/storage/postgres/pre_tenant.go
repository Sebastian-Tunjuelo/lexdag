package postgres

import (
	"context"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PreTenantStore encapsula exclusivamente el acceso a las tablas fuera de RLS
// permitidas por ADR-0004 (organizations, users, memberships, sessions,
// personal_access_tokens y server_keys).
type PreTenantStore struct {
	q *db.Queries
}

// NewPreTenantStore crea una instancia de PreTenantStore respaldada por pool.
func NewPreTenantStore(pool *pgxpool.Pool) *PreTenantStore {
	return &PreTenantStore{q: db.New(pool)}
}

// CreateOrganization registra una nueva organización raíz.
func (s *PreTenantStore) CreateOrganization(ctx context.Context, arg db.CreateOrganizationParams) (db.Organization, error) {
	org, err := s.q.CreateOrganization(ctx, arg)
	return org, MapError(err)
}

// GetOrganizationByID obtiene una organización por UUID.
func (s *PreTenantStore) GetOrganizationByID(ctx context.Context, id uuid.UUID) (db.Organization, error) {
	org, err := s.q.GetOrganizationByID(ctx, id)
	return org, MapError(err)
}

// GetOrganizationBySlug obtiene una organización por slug único.
func (s *PreTenantStore) GetOrganizationBySlug(ctx context.Context, slug string) (db.Organization, error) {
	org, err := s.q.GetOrganizationBySlug(ctx, slug)
	return org, MapError(err)
}

// CreateUser inserta un usuario nuevo en users.
func (s *PreTenantStore) CreateUser(ctx context.Context, arg db.CreateUserParams) (db.User, error) {
	user, err := s.q.CreateUser(ctx, arg)
	return user, MapError(err)
}

// GetUserByID obtiene un usuario por UUID.
func (s *PreTenantStore) GetUserByID(ctx context.Context, id uuid.UUID) (db.User, error) {
	user, err := s.q.GetUserByID(ctx, id)
	return user, MapError(err)
}

// GetUserByEmail realiza el lookup de login por correo normalizado.
func (s *PreTenantStore) GetUserByEmail(ctx context.Context, email string) (db.User, error) {
	user, err := s.q.GetUserByEmail(ctx, &email)
	return user, MapError(err)
}

// PseudonymizeUser aplica pseudonimización Ley 1581 preservando users.id.
func (s *PreTenantStore) PseudonymizeUser(ctx context.Context, id uuid.UUID, displayName string, at time.Time) (db.User, error) {
	ts := at.UTC().Truncate(time.Microsecond)
	user, err := s.q.PseudonymizeUser(ctx, db.PseudonymizeUserParams{
		ID:              id,
		DisplayName:     displayName,
		PseudonymizedAt: pgtype.Timestamptz{Time: ts, Valid: true},
	})
	return user, MapError(err)
}

// UpsertMembership crea o actualiza la membresía de un usuario en una organización.
func (s *PreTenantStore) UpsertMembership(ctx context.Context, arg db.UpsertMembershipParams) (db.Membership, error) {
	m, err := s.q.UpsertMembership(ctx, arg)
	return m, MapError(err)
}

// GetMembership obtiene el rol vivo de un usuario dentro de una organización.
func (s *PreTenantStore) GetMembership(ctx context.Context, orgID, userID uuid.UUID) (db.Membership, error) {
	m, err := s.q.GetMembership(ctx, db.GetMembershipParams{
		OrganizationID: orgID,
		UserID:         userID,
	})
	return m, MapError(err)
}

// ListMembershipsByUser lista todas las membresías organizacionales de un usuario.
func (s *PreTenantStore) ListMembershipsByUser(ctx context.Context, userID uuid.UUID) ([]db.Membership, error) {
	items, err := s.q.ListMembershipsByUser(ctx, userID)
	return items, MapError(err)
}

// ListMembershipsByUserWithOrg lista membresías con slug y nombre de cada organización.
func (s *PreTenantStore) ListMembershipsByUserWithOrg(ctx context.Context, userID uuid.UUID) ([]db.ListMembershipsByUserWithOrgRow, error) {
	items, err := s.q.ListMembershipsByUserWithOrg(ctx, userID)
	return items, MapError(err)
}

// TouchSessionLastSeen actualiza sessions.last_seen_at si la sesión sigue activa.
func (s *PreTenantStore) TouchSessionLastSeen(ctx context.Context, sessionID uuid.UUID, at time.Time) error {
	ts := at.UTC().Truncate(time.Microsecond)
	err := s.q.TouchSessionLastSeen(ctx, db.TouchSessionLastSeenParams{
		ID:         sessionID,
		LastSeenAt: pgtype.Timestamptz{Time: ts, Valid: true},
	})
	return MapError(err)
}

// CreateSession registra una sesión humana opaca a nivel de usuario.
func (s *PreTenantStore) CreateSession(ctx context.Context, arg db.CreateSessionParams) (db.Session, error) {
	sess, err := s.q.CreateSession(ctx, arg)
	return sess, MapError(err)
}

// GetSessionByTokenHash resuelve una sesión por SHA-256 del token de cookie.
func (s *PreTenantStore) GetSessionByTokenHash(ctx context.Context, tokenHash []byte) (db.Session, error) {
	sess, err := s.q.GetSessionByTokenHash(ctx, tokenHash)
	return sess, MapError(err)
}

// RevokeSession marca una sesión como revocada de forma inmediata.
func (s *PreTenantStore) RevokeSession(ctx context.Context, id uuid.UUID, at time.Time) (db.Session, error) {
	ts := at.UTC().Truncate(time.Microsecond)
	sess, err := s.q.RevokeSession(ctx, db.RevokeSessionParams{
		ID:        id,
		RevokedAt: pgtype.Timestamptz{Time: ts, Valid: true},
	})
	return sess, MapError(err)
}

// CreatePAT crea un PAT personal o de agente acotado a una única organización.
func (s *PreTenantStore) CreatePAT(ctx context.Context, arg db.CreatePATParams) (db.PersonalAccessToken, error) {
	pat, err := s.q.CreatePAT(ctx, arg)
	return pat, MapError(err)
}

// GetPATByTokenHash resuelve un PAT por SHA-256 del token bearer.
func (s *PreTenantStore) GetPATByTokenHash(ctx context.Context, tokenHash []byte) (db.PersonalAccessToken, error) {
	pat, err := s.q.GetPATByTokenHash(ctx, tokenHash)
	return pat, MapError(err)
}

// GetPATByOrgAndID obtiene un PAT acotado a orgID sin exponer token_hash.
func (s *PreTenantStore) GetPATByOrgAndID(ctx context.Context, orgID, patID uuid.UUID) (db.GetPATByOrgAndIDRow, error) {
	pat, err := s.q.GetPATByOrgAndID(ctx, db.GetPATByOrgAndIDParams{
		OrganizationID: orgID,
		ID:             patID,
	})
	return pat, MapError(err)
}

// ListPATsByOrgAndUser lista PATs de un usuario en una organización sin exponer token_hash.
func (s *PreTenantStore) ListPATsByOrgAndUser(ctx context.Context, orgID, userID uuid.UUID) ([]db.ListPATsByOrgAndUserRow, error) {
	items, err := s.q.ListPATsByOrgAndUser(ctx, db.ListPATsByOrgAndUserParams{
		OrganizationID: orgID,
		UserID:         userID,
	})
	return items, MapError(err)
}

// ListPATsByOrg lista todos los PATs de una organización sin exponer token_hash.
func (s *PreTenantStore) ListPATsByOrg(ctx context.Context, orgID uuid.UUID) ([]db.ListPATsByOrgRow, error) {
	items, err := s.q.ListPATsByOrg(ctx, orgID)
	return items, MapError(err)
}

// TouchPATLastUsed actualiza personal_access_tokens.last_used_at si sigue activo.
func (s *PreTenantStore) TouchPATLastUsed(ctx context.Context, patID uuid.UUID, at time.Time) error {
	ts := at.UTC().Truncate(time.Microsecond)
	err := s.q.TouchPATLastUsed(ctx, db.TouchPATLastUsedParams{
		ID:         patID,
		LastUsedAt: pgtype.Timestamptz{Time: ts, Valid: true},
	})
	return MapError(err)
}

// RevokePAT revoca un PAT perteneciente a orgID.
func (s *PreTenantStore) RevokePAT(ctx context.Context, orgID, patID uuid.UUID, at time.Time) (db.PersonalAccessToken, error) {
	ts := at.UTC().Truncate(time.Microsecond)
	pat, err := s.q.RevokePAT(ctx, db.RevokePATParams{
		OrganizationID: orgID,
		ID:             patID,
		RevokedAt:      pgtype.Timestamptz{Time: ts, Valid: true},
	})
	return pat, MapError(err)
}

// RegisterServerKey registra una clave pública Ed25519 global del servidor.
func (s *PreTenantStore) RegisterServerKey(ctx context.Context, keyID string, publicKey []byte, label string, createdAt time.Time) (db.ServerKey, error) {
	ts := createdAt.UTC().Truncate(time.Microsecond)
	key, err := s.q.RegisterServerKey(ctx, db.RegisterServerKeyParams{
		KeyID:     keyID,
		PublicKey: publicKey,
		Label:     label,
		CreatedAt: pgtype.Timestamptz{Time: ts, Valid: true},
	})
	return key, MapError(err)
}

// GetServerKeyByID consulta una clave pública de servidor por key_id.
func (s *PreTenantStore) GetServerKeyByID(ctx context.Context, keyID string) (db.ServerKey, error) {
	key, err := s.q.GetServerKeyByID(ctx, keyID)
	return key, MapError(err)
}

// ListServerKeys devuelve todas las claves públicas registradas del servidor.
func (s *PreTenantStore) ListServerKeys(ctx context.Context) ([]db.ServerKey, error) {
	keys, err := s.q.ListServerKeys(ctx)
	return keys, MapError(err)
}

// RevokeServerKey registra revoked_at en una clave de servidor para rotación histórica limpia.
func (s *PreTenantStore) RevokeServerKey(ctx context.Context, keyID string, revokedAt time.Time) (db.ServerKey, error) {
	ts := revokedAt.UTC().Truncate(time.Microsecond)
	key, err := s.q.RevokeServerKey(ctx, db.RevokeServerKeyParams{
		KeyID:     keyID,
		RevokedAt: pgtype.Timestamptz{Time: ts, Valid: true},
	})
	return key, MapError(err)
}
