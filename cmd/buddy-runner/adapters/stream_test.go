package adapters

import (
	"bytes"
	"strings"
	"testing"
)

const finalAnswer = "final answer"

func TestHarnessRecords(t *testing.T) {
	const expectedAnswer = "answer"
	for harness, line := range map[string]string{
		"codex":       `{"type":"item.completed","item":{"id":"a","type":"agent_message","text":"` + expectedAnswer + `"}}`,
		"opencode":    `{"type":"text","part":{"text":"` + expectedAnswer + `"}}`,
		"claude-code": `{"type":"assistant","message":{"content":[{"type":"text","text":"` + expectedAnswer + `"}]}}`,
		"hermes":      expectedAnswer,
	} {
		t.Run(harness, func(t *testing.T) {
			var output bytes.Buffer
			s := Stream{Harness: harness, Out: &output, Nonce: "n"}
			for _, b := range []byte(line) {
				_, _ = s.Write([]byte{b})
			}
			s.Flush()
			gotMessage := strings.Contains(output.String(), `"type":"message"`)
			if s.ResponseText() != expectedAnswer || !strings.HasPrefix(output.String(), "::buddy-event:n:: ") || !gotMessage {
				t.Fatalf("%q %q", output.String(), s.ResponseText())
			}
		})
	}
}

func TestResponseTextUsesFinalAssistantMessageAfterTool(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "codex", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte(`{"type":"item.completed","item":{"id":"before",` +
		`"type":"agent_message","text":"intermediate"}}` + "\n"))
	_, _ = s.Write([]byte(`{"type":"item.started","item":{"id":"tool","type":"command_execution","command":"ls"}}` + "\n"))
	_, _ = s.Write([]byte(`{"type":"item.completed","item":{"id":"after",` +
		`"type":"agent_message","text":"` + finalAnswer + `"}}` + "\n"))
	s.Flush()
	if got := s.ResponseText(); got != finalAnswer {
		t.Fatalf("ResponseText() = %q, want final answer", got)
	}
}

func TestClaudeResultReplacesIntermediateAssistantText(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "claude-code", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte(`{"type":"assistant","message":{"content":[{"type":"text",` +
		`"text":"intermediate"}]}}` + "\n"))
	_, _ = s.Write([]byte(`{"type":"result","result":"` + finalAnswer + `"}` + "\n"))
	s.Flush()
	if got := s.ResponseText(); got != finalAnswer {
		t.Fatalf("ResponseText() = %q, want final answer", got)
	}
}

func TestToolResultWithoutNameOmitsKind(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "claude-code", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte(`{"type":"assistant","message":{"content":[` +
		`{"type":"tool_result","tool_use_id":"tool-1","content":"done"}]}}` + "\n"))
	s.Flush()
	if strings.Contains(output.String(), `"kind":"other"`) {
		t.Fatalf("tool result should not overwrite tool kind: %s", output.String())
	}
}

func TestHermesRemovesReasoningBoxAndScannerBanner(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "hermes", Out: &output, Nonce: "n"}
	fixture := `┌─ Reasoning ─┐
private reasoning
└─────────────┘
⚠ tirith security scanner detected a risky command
` + finalAnswer + `
`
	_, _ = s.Write([]byte(fixture))
	s.Flush()
	if got := s.ResponseText(); got != "final answer" {
		t.Fatalf("ResponseText() = %q, want final answer", got)
	}
	gotEvents := output.String()
	if strings.Contains(gotEvents, "private reasoning") ||
		strings.Contains(gotEvents, "tirith security scanner") {
		t.Fatalf("Hermes banner leaked into events: %s", output.String())
	}
}

func TestOpenCodeUsageIsCumulative(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "opencode", Out: &output, Nonce: "n"}
	for _, line := range []string{
		`{"type":"step_finish","part":{"tokens":{"input":10,"output":2,"cache":{"read":1}}}}`,
		`{"type":"step_finish","part":{"tokens":{"input":5,"output":3,"cache":{"read":4}}}}`,
	} {
		_, _ = s.Write([]byte(line + "\n"))
	}
	s.Flush()
	gotUsage := output.String()
	if !strings.Contains(gotUsage, `"inputTokens":15`) ||
		!strings.Contains(gotUsage, `"outputTokens":5`) ||
		!strings.Contains(gotUsage, `"cachedTokens":5`) {
		t.Fatalf("expected cumulative usage totals: %s", output.String())
	}
}

func TestCodexCapturesToolReasoningSessionAndOversizeWarning(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "codex", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte(`{"type":"thread.started","thread_id":"session-123"}` + "\n"))
	_, _ = s.Write([]byte(`{"type":"item.completed","item":{"id":"r1",` +
		`"type":"reasoning","text":"checking the project"}}` + "\n"))
	_, _ = s.Write([]byte(`{"type":"item.started","item":{"id":"t1",` +
		`"type":"command_execution","command":"go test ./..."}}` + "\n"))
	_, _ = s.Write(bytes.Repeat([]byte("x"), (512<<10)+1))
	s.Flush()

	gotEvents := output.String()
	for _, expected := range []string{`"type":"reasoning"`, `"type":"tool_call"`, `"type":"warning"`} {
		if !strings.Contains(gotEvents, expected) {
			t.Fatalf("missing %s in events: %s", expected, gotEvents)
		}
	}
	if s.Session != "session-123" {
		t.Fatalf("Session = %q, want session-123", s.Session)
	}
}
