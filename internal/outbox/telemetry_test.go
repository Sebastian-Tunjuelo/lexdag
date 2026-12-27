package outbox

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestRF4_OutboxJobMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	wp := &WorkerPool{
		cfg: WorkerConfig{
			MeterProvider: mp,
		},
	}

	ctx := context.Background()
	wp.recordJobMetric(ctx, JobTypePRCheckRAG, "completed", 120*time.Millisecond)
	wp.recordJobMetric(ctx, JobTypePRCheckRAG, "retry", 50*time.Millisecond)

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatalf("reader.Collect: %v", err)
	}

	var foundCounter, foundHist bool
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			switch m.Name {
			case "lexdag_outbox_jobs_total":
				foundCounter = true
				sum, ok := m.Data.(metricdata.Sum[int64])
				if !ok {
					t.Fatalf("tipo inesperado para %s: %T", m.Name, m.Data)
				}
				for _, dp := range sum.DataPoints {
					total += dp.Value
					for _, forbidden := range []attribute.Key{"org_id", "repo_id", "pr_id", "job_id"} {
						if _, exists := dp.Attributes.Value(forbidden); exists {
							t.Fatalf("etiqueta de alta cardinalidad prohibida %q en %s", forbidden, m.Name)
						}
					}
				}
			case "lexdag_outbox_job_duration_seconds":
				foundHist = true
			}
		}
	}

	if !foundCounter || !foundHist {
		t.Fatalf("faltan métricas outbox: counter=%v hist=%v", foundCounter, foundHist)
	}
	if total != 2 {
		t.Fatalf("esperaba 2 ejecuciones en lexdag_outbox_jobs_total, obtuve %d", total)
	}
}
