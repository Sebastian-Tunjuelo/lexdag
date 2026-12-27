package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Sebastian-Tunjuelo/lexdag/internal/auth"
	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const (
	httpInstrumentationName = "github.com/Sebastian-Tunjuelo/lexdag/internal/httpapi"
	maxProblemCaptureBytes  = 4096
)

type ctxKeyRequestLogMeta struct{}

type requestLogMeta struct {
	mu        sync.Mutex
	orgID     string
	actorType string
}

func setRequestLogActor(ctx context.Context, p auth.Principal) {
	meta, ok := ctx.Value(ctxKeyRequestLogMeta{}).(*requestLogMeta)
	if !ok || meta == nil {
		return
	}
	meta.mu.Lock()
	meta.actorType = string(p.Method)
	meta.mu.Unlock()
}

func setRequestLogOrgID(ctx context.Context, orgID string) {
	meta, ok := ctx.Value(ctxKeyRequestLogMeta{}).(*requestLogMeta)
	if !ok || meta == nil || orgID == "" {
		return
	}
	meta.mu.Lock()
	meta.orgID = orgID
	meta.mu.Unlock()
}

func otelHTTPMiddleware(tp trace.TracerProvider, mp metric.MeterProvider) func(http.Handler) http.Handler {
	opts := []otelhttp.Option{
		otelhttp.WithFilter(func(r *http.Request) bool {
			return r.URL.Path != "/healthz"
		}),
		otelhttp.WithSpanNameFormatter(func(_ string, r *http.Request) string {
			return r.Method
		}),
	}
	if tp != nil {
		opts = append(opts, otelhttp.WithTracerProvider(tp))
	}
	if mp != nil {
		opts = append(opts, otelhttp.WithMeterProvider(mp))
	}
	return otelhttp.NewMiddleware(httpInstrumentationName, opts...)
}

// chiRouteAnnotator actualiza el nombre del span y la etiqueta http.route tras resolver el patrón chi.
// Debe montarse inmediatamente dentro de otelhttp.
func chiRouteAnnotator(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)

		route := chiRoutePattern(r)
		if route == "" {
			return
		}
		attr := attribute.String("http.route", route)
		if span := trace.SpanFromContext(r.Context()); span.SpanContext().IsValid() {
			span.SetName(r.Method + " " + route)
			span.SetAttributes(attr)
		}
		if labeler, ok := otelhttp.LabelerFromContext(r.Context()); ok {
			labeler.Add(attr)
		}
	})
}

func chiRoutePattern(r *http.Request) string {
	rc := chi.RouteContext(r.Context())
	if rc == nil {
		return ""
	}
	pattern := strings.TrimSpace(rc.RoutePattern())
	return pattern
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status       int
	bytesWritten int
	wroteHeader  bool
	problemBuf   bytes.Buffer
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.wroteHeader = true
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCaptureWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.status >= 400 && w.problemBuf.Len() < maxProblemCaptureBytes {
		ct := strings.ToLower(w.Header().Get("Content-Type"))
		if strings.Contains(ct, "application/problem+json") {
			rem := maxProblemCaptureBytes - w.problemBuf.Len()
			if len(p) < rem {
				rem = len(p)
			}
			_, _ = w.problemBuf.Write(p[:rem])
		}
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytesWritten += n
	return n, err
}

func (w *statusCaptureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *statusCaptureWriter) problemCode() string {
	if w.problemBuf.Len() == 0 {
		return ""
	}
	var parsed struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.problemBuf.Bytes(), &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Code)
}

// RequestLogger emite exactamente un log estructurado por petición HTTP sin PII,
// sin cabeceras sensibles, sin query strings y sin cuerpos.
func RequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			meta := &requestLogMeta{}
			r = r.WithContext(context.WithValue(r.Context(), ctxKeyRequestLogMeta{}, meta))

			sw := &statusCaptureWriter{
				ResponseWriter: w,
				status:         http.StatusOK,
			}
			next.ServeHTTP(sw, r)

			durationMS := float64(time.Since(start)) / float64(time.Millisecond)
			route := chiRoutePattern(r)
			if route == "" {
				route = "unmatched"
			}

			lvl := slog.LevelInfo
			switch {
			case r.URL.Path == "/healthz" && sw.status < 400:
				lvl = slog.LevelDebug
			case sw.status >= 500:
				lvl = slog.LevelError
			case sw.status >= 400:
				lvl = slog.LevelWarn
			}

			attrs := []slog.Attr{
				slog.String("method", r.Method),
				slog.String("route", route),
				slog.Int("status", sw.status),
				slog.Float64("duration_ms", durationMS),
				slog.Int("bytes_written", sw.bytesWritten),
			}

			meta.mu.Lock()
			orgID := meta.orgID
			actorType := meta.actorType
			meta.mu.Unlock()
			if orgID != "" {
				attrs = append(attrs, slog.String("org_id", orgID))
			}
			if actorType != "" {
				attrs = append(attrs, slog.String("actor_type", actorType))
			}
			if code := sw.problemCode(); code != "" {
				attrs = append(attrs, slog.String("error_code", code))
			}

			logger.LogAttrs(r.Context(), lvl, "petición HTTP completada", attrs...)
		})
	}
}
