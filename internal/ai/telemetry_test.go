package ai

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestRF4_AITelemetryNoContractText(t *testing.T) {
	spanExp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spanExp))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	prevTP := otel.GetTracerProvider()
	prevMP := otel.GetMeterProvider()
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	defer func() {
		otel.SetTracerProvider(prevTP)
		otel.SetMeterProvider(prevMP)
	}()

	const secretBody = "clausula confidencial pago en 30 dias plazo contractual unico"
	emb := NewFakeEmbedder()
	if _, err := emb.EmbedTexts(context.Background(), []string{secretBody}); err != nil {
		t.Fatalf("EmbedTexts: %v", err)
	}

	det := NewFakeContradictionDetector()
	if _, err := det.DetectContradictions(context.Background(), ContradictionRequest{
		Source: ClauseInput{DocKey: "msa", ClauseID: "c1", Heading: "Pago", Body: secretBody},
		Candidates: []ClauseInput{
			{DocKey: "sow", ClauseID: "c2", Heading: "Pago", Body: "plazo contractual de pago en 60 dias"},
		},
	}); err != nil {
		t.Fatalf("DetectContradictions: %v", err)
	}

	spans := spanExp.GetSpans()
	seen := map[string]bool{}
	for _, s := range spans {
		seen[s.Name] = true
		for _, a := range s.Attributes {
			if strings.Contains(a.Value.AsString(), "confidencial") {
				t.Fatalf("span IA filtró texto contractual: %v=%v", a.Key, a.Value)
			}
		}
	}
	if !seen["ai.embed"] || !seen["ai.detect_contradictions"] {
		t.Fatalf("faltan spans IA esperados: %v", seen)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("reader.Collect: %v", err)
	}
	metrics := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			metrics[m.Name] = true
		}
	}
	for _, want := range []string{"lexdag_ai_requests_total", "lexdag_ai_tokens_total"} {
		if !metrics[want] {
			t.Fatalf("falta métrica %s; recibidas=%v", want, metrics)
		}
	}
}
