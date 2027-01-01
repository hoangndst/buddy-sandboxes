package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

type mockProc struct {
	mu    sync.Mutex
	inBuf bytes.Buffer
	outR  *io.PipeReader
	outW  *io.PipeWriter
	errR  *io.PipeReader
	errW  *io.PipeWriter
	onIn  func(line string)
}

func newMockProc(onIn func(line string)) *mockProc {
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	return &mockProc{outR: outR, outW: outW, errR: errR, errW: errW, onIn: onIn}
}

func (m *mockProc) Stdin() io.WriteCloser {
	return &syncWriteCloser{mu: &m.mu, buf: &m.inBuf, onIn: m.onIn}
}
func (m *mockProc) Stdout() io.ReadCloser { return m.outR }
func (m *mockProc) Stderr() io.ReadCloser { return m.errR }
func (m *mockProc) Wait() error           { _ = m.outW.Close(); _ = m.errW.Close(); return nil }
func (m *mockProc) Kill() error           { return nil }
func (m *mockProc) stdinString() string   { m.mu.Lock(); defer m.mu.Unlock(); return m.inBuf.String() }

type syncWriteCloser struct {
	mu   *sync.Mutex
	buf  *bytes.Buffer
	onIn func(line string)
}

func (s *syncWriteCloser) Write(p []byte) (int, error) {
	s.mu.Lock()
	n, err := s.buf.Write(p)
	cb := s.onIn
	s.mu.Unlock()
	if cb != nil {
		for _, line := range strings.Split(strings.TrimSpace(string(p)), "\n") {
			if line != "" {
				cb(line)
			}
		}
	}
	return n, err
}

func (s *syncWriteCloser) Close() error { return nil }

