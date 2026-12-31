package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestTracingMiddlewareDeferredLabelsAndSkipProbes(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer func() { _ = tp.Shutdown(context.Background()) }()

	mw := TracingMiddleware(tp.Tracer("test"), propagation.TraceContext{}, func(*http.Request) string {
		return "/api/v1/sandboxes/{name}"
	})
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, labels := LabelsForRequest(r.Context())
		labels.SandboxID = "sbx-1"
		labels.SandboxNamespace = "team-a"
		w.WriteHeader(http.StatusCreated)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}))

	// Probes must be skipped.
	for _, probe := range []string{"/healthz", "/readyz", "/livez", "/metrics"} {
		req := httptest.NewRequest(http.MethodGet, probe, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
	}
	if len(exporter.GetSpans()) != 0 {
		t.Fatalf("expected 0 spans for probe paths, got %d", len(exporter.GetSpans()))
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-1", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("expected 1 span, got %d", len(spans))
	}
	if spans[0].Name != "HTTP POST /api/v1/sandboxes/{name}" {
		t.Fatalf("span name = %q", spans[0].Name)
	}
	attrs := make(map[string]any, len(spans[0].Attributes))
	for _, kv := range spans[0].Attributes {
		attrs[string(kv.Key)] = kv.Value.AsInterface()
	}
	if attrs[AttrSandboxName] != "sbx-1" || attrs[AttrNamespace] != "team-a" || attrs["http.response.status_code"] != int64(201) {
		t.Fatalf("unexpected span attrs: %#v", attrs)
	}
}

func TestMetricsMiddlewareAndIsolatedRegistry(t *testing.T) {
	m := NewMetrics()
	SetDefaultMetrics(m)
	t.Cleanup(func() { SetDefaultMetrics(nil) })

	mw := m.HTTPMiddleware(func(*http.Request) string { return "/api/v1/tasks/{id}" })
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/task-123", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	customReq := httptest.NewRequest("CUSTOM_FOO", "/api/v1/tasks/task-456", nil)
	customRec := httptest.NewRecorder()
	handler.ServeHTTP(customRec, customReq)

	RecordReaperAction("delete_ephemeral", "ok")
	RecordSandboxTermination("OOMKilled", 137)
	RecordRunnerControl("/v1/exec", 25*time.Millisecond, nil)

	scrapeReq := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	scrapeRec := httptest.NewRecorder()
	m.Handler().ServeHTTP(scrapeRec, scrapeReq)
	body := scrapeRec.Body.String()

	for _, want := range []string{
		`buddy_http_requests_total{code="200",method="GET",route="/api/v1/tasks/{id}"} 1`,
		`buddy_http_requests_total{code="200",method="OTHER",route="/api/v1/tasks/{id}"} 1`,
		`buddy_sandbox_reaper_actions_total{action="delete_ephemeral",result="ok"} 1`,
		`buddy_sandbox_terminations_total{exit_code="137",reason="OOMKilled"} 1`,
		`buddy_runner_control_requests_total{endpoint="/v1/exec",result="ok"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing metric line %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, "CUSTOM_FOO") {
		t.Fatal("custom HTTP method leaked into Prometheus metrics labels")
	}
	if strings.Contains(body, "task-123") {
		t.Fatal("raw task ID leaked into Prometheus metrics labels")
	}
}
