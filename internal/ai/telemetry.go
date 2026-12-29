package ai

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const aiInstrumentationName = "github.com/Sebastian-Tunjuelo/lexdag/internal/ai"

var (
	aiMetricsMu     sync.RWMutex
	aiCachedMP      metric.MeterProvider
	aiRequestsTotal metric.Int64Counter
	aiTokensTotal   metric.Int64Counter
)

func getAIMetrics() (metric.Int64Counter, metric.Int64Counter) {
	mp := otel.GetMeterProvider()
	aiMetricsMu.RLock()
	if aiCachedMP == mp {
		reqC, tokC := aiRequestsTotal, aiTokensTotal
		aiMetricsMu.RUnlock()
		return reqC, tokC
	}
	aiMetricsMu.RUnlock()

	aiMetricsMu.Lock()
	defer aiMetricsMu.Unlock()
	if aiCachedMP == mp {
		return aiRequestsTotal, aiTokensTotal
	}
	meter := mp.Meter(aiInstrumentationName)
	reqC, reqErr := meter.Int64Counter("lexdag_ai_requests_total")
	tokC, tokErr := meter.Int64Counter("lexdag_ai_tokens_total")
	if reqErr != nil {
		reqC = nil
	}
	if tokErr != nil {
		tokC = nil
	}
	aiCachedMP = mp
	aiRequestsTotal = reqC
	aiTokensTotal = tokC
	return reqC, tokC
}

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
	if reqC, _ := getAIMetrics(); reqC != nil {
		reqC.Add(ctx, 1, metric.WithAttributes(
			attribute.String("provider", provider),
			attribute.String("operation", operation),
			attribute.String("status", status),
		))
	}
}

func recordAITokens(ctx context.Context, provider, model string, inputTokens, outputTokens int) {
	_, tokC := getAIMetrics()
	if tokC == nil {
		return
	}
	if inputTokens > 0 {
		tokC.Add(ctx, int64(inputTokens), metric.WithAttributes(
			attribute.String("provider", provider),
			attribute.String("model", model),
			attribute.String("direction", "input"),
		))
	}
	if outputTokens > 0 {
		tokC.Add(ctx, int64(outputTokens), metric.WithAttributes(
			attribute.String("provider", provider),
			attribute.String("model", model),
			attribute.String("direction", "output"),
		))
	}
}
