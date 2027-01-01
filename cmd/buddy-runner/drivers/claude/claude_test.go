package claude

import (
	"bytes"
	"context"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

type mockProc struct {
	mu      sync.Mutex
	inBuf   bytes.Buffer
	outR    *io.PipeReader
	outW    *io.PipeWriter
	errR    *io.PipeReader
	errW    *io.PipeWriter
	killed  bool
	waitErr error
	args    []string
}

func newMockProc(args []string) *mockProc {
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	return &mockProc{outR: outR, outW: outW, errR: errR, errW: errW, args: args}
}

func (m *mockProc) Stdin() io.WriteCloser { return &syncWriteCloser{mu: &m.mu, buf: &m.inBuf} }
func (m *mockProc) Stdout() io.ReadCloser { return m.outR }
func (m *mockProc) Stderr() io.ReadCloser { return m.errR }
func (m *mockProc) Wait() error           { _ = m.outW.Close(); _ = m.errW.Close(); return m.waitErr }
func (m *mockProc) Kill() error           { m.mu.Lock(); m.killed = true; m.mu.Unlock(); return nil }
func (m *mockProc) stdinString() string   { m.mu.Lock(); defer m.mu.Unlock(); return m.inBuf.String() }

type syncWriteCloser struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (s *syncWriteCloser) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}
func (s *syncWriteCloser) Close() error { return nil }

func TestClaudeDriverContract(t *testing.T) {
	var proc *mockProc
	d := New(func(_ context.Context, _ string, args []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc(args)
		return proc, nil
	})
	ctx := context.Background()
	if err := d.Start(ctx, drivers.RunConfig{SessionID: "sess-123", WorkDir: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(proc.args, " "), "--resume sess-123") {
		t.Fatalf("expected --resume sess-123 in args, got %v", proc.args)
	}
	if err := d.SendPrompt(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	go func() {
		lines := []string{
			`{"type":"assistant","session_id":"sess-123","message":{"content":[` +
				`{"type":"thinking","thinking":"plan"},` +
				`{"type":"tool_use","id":"t1","name":"Bash","input":{"cmd":"ls"}}]}}`,
			`{"type":"tool_result","tool_use_id":"t1","content":"ok"}`,
			`{"type":"control_request","request_id":"req-1",` +
				`"request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"cmd":"ls"}}}`,
			`{"type":"control_request","request_id":"req-2",` +
				`"request":{"subtype":"elicitation","prompt":"which branch?"}}`,
			`{"type":"result","result":"done","usage":{"input_tokens":10}}`,
		}
		for _, l := range lines {
			_, _ = io.WriteString(proc.outW, l+"\n")
		}
		_ = proc.outW.Close()
	}()

	var got []drivers.Event
	for i := 0; i < 7; i++ {
		got = append(got, <-d.Events())
	}
	wantTypes := []string{
		drivers.EventReasoning,
		drivers.EventToolCall,
		drivers.EventToolResult,
		drivers.EventInputRequired,
		drivers.EventInputRequired,
		drivers.EventUsage,
		drivers.EventMessage,
	}
	for i, w := range wantTypes {
		if got[i].Type != w {
			t.Fatalf("event %d: want %s, got %s", i, w, got[i].Type)
		}
	}
	if got[3].Data["kind"] != "permission" || got[4].Data["kind"] != "elicitation" {
		t.Fatalf("unexpected input_required kinds: %+v / %+v", got[3].Data, got[4].Data)
	}
	if err := d.RespondInput(ctx, drivers.InputResponse{RequestID: "req-1", Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	eliResp := drivers.InputResponse{RequestID: "req-2", Answers: map[string]any{"branch": "main"}}
	if err := d.RespondInput(ctx, eliResp); err != nil {
		t.Fatal(err)
	}
	if err := d.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if d.SessionID() != "sess-123" {
		t.Fatalf("expected session sess-123, got %q", d.SessionID())
	}
	in := proc.stdinString()
	wants := []string{
		`"type":"control_response"`,
		`"subtype":"success"`,
		`"behavior":"allow"`,
		`"updatedInput":{"branch":"main"}`,
		`"subtype":"interrupt"`,
	}
	for _, want := range wants {
		if !strings.Contains(in, want) {
			t.Fatalf("expected %s in stdin, got %s", want, in)
		}
	}
	if !proc.killed {
		t.Fatal("expected cancel to kill subprocess")
	}
}

func TestClaudeSubagentLifecycle(t *testing.T) {
	d := New(nil)
	d.handleAssistant(map[string]any{
		"message": map[string]any{
			"content": []any{
				map[string]any{
					"type":  "tool_use",
					"id":    "sa-ok",
					"name":  "Task",
					"input": map[string]any{"description": "Audit ops.py"},
				},
			},
		},
	})
	start := <-d.Events()
	if start.Type != drivers.EventSubagent || start.Data["status"] != "running" || start.Data["task"] != "Audit ops.py" {
		t.Fatalf("unexpected subagent start event: %+v", start)
	}
	d.handleUser(map[string]any{
		"message": map[string]any{
			"content": []any{
				map[string]any{
					"type":        "tool_result",
					"tool_use_id": "sa-ok",
					"content":     "All edge cases covered",
					"is_error":    false,
				},
			},
		},
	})
	done := <-d.Events()
	if done.Type != drivers.EventSubagent ||
		done.Data["status"] != "completed" ||
		done.Data["response"] != "All edge cases covered" {
		t.Fatalf("unexpected subagent completed event: %+v", done)
	}

	d.handleAssistant(map[string]any{
		"message": map[string]any{
			"content": []any{
				map[string]any{
					"type":  "tool_use",
					"id":    "sa-err",
					"name":  "Task",
					"input": map[string]any{"description": "Broken subagent"},
				},
			},
		},
	})
	<-d.Events()
	d.handleUser(map[string]any{
		"message": map[string]any{
			"content": []any{
				map[string]any{
					"type":        "tool_result",
					"tool_use_id": "sa-err",
					"content":     "boom",
					"is_error":    true,
				},
			},
		},
	})
	failed := <-d.Events()
	if failed.Type != drivers.EventSubagent || failed.Data["status"] != "failed" || failed.Data["response"] != "boom" {
		t.Fatalf("unexpected subagent failed event: %+v", failed)
	}
}

func TestClaudeSplitMCPToolNameAndEventFields(t *testing.T) {
	srv, tool, ok := splitMCPToolName("mcp__buddy_platform__call_tool")
	if !ok || srv != "buddy_platform" || tool != "call_tool" {
		t.Fatalf("unexpected split: server=%q tool=%q ok=%v", srv, tool, ok)
	}
	if _, _, ok := splitMCPToolName("Bash"); ok {
		t.Fatal("expected non-mcp tool name to return ok=false")
	}
	if _, _, ok := splitMCPToolName("mcp__broken"); ok {
		t.Fatal("expected malformed mcp tool name to return ok=false")
	}

	d := New(nil)
	d.handleAssistant(map[string]any{
		"message": map[string]any{
			"content": []any{
				map[string]any{
					"type":  "tool_use",
					"id":    "mcp-1",
					"name":  "mcp__github__list_issues",
					"input": map[string]any{"state": "open"},
				},
			},
		},
	})
	ev := <-d.Events()
	if ev.Type != drivers.EventToolCall || ev.Data["server"] != "github" || ev.Data["tool"] != "list_issues" {
		t.Fatalf("expected server/tool populated on mcp tool_call, got %+v", ev)
	}
}
