package postgres

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const auditLockNamespace = "lexdag-audit-lock-v1"

// AuditInput contiene los datos de negocio (sin PII ni secretos) para registrar una entrada en audit_logs.
type AuditInput struct {
	ActorType    string
	ActorID      *uuid.UUID
	TokenID      *uuid.UUID
	Action       string
	ResourceType string
	ResourceID   string
	Metadata     map[string]any // sin PII ni secretos
}

// AuditLockKey deriva la llave de 64 bits con namespace fijo para pg_advisory_xact_lock por organización.
func AuditLockKey(orgID uuid.UUID) int64 {
	h := sha256.New()
	_, _ = h.Write([]byte(auditLockNamespace))
	_, _ = h.Write(orgID[:])
	sum := h.Sum(nil)
	return int64(binary.BigEndian.Uint64(sum[:8])) // #nosec G115 -- reinterpretación intencionada de hash de 64 bits para pg_advisory_xact_lock
}

// AppendAuditLog serializa por organization_id con pg_advisory_xact_lock, calcula el encadenamiento
// prev_hash/entry_hash, firma con Ed25519 (lexdag-audit-sig-v1) e inserta en audit_logs.
func AppendAuditLog(ctx context.Context, q *db.Queries, orgID uuid.UUID, signer ed25519.PrivateKey, now time.Time, in AuditInput) (dag.SignedAuditEntry, error) {
	if q == nil {
		return dag.SignedAuditEntry{}, errors.New("postgres: queries nulo en AppendAuditLog")
	}
	if orgID == uuid.Nil {
		return dag.SignedAuditEntry{}, ErrInvalidOrgID
	}

	if err := q.AcquireAuditLock(ctx, AuditLockKey(orgID)); err != nil {
		return dag.SignedAuditEntry{}, fmt.Errorf("postgres: error al adquirir advisory lock de auditoría: %w", err)
	}

	var seq int64 = 1
	prevHash := ""
	head, err := q.GetLatestAuditHead(ctx, orgID)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			return dag.SignedAuditEntry{}, fmt.Errorf("postgres: error al leer cabeza de audit_logs: %w", err)
		}
	} else {
		seq = head.Seq + 1
		prevHash = head.EntryHash
	}

	var metaRaw []byte
	if len(in.Metadata) == 0 {
		metaRaw = []byte("{}")
	} else {
		metaRaw, err = json.Marshal(in.Metadata)
		if err != nil {
			return dag.SignedAuditEntry{}, fmt.Errorf("postgres: error al serializar metadata de auditoría: %w", err)
		}
	}
	canonMeta, err := dag.CanonicalizeAuditMetadata(metaRaw)
	if err != nil {
		return dag.SignedAuditEntry{}, err
	}

	entryID, err := uuid.NewV7()
	if err != nil {
		entryID = uuid.New()
	}

	actorIDStr := ""
	if in.ActorID != nil {
		actorIDStr = in.ActorID.String()
	}
	tokenIDStr := ""
	if in.TokenID != nil {
		tokenIDStr = in.TokenID.String()
	}

	ts := now.UTC().Truncate(time.Microsecond)
	payload := dag.AuditPayload{
		Version:      dag.AuditVersionV1,
		ID:           entryID.String(),
		OrgID:        orgID.String(),
		Seq:          seq,
		ActorType:    in.ActorType,
		ActorID:      actorIDStr,
		TokenID:      tokenIDStr,
		Action:       in.Action,
		ResourceType: in.ResourceType,
		ResourceID:   in.ResourceID,
		MetadataJSON: canonMeta,
		CreatedAt:    ts,
		PrevHash:     prevHash,
	}

	signed, err := dag.SignAuditEntry(payload, signer)
	if err != nil {
		return dag.SignedAuditEntry{}, err
	}

	if _, err := q.InsertAuditLog(ctx, db.InsertAuditLogParams{
		ID:             entryID,
		OrganizationID: orgID,
		Seq:            signed.Payload.Seq,
		Version:        int16(signed.Payload.Version), // #nosec G115 -- AuditVersionV1 = 1
		ActorType:      signed.Payload.ActorType,
		ActorID:        in.ActorID,
		TokenID:        in.TokenID,
		Action:         signed.Payload.Action,
		ResourceType:   signed.Payload.ResourceType,
		ResourceID:     signed.Payload.ResourceID,
		Metadata:       string(signed.Payload.MetadataJSON),
		CreatedAt:      pgtype.Timestamptz{Time: signed.Payload.CreatedAt, Valid: true},
		PrevHash:       signed.Payload.PrevHash,
		EntryHash:      signed.EntryHash,
		ServerKeyID:    signed.ServerKeyID,
		SignatureHex:   signed.SignatureHex,
	}); err != nil {
		return dag.SignedAuditEntry{}, fmt.Errorf("postgres: error al insertar en audit_logs: %w", err)
	}

	return signed, nil
}

