package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestRF1_PoolConfigValidationAndMapError(t *testing.T) {
	t.Run("RF-1: PoolConfig valida MaxConnIdleTime y SimpleProtocol", func(t *testing.T) {
		const validDSN = "postgres://lexdag_app:lexdag_dev_app_password@localhost:5432/lexdag?sslmode=disable"

		cfg, err := BuildPoolConfig(PoolConfig{
			DSN:            validDSN,
			SimpleProtocol: true,
		})
		if err != nil {
			t.Fatalf("BuildPoolConfig válido falló: %v", err)
		}
		if cfg.MinConns != 0 {
			t.Fatalf("MinConns por defecto debe ser 0 (Neon scale-to-zero), obtuve %d", cfg.MinConns)
		}
		if cfg.MaxConns != defaultMaxConns {
			t.Fatalf("MaxConns por defecto debe ser %d, obtuve %d", defaultMaxConns, cfg.MaxConns)
		}
		if cfg.MaxConnIdleTime <= 0 || cfg.MaxConnIdleTime >= 5*time.Minute {
			t.Fatalf("MaxConnIdleTime inválido: %s", cfg.MaxConnIdleTime)
		}
		if cfg.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeSimpleProtocol {
			t.Fatalf("SimpleProtocol=true debe configurar QueryExecModeSimpleProtocol, obtuve %v", cfg.ConnConfig.DefaultQueryExecMode)
		}

		// Casos inválidos.
		invalid := []PoolConfig{
			{DSN: ""},
			{DSN: validDSN, MaxConnIdleTime: 5 * time.Minute},
			{DSN: validDSN, MaxConnIdleTime: -1 * time.Second},
			{DSN: validDSN, MinConns: -1},
			{DSN: validDSN, MinConns: 20, MaxConns: 10},
			{DSN: validDSN, MaxConnLifetime: -1 * time.Minute},
		}
		for i, tc := range invalid {
			if _, err := BuildPoolConfig(tc); err == nil {
				t.Fatalf("caso inválido %d debería fallar: %+v", i, tc)
			}
		}

		// Mapeo anti-IDOR.
		if err := MapError(pgx.ErrNoRows); !errors.Is(err, ErrNotFound) {
			t.Fatalf("MapError(pgx.ErrNoRows) debe retornar ErrNotFound, obtuve %v", err)
		}
		sentinel := errors.New("otro error")
		if err := MapError(sentinel); !errors.Is(err, sentinel) {
			t.Fatalf("MapError debe preservar errores distintos a ErrNoRows, obtuve %v", err)
		}
		if err := MapError(nil); err != nil {
			t.Fatalf("MapError(nil) debe retornar nil, obtuve %v", err)
		}
	})
}
