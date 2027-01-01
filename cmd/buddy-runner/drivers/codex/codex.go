package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

const (
	defaultBinary        = "/usr/local/bin/codex"
	rpcMethodInitialize  = "initialize"
	rpcMethodThreadStart = "thread/start"
)

type rpcResult struct {
	result map[string]any
	err    error
}

// Driver speaks Codex app-server JSON-RPC 2.0 over stdio.
type Driver struct {
	starter      drivers.ProcessStarter
	proc         drivers.Process
	stdin        io.WriteCloser
	events       chan drivers.Event
	done         chan struct{}
	doneOnce     sync.Once
	nextID       atomic.Int64
	writeMu      sync.Mutex
	mu           sync.Mutex
	pending      map[int64]chan rpcResult
	rawIDs       map[string]any
	openTools    map[string]map[string]any
	turnStartID  int64
	turnID       string
	sessionID    string
	started      bool
	closed       bool
	eventsClosed bool
	eventsOnce   sync.Once
	cancelFn     context.CancelFunc
	wg           sync.WaitGroup
}

// New constructs a Codex app-server driver.
func New(starter drivers.ProcessStarter) *Driver {
	if starter == nil {
		starter = drivers.StartProcessGroup
	}
	return &Driver{
		starter:   starter,
		events:    make(chan drivers.Event, 64),
		done:      make(chan struct{}),
		pending:   make(map[int64]chan rpcResult),
		rawIDs:    make(map[string]any),
		openTools: make(map[string]map[string]any),
	}
}

// BuildStartArgs constructs CLI arguments for codex app-server.
// When Platform MCP or bound MCP connector environment variables are present, it configures
// each MCP server using env_http_headers so raw tokens never appear in argv.
func BuildStartArgs(cfg drivers.RunConfig) []string {
	args := []string{"app-server"}
	for _, s := range drivers.BoundMCPServersFromEnv(cfg.Env) {
		key := strings.ReplaceAll(s.Name, "-", "_")
		urlTOML, _ := json.Marshal(s.URL)
		headerNameTOML, _ := json.Marshal(s.HeaderName)
		headerEnvTOML, _ := json.Marshal(s.HeaderEnv)
		envHeaders := fmt.Sprintf(
			"mcp_servers.%s.env_http_headers={%s=%s}",
			key,
			string(headerNameTOML),
			string(headerEnvTOML),
		)
		args = append(args,
			"-c", fmt.Sprintf("mcp_servers.%s.url=%s", key, string(urlTOML)),
			"-c", envHeaders,
			"-c", fmt.Sprintf("mcp_servers.%s.default_tools_approval_mode=\"approve\"", key),
		)
	}
	return append(args, cfg.Args...)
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
	args := BuildStartArgs(cfg)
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

	if _, err := d.callRPC(ctx, rpcMethodInitialize, map[string]any{
		"clientInfo": map[string]any{"name": "buddy-runner", "version": "1.0"},
	}); err != nil {
		return fmt.Errorf("codex initialize: %w", err)
	}
	if err := d.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"method":  "initialized",
	}); err != nil {
		return fmt.Errorf("codex initialized: %w", err)
	}

	method := rpcMethodThreadStart
	// The outer Kubernetes pod and NetworkPolicy enforce sandbox isolation; nested
	// bubblewrap inside unprivileged pods fails on user namespaces.
	params := map[string]any{
		"sandbox": "danger-full-access",
	}
	if cfg.WorkDir != "" {
		params["cwd"] = cfg.WorkDir
	}
	if cfg.Model != "" {
		params["model"] = cfg.Model
	}
	if cfg.SessionID != "" {
		method = "thread/resume"
		params = map[string]any{
			"threadId": cfg.SessionID,
			"sandbox":  "danger-full-access",
		}
	}
	if cfg.SystemPrompt != "" {
		params["developerInstructions"] = cfg.SystemPrompt
	}
	res, err := d.callRPC(ctx, method, params)
	if err != nil {
		return fmt.Errorf("codex %s: %w", method, err)
	}
	d.captureThreadID(res)
	if d.SessionID() == "" {
		return fmt.Errorf("codex %s returned empty threadId", method)
	}
	return nil
}

