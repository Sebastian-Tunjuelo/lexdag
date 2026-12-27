package ai

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const aiInstrumentationName = "github.com/Sebastian-Tunjuelo/lexdag/internal/ai"

func startAISpan(ctx context.Context, spanName, provider, model string) (context.Context, trace.Span) {
	return otel.GetTracerProvider().Tracer(aiInstrumentationName).Start(ctx, spanName,
		trace.WithAttributes(
			attribute.String("lexdag.ai.provider", provider),
			attribute.String("lexdag.ai.model", model),
		),
	)
}

func recordAIRequest(ctx context.Context, span trace.Span, provider, operation string, err error) {
	status := "ok"
	if err != nil {
		status = "error"
		span.RecordError(err)
		span.SetStatus(codes.Error, "operación IA falló")
	}
	meter := otel.GetMeterProvider().Meter(aiInstrumentationName)
	if c, cErr := meter.Int64Counter("lexdag_ai_requests_total"); cErr == nil {
		c.Add(ctx, 1, metric.WithAttributes(
			attribute.String("provider", provider),
			attribute.String("operation", operation),
			attribute.String("status", status),
		))
	}
}

func recordAITokens(ctx context.Context, provider, model string, inputTokens, outputTokens int) {
	meter := otel.GetMeterProvider().Meter(aiInstrumentationName)
	c, err := meter.Int64Counter("lexdag_ai_tokens_total")
	if err != nil {
		return
	}
	if inputTokens > 0 {
		c.Add(ctx, int64(inputTokens), metric.WithAttributes(
			attribute.String("provider", provider),
			attribute.String("model", model),
			attribute.String("direction", "input"),
		))
	}
	if outputTokens > 0 {
		c.Add(ctx, int64(outputTokens), metric.WithAttributes(
			attribute.String("provider", provider),
			attribute.String("model", model),
			attribute.String("direction", "output"),
		))
	}
}
