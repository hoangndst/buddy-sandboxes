package gateway

import (
	"testing"

	"go.opentelemetry.io/otel/attribute"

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
