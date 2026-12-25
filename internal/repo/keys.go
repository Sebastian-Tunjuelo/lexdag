package repo

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	maxKeyLabelLength    = 120
	maxRevokeReasonLen   = 300
	auditActionKeyReg    = "user_key.registered"
	auditActionKeyRevoke = "user_key.revoked"
)

// RegisterUserKeyInput contiene los parámetros para registrar una clave pública Ed25519 de autor.
type RegisterUserKeyInput struct {
	PublicKey string
	Label     string
}

// ListUserKeysFilter filtra el listado de claves de usuario dentro de la organización.
type ListUserKeysFilter struct {
	All        bool
	ActiveOnly bool
}

// UserKeySummary expone metadatos públicos de una clave Ed25519 de autor.
type UserKeySummary struct {
	ID               uuid.UUID  `json:"id"`
	OrganizationID   uuid.UUID  `json:"organization_id"`
	UserID           uuid.UUID  `json:"user_id"`
	KeyID            string     `json:"key_id"`
	PublicKeyPEM     string     `json:"public_key_pem"`
	Label            string     `json:"label"`
	CreatedAt        time.Time  `json:"created_at"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	RevokedBy        *uuid.UUID `json:"revoked_by,omitempty"`
	RevocationReason *string    `json:"revocation_reason,omitempty"`
}

// ServerKeySummary expone metadatos públicos de una clave global del servidor.
type ServerKeySummary struct {
	KeyID        string     `json:"key_id"`
	PublicKeyPEM string     `json:"public_key_pem"`
	Label        string     `json:"label"`
	CreatedAt    time.Time  `json:"created_at"`
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	IsActive     bool       `json:"is_active"`
}

// ParsePublicKeyInput acepta una clave pública Ed25519 en PEM PKIX o 64 caracteres hexadecimales (32 bytes)
// y deriva su fingerprint determinístico KeyID.
func ParsePublicKeyInput(raw string) (ed25519.PublicKey, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, "", errInvalidSignature("la clave pública Ed25519 es obligatoria")
	}

	var pub ed25519.PublicKey
	if strings.HasPrefix(trimmed, "-----BEGIN ") {
		block, rest := pem.Decode([]byte(trimmed))
		if block == nil || strings.TrimSpace(string(rest)) != "" {
			return nil, "", errInvalidSignature("la clave pública no contiene un único bloque PEM válido")
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, "", errInvalidSignature("la clave pública PEM PKIX no es válida")
		}
		edPub, ok := parsed.(ed25519.PublicKey)
		if !ok || len(edPub) != ed25519.PublicKeySize {
			return nil, "", errInvalidSignature("la clave pública debe ser de tipo Ed25519")
		}
		pub = edPub
	} else {
		if len(trimmed) != ed25519.PublicKeySize*2 {
			return nil, "", errInvalidSignature("la clave pública debe ser PEM PKIX o 64 caracteres hexadecimales (32 bytes)")
		}
		decoded, err := hex.DecodeString(trimmed)
		if err != nil || len(decoded) != ed25519.PublicKeySize {
			return nil, "", errInvalidSignature("la clave pública hexadecimal no es válida")
		}
		pub = ed25519.PublicKey(decoded)
	}

	keyID, err := dag.KeyID(pub)
	if err != nil {
		return nil, "", errInvalidSignature("no se pudo calcular el key_id de la clave pública")
	}
	return pub, keyID, nil
}

// EncodePublicKeyPEM serializa una clave pública Ed25519 al formato PEM PKIX estándar.
func EncodePublicKeyPEM(pub ed25519.PublicKey) (string, error) {
	if len(pub) != ed25519.PublicKeySize {
		return "", errInvalidSignature("tamaño de clave pública Ed25519 inválido")
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", fmt.Errorf("repo: error al serializar clave pública PKIX: %w", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

func mapUserKeySummary(k db.UserKey) (UserKeySummary, error) {
	pubPEM, err := EncodePublicKeyPEM(ed25519.PublicKey(k.PublicKey))
	if err != nil {
		return UserKeySummary{}, err
	}
	var revokedAt *time.Time
	if k.RevokedAt.Valid {
		t := k.RevokedAt.Time.UTC()
		revokedAt = &t
	}
	return UserKeySummary{
		ID:               k.ID,
		OrganizationID:   k.OrganizationID,
		UserID:           k.UserID,
		KeyID:            k.KeyID,
		PublicKeyPEM:     pubPEM,
		Label:            k.Label,
		CreatedAt:        k.CreatedAt.Time.UTC(),
		RevokedAt:        revokedAt,
		RevokedBy:        k.RevokedBy,
		RevocationReason: k.RevocationReason,
	}, nil
}

// RegisterUserKey registra una nueva clave pública Ed25519 para el usuario autenticado en la organización.
// Bloquea PATs kind=agent registrando auth.agent_action_forbidden en audit_logs.
func (s *Service) RegisterUserKey(ctx context.Context, orgCtx auth.OrgContext, in RegisterUserKeyInput) (UserKeySummary, error) {
	if orgCtx.Principal.Method == governance.AuthMethodPATAgent {
		s.auditAgentForbidden(ctx, orgCtx, "user_key", orgCtx.OrganizationID.String(), "register")
		return UserKeySummary{}, errAgentForbidden("los tokens de agente no tienen permitido registrar claves de autor")
	}

	label := strings.TrimSpace(in.Label)
	if label == "" || len([]rune(label)) > maxKeyLabelLength {
		return UserKeySummary{}, errValidation("la etiqueta de la clave debe tener entre 1 y 120 caracteres")
	}

	pub, keyID, err := ParsePublicKeyInput(in.PublicKey)
	if err != nil {
		return UserKeySummary{}, err
	}

	now := s.nowUTC()
	rowID := newUUIDv7()
	var created db.UserKey
	err = postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var insErr error
		created, insErr = q.RegisterUserKey(ctx, db.RegisterUserKeyParams{
			ID:             rowID,
			OrganizationID: orgCtx.OrganizationID,
			UserID:         orgCtx.Principal.UserID,
			KeyID:          keyID,
			PublicKey:      []byte(pub),
			Label:          label,
			CreatedAt:      pgtype.Timestamptz{Time: now, Valid: true},
		})
		if insErr != nil {
			if isUniqueViolation(insErr) {
				return errConflict("la clave pública ya está registrada en esta organización")
			}
			return insErr
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionKeyReg,
			ResourceType: "user_key",
			ResourceID:   keyID,
			Metadata: map[string]any{
				"key_id": keyID,
				"label":  label,
			},
		}); auditErr != nil {
			return auditErr
		}
		return nil
	})
	if err != nil {
		return UserKeySummary{}, err
	}

	return mapUserKeySummary(created)
}

// ListUserKeys devuelve las claves públicas Ed25519 del usuario autenticado o de toda la organización.
func (s *Service) ListUserKeys(ctx context.Context, orgCtx auth.OrgContext, filter ListUserKeysFilter) ([]UserKeySummary, error) {
	var rows []db.UserKey
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		var listErr error
		if filter.All {
			rows, listErr = q.ListUserKeysByOrg(ctx, orgCtx.OrganizationID)
		} else {
			rows, listErr = q.ListUserKeysByOrgAndUser(ctx, db.ListUserKeysByOrgAndUserParams{
				OrganizationID: orgCtx.OrganizationID,
				UserID:         orgCtx.Principal.UserID,
			})
		}
		return listErr
	})
	if err != nil {
		return nil, err
	}

	items := make([]UserKeySummary, 0, len(rows))
	for _, r := range rows {
		if filter.ActiveOnly && r.RevokedAt.Valid {
			continue
		}
		summary, mapErr := mapUserKeySummary(r)
		if mapErr != nil {
			return nil, mapErr
		}
		items = append(items, summary)
	}
	return items, nil
}

// RevokeUserKey marca una clave pública como revocada sin borrarla (preservando verificación histórica).
// Solo el titular o un owner (scope admin) puede revocar; pat_agent siempre es bloqueado y auditado.
func (s *Service) RevokeUserKey(ctx context.Context, orgCtx auth.OrgContext, keyID, reason string) (UserKeySummary, error) {
	keyID = strings.ToLower(strings.TrimSpace(keyID))
	if orgCtx.Principal.Method == governance.AuthMethodPATAgent {
		s.auditAgentForbidden(ctx, orgCtx, "user_key", keyID, "revoke")
		return UserKeySummary{}, errAgentForbidden("los tokens de agente no tienen permitido revocar claves de autor")
	}
	if !hex64Re.MatchString(keyID) {
		return UserKeySummary{}, errNotFound("clave no encontrada")
	}

	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > maxRevokeReasonLen {
		return UserKeySummary{}, errValidation("el motivo de revocación excede los 300 caracteres")
	}
	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}

	now := s.nowUTC()
	var updated db.UserKey
	err := postgres.WithTenantTx(ctx, s.pool, orgCtx.OrganizationID, func(ctx context.Context, q *db.Queries) error {
		existing, getErr := q.GetUserKeyByOrgAndKeyID(ctx, db.GetUserKeyByOrgAndKeyIDParams{
			OrganizationID: orgCtx.OrganizationID,
			KeyID:          keyID,
		})
		if getErr != nil {
			return postgres.MapError(getErr)
		}

		isOwnerOfKey := existing.UserID == orgCtx.Principal.UserID
		isOrgAdmin := hasScope(orgCtx, governance.ScopeAdmin)
		if !isOwnerOfKey && !isOrgAdmin {
			return errForbidden("no tiene permisos para revocar esta clave")
		}
		if existing.RevokedAt.Valid {
			return errConflict("la clave ya se encuentra revocada")
		}

		revokedBy := orgCtx.Principal.UserID
		revAt := now
		if existing.CreatedAt.Valid && revAt.Before(existing.CreatedAt.Time.UTC()) {
			revAt = existing.CreatedAt.Time.UTC()
		}

		var revErr error
		updated, revErr = q.RevokeUserKey(ctx, db.RevokeUserKeyParams{
			OrganizationID:   orgCtx.OrganizationID,
			KeyID:            keyID,
			RevokedAt:        pgtype.Timestamptz{Time: revAt, Valid: true},
			RevokedBy:        &revokedBy,
			RevocationReason: reasonPtr,
		})
		if revErr != nil {
			if errors.Is(postgres.MapError(revErr), postgres.ErrNotFound) {
				return errConflict("la clave ya se encuentra revocada")
			}
			return revErr
		}

		actorType, actorID, tokenID := auditActorFromOrgCtx(orgCtx)
		if _, auditErr := postgres.AppendAuditLog(ctx, q, orgCtx.OrganizationID, s.signer, now, postgres.AuditInput{
			ActorType:    actorType,
			ActorID:      actorID,
			TokenID:      tokenID,
			Action:       auditActionKeyRevoke,
			ResourceType: "user_key",
			ResourceID:   keyID,
			Metadata: map[string]any{
				"key_id":         keyID,
				"target_user_id": existing.UserID.String(),
			},
		}); auditErr != nil {
			return auditErr
		}
		return nil
	})
	if err != nil {
		return UserKeySummary{}, err
	}

	return mapUserKeySummary(updated)
}

// ListServerKeys devuelve las claves públicas globales del servidor (solo lectura).
func (s *Service) ListServerKeys(ctx context.Context) ([]ServerKeySummary, error) {
	rows, err := s.preTenant.ListServerKeys(ctx)
	if err != nil {
		return nil, err
	}

	items := make([]ServerKeySummary, 0, len(rows))
	for _, k := range rows {
		pubPEM, encErr := EncodePublicKeyPEM(ed25519.PublicKey(k.PublicKey))
		if encErr != nil {
			return nil, encErr
		}
		var revokedAt *time.Time
		if k.RevokedAt.Valid {
			t := k.RevokedAt.Time.UTC()
			revokedAt = &t
		}
		items = append(items, ServerKeySummary{
			KeyID:        k.KeyID,
			PublicKeyPEM: pubPEM,
			Label:        k.Label,
			CreatedAt:    k.CreatedAt.Time.UTC(),
			RevokedAt:    revokedAt,
			IsActive:     !k.RevokedAt.Valid,
		})
	}
	return items, nil
}
