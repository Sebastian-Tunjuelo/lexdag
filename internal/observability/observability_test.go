package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

type memLogProcessor struct {
	mu      sync.Mutex
	records []sdklog.Record
}

func (m *memLogProcessor) OnEmit(_ context.Context, rec *sdklog.Record) error {
	m.mu.Lock()
	m.records = append(m.records, rec.Clone())
	m.mu.Unlock()
	return nil
}

func (m *memLogProcessor) Enabled(_ context.Context, _ sdklog.EnabledParameters) bool { return true }
func (m *memLogProcessor) Shutdown(context.Context) error                            { return nil }
func (m *memLogProcessor) ForceFlush(context.Context) error                          { return nil }

func TestRF1_SetupNoopAndOTLPAndValidation(t *testing.T) {
	ctx := context.Background()

	t.Run("RF-1: modo no-op cuando endpoint está vacío o SDKDisabled=true", func(t *testing.T) {
		p, err := Setup(ctx, Config{ServiceName: "lexdagd-test"})
		if err != nil {
			t.Fatalf("Setup no-op falló: %v", err)
		}
		if p.enabled {
			t.Fatal("esperaba enabled=false sin OTLPEndpoint")
		}
		if p.LoggerProvider() != nil {
			t.Fatal("esperaba LoggerProvider()=nil en modo no-op")
		}
		if err := p.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown no-op falló: %v", err)
		}

		p2, err := Setup(ctx, Config{
			OTLPEndpoint: "http://127.0.0.1:19999",
			SDKDisabled:  true,
		})
		if err != nil {
			t.Fatalf("Setup SDKDisabled=true falló: %v", err)
		}
		if p2.enabled {
			t.Fatal("esperaba enabled=false con SDKDisabled=true")
		}
		if err := p2.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown SDKDisabled falló: %v", err)
		}
	})

	t.Run("RF-1: validación fail-fast de endpoint e intervalos inválidos", func(t *testing.T) {
		cases := []Config{
			{OTLPEndpoint: "localhost:4318"},
			{OTLPEndpoint: "ftp://localhost:4318"},
			{OTLPEndpoint: "http://user:pass@localhost:4318"},
			{MetricExportInterval: 1 * time.Second},
			{MetricExportInterval: 10 * time.Minute},
			{RuntimeMetricsMinInt: 2 * time.Second},
		}
		for _, tc := range cases {
			if _, err := Setup(ctx, tc); err == nil {
				t.Fatalf("esperaba error fail-fast para config %+v", tc)
			}
		}

		if _, err := ParseLogLevel("verbose"); err == nil {
			t.Fatal("esperaba error para LEXDAG_LOG_LEVEL inválido")
		}
	})

	t.Run("RF-1: modo OTLP/HTTP exporta /v1/traces, /v1/metrics y /v1/logs", func(t *testing.T) {
		var (
			mu    sync.Mutex
			paths = make(map[string]int)
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			mu.Lock()
			paths[r.URL.Path]++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		p, err := Setup(ctx, Config{
			ServiceName:          "lexdagd-rf1",
			ServiceVersion:       "0.4.0-test",
			Environment:          "test",
			OTLPEndpoint:         srv.URL + "/otlp",
			MetricExportInterval: 5 * time.Second,
			RuntimeMetricsMinInt: 15 * time.Second,
		})
		if err != nil {
			t.Fatalf("Setup OTLP falló: %v", err)
		}
		if !p.enabled || p.LoggerProvider() == nil {
			t.Fatal("esperaba Provider habilitado con LoggerProvider activo")
		}

		_, span := p.TracerProvider().Tracer("test").Start(ctx, "test.op")
		span.End()

		counter, err := p.MeterProvider().Meter("test").Int64Counter("lexdag_test_counter")
		if err != nil {
			t.Fatalf("Int64Counter: %v", err)
		}
		counter.Add(ctx, 1)

		var buf bytes.Buffer
		logger := NewLogger(&buf, slog.LevelInfo, p)
		logger.InfoContext(ctx, "mensaje de prueba otlp")

		shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := p.Shutdown(shutCtx); err != nil {
			t.Fatalf("Shutdown OTLP falló: %v", err)
		}

		mu.Lock()
		defer mu.Unlock()
		for _, want := range []string{"/otlp/v1/traces", "/otlp/v1/metrics", "/otlp/v1/logs"} {
			if paths[want] == 0 {
				t.Fatalf("no se recibió lote OTLP en %s; paths=%v", want, paths)
			}
		}
	})

	t.Run("RF-1: colector OTLP inalcanzable no bloquea ni falla el arranque", func(t *testing.T) {
		// Usar puerto cerrado local para verificar arranque no bloqueante.
		p, err := Setup(ctx, Config{
			ServiceName:          "lexdagd-offline",
			OTLPEndpoint:         "http://127.0.0.1:1",
			MetricExportInterval: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("Setup no debe fallar si el colector está caído: %v", err)
		}
		shutCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		_ = p.Shutdown(shutCtx)
	})
}

func TestRF2_LoggerCorrelationRedactionAndMultiHandler(t *testing.T) {
	t.Run("RF-2: correlación trace_id/span_id, omisión sin span y nivel LEXDAG_LOG_LEVEL", func(t *testing.T) {
		var buf bytes.Buffer
		logger := NewLogger(&buf, slog.LevelInfo, nil)

		// Debug omitido con nivel info.
		logger.DebugContext(context.Background(), "no debe aparecer")
		if buf.Len() != 0 {
			t.Fatalf("debug no debía emitirse: %s", buf.String())
		}

		// Sin span activo: no emite trace_id ni span_id.
		logger.InfoContext(context.Background(), "sin span")
		var rec1 map[string]any
		if err := json.Unmarshal(buf.Bytes(), &rec1); err != nil {
			t.Fatalf("JSON inválido: %v (%s)", err, buf.String())
		}
		if _, has := rec1["trace_id"]; has {
			t.Fatalf("trace_id no debe existir sin span activo: %v", rec1)
		}
		if _, has := rec1["span_id"]; has {
			t.Fatalf("span_id no debe existir sin span activo: %v", rec1)
		}

		// Con span activo: emite trace_id (32 hex) y span_id (16 hex).
		buf.Reset()
		tp := sdktrace.NewTracerProvider()
		defer func() { _ = tp.Shutdown(context.Background()) }()
		spanCtx, span := tp.Tracer("test").Start(context.Background(), "op")
		logger.InfoContext(spanCtx, "con span")
		span.End()

		var rec2 map[string]any
		if err := json.Unmarshal(buf.Bytes(), &rec2); err != nil {
			t.Fatalf("JSON inválido: %v (%s)", err, buf.String())
		}
		tid, _ := rec2["trace_id"].(string)
		sid, _ := rec2["span_id"].(string)
		if len(tid) != 32 || len(sid) != 16 {
			t.Fatalf("esperaba trace_id(32) y span_id(16), obtuve %q / %q", tid, sid)
		}
	})

	t.Run("RF-2: redacción defensiva de claves sensibles y truncado > 512 bytes", func(t *testing.T) {
		var buf bytes.Buffer
		logger := NewLogger(&buf, slog.LevelInfo, nil)

		longText := strings.Repeat("á", 300) // 600 bytes UTF-8
		logger.InfoContext(context.Background(), "auditando",
			slog.String("password", "super-secret-pw"),
			slog.String("access_token", "lxd_pat_abc"),
			slog.String("Authorization", "Bearer xyz"),
			slog.String("Cookie", "lexdag_session=123"),
			slog.String("proxy_secret", "shh"),
			slog.String("signing_key", "hexkey"),
			slog.String("api_key", "AIza123"),
			slog.String("private_key", "pem"),
			slog.String("user_email", "abogada@example.com"),
			slog.String("clause_body", longText),
			slog.Group("nested", slog.String("email", "nested@example.com")),
		)

		out := buf.String()
		for _, forbidden := range []string{
			"super-secret-pw", "lxd_pat_abc", "Bearer xyz", "lexdag_session=123",
			"shh", "hexkey", "AIza123", "pem", "abogada@example.com", "nested@example.com",
		} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("el log filtró valor sensible %q: %s", forbidden, out)
			}
		}

		var rec map[string]any
		if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
			t.Fatalf("JSON inválido: %v", err)
		}
		if rec["password"] != redactedValue || rec["access_token"] != redactedValue || rec["user_email"] != redactedValue {
			t.Fatalf("esperaba [REDACTED] en claves sensibles: %v", rec)
		}
		nested, ok := rec["nested"].(map[string]any)
		if !ok || nested["email"] != redactedValue {
			t.Fatalf("esperaba [REDACTED] en grupo anidado: %v", rec["nested"])
		}
		body, _ := rec["clause_body"].(string)
		if len(body) > maxStringBytes || !strings.HasSuffix(body, truncSuffix) {
			t.Fatalf("esperaba truncado <= %d bytes con sufijo %q; len=%d", maxStringBytes, truncSuffix, len(body))
		}
	})

	t.Run("RF-2: MultiHandler envía registros tanto a JSON stderr como a otelslog", func(t *testing.T) {
		proc := &memLogProcessor{}
		lp := sdklog.NewLoggerProvider(sdklog.WithProcessor(proc))
		defer func() { _ = lp.Shutdown(context.Background()) }()

		p := &Provider{
			serviceName: "lexdagd-test",
			enabled:     true,
			lp:          lp,
			sdkLP:       lp,
		}

		var buf bytes.Buffer
		logger := NewLogger(&buf, slog.LevelInfo, p)
		logger.WarnContext(context.Background(), "evento multi",
			slog.String("secret", "no-exportar"),
			slog.String("route", "/api/v1/orgs/{orgId}/repos"),
		)

		if !strings.Contains(buf.String(), "evento multi") || strings.Contains(buf.String(), "no-exportar") {
			t.Fatalf("salida JSON inesperada: %s", buf.String())
		}
		proc.mu.Lock()
		defer proc.mu.Unlock()
		if len(proc.records) == 0 {
			t.Fatal("otelslog no recibió ningún registro vía MultiHandler")
		}
		found := false
		for _, recItem := range proc.records {
			if recItem.Body().AsString() == "evento multi" {
				found = true
				recItem.WalkAttributes(func(kv attribute.KeyValue) bool {
					if kv.Key == "secret" && kv.Value.AsString() == "no-exportar" {
						t.Fatal("otelslog filtró secreto sin redactar")
					}
					return true
				})
			}
		}
		if !found {
			t.Fatal("no se encontró el evento esperado en otelslog processor")
		}
	})

	t.Run("AUD-05: slog.Default() redacta DSN y password= en mensajes y atributos", func(t *testing.T) {
		prev := slog.Default()
		t.Cleanup(func() { slog.SetDefault(prev) })

		var buf bytes.Buffer
		slog.SetDefault(NewLogger(&buf, slog.LevelInfo, nil))
		slog.Error("fallo conectando a postgres://lexdag_app:supersecreto@db.neon.tech:5432/lexdag",
			slog.String("error", "dial failed password=mi_clave_db host=db.neon.tech"),
			slog.String("dsn", "postgresql://user:otra_clave@localhost:5432/lexdag"),
			slog.String("password", "tercer_secreto"),
		)
		out := buf.String()
		for _, forbidden := range []string{"supersecreto", "mi_clave_db", "otra_clave", "tercer_secreto"} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("slog.Default() filtró secreto %q: %s", forbidden, out)
			}
		}
		if !strings.Contains(out, redactedValue) {
			t.Fatalf("esperaba marcadores [REDACTED] en salida: %s", out)
		}
	})
}
