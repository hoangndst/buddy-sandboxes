package acp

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

func TestACPDriverContractAndHandshake(t *testing.T) {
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
			case "initialize":
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"protocolVersion":1}}`+"\n", id)
				}()
			case "session/load":
				params, _ := req["params"].(map[string]any)
				if _, ok := params["mcpServers"].([]any); !ok {
					t.Errorf("session/load missing mcpServers array: %+v", params)
				}
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"sessionId":"acp-42"}}`+"\n", id)
				}()
			}
		})
		return proc, nil
	})
	ctx := context.Background()
	cfg := drivers.RunConfig{Binary: "/usr/local/bin/opencode", SessionID: "acp-42", WorkDir: "/workspace"}
	if err := d.Start(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if d.SessionID() != "acp-42" {
		t.Fatalf("expected synchronous SessionID acp-42 after Start, got %q", d.SessionID())
	}
	orderMu.Lock()
	gotOrder := strings.Join(rpcOrder, ",")
	orderMu.Unlock()
	if gotOrder != "initialize,session/load" {
		t.Fatalf("expected handshake order initialize,session/load, got %s", gotOrder)
	}

	if err := d.SendPrompt(ctx, "inspect repo"); err != nil {
		t.Fatal(err)
	}
	go func() {
		lines := []string{
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"plan","entries":[{"content":"read files"}]}}}`,
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"agent_thought_chunk","text":"thinking"}}}`,
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"tool_call","title":"read_file"}}}`,
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"tool_call_update","output":"chunk1"}}}`,
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"tool_call_update","status":"completed"}}}`,
			`{"jsonrpc":"2.0","id":"perm-1","method":"session/request_permission",` +
				`"params":{"title":"run shell","options":[{"optionId":"allow-1","kind":"allow_once"},` +
				`{"optionId":"reject-1","kind":"reject_once"}]}}`,
			`{"jsonrpc":"2.0","id":"eli-2","method":"elicitation/create","params":{"prompt":"env?"}}`,
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"agent_message_chunk","text":"done"}}}`,
		}
		for _, l := range lines {
			_, _ = io.WriteString(proc.outW, l+"\n")
		}
		_ = proc.outW.Close()
	}()

	wantTypes := []string{
		drivers.EventPlan,
		drivers.EventReasoning,
		drivers.EventToolCall,
		drivers.EventToolResult,
		drivers.EventToolResult,
		drivers.EventInputRequired,
		drivers.EventInputRequired,
		drivers.EventMessage,
	}
	for i, w := range wantTypes {
		ev := <-d.Events()
		if ev.Type != w {
			t.Fatalf("event %d: want %s, got %s", i, w, ev.Type)
		}
		if i == 3 && ev.Data["delta"] != true {
			t.Fatalf("expected delta=true on incremental tool_call_update, got %+v", ev.Data)
		}
	}
	if err := d.RespondInput(ctx, drivers.InputResponse{RequestID: "perm-1", Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	eliResp := drivers.InputResponse{RequestID: "eli-2", Answers: map[string]any{"env": "dev"}}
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
		`"session/load"`,
		`"session/prompt"`,
		`"outcome":"selected"`,
		`"optionId":"allow-1"`,
		`"env":"dev"`,
		`"session/cancel"`,
	}
	for _, want := range wants {
		if !strings.Contains(in, want) {
			t.Fatalf("expected %s in stdin, got %s", want, in)
		}
	}
}

func TestACPDriverSessionLoadFallbackAndNumericID(t *testing.T) {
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
			if method != "" {
				orderMu.Lock()
				rpcOrder = append(rpcOrder, method)
				orderMu.Unlock()
			}
			id := req["id"]
			switch method {
			case "initialize":
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"protocolVersion":1}}`+"\n", id)
				}()
			case "session/load":
				go func() {
					_, _ = fmt.Fprintf(proc.outW,
						`{"jsonrpc":"2.0","id":%v,"error":{"code":-32002,"message":"session not found"}}`+"\n", id)
				}()
			case "session/new":
				params, _ := req["params"].(map[string]any)
				if _, ok := params["mcpServers"].([]any); !ok {
					t.Errorf("session/new missing mcpServers array: %+v", params)
				}
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"sessionId":"new-99"}}`+"\n", id)
				}()
			}
		})
		return proc, nil
	})

	ctx := context.Background()
	if err := d.Start(ctx, drivers.RunConfig{
		Binary:    "/usr/local/bin/opencode",
		SessionID: "stale-1",
		WorkDir:   "/workspace",
	}); err != nil {
		t.Fatal(err)
	}
	if d.SessionID() != "new-99" {
		t.Fatalf("expected fallback sessionId new-99, got %q", d.SessionID())
	}
	orderMu.Lock()
	gotOrder := strings.Join(rpcOrder, ",")
	orderMu.Unlock()
	if gotOrder != "initialize,session/load,session/new" {
		t.Fatalf("expected initialize,session/load,session/new, got %s", gotOrder)
	}

	// Verify numeric JSON-RPC id (42) is echoed back as integer, not string "42".
	go func() {
		_, _ = io.WriteString(proc.outW,
			`{"jsonrpc":"2.0","id":42,"method":"session/request_permission",`+
				`"params":{"options":[{"optionId":"ok","kind":"allow_once"}]}}`+"\n")
	}()
	ev := <-d.Events()
	if ev.Data["request_id"] != "42" {
		t.Fatalf("expected normalized request_id 42, got %v", ev.Data["request_id"])
	}
	if err := d.RespondInput(ctx, drivers.InputResponse{RequestID: "42", Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(proc.stdinString(), `"id":42`) {
		t.Fatalf("expected numeric id:42 echoed in RespondInput, got %s", proc.stdinString())
	}
	_ = proc.outW.Close()
	_ = d.Close()
}
