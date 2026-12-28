package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

const (
	defaultBinary    = "/usr/local/bin/claude"
	defaultMCPConfig = "/run/buddy/mcp.json"
	kindElicitation  = "elicitation"
	statusCompleted  = "completed"
	statusFailed     = "failed"
)

type subagentMeta struct {
	name string
	task string
}

// Driver speaks Claude Code's bidirectional stream-json protocol over stdio.
type Driver struct {
	starter            drivers.ProcessStarter
	proc               drivers.Process
	stdin              io.WriteCloser
	events             chan drivers.Event
	done               chan struct{}
	doneOnce           sync.Once
	nextReqID          atomic.Int64
	writeMu            sync.Mutex
	mu                 sync.Mutex
	pendingFileChanges map[string][]drivers.Event
	pendingSubagents   map[string]subagentMeta
	sessionID          string
	mcpConfigPath      string
	started            bool
	closed             bool
	eventsClosed       bool
	eventsOnce         sync.Once
	cancelFn           context.CancelFunc
	wg                 sync.WaitGroup
}

// New constructs a Claude driver. If starter is nil, os/exec is used.
func New(starter drivers.ProcessStarter) *Driver {
	if starter == nil {
		starter = startOSProcess
	}
	return &Driver{
		starter:            starter,
		events:             make(chan drivers.Event, 64),
		done:               make(chan struct{}),
		pendingFileChanges: make(map[string][]drivers.Event),
		pendingSubagents:   make(map[string]subagentMeta),
	}
}

// BuildArgs constructs CLI flags for bidirectional stream-json mode and optional session resume.
func BuildArgs(cfg drivers.RunConfig) []string {
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--permission-prompt-tool", "stdio",
	}
	if cfg.SessionID != "" {
		args = append(args, "--resume", cfg.SessionID)
	}
	if cfg.Model != "" {
		args = append(args, "--model", cfg.Model)
	}
	if cfg.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", cfg.SystemPrompt)
	}
	return append(args, cfg.Args...)
}

func (d *Driver) Start(ctx context.Context, cfg drivers.RunConfig) error {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return fmt.Errorf("claude driver already started")
	}
	d.sessionID = cfg.SessionID
	d.started = true
	d.mu.Unlock()

	bin := cfg.Binary
	if bin == "" {
		bin = defaultBinary
	}
	args := BuildArgs(cfg)
	var mcpConfigPath string
	if servers := drivers.BoundMCPServersFromEnv(cfg.Env); len(servers) > 0 {
		p, err := writeMCPConfig(servers)
		if err != nil {
			return fmt.Errorf("write claude mcp config: %w", err)
		}
		mcpConfigPath = p
		args = append(args, "--mcp-config", mcpConfigPath)
	}
	runCtx, cancel := context.WithCancel(ctx)
	proc, err := d.starter(runCtx, bin, args, cfg.WorkDir, cfg.Env)
	if err != nil {
		cancel()
		if mcpConfigPath != "" {
			_ = os.Remove(mcpConfigPath)
		}
		return err
	}
	d.mu.Lock()
	d.proc = proc
	d.stdin = proc.Stdin()
	d.cancelFn = cancel
	d.mcpConfigPath = mcpConfigPath
	d.mu.Unlock()

	d.wg.Add(1)
	go d.readLoop(proc.Stdout())
	return nil
}

func (d *Driver) SendPrompt(_ context.Context, prompt string) error {
	return d.writeJSON(map[string]any{
		"type": "user",
		"message": map[string]any{
			"role":    "user",
			"content": prompt,
		},
	})
}

// RespondInput sends Claude Code's stream-json control_response envelope.
func (d *Driver) RespondInput(_ context.Context, resp drivers.InputResponse) error {
	if resp.RequestID == "" {
		return fmt.Errorf("request_id is required")
	}
	inner := map[string]any{
		"behavior": "deny",
	}
	if resp.Decision == "approve" || len(resp.Answers) > 0 {
		inner["behavior"] = "allow"
	}
	if len(resp.Answers) > 0 {
		inner["updatedInput"] = resp.Answers
	}
	if resp.Message != "" {
		inner["message"] = resp.Message
	}
	return d.writeJSON(map[string]any{
		"type": "control_response",
		"response": map[string]any{
			"subtype":    "success",
			"request_id": resp.RequestID,
			"response":   inner,
		},
	})
}

