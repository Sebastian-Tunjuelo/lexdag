package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/evidence"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/repo"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/seed"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/blobs"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
)

const (
	defaultDatasetDir   = "datasets/demo-v02"
	defaultSeedPassword = "LexdagDemo2026!" // #nosec G101 -- credencial exclusivamente local documentada en SPEC-09
)

// RunSeedCommand ejecuta `lexdagd seed [--dataset-dir datasets/demo-v02] [--json]`
// protegido por LEXDAG_ALLOW_DEMO_SEED=true.
func RunSeedCommand(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	if getenv == nil {
		return errors.New("lexdagd: función getenv nula")
	}

	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	datasetDir := fs.String("dataset-dir", defaultDatasetDir, "Ruta al directorio del dataset demostrativo CC BY 4.0")
	jsonOut := fs.Bool("json", false, "Emitir salida estructurada en JSON")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("argumentos inválidos en seed: %w", err)
	}
	if fs.NArg() > 0 {
		return errors.New("lexdagd seed no admite argumentos posicionales")
	}

	// Guardia obligatoria fail-closed antes de abrir conexiones a BD o S3.
	if !strings.EqualFold(strings.TrimSpace(getenv("LEXDAG_ALLOW_DEMO_SEED")), "true") {
		return errors.New("lexdagd seed deshabilitado: defina LEXDAG_ALLOW_DEMO_SEED=true únicamente en entornos locales/demo")
	}

	seedPassword := strings.TrimSpace(getenv("LEXDAG_SEED_PASSWORD"))
	if seedPassword == "" {
		seedPassword = defaultSeedPassword
	}
	if len(seedPassword) < seed.MinSeedPasswordLen {
		return fmt.Errorf("lexdagd: LEXDAG_SEED_PASSWORD debe tener al menos %d caracteres", seed.MinSeedPasswordLen)
	}

	appDSN := strings.TrimSpace(getenv("LEXDAG_APP_DSN"))
	if appDSN == "" {
		return errors.New("lexdagd: LEXDAG_APP_DSN es obligatoria")
	}
	simpleProtocol, err := parseBoolDefault(getenv("LEXDAG_DB_SIMPLE_PROTOCOL"), false, "LEXDAG_DB_SIMPLE_PROTOCOL")
	if err != nil {
		return err
	}
	rawSigningKey := strings.TrimSpace(getenv("LEXDAG_SIGNING_KEY"))
	if rawSigningKey == "" {
		return errors.New("lexdagd: LEXDAG_SIGNING_KEY es obligatoria")
	}
	signingKey, err := ParseSigningKey(rawSigningKey)
	if err != nil {
		return err
	}
	s3Cfg, err := loadS3Config(getenv)
	if err != nil {
		return err
	}

	pool, err := postgres.NewPool(ctx, postgres.PoolConfig{
		DSN:            appDSN,
		SimpleProtocol: simpleProtocol,
	})
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := postgres.VerifyRoleSafety(ctx, pool); err != nil {
		return err
	}
	if _, err := EnsureServerKey(ctx, postgres.NewPreTenantStore(pool), signingKey, time.Now().UTC()); err != nil {
		return err
	}

	s3Store, err := blobs.NewS3Store(ctx, s3Cfg)
	if err != nil {
		return err
	}
	hasher, err := auth.NewPasswordHasher(auth.Argon2Config{MaxConcurrent: 2})
	if err != nil {
		return err
	}
	repoSvc, err := repo.NewService(pool, signingKey, repo.ServiceOptions{})
	if err != nil {
		return err
	}
	evidenceSvc, err := evidence.NewService(pool, s3Store, signingKey, evidence.ServiceOptions{})
	if err != nil {
		return err
	}

	res, err := seed.Run(ctx, seed.Deps{
		Pool:        pool,
		BlobStore:   s3Store,
		Hasher:      hasher,
		RepoSvc:     repoSvc,
		EvidenceSvc: evidenceSvc,
		ServerKey:   signingKey,
	}, seed.Config{
		DatasetDir:   *datasetDir,
		SeedPassword: seedPassword,
	})
	if err != nil {
		return err
	}

	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}

	_, _ = fmt.Fprintf(stdout,
		"Dataset demostrativo sembrado de forma idempotente:\n"+
			"  Organización: %s (%s)\n"+
			"  Cuentas demo: owner=%s | approver=%s | editor=%s\n"+
			"  Clave editor: %s\n"+
			"  Repositorio:  %s (%s)\n"+
			"  Commit C0:    %s\n"+
			"  Commit C1:    %s (main)\n"+
			"  Commit C2:    %s (%s)\n"+
			"  Evidencias:   clause_ref=%s | attachment=%s\n",
		res.OrganizationSlug, res.OrganizationID,
		res.OwnerEmail, res.ApproverEmail, res.EditorEmail,
		res.EditorKeyID,
		res.RepoSlug, res.RepoID,
		res.GenesisCommit,
		res.BaselineCommit,
		res.DraftCommit, res.DraftBranch,
		res.ClauseRefID, res.AttachmentID,
	)
	return nil
}
