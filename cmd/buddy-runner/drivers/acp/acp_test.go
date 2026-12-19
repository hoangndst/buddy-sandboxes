package acp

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
	mu    sync.Mutex
	inBuf bytes.Buffer
	outR  *io.PipeReader
	outW  *io.PipeWriter
	errR  *io.PipeReader
	errW  *io.PipeWriter
}

func newMockProc() *mockProc {
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	return &mockProc{outR: outR, outW: outW, errR: errR, errW: errW}
}

func (m *mockProc) Stdin() io.WriteCloser { return &syncWriteCloser{mu: &m.mu, buf: &m.inBuf} }
func (m *mockProc) Stdout() io.ReadCloser { return m.outR }
func (m *mockProc) Stderr() io.ReadCloser { return m.errR }
func (m *mockProc) Wait() error           { _ = m.outW.Close(); _ = m.errW.Close(); return nil }
func (m *mockProc) Kill() error           { return nil }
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

func TestACPDriverContract(t *testing.T) {
	var proc *mockProc
	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc()
		return proc, nil
	})
	ctx := context.Background()
	cfg := drivers.RunConfig{Binary: "/usr/local/bin/opencode", SessionID: "acp-42", WorkDir: "/workspace"}
	if err := d.Start(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := d.SendPrompt(ctx, "inspect repo"); err != nil {
		t.Fatal(err)
	}
	go func() {
		lines := []string{
			`{"jsonrpc":"2.0","id":1,"result":{"sessionId":"acp-42"}}`,
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"agent_thought_chunk","text":"thinking"}}}`,
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"tool_call","title":"read_file"}}}`,
			`{"jsonrpc":"2.0","method":"session/update",` +
				`"params":{"update":{"sessionUpdate":"tool_call_update","status":"completed"}}}`,
			`{"jsonrpc":"2.0","id":"perm-1","method":"session/request_permission","params":{"title":"run shell"}}`,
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
		drivers.EventReasoning,
		drivers.EventToolCall,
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
		`"session/resume"`,
		`"session/prompt"`,
		`"outcome":"approve"`,
		`"env":"dev"`,
		`"session/cancel"`,
	}
	for _, want := range wants {
		if !strings.Contains(in, want) {
			t.Fatalf("expected %s in stdin, got %s", want, in)
		}
	}
}
