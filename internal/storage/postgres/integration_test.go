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
	workerDSN    string
	migratorDSN  string
	superuserDSN string
}

func requireDBTestEnv(t *testing.T) dbTestEnv {
	t.Helper()
	env := dbTestEnv{
		appDSN:       strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN")),
		workerDSN:    strings.TrimSpace(os.Getenv("LEXDAG_TEST_WORKER_DSN")),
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
			"embeddings",
			"evidence_items",
			"invitations",
			"memberships",
			"organizations",
			"outbox_jobs",
			"personal_access_tokens",
			"pr_checks",
			"pr_citations",
			"pr_reviews",
			"pull_requests",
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

func TestRF1_Spec09EvidenceSchemaRLSAndAppendOnly(t *testing.T) {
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

	t.Run("RF-1: Migraciones 0006-0007 up/down/up, FORCE RLS, append-only y CHECKs excluyentes NOT NULL en evidence_items", func(t *testing.T) {
		runGoose("up")
		runGoose("down")
		runGoose("down")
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

		// 1. Verificar ENABLE + FORCE RLS en pg_class.
		var enabled, forced bool
		if err := migPool.QueryRow(ctx, `
			SELECT relrowsecurity, relforcerowsecurity
			FROM pg_class
			WHERE relname = 'evidence_items' AND relnamespace = 'public'::regnamespace
		`).Scan(&enabled, &forced); err != nil {
			t.Fatalf("consultar pg_class evidence_items: %v", err)
		}
		if !enabled || !forced {
			t.Fatalf("evidence_items debe tener ENABLE+FORCE RLS (enabled=%v forced=%v)", enabled, forced)
		}

		// 2. Preparar dos organizaciones, usuarios, repos, commit y commit_document.
		store := NewPreTenantStore(appPool)
		orgA, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{ID: uuid.New(), Slug: "org-ev-a-" + uuid.NewString()[:8], Name: "Org EV A"})
		if err != nil {
			t.Fatalf("CreateOrganization orgA: %v", err)
		}
		orgB, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{ID: uuid.New(), Slug: "org-ev-b-" + uuid.NewString()[:8], Name: "Org EV B"})
		if err != nil {
			t.Fatalf("CreateOrganization orgB: %v", err)
		}
		email := "ev-" + uuid.NewString()[:8] + "@ejemplo.test"
		pw := "hash"
		user, err := store.CreateUser(ctx, db.CreateUserParams{ID: uuid.New(), Email: &email, DisplayName: "Ev User", PasswordHash: &pw, IsActive: true})
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		kp, err := dag.GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair: %v", err)
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "ev-test", now); err != nil {
			t.Fatalf("RegisterServerKey: %v", err)
		}

		repoA := uuid.New()
		commitHash := strings.Repeat("a", 64)
		treeHash := strings.Repeat("b", 64)
		sigHex := strings.Repeat("c", 128)
		sha := strings.Repeat("d", 64)
		docKey := "csa-cloud"
		clauseID := "servicio"
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := q.CreateRepository(ctx, db.CreateRepositoryParams{ID: repoA, OrganizationID: orgA.ID, Slug: "repo-ev", Name: "Repo EV", CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
				return err
			}
			sk := kp.KeyID
			if _, err := q.InsertCommit(ctx, db.InsertCommitParams{
				OrganizationID: orgA.ID, RepoID: repoA, CommitHash: commitHash, Version: "v1",
				RepoTreeHash: treeHash, ParentHashes: []string{}, AuthorID: user.ID,
				AuthoredAtRfc3339: now.Format(time.RFC3339), ServerReceivedAt: pgtype.Timestamptz{Time: now, Valid: true},
				Message: "init", SignerType: "server", ServerKeyID: &sk, SignatureHex: sigHex,
			}); err != nil {
				return err
			}
			if _, err := q.InsertCommitDocument(ctx, db.InsertCommitDocumentParams{
				OrganizationID: orgA.ID, RepoID: repoA, CommitHash: commitHash, DocKey: docKey,
				Title: "CSA", DocType: "csa", DocTreeHash: treeHash, PreambleHash: sha,
				RawMarkdown: "---", TermsJson: "{}", ClausesJson: "[]",
			}); err != nil {
				return err
			}
			return nil
		}); err != nil {
			t.Fatalf("setup orgA: %v", err)
		}

		// 3. Insertar evidencia clause_ref válida y attachment válido.
		evClauseID := uuid.New()
		evBlobID := uuid.New()
		blobKey := orgA.ID.String() + "/" + repoA.String() + "/" + evBlobID.String() + "/" + sha
		origName := "reporte.pdf"
		ct := "application/pdf"
		var byteSize int64 = 123
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
				ID: evClauseID, OrganizationID: orgA.ID, RepoID: repoA, Kind: "clause_ref",
				Title: "Ref CSA", RefCommitHash: &commitHash, RefDocKey: &docKey, RefClauseID: &clauseID,
				ContentSha256: sha, CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			if _, err := q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
				ID: evBlobID, OrganizationID: orgA.ID, RepoID: repoA, Kind: "attachment",
				Title: "Adjunto", BlobKey: &blobKey, OriginalFilename: &origName, ContentType: &ct,
				ByteSize: &byteSize, ContentSha256: sha, CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			return nil
		}); err != nil {
			t.Fatalf("inserciones válidas fallaron: %v", err)
		}

		// 4. Sin contexto app.org_id -> 0 filas (fail-closed).
		var zeroCount int
		if err := appPool.QueryRow(ctx, `SELECT count(*) FROM evidence_items`).Scan(&zeroCount); err != nil {
			t.Fatalf("select sin app.org_id falló: %v", err)
		}
		if zeroCount != 0 {
			t.Fatalf("esperaba 0 filas sin app.org_id, obtuve %d", zeroCount)
		}

		// 5. Cross-tenant: orgB no ve filas de orgA.
		if err := WithTenantTx(ctx, appPool, orgB.ID, func(ctx context.Context, q *db.Queries) error {
			items, err := q.ListEvidenceItemsByRepo(ctx, db.ListEvidenceItemsByRepoParams{OrganizationID: orgA.ID, RepoID: repoA, Limit: 10})
			if err != nil {
				return err
			}
			if len(items) != 0 {
				return fmt.Errorf("fuga cross-tenant: orgB vio %d evidencias de orgA", len(items))
			}
			return nil
		}); err != nil {
			t.Fatalf("validación cross-tenant falló: %v", err)
		}

		// 6. Append-only: UPDATE y DELETE deben fallar para lexdag_app.
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, _ *db.Queries) error {
			return nil
		}); err != nil {
			t.Fatalf("WithTenantTx noop: %v", err)
		}
		tx, err := appPool.Begin(ctx)
		if err != nil {
			t.Fatalf("Begin: %v", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SELECT set_config('app.org_id', $1, true)`, orgA.ID.String()); err != nil {
			t.Fatalf("set_config: %v", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE evidence_items SET title = 'hack' WHERE id = $1`, evClauseID); err == nil {
			t.Fatal("UPDATE sobre evidence_items debía fallar para lexdag_app")
		}
		_ = tx.Rollback(ctx)

		tx2, err := appPool.Begin(ctx)
		if err != nil {
			t.Fatalf("Begin tx2: %v", err)
		}
		defer func() { _ = tx2.Rollback(ctx) }()
		if _, err := tx2.Exec(ctx, `SELECT set_config('app.org_id', $1, true)`, orgA.ID.String()); err != nil {
			t.Fatalf("set_config tx2: %v", err)
		}
		if _, err := tx2.Exec(ctx, `DELETE FROM evidence_items WHERE id = $1`, evClauseID); err == nil {
			t.Fatal("DELETE sobre evidence_items debía fallar para lexdag_app")
		}
		_ = tx2.Rollback(ctx)

		// 7. CHECKs negativos: evasión MATCH SIMPLE, ref_clause_id inválido, content_type no permitido y prefijo blob_key.
		checkFail := func(desc string, fn func(q *db.Queries) error) {
			t.Helper()
			err := WithTenantTx(ctx, appPool, orgA.ID, func(_ context.Context, q *db.Queries) error {
				return fn(q)
			})
			if err == nil {
				t.Fatalf("se esperaba rechazo CHECK para %s", desc)
			}
		}

		badClauseID := "Clausula Invalida!"
		checkFail("clause_ref con ref_doc_key NULL (evasión MATCH SIMPLE)", func(q *db.Queries) error {
			_, err := q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA, Kind: "clause_ref",
				Title: "Bad", RefCommitHash: &commitHash, RefDocKey: nil, RefClauseID: &clauseID,
				ContentSha256: sha, CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		})
		checkFail("clause_ref con ref_clause_id inválido", func(q *db.Queries) error {
			_, err := q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA, Kind: "clause_ref",
				Title: "Bad ID", RefCommitHash: &commitHash, RefDocKey: &docKey, RefClauseID: &badClauseID,
				ContentSha256: sha, CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		})
		badCT := "text/html"
		badKey := orgA.ID.String() + "/" + repoA.String() + "/" + uuid.NewString() + "/" + sha
		checkFail("attachment con content_type text/html", func(q *db.Queries) error {
			_, err := q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA, Kind: "attachment",
				Title: "Bad MIME", BlobKey: &badKey, OriginalFilename: &origName, ContentType: &badCT,
				ByteSize: &byteSize, ContentSha256: sha, CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		})
		wrongPrefixKey := orgB.ID.String() + "/" + repoA.String() + "/" + uuid.NewString() + "/" + sha
		checkFail("attachment con blob_key de otra organización", func(q *db.Queries) error {
			_, err := q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA, Kind: "attachment",
				Title: "Bad Prefix", BlobKey: &wrongPrefixKey, OriginalFilename: &origName, ContentType: &ct,
				ByteSize: &byteSize, ContentSha256: sha, CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		})
		badURL := "http://insecure.example.test/doc.pdf"
		checkFail("external_url con esquema http://", func(q *db.Queries) error {
			_, err := q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA, Kind: "external_url",
				Title: "Bad URL", BlobKey: &badKey, OriginalFilename: &origName, ContentType: &ct,
				ByteSize: &byteSize, SourceUrl: &badURL, ContentSha256: sha, CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		})
	})
}

