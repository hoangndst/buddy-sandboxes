package adapters

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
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

func TestEmitTruncatesMalformedUTF8WithoutPanic(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Out: &output, Nonce: "n"}
	malformed := strings.Repeat(string([]byte{0x80}), (64<<10)+1)
	s.emit("message", object{"text": malformed})
	if !strings.Contains(output.String(), `"text":""`) || !strings.Contains(output.String(), `"truncated":true`) {
		t.Fatalf("malformed text was not safely truncated: %s", output.String())
	}
}

func TestEmitTruncatesAtUTF8Boundary(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Out: &output, Nonce: "n"}
	text := strings.Repeat("a", (64<<10)-1) + "€tail"
	s.emit("message", object{"text": text})
	_, eventJSON, ok := strings.Cut(output.String(), ":: ")
	if !ok {
		t.Fatalf("event prefix missing: %s", output.String())
	}
	var event struct {
		Data struct {
			Text      string `json:"text"`
			Truncated bool   `json:"truncated"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(eventJSON), &event); err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(event.Data.Text) || len(event.Data.Text) != (64<<10)-1 || !event.Data.Truncated {
		t.Fatalf("truncated text = %d bytes valid=%v truncated=%v",
			len(event.Data.Text), utf8.ValidString(event.Data.Text), event.Data.Truncated)
	}
}

func TestMalformedHarnessJSONEmitsWarning(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "codex", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte("{bad json}\n"))
	if !strings.Contains(output.String(), `"type":"warning"`) {
		t.Fatalf("malformed record did not produce warning: %s", output.String())
	}
}

func TestClaudeToolResultPreservesEmptyStringAndOmitsNil(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "claude-code", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte(`{"type":"assistant","message":{"content":[` +
		`{"type":"tool_result","tool_use_id":"empty","content":""},` +
		`{"type":"tool_result","tool_use_id":"nil","content":null}]}}` + "\n"))
	s.Flush()
	var emptyEvent, nilEvent string
	for _, line := range strings.Split(output.String(), "\n") {
		if strings.Contains(line, `"id":"empty"`) {
			emptyEvent = line
		}
		if strings.Contains(line, `"id":"nil"`) {
			nilEvent = line
		}
	}
	if !strings.Contains(emptyEvent, `"output":""`) {
		t.Fatalf("empty string tool output changed: %s", emptyEvent)
	}
	if strings.Contains(nilEvent, `"output"`) {
		t.Fatalf("nil tool output should be omitted: %s", nilEvent)
	}
}

func TestCodexEmptyTodoListUsesEmptyEntries(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "codex", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte(`{"type":"item.completed","item":{"id":"plan",` +
		`"type":"todo_list","items":[]}}` + "\n"))
	if !strings.Contains(output.String(), `"entries":[]`) {
		t.Fatalf("empty plan entries were not encoded as an array: %s", output.String())
	}
}

func TestCodexFileChangeAndTodoListEvents(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "codex", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte(`{"type":"item.completed","item":{"id":"files",` +
		`"type":"file_change","changes":[{"kind":"add","path":"new.go"}]}}` + "\n"))
	_, _ = s.Write([]byte(`{"type":"item.completed","item":{"id":"plan",` +
		`"type":"todo_list","items":[{"text":"Run tests","completed":true}]}}` + "\n"))
	got := output.String()
	fileEventFound := strings.Contains(got, `"type":"file_change"`) &&
		strings.Contains(got, `"path":"new.go"`) && strings.Contains(got, `"op":"create"`)
	if !fileEventFound {
		t.Fatalf("file change was not parsed: %s", got)
	}
	planEventFound := strings.Contains(got, `"type":"plan"`) &&
		strings.Contains(got, `"entries":[{"content":"Run tests","status":"completed"}]`)
	if !planEventFound {
		t.Fatalf("todo list was not parsed: %s", got)
	}
}

func TestCodexCommandFailureUsesNonzeroExitCode(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "codex", Out: &output, Nonce: "n"}
	_, _ = s.Write([]byte(`{"type":"item.completed","item":{"id":"command",` +
		`"type":"command_execution","status":"completed","exit_code":7}}` + "\n"))
	if !strings.Contains(output.String(), `"status":"failed"`) {
		t.Fatalf("nonzero command exit was not marked failed: %s", output.String())
	}
}

func TestHermesResumesAfterUnclosedReasoningBox(t *testing.T) {
	var output bytes.Buffer
	s := Stream{Harness: "hermes", Out: &output, Nonce: "n"}
	fixture := "┌─ Reasoning ─┐\n" + strings.Repeat("r", maxHermesReasoningBytes+1) + "\n" + finalAnswer + "\n"
	_, _ = s.Write([]byte(fixture))
	s.Flush()
	if got := s.ResponseText(); got != finalAnswer {
		t.Fatalf("ResponseText() = %q, want final answer", got)
	}
}

func TestBuddyEventsWithUnknownHarness(t *testing.T) {
	var out bytes.Buffer
	s := &Stream{Harness: "custom", Nonce: "nonce", Out: &out}
	records := `{"buddy_event":1,"type":"status","data":{"session_id":"session-1"}}
{"buddy_event":1,"type":"message","data":{"text":"hello "}}
{"buddy_event":1,"type":"message","data":{"text":"world"}}
{"buddy_event":1,"type":"tool_call","data":{"id":"call-1","input":{"command":"ls"}}}
{"buddy_event":1,"type":"unknown","data":{}}
`
	if _, err := s.Write([]byte(records)); err != nil {
		t.Fatal(err)
	}
	if s.Session != "session-1" || s.ResponseText() != "hello world" {
		t.Fatalf("session=%q response=%q", s.Session, s.ResponseText())
	}
	if !strings.Contains(out.String(), `"command":"ls"`) ||
		!strings.Contains(out.String(), "Skipped invalid Buddy event") {
		t.Fatalf("events=%s", &out)
	}
}

func TestBuddyRunningToolResetsResponseFallback(t *testing.T) {
	var out bytes.Buffer
	s := &Stream{Harness: "custom", Nonce: "nonce", Out: &out}
	records := `{"buddy_event":1,"type":"message","data":{"text":"progress"}}
{"buddy_event":1,"type":"tool_call","data":{"status":"running","id":"call-1"}}
{"buddy_event":1,"type":"message","data":{"text":"final "}}
{"buddy_event":1,"type":"message","data":{"text":"answer"}}
`
	if _, err := s.Write([]byte(records)); err != nil {
		t.Fatal(err)
	}
	if got, want := s.ResponseText(), "final answer"; got != want {
		t.Fatalf("ResponseText() = %q, want %q", got, want)
	}
}

func TestCustomHarnessPlainOutputFallback(t *testing.T) {
	s := &Stream{Harness: "custom", Nonce: "nonce", Out: &bytes.Buffer{}}
	_, _ = s.Write([]byte("plain result line\n"))
	s.Flush()
	if got, want := s.ResponseText(), "plain result line"; got != want {
		t.Fatalf("ResponseText() = %q, want %q", got, want)
	}
}

func TestCustomHarnessPortableMessageWinsPlainFallback(t *testing.T) {
	s := &Stream{Harness: "custom", Nonce: "nonce", Out: &bytes.Buffer{}}
	_, _ = s.Write([]byte("plain chatter\n"))
	_, _ = s.Write([]byte(`{"buddy_event":1,"type":"message","data":{"text":"portable answer"}}` + "\n"))
	if got, want := s.ResponseText(), "portable answer"; got != want {
		t.Fatalf("ResponseText() = %q, want %q", got, want)
	}
}

func TestCustomHarnessPortableEmptyMessageSuppressesPlainFallback(t *testing.T) {
	s := &Stream{Harness: "custom", Nonce: "nonce", Out: &bytes.Buffer{}}
	_, _ = s.Write([]byte("plain chatter\n"))
	_, _ = s.Write([]byte(`{"buddy_event":1,"type":"message","data":{"text":"","role":"assistant"}}` + "\n"))
	if got := s.ResponseText(); got != "" {
		t.Fatalf("ResponseText() = %q, want explicit empty portable response", got)
	}
}

func TestCustomHarnessJSONPlainOutputFallback(t *testing.T) {
	s := &Stream{Harness: "custom", Nonce: "nonce", Out: &bytes.Buffer{}}
	_, _ = s.Write([]byte(`{"answer":"ok"}` + "\n"))
	if got, want := s.ResponseText(), `{"answer":"ok"}`; got != want {
		t.Fatalf("ResponseText() = %q, want %q", got, want)
	}
}

func TestCustomHarnessPlainOutputFallbackIsBounded(t *testing.T) {
	s := &Stream{Harness: "custom", Nonce: "nonce", Out: &bytes.Buffer{}}
	_, _ = s.Write([]byte(strings.Repeat("x", 80<<10) + "\n"))
	s.Flush()
	if got := len(s.ResponseText()); got > 64<<10 {
		t.Fatalf("fallback length = %d, want at most 64 KiB", got)
	}
}
