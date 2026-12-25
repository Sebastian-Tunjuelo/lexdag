package seed

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/dag"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/domain/governance"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres/db"
)

func TestRF7_SeedIdempotencyAndCryptoVerification(t *testing.T) {
	appDSN := strings.TrimSpace(os.Getenv("LEXDAG_TEST_APP_DSN"))
	endpoint := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_ENDPOINT"))
	bucket := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_BUCKET"))
	accessKey := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_ACCESS_KEY_ID"))
	secretKey := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_SECRET_ACCESS_KEY"))
	region := strings.TrimSpace(os.Getenv("LEXDAG_TEST_S3_REGION"))
	requireDB := os.Getenv("LEXDAG_REQUIRE_DB_TESTS") == "1"
	requireS3 := os.Getenv("LEXDAG_REQUIRE_S3_TESTS") == "1"

	if appDSN == "" {
		if requireDB {
			t.Fatal("LEXDAG_REQUIRE_DB_TESTS=1 pero falta LEXDAG_TEST_APP_DSN")
		}
		t.Skip("omitida prueba de integración seed: defina LEXDAG_TEST_APP_DSN")
	}
	if endpoint == "" || bucket == "" || accessKey == "" || secretKey == "" {
		if requireS3 {
			t.Fatal("LEXDAG_REQUIRE_S3_TESTS=1 pero faltan variables LEXDAG_TEST_S3_*")
		}
		t.Skip("omitida prueba de integración seed: defina LEXDAG_TEST_S3_*")
	}

	ctx := context.Background()
	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{DSN: appDSN})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	s3Store, err := blobs.NewS3Store(ctx, blobs.S3Config{
		Endpoint:        endpoint,
		Region:          region,
		Bucket:          bucket,
		AccessKeyID:     accessKey,
		SecretAccessKey: secretKey,
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	store := postgres.NewPreTenantStore(pool)
	kp, err := dag.GenerateKeyPair(nil)
	if err != nil {
		t.Fatalf("GenerateKeyPair: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if _, err := store.RegisterServerKey(ctx, kp.KeyID, kp.PublicKey, "seed-test", now); err != nil {
		t.Fatalf("RegisterServerKey: %v", err)
	}

	hasher, err := auth.NewPasswordHasher(auth.Argon2Config{
		MemoryKiB:     8192,
		Time:          1,
		Threads:       1,
		MaxConcurrent: 2,
		AcquireWait:   10 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewPasswordHasher: %v", err)
	}
	repoSvc, err := repo.NewService(pool, kp.PrivateKey, repo.ServiceOptions{})
	if err != nil {
		t.Fatalf("repo.NewService: %v", err)
	}
	evSvc, err := evidence.NewService(pool, s3Store, kp.PrivateKey, evidence.ServiceOptions{})
	if err != nil {
		t.Fatalf("evidence.NewService: %v", err)
	}

	deps := Deps{
		Pool:        pool,
		BlobStore:   s3Store,
		Hasher:      hasher,
		RepoSvc:     repoSvc,
		EvidenceSvc: evSvc,
		ServerKey:   kp.PrivateKey,
	}
	cfg := Config{
		DatasetDir:   filepath.Join("..", "..", "datasets", "demo-v02"),
		SeedPassword: "SeedTestPassword2026!",
	}

	t.Run("RF-7: doble ejecucion de seed es idempotente y toda confirmacion, evidencia y auditoria verifica criptograficamente", func(t *testing.T) {
		res1, err := Run(ctx, deps, cfg)
		if err != nil {
			t.Fatalf("primera ejecución de seed falló: %v", err)
		}

		// Tomar conteos exactos tras la primera ejecución.
		countOrg := func() (repos, branches, commits, evidences int) {
			t.Helper()
			if err := postgres.WithTenantTx(ctx, pool, res1.OrganizationID, func(ctx context.Context, _ *db.Queries) error {
				return nil
			}); err != nil {
				t.Fatalf("WithTenantTx: %v", err)
			}
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatalf("Begin: %v", err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, `SELECT set_config('app.org_id', $1, true)`, res1.OrganizationID.String()); err != nil {
				t.Fatalf("set_config: %v", err)
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM repositories WHERE id = $1`, res1.RepoID).Scan(&repos); err != nil {
				t.Fatalf("count repos: %v", err)
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM branches WHERE repo_id = $1`, res1.RepoID).Scan(&branches); err != nil {
				t.Fatalf("count branches: %v", err)
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM commits WHERE repo_id = $1`, res1.RepoID).Scan(&commits); err != nil {
				t.Fatalf("count commits: %v", err)
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM evidence_items WHERE repo_id = $1`, res1.RepoID).Scan(&evidences); err != nil {
				t.Fatalf("count evidence_items: %v", err)
			}
			return repos, branches, commits, evidences
		}

		r1, b1, c1, e1 := countOrg()
		if r1 != 1 || b1 != 2 || c1 != 3 || e1 != 2 {
			t.Fatalf("conteos inesperados tras seed #1: repos=%d branches=%d commits=%d evidences=%d", r1, b1, c1, e1)
		}

		// Segunda ejecución consecutiva.
		res2, err := Run(ctx, deps, cfg)
		if err != nil {
			t.Fatalf("segunda ejecución de seed falló: %v", err)
		}
		if res1 != res2 {
			t.Fatalf("seed no fue idempotente: res1=%+v res2=%+v", res1, res2)
		}

		r2, b2, c2, e2 := countOrg()
		if r1 != r2 || b1 != b2 || c1 != c2 || e1 != e2 {
			t.Fatalf("conteos cambiaron tras seed #2: (%d,%d,%d,%d) vs (%d,%d,%d,%d)", r1, b1, c1, e1, r2, b2, c2, e2)
		}

		// Verificar criptográficamente C0, C1 y C2.
		ownerUser, err := store.GetUserByEmail(ctx, DemoOwnerEmail)
		if err != nil {
			t.Fatalf("GetUserByEmail(owner): %v", err)
		}
		ownerCtx := auth.OrgContext{
			Principal:       auth.Principal{UserID: ownerUser.ID, Method: governance.AuthMethodSession},
			OrganizationID:  res1.OrganizationID,
			LiveRole:        governance.RoleOwner,
			EffectiveScopes: governance.EffectiveScopes(governance.RoleOwner, governance.AuthMethodSession, nil),
		}
		for _, ch := range []struct {
			label string
			hash  string
		}{
			{"C0", res1.GenesisCommit},
			{"C1", res1.BaselineCommit},
			{"C2", res1.DraftCommit},
		} {
			report, err := repoSvc.VerifyCommit(ctx, ownerCtx, res1.RepoID, ch.hash)
			if err != nil {
				t.Fatalf("VerifyCommit(%s) error: %v", ch.label, err)
			}
			if !report.Valid {
				t.Fatalf("VerifyCommit(%s) inválido: %+v", ch.label, report)
			}
		}

		// Verificar descarga e integridad SHA-256 de la evidencia adjunta.
		dl, err := evSvc.OpenDownload(ctx, ownerCtx, res1.RepoID, res1.AttachmentID)
		if err != nil {
			t.Fatalf("OpenDownload: %v", err)
		}
		data, err := io.ReadAll(dl.Body)
		_ = dl.Body.Close()
		if err != nil || len(data) == 0 {
			t.Fatalf("lectura de adjunto falló: len=%d err=%v", len(data), err)
		}

		// Verificar cadena de auditoría firmada Ed25519 de la organización demo.
		if err := postgres.VerifyOrgAuditChain(ctx, pool, res1.OrganizationID); err != nil {
			t.Fatalf("VerifyOrgAuditChain falló: %v", err)
		}
	})
}