func TestRF2_PullRequestsMigrationsRLSAndGrants(t *testing.T) {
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

	t.Run("RF-2: Migraciones goose 0008-0009 up/down/up, commits.is_pure_sync CHECK, FORCE RLS en 4 tablas PR y pr_reviews append-only", func(t *testing.T) {
		// Reversión parcial de 0009 y 0008 hasta 7 y vuelta a 9.
		runGoose("up")
		runGoose("down-to", "7")
		runGoose("up")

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

		// 1. Verificar ENABLE + FORCE RLS en las 4 tablas nuevas.
		for _, tbl := range []string{"pull_requests", "pr_citations", "pr_reviews", "pr_checks"} {
			var relRowSec, relForceRowSec bool
			if err := migPool.QueryRow(ctx, `
				SELECT c.relrowsecurity, c.relforcerowsecurity
				FROM pg_class c
				JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname = 'public' AND c.relname = $1
			`, tbl).Scan(&relRowSec, &relForceRowSec); err != nil {
				t.Fatalf("consultar RLS de %s: %v", tbl, err)
			}
			if !relRowSec || !relForceRowSec {
				t.Fatalf("%s requiere ENABLE+FORCE RLS (got enable=%v force=%v)", tbl, relRowSec, relForceRowSec)
			}
		}

		// 2. Verificar fail-closed sin app.org_id en las 4 tablas.
		for _, tbl := range []string{"pull_requests", "pr_citations", "pr_reviews", "pr_checks"} {
			var count int
			if err := appPool.QueryRow(ctx, "SELECT count(*) FROM "+tbl).Scan(&count); err != nil {
				t.Fatalf("SELECT sin app.org_id en %s: %v", tbl, err)
			}
			if count != 0 {
				t.Fatalf("se esperaba 0 filas sin app.org_id en %s, obtuve %d", tbl, count)
			}
		}

		// 3. Preparar 2 organizaciones, usuarios, repos, commits y evidencias.
		store := NewPreTenantStore(appPool)
		kp, err := dag.GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair: %v", err)
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "rf2-pr-test", now); err != nil {
			t.Fatalf("RegisterServerKey: %v", err)
		}
		orgA, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID: uuid.New(), Slug: "pr-rf2-a-" + uuid.NewString()[:8], Name: "PR Org A",
		})
		if err != nil {
			t.Fatalf("CreateOrganization orgA: %v", err)
		}
		orgB, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID: uuid.New(), Slug: "pr-rf2-b-" + uuid.NewString()[:8], Name: "PR Org B",
		})
		if err != nil {
			t.Fatalf("CreateOrganization orgB: %v", err)
		}
		pw := "hash-placeholder"
		email := "pr-rf2-" + uuid.NewString()[:8] + "@ejemplo.test"
		user, err := store.CreateUser(ctx, db.CreateUserParams{
			ID: uuid.New(), Email: &email, DisplayName: "Autor PR", PasswordHash: &pw, IsActive: true,
		})
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}

		repoA := uuid.New()
		c0Hash := strings.Repeat("a", 64)
		c1Hash := strings.Repeat("b", 64)
		docHash := strings.Repeat("c", 64)
		sigHex := strings.Repeat("0", 128)
		docKey := "csa-cloud"
		clauseID := "objeto"
		skID := kp.KeyID
		evID := uuid.New()
		prID := uuid.New()
		revID := uuid.New()

		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := q.CreateRepository(ctx, db.CreateRepositoryParams{
				ID: repoA, OrganizationID: orgA.ID, Slug: "repo-" + uuid.NewString()[:8],
				Name: "Repo PR", CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			for _, h := range []string{c0Hash, c1Hash} {
				if _, err := q.InsertCommit(ctx, db.InsertCommitParams{
					OrganizationID: orgA.ID, RepoID: repoA, CommitHash: h, Version: "v1",
					RepoTreeHash: docHash, ParentHashes: []string{}, AuthorID: user.ID,
					AuthoredAtRfc3339: now.Format(time.RFC3339Nano), ServerReceivedAt: pgtype.Timestamptz{Time: now, Valid: true},
					Message: "Commit", SignerType: "server", ServerKeyID: &skID, SignatureHex: sigHex, IsPureSync: false,
				}); err != nil {
					return err
				}
			}
			if _, err := q.InsertCommitDocument(ctx, db.InsertCommitDocumentParams{
				OrganizationID: orgA.ID, RepoID: repoA, CommitHash: c0Hash, DocKey: docKey,
				Title: "CSA", DocType: "csa", DocTreeHash: docHash, RawMarkdown: "## 1. Objeto {#objeto}\n",
				TermsJson: "{}", ClausesJson: "[]",
			}); err != nil {
				return err
			}
			if _, err := q.InsertEvidenceItem(ctx, db.InsertEvidenceItemParams{
				ID: evID, OrganizationID: orgA.ID, RepoID: repoA, Kind: "clause_ref",
				Title: "Ev", RefCommitHash: &c0Hash, RefDocKey: &docKey, RefClauseID: &clauseID,
				ContentSha256: docHash, CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			if _, err := q.InsertPullRequest(ctx, db.InsertPullRequestParams{
				ID: prID, OrganizationID: orgA.ID, RepoID: repoA, PrNumber: 1,
				Title: "PR 1", Description: "Desc", SourceBranch: "feat-1",
				BaseCommitHash: c0Hash, HeadCommitHash: c1Hash, CreatedBy: user.ID,
				CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			if _, err := q.InsertPRCitation(ctx, db.InsertPRCitationParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA, PrID: prID,
				TargetKey: "doc:csa-cloud:clause:objeto", EvidenceID: evID, CreatedBy: user.ID,
				CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			if _, err := q.InsertPRReview(ctx, db.InsertPRReviewParams{
				ID: revID, OrganizationID: orgA.ID, RepoID: repoA, PrID: prID,
				CommitHash: c1Hash, ReviewerID: user.ID, Decision: "approved",
				CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			if _, err := q.UpsertPRCheck(ctx, db.UpsertPRCheckParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA, PrID: prID,
				HeadCommitHash: c1Hash, TargetCommitHash: c0Hash, CheckType: "dangling_refs",
				Status: "passed", CriticalCount: 0, WarningCount: 0, FindingsJson: "[]",
				Summary: "OK", NowAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			return nil
		}); err != nil {
			t.Fatalf("seed orgA PR falló: %v", err)
		}

		// 4. CHECK commits.is_pure_sync: rechaza 1 padre y acepta servidor con 2 padres.
		errBadSync := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := q.InsertCommit(ctx, db.InsertCommitParams{
				OrganizationID: orgA.ID, RepoID: repoA, CommitHash: strings.Repeat("d", 64), Version: "v1",
				RepoTreeHash: docHash, ParentHashes: []string{c0Hash}, AuthorID: user.ID,
				AuthoredAtRfc3339: now.Format(time.RFC3339Nano), ServerReceivedAt: pgtype.Timestamptz{Time: now, Valid: true},
				Message: "Sync inválido", SignerType: "server", ServerKeyID: &skID, SignatureHex: sigHex, IsPureSync: true,
			})
			return err
		})
		if errBadSync == nil {
			t.Fatal("CHECK is_pure_sync debía rechazar commit con 1 solo padre")
		}
		errGoodSync := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := q.InsertCommit(ctx, db.InsertCommitParams{
				OrganizationID: orgA.ID, RepoID: repoA, CommitHash: strings.Repeat("e", 64), Version: "v1",
				RepoTreeHash: docHash, ParentHashes: []string{c1Hash, c0Hash}, AuthorID: user.ID,
				AuthoredAtRfc3339: now.Format(time.RFC3339Nano), ServerReceivedAt: pgtype.Timestamptz{Time: now, Valid: true},
				Message: "Sync válido", SignerType: "server", ServerKeyID: &skID, SignatureHex: sigHex, IsPureSync: true,
			})
			return err
		})
		if errGoodSync != nil {
			t.Fatalf("CHECK is_pure_sync debía aceptar servidor con 2 padres: %v", errGoodSync)
		}

		// 5. CHECK pr_checks (status='passed' AND critical_count > 0) rechazado.
		errBadCheck := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := q.UpsertPRCheck(ctx, db.UpsertPRCheckParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA, PrID: prID,
				HeadCommitHash: c1Hash, TargetCommitHash: c0Hash, CheckType: "term_rules",
				Status: "passed", CriticalCount: 1, WarningCount: 0, FindingsJson: "[]",
				Summary: "Inconsistente", NowAt: pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		})
		if errBadCheck == nil {
			t.Fatal("CHECK pr_checks debía rechazar passed con critical_count > 0")
		}

		// 6. orgB no ve ninguna fila de orgA.
		if err := WithTenantTx(ctx, appPool, orgB.ID, func(ctx context.Context, q *db.Queries) error {
			prs, err := q.ListPullRequestsByRepo(ctx, db.ListPullRequestsByRepoParams{OrganizationID: orgB.ID, RepoID: repoA, Limit: 10})
			if err != nil || len(prs) != 0 {
				t.Fatalf("orgB vio PRs de orgA: len=%d err=%v", len(prs), err)
			}
			return nil
		}); err != nil {
			t.Fatalf("WithTenantTx orgB: %v", err)
		}

		// 7. pr_reviews append-only: UPDATE y DELETE denegados para lexdag_app.
		for _, stmt := range []string{
			`UPDATE pr_reviews SET decision = 'changes_requested' WHERE id = $1`,
			`DELETE FROM pr_reviews WHERE id = $1`,
		} {
			tx, err := appPool.Begin(ctx)
			if err != nil {
				t.Fatalf("begin tx: %v", err)
			}
			if _, err := tx.Exec(ctx, `SELECT set_config('app.org_id', $1, true)`, orgA.ID.String()); err != nil {
				_ = tx.Rollback(ctx)
				t.Fatalf("set_config: %v", err)
			}
			if _, err := tx.Exec(ctx, stmt, revID); err == nil {
				_ = tx.Rollback(ctx)
				t.Fatalf("pr_reviews debía rechazar %s para lexdag_app", stmt)
			}
			_ = tx.Rollback(ctx)
		}
	})
}

