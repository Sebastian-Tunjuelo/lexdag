package observability

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// Provider encapsula los proveedores OpenTelemetry (trazas, métricas y logs).
type Provider struct {
	serviceName string
	enabled     bool

	tp trace.TracerProvider
	mp metric.MeterProvider
	lp otellog.LoggerProvider

	sdkTP *sdktrace.TracerProvider
	sdkMP *sdkmetric.MeterProvider
	sdkLP *sdklog.LoggerProvider
}

// Setup inicializa OpenTelemetry en modo no-op (si SDKDisabled o sin OTLPEndpoint)
// o con exportadores OTLP/HTTP (http/protobuf) y métricas de runtime Go.
func Setup(ctx context.Context, cfg Config) (*Provider, error) {
	norm, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}

	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	if norm.SDKDisabled || norm.OTLPEndpoint == "" {
		tp := tracenoop.NewTracerProvider()
		mp := metricnoop.NewMeterProvider()
		otel.SetTracerProvider(tp)
		otel.SetMeterProvider(mp)
		return &Provider{
			serviceName: norm.ServiceName,
			enabled:     false,
			tp:          tp,
			mp:          mp,
			lp:          nil,
		}, nil
	}

	attrs := []attribute.KeyValue{
		attribute.String("service.name", norm.ServiceName),
		attribute.String("service.version", norm.ServiceVersion),
	}
	if norm.Environment != "" {
		attrs = append(attrs, attribute.String("deployment.environment.name", norm.Environment))
	}

	res, err := resource.New(
		ctx,
		resource.WithAttributes(attrs...),
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
	)
	if err != nil {
		return nil, fmt.Errorf("observability: error al construir resource OTel: %w", err)
	}

	// Construir URLs explícitas por señal para evitar ambigüedad con sufijos /otlp (Grafana Cloud).
	traceURL := signalEndpointURL(norm.OTLPEndpoint, "/v1/traces")
	metricURL := signalEndpointURL(norm.OTLPEndpoint, "/v1/metrics")
	logURL := signalEndpointURL(norm.OTLPEndpoint, "/v1/logs")

	traceExp, err := otlptracehttp.New(
		ctx,
		otlptracehttp.WithEndpointURL(traceURL),
		otlptracehttp.WithTimeout(DefaultExportTimeout),
	)
	if err != nil {
		return nil, fmt.Errorf("observability: error al crear exportador OTLP traces: %w", err)
	}

	metricExp, err := otlpmetrichttp.New(
		ctx,
		otlpmetrichttp.WithEndpointURL(metricURL),
		otlpmetrichttp.WithTimeout(DefaultExportTimeout),
	)
	if err != nil {
		_ = traceExp.Shutdown(ctx)
		return nil, fmt.Errorf("observability: error al crear exportador OTLP metrics: %w", err)
	}

	logExp, err := otlploghttp.New(
		ctx,
		otlploghttp.WithEndpointURL(logURL),
		otlploghttp.WithTimeout(DefaultExportTimeout),
	)
	if err != nil {
		_ = traceExp.Shutdown(ctx)
		_ = metricExp.Shutdown(ctx)
		return nil, fmt.Errorf("observability: error al crear exportador OTLP logs: %w", err)
	}

	sdkTP := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithBatcher(traceExp, sdktrace.WithExportTimeout(DefaultExportTimeout)),
	)

	sdkMP := sdkmetric.NewMeterProvider(
		sdkmetric.WithResource(res),
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(
			metricExp,
			sdkmetric.WithInterval(norm.MetricExportInterval),
			sdkmetric.WithTimeout(DefaultExportTimeout),
		)),
	)

	sdkLP := sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(
			logExp,
			sdklog.WithExportTimeout(DefaultExportTimeout),
		)),
	)

	if err := runtime.Start(
		runtime.WithMeterProvider(sdkMP),
		runtime.WithMinimumRefreshInterval(norm.RuntimeMetricsMinInt),
	); err != nil {
		_ = errors.Join(sdkTP.Shutdown(ctx), sdkMP.Shutdown(ctx), sdkLP.Shutdown(ctx))
		return nil, fmt.Errorf("observability: error al iniciar métricas de runtime: %w", err)
	}

	otel.SetTracerProvider(sdkTP)
	otel.SetMeterProvider(sdkMP)
	otel.SetLoggerProvider(sdkLP)

	return &Provider{
		serviceName: norm.ServiceName,
		enabled:     true,
		tp:          sdkTP,
		mp:          sdkMP,
		lp:          sdkLP,
		sdkTP:       sdkTP,
		sdkMP:       sdkMP,
		sdkLP:       sdkLP,
	}, nil
}

func signalEndpointURL(baseURL, suffix string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return strings.TrimRight(baseURL, "/") + suffix
	}
	u.Path = strings.TrimRight(u.Path, "/") + suffix
	return u.String()
}

// ServiceName devuelve el service.name resuelto.
func (p *Provider) ServiceName() string {
	if p == nil || p.serviceName == "" {
		return DefaultServiceName
	}
	return p.serviceName
}

// Enabled indica si la exportación OTLP está activa.
func (p *Provider) Enabled() bool {
	return p != nil && p.enabled
}

// TracerProvider devuelve el TracerProvider activo (o no-op si está desactivado).
func (p *Provider) TracerProvider() trace.TracerProvider {
	if p == nil || p.tp == nil {
		return tracenoop.NewTracerProvider()
	}
	return p.tp
}

// MeterProvider devuelve el MeterProvider activo (o no-op si está desactivado).
func (p *Provider) MeterProvider() metric.MeterProvider {
	if p == nil || p.mp == nil {
		return metricnoop.NewMeterProvider()
	}
	return p.mp
}

// LoggerProvider devuelve el LoggerProvider OTLP si está activo, o nil en modo no-op.
func (p *Provider) LoggerProvider() otellog.LoggerProvider {
	if p == nil {
		return nil
	}
	return p.lp
}

// ForceFlush fuerza el drenado de trazas, métricas y logs pendientes.
func (p *Provider) ForceFlush(ctx context.Context) error {
	if p == nil || !p.enabled {
		return nil
	}
	var errs []error
	if p.sdkTP != nil {
		errs = append(errs, p.sdkTP.ForceFlush(ctx))
	}
	if p.sdkMP != nil {
		errs = append(errs, p.sdkMP.ForceFlush(ctx))
	}
	if p.sdkLP != nil {
		errs = append(errs, p.sdkLP.ForceFlush(ctx))
	}
	return errors.Join(errs...)
}

// Shutdown drena y cierra TracerProvider, MeterProvider y LoggerProvider respetando el deadline de ctx.
func (p *Provider) Shutdown(ctx context.Context) error {
	if p == nil || !p.enabled {
		return nil
	}
	var errs []error
	if p.sdkTP != nil {
		errs = append(errs, p.sdkTP.Shutdown(ctx))
	}
	if p.sdkMP != nil {
		errs = append(errs, p.sdkMP.Shutdown(ctx))
	}
	if p.sdkLP != nil {
		errs = append(errs, p.sdkLP.Shutdown(ctx))
	}
	return errors.Join(errs...)
}