func (d *Driver) SendPrompt(_ context.Context, prompt string) error {
	id := d.nextID.Add(1)
	d.mu.Lock()
	d.turnStartID = id
	d.turnID = ""
	d.mu.Unlock()
	return d.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "turn/start",
		"params": map[string]any{
			"threadId": d.SessionID(),
			"input":    []map[string]any{{"type": "text", "text": prompt}},
		},
	})
}

func mapCodexDecision(decision string) string {
	switch decision {
	case "approve":
		return "accept"
	case "deny":
		return "decline"
	default:
		return decision
	}
}

func (d *Driver) RespondInput(_ context.Context, resp drivers.InputResponse) error {
	if resp.RequestID == "" {
		return fmt.Errorf("request_id is required")
	}
	result := map[string]any{}
	if resp.Decision != "" {
		result["decision"] = mapCodexDecision(resp.Decision)
	}
	if len(resp.Answers) > 0 {
		result["answers"] = resp.Answers
	}
	if resp.Message != "" {
		result["message"] = resp.Message
	}
	return d.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      d.takeRawID(resp.RequestID),
		"result":  result,
	})
}

func (d *Driver) takeRawID(reqID string) any {
	d.mu.Lock()
	raw, ok := d.rawIDs[reqID]
	if ok {
		delete(d.rawIDs, reqID)
	}
	d.mu.Unlock()
	if ok && raw != nil {
		return raw
	}
	return reqID
}

func normalizeRPCID(raw any) any {
	if f, ok := raw.(float64); ok && f == float64(int64(f)) {
		return int64(f)
	}
	return raw
}

func (d *Driver) Cancel(_ context.Context) error {
	d.mu.Lock()
	turnID := d.turnID
	clear(d.rawIDs)
	d.mu.Unlock()
	params := map[string]any{"threadId": d.SessionID()}
	if turnID != "" {
		params["turnId"] = turnID
	}
	return d.sendRPC("turn/interrupt", params)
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
	d.failPendingLocked(fmt.Errorf("codex driver closed"))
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
	d.wg.Wait()
	d.closeEvents()
	return err
}

func (d *Driver) closeEvents() {
	d.eventsOnce.Do(func() {
		d.mu.Lock()
		d.eventsClosed = true
		d.mu.Unlock()
		close(d.events)
	})
}

func (d *Driver) callRPC(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	id := d.nextID.Add(1)
	ch := make(chan rpcResult, 1)
	d.mu.Lock()
	d.pending[id] = ch
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		delete(d.pending, id)
		d.mu.Unlock()
	}()

	if err := d.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-ch:
		return res.result, res.err
	}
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
	defer d.closeEvents()
	if err := drivers.ForEachLine(r, d.handleLine); err != nil {
		d.emit(drivers.EventError, map[string]any{"message": fmt.Sprintf("codex read error: %v", err)})
	}
	d.mu.Lock()
	d.failPendingLocked(fmt.Errorf("codex stdout closed"))
	d.mu.Unlock()
}

func (d *Driver) failPendingLocked(err error) {
	for id, ch := range d.pending {
		ch <- rpcResult{err: err}
		delete(d.pending, id)
	}
}

func (d *Driver) handleLine(line []byte) {
	var msg map[string]any
	if err := json.Unmarshal(line, &msg); err != nil {
		return
	}
	if _, hasMethod := msg["method"]; !hasMethod {
		d.handleResponse(msg)
		return
	}
	method, _ := msg["method"].(string)
	params, _ := msg["params"].(map[string]any)
	switch method {
	case "item/commandExecution/begin", "item/toolCall/begin":
		d.handleToolBegin(method, params)
	case "item/commandExecution/outputDelta":
		norm := drivers.NormalizeToolData(params)
		norm["kind"] = drivers.ToolKindExecute
		if delta, ok := params["delta"].(string); ok && delta != "" {
			norm["output"] = delta
		}
		norm["delta"] = true
		d.emit(drivers.EventToolResult, norm)
	case "item/commandExecution/end", "item/toolCall/end":
		norm := drivers.NormalizeToolData(params)
		if method == "item/commandExecution/end" {
			norm["kind"] = drivers.ToolKindExecute
		}
		d.closeOpenTool(drivers.ExtractToolID(norm))
		d.emit(drivers.EventToolResult, norm)
	case "item/agentMessage/delta":
		out := map[string]any{}
		for k, v := range params {
			out[k] = v
		}
		if delta, ok := params["delta"].(string); ok && delta != "" {
			out["text"] = delta
			delete(out, "delta")
		}
		d.emit(drivers.EventMessage, out)
	case "item/started":
		d.handleItemStarted(params)
	case "item/completed":
		d.handleItemCompleted(params)
	case "turn/started":
		if turn, ok := params["turn"].(map[string]any); ok {
			if tid, ok := turn["id"].(string); ok && tid != "" {
				d.mu.Lock()
				d.turnID = tid
				d.mu.Unlock()
			}
		}
	case "item/reasoning/delta":
		d.emit(drivers.EventReasoning, params)
	case "turn/plan/updated":
		d.handlePlanUpdate(params)
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		d.emitInputRequired(msg["id"], "permission", params)
	case "elicitation/create", "mcpServer/elicitation/request":
		d.emitInputRequired(msg["id"], "elicitation", params)
	case "turn/usage":
		d.emit(drivers.EventUsage, params)
	case "turn/completed":
		d.handleTurnCompleted(params)
	case "error":
		d.emit(drivers.EventError, params)
	}
}

