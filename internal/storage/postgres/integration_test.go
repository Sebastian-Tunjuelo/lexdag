package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type dbTestEnv struct {
	appDSN       string
	migratorDSN  string
	superuserDSN string
}

func requireDBTestEnv(t *testing.T) dbTestEnv {
	t.Helper()
	env := dbTestEnv{
		appDSN:       strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN")),
		migratorDSN:  strings.TrimSpace(os.Getenv("LEXDAG_TEST_MIGRATOR_DSN")),
		superuserDSN: strings.TrimSpace(os.Getenv("LEXDAG_TEST_SUPERUSER_DSN")),
	}
	require := os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1"
	if env.appDSN == "" || env.migratorDSN == "" || env.superuserDSN == "" {
		if require {
			t.Fatalf("LEXDAG_REQUIRE_DB_TESTS=1 pero faltan DSNs de prueba (LEXDAG_TEST_APP_DSN, LEXDAG_TEST_MIGRATOR_DSN, LEXDAG_TEST_SUPERUSER_DSN)")
		}
		t.Skip("omitida prueba de integración PostgreSQL: defina LEXDAG_TEST_*_DSN para ejecutarla")
	}
	return env
}

func sha256Bytes(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

func TestRF1_PoolAndRoleSafety(t *testing.T) {
	env := requireDBTestEnv(t)
	ctx := context.Background()

	t.Run("RF-1: VerifyRoleSafety rechaza superusuario o BYPASSRLS y acepta lexdag_app", func(t *testing.T) {
		appPool, err := NewPool(ctx, PoolConfig{DSN: env.appDSN, SimpleProtocol: true})
		if err != nil {
			t.Fatalf("NewPool(lexdag_app, SimpleProtocol=true): %v", err)
		}
		defer appPool.Close()

		if err := VerifyRoleSafety(ctx, appPool); err != nil {
			t.Fatalf("VerifyRoleSafety debía aceptar lexdag_app: %v", err)
		}

		superPool, err := NewPool(ctx, PoolConfig{DSN: env.superuserDSN})
		if err != nil {
			t.Fatalf("NewPool(superuser): %v", err)
		}
		defer superPool.Close()

		if err := VerifyRoleSafety(ctx, superPool); !errors.Is(err, ErrUnsafeDBRole) {
			t.Fatalf("VerifyRoleSafety debía rechazar SUPERUSER con ErrUnsafeDBRole, obtuve: %v", err)
		}

		// Crear temporalmente un rol NO-superusuario con BYPASSRLS y verificar rechazo.
		bypassRole := "lexdag_tmp_bypass_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
		const bypassPass = "lexdag_tmp_bypass_pass"
		if _, err := superPool.Exec(ctx, fmt.Sprintf(`CREATE ROLE %s LOGIN NOSUPERUSER BYPASSRLS PASSWORD '%s'`, bypassRole, bypassPass)); err != nil {
			t.Fatalf("crear rol BYPASSRLS temporal: %v", err)
		}
		defer func() {
			_, _ = superPool.Exec(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS %s`, bypassRole))
		}()

		parsed, err := pgxpool.ParseConfig(env.superuserDSN)
		if err != nil {
			t.Fatalf("parse superuserDSN: %v", err)
		}
		parsed.ConnConfig.User = bypassRole
		parsed.ConnConfig.Password = bypassPass
		bypassPool, err := pgxpool.NewWithConfig(ctx, parsed)
		if err != nil {
			t.Fatalf("crear pool BYPASSRLS: %v", err)
		}
		defer bypassPool.Close()

		if err := VerifyRoleSafety(ctx, bypassPool); !errors.Is(err, ErrUnsafeDBRole) {
			t.Fatalf("VerifyRoleSafety debía rechazar BYPASSRLS con ErrUnsafeDBRole, obtuve: %v", err)
		}
	})
}

func TestRF2_MigrationsAndCoreSchema(t *testing.T) {
	env := requireDBTestEnv(t)
	ctx := context.Background()
	root := repoRootForDBTests(t)
	migDir := filepath.Join(root, "internal", "storage", "postgres", "migrations")

	runGoose := func(args ...string) {
		t.Helper()
		full := append([]string{"tool", "-modfile", "tools.mod", "goose", "-dir", migDir, "postgres", env.migratorDSN}, args...)
		cmd := exec.Command("go", full...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("goose %v falló: %v\n%s", args, err, string(out))
		}
	}

	t.Run("RF-2: Migraciones goose up/down/up crean las 8 tablas nucleo, soportan memberships multi-org, pseudonimizacion users y bloquean scopes prohibidos en PAT kind=agent", func(t *testing.T) {
		// 1. Ciclo completo up -> down-to 0 -> up.
		runGoose("up")
		runGoose("down-to", "0")
		runGoose("up")

		appPool, err := NewPool(ctx, PoolConfig{DSN: env.appDSN})
		if err != nil {
			t.Fatalf("NewPool(app): %v", err)
		}
		defer appPool.Close()

		migPool, err := NewPool(ctx, PoolConfig{DSN: env.migratorDSN})
		if err != nil {
			t.Fatalf("NewPool(migrator): %v", err)
		}
		defer migPool.Close()

		// 2. Verificar las exactamente 8 tablas núcleo (excluyendo goose_db_version).
		rows, err := migPool.Query(ctx, `
			SELECT table_name
			FROM information_schema.tables
			WHERE table_schema = 'public' AND table_type = 'BASE TABLE' AND table_name <> 'goose_db_version'
			ORDER BY table_name
		`)
		if err != nil {
			t.Fatalf("listar tablas: %v", err)
		}
		defer rows.Close()
		var gotTables []string
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatalf("scan table_name: %v", err)
			}
			gotTables = append(gotTables, name)
		}
		wantTables := []string{
			"audit_logs",
			"branches",
			"commit_documents",
			"commits",
			"invitations",
			"memberships",
			"organizations",
			"personal_access_tokens",
			"repositories",
			"server_keys",
			"sessions",
			"user_keys",
			"users",
		}
		if strings.Join(gotTables, ",") != strings.Join(wantTables, ",") {
			t.Fatalf("tablas núcleo distintas: obtuve=%v esperaba=%v", gotTables, wantTables)
		}

		store := NewPreTenantStore(appPool)
		orgA, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID:   uuid.New(),
			Slug: "org-rf2-a-" + uuid.NewString()[:8],
			Name: "Organización A",
		})
		if err != nil {
			t.Fatalf("CreateOrganization orgA: %v", err)
		}
		orgB, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID:   uuid.New(),
			Slug: "org-rf2-b-" + uuid.NewString()[:8],
			Name: "Organización B",
		})
		if err != nil {
			t.Fatalf("CreateOrganization orgB: %v", err)
		}

		email := "multi-" + uuid.NewString()[:8] + "@ejemplo.test"
		pwHash := "argon2id-hash-placeholder"
		user, err := store.CreateUser(ctx, db.CreateUserParams{
			ID:           uuid.New(),
			Email:        &email,
			DisplayName:  "Usuario Multi",
			PasswordHash: &pwHash,
			IsActive:     true,
		})
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}

		// 3. Mismo usuario con roles distintos en 2 organizaciones + sesión a nivel de usuario.
		if _, err := store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgA.ID, UserID: user.ID, Role: "approver"}); err != nil {
			t.Fatalf("UpsertMembership orgA: %v", err)
		}
		if _, err := store.UpsertMembership(ctx, db.UpsertMembershipParams{OrganizationID: orgB.ID, UserID: user.ID, Role: "viewer"}); err != nil {
			t.Fatalf("UpsertMembership orgB: %v", err)
		}
		memberships, err := store.ListMembershipsByUser(ctx, user.ID)
		if err != nil || len(memberships) != 2 {
			t.Fatalf("esperaba 2 membresías multi-org, obtuve len=%d err=%v", len(memberships), err)
		}

		sess, err := store.CreateSession(ctx, db.CreateSessionParams{
			ID:        uuid.New(),
			UserID:    user.ID,
			TokenHash: sha256Bytes("session-" + uuid.NewString()),
			ExpiresAt: pgtype.Timestamptz{Time: time.Now().UTC().Add(24 * time.Hour), Valid: true},
		})
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := store.GetSessionByTokenHash(ctx, sess.TokenHash); err != nil {
			t.Fatalf("GetSessionByTokenHash: %v", err)
		}

		// 4. CHECK anti-agent en personal_access_tokens (INSERT y UPDATE).
		validAgentPAT, err := store.CreatePAT(ctx, db.CreatePATParams{
			ID:             uuid.New(),
			OrganizationID: orgA.ID,
			UserID:         user.ID,
			Name:           "agente-lectura",
			Kind:           "agent",
			TokenPrefix:    "lxd_agt_",
			TokenHash:      sha256Bytes("pat-ok-" + uuid.NewString()),
			Scopes:         []string{"repo:read", "pr:draft"},
		})
		if err != nil {
			t.Fatalf("PAT agent válido rechazado: %v", err)
		}

		for _, forbiddenScope := range []string{"pr:review", "pr:merge", "admin"} {
			_, err := store.CreatePAT(ctx, db.CreatePATParams{
				ID:             uuid.New(),
				OrganizationID: orgA.ID,
				UserID:         user.ID,
				Name:           "agente-malo",
				Kind:           "agent",
				TokenPrefix:    "lxd_agt_",
				TokenHash:      sha256Bytes("pat-bad-" + forbiddenScope + uuid.NewString()),
				Scopes:         []string{"repo:read", forbiddenScope},
			})
			if err == nil {
				t.Fatalf("CHECK debía rechazar INSERT PAT kind=agent con scope %q", forbiddenScope)
			}
		}
		if _, err := appPool.Exec(ctx, `UPDATE personal_access_tokens SET scopes = ARRAY['pr:merge']::text[] WHERE id = $1`, validAgentPAT.ID); err == nil {
			t.Fatalf("CHECK debía rechazar UPDATE PAT kind=agent añadiendo pr:merge")
		}

		// 5. Invitaciones: no duplicar pendientes y no aceptar+revocar simultáneamente.
		invEmail := "inv-" + uuid.NewString()[:8] + "@ejemplo.test"
		exp := time.Now().UTC().Add(48 * time.Hour)
		var inv1 db.Invitation
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			var createErr error
			inv1, createErr = q.CreateInvitation(ctx, db.CreateInvitationParams{
				ID:             uuid.New(),
				OrganizationID: orgA.ID,
				Email:          invEmail,
				Role:           "editor",
				TokenHash:      sha256Bytes("inv1-" + uuid.NewString()),
				InvitedBy:      user.ID,
				ExpiresAt:      pgtype.Timestamptz{Time: exp, Valid: true},
			})
			return createErr
		}); err != nil {
			t.Fatalf("CreateInvitation RF-2 falló: %v", err)
		}
		// Duplicado pendiente debe fallar por índice único parcial (en TX aislada).
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, dupErr := q.CreateInvitation(ctx, db.CreateInvitationParams{
				ID:             uuid.New(),
				OrganizationID: orgA.ID,
				Email:          invEmail,
				Role:           "editor",
				TokenHash:      sha256Bytes("inv2-" + uuid.NewString()),
				InvitedBy:      user.ID,
				ExpiresAt:      pgtype.Timestamptz{Time: exp, Valid: true},
			})
			return dupErr
		}); err == nil {
			t.Fatalf("índice único parcial debía impedir invitación pendiente duplicada")
		}
		// No puede estar aceptada y revocada simultáneamente.
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			now := time.Now().UTC()
			if _, err := q.AcceptInvitation(ctx, db.AcceptInvitationParams{
				OrganizationID: orgA.ID,
				TokenHash:      inv1.TokenHash,
				AcceptedAt:     pgtype.Timestamptz{Time: now, Valid: true},
				AcceptedBy:     &user.ID,
			}); err != nil {
				return err
			}
			if _, err := q.RevokeInvitation(ctx, db.RevokeInvitationParams{
				OrganizationID: orgA.ID,
				ID:             inv1.ID,
				RevokedAt:      pgtype.Timestamptz{Time: now, Valid: true},
			}); !errors.Is(MapError(err), ErrNotFound) {
				t.Fatalf("RevokeInvitation sobre invitación aceptada debía retornar ErrNotFound, obtuve %v", err)
			}
			return nil
		}); err != nil {
			t.Fatalf("flujo invitations RF-2 falló: %v", err)
		}

		// 6. Pseudonimización Ley 1581 en users.
		badUserID := uuid.New()
		if _, err := appPool.Exec(ctx, `INSERT INTO users (id, email, display_name, is_active, pseudonymized_at) VALUES ($1, 'bad@test.local', 'Bad', false, now())`, badUserID); err == nil {
			t.Fatalf("CHECK debía exigir email IS NULL al pseudonimizar usuario")
		}
		pseudo, err := store.PseudonymizeUser(ctx, user.ID, "Usuario anonimizado", time.Now().UTC())
		if err != nil {
			t.Fatalf("PseudonymizeUser: %v", err)
		}
		if pseudo.ID != user.ID || pseudo.Email != nil || pseudo.PasswordHash != nil || pseudo.IsActive || !pseudo.PseudonymizedAt.Valid {
			t.Fatalf("estado inválido tras pseudonimización: %+v", pseudo)
		}
	})
}

func TestRF3_ForceRLSAndAntiIDOR(t *testing.T) {
	env := requireDBTestEnv(t)
	ctx := context.Background()

	t.Run("RF-3: FORCE RLS falla cerrado sin app.org_id, aisla invitations y audit_logs entre tenants devolviendo ErrNotFound (404) y no contamina el pool con SimpleProtocol", func(t *testing.T) {
		for _, simple := range []bool{false, true} {
			modeName := "extended"
			if simple {
				modeName = "simple_protocol"
			}
			t.Run(modeName, func(t *testing.T) {
				// MaxConns=1 garantiza reutilización exacta de la misma conexión del pool.
				appPool, err := NewPool(ctx, PoolConfig{
					DSN:            env.appDSN,
					MaxConns:       1,
					SimpleProtocol: simple,
				})
				if err != nil {
					t.Fatalf("NewPool: %v", err)
				}
				defer appPool.Close()

				store := NewPreTenantStore(appPool)
				orgA, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
					ID:   uuid.New(),
					Slug: "org-rls-a-" + uuid.NewString()[:8],
					Name: "Tenant A",
				})
				if err != nil {
					t.Fatalf("CreateOrganization A: %v", err)
				}
				orgB, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
					ID:   uuid.New(),
					Slug: "org-rls-b-" + uuid.NewString()[:8],
					Name: "Tenant B",
				})
				if err != nil {
					t.Fatalf("CreateOrganization B: %v", err)
				}

				email := "rls-" + uuid.NewString()[:8] + "@ejemplo.test"
				inviter, err := store.CreateUser(ctx, db.CreateUserParams{
					ID:          uuid.New(),
					Email:       &email,
					DisplayName: "Inviter",
					IsActive:    true,
				})
				if err != nil {
					t.Fatalf("CreateUser: %v", err)
				}

				kp, err := dag.GenerateKeyPair(nil)
				if err != nil {
					t.Fatalf("GenerateKeyPair: %v", err)
				}
				if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "test-rls", time.Now().UTC()); err != nil {
					t.Fatalf("RegisterServerKey: %v", err)
				}

				// Crear invitación y entrada audit_logs en orgA.
				var invAID uuid.UUID
				invATokenHash := sha256Bytes("rls-inv-" + uuid.NewString())
				if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
					inv, err := q.CreateInvitation(ctx, db.CreateInvitationParams{
						ID:             uuid.New(),
						OrganizationID: orgA.ID,
						Email:          "guest-" + uuid.NewString()[:8] + "@ejemplo.test",
						Role:           "editor",
						TokenHash:      invATokenHash,
						InvitedBy:      inviter.ID,
						ExpiresAt:      pgtype.Timestamptz{Time: time.Now().UTC().Add(24 * time.Hour), Valid: true},
					})
					if err != nil {
						return err
					}
					invAID = inv.ID
					_, err = AppendAuditLog(ctx, q, orgA.ID, kp.PrivateKey, time.Now().UTC(), AuditInput{
						ActorType:    "user",
						ActorID:      &inviter.ID,
						Action:       "invitation.create",
						ResourceType: "invitation",
						ResourceID:   inv.ID.String(),
						Metadata:     map[string]any{"role": "editor"},
					})
					return err
				}); err != nil {
					t.Fatalf("setup orgA: %v", err)
				}

				// 1. Tras Commit, la misma conexión reutilizada NO conserva app.org_id.
				var settingAfterCommit string
				if err := appPool.QueryRow(ctx, `SELECT COALESCE(current_setting('app.org_id', true), '')`).Scan(&settingAfterCommit); err != nil {
					t.Fatalf("leer current_setting tras commit: %v", err)
				}
				if settingAfterCommit != "" {
					t.Fatalf("fuga de contexto app.org_id tras commit: %q", settingAfterCommit)
				}

				// 2. Sin contexto app.org_id -> 0 filas y escritura rechazada (fail-closed).
				var countNoCtx int
				if err := appPool.QueryRow(ctx, `SELECT count(*) FROM invitations`).Scan(&countNoCtx); err != nil {
					t.Fatalf("count invitations sin contexto: %v", err)
				}
				if countNoCtx != 0 {
					t.Fatalf("esperaba 0 filas en invitations sin app.org_id, obtuve %d", countNoCtx)
				}
				if err := appPool.QueryRow(ctx, `SELECT count(*) FROM audit_logs`).Scan(&countNoCtx); err != nil {
					t.Fatalf("count audit_logs sin contexto: %v", err)
				}
				if countNoCtx != 0 {
					t.Fatalf("esperaba 0 filas en audit_logs sin app.org_id, obtuve %d", countNoCtx)
				}
				if _, err := appPool.Exec(ctx, `INSERT INTO invitations (id, organization_id, email, role, token_hash, invited_by, expires_at) VALUES ($1,$2,'x@ejemplo.test','viewer',$3,$4,now()+interval '1 day')`,
					uuid.New(), orgA.ID, sha256Bytes("failclosed-"+uuid.NewString()), inviter.ID); err == nil {
					t.Fatalf("INSERT en invitations sin app.org_id debía fallar por RLS")
				}

				// 2b. Verificar cadena audit_logs de orgA bajo el modo de protocolo actual (extended / simple_protocol).
				if err := VerifyOrgAuditChain(ctx, appPool, orgA.ID); err != nil {
					t.Fatalf("VerifyOrgAuditChain(orgA) en modo %s falló: %v", modeName, err)
				}

				// 3. Desde orgB, leer/aceptar/revocar recursos de orgA retorna ErrNotFound (404 anti-IDOR).
				if err := WithTenantTx(ctx, appPool, orgB.ID, func(ctx context.Context, q *db.Queries) error {
					if _, err := q.GetInvitationByID(ctx, db.GetInvitationByIDParams{OrganizationID: orgA.ID, ID: invAID}); !errors.Is(MapError(err), ErrNotFound) {
						t.Fatalf("GetInvitationByID cross-tenant debía retornar ErrNotFound, obtuve %v", err)
					}
					if _, err := q.AcceptInvitation(ctx, db.AcceptInvitationParams{
						OrganizationID: orgA.ID,
						TokenHash:      invATokenHash,
						AcceptedAt:     pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
						AcceptedBy:     &inviter.ID,
					}); !errors.Is(MapError(err), ErrNotFound) {
						t.Fatalf("AcceptInvitation cross-tenant debía retornar ErrNotFound, obtuve %v", err)
					}
					if _, err := q.RevokeInvitation(ctx, db.RevokeInvitationParams{
						OrganizationID: orgA.ID,
						ID:             invAID,
						RevokedAt:      pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true},
					}); !errors.Is(MapError(err), ErrNotFound) {
						t.Fatalf("RevokeInvitation cross-tenant debía retornar ErrNotFound, obtuve %v", err)
					}
					logs, err := q.ListAuditLogsByOrg(ctx, orgA.ID)
					if err != nil {
						return err
					}
					if len(logs) != 0 {
						t.Fatalf("ListAuditLogsByOrg cross-tenant debía retornar 0 filas, obtuve %d", len(logs))
					}
					return nil
				}); err != nil {
					t.Fatalf("transacción orgB falló inesperadamente: %v", err)
				}

				// 3b. WITH CHECK debe bloquear INSERT con organization_id = orgA desde orgB (TX aislada).
				if err := WithTenantTx(ctx, appPool, orgB.ID, func(ctx context.Context, q *db.Queries) error {
					_, insErr := q.CreateInvitation(ctx, db.CreateInvitationParams{
						ID:             uuid.New(),
						OrganizationID: orgA.ID,
						Email:          "cross@ejemplo.test",
						Role:           "viewer",
						TokenHash:      sha256Bytes("cross-" + uuid.NewString()),
						InvitedBy:      inviter.ID,
						ExpiresAt:      pgtype.Timestamptz{Time: time.Now().UTC().Add(24 * time.Hour), Valid: true},
					})
					return insErr
				}); err == nil {
					t.Fatalf("WITH CHECK debía bloquear INSERT cross-tenant hacia orgA desde orgB")
				}

				// 4. Forzar Rollback y confirmar ausencia de fuga de contexto.
				sentinel := errors.New("rollback intencional")
				err = WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
					return sentinel
				})
				if !errors.Is(err, sentinel) {
					t.Fatalf("esperaba sentinel error, obtuve %v", err)
				}
				var settingAfterRollback string
				if err := appPool.QueryRow(ctx, `SELECT COALESCE(current_setting('app.org_id', true), '')`).Scan(&settingAfterRollback); err != nil {
					t.Fatalf("leer current_setting tras rollback: %v", err)
				}
				if settingAfterRollback != "" {
					t.Fatalf("fuga de contexto app.org_id tras rollback: %q", settingAfterRollback)
				}

				// 5. UUID nulo en WithTenantTx falla cerrado.
				if err := WithTenantTx(ctx, appPool, uuid.Nil, func(ctx context.Context, q *db.Queries) error { return nil }); !errors.Is(err, ErrInvalidOrgID) {
					t.Fatalf("WithTenantTx(uuid.Nil) debía retornar ErrInvalidOrgID, obtuve %v", err)
				}
			})
		}
	})
}

func TestRF4_AuditLogsImmutabilityConcurrencyAndKeyRotation(t *testing.T) {
	env := requireDBTestEnv(t)
	ctx := context.Background()

	t.Run("RF-4: audit_logs rechaza UPDATE/DELETE por REVOKE y trigger, serializa escrituras concurrentes por org con pg_advisory_xact_lock y verifica firmas Ed25519 tras rotacion de server_keys", func(t *testing.T) {
		appPool, err := NewPool(ctx, PoolConfig{DSN: env.appDSN, MaxConns: 15})
		if err != nil {
			t.Fatalf("NewPool(app): %v", err)
		}
		defer appPool.Close()

		migPool, err := NewPool(ctx, PoolConfig{DSN: env.migratorDSN})
		if err != nil {
			t.Fatalf("NewPool(migrator): %v", err)
		}
		defer migPool.Close()

		superPool, err := NewPool(ctx, PoolConfig{DSN: env.superuserDSN})
		if err != nil {
			t.Fatalf("NewPool(super): %v", err)
		}
		defer superPool.Close()

		store := NewPreTenantStore(appPool)
		orgA, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID:   uuid.New(),
			Slug: "org-aud-a-" + uuid.NewString()[:8],
			Name: "Audit A",
		})
		if err != nil {
			t.Fatalf("CreateOrganization A: %v", err)
		}
		orgB, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID:   uuid.New(),
			Slug: "org-aud-b-" + uuid.NewString()[:8],
			Name: "Audit B",
		})
		if err != nil {
			t.Fatalf("CreateOrganization B: %v", err)
		}

		kp1, err := dag.GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair kp1: %v", err)
		}
		kp2, err := dag.GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair kp2: %v", err)
		}

		t0 := time.Now().UTC().Truncate(time.Microsecond)
		if _, err := store.RegisterServerKey(ctx, kp1.KeyID, kp1.PublicKey, "key-1", t0); err != nil {
			t.Fatalf("RegisterServerKey kp1: %v", err)
		}

		// 1. Concurrencia real: 20 goroutines en orgA + 10 en orgB simultáneamente.
		const nA = 20
		const nB = 10
		errCh := make(chan error, nA+nB)
		var wg sync.WaitGroup

		for i := range nA {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
					_, appendErr := AppendAuditLog(ctx, q, orgA.ID, kp1.PrivateKey, t0.Add(time.Duration(idx)*time.Millisecond), AuditInput{
						ActorType:    "system",
						Action:       "concurrent.write",
						ResourceType: "test",
						ResourceID:   fmt.Sprintf("a-%d", idx),
						Metadata:     map[string]any{"idx": idx, "ratio": 1.50},
					})
					return appendErr
				})
				errCh <- err
			}(i)
		}
		for i := range nB {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				err := WithTenantTx(ctx, appPool, orgB.ID, func(ctx context.Context, q *db.Queries) error {
					_, appendErr := AppendAuditLog(ctx, q, orgB.ID, kp1.PrivateKey, t0.Add(time.Duration(idx)*time.Millisecond), AuditInput{
						ActorType:    "system",
						Action:       "concurrent.write",
						ResourceType: "test",
						ResourceID:   fmt.Sprintf("b-%d", idx),
						Metadata:     map[string]any{"idx": idx, "zero": json.Number("-0.0")},
					})
					return appendErr
				})
				errCh <- err
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			if err != nil {
				t.Fatalf("escritura concurrente en audit_logs falló: %v", err)
			}
		}

		if err := VerifyOrgAuditChain(ctx, appPool, orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgA) tras concurrencia falló: %v", err)
		}
		if err := VerifyOrgAuditChain(ctx, appPool, orgB.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgB) tras concurrencia falló: %v", err)
		}

		// 2. Rotación de claves del servidor: revocar kp1 y emitir nueva entrada con kp2.
		revokedAt := t0.Add(1 * time.Second)
		if _, err := store.RevokeServerKey(ctx, kp1.KeyID, revokedAt); err != nil {
			t.Fatalf("RevokeServerKey kp1: %v", err)
		}
		if _, err := store.RegisterServerKey(ctx, kp2.KeyID, kp2.PublicKey, "key-2", revokedAt); err != nil {
			t.Fatalf("RegisterServerKey kp2: %v", err)
		}
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, appendErr := AppendAuditLog(ctx, q, orgA.ID, kp2.PrivateKey, revokedAt.Add(time.Second), AuditInput{
				ActorType:    "system",
				Action:       "key.rotated",
				ResourceType: "server_key",
				ResourceID:   kp2.KeyID,
				Metadata:     map[string]any{"prev_key": kp1.KeyID},
			})
			return appendErr
		}); err != nil {
			t.Fatalf("AppendAuditLog con kp2 falló: %v", err)
		}
		if err := VerifyOrgAuditChain(ctx, appPool, orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgA) tras rotación falló: %v", err)
		}

		// 3. Inmutabilidad: UPDATE, DELETE y TRUNCATE fallan con lexdag_app Y con lexdag_migrator.
		mutStmts := []string{
			`UPDATE audit_logs SET action = 'tampered' WHERE organization_id = $1`,
			`DELETE FROM audit_logs WHERE organization_id = $1`,
		}
		for _, stmt := range mutStmts {
			if _, err := appPool.Exec(ctx, stmt, orgA.ID); err == nil {
				t.Fatalf("lexdag_app debía tener bloqueado: %s", stmt)
			}
			if _, err := migPool.Exec(ctx, stmt, orgA.ID); err == nil {
				t.Fatalf("lexdag_migrator debía tener bloqueado por trigger: %s", stmt)
			}
		}
		if _, err := appPool.Exec(ctx, `TRUNCATE TABLE audit_logs`); err == nil {
			t.Fatalf("lexdag_app debía tener bloqueado TRUNCATE audit_logs")
		}
		if _, err := migPool.Exec(ctx, `TRUNCATE TABLE audit_logs`); err == nil {
			t.Fatalf("lexdag_migrator debía tener bloqueado TRUNCATE audit_logs")
		}

		// 4. Detección criptográfica de manipulación (incluso si se desactiva el trigger como superusuario).
		if _, err := superPool.Exec(ctx, `ALTER TABLE audit_logs DISABLE TRIGGER ALL`); err != nil {
			t.Fatalf("disable triggers como superuser: %v", err)
		}
		// Usar defer (LIFO antes de superPool.Close) y restaurar la fila antes de rehabilitar los triggers.
		defer func() {
			if _, restoreErr := superPool.Exec(ctx, `UPDATE audit_logs SET action = 'concurrent.write' WHERE organization_id = $1 AND seq = 1`, orgA.ID); restoreErr != nil {
				t.Errorf("restaurar action en audit_logs: %v", restoreErr)
			}
			if _, enableErr := superPool.Exec(ctx, `ALTER TABLE audit_logs ENABLE TRIGGER ALL`); enableErr != nil {
				t.Errorf("rehabilitar triggers en audit_logs: %v", enableErr)
			}
		}()
		if _, err := superPool.Exec(ctx, `UPDATE audit_logs SET action = 'tampered.action' WHERE organization_id = $1 AND seq = 1`, orgA.ID); err != nil {
			t.Fatalf("alteración simulada como superuser: %v", err)
		}
		err = VerifyOrgAuditChain(ctx, appPool, orgA.ID)
		var de *dag.DomainError
		if !errors.As(err, &de) || de.Code != dag.ErrCodeInvalidSignature {
			t.Fatalf("VerifyOrgAuditChain debía detectar manipulación con %s, obtuve: %v", dag.ErrCodeInvalidSignature, err)
		}
	})
}

func TestRF1_ReposSchemaRLSAndImmutability(t *testing.T) {
	env := requireDBTestEnv(t)
	ctx := context.Background()

	appPool, err := NewPool(ctx, PoolConfig{DSN: env.appDSN, SimpleProtocol: true})
	if err != nil {
		t.Fatalf("NewPool(app): %v", err)
	}
	defer appPool.Close()

	migPool, err := NewPool(ctx, PoolConfig{DSN: env.migratorDSN})
	if err != nil {
		t.Fatalf("NewPool(migrator): %v", err)
	}
	defer migPool.Close()

	t.Run("RF-1: FORCE RLS falla cerrado sin app.org_id, commits/commit_documents son append-only y user_keys prohíbe DELETE", func(t *testing.T) {
		for _, tbl := range []string{"user_keys", "repositories", "commits", "commit_documents", "branches"} {
			var count int
			if err := appPool.QueryRow(ctx, `SELECT count(*) FROM `+tbl).Scan(&count); err != nil {
				t.Fatalf("SELECT sin contexto en %s falló: %v", tbl, err)
			}
			if count != 0 {
				t.Fatalf("FORCE RLS en %s debía devolver 0 filas sin app.org_id, obtuve %d", tbl, count)
			}
		}

		// Permisos append-only y no-DELETE en lexdag_app.
		for _, stmt := range []string{
			`UPDATE commits SET message = 'x'`,
			`DELETE FROM commits`,
			`UPDATE commit_documents SET title = 'x'`,
			`DELETE FROM commit_documents`,
			`DELETE FROM user_keys`,
		} {
			if _, err := appPool.Exec(ctx, stmt); err == nil {
				t.Fatalf("lexdag_app debía tener prohibido: %s", stmt)
			}
		}

		// Verificar FORCE RLS en pg_class para las 5 tablas nuevas.
		rows, err := migPool.Query(ctx, `
			SELECT relname, relrowsecurity, relforcerowsecurity
			FROM pg_class
			WHERE relname = ANY($1::text[])
			ORDER BY relname
		`, []string{"branches", "commit_documents", "commits", "repositories", "user_keys"})
		if err != nil {
			t.Fatalf("consultar pg_class: %v", err)
		}
		defer rows.Close()
		checked := 0
		for rows.Next() {
			var name string
			var enabled, forced bool
			if err := rows.Scan(&name, &enabled, &forced); err != nil {
				t.Fatalf("scan pg_class: %v", err)
			}
			if !enabled || !forced {
				t.Fatalf("tabla %s sin ENABLE+FORCE RLS (enabled=%v forced=%v)", name, enabled, forced)
			}
			checked++
		}
		if checked != 5 {
			t.Fatalf("esperaba verificar 5 tablas en pg_class, obtuve %d", checked)
		}

		// Verificar restricciones CHECK críticas: main siempre protegida y exclusividad user_key_id/server_key_id.
		var mainCheckCount int
		if err := migPool.QueryRow(ctx, `
			SELECT count(*)
			FROM pg_constraint
			WHERE conrelid = 'branches'::regclass
			  AND contype = 'c'
			  AND pg_get_constraintdef(oid) LIKE '%main%'
			  AND pg_get_constraintdef(oid) LIKE '%is_protected%'
		`).Scan(&mainCheckCount); err != nil {
			t.Fatalf("consultar pg_constraint branches: %v", err)
		}
		if mainCheckCount == 0 {
			t.Fatal("falta restricción CHECK que impida desproteger la rama main")
		}

		var signerCheckCount int
		if err := migPool.QueryRow(ctx, `
			SELECT count(*)
			FROM pg_constraint
			WHERE conrelid = 'commits'::regclass
			  AND contype = 'c'
			  AND pg_get_constraintdef(oid) LIKE '%user_key_id%'
			  AND pg_get_constraintdef(oid) LIKE '%server_key_id%'
		`).Scan(&signerCheckCount); err != nil {
			t.Fatalf("consultar pg_constraint commits: %v", err)
		}
		if signerCheckCount == 0 {
			t.Fatal("falta restricción CHECK de exclusividad entre user_key_id y server_key_id en commits")
		}
	})
}
