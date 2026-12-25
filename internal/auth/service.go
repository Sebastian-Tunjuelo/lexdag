package auth

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultSessionTTL      = 168 * time.Hour // 7 días
	defaultTouchInterval   = 5 * time.Minute
	defaultInvitationTTL   = 72 * time.Hour
	maxInvitationTTL       = 30 * 24 * time.Hour
	maxPATNameLength       = 100
	minPasswordLength      = 10
	maxPasswordLength      = 128
	maxDisplayNameLength   = 120
	pgUniqueViolationCode  = "23505"
	auditActionPATCreated  = "pat.created"
	auditActionPATRevoked  = "pat.revoked"
	auditActionInvCreated  = "invitation.created"
	auditActionInvRevoked  = "invitation.revoked"
	auditActionInvAccepted     = "invitation.accepted"
	auditActionAgentForb       = "auth.agent_action_forbidden"
	auditActionHumanSessionReq = "auth.human_session_required"
)

// ServiceOptions configura parámetros temporales del servicio de autenticación.
type ServiceOptions struct {
	SessionTTL    time.Duration
	TouchInterval time.Duration
	Clock         func() time.Time
}

// Principal representa la identidad autenticada resuelta para una petición HTTP.
type Principal struct {
	UserID      uuid.UUID
	Email       string
	DisplayName string
	Method      governance.AuthMethod
	SessionID   *uuid.UUID
	TokenID     *uuid.UUID
	TokenPrefix string
	TokenOrgID  *uuid.UUID
	TokenScopes []governance.Scope
}

// OrgContext combina Principal con el rol vivo y los scopes efectivos en una organización concreta.
type OrgContext struct {
	Principal       Principal
	OrganizationID  uuid.UUID
	LiveRole        governance.Role
	EffectiveScopes []governance.Scope
}

// MembershipSummary resume una membresía organizacional para respuestas REST.
type MembershipSummary struct {
	OrganizationID uuid.UUID       `json:"organization_id"`
	OrgSlug        string          `json:"org_slug"`
	OrgName        string          `json:"org_name"`
	Role           governance.Role `json:"role"`
}

// LoginResult contiene el token opaco de sesión (solo para Set-Cookie) y los datos públicos del usuario.
type LoginResult struct {
	SessionToken string
	SessionID    uuid.UUID
	ExpiresAt    time.Time
	UserID       uuid.UUID
	DisplayName  string
	Memberships  []MembershipSummary
}

// CreatePATInput define la entrada validada para emitir un PAT.
type CreatePATInput struct {
	Name      string
	Kind      governance.TokenKind
	Scopes    []governance.Scope
	ExpiresAt *time.Time
}

// PATSummary expone metadatos seguros de un PAT (nunca token ni token_hash).
type PATSummary struct {
	ID             uuid.UUID            `json:"id"`
	OrganizationID uuid.UUID            `json:"organization_id"`
	UserID         uuid.UUID            `json:"user_id"`
	Name           string               `json:"name"`
	Kind           governance.TokenKind `json:"kind"`
	TokenPrefix    string               `json:"token_prefix"`
	Scopes         []governance.Scope   `json:"scopes"`
	ExpiresAt      *time.Time           `json:"expires_at,omitempty"`
	RevokedAt      *time.Time           `json:"revoked_at,omitempty"`
	LastUsedAt     *time.Time           `json:"last_used_at,omitempty"`
	CreatedAt      time.Time            `json:"created_at"`
}

// CreatedPAT incluye el token en texto plano devuelto una única vez al crearse.
type CreatedPAT struct {
	PAT   PATSummary
	Token string
}

// CreateInvitationInput define la entrada para crear una invitación organizacional.
type CreateInvitationInput struct {
	Email     string
	Role      governance.Role
	ExpiresAt *time.Time
}

