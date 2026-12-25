package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"
)

var hex64KeyIDRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// RunServerKeysCommand ejecuta los subcomandos operativos de gestión global de server_keys
// (list | revoke --key-id <64-hex>), fuera de rutas HTTP multi-tenant (P-2).
func RunServerKeysCommand(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	if getenv == nil {
		return errors.New("lexdagd: función getenv nula")
	}
	if len(args) == 0 {
		return errors.New("uso: lexdagd server-keys <list|revoke --key-id <64-hex>>")
	}

	subcmd := strings.ToLower(strings.TrimSpace(args[0]))
	if subcmd != "list" && subcmd != "revoke" {
		return fmt.Errorf("subcomando desconocido %q; use 'list' o 'revoke'", subcmd)
	}

	var keyID string
	if subcmd == "revoke" {
		fs := flag.NewFlagSet("server-keys revoke", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.StringVar(&keyID, "key-id", "", "Fingerprint SHA-256 (64 hex) de la clave de servidor a revocar")
		if err := fs.Parse(args[1:]); err != nil {
			return fmt.Errorf("argumentos inválidos en server-keys revoke: %w", err)
		}
		if fs.NArg() > 0 {
			return errors.New("server-keys revoke no admite argumentos posicionales")
		}
		keyID = strings.ToLower(strings.TrimSpace(keyID))
		if !hex64KeyIDRe.MatchString(keyID) {
			return errors.New("--key-id debe ser un fingerprint SHA-256 hexadecimal de 64 caracteres")
		}
	} else if len(args) > 1 {
		return errors.New("server-keys list no admite argumentos adicionales")
	}

	appDSN := strings.TrimSpace(getenv("LEXDAG_APP_DSN"))
	if appDSN == "" {
		return errors.New("lexdagd: LEXDAG_APP_DSN es obligatoria")
	}
	simpleProtocol, err := parseBoolDefault(getenv("LEXDAG_DB_SIMPLE_PROTOCOL"), false, "LEXDAG_DB_SIMPLE_PROTOCOL")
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

	store := postgres.NewPreTenantStore(pool)
	switch subcmd {
	case "list":
		keys, err := store.ListServerKeys(ctx)
		if err != nil {
			return fmt.Errorf("lexdagd: error al listar server_keys: %w", err)
		}
		if len(keys) == 0 {
			_, _ = fmt.Fprintln(stdout, "No hay claves de servidor registradas.")
			return nil
		}
		for _, k := range keys {
			estado := "activa"
			if k.RevokedAt.Valid {
				estado = "revocada (" + k.RevokedAt.Time.UTC().Format(time.RFC3339) + ")"
			}
			_, _ = fmt.Fprintf(stdout, "%s  label=%s  creada=%s  estado=%s\n",
				k.KeyID,
				k.Label,
				k.CreatedAt.Time.UTC().Format(time.RFC3339),
				estado,
			)
		}
		return nil

	case "revoke":
		revokedAt := time.Now().UTC().Truncate(time.Microsecond)
		revoked, err := store.RevokeServerKey(ctx, keyID, revokedAt)
		if err != nil {
			if errors.Is(err, postgres.ErrNotFound) {
				if _, getErr := store.GetServerKeyByID(ctx, keyID); getErr == nil {
					return fmt.Errorf("la clave de servidor %s ya estaba revocada", keyID)
				}
				return fmt.Errorf("no se encontró la clave de servidor %s", keyID)
			}
			return fmt.Errorf("lexdagd: error al revocar server_key: %w", err)
		}
		_, _ = fmt.Fprintf(stdout, "Clave de servidor revocada: %s (revoked_at=%s)\n",
			revoked.KeyID,
			revoked.RevokedAt.Time.UTC().Format(time.RFC3339),
		)
		return nil
	}

	return nil
}
