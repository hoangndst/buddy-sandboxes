package gateway

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
)

func TestGenAIChatSpanAttrs(t *testing.T) {
	session := &credentialSession{
		key: credentialSessionKey{
			namespace: "buddy-ns",
			sandbox:   "sbx-1",
		},
		taskID:      "task-123",
		executionID: "exec-456",
	}

	got := make(map[string]string)
	for _, kv := range genAIChatSpanAttrs("openai", "gpt-5", session) {
		got[string(kv.Key)] = kv.Value.AsString()
	}

	want := map[string]string{
		telemetry.AttrGenAIOperationName: "chat",
		telemetry.AttrGenAIProviderName:  "openai",
		telemetry.AttrGenAIRequestModel:  "gpt-5",
		telemetry.AttrNamespace:          "buddy-ns",
		telemetry.AttrSandboxName:        "sbx-1",
		telemetry.AttrTaskID:             "task-123",
		telemetry.AttrExecutionID:        "exec-456",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d attrs (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("attr %s = %q, want %q", k, got[k], v)
		}
	}

	nilAttrs := genAIChatSpanAttrs("anthropic", "claude-sonnet", nil)
	if len(nilAttrs) != 3 {
		t.Fatalf("nil session produced %d attrs, want 3: %v", len(nilAttrs), nilAttrs)
	}
	set := attribute.NewSet(nilAttrs...)
	if v, ok := set.Value(attribute.Key(telemetry.AttrGenAIProviderName)); !ok || v.AsString() != "anthropic" {
		t.Errorf("unexpected provider attr: %v, ok=%v", v, ok)
	}
}

func TestIsOpenAIInferenceRequest(t *testing.T) {
	tests := []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodGet, "/models", false},
		{http.MethodDelete, "/responses/resp_1", false},
		{http.MethodPost, "/embeddings", false},
		{http.MethodPost, "/moderations", false},
		{http.MethodPost, openAIChatSubpath, true},
		{http.MethodPost, openAIResponsesSubpath, true},
		{http.MethodPost, openAICompletionsSubpath, true},
	}
	for _, tt := range tests {
		if got := isOpenAIInferenceRequest(tt.method, tt.path); got != tt.want {
			t.Errorf("isOpenAIInferenceRequest(%q, %q) = %v, want %v", tt.method, tt.path, got, tt.want)
		}
	}
}

func TestOpenAIProxyGenAISpanGating(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prevTP)

	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session

	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte{'x'}, 32),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodGet {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"data":[{"id":"gpt-5"}]}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"chatcmpl-1","usage":{"prompt_tokens":10,"completion_tokens":5}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	base := strings.TrimSuffix(providerOpenAIBasePrefix, "/")
	telemetry.BindSandboxExecution(session.key.namespace, session.key.sandbox, session.executionID)
	defer telemetry.UnbindSandboxExecution(session.key.namespace, session.key.sandbox, session.executionID)

	// GET /models must not emit gen_ai.chat spans or record LLM duration.
	getReq := httptest.NewRequest(http.MethodGet, base+"/models", nil)
	getReq = withTestProviderContext(getReq, session, "test-key")
	getRec := httptest.NewRecorder()
	handler.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /models status = %d, want 200: %s", getRec.Code, getRec.Body.String())
	}
	if spans := recorder.Ended(); len(spans) != 0 {
		t.Fatalf("GET /models emitted %d spans, want 0", len(spans))
	}
	if llmMS, _ := telemetry.DrainExecutionTimings(session.executionID); llmMS != nil {
		t.Fatalf("GET /models recorded llm duration %d ms, want nil", *llmMS)
	}

	// POST /chat/completions must emit exactly one gen_ai.chat span.
	postReq := httptest.NewRequest(
		http.MethodPost,
		base+openAIChatSubpath,
		strings.NewReader(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`),
	)
	postReq.Header.Set("Content-Type", "application/json")
	postReq = withTestProviderContext(postReq, session, "test-key")
	postRec := httptest.NewRecorder()
	handler.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusOK {
		t.Fatalf("POST /chat/completions status = %d, want 200: %s", postRec.Code, postRec.Body.String())
	}
	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("POST /chat/completions emitted %d spans, want 1", len(spans))
	}
	if spans[0].Name() != telemetry.SpanGenAIChat {
		t.Fatalf("span name = %q, want %q", spans[0].Name(), telemetry.SpanGenAIChat)
	}
}
