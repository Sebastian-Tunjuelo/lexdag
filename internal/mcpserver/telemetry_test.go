package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestRF4_MCPTelemetryUsesStaticTemplateNames(t *testing.T) {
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

	const repoUUID = "11111111-1111-1111-1111-111111111111"
	srv, err := NewServer(&fakeBackend{
		repos: []RepoInfo{{ID: repoUUID, Slug: "acme", Name: "Acme"}},
		tree:  TreeManifest{RepoID: repoUUID, Branch: "main"},
	}, ServerConfig{Version: "test"})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	cTransport, sTransport := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Run(ctx, sTransport) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, cTransport, nil)
	if err != nil {
		t.Fatalf("client.Connect: %v", err)
	}
	defer func() { _ = session.Close() }()

	if _, err := session.ReadResource(ctx, &mcp.ReadResourceParams{
		URI: "lexdag://repos/" + repoUUID + "/branches/main/tree",
	}); err != nil {
		t.Fatalf("ReadResource: %v", err)
	}
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "search_clauses",
		Arguments: map[string]any{"query": ""}, // provoca tool_error validado
	}); err != nil {
		t.Fatalf("CallTool: %v", err)
	}

	seenSpans := map[string]bool{}
	for _, s := range spanExp.GetSpans() {
		seenSpans[s.Name] = true
		for _, a := range s.Attributes {
			if string(a.Key) == "lexdag.mcp.name" && strings.Contains(a.Value.AsString(), repoUUID) {
				t.Fatalf("etiqueta MCP incluyó UUID crudo: %s", a.Value.AsString())
			}
		}
	}
	if !seenSpans["mcp.tool.call"] || !seenSpans["mcp.resource.read"] {
		t.Fatalf("faltan spans MCP esperados: %v", seenSpans)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("reader.Collect: %v", err)
	}
	metrics := map[string]bool{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			metrics[m.Name] = true
			if m.Name == "lexdag_mcp_requests_total" {
				sum, ok := m.Data.(metricdata.Sum[int64])
				if !ok {
					t.Fatalf("tipo inesperado para lexdag_mcp_requests_total: %T", m.Data)
				}
				for _, dp := range sum.DataPoints {
					if v, found := dp.Attributes.Value("name"); found && strings.Contains(v.AsString(), repoUUID) {
						t.Fatalf("métrica MCP incluyó UUID crudo en name: %s", v.AsString())
					}
				}
			}
		}
	}
	for _, want := range []string{"lexdag_mcp_requests_total", "lexdag_mcp_duration_seconds"} {
		if !metrics[want] {
			t.Fatalf("falta métrica %s; recibidas=%v", want, metrics)
		}
	}
}