func TestCodexDriverContractAndHandshake(t *testing.T) {
	var proc *mockProc
	var rpcOrder []string
	var orderMu sync.Mutex

	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc(func(line string) {
			var req map[string]any
			if json.Unmarshal([]byte(line), &req) != nil {
				return
			}
			method, _ := req["method"].(string)
			orderMu.Lock()
			rpcOrder = append(rpcOrder, method)
			orderMu.Unlock()
			id := req["id"]
			switch method {
			case rpcMethodInitialize:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"serverInfo":{}}}`+"\n", id)
				}()
			case "thread/resume":
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"threadId":"thr-9"}}`+"\n", id)
				}()
			}
		})
		return proc, nil
	})
	ctx := context.Background()
	if err := d.Start(ctx, drivers.RunConfig{SessionID: "thr-9", WorkDir: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	if d.SessionID() != "thr-9" {
		t.Fatalf("expected synchronous SessionID thr-9 after Start, got %q", d.SessionID())
	}
	orderMu.Lock()
	gotOrder := strings.Join(rpcOrder, ",")
	orderMu.Unlock()
	if gotOrder != "initialize,initialized,thread/resume" {
		t.Fatalf("expected handshake order initialize,initialized,thread/resume, got %s", gotOrder)
	}

	if err := d.SendPrompt(ctx, "fix tests"); err != nil {
		t.Fatal(err)
	}
	go func() {
		lines := []string{
			`{"jsonrpc":"2.0","method":"turn/plan/updated","params":{"steps":[]}}`,
			`{"jsonrpc":"2.0","method":"item/commandExecution/begin","params":{"command":"go test"}}`,
			`{"jsonrpc":"2.0","method":"item/commandExecution/outputDelta","params":{"delta":"PASS"}}`,
			`{"jsonrpc":"2.0","method":"item/commandExecution/end","params":{"exitCode":0}}`,
			`{"jsonrpc":"2.0","id":"apr-1","method":"item/commandExecution/requestApproval","params":{"command":"rm"}}`,
			`{"jsonrpc":"2.0","id":"eli-1","method":"elicitation/create","params":{"prompt":"select target"}}`,
		}
		for _, l := range lines {
			_, _ = io.WriteString(proc.outW, l+"\n")
		}
		_ = proc.outW.Close()
	}()

	wantTypes := []string{
		drivers.EventPlan,
		drivers.EventToolCall,
		drivers.EventToolResult,
		drivers.EventToolResult,
		drivers.EventInputRequired,
		drivers.EventInputRequired,
	}
	for i, w := range wantTypes {
		ev := <-d.Events()
		if ev.Type != w {
			t.Fatalf("event %d: want %s, got %s", i, w, ev.Type)
		}
		if i == 2 && ev.Data["delta"] != true {
			t.Fatalf("expected delta=true on outputDelta, got %+v", ev.Data)
		}
	}
	if err := d.RespondInput(ctx, drivers.InputResponse{RequestID: "apr-1", Decision: "deny"}); err != nil {
		t.Fatal(err)
	}
	eliResp := drivers.InputResponse{RequestID: "eli-1", Answers: map[string]any{"target": "linux"}}
	if err := d.RespondInput(ctx, eliResp); err != nil {
		t.Fatal(err)
	}
	if err := d.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	in := proc.stdinString()
	wants := []string{
		`"initialize"`,
		`"initialized"`,
		`"thread/resume"`,
		`"turn/start"`,
		`"id":"apr-1"`,
		`"decision":"decline"`,
		`"target":"linux"`,
		`"turn/interrupt"`,
	}
	for _, want := range wants {
		if !strings.Contains(in, want) {
			t.Fatalf("expected %s in stdin, got %s", want, in)
		}
	}
	if strings.Contains(in, `"decision":""`) {
		t.Fatalf("expected empty decision to be omitted on elicitation response, got %s", in)
	}
}

func TestCodexApproveMappingAndAgentMessageDeltaAndTurnError(t *testing.T) {
	var proc *mockProc
	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc(func(line string) {
			var req map[string]any
			if json.Unmarshal([]byte(line), &req) != nil {
				return
			}
			method, _ := req["method"].(string)
			switch method {
			case rpcMethodInitialize:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{}}`+"\n", req["id"])
				}()
			case rpcMethodThreadStart:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"thread":{"id":"thr-obj-1"}}}`+"\n", req["id"])
				}()
			case "turn/start":
				go func() {
					_, _ = fmt.Fprintf(proc.outW,
						`{"jsonrpc":"2.0","id":%v,"error":{"code":-32001,"message":"rate limited"}}`+"\n", req["id"])
				}()
			}
		})
		return proc, nil
	})
	ctx := context.Background()
	if err := d.Start(ctx, drivers.RunConfig{WorkDir: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	if d.SessionID() != "thr-obj-1" {
		t.Fatalf("expected thread.id thr-obj-1, got %q", d.SessionID())
	}
	if err := d.RespondInput(ctx, drivers.InputResponse{RequestID: "a1", Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(proc.stdinString(), `"decision":"accept"`) {
		t.Fatalf("expected approve mapped to accept, got %s", proc.stdinString())
	}
	go func() {
		_, _ = io.WriteString(proc.outW,
			`{"jsonrpc":"2.0","method":"item/agentMessage/delta","params":{"delta":"hi there"}}`+"\n")
		_, _ = io.WriteString(proc.outW,
			`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{"type":"agentMessage","text":"final reply"}}}`+"\n")
	}()
	ev1 := <-d.Events()
	ev2 := <-d.Events()
	if ev1.Type != drivers.EventMessage || ev1.Data["text"] != "hi there" {
		t.Fatalf("expected delta mapped to text, got %+v", ev1)
	}
	if ev2.Type != drivers.EventMessage || ev2.Data["text"] != "final reply" || ev2.Data["final"] != true {
		t.Fatalf("expected item/completed final message, got %+v", ev2)
	}
	if err := d.SendPrompt(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	evErr := <-d.Events()
	evStat := <-d.Events()
	if evErr.Type != drivers.EventError || evStat.Type != drivers.EventStatus || evStat.Data["phase"] != "failed" {
		t.Fatalf("expected EventError then failed status on turn/start error, got %+v and %+v", evErr, evStat)
	}
	_ = proc.outW.Close()
	_ = d.Close()
}

func startMockCodexForItems(t *testing.T) (*Driver, *mockProc) {
	t.Helper()
	var proc *mockProc
	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc(func(line string) {
			var req map[string]any
			if json.Unmarshal([]byte(line), &req) != nil {
				return
			}
			method, _ := req["method"].(string)
			switch method {
			case rpcMethodInitialize:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{}}`+"\n", req["id"])
				}()
			case rpcMethodThreadStart:
				go func() {
					_, _ = fmt.Fprintf(
						proc.outW,
						`{"jsonrpc":"2.0","id":%v,"result":{"thread":{"id":"thr-mcp-1"}}}`+"\n",
						req["id"],
					)
				}()
			}
		})
		return proc, nil
	})
	if err := d.Start(context.Background(), drivers.RunConfig{WorkDir: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	return d, proc
}

func assertEventFields(t *testing.T, ev drivers.Event, wantType string, want map[string]any) {
	t.Helper()
	if ev.Type != wantType {
		t.Fatalf("event type = %q, want %q (data=%+v)", ev.Type, wantType, ev.Data)
	}
	for k, v := range want {
		if ev.Data[k] != v {
			t.Fatalf("event %s field %q = %#v, want %#v (data=%+v)", wantType, k, ev.Data[k], v, ev.Data)
		}
	}
}

func TestCodexMCPAndCustomToolCallLifecycle(t *testing.T) {
	d, proc := startMockCodexForItems(t)
	lines := []string{
		// Malformed payloads must not panic or emit events.
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":"not-an-object"}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{}}`,
		// mcpToolCall success.
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{` +
			`"id":"mcp-1","type":"mcpToolCall","server":"buddy_platform",` +
			`"tool":"search_tools","arguments":{"query":"docs"}}}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{` +
			`"id":"mcp-1","type":"mcpToolCall","server":"buddy_platform",` +
			`"tool":"search_tools","arguments":{"query":"docs"},` +
			`"result":{"content":[{"type":"text","text":"ok"}]},"status":"completed"}}}`,
		// mcpToolCall failure via error field.
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{` +
			`"id":"mcp-2","type":"mcpToolCall","server":"github",` +
			`"tool":"delete_repo","error":{"message":"denied"},"status":"completed"}}}`,
		// mcpToolCall failure via result.isError.
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{` +
			`"id":"mcp-3","type":"mcpToolCall","server":"grafana",` +
			`"tool":"ask_assistant",` +
			`"result":{"isError":true,"content":[{"type":"text","text":"bad args"}]},` +
			`"status":"completed"}}}`,
		// dynamicToolCall start and failed outcome.
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{` +
			`"id":"dt-1","type":"dynamicToolCall","tool":"lookup_issue",` +
			`"arguments":{"id":"42"}}}}`,
		`{"jsonrpc":"2.0","method":"item/completed","params":{"item":{` +
			`"id":"dt-1","type":"dynamicToolCall","tool":"lookup_issue",` +
			`"arguments":{"id":"42"},` +
			`"contentItems":[{"type":"text","text":"not found"}],"success":false}}}`,
	}
	go func() {
		for _, l := range lines {
			_, _ = io.WriteString(proc.outW, l+"\n")
		}
		_ = proc.outW.Close()
	}()

	assertEventFields(t, <-d.Events(), drivers.EventToolCall, map[string]any{
		"id":     "mcp-1",
		"name":   "buddy_platform.search_tools",
		"server": "buddy_platform",
		"tool":   "search_tools",
		"status": "in_progress",
	})
	ev2 := <-d.Events()
	assertEventFields(t, ev2, drivers.EventToolResult, map[string]any{
		"id":     "mcp-1",
		"name":   "buddy_platform.search_tools",
		"status": "completed",
	})
	if ev2.Data["output"] == nil || ev2.Data["is_error"] == true {
		t.Fatalf("expected output and no error on mcp-1, got %+v", ev2.Data)
	}
	assertEventFields(t, <-d.Events(), drivers.EventToolResult, map[string]any{
		"id":       "mcp-2",
		"status":   drivers.PhaseFailed,
		"is_error": true,
	})
	assertEventFields(t, <-d.Events(), drivers.EventToolResult, map[string]any{
		"id":       "mcp-3",
		"status":   drivers.PhaseFailed,
		"is_error": true,
	})
	assertEventFields(t, <-d.Events(), drivers.EventToolCall, map[string]any{
		"id":   "dt-1",
		"name": "lookup_issue",
		"tool": "lookup_issue",
	})
	evDT := <-d.Events()
	assertEventFields(t, evDT, drivers.EventToolResult, map[string]any{
		"id":       "dt-1",
		"name":     "lookup_issue",
		"status":   drivers.PhaseFailed,
		"is_error": true,
	})
	if evDT.Data["output"] == nil {
		t.Fatalf("expected contentItems output on dt-1, got %+v", evDT.Data)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCodexCommandExecutionDedupeOpenToolsAndMCPElicitation(t *testing.T) {
	d, proc := startMockCodexForItems(t)
	lines := []string{
		// item/started for commandExecution followed by deprecated begin with same id must emit once.
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{` +
			`"id":"cmd-1","type":"commandExecution","command":"go test ./..."}}}`,
		`{"jsonrpc":"2.0","method":"item/commandExecution/begin","params":{"id":"cmd-1","command":"go test ./..."}}`,
		// Open MCP tool call that never receives item/completed before turn/completed.
		`{"jsonrpc":"2.0","method":"item/started","params":{"item":{` +
			`"id":"mcp-open","type":"mcpToolCall","server":"gh","tool":"list_prs"}}}`,
		// MCP server elicitation request.
		`{"jsonrpc":"2.0","id":"mcp-eli-1","method":"mcpServer/elicitation/request",` +
			`"params":{"message":"confirm scope"}}`,
		// Completing the turn must flush mcp-open and cmd-1 as failed/interrupted.
		`{"jsonrpc":"2.0","method":"turn/completed","params":{"turn":{"status":"completed"}}}`,
	}
	go func() {
		for _, l := range lines {
			_, _ = io.WriteString(proc.outW, l+"\n")
		}
		_ = proc.outW.Close()
	}()

	assertEventFields(t, <-d.Events(), drivers.EventToolCall, map[string]any{
		"id":      "cmd-1",
		"kind":    drivers.ToolKindExecute,
		"command": "go test ./...",
	})
	assertEventFields(t, <-d.Events(), drivers.EventToolCall, map[string]any{
		"id":     "mcp-open",
		"server": "gh",
		"tool":   "list_prs",
	})
	assertEventFields(t, <-d.Events(), drivers.EventInputRequired, map[string]any{
		"request_id": "mcp-eli-1",
		"kind":       "elicitation",
	})

	flushed := map[string]drivers.Event{}
	for range 2 {
		ev := <-d.Events()
		assertEventFields(t, ev, drivers.EventToolResult, map[string]any{
			"status":   drivers.PhaseFailed,
			"is_error": true,
			"error":    "interrupted before completion",
		})
		id, _ := ev.Data["id"].(string)
		flushed[id] = ev
	}
	if _, ok := flushed["cmd-1"]; !ok {
		t.Fatalf("expected synthetic close for cmd-1, got %+v", flushed)
	}
	if _, ok := flushed["mcp-open"]; !ok {
		t.Fatalf("expected synthetic close for mcp-open, got %+v", flushed)
	}
	assertEventFields(t, <-d.Events(), drivers.EventStatus, map[string]any{
		"phase": "completed",
	})
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}
