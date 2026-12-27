package observability

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultServiceName es el nombre por defecto en el Resource OpenTelemetry.
	DefaultServiceName = "lexdagd"
	// DefaultServiceVersion es la versión por defecto cuando no se inyecta vía -ldflags.
	DefaultServiceVersion = "0.4.0-dev"
	// DefaultMetricExportInterval es el intervalo por defecto del PeriodicReader.
	DefaultMetricExportInterval = 30 * time.Second
	// MinMetricExportInterval es el límite inferior permitido para PeriodicReader.
	MinMetricExportInterval = 5 * time.Second
	// MaxMetricExportInterval es el límite superior permitido para PeriodicReader.
	MaxMetricExportInterval = 5 * time.Minute
	// DefaultRuntimeMetricsMinInt es el intervalo mínimo de lectura de runtime.MemStats.
	DefaultRuntimeMetricsMinInt = 15 * time.Second
	// MinRuntimeMetricsMinInt es el límite inferior impuesto por el presupuesto Render Free.
	MinRuntimeMetricsMinInt = 15 * time.Second
	// DefaultExportTimeout acota las exportaciones batch OTLP para nunca bloquear tráfico.
	DefaultExportTimeout = 5 * time.Second
)

// Config parametriza la inicialización de OpenTelemetry y el nivel de log estructurado.
type Config struct {
	ServiceName          string        // default "lexdagd" (OTEL_SERVICE_NAME)
	ServiceVersion       string        // inyectado por -ldflags o default "0.4.0-dev"
	Environment          string        // deployment.environment.name (opcional)
	LogLevel             slog.Level    // default slog.LevelInfo (LEXDAG_LOG_LEVEL)
	OTLPEndpoint         string        // OTEL_EXPORTER_OTLP_ENDPOINT (vacío => OTLP desactivado)
	SDKDisabled          bool          // OTEL_SDK_DISABLED
	MetricExportInterval time.Duration // OTEL_METRIC_EXPORT_INTERVAL (default 30s, rango 5s..5m)
	RuntimeMetricsMinInt time.Duration // default 15s, mínimo 15s
}

// ParseLogLevel traduce LEXDAG_LOG_LEVEL (debug|info|warn|error, vacío => info).
func ParseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("observability: LEXDAG_LOG_LEVEL (%q) debe ser debug, info, warn o error", strings.TrimSpace(raw))
	}
}

// LoadConfigFromEnv carga los campos OTel estándar desde getenv (sin tocar secretos ni loguear cabeceras).
func LoadConfigFromEnv(getenv func(string) string, serviceVersion string) (Config, error) {
	if getenv == nil {
		return Config{}, errors.New("observability: función getenv nula")
	}
	logLevel, err := ParseLogLevel(getenv("LEXDAG_LOG_LEVEL"))
	if err != nil {
		return Config{}, err
	}
	sdkDisabled := false
	if raw := strings.TrimSpace(getenv("OTEL_SDK_DISABLED")); raw != "" {
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, fmt.Errorf("observability: OTEL_SDK_DISABLED (%q) debe ser booleano", raw)
		}
		sdkDisabled = b
	}
	metricInterval := DefaultMetricExportInterval
	if raw := strings.TrimSpace(getenv("OTEL_METRIC_EXPORT_INTERVAL")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return Config{}, fmt.Errorf("observability: OTEL_METRIC_EXPORT_INTERVAL (%q) no es una duración válida", raw)
		}
		metricInterval = d
	}

	cfg := Config{
		ServiceName:          strings.TrimSpace(getenv("OTEL_SERVICE_NAME")),
		ServiceVersion:       strings.TrimSpace(serviceVersion),
		LogLevel:             logLevel,
		OTLPEndpoint:         strings.TrimSpace(getenv("OTEL_EXPORTER_OTLP_ENDPOINT")),
		SDKDisabled:          sdkDisabled,
		MetricExportInterval: metricInterval,
		RuntimeMetricsMinInt: DefaultRuntimeMetricsMinInt,
	}
	return normalizeConfig(cfg)
}

func normalizeConfig(cfg Config) (Config, error) {
	cfg.ServiceName = strings.TrimSpace(cfg.ServiceName)
	if cfg.ServiceName == "" {
		cfg.ServiceName = DefaultServiceName
	}
	cfg.ServiceVersion = strings.TrimSpace(cfg.ServiceVersion)
	if cfg.ServiceVersion == "" {
		cfg.ServiceVersion = DefaultServiceVersion
	}
	cfg.Environment = strings.TrimSpace(cfg.Environment)
	cfg.OTLPEndpoint = strings.TrimSpace(cfg.OTLPEndpoint)

	if cfg.MetricExportInterval == 0 {
		cfg.MetricExportInterval = DefaultMetricExportInterval
	}
	if cfg.MetricExportInterval < MinMetricExportInterval || cfg.MetricExportInterval > MaxMetricExportInterval {
		return Config{}, fmt.Errorf(
			"observability: OTEL_METRIC_EXPORT_INTERVAL (%s) debe estar entre %s y %s",
			cfg.MetricExportInterval, MinMetricExportInterval, MaxMetricExportInterval,
		)
	}

	if cfg.RuntimeMetricsMinInt == 0 {
		cfg.RuntimeMetricsMinInt = DefaultRuntimeMetricsMinInt
	}
	if cfg.RuntimeMetricsMinInt < MinRuntimeMetricsMinInt {
		return Config{}, fmt.Errorf(
			"observability: RuntimeMetricsMinInt (%s) debe ser >= %s",
			cfg.RuntimeMetricsMinInt, MinRuntimeMetricsMinInt,
		)
	}

	if !cfg.SDKDisabled && cfg.OTLPEndpoint != "" {
		u, err := url.Parse(cfg.OTLPEndpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Config{}, errors.New("observability: OTEL_EXPORTER_OTLP_ENDPOINT debe ser una URL http(s) válida con host")
		}
		if u.User != nil {
			return Config{}, errors.New("observability: OTEL_EXPORTER_OTLP_ENDPOINT no debe incluir credenciales en la URL")
		}
	}

	return cfg, nil
}