// VerifyOrgAuditChain verifica la cadena completa de audit_logs de orgID contra server_keys
// aplicando validación histórica anti-backdating (created_at < revoked_at).
func VerifyOrgAuditChain(ctx context.Context, pool *pgxpool.Pool, orgID uuid.UUID) error {
	if orgID == uuid.Nil {
		return ErrInvalidOrgID
	}

	store := NewPreTenantStore(pool)
	dbKeys, err := store.ListServerKeys(ctx)
	if err != nil {
		return fmt.Errorf("postgres: error al cargar server_keys: %w", err)
	}

	keysByID := make(map[string]dag.KeyRecord, len(dbKeys))
	for _, k := range dbKeys {
		if len(k.PublicKey) != ed25519.PublicKeySize {
			return &dag.DomainError{
				Code:    dag.ErrCodeInvalidSignature,
				Message: fmt.Sprintf("clave pública inválida para key_id=%s", k.KeyID),
			}
		}
		var revokedAt *time.Time
		if k.RevokedAt.Valid {
			t := k.RevokedAt.Time.UTC().Truncate(time.Microsecond)
			revokedAt = &t
		}
		keysByID[k.KeyID] = dag.KeyRecord{
			KeyID:     k.KeyID,
			PublicKey: ed25519.PublicKey(k.PublicKey),
			RevokedAt: revokedAt,
		}
	}

	var rows []db.AuditLog
	if err := WithTenantTx(ctx, pool, orgID, func(ctx context.Context, q *db.Queries) error {
		var listErr error
		rows, listErr = q.ListAuditLogsByOrg(ctx, orgID)
		return listErr
	}); err != nil {
		return err
	}

	entries := make([]dag.SignedAuditEntry, 0, len(rows))
	for _, r := range rows {
		if r.Version <= 0 {
			return &dag.DomainError{
				Code:    dag.ErrCodeInvalidSignature,
				Message: fmt.Sprintf("versión de auditoría inválida %d en seq=%d", r.Version, r.Seq),
			}
		}
		actorID := ""
		if r.ActorID != nil {
			actorID = r.ActorID.String()
		}
		tokenID := ""
		if r.TokenID != nil {
			tokenID = r.TokenID.String()
		}
		entries = append(entries, dag.SignedAuditEntry{
			Payload: dag.AuditPayload{
				Version:      uint16(r.Version), // #nosec G115 -- validado r.Version > 0
				ID:           r.ID.String(),
				OrgID:        r.OrganizationID.String(),
				Seq:          r.Seq,
				ActorType:    r.ActorType,
				ActorID:      actorID,
				TokenID:      tokenID,
				Action:       r.Action,
				ResourceType: r.ResourceType,
				ResourceID:   r.ResourceID,
				MetadataJSON: r.Metadata,
				CreatedAt:    r.CreatedAt.Time.UTC().Truncate(time.Microsecond),
				PrevHash:     r.PrevHash,
			},
			EntryHash:    r.EntryHash,
			ServerKeyID:  r.ServerKeyID,
			SignatureHex: r.SignatureHex,
		})
	}

	return dag.VerifyAuditChain(entries, keysByID)
}