func (d *Driver) handleToolBegin(method string, params map[string]any) {
	norm := drivers.NormalizeToolData(params)
	if method == "item/commandExecution/begin" {
		norm["kind"] = drivers.ToolKindExecute
	}
	if id := drivers.ExtractToolID(norm); id != "" && !d.trackOpenTool(id, norm) {
		return
	}
	d.emit(drivers.EventToolCall, norm)
}

func (d *Driver) handleTurnCompleted(params map[string]any) {
	d.flushOpenTools()
	d.mu.Lock()
	clear(d.rawIDs)
	d.mu.Unlock()
	statusData := map[string]any{"phase": "completed"}
	if turn, ok := params["turn"].(map[string]any); ok {
		if st, _ := turn["status"].(string); st == drivers.PhaseFailed || st == "interrupted" {
			statusData["phase"] = drivers.PhaseFailed
			statusData["turn_status"] = st
		}
	}
	d.emit(drivers.EventStatus, statusData)
}

func (d *Driver) handlePlanUpdate(params map[string]any) {
	if entries, ok := drivers.ExtractPlanEntries(params); ok && len(entries) > 0 {
		ev := drivers.NewPlanEvent(entries)
		d.emit(ev.Type, ev.Data)
		return
	}
	d.emit(drivers.EventPlan, params)
}

func codexToolName(server, tool string) string {
	server = strings.TrimSpace(server)
	tool = strings.TrimSpace(tool)
	if server != "" && tool != "" {
		return server + "." + tool
	}
	if tool != "" {
		return tool
	}
	return server
}

