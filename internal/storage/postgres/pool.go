package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultMaxConns        int32 = 10
	defaultMaxConnIdleTime       = 4 * time.Minute
	maxAllowedConnIdleTime       = 5 * time.Minute
	defaultMaxConnLifetime       = 30 * time.Minute
)

// PoolConfig define los parámetros del pool pgx/v5 compatibles con Neon Free y PgBouncer.
type PoolConfig struct {
	DSN             string
	MaxConns        int32         // por defecto 10
	MinConns        int32         // 0 por defecto (Neon scale-to-zero)
	MaxConnIdleTime time.Duration // obligatorio > 0 y < 5m (por defecto 4m)
	MaxConnLifetime time.Duration // por defecto 30m
	SimpleProtocol  bool          // true en Neon PgBouncer -> pgx.QueryExecModeSimpleProtocol
}

// BuildPoolConfig valida PoolConfig y construye *pgxpool.Config sin abrir conexiones de red.
func BuildPoolConfig(cfg PoolConfig) (*pgxpool.Config, error) {
	if strings.TrimSpace(cfg.DSN) == "" {
		return nil, errors.New("postgres: DSN vacío")
	}
	if cfg.MinConns < 0 {
		return nil, fmt.Errorf("postgres: MinConns inválido (%d)", cfg.MinConns)
	}
	if cfg.MaxConns < 0 {
		return nil, fmt.Errorf("postgres: MaxConns inválido (%d)", cfg.MaxConns)
	}

	maxConns := cfg.MaxConns
	if maxConns == 0 {
		maxConns = defaultMaxConns
	}
	if cfg.MinConns > maxConns {
		return nil, fmt.Errorf("postgres: MinConns (%d) no puede superar MaxConns (%d)", cfg.MinConns, maxConns)
	}

	idleTime := cfg.MaxConnIdleTime
	if idleTime == 0 {
		idleTime = defaultMaxConnIdleTime
	}
	if idleTime < 0 || idleTime >= maxAllowedConnIdleTime {
		return nil, fmt.Errorf("postgres: MaxConnIdleTime (%s) debe ser > 0 y < 5m para Neon Free", idleTime)
	}

	lifeTime := cfg.MaxConnLifetime
	if lifeTime == 0 {
		lifeTime = defaultMaxConnLifetime
	}
	if lifeTime < 0 {
		return nil, fmt.Errorf("postgres: MaxConnLifetime (%s) inválido", lifeTime)
	}

	poolCfg, err := pgxpool.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("postgres: error al parsear DSN: %w", err)
	}
	poolCfg.MaxConns = maxConns
	poolCfg.MinConns = cfg.MinConns
	poolCfg.MaxConnIdleTime = idleTime
	poolCfg.MaxConnLifetime = lifeTime
	if cfg.SimpleProtocol {
		poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	}
	return poolCfg, nil
}

// NewPool crea un pool pgx/v5 validado y verifica conectividad inmediata con Ping.
func NewPool(ctx context.Context, cfg PoolConfig) (*pgxpool.Pool, error) {
	poolCfg, err := BuildPoolConfig(cfg)
	if err != nil {
		return nil, err
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: error al inicializar pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: error al verificar conexión (ping): %w", err)
	}
	return pool, nil
}

// VerifyRoleSafety verifica en pg_roles que el usuario actual no sea SUPERUSER ni tenga BYPASSRLS.
func VerifyRoleSafety(ctx context.Context, pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("%w: pool nulo", ErrUnsafeDBRole)
	}

	var roleName string
	var isSuper, bypassRLS bool
	const q = `SELECT rolname, rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`
	if err := pool.QueryRow(ctx, q).Scan(&roleName, &isSuper, &bypassRLS); err != nil {
		return fmt.Errorf("postgres: error al inspeccionar privilegios de rol: %w", err)
	}
	if isSuper {
		return fmt.Errorf("%w: el rol %q tiene SUPERUSER", ErrUnsafeDBRole, roleName)
	}
	if bypassRLS {
		return fmt.Errorf("%w: el rol %q tiene BYPASSRLS", ErrUnsafeDBRole, roleName)
	}
	return nil
}
