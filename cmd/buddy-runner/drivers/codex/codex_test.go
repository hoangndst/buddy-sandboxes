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
			case "initialize":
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
			case "initialize":
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{}}`+"\n", req["id"])
				}()
			case "thread/start":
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
