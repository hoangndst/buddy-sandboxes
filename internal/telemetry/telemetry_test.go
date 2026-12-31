package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

func TestInitNoopWhenEndpointUnset(t *testing.T) {
	t.Setenv(EnvOTLPEndpoint, "")
	t.Setenv(EnvServiceName, "")

	cfg := LoadConfigFromEnv("buddy-api")
	if cfg.Enabled() {
		t.Fatal("expected telemetry disabled when OTLP endpoint is unset")
	}
	shutdown, err := Init(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	// Verify W3C propagator is still installed when exporting is disabled.
	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx, span := tp.Tracer("test").Start(context.Background(), "op")
	defer span.End()

	headers := http.Header{}
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(headers))
	if headers.Get("Traceparent") == "" {
		t.Fatal("expected Traceparent header to be injected")
	}
	extracted := otel.GetTextMapPropagator().Extract(context.Background(), propagation.HeaderCarrier(headers))
	if got := trace.SpanContextFromContext(extracted).TraceID(); got != span.SpanContext().TraceID() {
		t.Fatalf("extracted trace_id = %s, want %s", got, span.SpanContext().TraceID())
	}
}

func TestLogHandlerInjectsTraceAndRedactsSecrets(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, Config{LogFormat: "json", LogLevel: "info"})

	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx, span := tp.Tracer("test").Start(context.Background(), "op")
	wantTraceID := span.SpanContext().TraceID().String()
	wantSpanID := span.SpanContext().SpanID().String()
	defer span.End()

	logger.With("Authorization", "Bearer super-secret").
		InfoContext(ctx, "request handled",
			slog.Group("nested",
				slog.String("api_key", "sk-secret"),
				slog.String("safe", "ok"),
			),
		)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal log line %q: %v", buf.String(), err)
	}
	if entry["trace_id"] != wantTraceID {
		t.Fatalf("trace_id = %v, want %s", entry["trace_id"], wantTraceID)
	}
	if entry["span_id"] != wantSpanID {
		t.Fatalf("span_id = %v, want %s", entry["span_id"], wantSpanID)
	}
	if entry["Authorization"] != redactedValue {
		t.Fatalf("Authorization = %v, want %s", entry["Authorization"], redactedValue)
	}
	nested, ok := entry["nested"].(map[string]any)
	if !ok {
		t.Fatalf("expected nested group, got %#v", entry["nested"])
	}
	if nested["api_key"] != redactedValue {
		t.Fatalf("nested.api_key = %v, want %s", nested["api_key"], redactedValue)
	}
	if nested["safe"] != "ok" {
		t.Fatalf("nested.safe = %v, want ok", nested["safe"])
	}
}

func TestInitShutdownRespectsContextDeadline(t *testing.T) {
	cfg := Config{
		ServiceName:      "test-svc",
		OTLPEndpoint:     "127.0.0.1:4317",
		OTLPInsecure:     true,
		TracesSamplerArg: 1.0,
	}
	shutdown, err := Init(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_ = shutdown(ctx)
}

func TestConfigDisableFlags(t *testing.T) {
	t.Setenv(EnvOTLPEndpoint, "http://collector:4317")
	t.Setenv(EnvSDKDisabled, "true")
	t.Setenv(EnvTracesExporter, "")
	if LoadConfigFromEnv("buddy-api").Enabled() {
		t.Fatal("expected OTEL_SDK_DISABLED=true to disable telemetry")
	}

	t.Setenv(EnvSDKDisabled, "false")
	t.Setenv(EnvTracesExporter, "none")
	if LoadConfigFromEnv("buddy-api").Enabled() {
		t.Fatal("expected OTEL_TRACES_EXPORTER=none to disable telemetry")
	}
}

func TestLogHandlerWithGroupRedactsGroupAttrs(t *testing.T) {
	var buf bytes.Buffer
	handler := NewLogHandler(slog.NewJSONHandler(&buf, nil))
	slog.New(handler).Info("grp", slog.Group("auth", slog.String("token", "secret"), slog.String("mode", "bearer")))
	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	auth := entry["auth"].(map[string]any)
	if auth["token"] != redactedValue || auth["mode"] != "bearer" {
		t.Fatalf("unexpected group attrs: %#v", auth)
	}
}