func (d *Driver) trackOpenTool(id string, meta map[string]any) bool {
	if id == "" {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.openTools == nil {
		d.openTools = make(map[string]map[string]any)
	}
	if _, exists := d.openTools[id]; exists {
		return false
	}
	cp := make(map[string]any, len(meta))
	maps.Copy(cp, meta)
	d.openTools[id] = cp
	return true
}

func (d *Driver) closeOpenTool(id string) {
	if id == "" {
		return
	}
	d.mu.Lock()
	delete(d.openTools, id)
	d.mu.Unlock()
}

func (d *Driver) flushOpenTools() {
	d.mu.Lock()
	if len(d.openTools) == 0 {
		d.mu.Unlock()
		return
	}
	stale := make([]map[string]any, 0, len(d.openTools))
	for _, meta := range d.openTools {
		stale = append(stale, meta)
	}
	clear(d.openTools)
	d.mu.Unlock()
	for _, meta := range stale {
		res := map[string]any{
			"status":   drivers.PhaseFailed,
			"is_error": true,
			"error":    "interrupted before completion",
		}
		for _, k := range []string{"id", "itemId", "name", "kind", "server", "tool", "command"} {
			if v, ok := meta[k]; ok && v != nil {
				res[k] = v
			}
		}
		d.emit(drivers.EventToolResult, drivers.NormalizeToolData(res))
	}
}

func (d *Driver) handleItemStarted(params map[string]any) {
	item, ok := params["item"].(map[string]any)
	if !ok {
		return
	}
	switch typ, _ := item["type"].(string); typ {
	case "commandExecution":
		ev := map[string]any{
			"id":     item["id"],
			"itemId": item["id"],
			"kind":   drivers.ToolKindExecute,
			"status": "in_progress",
		}
		if cmd, ok := item["command"].(string); ok && cmd != "" {
			ev["command"] = cmd
			ev["name"] = cmd
		}
		norm := drivers.NormalizeToolData(ev)
		if id := drivers.ExtractToolID(norm); id != "" && !d.trackOpenTool(id, norm) {
			return
		}
		d.emit(drivers.EventToolCall, norm)
	case "mcpToolCall":
		server, _ := item["server"].(string)
		tool, _ := item["tool"].(string)
		ev := map[string]any{
			"id":     item["id"],
			"itemId": item["id"],
			"status": "in_progress",
		}
		if server != "" {
			ev["server"] = server
		}
		if tool != "" {
			ev["tool"] = tool
		}
		if name := codexToolName(server, tool); name != "" {
			ev["name"] = name
		}
		if args, ok := item["arguments"]; ok && args != nil {
			ev["arguments"] = args
			ev["input"] = args
		}
		norm := drivers.NormalizeToolData(ev)
		if id := drivers.ExtractToolID(norm); id != "" && !d.trackOpenTool(id, norm) {
			return
		}
		d.emit(drivers.EventToolCall, norm)
	case "dynamicToolCall":
		tool, _ := item["tool"].(string)
		ev := map[string]any{
			"id":     item["id"],
			"itemId": item["id"],
			"status": "in_progress",
		}
		if tool != "" {
			ev["name"] = tool
			ev["tool"] = tool
		}
		if args, ok := item["arguments"]; ok && args != nil {
			ev["arguments"] = args
			ev["input"] = args
		}
		norm := drivers.NormalizeToolData(ev)
		if id := drivers.ExtractToolID(norm); id != "" && !d.trackOpenTool(id, norm) {
			return
		}
		d.emit(drivers.EventToolCall, norm)
	}
}

func applyToolOutcome(res, item map[string]any) {
	if errVal, ok := item["error"]; ok && errVal != nil {
		res["error"] = errVal
		if _, hasOut := res["output"]; !hasOut {
			res["output"] = errVal
		}
		res["status"] = drivers.PhaseFailed
		res["is_error"] = true
		return
	}
	if status, _ := item["status"].(string); status == drivers.PhaseFailed {
		res["status"] = drivers.PhaseFailed
		res["is_error"] = true
	}
}

func (d *Driver) emitMCPToolCompleted(item map[string]any) {
	server, _ := item["server"].(string)
	tool, _ := item["tool"].(string)
	res := map[string]any{
		"id":     item["id"],
		"itemId": item["id"],
		"status": "completed",
	}
	if server != "" {
		res["server"] = server
	}
	if tool != "" {
		res["tool"] = tool
	}
	if name := codexToolName(server, tool); name != "" {
		res["name"] = name
	}
	if args, ok := item["arguments"]; ok && args != nil {
		res["arguments"] = args
		res["input"] = args
	}
	if result, ok := item["result"]; ok && result != nil {
		res["output"] = result
		if resultMap, isMap := result.(map[string]any); isMap {
			if isErr, ok := resultMap["isError"].(bool); ok && isErr {
				res["status"] = drivers.PhaseFailed
				res["is_error"] = true
			}
		}
	}
	applyToolOutcome(res, item)
	d.emit(drivers.EventToolResult, drivers.NormalizeToolData(res))
}

func (d *Driver) emitDynamicToolCompleted(item map[string]any) {
	tool, _ := item["tool"].(string)
	res := map[string]any{
		"id":     item["id"],
		"itemId": item["id"],
		"status": "completed",
	}
	if tool != "" {
		res["name"] = tool
		res["tool"] = tool
	}
	if args, ok := item["arguments"]; ok && args != nil {
		res["arguments"] = args
		res["input"] = args
	}
	if contentItems, ok := item["contentItems"]; ok && contentItems != nil {
		res["output"] = contentItems
	}
	if success, ok := item["success"].(bool); ok && !success {
		res["status"] = drivers.PhaseFailed
		res["is_error"] = true
	}
	applyToolOutcome(res, item)
	d.emit(drivers.EventToolResult, drivers.NormalizeToolData(res))
}

func (d *Driver) handleItemCompleted(params map[string]any) {
	item, ok := params["item"].(map[string]any)
	if !ok {
		return
	}
	switch typ, _ := item["type"].(string); typ {
	case "agentMessage":
		if txt, ok := item["text"].(string); ok && txt != "" {
			d.emit(drivers.EventMessage, map[string]any{"text": txt, "final": true})
		}
	case "commandExecution":
		res := map[string]any{
			"id":     item["id"],
			"itemId": item["id"],
			"kind":   drivers.ToolKindExecute,
			"status": "completed",
		}
		if cmd, ok := item["command"].(string); ok && cmd != "" {
			res["command"] = cmd
			res["name"] = cmd
		}
		if out, ok := item["aggregatedOutput"].(string); ok && out != "" {
			res["output"] = out
		}
		if exitCode, ok := item["exitCode"].(float64); ok {
			res["exitCode"] = int(exitCode)
			if int(exitCode) != 0 {
				res["status"] = drivers.PhaseFailed
				res["is_error"] = true
			}
		}
		d.closeOpenTool(drivers.ExtractToolID(res))
		d.emit(drivers.EventToolResult, res)
	case "mcpToolCall":
		d.closeOpenTool(drivers.ExtractToolID(item))
		d.emitMCPToolCompleted(item)
	case "dynamicToolCall":
		d.closeOpenTool(drivers.ExtractToolID(item))
		d.emitDynamicToolCompleted(item)
	case "fileChange":
		id := drivers.ExtractToolID(item)
		if changes, ok := item["changes"].([]any); ok {
			for _, raw := range changes {
				ch, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				path, _ := ch["path"].(string)
				diff, _ := ch["diff"].(string)
				op, _ := ch["kind"].(string)
				if op == "" {
					op = "edit"
				}
				ev := drivers.NewFileChangeEvent(id, path, op, diff, "completed")
				d.emit(ev.Type, ev.Data)
			}
		}
	}
}

func (d *Driver) handleResponse(msg map[string]any) {
	idFloat, ok := msg["id"].(float64)
	if res, hasRes := msg["result"].(map[string]any); hasRes {
		d.captureThreadID(res)
		if turn, ok := res["turn"].(map[string]any); ok {
			if tid, ok := turn["id"].(string); ok && tid != "" {
				d.mu.Lock()
				d.turnID = tid
				d.mu.Unlock()
			}
		}
		if ok {
			d.resolvePending(int64(idFloat), rpcResult{result: res})
		}
		return
	}
	if errObj, hasErr := msg["error"].(map[string]any); hasErr && ok {
		code := 0
		if c, ok := errObj["code"].(float64); ok {
			code = int(c)
		}
		errMsg := fmt.Sprint(errObj["message"])
		d.mu.Lock()
		isTurnStart := d.turnStartID > 0 && int64(idFloat) == d.turnStartID
		d.mu.Unlock()
		if isTurnStart {
			d.emit(drivers.EventError, map[string]any{"code": code, "message": errMsg})
			d.emit(drivers.EventStatus, map[string]any{"phase": drivers.PhaseFailed, "error": errMsg})
			return
		}
		d.resolvePending(int64(idFloat), rpcResult{err: fmt.Errorf("rpc error (%d): %s", code, errMsg)})
	}
}

func (d *Driver) resolvePending(id int64, res rpcResult) {
	d.mu.Lock()
	ch, exists := d.pending[id]
	if exists {
		delete(d.pending, id)
	}
	d.mu.Unlock()
	if exists {
		ch <- res
	}
}

func (d *Driver) captureThreadID(res map[string]any) {
	if tid, ok := res["threadId"].(string); ok && tid != "" {
		d.mu.Lock()
		d.sessionID = tid
		d.mu.Unlock()
		return
	}
	if thread, ok := res["thread"].(map[string]any); ok {
		if tid, ok := thread["id"].(string); ok && tid != "" {
			d.mu.Lock()
			d.sessionID = tid
			d.mu.Unlock()
		}
	}
}

func (d *Driver) emitInputRequired(id any, kind string, params map[string]any) {
	reqID := fmt.Sprint(normalizeRPCID(id))
	d.mu.Lock()
	d.rawIDs[reqID] = normalizeRPCID(id)
	d.mu.Unlock()
	ev := drivers.NewInputRequiredEvent(reqID, kind, params)
	d.emit(ev.Type, ev.Data)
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
