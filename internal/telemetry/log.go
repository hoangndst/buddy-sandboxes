package telemetry

import (
	"context"
	"io"
	"log/slog"
	"strings"

	"go.opentelemetry.io/otel/trace"
)

const (
	redactedValue = "[REDACTED]"
	levelError    = "error"
)

var redactedKeys = map[string]struct{}{
	"authorization": {},
	"cookie":        {},
	"set-cookie":    {},
	"token":         {},
	"access_token":  {},
	"refresh_token": {},
	"id_token":      {},
	"secret":        {},
	"client_secret": {},
	"password":      {},
	"api_key":       {},
	"apikey":        {},
	"x-api-key":     {},
	"credential":    {},
	"private_key":   {},
	"hmac_secret":   {},
}

// NewLogger constructs a structured slog.Logger configured from cfg with
// automatic trace_id/span_id injection and sensitive key redaction.
func NewLogger(w io.Writer, cfg Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: parseSlogLevel(cfg.LogLevel)}
	var base slog.Handler
	if cfg.LogFormat == "text" {
		base = slog.NewTextHandler(w, opts)
	} else {
		base = slog.NewJSONHandler(w, opts)
	}
	return slog.New(NewLogHandler(base))
}

func parseSlogLevel(raw string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case levelError:
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// LogHandler wraps an slog.Handler to inject valid trace_id/span_id fields from
// context at the top level and redact known sensitive attribute keys.
type LogHandler struct {
	next       slog.Handler
	groups     []string
	groupAttrs []slog.Attr
}

// NewLogHandler wraps next with trace correlation and sensitive key redaction.
func NewLogHandler(next slog.Handler) *LogHandler {
	return &LogHandler{next: next}
}

// Enabled implements slog.Handler.
func (h *LogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

// Handle implements slog.Handler.
func (h *LogHandler) Handle(ctx context.Context, record slog.Record) error {
	cleaned := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		cleaned.AddAttrs(
			slog.String("trace_id", sc.TraceID().String()),
			slog.String("span_id", sc.SpanID().String()),
		)
	}
	var attrs []slog.Attr
	if len(h.groupAttrs) > 0 {
		attrs = append(attrs, h.groupAttrs...)
	}
	record.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, redactAttr(a))
		return true
	})
	if len(h.groups) > 0 && len(attrs) > 0 {
		cleaned.AddAttrs(nestGroups(h.groups, attrs))
	} else {
		cleaned.AddAttrs(attrs...)
	}
	return h.next.Handle(ctx, cleaned)
}

// WithAttrs implements slog.Handler.
func (h *LogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	redacted := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		redacted[i] = redactAttr(a)
	}
	if len(h.groups) > 0 {
		merged := make([]slog.Attr, 0, len(h.groupAttrs)+len(redacted))
		merged = append(merged, h.groupAttrs...)
		merged = append(merged, redacted...)
		return &LogHandler{next: h.next, groups: h.groups, groupAttrs: merged}
	}
	return &LogHandler{next: h.next.WithAttrs(redacted)}
}

// WithGroup implements slog.Handler.
func (h *LogHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	nextGroups := make([]string, len(h.groups)+1)
	copy(nextGroups, h.groups)
	nextGroups[len(h.groups)] = name
	return &LogHandler{next: h.next, groups: nextGroups, groupAttrs: h.groupAttrs}
}

func nestGroups(groups []string, attrs []slog.Attr) slog.Attr {
	vals := make([]any, len(attrs))
	for i, a := range attrs {
		vals[i] = a
	}
	nested := slog.Group(groups[len(groups)-1], vals...)
	for i := len(groups) - 2; i >= 0; i-- {
		nested = slog.Group(groups[i], nested)
	}
	return nested
}

func redactAttr(a slog.Attr) slog.Attr {
	if a.Value.Kind() == slog.KindGroup {
		group := a.Value.Group()
		cleaned := make([]slog.Attr, len(group))
		for i, item := range group {
			cleaned[i] = redactAttr(item)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(cleaned...)}
	}
	if _, ok := redactedKeys[strings.ToLower(strings.TrimSpace(a.Key))]; ok {
		return slog.String(a.Key, redactedValue)
	}
	return a
}
