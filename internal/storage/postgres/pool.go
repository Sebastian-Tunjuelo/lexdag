package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultMaxConns        int32 = 10
	defaultMaxConnIdleTime       = 4 * time.Minute
	maxAllowedConnIdleTime       = 5 * time.Minute
	defaultMaxConnLifetime       = 30 * time.Minute
)

var defaultPingRetryBackoffs = []time.Duration{
	500 * time.Millisecond,
	1 * time.Second,
}

// PoolConfig define los parámetros del pool pgx/v5 compatibles con Neon Free y PgBouncer.
type PoolConfig struct {
	DSN               string
	MaxConns          int32           // por defecto 10
	MinConns          int32           // 0 por defecto (Neon scale-to-zero)
	MaxConnIdleTime   time.Duration   // obligatorio > 0 y < 5m (por defecto 4m)
	MaxConnLifetime   time.Duration   // por defecto 30m
	SimpleProtocol    bool            // true en Neon PgBouncer -> pgx.QueryExecModeSimpleProtocol
	PingRetryBackoffs []time.Duration // nil => [500ms, 1s] (3 intentos totales ante cold start)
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

// NewPool crea un pool pgx/v5 validado y verifica conectividad con reintentos acotados
// ante errores transitorios típicos de cold start de Neon Free.
func NewPool(ctx context.Context, cfg PoolConfig) (*pgxpool.Pool, error) {
	poolCfg, err := BuildPoolConfig(cfg)
	if err != nil {
		return nil, err
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: error al inicializar pool: %w", err)
	}

	backoffs := cfg.PingRetryBackoffs
	if backoffs == nil {
		backoffs = defaultPingRetryBackoffs
	}
	if err := pingWithRetry(ctx, pool.Ping, backoffs); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: error al verificar conexión (ping): %w", err)
	}
	return pool, nil
}

func pingWithRetry(ctx context.Context, ping func(context.Context) error, backoffs []time.Duration) error {
	var lastErr error
	for attempt := 0; attempt <= len(backoffs); attempt++ {
		if err := ping(ctx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !isTransientConnectError(lastErr) || attempt == len(backoffs) {
			return lastErr
		}
		timer := time.NewTimer(backoffs[attempt])
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
	return lastErr
}

func isTransientConnectError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// 57P03: cannot_connect_now (compute starting), 53300: too_many_connections, 08xxx: connection_exception
		if pgErr.Code == "57P03" || pgErr.Code == "53300" || strings.HasPrefix(pgErr.Code, "08") {
			return true
		}
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ETIMEDOUT) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, tok := range []string{
		"connection refused",
		"connection reset",
		"eof",
		"timeout",
		"starting up",
		"failed to connect",
	} {
		if strings.Contains(msg, tok) {
			return true
		}
	}
	return false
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
