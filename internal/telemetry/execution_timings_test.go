package telemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestExecutionTimingsRollupAndDrain(t *testing.T) {
	const (
		ns     = "buddy-ns"
		sbx    = "sbx-1"
		execID = "exec-rollup-1"
		exec2  = "exec-rollup-2"
	)

	BindSandboxExecution(ns, sbx, execID)
	// Concurrent LLM + tool recording across goroutines.
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			RecordSandboxLLMDuration(ns, sbx, 25*time.Millisecond)
		}()
		go func() {
			defer wg.Done()
			RecordExecutionToolDuration(execID, 15*time.Millisecond)
		}()
	}
	wg.Wait()

	// Rebind sandbox to a newer execution; unbinding the older ID must not clear it.
	BindSandboxExecution(ns, sbx, exec2)
	UnbindSandboxExecution(ns, sbx, execID)
	RecordSandboxLLMDuration(ns, sbx, 40*time.Millisecond)
	UnbindSandboxExecution(ns, sbx, exec2)

	llmMS, toolMS := DrainExecutionTimings(execID)
	if llmMS == nil || *llmMS != 250 {
		t.Fatalf("execID llmMS = %v, want 250", llmMS)
	}
	if toolMS == nil || *toolMS != 150 {
		t.Fatalf("execID toolMS = %v, want 150", toolMS)
	}
	// Second drain must return nil (entry deleted).
	if llm2, tool2 := DrainExecutionTimings(execID); llm2 != nil || tool2 != nil {
		t.Fatalf("expected drained entry to be cleared, got %v, %v", llm2, tool2)
	}

	llm2, tool2 := DrainExecutionTimings(exec2)
	if llm2 == nil || *llm2 != 40 || tool2 != nil {
		t.Fatalf("exec2 = (%v, %v), want (40, nil)", llm2, tool2)
	}
}

func TestGenAIMetricsAndToolCardinality(t *testing.T) {
	m := NewMetrics()
	SetDefaultMetrics(m)
	defer SetDefaultMetrics(nil)

	RecordGenAITokenUsage("openai", "gpt-5", "input", 120)
	RecordGenAITokenUsage("openai", "gpt-5", "output", 45)
	RecordGenAITokenUsage("openai", "gpt-5", "cache_read", 0)
	RecordGenAIInvokeDuration("succeeded", 1500*time.Millisecond)
	RecordToolExecution("platform_mcp", "search_tools", 50*time.Millisecond, nil)
	RecordToolExecution("connector", "custom-user-connector-12345", 80*time.Millisecond, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	m.Handler().ServeHTTP(rec, req)
	body := rec.Body.String()

	if !strings.Contains(body, `gen_ai_client_token_usage_total{model="gpt-5",provider="openai",token_type="input"} 120`) {
		t.Fatalf("missing input token counter in:\n%s", body)
	}
	if !strings.Contains(body, `gen_ai_client_token_usage_total{model="gpt-5",provider="openai",token_type="output"} 45`) {
		t.Fatalf("missing output token counter in:\n%s", body)
	}
	if strings.Contains(body, `token_type="cache_read"`) {
		t.Fatalf("expected zero cache_read count not to emit series:\n%s", body)
	}
	if !strings.Contains(body, `gen_ai_invoke_agent_duration_seconds_count{result="succeeded"} 1`) {
		t.Fatalf("missing invoke agent duration histogram in:\n%s", body)
	}
	if !strings.Contains(body, `tool="search_tools"`) {
		t.Fatalf("expected platform_mcp tool name to be preserved:\n%s", body)
	}
	if strings.Contains(body, "custom-user-connector-12345") {
		t.Fatalf("expected external connector name to be bucketed:\n%s", body)
	}
	if !strings.Contains(body, `source="connector",tool="external"`) {
		t.Fatalf("expected external tool bucket label:\n%s", body)
	}
}

func TestLogHandlerWithGroupKeepsTraceTopLevel(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, Config{LogFormat: "json", LogLevel: "info"}).
		WithGroup("req").
		With("api_key", "sk-secret", "path", "/v1/tasks")

	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx, span := tp.Tracer("test").Start(context.Background(), "op")
	wantTraceID := span.SpanContext().TraceID().String()
	wantSpanID := span.SpanContext().SpanID().String()
	defer span.End()

	logger.InfoContext(ctx, "handled", "status", 200)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal %q: %v", buf.String(), err)
	}
	if entry["trace_id"] != wantTraceID || entry["span_id"] != wantSpanID {
		t.Fatalf("expected top-level trace_id/span_id, got %#v", entry)
	}
	reqGroup, ok := entry["req"].(map[string]any)
	if !ok {
		t.Fatalf("expected req group, got %#v", entry["req"])
	}
	if reqGroup["api_key"] != redactedValue {
		t.Fatalf("expected redacted api_key in group, got %#v", reqGroup["api_key"])
	}
	if reqGroup["path"] != "/v1/tasks" || reqGroup["status"] != float64(200) {
		t.Fatalf("unexpected group fields: %#v", reqGroup)
	}
}