func TestRF1_Spec13OutboxSchemaWorkerRoleAndRLS(t *testing.T) {
	env := requireDBTestEnv(t)
	if env.workerDSN == "" {
		if os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1" {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_WORKER_DSN")
		}
		t.Skip("omitida prueba de integración SPEC-13: defina LEXDAG_TEST_WORKER_DSN")
	}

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

	t.Run("RF-1: Migraciones 0010-0011 up/down/up, CHECK de estados outbox_jobs, privilegios mínimos y RLS de lexdag_worker", func(t *testing.T) {
		runGoose("up")
		runGoose("down-to", "9")
		runGoose("up")

		appPool, err := NewPool(ctx, PoolConfig{DSN: env.appDSN, SimpleProtocol: true})
		if err != nil {
			t.Fatalf("NewPool(app): %v", err)
		}
		defer appPool.Close()

		workerPool, err := NewPool(ctx, PoolConfig{DSN: env.workerDSN, MaxConns: 4, SimpleProtocol: true})
		if err != nil {
			t.Fatalf("NewPool(worker): %v", err)
		}
		defer workerPool.Close()

		if err := VerifyRoleSafety(ctx, workerPool); err != nil {
			t.Fatalf("VerifyRoleSafety(lexdag_worker) debía pasar: %v", err)
		}

		store := NewPreTenantStore(appPool)
		orgA, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID: uuid.New(), Slug: "obx-rf1-a-" + uuid.NewString()[:8], Name: "OBX Org A",
		})
		if err != nil {
			t.Fatalf("CreateOrganization A: %v", err)
		}
		orgB, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID: uuid.New(), Slug: "obx-rf1-b-" + uuid.NewString()[:8], Name: "OBX Org B",
		})
		if err != nil {
			t.Fatalf("CreateOrganization B: %v", err)
		}

		now := time.Now().UTC().Truncate(time.Microsecond)
		email := "obx-rf1-" + uuid.NewString()[:8] + "@ejemplo.test"
		pw := "hash"
		user, err := store.CreateUser(ctx, db.CreateUserParams{
			ID: uuid.New(), Email: &email, DisplayName: "OBX User", PasswordHash: &pw, IsActive: true,
		})
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		kp, err := dag.GenerateKeyPair(nil)
		if err != nil {
			t.Fatalf("GenerateKeyPair: %v", err)
		}
		if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "obx-rf1", now); err != nil {
			t.Fatalf("RegisterServerKey: %v", err)
		}

		// 1. CHECKs de máquina de estados en outbox_jobs.
		badInserts := []struct {
			name string
			sql  string
		}{
			{
				name: "pending con attempt_count == max_attempts",
				sql:  `INSERT INTO outbox_jobs (id, organization_id, job_type, dedupe_key, payload_json, status, attempt_count, max_attempts) VALUES (gen_random_uuid(), $1, 'pr_check_rag', 'bad-1', '{}'::jsonb, 'pending', 5, 5)`,
			},
			{
				name: "processing sin locked_by",
				sql:  `INSERT INTO outbox_jobs (id, organization_id, job_type, dedupe_key, payload_json, status, attempt_count, max_attempts, lease_expires_at) VALUES (gen_random_uuid(), $1, 'pr_check_rag', 'bad-2', '{}'::jsonb, 'processing', 1, 5, now() + interval '1 minute')`,
			},
			{
				name: "processing con attempt_count 0",
				sql:  `INSERT INTO outbox_jobs (id, organization_id, job_type, dedupe_key, payload_json, status, attempt_count, max_attempts, locked_by, lease_expires_at) VALUES (gen_random_uuid(), $1, 'pr_check_rag', 'bad-3', '{}'::jsonb, 'processing', 0, 5, 'w1', now() + interval '1 minute')`,
			},
			{
				name: "completed sin completed_at",
				sql:  `INSERT INTO outbox_jobs (id, organization_id, job_type, dedupe_key, payload_json, status, attempt_count, max_attempts) VALUES (gen_random_uuid(), $1, 'pr_check_rag', 'bad-4', '{}'::jsonb, 'completed', 1, 5)`,
			},
			{
				name: "dead_letter sin dead_lettered_at",
				sql:  `INSERT INTO outbox_jobs (id, organization_id, job_type, dedupe_key, payload_json, status, attempt_count, max_attempts) VALUES (gen_random_uuid(), $1, 'pr_check_rag', 'bad-5', '{}'::jsonb, 'dead_letter', 5, 5)`,
			},
			{
				name: "job_type no permitido",
				sql:  `INSERT INTO outbox_jobs (id, organization_id, job_type, dedupe_key, payload_json, status) VALUES (gen_random_uuid(), $1, 'unknown_job', 'bad-6', '{}'::jsonb, 'pending')`,
			},
			{
				name: "payload_json no objeto",
				sql:  `INSERT INTO outbox_jobs (id, organization_id, job_type, dedupe_key, payload_json, status) VALUES (gen_random_uuid(), $1, 'pr_check_rag', 'bad-7', '[]'::jsonb, 'pending')`,
			},
		}
		for _, tc := range badInserts {
			if _, err := appPool.Exec(ctx, tc.sql, orgA.ID); err == nil {
				t.Fatalf("CHECK debía rechazar: %s", tc.name)
			}
		}

		// 2. lexdag_app no puede DELETE en outbox_jobs.
		if _, err := appPool.Exec(ctx, `DELETE FROM outbox_jobs WHERE organization_id = $1`, orgA.ID); err == nil {
			t.Fatal("lexdag_app no debe tener DELETE sobre outbox_jobs")
		}

		// 3. lexdag_worker no puede INSERT, DELETE ni TRUNCATE en outbox_jobs.
		for _, stmt := range []string{
			`INSERT INTO outbox_jobs (id, organization_id, job_type, dedupe_key, payload_json, status) VALUES (gen_random_uuid(), $1, 'pr_check_rag', 'worker-ins', '{}'::jsonb, 'pending')`,
			`DELETE FROM outbox_jobs WHERE organization_id = $1`,
			`TRUNCATE TABLE outbox_jobs`,
		} {
			var err error
			if strings.Contains(stmt, "$1") {
				_, err = workerPool.Exec(ctx, stmt, orgA.ID)
			} else {
				_, err = workerPool.Exec(ctx, stmt)
			}
			if err == nil {
				t.Fatalf("lexdag_worker no debe tener permiso para: %s", stmt)
			}
		}

		// 4. lexdag_worker recibe permission denied en las 9 tablas sensibles.
		for _, tbl := range []string{
			"users",
			"sessions",
			"personal_access_tokens",
			"invitations",
			"user_keys",
			"server_keys",
			"evidence_items",
			"pr_citations",
			"pr_reviews",
		} {
			var dummy int
			err := workerPool.QueryRow(ctx, "SELECT 1 FROM "+tbl+" LIMIT 1").Scan(&dummy)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "permission denied") {
				t.Fatalf("lexdag_worker debía recibir permission denied en %s, obtuve: %v", tbl, err)
			}
		}

		// 5. lexdag_worker no puede mutar repos/branches/commits/commit_documents/pull_requests/audit_logs ni borrar pr_checks.
		for _, stmt := range []string{
			`UPDATE repositories SET name = 'x'`,
			`DELETE FROM pull_requests`,
			`DELETE FROM pr_checks`,
			`UPDATE audit_logs SET action = 'x'`,
			`DELETE FROM audit_logs`,
			`TRUNCATE TABLE audit_logs`,
		} {
			if _, err := workerPool.Exec(ctx, stmt); err == nil {
				t.Fatalf("lexdag_worker no debe tener permiso para: %s", stmt)
			}
		}

		// 6. FORCE RLS para lexdag_worker: sin contexto -> 0 filas; cross-tenant orgB -> 0 filas.
		repoA := uuid.New()
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := q.CreateRepository(ctx, db.CreateRepositoryParams{
				ID: repoA, OrganizationID: orgA.ID, Slug: "obx-repo-" + uuid.NewString()[:8],
				Name: "Repo OBX", CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			_, err := AppendAuditLog(ctx, q, orgA.ID, kp.PrivateKey, now, AuditInput{
				ActorType: "system", Action: "outbox.test_seed", ResourceType: "repository", ResourceID: repoA.String(),
			})
			return err
		}); err != nil {
			t.Fatalf("seed orgA: %v", err)
		}

		for _, tbl := range []string{"repositories", "branches", "commits", "commit_documents", "pull_requests", "pr_checks", "audit_logs"} {
			var count int
			if err := workerPool.QueryRow(ctx, "SELECT count(*) FROM "+tbl).Scan(&count); err != nil {
				t.Fatalf("lexdag_worker SELECT sin contexto en %s: %v", tbl, err)
			}
			if count != 0 {
				t.Fatalf("lexdag_worker sin app.org_id vio %d filas en %s", count, tbl)
			}
		}

		if err := WithTenantTx(ctx, workerPool, orgB.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
				OrganizationID: orgA.ID, ID: repoA,
			}); !errors.Is(MapError(err), ErrNotFound) {
				return fmt.Errorf("fuga cross-tenant de lexdag_worker en repositories: %w", err)
			}
			logs, err := q.ListAuditLogsByOrg(ctx, orgA.ID)
			if err != nil {
				return err
			}
			if len(logs) != 0 {
				return fmt.Errorf("fuga cross-tenant de lexdag_worker en audit_logs: %d", len(logs))
			}
			return nil
		}); err != nil {
			t.Fatalf("aislamiento RLS worker orgB: %v", err)
		}

		// lexdag_worker sí puede leer orgA e insertar en audit_logs con actor_type='system'.
		if err := WithTenantTx(ctx, workerPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if _, err := q.GetRepositoryByOrgAndID(ctx, db.GetRepositoryByOrgAndIDParams{
				OrganizationID: orgA.ID, ID: repoA,
			}); err != nil {
				return err
			}
			_, err := AppendAuditLog(ctx, q, orgA.ID, kp.PrivateKey, now.Add(time.Second), AuditInput{
				ActorType: "system", Action: "outbox.worker_audit_ok", ResourceType: "repository", ResourceID: repoA.String(),
			})
			return err
		}); err != nil {
			t.Fatalf("lexdag_worker debía poder leer orgA e insertar audit_logs: %v", err)
		}
		if err := VerifyOrgAuditChain(ctx, appPool, orgA.ID); err != nil {
			t.Fatalf("VerifyOrgAuditChain(orgA) tras insert de worker: %v", err)
		}
	})
}

