package observability

import (
	"context"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel/trace"
)

const (
	redactedValue  = "[REDACTED]"
	maxStringBytes = 512
	truncSuffix    = "...[truncated]"
)

var (
	urlCredsRe     = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)([^/\s:@]+:[^/\s@]+@)`)
	kvSecretRe     = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api_key)=([^\s&;,]+)`)
	sensitiveKeyTokens = []string{
		"password",
		"token",
		"authorization",
		"cookie",
		"secret",
		"signing_key",
		"api_key",
		"private_key",
		"email",
	}
)

// redactSensitiveText oculta credenciales embebidas en DSNs/URLs y pares clave=valor sensibles.
func redactSensitiveText(s string) string {
	if s == "" {
		return s
	}
	s = urlCredsRe.ReplaceAllString(s, "${1}"+redactedValue+"@")
	s = kvSecretRe.ReplaceAllString(s, "${1}="+redactedValue)
	return s
}

// SanitizeAttr redacta claves sensibles, secretos embebidos y trunca cadenas > 512 bytes respetando UTF-8.
func SanitizeAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Key == "" {
		return a
	}
	keyLower := strings.ToLower(a.Key)
	for _, tok := range sensitiveKeyTokens {
		if strings.Contains(keyLower, tok) {
			return slog.String(a.Key, redactedValue)
		}
	}

	val := a.Value.Resolve()
	switch val.Kind() {
	case slog.KindString:
		s := redactSensitiveText(val.String())
		if len(s) > maxStringBytes {
			return slog.String(a.Key, truncateUTF8(s, maxStringBytes))
		}
		if s != val.String() {
			return slog.String(a.Key, s)
		}
	case slog.KindGroup:
		attrs := val.Group()
		sanitized := make([]slog.Attr, len(attrs))
		for i, sub := range attrs {
			sanitized[i] = SanitizeAttr(nil, sub)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(sanitized...)}
	}
	return a
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	limit := maxBytes - len(truncSuffix)
	if limit <= 0 {
		return truncSuffix
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + truncSuffix
}

type safeHandler struct {
	next      slog.Handler
	level     slog.Level
	addTrace  bool
}

func (h *safeHandler) Enabled(_ context.Context, lvl slog.Level) bool {
	return lvl >= h.level
}

func (h *safeHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level < h.level {
		return nil
	}
	nr := slog.NewRecord(r.Time, r.Level, truncateUTF8(redactSensitiveText(r.Message), maxStringBytes), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		nr.AddAttrs(SanitizeAttr(nil, a))
		return true
	})
	if h.addTrace {
		if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
			nr.AddAttrs(
				slog.String("trace_id", sc.TraceID().String()),
				slog.String("span_id", sc.SpanID().String()),
			)
		}
	}
	return h.next.Handle(ctx, nr)
}

func (h *safeHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	sanitized := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		sanitized[i] = SanitizeAttr(nil, a)
	}
	return &safeHandler{
		next:     h.next.WithAttrs(sanitized),
		level:    h.level,
		addTrace: h.addTrace,
	}
}

func (h *safeHandler) WithGroup(name string) slog.Handler {
	return &safeHandler{
		next:     h.next.WithGroup(name),
		level:    h.level,
		addTrace: h.addTrace,
	}
}

// NewLogger crea un *slog.Logger JSON hacia w (default os.Stderr) correlacionado con trace_id/span_id
// y con redacción defensiva anti-PII/secretos. Cuando provider.LoggerProvider() está activo,
// enlaza también otelslog.NewHandler mediante slog.NewMultiHandler.
func NewLogger(w io.Writer, level slog.Level, provider *Provider) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	jsonBase := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: SanitizeAttr,
	})
	jsonHandler := &safeHandler{
		next:     jsonBase,
		level:    level,
		addTrace: true,
	}

	if provider != nil && provider.LoggerProvider() != nil {
		otelBase := otelslog.NewHandler(
			provider.ServiceName(),
			otelslog.WithLoggerProvider(provider.LoggerProvider()),
		)
		otelHandler := &safeHandler{
			next:     otelBase,
			level:    level,
			addTrace: false,
		}
		return slog.New(slog.NewMultiHandler(jsonHandler, otelHandler))
	}

	return slog.New(jsonHandler)
}
