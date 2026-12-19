package codex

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

func TestCodexDriverContract(t *testing.T) {
	var proc *mockProc
	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc()
		return proc, nil
	})
	ctx := context.Background()
	if err := d.Start(ctx, drivers.RunConfig{SessionID: "thr-9", WorkDir: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	if err := d.SendPrompt(ctx, "fix tests"); err != nil {
		t.Fatal(err)
	}
	go func() {
		lines := []string{
			`{"jsonrpc":"2.0","id":1,"result":{"threadId":"thr-9"}}`,
			`{"jsonrpc":"2.0","method":"item/commandExecution/begin","params":{"command":"go test"}}`,
			`{"jsonrpc":"2.0","method":"item/commandExecution/end","params":{"exitCode":0}}`,
			`{"jsonrpc":"2.0","id":"apr-1","method":"item/commandExecution/requestApproval","params":{"command":"rm -rf tmp"}}`,
			`{"jsonrpc":"2.0","id":"eli-1","method":"elicitation/create","params":{"prompt":"select target"}}`,
		}
		for _, l := range lines {
			_, _ = io.WriteString(proc.outW, l+"\n")
		}
		_ = proc.outW.Close()
	}()

	wantTypes := []string{
		drivers.EventToolCall,
		drivers.EventToolResult,
		drivers.EventInputRequired,
		drivers.EventInputRequired,
	}
	for i, w := range wantTypes {
		ev := <-d.Events()
		if ev.Type != w {
			t.Fatalf("event %d: want %s, got %s", i, w, ev.Type)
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
		`"thread/resume"`,
		`"turn/start"`,
		`"id":"apr-1"`,
		`"decision":"deny"`,
		`"target":"linux"`,
		`"turn/interrupt"`,
	}
	for _, want := range wants {
		if !strings.Contains(in, want) {
			t.Fatalf("expected %s in stdin, got %s", want, in)
		}
	}
}