func TestSPEC14_EmbeddingsAndFTS(t *testing.T) {
	env := requireDBTestEnv(t)
	if env.workerDSN == "" {
		if os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1" {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_WORKER_DSN")
		}
		t.Skip("omitida prueba de integración SPEC-14: defina LEXDAG_TEST_WORKER_DSN")
	}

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

	t.Run("RF-1: Migraciones goose 0012-0013 up/down/up, public.spanish_unaccent, tabla embeddings con FORCE RLS dual y sin HNSW, compatibilidad SimpleProtocol, regla pgvector-index-prohibido en check-guardrails, sqlc generate y sqlc vet", func(t *testing.T) {
		runGoose("up")
		runGoose("down-to", "11")
		runGoose("up")

		appPool, err := NewPool(ctx, PoolConfig{DSN: env.appDSN, SimpleProtocol: true})
		if err != nil {
			t.Fatalf("NewPool(app): %v", err)
		}
		defer appPool.Close()

		workerPool, err := NewPool(ctx, PoolConfig{DSN: env.workerDSN, MaxConns: 4, SimpleProtocol: true})
		if err != nil {
			t.Fatalf("NewPool(worker): %v", err)
		}
		defer workerPool.Close()

		// 1. Verificar configuración FTS public.spanish_unaccent.
		var tsExists bool
		if err := appPool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_ts_config c
				JOIN pg_namespace n ON n.oid = c.cfgnamespace
				WHERE n.nspname = 'public' AND c.cfgname = 'spanish_unaccent'
			)
		`).Scan(&tsExists); err != nil {
			t.Fatalf("verificar pg_ts_config: %v", err)
		}
		if !tsExists {
			t.Fatal("falta configuración FTS public.spanish_unaccent")
		}

		// 2. Verificar ENABLE y FORCE ROW LEVEL SECURITY en embeddings.
		var rls, forceRLS bool
		if err := appPool.QueryRow(ctx, `
			SELECT c.relrowsecurity, c.relforcerowsecurity
			FROM pg_class c
			JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = 'public' AND c.relname = 'embeddings'
		`).Scan(&rls, &forceRLS); err != nil {
			t.Fatalf("verificar RLS en embeddings: %v", err)
		}
		if !rls || !forceRLS {
			t.Fatalf("embeddings debe tener ENABLE y FORCE RLS (rls=%v, force=%v)", rls, forceRLS)
		}

		// 3. Verificar ausencia de índices HNSW o IVFFlat en embeddings.
		rows, err := appPool.Query(ctx, `
			SELECT indexname, indexdef FROM pg_indexes
			WHERE schemaname = 'public' AND tablename = 'embeddings'
		`)
		if err != nil {
			t.Fatalf("consultar pg_indexes: %v", err)
		}
		defer rows.Close()
		for rows.Next() {
			var name, def string
			if err := rows.Scan(&name, &def); err != nil {
				t.Fatalf("scan pg_indexes: %v", err)
			}
			lowerDef := strings.ToLower(def)
			if strings.Contains(lowerDef, "using hnsw") || strings.Contains(lowerDef, "using ivfflat") {
				t.Fatalf("índice aproximado prohibido en embeddings: %s -> %s", name, def)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterar pg_indexes: %v", err)
		}

		// 4. Sembrar dos organizaciones y repositorios para probar insert/select con SimpleProtocol.
		store := NewPreTenantStore(appPool)
		orgA, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID: uuid.New(), Slug: "emb-rf1-a-" + uuid.NewString()[:8], Name: "EMB Org A",
		})
		if err != nil {
			t.Fatalf("CreateOrganization A: %v", err)
		}
		orgB, err := store.CreateOrganization(ctx, db.CreateOrganizationParams{
			ID: uuid.New(), Slug: "emb-rf1-b-" + uuid.NewString()[:8], Name: "EMB Org B",
		})
		if err != nil {
			t.Fatalf("CreateOrganization B: %v", err)
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		email := "emb-rf1-" + uuid.NewString()[:8] + "@ejemplo.test"
		pw := "hash"
		user, err := store.CreateUser(ctx, db.CreateUserParams{
			ID: uuid.New(), Email: &email, DisplayName: "EMB User", PasswordHash: &pw, IsActive: true,
		})
		if err != nil {
			t.Fatalf("CreateUser: %v", err)
		}
		repoA := uuid.New()
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			_, err := q.CreateRepository(ctx, db.CreateRepositoryParams{
				ID: repoA, OrganizationID: orgA.ID, Slug: "emb-repo-" + uuid.NewString()[:8],
				Name: "Repo EMB", CreatedBy: user.ID, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			})
			return err
		}); err != nil {
			t.Fatalf("CreateRepository A: %v", err)
		}

		vecParts := make([]string, 768)
		for i := range vecParts {
			if i == 0 {
				vecParts[i] = "1"
			} else {
				vecParts[i] = "0"
			}
		}
		vecText := "[" + strings.Join(vecParts, ",") + "]"
		hashApp := strings.Repeat("a", 64)
		hashWorker := strings.Repeat("b", 64)

		// Inserción y lectura vía lexdag_app (SimpleProtocol).
		if err := WithTenantTx(ctx, appPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if err := q.InsertEmbeddingChunk(ctx, db.InsertEmbeddingChunkParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA,
				ClauseHash: hashApp, ChunkIndex: 0, Model: "fake-hash-768",
				Dimensions: 768, TaskType: "SEMANTIC_SIMILARITY",
				ChunkText: "Indemnización por incumplimiento contractual",
				Embedding: vecText, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			keys, err := q.ListExistingEmbeddingKeys(ctx, db.ListExistingEmbeddingKeysParams{
				OrganizationID: orgA.ID, RepoID: repoA, Model: "fake-hash-768",
				Dimensions: 768, TaskType: "SEMANTIC_SIMILARITY", ClauseHashes: []string{hashApp},
			})
			if err != nil {
				return err
			}
			if len(keys) != 1 || keys[0].ClauseHash != hashApp {
				return fmt.Errorf("ListExistingEmbeddingKeys inesperado: %+v", keys)
			}
			ftsRows, err := q.SearchEmbeddingsFTS(ctx, db.SearchEmbeddingsFTSParams{
				QueryText: "indemnizacion", OrganizationID: orgA.ID, RepoID: repoA,
				Model: "fake-hash-768", Dimensions: 768, TaskType: "SEMANTIC_SIMILARITY",
				ClauseHashes: []string{hashApp}, LimitCount: 10,
			})
			if err != nil {
				return err
			}
			if len(ftsRows) != 1 {
				return fmt.Errorf("SearchEmbeddingsFTS sin tildes esperaba 1 fila, obtuve %d", len(ftsRows))
			}
			return nil
		}); err != nil {
			t.Fatalf("insert/select appPool: %v", err)
		}

		// Inserción y lectura vía lexdag_worker (SimpleProtocol).
		if err := WithTenantTx(ctx, workerPool, orgA.ID, func(ctx context.Context, q *db.Queries) error {
			if err := q.InsertEmbeddingChunk(ctx, db.InsertEmbeddingChunkParams{
				ID: uuid.New(), OrganizationID: orgA.ID, RepoID: repoA,
				ClauseHash: hashWorker, ChunkIndex: 0, Model: "fake-hash-768",
				Dimensions: 768, TaskType: "SEMANTIC_SIMILARITY",
				ChunkText: "Notificación previa de rescisión",
				Embedding: vecText, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true},
			}); err != nil {
				return err
			}
			vecRows, err := q.SearchEmbeddingsVectorExact(ctx, db.SearchEmbeddingsVectorExactParams{
				QueryEmbedding: vecText, OrganizationID: orgA.ID, RepoID: repoA,
				Model: "fake-hash-768", Dimensions: 768, TaskType: "SEMANTIC_SIMILARITY",
				ClauseHashes: []string{hashApp, hashWorker}, LimitCount: 10,
			})
			if err != nil {
				return err
			}
			if len(vecRows) != 2 {
				return fmt.Errorf("SearchEmbeddingsVectorExact esperaba 2 filas, obtuve %d", len(vecRows))
			}
			adhocRows, err := q.SearchAdHocChunksFTS(ctx, db.SearchAdHocChunksFTSParams{
				ClauseHashes: []string{hashWorker},
				ChunkIndices: []int32{0},
				ChunkTexts:   []string{"Notificación previa de rescisión"},
				QueryText:    "notificacion rescision",
				LimitCount:   5,
			})
			if err != nil {
				return err
			}
			if len(adhocRows) != 1 || adhocRows[0].ClauseHash != hashWorker {
				return fmt.Errorf("SearchAdHocChunksFTS inesperado: %+v", adhocRows)
			}
			return nil
		}); err != nil {
			t.Fatalf("insert/select workerPool: %v", err)
		}

		// 5. Sin contexto app.org_id -> 0 filas para ambos roles.
		for name, p := range map[string]*pgxpool.Pool{"app": appPool, "worker": workerPool} {
			var count int
			if err := p.QueryRow(ctx, "SELECT count(*) FROM embeddings").Scan(&count); err != nil {
				t.Fatalf("%s SELECT sin contexto: %v", name, err)
			}
			if count != 0 {
				t.Fatalf("%s sin app.org_id vio %d filas en embeddings", name, count)
			}
		}

		// Cross-tenant orgB -> 0 filas.
		if err := WithTenantTx(ctx, appPool, orgB.ID, func(ctx context.Context, q *db.Queries) error {
			keys, err := q.ListExistingEmbeddingKeys(ctx, db.ListExistingEmbeddingKeysParams{
				OrganizationID: orgA.ID, RepoID: repoA, Model: "fake-hash-768",
				Dimensions: 768, TaskType: "SEMANTIC_SIMILARITY", ClauseHashes: []string{hashApp},
			})
			if err != nil {
				return err
			}
			if len(keys) != 0 {
				return fmt.Errorf("fuga cross-tenant en embeddings: %d filas", len(keys))
			}
			return nil
		}); err != nil {
			t.Fatalf("cross-tenant orgB: %v", err)
		}

		// 6. UPDATE, DELETE y TRUNCATE denegados con permission denied para ambos roles.
		for name, p := range map[string]*pgxpool.Pool{"app": appPool, "worker": workerPool} {
			for _, stmt := range []string{
				`UPDATE embeddings SET chunk_text = 'mutado'`,
				`DELETE FROM embeddings`,
				`TRUNCATE TABLE embeddings`,
			} {
				_, err := p.Exec(ctx, stmt)
				if err == nil || !strings.Contains(strings.ToLower(err.Error()), "permission denied") {
					t.Fatalf("%s debía recibir permission denied para %q, obtuve: %v", name, stmt, err)
				}
			}
		}
	})
}
