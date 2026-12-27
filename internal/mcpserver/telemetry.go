package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const mcpInstrumentationName = "github.com/Sebastian-Tunjuelo/lexdag/internal/mcpserver"

func recordMCPMetric(ctx context.Context, kind, name, outcome string, duration time.Duration) {
	meter := otel.GetMeterProvider().Meter(mcpInstrumentationName)
	if c, err := meter.Int64Counter("lexdag_mcp_requests_total"); err == nil {
		c.Add(ctx, 1, metric.WithAttributes(
			attribute.String("kind", kind),
			attribute.String("name", name),
			attribute.String("outcome", outcome),
		))
	}
	if h, err := meter.Float64Histogram("lexdag_mcp_duration_seconds"); err == nil {
		h.Record(ctx, duration.Seconds(), metric.WithAttributes(
			attribute.String("kind", kind),
			attribute.String("name", name),
		))
	}
}

func wrapToolHandler[In, Out any](name string, fn mcp.ToolHandlerFor[In, Out]) mcp.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		start := time.Now()
		ctx, span := otel.GetTracerProvider().Tracer(mcpInstrumentationName).Start(ctx, "mcp.tool.call",
			trace.WithAttributes(
				attribute.String("lexdag.mcp.kind", "tool"),
				attribute.String("lexdag.mcp.name", name),
			),
		)
		res, out, err := fn(ctx, req, in)
		outcome := "ok"
		if err != nil {
			outcome = "error"
			span.RecordError(err)
			span.SetStatus(codes.Error, "mcp tool error")
		} else if res != nil && res.IsError {
			outcome = "tool_error"
		}
		span.SetAttributes(attribute.String("lexdag.mcp.outcome", outcome))
		span.End()
		recordMCPMetric(ctx, "tool", name, outcome, time.Since(start))
		return res, out, err
	}
}

func instrumentResourceRead(ctx context.Context, templateName string, fn func(context.Context) (*mcp.ReadResourceResult, error)) (*mcp.ReadResourceResult, error) {
	start := time.Now()
	ctx, span := otel.GetTracerProvider().Tracer(mcpInstrumentationName).Start(ctx, "mcp.resource.read",
		trace.WithAttributes(
			attribute.String("lexdag.mcp.kind", "resource"),
			attribute.String("lexdag.mcp.name", templateName),
		),
	)
	res, err := fn(ctx)
	outcome := "ok"
	if err != nil {
		outcome = "error"
		span.RecordError(err)
		span.SetStatus(codes.Error, "mcp resource error")
	}
	span.SetAttributes(attribute.String("lexdag.mcp.outcome", outcome))
	span.End()
	recordMCPMetric(ctx, "resource", templateName, outcome, time.Since(start))
	return res, err
}