// InvitationSummary expone metadatos seguros de una invitación (nunca token ni token_hash).
type InvitationSummary struct {
	ID             uuid.UUID       `json:"id"`
	OrganizationID uuid.UUID       `json:"organization_id"`
	Email          string          `json:"email"`
	Role           governance.Role `json:"role"`
	InvitedBy      uuid.UUID       `json:"invited_by"`
	ExpiresAt      time.Time       `json:"expires_at"`
	AcceptedAt     *time.Time      `json:"accepted_at,omitempty"`
	AcceptedBy     *uuid.UUID      `json:"accepted_by,omitempty"`
	RevokedAt      *time.Time      `json:"revoked_at,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
}

// CreatedInvitation incluye el token en texto plano devuelto una única vez.
type CreatedInvitation struct {
	Invitation InvitationSummary
	Token      string
}

// AcceptInvitationInput soporta alta de usuario nuevo o aceptación por usuario existente con sesión.
type AcceptInvitationInput struct {
	Token       string
	DisplayName string
	Password    string
}

// AcceptedInvitation resume la membresía resultante tras aceptar una invitación.
type AcceptedInvitation struct {
	OrganizationID uuid.UUID       `json:"organization_id"`
	UserID         uuid.UUID       `json:"user_id"`
	Role           governance.Role `json:"role"`
	AcceptedAt     time.Time       `json:"accepted_at"`
}

// Service implementa autenticación local, sesiones opacas, PATs, RBAC y ciclo de invitaciones.
type Service struct {
	pool          *pgxpool.Pool
	preTenant     *postgres.PreTenantStore
	hasher        *PasswordHasher
	signer        ed25519.PrivateKey
	clock         func() time.Time
	sessionTTL    time.Duration
	touchInterval time.Duration
}

// NewService crea un Service validando dependencias obligatorias.
func NewService(pool *pgxpool.Pool, hasher *PasswordHasher, signer ed25519.PrivateKey, opts ServiceOptions) (*Service, error) {
	if pool == nil {
		return nil, errors.New("auth: pool de PostgreSQL requerido")
	}
	if hasher == nil {
		return nil, errors.New("auth: PasswordHasher requerido")
	}
	if len(signer) != ed25519.PrivateKeySize {
		return nil, errors.New("auth: clave privada Ed25519 inválida")
	}
	ttl := opts.SessionTTL
	if ttl == 0 {
		ttl = defaultSessionTTL
	}
	touch := opts.TouchInterval
	if touch == 0 {
		touch = defaultTouchInterval
	}
	clock := opts.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	return &Service{
		pool:          pool,
		preTenant:     postgres.NewPreTenantStore(pool),
		hasher:        hasher,
		signer:        signer,
		clock:         clock,
		sessionTTL:    ttl,
		touchInterval: touch,
	}, nil
}

// SessionTTL devuelve la duración configurada para nuevas sesiones humanas.
func (s *Service) SessionTTL() time.Duration {
	return s.sessionTTL
}

// Login valida credenciales con Argon2id fuera de transacciones BD y con mitigación anti-enumeración.
func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	normEmail := normalizeEmail(email)
	if normEmail == "" || password == "" {
		if err := s.hasher.VerifyDummy(ctx, password); err != nil {
			return LoginResult{}, err
		}
		return LoginResult{}, ErrUnauthorized
	}

	user, err := s.preTenant.GetUserByEmail(ctx, normEmail)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			if dummyErr := s.hasher.VerifyDummy(ctx, password); dummyErr != nil {
				return LoginResult{}, dummyErr
			}
			return LoginResult{}, ErrUnauthorized
		}
		return LoginResult{}, fmt.Errorf("auth: error al buscar usuario: %w", err)
	}

	if !user.IsActive || user.PseudonymizedAt.Valid || user.PasswordHash == nil || *user.PasswordHash == "" {
		if dummyErr := s.hasher.VerifyDummy(ctx, password); dummyErr != nil {
			return LoginResult{}, dummyErr
		}
		return LoginResult{}, ErrUnauthorized
	}

	ok, err := s.hasher.Verify(ctx, password, *user.PasswordHash)
	if err != nil {
		return LoginResult{}, err
	}
	if !ok {
		return LoginResult{}, ErrUnauthorized
	}

	rawToken, tokenHash, err := GenerateOpaqueToken()
	if err != nil {
		return LoginResult{}, err
	}

	now := s.clock().UTC().Truncate(time.Microsecond)
	expiresAt := now.Add(s.sessionTTL)
	sessID := newUUIDv7()

	sess, err := s.preTenant.CreateSession(ctx, db.CreateSessionParams{
		ID:        sessID,
		UserID:    user.ID,
		TokenHash: tokenHash,
		ExpiresAt: pgtype.Timestamptz{Time: expiresAt, Valid: true},
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("auth: error al crear sesión: %w", err)
	}

	memberships, err := s.ListUserMemberships(ctx, user.ID)
	if err != nil {
		return LoginResult{}, err
	}

	return LoginResult{
		SessionToken: rawToken,
		SessionID:    sess.ID,
		ExpiresAt:    sess.ExpiresAt.Time.UTC(),
		UserID:       user.ID,
		DisplayName:  user.DisplayName,
		Memberships:  memberships,
	}, nil
}

// Logout revoca inmediatamente una sesión humana por su ID.
func (s *Service) Logout(ctx context.Context, sessionID uuid.UUID) error {
	now := s.clock().UTC().Truncate(time.Microsecond)
	_, err := s.preTenant.RevokeSession(ctx, sessionID, now)
	if err != nil && !errors.Is(err, postgres.ErrNotFound) {
		return fmt.Errorf("auth: error al revocar sesión: %w", err)
	}
	return nil
}

// AuthenticateSession valida una cookie opaca de sesión y aplica throttling a last_seen_at.
func (s *Service) AuthenticateSession(ctx context.Context, rawToken string) (Principal, error) {
	if strings.TrimSpace(rawToken) == "" {
		return Principal{}, ErrUnauthorized
	}
	tokenHash := HashToken(rawToken)
	sess, err := s.preTenant.GetSessionByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return Principal{}, ErrUnauthorized
		}
		return Principal{}, fmt.Errorf("auth: error al resolver sesión: %w", err)
	}

	now := s.clock().UTC().Truncate(time.Microsecond)
	if sess.RevokedAt.Valid || !sess.ExpiresAt.Valid || !sess.ExpiresAt.Time.After(now) {
		return Principal{}, ErrUnauthorized
	}

	user, err := s.preTenant.GetUserByID(ctx, sess.UserID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return Principal{}, ErrUnauthorized
		}
		return Principal{}, fmt.Errorf("auth: error al cargar usuario de sesión: %w", err)
	}
	if !user.IsActive || user.PseudonymizedAt.Valid {
		return Principal{}, ErrUnauthorized
	}

	if !sess.LastSeenAt.Valid || now.Sub(sess.LastSeenAt.Time.UTC()) >= s.touchInterval {
		_ = s.preTenant.TouchSessionLastSeen(ctx, sess.ID, now)
	}

	email := ""
	if user.Email != nil {
		email = *user.Email
	}
	sessID := sess.ID
	return Principal{
		UserID:      user.ID,
		Email:       email,
		DisplayName: user.DisplayName,
		Method:      governance.AuthMethodSession,
		SessionID:   &sessID,
	}, nil
}

// AuthenticatePAT valida un Personal Access Token Bearer y aplica throttling a last_used_at.
func (s *Service) AuthenticatePAT(ctx context.Context, rawToken string) (Principal, error) {
	if strings.TrimSpace(rawToken) == "" {
		return Principal{}, ErrUnauthorized
	}
	tokenHash := HashToken(rawToken)
	pat, err := s.preTenant.GetPATByTokenHash(ctx, tokenHash)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return Principal{}, ErrUnauthorized
		}
		return Principal{}, fmt.Errorf("auth: error al resolver PAT: %w", err)
	}

	now := s.clock().UTC().Truncate(time.Microsecond)
	if pat.RevokedAt.Valid {
		return Principal{}, ErrUnauthorized
	}
	if pat.ExpiresAt.Valid && !pat.ExpiresAt.Time.After(now) {
		return Principal{}, ErrUnauthorized
	}

	user, err := s.preTenant.GetUserByID(ctx, pat.UserID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return Principal{}, ErrUnauthorized
		}
		return Principal{}, fmt.Errorf("auth: error al cargar usuario de PAT: %w", err)
	}
	if !user.IsActive || user.PseudonymizedAt.Valid {
		return Principal{}, ErrUnauthorized
	}

	scopes, err := governance.StringsToScopes(pat.Scopes)
	if err != nil {
		return Principal{}, ErrUnauthorized
	}
	kind, err := governance.ParseTokenKind(pat.Kind)
	if err != nil {
		return Principal{}, ErrUnauthorized
	}

	method := governance.AuthMethodPATPersonal
	if kind == governance.TokenKindAgent {
		method = governance.AuthMethodPATAgent
	}

	if !pat.LastUsedAt.Valid || now.Sub(pat.LastUsedAt.Time.UTC()) >= s.touchInterval {
		_ = s.preTenant.TouchPATLastUsed(ctx, pat.ID, now)
	}

	email := ""
	if user.Email != nil {
		email = *user.Email
	}
	tokID := pat.ID
	orgID := pat.OrganizationID
	return Principal{
		UserID:      user.ID,
		Email:       email,
		DisplayName: user.DisplayName,
		Method:      method,
		TokenID:     &tokID,
		TokenPrefix: pat.TokenPrefix,
		TokenOrgID:  &orgID,
		TokenScopes: scopes,
	}, nil
}

// ListUserMemberships devuelve las membresías activas de un usuario junto con slug y nombre de organización.
func (s *Service) ListUserMemberships(ctx context.Context, userID uuid.UUID) ([]MembershipSummary, error) {
	rows, err := s.preTenant.ListMembershipsByUserWithOrg(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("auth: error al listar membresías: %w", err)
	}
	out := make([]MembershipSummary, 0, len(rows))
	for _, r := range rows {
		role, parseErr := governance.ParseRole(r.Role)
		if parseErr != nil {
			return nil, fmt.Errorf("auth: rol corrupto en membresía: %w", parseErr)
		}
		out = append(out, MembershipSummary{
			OrganizationID: r.OrganizationID,
			OrgSlug:        r.OrgSlug,
			OrgName:        r.OrgName,
			Role:           role,
		})
	}
	return out, nil
}

// ResolveOrgAccess valida pertenencia anti-IDOR en orgID, evalúa rol_vivo ∩ scopes,
// aplica techo duro kind=agent (con auditoría Ed25519) y barrera HITL RequireHumanSession.
func (s *Service) ResolveOrgAccess(ctx context.Context, p Principal, orgID uuid.UUID, required governance.Scope, requireHuman bool) (OrgContext, error) {
	if orgID == uuid.Nil {
		return OrgContext{}, ErrNotFound
	}
	// Los PATs pertenecen a una sola organización; cualquier intento cross-org responde 404 anti-IDOR.
	if p.Method != governance.AuthMethodSession {
		if p.TokenOrgID == nil || *p.TokenOrgID != orgID {
			return OrgContext{}, ErrNotFound
		}
	}

	membership, err := s.preTenant.GetMembership(ctx, orgID, p.UserID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return OrgContext{}, ErrNotFound
		}
		return OrgContext{}, fmt.Errorf("auth: error al verificar membresía: %w", err)
	}

	liveRole, err := governance.ParseRole(membership.Role)
	if err != nil {
		return OrgContext{}, fmt.Errorf("auth: rol de membresía inválido: %w", err)
	}

	authErr := governance.Authorize(governance.AccessRequest{
		LiveRole:            liveRole,
		Method:              p.Method,
		TokenScopes:         p.TokenScopes,
		RequiredScope:       required,
		RequireHumanSession: requireHuman,
	})
	if authErr != nil {
		var de *governance.DomainError
		if errors.As(authErr, &de) && de.Code == governance.ErrCodeAgentActionForbidden {
			s.recordAgentForbidden(ctx, orgID, p, map[string]any{
				"required_scope":        string(required),
				"require_human_session": requireHuman,
			})
			return OrgContext{}, newError(http.StatusForbidden, ErrCodeAgentActionForb, de.Message, nil)
		}
		if errors.As(authErr, &de) && de.Code == governance.ErrCodeHumanSessionRequired {
			s.recordHumanSessionRequired(ctx, orgID, p, map[string]any{
				"required_scope":        string(required),
				"require_human_session": requireHuman,
			})
			return OrgContext{}, newError(http.StatusForbidden, ErrCodeHumanSessionReq, de.Message, nil)
		}
		if errors.As(authErr, &de) && de.Code == governance.ErrCodeForbidden {
			return OrgContext{}, newError(http.StatusForbidden, ErrCodeForbidden, de.Message, nil)
		}
		return OrgContext{}, newError(http.StatusBadRequest, ErrCodeInvalidRequest, authErr.Error(), nil)
	}

	return OrgContext{
		Principal:       p,
		OrganizationID:  orgID,
		LiveRole:        liveRole,
		EffectiveScopes: governance.EffectiveScopes(liveRole, p.Method, p.TokenScopes),
	}, nil
}

// CreatePAT emite un PAT personal o de agente dentro de una transacción con auditoría Ed25519.
// Exige sesión humana (RequireHumanSession) verificada en ResolveOrgAccess y además defendida aquí.
func (s *Service) CreatePAT(ctx context.Context, orgCtx OrgContext, in CreatePATInput) (CreatedPAT, error) {
	if orgCtx.Principal.Method == governance.AuthMethodPATAgent {
		s.recordAgentForbidden(ctx, orgCtx.OrganizationID, orgCtx.Principal, map[string]any{
			"operation": "pat.create",
		})
		return CreatedPAT{}, newError(http.StatusForbidden, ErrCodeAgentActionForb, "los tokens de agente no pueden emitir otros PATs", nil)
	}
	if orgCtx.Principal.Method != governance.AuthMethodSession {
		return CreatedPAT{}, newError(http.StatusForbidden, ErrCodeHumanSessionReq, "emitir un PAT requiere una sesión humana activa", nil)
	}

	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > maxPATNameLength {
		return CreatedPAT{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, fmt.Sprintf("el nombre del PAT debe tener entre 1 y %d caracteres", maxPATNameLength), nil)
	}
	kind, err := governance.ParseTokenKind(string(in.Kind))
	if err != nil {
		return CreatedPAT{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, "el tipo de PAT debe ser 'personal' o 'agent'", nil)
	}

	now := s.clock().UTC().Truncate(time.Microsecond)
	var expTS pgtype.Timestamptz
	if in.ExpiresAt != nil {
		exp := in.ExpiresAt.UTC().Truncate(time.Microsecond)
		if !exp.After(now) {
			return CreatedPAT{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, "la fecha de expiración del PAT debe ser futura", nil)
		}
		expTS = pgtype.Timestamptz{Time: exp, Valid: true}
	}

	validatedScopes, err := governance.ValidatePATScopes(orgCtx.LiveRole, kind, in.Scopes)
	if err != nil {
		var de *governance.DomainError
		if errors.As(err, &de) && de.Code == governance.ErrCodeAgentActionForbidden {
			s.recordAgentForbidden(ctx, orgCtx.OrganizationID, orgCtx.Principal, map[string]any{
				"operation":        "pat.create",
				"requested_kind":   string(kind),
				"requested_scopes": governance.ScopesToStrings(in.Scopes),
			})
			return CreatedPAT{}, newError(http.StatusForbidden, ErrCodeAgentActionForb, de.Message, nil)
		}
		if errors.As(err, &de) && de.Code == governance.ErrCodeForbidden {
			return CreatedPAT{}, newError(http.StatusForbidden, ErrCodeForbidden, de.Message, nil)
		}
		return CreatedPAT{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, err.Error(), nil)
	}

	rawToken, prefix, tokenHash, err := GeneratePAT(kind)
	if err != nil {
		return CreatedPAT{}, err
	}

	patID := newUUIDv7()
	scopeStrings := governance.ScopesToStrings(validatedScopes)

	var created db.PersonalAccessToken
	if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var createErr error
		created, createErr = q.CreatePAT(ctx, db.CreatePATParams{
			ID:             patID,
			OrganizationID: orgCtx.OrganizationID,
			UserID:         orgCtx.Principal.UserID,
			Name:           name,
			Kind:           string(kind),
			TokenPrefix:    prefix,
			TokenHash:      tokenHash,
			Scopes:         scopeStrings,
			ExpiresAt:      expTS,
		})
		if createErr != nil {
			return createErr
		}

		actorID := orgCtx.Principal.UserID
		_, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorTypeForMethod(orgCtx.Principal.Method),
			ActorID:      &actorID,
			TokenID:      orgCtx.Principal.TokenID,
			Action:       auditActionPATCreated,
			ResourceType: "personal_access_token",
			ResourceID:   patID.String(),
			Metadata: map[string]any{
				"kind":         string(kind),
				"scopes":       scopeStrings,
				"token_prefix": prefix,
			},
		})
		return auditErr
	}); err != nil {
		return CreatedPAT{}, fmt.Errorf("auth: error al crear PAT: %w", err)
	}

	return CreatedPAT{
		PAT: PATSummary{
			ID:             created.ID,
			OrganizationID: created.OrganizationID,
			UserID:         created.UserID,
			Name:           created.Name,
			Kind:           kind,
			TokenPrefix:    created.TokenPrefix,
			Scopes:         validatedScopes,
			ExpiresAt:      timestamptzPtr(created.ExpiresAt),
			RevokedAt:      timestamptzPtr(created.RevokedAt),
			LastUsedAt:     timestamptzPtr(created.LastUsedAt),
			CreatedAt:      created.CreatedAt.Time.UTC(),
		},
		Token: rawToken,
	}, nil
}

// ListPATs devuelve los PATs del usuario actual en la organización o todos si includeAll=true y posee admin.
func (s *Service) ListPATs(ctx context.Context, orgCtx OrgContext, includeAll bool) ([]PATSummary, error) {
	if includeAll {
		if orgCtx.Principal.Method == governance.AuthMethodPATAgent {
			s.recordAgentForbidden(ctx, orgCtx.OrganizationID, orgCtx.Principal, map[string]any{
				"operation":      "pat.list_all",
				"required_scope": string(governance.ScopeAdmin),
			})
			return nil, newError(http.StatusForbidden, ErrCodeAgentActionForb, "los tokens de agente no tienen permitido listar todos los PATs de la organización", nil)
		}
		if err := governance.Authorize(governance.AccessRequest{
			LiveRole:      orgCtx.LiveRole,
			Method:        orgCtx.Principal.Method,
			TokenScopes:   orgCtx.Principal.TokenScopes,
			RequiredScope: governance.ScopeAdmin,
		}); err != nil {
			return nil, newError(http.StatusForbidden, ErrCodeForbidden, "se requiere el scope admin para listar todos los PATs de la organización", nil)
		}

		rows, err := s.preTenant.ListPATsByOrg(ctx, orgCtx.OrganizationID)
		if err != nil {
			return nil, fmt.Errorf("auth: error al listar PATs de la organización: %w", err)
		}
		out := make([]PATSummary, 0, len(rows))
		for _, r := range rows {
			summary, convErr := patSummaryFromOrgRow(r.ID, r.OrganizationID, r.UserID, r.Name, r.Kind, r.TokenPrefix, r.Scopes, r.ExpiresAt, r.RevokedAt, r.LastUsedAt, r.CreatedAt)
			if convErr != nil {
				return nil, convErr
			}
			out = append(out, summary)
		}
		return out, nil
	}

	rows, err := s.preTenant.ListPATsByOrgAndUser(ctx, orgCtx.OrganizationID, orgCtx.Principal.UserID)
	if err != nil {
		return nil, fmt.Errorf("auth: error al listar PATs del usuario: %w", err)
	}
	out := make([]PATSummary, 0, len(rows))
	for _, r := range rows {
		summary, convErr := patSummaryFromOrgRow(r.ID, r.OrganizationID, r.UserID, r.Name, r.Kind, r.TokenPrefix, r.Scopes, r.ExpiresAt, r.RevokedAt, r.LastUsedAt, r.CreatedAt)
		if convErr != nil {
			return nil, convErr
		}
		out = append(out, summary)
	}
	return out, nil
}

// RevokePAT revoca un PAT propio o de terceros (si el actor posee scope admin) y registra auditoría Ed25519.
func (s *Service) RevokePAT(ctx context.Context, orgCtx OrgContext, patID uuid.UUID) error {
	if orgCtx.Principal.Method == governance.AuthMethodPATAgent {
		s.recordAgentForbidden(ctx, orgCtx.OrganizationID, orgCtx.Principal, map[string]any{
			"operation": "pat.revoke",
			"pat_id":    patID.String(),
		})
		return newError(http.StatusForbidden, ErrCodeAgentActionForb, "los tokens de agente no pueden revocar PATs", nil)
	}

	pat, err := s.preTenant.GetPATByOrgAndID(ctx, orgCtx.OrganizationID, patID)
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("auth: error al buscar PAT: %w", err)
	}

	if pat.UserID != orgCtx.Principal.UserID {
		if err := governance.Authorize(governance.AccessRequest{
			LiveRole:      orgCtx.LiveRole,
			Method:        orgCtx.Principal.Method,
			TokenScopes:   orgCtx.Principal.TokenScopes,
			RequiredScope: governance.ScopeAdmin,
		}); err != nil {
			// Anti-IDOR: no revelar existencia de PAT ajeno a no-administradores.
			return ErrNotFound
		}
	}

	now := s.clock().UTC().Truncate(time.Microsecond)
	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, revErr := q.RevokePAT(ctx, db.RevokePATParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             patID,
			RevokedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		}); revErr != nil {
			if errors.Is(revErr, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return revErr
		}
		actorID := orgCtx.Principal.UserID
		_, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorTypeForMethod(orgCtx.Principal.Method),
			ActorID:      &actorID,
			TokenID:      orgCtx.Principal.TokenID,
			Action:       auditActionPATRevoked,
			ResourceType: "personal_access_token",
			ResourceID:   patID.String(),
			Metadata: map[string]any{
				"pat_id": patID.String(),
			},
		})
		return auditErr
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("auth: error al revocar PAT: %w", err)
	}
	return nil
}

// CreateInvitation crea una invitación de un solo uso bajo FORCE RLS y registra auditoría Ed25519 sin PII.
func (s *Service) CreateInvitation(ctx context.Context, orgCtx OrgContext, in CreateInvitationInput) (CreatedInvitation, error) {
	email := normalizeEmail(in.Email)
	if !isValidEmail(email) {
		return CreatedInvitation{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, "el correo electrónico de la invitación no es válido", nil)
	}
	role, err := governance.ParseRole(string(in.Role))
	if err != nil {
		return CreatedInvitation{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, "el rol de la invitación no es válido", nil)
	}

	now := s.clock().UTC().Truncate(time.Microsecond)
	expiresAt := now.Add(defaultInvitationTTL)
	if in.ExpiresAt != nil {
		expiresAt = in.ExpiresAt.UTC().Truncate(time.Microsecond)
	}
	if !expiresAt.After(now) || expiresAt.Sub(now) > maxInvitationTTL {
		return CreatedInvitation{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, "la expiración de la invitación debe estar entre ahora y 30 días", nil)
	}

	rawToken, tokenHash, err := GenerateOpaqueToken()
	if err != nil {
		return CreatedInvitation{}, err
	}

	invID := newUUIDv7()
	var created db.Invitation
	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var createErr error
		created, createErr = q.CreateInvitation(ctx, db.CreateInvitationParams{
			ID:             invID,
			OrganizationID: orgCtx.OrganizationID,
			Email:          email,
			Role:           string(role),
			TokenHash:      tokenHash,
			InvitedBy:      orgCtx.Principal.UserID,
			ExpiresAt:      pgtype.Timestamptz{Time: expiresAt, Valid: true},
		})
		if createErr != nil {
			if isUniqueViolation(createErr) {
				return newError(http.StatusConflict, ErrCodeConflict, "ya existe una invitación pendiente para ese correo en esta organización", nil)
			}
			return createErr
		}
		actorID := orgCtx.Principal.UserID
		_, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorTypeForMethod(orgCtx.Principal.Method),
			ActorID:      &actorID,
			TokenID:      orgCtx.Principal.TokenID,
			Action:       auditActionInvCreated,
			ResourceType: "invitation",
			ResourceID:   invID.String(),
			Metadata: map[string]any{
				"role": string(role),
			},
		})
		return auditErr
	})
	if err != nil {
		var authErr *Error
		if errors.As(err, &authErr) {
			return CreatedInvitation{}, authErr
		}
		return CreatedInvitation{}, fmt.Errorf("auth: error al crear invitación: %w", err)
	}

	return CreatedInvitation{
		Invitation: invitationSummaryFromDB(created, role),
		Token:      rawToken,
	}, nil
}

// ListInvitations devuelve las invitaciones de la organización bajo FORCE RLS.
func (s *Service) ListInvitations(ctx context.Context, orgCtx OrgContext) ([]InvitationSummary, error) {
	var rows []db.Invitation
	if err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var listErr error
		rows, listErr = q.ListInvitationsByOrg(ctx, orgCtx.OrganizationID)
		return listErr
	}); err != nil {
		return nil, fmt.Errorf("auth: error al listar invitaciones: %w", err)
	}

	out := make([]InvitationSummary, 0, len(rows))
	for _, r := range rows {
		role, err := governance.ParseRole(r.Role)
		if err != nil {
			return nil, fmt.Errorf("auth: rol corrupto en invitación: %w", err)
		}
		out = append(out, invitationSummaryFromDB(r, role))
	}
	return out, nil
}

// RevokeInvitation revoca una invitación pendiente bajo FORCE RLS y registra auditoría Ed25519.
func (s *Service) RevokeInvitation(ctx context.Context, orgCtx OrgContext, invitationID uuid.UUID) error {
	now := s.clock().UTC().Truncate(time.Microsecond)
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		if _, revErr := q.RevokeInvitation(ctx, db.RevokeInvitationParams{
			OrganizationID: orgCtx.OrganizationID,
			ID:             invitationID,
			RevokedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		}); revErr != nil {
			if errors.Is(revErr, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return revErr
		}
		actorID := orgCtx.Principal.UserID
		_, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorTypeForMethod(orgCtx.Principal.Method),
			ActorID:      &actorID,
			TokenID:      orgCtx.Principal.TokenID,
			Action:       auditActionInvRevoked,
			ResourceType: "invitation",
			ResourceID:   invitationID.String(),
			Metadata: map[string]any{
				"invitation_id": invitationID.String(),
			},
		})
		return auditErr
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("auth: error al revocar invitación: %w", err)
	}
	return nil
}

// AcceptInvitation acepta una invitación dentro de WithTenantTx(orgID) para usuario nuevo o existente.
func (s *Service) AcceptInvitation(ctx context.Context, orgID uuid.UUID, actor *Principal, in AcceptInvitationInput) (AcceptedInvitation, error) {
	if orgID == uuid.Nil || strings.TrimSpace(in.Token) == "" {
		return AcceptedInvitation{}, ErrNotFound
	}
	tokenHash := HashToken(strings.TrimSpace(in.Token))
	now := s.clock().UTC().Truncate(time.Microsecond)

	// Flujo 1: usuario existente con sesión humana.
	if actor != nil {
		if actor.Method != governance.AuthMethodSession {
			// Los PATs pertenecen a una sola organización; bloquear cross-org (404 anti-IDOR) antes de auditar.
			if actor.TokenOrgID == nil || *actor.TokenOrgID != orgID {
				return AcceptedInvitation{}, ErrNotFound
			}
			if actor.Method == governance.AuthMethodPATAgent {
				s.recordAgentForbidden(ctx, orgID, *actor, map[string]any{"operation": "invitation.accept"})
				return AcceptedInvitation{}, newError(http.StatusForbidden, ErrCodeAgentActionForb, "los tokens de agente no pueden aceptar invitaciones", nil)
			}
			return AcceptedInvitation{}, newError(http.StatusForbidden, ErrCodeHumanSessionReq, "aceptar una invitación con cuenta existente requiere una sesión humana", nil)
		}

		var result AcceptedInvitation
		err := postgres.WithTenantTx(ctx, s.pool, orgID, func(ctx context.Context, q *db.Queries) error {
			inv, getErr := q.GetInvitationByTokenHash(ctx, db.GetInvitationByTokenHashParams{
				OrganizationID: orgID,
				TokenHash:      tokenHash,
			})
			if getErr != nil {
				if errors.Is(getErr, pgx.ErrNoRows) {
					return ErrNotFound
				}
				return getErr
			}
			if inv.AcceptedAt.Valid || inv.RevokedAt.Valid || !inv.ExpiresAt.Valid || !inv.ExpiresAt.Time.After(now) {
				return ErrNotFound
			}
			if !strings.EqualFold(normalizeEmail(actor.Email), normalizeEmail(inv.Email)) {
				return newError(http.StatusForbidden, ErrCodeForbidden, "la invitación corresponde a otro correo electrónico", nil)
			}

			acceptedBy := actor.UserID
			accepted, accErr := q.AcceptInvitation(ctx, db.AcceptInvitationParams{
				OrganizationID: orgID,
				TokenHash:      tokenHash,
				AcceptedAt:     pgtype.Timestamptz{Time: now, Valid: true},
				AcceptedBy:     &acceptedBy,
			})
			if accErr != nil {
				if errors.Is(accErr, pgx.ErrNoRows) {
					return ErrNotFound
				}
				return accErr
			}
			if _, memErr := q.UpsertMembership(ctx, db.UpsertMembershipParams{
				OrganizationID: orgID,
				UserID:         actor.UserID,
				Role:           accepted.Role,
			}); memErr != nil {
				return memErr
			}
			if _, auditErr := postgres.AppendAuditLog(ctx, q, orgID, s.signer, now, postgres.AuditInput{
				ActorType:    "user",
				ActorID:      &acceptedBy,
				Action:       auditActionInvAccepted,
				ResourceType: "invitation",
				ResourceID:   accepted.ID.String(),
				Metadata: map[string]any{
					"role":     accepted.Role,
					"new_user": false,
				},
			}); auditErr != nil {
				return auditErr
			}
			role, parseErr := governance.ParseRole(accepted.Role)
			if parseErr != nil {
				return parseErr
			}
			result = AcceptedInvitation{
				OrganizationID: orgID,
				UserID:         actor.UserID,
				Role:           role,
				AcceptedAt:     now,
			}
			return nil
		})
		if err != nil {
			var authErr *Error
			if errors.As(err, &authErr) {
				return AcceptedInvitation{}, authErr
			}
			return AcceptedInvitation{}, fmt.Errorf("auth: error al aceptar invitación: %w", err)
		}
		return result, nil
	}

	// Flujo 2: usuario nuevo sin sesión.
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" || len(displayName) > maxDisplayNameLength {
		return AcceptedInvitation{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, fmt.Sprintf("display_name debe tener entre 1 y %d caracteres", maxDisplayNameLength), nil)
	}
	if len(in.Password) < minPasswordLength || len(in.Password) > maxPasswordLength {
		return AcceptedInvitation{}, newError(http.StatusUnprocessableEntity, ErrCodeValidationError, fmt.Sprintf("la contraseña debe tener entre %d y %d caracteres", minPasswordLength, maxPasswordLength), nil)
	}

	// Comprobar existencia/vigencia de la invitación antes del cómputo Argon2id.
	var inv db.Invitation
	err := postgres.WithTenantTx(ctx, s.pool, orgID, func(ctx context.Context, q *db.Queries) error {
		var getErr error
		inv, getErr = q.GetInvitationByTokenHash(ctx, db.GetInvitationByTokenHashParams{
			OrganizationID: orgID,
			TokenHash:      tokenHash,
		})
		if getErr != nil {
			if errors.Is(getErr, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return getErr
		}
		if inv.AcceptedAt.Valid || inv.RevokedAt.Valid || !inv.ExpiresAt.Valid || !inv.ExpiresAt.Time.After(now) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		var authErr *Error
		if errors.As(err, &authErr) {
			return AcceptedInvitation{}, authErr
		}
		return AcceptedInvitation{}, fmt.Errorf("auth: error al verificar invitación: %w", err)
	}

	// Verificar si el correo ya está registrado antes de hashear.
	if _, err := s.preTenant.GetUserByEmail(ctx, inv.Email); err == nil {
		return AcceptedInvitation{}, newError(http.StatusConflict, ErrCodeConflict, "ya existe una cuenta registrada para ese correo electrónico", nil)
	} else if !errors.Is(err, postgres.ErrNotFound) {
		return AcceptedInvitation{}, fmt.Errorf("auth: error al comprobar correo existente: %w", err)
	}

	// Argon2id siempre fuera de la transacción de base de datos.
	pwHash, err := s.hasher.Hash(ctx, in.Password)
	if err != nil {
		return AcceptedInvitation{}, err
	}

	newUserID := newUUIDv7()
	var result AcceptedInvitation
	err = postgres.WithTenantTx(ctx, s.pool, orgID, func(ctx context.Context, q *db.Queries) error {
		email := inv.Email
		if _, userErr := q.CreateUser(ctx, db.CreateUserParams{
			ID:           newUserID,
			Email:        &email,
			DisplayName:  displayName,
			PasswordHash: &pwHash,
			IsActive:     true,
		}); userErr != nil {
			if isUniqueViolation(userErr) {
				return newError(http.StatusConflict, ErrCodeConflict, "ya existe una cuenta registrada para ese correo electrónico", nil)
			}
			return userErr
		}

		acceptedBy := newUserID
		accepted, accErr := q.AcceptInvitation(ctx, db.AcceptInvitationParams{
			OrganizationID: orgID,
			TokenHash:      tokenHash,
			AcceptedAt:     pgtype.Timestamptz{Time: now, Valid: true},
			AcceptedBy:     &acceptedBy,
		})
		if accErr != nil {
			if errors.Is(accErr, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return accErr
		}
		if _, memErr := q.UpsertMembership(ctx, db.UpsertMembershipParams{
			OrganizationID: orgID,
			UserID:         newUserID,
			Role:           accepted.Role,
		}); memErr != nil {
			return memErr
		}
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgID, s.signer, now, postgres.AuditInput{
			ActorType:    "user",
			ActorID:      &acceptedBy,
			Action:       auditActionInvAccepted,
			ResourceType: "invitation",
			ResourceID:   accepted.ID.String(),
			Metadata: map[string]any{
				"role":     accepted.Role,
				"new_user": true,
			},
		}); auditErr != nil {
			return auditErr
		}
		role, parseErr := governance.ParseRole(accepted.Role)
		if parseErr != nil {
			return parseErr
		}
		result = AcceptedInvitation{
			OrganizationID: orgID,
			UserID:         newUserID,
			Role:           role,
			AcceptedAt:     now,
		}
		return nil
	})
	if err != nil {
		var authErr *Error
		if errors.As(err, &authErr) {
			return AcceptedInvitation{}, authErr
		}
		return AcceptedInvitation{}, fmt.Errorf("auth: error al aceptar invitación de usuario nuevo: %w", err)
	}
	return result, nil
}

func (s *Service) recordAgentForbidden(ctx context.Context, orgID uuid.UUID, p Principal, meta map[string]any) {
	s.recordAuthRejection(ctx, orgID, p, auditActionAgentForb, meta)
}

func (s *Service) recordHumanSessionRequired(ctx context.Context, orgID uuid.UUID, p Principal, meta map[string]any) {
	s.recordAuthRejection(ctx, orgID, p, auditActionHumanSessionReq, meta)
}

func (s *Service) recordAuthRejection(ctx context.Context, orgID uuid.UUID, p Principal, action string, meta map[string]any) {
	now := s.clock().UTC().Truncate(time.Microsecond)
	actorID := p.UserID
	actorType := actorTypeForMethod(p.Method)
	if err := postgres.WithTenantTx(ctx, s.pool, orgID, func(ctx context.Context, q *db.Queries) error {
		_, err := postgres.AppendAuditLog(ctx, q, orgID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      &actorID,
			TokenID:      p.TokenID,
			Action:       action,
			ResourceType: "authorization",
			ResourceID:   orgID.String(),
			Metadata:     meta,
		})
		return err
	}); err != nil {
		slog.Default().Error(
			"error al registrar evento de auditoría de acción prohibida",
			slog.String("organization_id", orgID.String()),
			slog.String("actor_type", actorType),
			slog.String("action", action),
			slog.String("error", err.Error()),
		)
	}
}

func actorTypeForMethod(method governance.AuthMethod) string {
	switch method {
	case governance.AuthMethodSession:
		return "user"
	case governance.AuthMethodPATPersonal:
		return "pat_personal"
	case governance.AuthMethodPATAgent:
		return "pat_agent"
	default:
		return "system"
	}
}

func patSummaryFromOrgRow(
	id, orgID, userID uuid.UUID,
	name, rawKind, tokenPrefix string,
	rawScopes []string,
	expiresAt, revokedAt, lastUsedAt, createdAt pgtype.Timestamptz,
) (PATSummary, error) {
	kind, err := governance.ParseTokenKind(rawKind)
	if err != nil {
		return PATSummary{}, fmt.Errorf("auth: kind corrupto en PAT: %w", err)
	}
	scopes, err := governance.StringsToScopes(rawScopes)
	if err != nil {
		return PATSummary{}, fmt.Errorf("auth: scope corrupto en PAT: %w", err)
	}
	return PATSummary{
		ID:             id,
		OrganizationID: orgID,
		UserID:         userID,
		Name:           name,
		Kind:           kind,
		TokenPrefix:    tokenPrefix,
		Scopes:         scopes,
		ExpiresAt:      timestamptzPtr(expiresAt),
		RevokedAt:      timestamptzPtr(revokedAt),
		LastUsedAt:     timestamptzPtr(lastUsedAt),
		CreatedAt:      createdAt.Time.UTC(),
	}, nil
}

func invitationSummaryFromDB(inv db.Invitation, role governance.Role) InvitationSummary {
	return InvitationSummary{
		ID:             inv.ID,
		OrganizationID: inv.OrganizationID,
		Email:          inv.Email,
		Role:           role,
		InvitedBy:      inv.InvitedBy,
		ExpiresAt:      inv.ExpiresAt.Time.UTC(),
		AcceptedAt:     timestamptzPtr(inv.AcceptedAt),
		AcceptedBy:     inv.AcceptedBy,
		RevokedAt:      timestamptzPtr(inv.RevokedAt),
		CreatedAt:      inv.CreatedAt.Time.UTC(),
	}
}

func timestamptzPtr(ts pgtype.Timestamptz) *time.Time {
	if !ts.Valid {
		return nil
	}
	t := ts.Time.UTC()
	return &t
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func isValidEmail(email string) bool {
	if email == "" || len(email) > 254 {
		return false
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return false
	}
	local, domain, ok := strings.Cut(email, "@")
	return ok && local != "" && domain != "" && strings.Contains(domain, ".")
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolationCode
}

func newUUIDv7() uuid.UUID {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.New()
	}
	return id
}
