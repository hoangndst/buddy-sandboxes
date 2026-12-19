package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"sync/atomic"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

const defaultBinary = "/usr/local/bin/codex"

// Driver speaks Codex app-server JSON-RPC 2.0 over stdio.
type Driver struct {
	starter   drivers.ProcessStarter
	proc      drivers.Process
	stdin     io.WriteCloser
	events    chan drivers.Event
	nextID    atomic.Int64
	writeMu   sync.Mutex
	mu        sync.Mutex
	sessionID string
	started   bool
	closed    bool
	cancelFn  context.CancelFunc
	wg        sync.WaitGroup
}

// New constructs a Codex app-server driver.
func New(starter drivers.ProcessStarter) *Driver {
	if starter == nil {
		starter = startOSProcess
	}
	return &Driver{
		starter: starter,
		events:  make(chan drivers.Event, 64),
	}
}

func (d *Driver) Start(ctx context.Context, cfg drivers.RunConfig) error {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return fmt.Errorf("codex driver already started")
	}
	d.sessionID = cfg.SessionID
	d.started = true
	d.mu.Unlock()

	bin := cfg.Binary
	if bin == "" {
		bin = defaultBinary
	}
	args := append([]string{"app-server"}, cfg.Args...)
	runCtx, cancel := context.WithCancel(ctx)
	proc, err := d.starter(runCtx, bin, args, cfg.WorkDir, cfg.Env)
	if err != nil {
		cancel()
		return err
	}
	d.mu.Lock()
	d.proc = proc
	d.stdin = proc.Stdin()
	d.cancelFn = cancel
	d.mu.Unlock()

	d.wg.Add(1)
	go d.readLoop(proc.Stdout())

	if cfg.SessionID != "" {
		return d.sendRPC("thread/resume", map[string]any{"threadId": cfg.SessionID})
	}
	return d.sendRPC("thread/start", map[string]any{"model": cfg.Model})
}

func (d *Driver) SendPrompt(_ context.Context, prompt string) error {
	return d.sendRPC("turn/start", map[string]any{
		"threadId": d.SessionID(),
		"input":    []map[string]any{{"type": "text", "text": prompt}},
	})
}

func (d *Driver) RespondInput(_ context.Context, resp drivers.InputResponse) error {
	if resp.RequestID == "" {
		return fmt.Errorf("request_id is required")
	}
	result := map[string]any{"decision": resp.Decision}
	if len(resp.Answers) > 0 {
		result["answers"] = resp.Answers
	}
	if resp.Message != "" {
		result["message"] = resp.Message
	}
	return d.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      resp.RequestID,
		"result":  result,
	})
}

func (d *Driver) Cancel(_ context.Context) error {
	return d.sendRPC("turn/interrupt", map[string]any{"threadId": d.SessionID()})
}

func (d *Driver) Events() <-chan drivers.Event { return d.events }

func (d *Driver) SessionID() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sessionID
}

func (d *Driver) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	cancel := d.cancelFn
	stdin := d.stdin
	proc := d.proc
	d.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if cancel != nil {
		cancel()
	}
	var err error
	if proc != nil {
		err = proc.Wait()
	}
	d.wg.Wait()
	close(d.events)
	return err
}

func (d *Driver) sendRPC(method string, params map[string]any) error {
	return d.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      d.nextID.Add(1),
		"method":  method,
		"params":  params,
	})
}

func (d *Driver) writeJSON(payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if d.stdin == nil {
		return fmt.Errorf("codex stdin is closed")
	}
	_, err = d.stdin.Write(append(raw, '\n'))
	return err
}

func (d *Driver) readLoop(r io.Reader) {
	defer d.wg.Done()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		d.handleLine(sc.Bytes())
	}
}

func (d *Driver) handleLine(line []byte) {
	var msg map[string]any
	if err := json.Unmarshal(line, &msg); err != nil {
		return
	}
	if res, ok := msg["result"].(map[string]any); ok {
		d.captureThreadID(res)
		return
	}
	method, _ := msg["method"].(string)
	params, _ := msg["params"].(map[string]any)
	switch method {
	case "item/commandExecution/begin", "item/toolCall/begin":
		d.emit(drivers.EventToolCall, params)
	case "item/commandExecution/end", "item/toolCall/end":
		d.emit(drivers.EventToolResult, params)
	case "item/agentMessage/delta":
		d.emit(drivers.EventMessage, params)
	case "item/reasoning/delta":
		d.emit(drivers.EventReasoning, params)
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		d.emitInputRequired(msg["id"], "permission", params)
	case "elicitation/create":
		d.emitInputRequired(msg["id"], "elicitation", params)
	case "turn/usage":
		d.emit(drivers.EventUsage, params)
	case "turn/completed":
		d.emit(drivers.EventStatus, map[string]any{"phase": "completed"})
	}
}

func (d *Driver) captureThreadID(res map[string]any) {
	if tid, ok := res["threadId"].(string); ok && tid != "" {
		d.mu.Lock()
		d.sessionID = tid
		d.mu.Unlock()
	}
}

func (d *Driver) emitInputRequired(id any, kind string, params map[string]any) {
	data := map[string]any{
		"request_id": fmt.Sprint(id),
		"kind":       kind,
	}
	for k, v := range params {
		data[k] = v
	}
	d.emit(drivers.EventInputRequired, data)
}

func (d *Driver) emit(kind string, data map[string]any) {
	d.events <- drivers.Event{Type: kind, Data: data}
}

type osProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
}

func (p *osProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *osProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *osProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *osProcess) Wait() error           { return p.cmd.Wait() }
func (p *osProcess) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func startOSProcess(
	ctx context.Context,
	binary string,
	args []string,
	workDir string,
	env []string,
) (drivers.Process, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = workDir
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &osProcess{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr}, nil
}
