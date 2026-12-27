package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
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

func TestRF5_PingRetryColdStartAndPoolMetricsValidation(t *testing.T) {
	t.Run("RF-5: pingWithRetry reintenta ante 57P03 (Neon cold start) y falla en error permanente", func(t *testing.T) {
		attempts := 0
		err := pingWithRetry(context.Background(), func(context.Context) error {
			attempts++
			if attempts < 3 {
				return &pgconn.PgError{Code: "57P03", Message: "the database system is starting up"}
			}
			return nil
		}, []time.Duration{5 * time.Millisecond, 5 * time.Millisecond})
		if err != nil || attempts != 3 {
			t.Fatalf("esperaba éxito en intento 3, obtuve attempts=%d err=%v", attempts, err)
		}

		permAttempts := 0
		permErr := &pgconn.PgError{Code: "28P01", Message: "password authentication failed"}
		err = pingWithRetry(context.Background(), func(context.Context) error {
			permAttempts++
			return permErr
		}, []time.Duration{5 * time.Millisecond, 5 * time.Millisecond})
		if !errors.Is(err, permErr) || permAttempts != 1 {
			t.Fatalf("no debe reintentar error de auth; attempts=%d err=%v", permAttempts, err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := pingWithRetry(ctx, func(context.Context) error {
			return errors.New("connection refused")
		}, []time.Duration{50 * time.Millisecond}); !errors.Is(err, context.Canceled) {
			t.Fatalf("esperaba context.Canceled, obtuve %v", err)
		}
	})

	t.Run("RF-4: RegisterPoolMetrics valida argumentos", func(t *testing.T) {
		meter := noop.NewMeterProvider().Meter("test")
		if _, err := RegisterPoolMetrics(nil, "app", nil); err == nil {
			t.Fatal("esperaba error con meter nulo")
		}
		if _, err := RegisterPoolMetrics(meter, "app", nil); err == nil {
			t.Fatal("esperaba error con pool nulo")
		}
	})

	t.Run("RF-4: RegisterPoolMetrics expone gauges en memoria con 0 SQL", func(t *testing.T) {
		poolCfg, err := pgxpool.ParseConfig("postgres://lexdag_app:unused@127.0.0.1:1/lexdag?sslmode=disable")
		if err != nil {
			t.Fatalf("ParseConfig: %v", err)
		}
		poolCfg.MinConns = 0
		pool, err := pgxpool.NewWithConfig(context.Background(), poolCfg)
		if err != nil {
			t.Fatalf("NewWithConfig: %v", err)
		}
		defer pool.Close()

		reader := sdkmetric.NewManualReader()
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		defer func() { _ = mp.Shutdown(context.Background()) }()

		reg, err := RegisterPoolMetrics(DefaultPoolMeter(mp), "app", pool)
		if err != nil {
			t.Fatalf("RegisterPoolMetrics: %v", err)
		}
		defer func() { _ = reg.Unregister() }()

		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatalf("reader.Collect: %v", err)
		}

		seen := map[string]bool{}
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if g, ok := m.Data.(metricdata.Gauge[int64]); ok && len(g.DataPoints) > 0 {
					poolAttr, ok := g.DataPoints[0].Attributes.Value(attribute.Key("pool"))
					if !ok || poolAttr.AsString() != "app" {
						t.Fatalf("esperaba pool=app en %s, obtuve %v", m.Name, poolAttr)
					}
					seen[m.Name] = true
				}
			}
		}
		for _, want := range []string{
			"lexdag_db_pool_acquired_conns",
			"lexdag_db_pool_idle_conns",
			"lexdag_db_pool_total_conns",
		} {
			if !seen[want] {
				t.Fatalf("falta métrica %s; seen=%v", want, seen)
			}
		}
	})
}
