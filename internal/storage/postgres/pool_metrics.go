package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const dbPoolMeterName = "github.com/Sebastian-Tunjuelo/lexdag/internal/storage/postgres"

// RegisterPoolMetrics expone las estadísticas en memoria de pgxpool.Stat() como ObservableGauges.
// Ejecuta exactamente 0 consultas SQL durante la recolección (protege el reposo de Neon Free).
func RegisterPoolMetrics(meter metric.Meter, poolName string, pool *pgxpool.Pool) (metric.Registration, error) {
	if meter == nil {
		return nil, errors.New("postgres: meter OTel nulo")
	}
	if pool == nil {
		return nil, errors.New("postgres: pool PostgreSQL nulo")
	}
	name := strings.TrimSpace(poolName)
	if name == "" {
		return nil, errors.New("postgres: poolName vacío")
	}

	acquiredGauge, err := meter.Int64ObservableGauge(
		"lexdag_db_pool_acquired_conns",
		metric.WithDescription("Conexiones actualmente adquiridas en el pool PostgreSQL (en memoria)."),
	)
	if err != nil {
		return nil, err
	}
	idleGauge, err := meter.Int64ObservableGauge(
		"lexdag_db_pool_idle_conns",
		metric.WithDescription("Conexiones inactivas disponibles en el pool PostgreSQL (en memoria)."),
	)
	if err != nil {
		return nil, err
	}
	totalGauge, err := meter.Int64ObservableGauge(
		"lexdag_db_pool_total_conns",
		metric.WithDescription("Total de conexiones abiertas en el pool PostgreSQL (en memoria)."),
	)
	if err != nil {
		return nil, err
	}

	opt := metric.WithAttributes(attribute.String("pool", name))
	return meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		st := pool.Stat()
		o.ObserveInt64(acquiredGauge, int64(st.AcquiredConns()), opt)
		o.ObserveInt64(idleGauge, int64(st.IdleConns()), opt)
		o.ObserveInt64(totalGauge, int64(st.TotalConns()), opt)
		return nil
	}, acquiredGauge, idleGauge, totalGauge)
}

// DefaultPoolMeter retorna un Meter con el nombre de instrumentación de postgres.
func DefaultPoolMeter(mp metric.MeterProvider) metric.Meter {
	return mp.Meter(dbPoolMeterName)
}
