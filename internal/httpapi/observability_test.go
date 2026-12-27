package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestRF3_HTTPMiddlewareTracingLoggerAndProxyAntiSpoofing(t *testing.T) {
	spanExp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(spanExp))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer func() { _ = mp.Shutdown(context.Background()) }()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	srv, err := NewServer(ServerConfig{
		AllowedOrigins: []string{"http://localhost:5173"},
		Logger:         logger,
		TracerProvider: tp,
		MeterProvider:  mp,
	}, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Registrar ruta parametrizada de prueba sobre chi para verificar normalización de http.route.
	srv.Router.Get("/api/v1/orgs/{orgId}/test-items/{itemId}", func(w http.ResponseWriter, r *http.Request) {
		setRequestLogOrgID(r.Context(), chi.URLParam(r, "orgId"))
		WriteProblem(w, NewProblem(http.StatusNotFound, "RESOURCE_NOT_FOUND", "no existe"))
	})

	t.Run("RF-3: /healthz excluido de trazas y logueado solo en Debug", func(t *testing.T) {
		spanExp.Reset()
		logBuf.Reset()

		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req.Header.Set("Authorization", "Bearer lxd_pat_secreto_no_loguear")
		req.Header.Set("Cookie", "lexdag_session=cookie_secreta")
		rec := httptest.NewRecorder()
		srv.Router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("esperaba 200 en /healthz, obtuve %d", rec.Code)
		}
		if len(spanExp.GetSpans()) != 0 {
			t.Fatalf("/healthz no debe generar trazas, generó %d", len(spanExp.GetSpans()))
		}
		if strings.Contains(logBuf.String(), "lxd_pat_secreto_no_loguear") || strings.Contains(logBuf.String(), "cookie_secreta") {
			t.Fatalf("RequestLogger filtró credenciales: %s", logBuf.String())
		}
		var entry map[string]any
		if err := json.Unmarshal(logBuf.Bytes(), &entry); err != nil {
			t.Fatalf("log JSON inválido: %v (%s)", err, logBuf.String())
		}
		if entry["level"] != "DEBUG" {
			t.Fatalf("esperaba /healthz en nivel DEBUG, obtuve %v", entry["level"])
		}
	})

	t.Run("RF-3: span y RequestLogger usan patrón chi normalizado sin UUIDs ni query strings", func(t *testing.T) {
		spanExp.Reset()
		logBuf.Reset()

		const orgUUID = "11111111-1111-1111-1111-111111111111"
		const itemUUID = "22222222-2222-2222-2222-222222222222"
		req := httptest.NewRequest(http.MethodGet, "/api/v1/orgs/"+orgUUID+"/test-items/"+itemUUID+"?secret=abc", nil)
		req.Header.Set("Authorization", "Bearer lxd_pat_super_secret")
		rec := httptest.NewRecorder()
		srv.Router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("esperaba 404, obtuve %d", rec.Code)
		}

		spans := spanExp.GetSpans()
		if len(spans) != 1 {
			t.Fatalf("esperaba exactamente 1 span, obtuve %d", len(spans))
		}
		wantName := "GET /api/v1/orgs/{orgId}/test-items/{itemId}"
		if spans[0].Name != wantName {
			t.Fatalf("nombre de span inesperado: obtuve %q, esperaba %q", spans[0].Name, wantName)
		}
		if strings.Contains(spans[0].Name, orgUUID) || strings.Contains(spans[0].Name, itemUUID) {
			t.Fatalf("span incluyó UUID crudo: %q", spans[0].Name)
		}
		foundRouteAttr := false
		for _, a := range spans[0].Attributes {
			if string(a.Key) == "http.route" && a.Value.AsString() == "/api/v1/orgs/{orgId}/test-items/{itemId}" {
				foundRouteAttr = true
			}
		}
		if !foundRouteAttr {
			t.Fatalf("falta atributo http.route normalizado en span: %+v", spans[0].Attributes)
		}

		var entry map[string]any
		if err := json.Unmarshal(logBuf.Bytes(), &entry); err != nil {
			t.Fatalf("log JSON inválido: %v (%s)", err, logBuf.String())
		}
		if entry["route"] != "/api/v1/orgs/{orgId}/test-items/{itemId}" {
			t.Fatalf("route inesperada: %v", entry["route"])
		}
		if entry["level"] != "WARN" || entry["error_code"] != "RESOURCE_NOT_FOUND" || entry["org_id"] != orgUUID {
			t.Fatalf("campos de access log inesperados: %v", entry)
		}
		if strings.Contains(logBuf.String(), "secret=abc") || strings.Contains(logBuf.String(), "lxd_pat_super_secret") {
			t.Fatalf("RequestLogger filtró query string o token: %s", logBuf.String())
		}

		var rm metricdata.ResourceMetrics
		if err := reader.Collect(context.Background(), &rm); err != nil {
			t.Fatalf("reader.Collect: %v", err)
		}
		foundDur := false
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if m.Name == "http.server.request.duration" {
					foundDur = true
				}
			}
		}
		if !foundDur {
			t.Fatal("esperaba métrica http.server.request.duration emitida por otelhttp")
		}
	})

	t.Run("RF-3: anti-spoofing de IP tras proxy Render (TrustedHops=1) y Cloudflare Pages Functions", func(t *testing.T) {
		cfCfg := ProxyConfig{
			SharedSecret:      "cf-proxy-secret-test",
			TrustProxyHeaders: true,
			TrustedHops:       1,
		}

		// Secreto CF válido => acepta CF-Connecting-IP.
		reqCF := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		reqCF.RemoteAddr = "10.0.0.1:1234"
		reqCF.Header.Set(ProxySecretHeader, "cf-proxy-secret-test")
		reqCF.Header.Set(CFConnectingIPHeader, "198.51.100.7")
		reqCF.Header.Set("X-Forwarded-For", "203.0.113.99, 198.51.100.1")
		if got := ResolveClientIP(reqCF, cfCfg); got != "198.51.100.7" {
			t.Fatalf("CF válido: esperaba 198.51.100.7, obtuve %s", got)
		}

		// Secreto CF inválido => ignora CF-Connecting-IP y usa el salto derecho confiable de XFF.
		reqSpoof := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		reqSpoof.RemoteAddr = "10.0.0.1:1234"
		reqSpoof.Header.Set(ProxySecretHeader, "incorrecto")
		reqSpoof.Header.Set(CFConnectingIPHeader, "198.51.100.7")
		reqSpoof.Header.Set("X-Forwarded-For", "203.0.113.99, 192.0.2.42")
		if got := ResolveClientIP(reqSpoof, cfCfg); got != "192.0.2.42" {
			t.Fatalf("spoofing CF+XFF: esperaba 192.0.2.42 (salto derecho), obtuve %s", got)
		}
	})
}