func (d *Driver) Cancel(_ context.Context) error {
	reqID := fmt.Sprintf("interrupt-%d", d.nextReqID.Add(1))
	_ = d.writeJSON(map[string]any{
		"type":       "control_request",
		"request_id": reqID,
		"request":    map[string]any{"subtype": "interrupt"},
	})
	select {
	case <-d.done:
	case <-time.After(50 * time.Millisecond):
	}
	d.mu.Lock()
	proc := d.proc
	d.mu.Unlock()
	if proc != nil {
		return proc.Kill()
	}
	return nil
}

func (d *Driver) closeDone() {
	d.doneOnce.Do(func() { close(d.done) })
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
	mcpConfigPath := d.mcpConfigPath
	d.mcpConfigPath = ""
	d.mu.Unlock()

	d.closeDone()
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
	if mcpConfigPath != "" {
		_ = os.Remove(mcpConfigPath)
	}
	d.wg.Wait()
	d.closeEvents()
	return err
}

func writeMCPConfig(servers []drivers.BoundMCPServer) (string, error) {
	mcpServers := make(map[string]any, len(servers))
	for _, s := range servers {
		mcpServers[s.Name] = map[string]any{
			"type": "http",
			"url":  s.URL,
			"headers": map[string]string{
				s.HeaderName: s.Token,
			},
		}
	}
	payload := map[string]any{
		"mcpServers": mcpServers,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	target := defaultMCPConfig
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err == nil {
		if err := os.WriteFile(target, raw, 0o600); err == nil {
			return target, nil
		}
	}
	f, err := os.CreateTemp("", "buddy-mcp-*.json")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func (d *Driver) closeEvents() {
	d.eventsOnce.Do(func() {
		d.mu.Lock()
		d.eventsClosed = true
		d.mu.Unlock()
		close(d.events)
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
		return fmt.Errorf("claude stdin is closed")
	}
	_, err = d.stdin.Write(append(raw, '\n'))
	return err
}

func (d *Driver) readLoop(r io.Reader) {
	defer d.wg.Done()
	defer d.closeEvents()
	if err := drivers.ForEachLine(r, d.handleLine); err != nil {
		d.emit(drivers.EventError, map[string]any{"message": fmt.Sprintf("claude read error: %v", err)})
	}
}

func (d *Driver) handleLine(line []byte) {
	var msg map[string]any
	if err := json.Unmarshal(line, &msg); err != nil {
		return
	}
	if sid, ok := msg["session_id"].(string); ok && sid != "" {
		d.mu.Lock()
		d.sessionID = sid
		d.mu.Unlock()
	}
	switch msg["type"] {
	case "assistant":
		d.handleAssistant(msg)
	case "user":
		d.handleUser(msg)
	case "tool_result":
		d.emit(drivers.EventToolResult, drivers.NormalizeToolData(msg))
	case "control_request":
		d.handleControlRequest(msg)
	case "result":
		d.emitUsageAndResult(msg)
	case "error":
		d.emit(drivers.EventError, msg)
	}
}

func (d *Driver) handleControlRequest(msg map[string]any) {
	req, _ := msg["request"].(map[string]any)
	subtype, _ := req["subtype"].(string)
	kind := "permission"
	if subtype == kindElicitation {
		kind = kindElicitation
	}
	reqID := ""
	if msg["request_id"] != nil {
		reqID = fmt.Sprint(msg["request_id"])
	}
	ev := drivers.NewInputRequiredEvent(reqID, kind, map[string]any{
		"subtype": subtype,
		"tool":    req["tool_name"],
		"input":   req["input"],
		"prompt":  req["prompt"],
	})
	d.emit(ev.Type, ev.Data)
}

func (d *Driver) stashPendingFileChanges(id string, changes []drivers.Event) {
	if id == "" || len(changes) == 0 {
		return
	}
	d.mu.Lock()
	if d.pendingFileChanges == nil {
		d.pendingFileChanges = make(map[string][]drivers.Event)
	}
	d.pendingFileChanges[id] = changes
	d.mu.Unlock()
}

func (d *Driver) takePendingFileChanges(id string) []drivers.Event {
	if id == "" {
		return nil
	}
	d.mu.Lock()
	changes := d.pendingFileChanges[id]
	delete(d.pendingFileChanges, id)
	d.mu.Unlock()
	return changes
}

func (d *Driver) stashPendingSubagent(id, name, task string) {
	if id == "" {
		return
	}
	d.mu.Lock()
	if d.pendingSubagents == nil {
		d.pendingSubagents = make(map[string]subagentMeta)
	}
	d.pendingSubagents[id] = subagentMeta{name: name, task: task}
	d.mu.Unlock()
}

func (d *Driver) takePendingSubagent(id string) (subagentMeta, bool) {
	if id == "" {
		return subagentMeta{}, false
	}
	d.mu.Lock()
	meta, ok := d.pendingSubagents[id]
	if ok {
		delete(d.pendingSubagents, id)
	}
	d.mu.Unlock()
	return meta, ok
}

func (d *Driver) handleUser(msg map[string]any) {
	message, _ := msg["message"].(map[string]any)
	blocks, _ := message["content"].([]any)
	for _, b := range blocks {
		block, _ := b.(map[string]any)
		if block["type"] == "tool_result" {
			norm := drivers.NormalizeToolData(block)
			id := drivers.ExtractToolID(norm)
			isErr, _ := block["is_error"].(bool)
			if meta, ok := d.takePendingSubagent(id); ok {
				status := statusCompleted
				if isErr {
					status = statusFailed
				}
				resp := ""
				switch v := block["content"].(type) {
				case string:
					resp = v
				default:
					if v != nil {
						resp = fmt.Sprint(v)
					}
				}
				ev := drivers.NewSubagentEvent(id, meta.name, status, meta.task, resp)
				d.emit(ev.Type, ev.Data)
				continue
			}
			pending := d.takePendingFileChanges(id)
			if !isErr {
				for _, ch := range pending {
					d.emit(ch.Type, ch.Data)
				}
			}
			d.emit(drivers.EventToolResult, norm)
		}
	}
}

func (d *Driver) handleAssistant(msg map[string]any) {
	message, _ := msg["message"].(map[string]any)
	blocks, _ := message["content"].([]any)
	for _, b := range blocks {
		block, _ := b.(map[string]any)
		switch block["type"] {
		case "thinking":
			if txt, ok := block["thinking"].(string); ok && txt != "" {
				d.emit(drivers.EventReasoning, map[string]any{"text": txt})
			}
		case "text":
			if txt, ok := block["text"].(string); ok && txt != "" {
				d.emit(drivers.EventMessage, map[string]any{"text": txt})
			}
		case "tool_use":
			name, _ := block["name"].(string)
			input, _ := block["input"].(map[string]any)
			if name == "TodoWrite" {
				if entries, ok := drivers.ExtractPlanEntries(input); ok && len(entries) > 0 {
					ev := drivers.NewPlanEvent(entries)
					d.emit(ev.Type, ev.Data)
					continue
				}
			}
			payload := drivers.NormalizeToolData(map[string]any{
				"id":    block["id"],
				"name":  name,
				"input": block["input"],
			})
			if payload["kind"] == drivers.ToolKindSubagent {
				id := drivers.ExtractToolID(payload)
				task := ""
				if desc, ok := input["description"].(string); ok {
					task = desc
				}
				d.stashPendingSubagent(id, name, task)
				ev := drivers.NewSubagentEvent(id, name, "running", task, "")
				d.emit(ev.Type, ev.Data)
				continue
			}
			if changes := drivers.ExtractFileChanges(drivers.ExtractToolID(payload), payload); len(changes) > 0 {
				d.stashPendingFileChanges(drivers.ExtractToolID(payload), changes)
			}
			d.emit(drivers.EventToolCall, payload)
		}
	}
}

func (d *Driver) emitUsageAndResult(msg map[string]any) {
	if usage, ok := msg["usage"].(map[string]any); ok {
		d.emit(drivers.EventUsage, usage)
	}
	isErr, _ := msg["is_error"].(bool)
	if res, ok := msg["result"].(string); ok && res != "" {
		if isErr {
			d.emit(drivers.EventError, map[string]any{"message": res})
		} else {
			d.emit(drivers.EventMessage, map[string]any{"text": res, "final": true})
		}
	}
	phase := "completed"
	statusData := map[string]any{"phase": phase}
	if isErr {
		statusData["phase"] = "failed"
		if res, ok := msg["result"].(string); ok && res != "" {
			statusData["error"] = res
		}
	}
	d.emit(drivers.EventStatus, statusData)
}

func (d *Driver) emit(kind string, data map[string]any) {
	d.mu.Lock()
	closed := d.eventsClosed
	d.mu.Unlock()
	if closed {
		return
	}
	select {
	case d.events <- drivers.Event{Type: kind, Data: data}:
	case <-d.done:
	}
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
	go func() { _, _ = io.Copy(os.Stderr, stderr) }()
	return &osProcess{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr}, nil
}
