package shell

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
	mu     sync.Mutex
	inBuf  bytes.Buffer
	outR   *io.PipeReader
	outW   *io.PipeWriter
	errR   *io.PipeReader
	errW   *io.PipeWriter
	killed bool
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

func TestShellDriverContract(t *testing.T) {
	var proc *mockProc
	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc()
		return proc, nil
	})
	ctx := context.Background()
	if err := d.Start(ctx, drivers.RunConfig{WorkDir: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	if err := d.SendPrompt(ctx, "echo hi"); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = io.WriteString(proc.outW, "hi\n")
		_, _ = io.WriteString(proc.errW, "warn\n")
		_ = proc.outW.Close()
		_ = proc.errW.Close()
	}()
	ev1 := <-d.Events()
	ev2 := <-d.Events()
	if ev1.Type != drivers.EventLog || ev2.Type != drivers.EventLog {
		t.Fatalf("expected log events, got %s and %s", ev1.Type, ev2.Type)
	}
	if err := d.RespondInput(ctx, drivers.InputResponse{RequestID: "r1"}); err == nil {
		t.Fatal("expected shell RespondInput to return error")
	}
	if err := d.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if !proc.killed || !strings.Contains(proc.stdinString(), "echo hi") {
		t.Fatalf("unexpected shell state: killed=%v stdin=%q", proc.killed, proc.stdinString())
	}
}
