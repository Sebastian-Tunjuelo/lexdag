package rag

import (
	"context"
	"strings"
	"testing"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/ai"
	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestRF4_RAGSearchTelemetryNoContractText(t *testing.T) {
	spanExp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spanExp))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	prevTP := otel.GetTracerProvider()
	prevMP := otel.GetMeterProvider()
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	defer func() {
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
		_ = tp.Shutdown(context.Background())
		_ = mp.Shutdown(context.Background())
	}()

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

	svc, err := NewSearchService(pool, ai.NewFakeEmbedder(), SearchConfig{})
	if err != nil {
		t.Fatalf("NewSearchService: %v", err)
	}

	const secretQuery = "clausula confidencial indemnizacion secreta"
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = svc.Search(canceledCtx, auth.OrgContext{OrganizationID: uuid.Must(uuid.NewV7())}, uuid.Must(uuid.NewV7()), SearchInput{
		Query: secretQuery,
		Mode:  ModeHybrid,
	})

	spans := spanExp.GetSpans()
	if len(spans) != 1 || spans[0].Name != "rag.search" {
		t.Fatalf("esperaba 1 span rag.search, obtuve %d (%+v)", len(spans), spans)
	}
	for _, a := range spans[0].Attributes {
		if strings.Contains(a.Value.AsString(), secretQuery) {
			t.Fatalf("el span rag.search filtró la consulta del usuario en %s", a.Key)
		}
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("reader.Collect: %v", err)
	}
	foundHist := false
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "lexdag_rag_search_duration_seconds" {
				continue
			}
			foundHist = true
			hist, ok := m.Data.(metricdata.Histogram[float64])
			if !ok || len(hist.DataPoints) == 0 {
				t.Fatalf("histograma inválido o vacío para %s", m.Name)
			}
			modeAttr, ok := hist.DataPoints[0].Attributes.Value(attribute.Key("mode"))
			if !ok || modeAttr.AsString() != ModeHybrid {
				t.Fatalf("esperaba mode=%q, obtuve %v", ModeHybrid, modeAttr)
			}
		}
	}
	if !foundHist {
		t.Fatal("no se encontró métrica lexdag_rag_search_duration_seconds")
	}
}
