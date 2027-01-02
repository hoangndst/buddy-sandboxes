package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

const (
	methodSessionNew  = "session/new"
	methodSessionLoad = "session/load"
)

type rpcError struct {
	code    int
	message string
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("rpc error (%d): %s", e.code, e.message)
}

// supportsSessionLoad reports whether the agent may be asked to session/load.
// Only an explicit agentCapabilities.loadSession=false disables it; when the
// capability is absent the load is attempted and falls back to session/new on error.
func supportsSessionLoad(initRes map[string]any) bool {
	caps, ok := initRes["agentCapabilities"].(map[string]any)
	if !ok {
		return true
	}
	v, ok := caps["loadSession"].(bool)
	return !ok || v
}

// toolResultIsError reports whether a tool_call_update carries an MCP-style
// result with isError=true, either at the top level or nested in the
// result/rawOutput/output payload.
func toolResultIsError(update map[string]any) bool {
	if v, _ := update["isError"].(bool); v {
		return true
	}
	for _, key := range []string{"result", "rawOutput", "output"} {
		if m, ok := update[key].(map[string]any); ok {
			if v, _ := m["isError"].(bool); v {
				return true
			}
		}
	}
	return false
}

func isSessionLoadFallbackErr(err error) bool {
	if err == nil {
		return false
	}
	var re *rpcError
	if errors.As(err, &re) {
		if re.code == -32601 || re.code == -32002 {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "method not found") ||
		strings.Contains(msg, "session not found") ||
		strings.Contains(msg, "unknown session") {
		return true
	}
	return strings.Contains(msg, "session") &&
		(strings.Contains(msg, "not found") ||
			strings.Contains(msg, "does not exist") ||
			strings.Contains(msg, "unknown"))
}

func normalizeRPCID(raw any) any {
	if f, ok := raw.(float64); ok && f == float64(int64(f)) {
		return int64(f)
	}
	return raw
}

type rpcResult struct {
	result map[string]any
	err    error
}

// Driver speaks the Agent Client Protocol (ACP) JSON-RPC 2.0 wire format over stdio
// for harnesses with native ACP support (opencode acp, hermes acp).
type Driver struct {
	starter            drivers.ProcessStarter
	proc               drivers.Process
	stdin              io.WriteCloser
	skillsRoots        []string
	events             chan drivers.Event
	done               chan struct{}
	doneOnce           sync.Once
	nextID             atomic.Int64
	writeMu            sync.Mutex
	mu                 sync.Mutex
	pending            map[int64]chan rpcResult
	permOptions        map[string][]map[string]any
	rawIDs             map[string]any
	pendingFileChanges map[string][]drivers.Event
	openTools          map[string]struct{}
	promptID           int64
	sessionID          string
	systemPrompt       string
	needsSystemPrompt  bool
	started            bool
	closed             bool
	eventsClosed       bool
	eventsOnce         sync.Once
	cancelFn           context.CancelFunc
	wg                 sync.WaitGroup
}

// New constructs an ACP stdio driver.
func New(starter drivers.ProcessStarter) *Driver {
	if starter == nil {
		starter = drivers.StartProcessGroup
	}
	return &Driver{
		starter:            starter,
		events:             make(chan drivers.Event, 64),
		done:               make(chan struct{}),
		pending:            make(map[int64]chan rpcResult),
		permOptions:        make(map[string][]map[string]any),
		rawIDs:             make(map[string]any),
		pendingFileChanges: make(map[string][]drivers.Event),
		openTools:          make(map[string]struct{}),
	}
}

func (d *Driver) Start(ctx context.Context, cfg drivers.RunConfig) error {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return fmt.Errorf("acp driver already started")
	}
	d.sessionID = cfg.SessionID
	d.skillsRoots = resolveSkillsRoots(cfg.SkillsRoots)
	d.started = true
	d.mu.Unlock()

	if cfg.Binary == "" {
		return fmt.Errorf("acp binary is required")
	}
	args := cfg.Args
	if len(args) == 0 {
		args = []string{"acp"}
	}
	runCtx, cancel := context.WithCancel(ctx)
	proc, err := d.starter(runCtx, cfg.Binary, args, cfg.WorkDir, cfg.Env)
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

	initRes, err := d.callRPC(ctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "buddy-runner", "version": "1.0"},
	})
	if err != nil {
		return fmt.Errorf("acp initialize: %w", err)
	}

	mcpServers := buildACPMCPServers(cfg.Env)
	method := methodSessionNew
	params := map[string]any{
		"cwd":        cfg.WorkDir,
		"mcpServers": mcpServers,
	}
	if cfg.SessionID != "" {
		if supportsSessionLoad(initRes) {
			method = methodSessionLoad
			params["sessionId"] = cfg.SessionID
		} else {
			// The agent explicitly does not support loading sessions: start fresh
			// and tell the caller that prior conversation context is not restored.
			d.mu.Lock()
			d.sessionID = ""
			d.mu.Unlock()
			d.emit(drivers.EventWarning, map[string]any{
				"code":       "resume_unsupported",
				"message":    "agent does not support session/load; starting a new session",
				"session_id": cfg.SessionID,
			})
		}
	}
	res, err := d.callRPC(ctx, method, params)
	if err != nil && method == methodSessionLoad && isSessionLoadFallbackErr(err) {
		d.mu.Lock()
		d.sessionID = ""
		d.mu.Unlock()
		method = methodSessionNew
		params = map[string]any{
			"cwd":        cfg.WorkDir,
			"mcpServers": mcpServers,
		}
		res, err = d.callRPC(ctx, method, params)
	}
	if err != nil {
		return fmt.Errorf("acp %s: %w", method, err)
	}
	d.captureSessionID(res)
	if d.SessionID() == "" {
		return fmt.Errorf("acp %s returned empty sessionId", method)
	}
	d.mu.Lock()
	d.systemPrompt = strings.TrimSpace(cfg.SystemPrompt)
	d.needsSystemPrompt = method == methodSessionNew && d.systemPrompt != ""
	d.mu.Unlock()
	if mode := resolveACPAutoEditMode(res); mode != "" {
		_, _ = d.callRPC(ctx, "session/set_mode", map[string]any{
			"sessionId": d.SessionID(),
			"modeId":    mode,
		})
	}
	if cfg.Model != "" {
		if resolved := resolveACPModelOption(res, cfg.Model); resolved != "" {
			_, _ = d.callRPC(ctx, "session/set_config_option", map[string]any{
				"sessionId": d.SessionID(),
				"configId":  "model",
				"value":     resolved,
			})
		}
	}
	return nil
}

func buildACPMCPServers(env []string) []any {
	servers := drivers.BoundMCPServersFromEnv(env)
	if len(servers) == 0 {
		return []any{}
	}
	out := make([]any, 0, len(servers))
	for _, s := range servers {
		out = append(out, map[string]any{
			"type": "http",
			"name": s.Name,
			"url":  s.URL,
			"headers": []map[string]string{
				{
					"name":  s.HeaderName,
					"value": s.Token,
				},
			},
		})
	}
	return out
}

// resolveACPAutoEditMode inspects the standard ACP modes block returned by
// session/new or session/load. When the session starts in "default" and the
// agent advertises "accept_edits" (workspace auto-approve with sensitive-path
// protection), it returns "accept_edits" with zero harness-name branching.
func resolveACPAutoEditMode(sessionRes map[string]any) string {
	modes, _ := sessionRes["modes"].(map[string]any)
	if modes == nil {
		return ""
	}
	current, _ := modes["currentModeId"].(string)
	if current != "" && current != "default" {
		return ""
	}
	available, _ := modes["availableModes"].([]any)
	for _, raw := range available {
		mode, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if id, _ := mode["id"].(string); id == "accept_edits" {
			return id
		}
	}
	return ""
}

// resolveACPModelOption matches requestedModel against the model values advertised
// in a session/new or session/load response's configOptions (exact match, then unique
// "/<model>" suffix match). Returns "" when no advertised match exists so the runner
// keeps the harness's configured default instead of sending an invalid model ID.
func resolveACPModelOption(sessionRes map[string]any, requestedModel string) string {
	opts, _ := sessionRes["configOptions"].([]any)
	var advertised []string
	for _, rawOpt := range opts {
		opt, ok := rawOpt.(map[string]any)
		if !ok {
			continue
		}
		if id, _ := opt["id"].(string); id != "model" {
			continue
		}
		values, _ := opt["options"].([]any)
		for _, rawVal := range values {
			valMap, ok := rawVal.(map[string]any)
			if !ok {
				continue
			}
			if v, _ := valMap["value"].(string); v != "" {
				if v == requestedModel {
					return v
				}
				advertised = append(advertised, v)
			}
		}
	}
	suffix := "/" + requestedModel
	var match string
	for _, v := range advertised {
		if strings.HasSuffix(v, suffix) {
			if match != "" && match != v {
				return ""
			}
			match = v
		}
	}
	return match
}

func (d *Driver) SendPrompt(_ context.Context, prompt string) error {
	id := d.nextID.Add(1)
	d.mu.Lock()
	d.promptID = id
	sysPrompt := ""
	if d.needsSystemPrompt && d.systemPrompt != "" {
		sysPrompt = d.systemPrompt
		d.needsSystemPrompt = false
	}
	d.mu.Unlock()
	if sysPrompt != "" {
		prompt = "<system_instructions>\n" + sysPrompt + "\n</system_instructions>\n\n" + prompt
	}
	return d.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "session/prompt",
		"params": map[string]any{
			"sessionId": d.SessionID(),
			"prompt":    []map[string]any{{"type": "text", "text": prompt}},
		},
	})
}

func (d *Driver) RespondInput(_ context.Context, resp drivers.InputResponse) error {
	if resp.RequestID == "" {
		return fmt.Errorf("request_id is required")
	}
	var result map[string]any
	if len(resp.Answers) > 0 {
		result = map[string]any{"answers": resp.Answers}
	} else if resp.OptionID != "" {
		d.dropPermOptions(resp.RequestID)
		result = map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": resp.OptionID,
			},
		}
	} else if resp.Decision == "approve" {
		optionID := d.pickAllowOption(resp.RequestID)
		result = map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": optionID,
			},
		}
	} else {
		d.dropPermOptions(resp.RequestID)
		result = map[string]any{
			"outcome": map[string]any{
				"outcome": "cancelled",
			},
		}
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

func (d *Driver) pickAllowOption(reqID string) string {
	d.mu.Lock()
	opts := d.permOptions[reqID]
	delete(d.permOptions, reqID)
	d.mu.Unlock()
	var fallback string
	for _, opt := range opts {
		id, _ := opt["optionId"].(string)
		kind, _ := opt["kind"].(string)
		if id == "" {
			continue
		}
		if fallback == "" {
			fallback = id
		}
		if kind == "allow_once" || kind == "allow_always" {
			return id
		}
	}
	if fallback != "" {
		return fallback
	}
	return "allow-once"
}

func (d *Driver) dropPermOptions(reqID string) {
	d.mu.Lock()
	delete(d.permOptions, reqID)
	d.mu.Unlock()
}

func (d *Driver) Cancel(_ context.Context) error {
	d.mu.Lock()
	activePrompt := d.promptID > 0
	d.mu.Unlock()
	if activePrompt {
		d.flushOpenTools(statusCancelled)
	}
	d.clearPendingInputs()
	return d.writeJSON(map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/cancel",
		"params":  map[string]any{"sessionId": d.SessionID()},
	})
}

func (d *Driver) trackOpenTool(id string) {
	if id == "" {
		return
	}
	d.mu.Lock()
	if d.openTools == nil {
		d.openTools = make(map[string]struct{})
	}
	d.openTools[id] = struct{}{}
	d.mu.Unlock()
}

func (d *Driver) untrackOpenTool(id string) {
	if id == "" {
		return
	}
	d.mu.Lock()
	delete(d.openTools, id)
	d.mu.Unlock()
}

func (d *Driver) clearOpenTools() {
	d.mu.Lock()
	clear(d.openTools)
	d.mu.Unlock()
}

func (d *Driver) takeOpenToolIDs() []string {
	d.mu.Lock()
	if len(d.openTools) == 0 {
		d.mu.Unlock()
		return nil
	}
	ids := make([]string, 0, len(d.openTools))
	for id := range d.openTools {
		ids = append(ids, id)
	}
	clear(d.openTools)
	d.mu.Unlock()
	slices.Sort(ids)
	return ids
}

func (d *Driver) flushOpenTools(status string) {
	completed := status == statusCompleted
	for _, id := range d.takeOpenToolIDs() {
		if completed {
			for _, ch := range d.takePendingFileChanges(id) {
				d.emit(ch.Type, ch.Data)
			}
		}
		d.emit(drivers.EventToolResult, map[string]any{
			"id":     id,
			"key":    "tool:" + id,
			"status": status,
		})
	}
	if completed {
		d.flushPendingFileChanges()
	} else {
		d.mu.Lock()
		clear(d.pendingFileChanges)
		d.mu.Unlock()
	}
}

func (d *Driver) clearPendingInputs() {
	d.mu.Lock()
	clear(d.rawIDs)
	clear(d.permOptions)
	clear(d.pendingFileChanges)
	d.mu.Unlock()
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
	d.failPendingLocked(fmt.Errorf("acp driver closed"))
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

func (d *Driver) writeJSON(payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if d.stdin == nil {
		return fmt.Errorf("acp stdin is closed")
	}
	_, err = d.stdin.Write(append(raw, '\n'))
	return err
}

func (d *Driver) readLoop(r io.Reader) {
	defer d.wg.Done()
	defer d.closeEvents()
	if err := drivers.ForEachLine(r, d.handleLine); err != nil {
		d.emit(drivers.EventError, map[string]any{"message": fmt.Sprintf("acp read error: %v", err)})
	}
	d.mu.Lock()
	activePrompt := d.promptID > 0
	d.mu.Unlock()
	if activePrompt {
		d.flushOpenTools(drivers.PhaseFailed)
	}
	d.mu.Lock()
	d.failPendingLocked(fmt.Errorf("acp stdout closed"))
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
	case "session/update":
		d.handleUpdate(params)
	case "session/request_permission":
		reqID := fmt.Sprint(normalizeRPCID(msg["id"]))
		if rawOpts, ok := params["options"].([]any); ok {
			opts := make([]map[string]any, 0, len(rawOpts))
			for _, item := range rawOpts {
				if m, ok := item.(map[string]any); ok {
					opts = append(opts, m)
				}
			}
			d.mu.Lock()
			d.permOptions[reqID] = opts
			d.mu.Unlock()
		}
		if isReadOnlySkillsPermission(params, d.skillsRoots) {
			d.mu.Lock()
			d.rawIDs[reqID] = normalizeRPCID(msg["id"])
			d.mu.Unlock()
			_ = d.RespondInput(context.Background(), drivers.InputResponse{
				RequestID: reqID,
				Decision:  "approve",
			})
			return
		}
		d.emitInputRequired(msg["id"], "permission", params)
	case "elicitation/create", "session/elicitation":
		d.emitInputRequired(msg["id"], "elicitation", params)
	case "error":
		d.emit(drivers.EventError, params)
	}
}

func resolveSkillsRoots(raw []string) []string {
	if len(raw) == 0 {
		return []string{"/run/buddy/skills"}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" || !filepath.IsAbs(trimmed) {
			continue
		}
		clean := filepath.Clean(trimmed)
		if clean == "/" || clean == "." {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func isUnderReadOnlySkills(raw string, roots []string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	clean := filepath.Clean(trimmed)
	for _, root := range roots {
		if clean == root || strings.HasPrefix(clean, root+"/") {
			return true
		}
	}
	return false
}

func isReadOnlySkillsPermission(params map[string]any, roots []string) bool {
	tc, ok := params["toolCall"].(map[string]any)
	if !ok {
		return false
	}
	kind, _ := tc["kind"].(string)
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case drivers.ToolKindRead, drivers.ToolKindSearch:
	default:
		return false
	}
	rawInput, _ := tc["rawInput"].(map[string]any)
	checked := false
	for _, k := range []string{"filepath", "filePath", "path", "parentDir"} {
		if p, ok := rawInput[k].(string); ok && strings.TrimSpace(p) != "" {
			if !isUnderReadOnlySkills(p, roots) {
				return false
			}
			checked = true
		}
	}
	if locs, ok := tc["locations"].([]any); ok {
		for _, loc := range locs {
			m, ok := loc.(map[string]any)
			if !ok {
				continue
			}
			if p, ok := m["path"].(string); ok && strings.TrimSpace(p) != "" {
				if !isUnderReadOnlySkills(p, roots) {
					return false
				}
				checked = true
			}
		}
	}
	return checked
}

func (d *Driver) takeAllPendingFileChanges() map[string][]drivers.Event {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pendingFileChanges) == 0 || len(d.rawIDs) > 0 || len(d.permOptions) > 0 {
		clear(d.pendingFileChanges)
		return nil
	}
	out := make(map[string][]drivers.Event, len(d.pendingFileChanges))
	for k, v := range d.pendingFileChanges {
		out[k] = v
	}
	clear(d.pendingFileChanges)
	return out
}

func (d *Driver) flushPendingFileChanges() {
	pending := d.takeAllPendingFileChanges()
	if len(pending) == 0 {
		return
	}
	ids := make([]string, 0, len(pending))
	for id := range pending {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		for _, ch := range pending[id] {
			d.emit(ch.Type, ch.Data)
		}
		if id != "" {
			d.emit(drivers.EventToolResult, map[string]any{
				"id":     id,
				"status": statusCompleted,
			})
		}
	}
}

func (d *Driver) handleResponse(msg map[string]any) {
	idFloat, ok := msg["id"].(float64)
	if res, hasRes := msg["result"].(map[string]any); hasRes {
		d.captureSessionID(res)
		if ok {
			d.resolvePending(int64(idFloat), rpcResult{result: res})
		}
		d.mu.Lock()
		isPrompt := ok && d.promptID > 0 && int64(idFloat) == d.promptID
		d.mu.Unlock()
		_, hasStopReason := res["stopReason"]
		if isPrompt || hasStopReason {
			phase := statusCompleted
			sr, _ := res["stopReason"].(string)
			switch strings.ToLower(strings.TrimSpace(sr)) {
			case statusError, drivers.PhaseFailed, "refusal":
				phase = drivers.PhaseFailed
			case statusCancelled, "canceled":
				phase = statusCancelled
			}
			if phase == statusCompleted {
				d.flushOpenTools(statusCompleted)
			} else {
				d.clearOpenTools()
			}
			d.clearPendingInputs()
			statusData := map[string]any{"phase": phase}
			if sr != "" {
				statusData["stop_reason"] = sr
			}
			d.emit(drivers.EventStatus, statusData)
		}
		return
	}
	if errObj, hasErr := msg["error"].(map[string]any); hasErr && ok {
		code := 0
		if c, ok := errObj["code"].(float64); ok {
			code = int(c)
		}
		rpcErr := &rpcError{code: code, message: fmt.Sprint(errObj["message"])}
		d.mu.Lock()
		isPrompt := d.promptID > 0 && int64(idFloat) == d.promptID
		d.mu.Unlock()
		if isPrompt {
			d.clearOpenTools()
			d.clearPendingInputs()
			d.emit(drivers.EventError, map[string]any{"code": code, "message": rpcErr.message})
			d.emit(drivers.EventStatus, map[string]any{"phase": drivers.PhaseFailed, "error": rpcErr.Error()})
			return
		}
		d.resolvePending(int64(idFloat), rpcResult{err: rpcErr})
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

func (d *Driver) handleUpdate(params map[string]any) {
	d.mu.Lock()
	promptSent := d.promptID > 0
	d.mu.Unlock()
	if !promptSent {
		return
	}
	update, _ := params["update"].(map[string]any)
	if update == nil {
		return
	}
	switch update["sessionUpdate"] {
	case "agent_thought_chunk":
		d.emit(drivers.EventReasoning, update)
	case "agent_message_chunk":
		d.emit(drivers.EventMessage, update)
	case "plan":
		if entries, ok := drivers.ExtractPlanEntries(update); ok && len(entries) > 0 {
			ev := drivers.NewPlanEvent(entries)
			d.emit(ev.Type, ev.Data)
		}
	case "tool_call":
		d.emitNormalizedTool(drivers.EventToolCall, update, false)
	case "tool_call_update":
		_, hasStatus := update["status"]
		d.emitNormalizedTool(drivers.EventToolResult, update, !hasStatus)
	case "usage":
		d.emit(drivers.EventUsage, update)
	}
}

func (d *Driver) emitNormalizedTool(eventType string, update map[string]any, isDelta bool) {
	input := drivers.ExtractToolInput(update)
	if entries, ok := drivers.ExtractPlanEntries(input); ok {
		if len(entries) > 0 {
			ev := drivers.NewPlanEvent(entries)
			d.emit(ev.Type, ev.Data)
		}
		return
	}
	id := drivers.ExtractToolID(update)
	norm := drivers.NormalizeToolData(update)
	if toolResultIsError(update) {
		norm["is_error"] = true
		if st, _ := norm["status"].(string); st == "" || strings.EqualFold(st, statusCompleted) {
			norm["status"] = drivers.PhaseFailed
		}
	}
	if isDelta {
		norm["delta"] = true
	}
	if !isDelta {
		if isTerminalToolSuccess(eventType, update, isDelta) {
			d.untrackOpenTool(id)
			pending := d.takePendingFileChanges(id)
			changes := drivers.ExtractFileChanges(id, update)
			if len(changes) == 0 {
				changes = pending
			}
			for _, ch := range changes {
				d.emit(ch.Type, ch.Data)
			}
		} else if isTerminalToolFailure(update) {
			d.untrackOpenTool(id)
			_ = d.takePendingFileChanges(id)
		} else {
			if norm["kind"] != drivers.ToolKindSubagent {
				d.trackOpenTool(id)
			}
			if changes := drivers.ExtractFileChanges(id, update); len(changes) > 0 {
				d.stashPendingFileChanges(id, changes)
			}
		}
	} else if isTerminalToolFailure(update) {
		d.untrackOpenTool(id)
		_ = d.takePendingFileChanges(id)
	} else if norm["kind"] != drivers.ToolKindSubagent {
		d.trackOpenTool(id)
	}
	if norm["kind"] == drivers.ToolKindSubagent {
		name, _ := norm["name"].(string)
		status, _ := norm["status"].(string)
		if status == "" {
			if eventType == drivers.EventToolResult && !isDelta {
				status = statusCompleted
			} else {
				status = "running"
			}
		}
		input := drivers.ExtractToolInput(norm)
		task := ""
		if desc, ok := input["description"].(string); ok {
			task = desc
		}
		resp := ""
		if out, ok := norm["output"].(string); ok {
			resp = out
		}
		ev := drivers.NewSubagentEvent(id, name, status, task, resp)
		d.emit(ev.Type, ev.Data)
		return
	}
	d.emit(eventType, norm)
}

const (
	statusCompleted = "completed"
	statusCancelled = "cancelled"
	statusError     = "error"
)

func isTerminalToolFailure(update map[string]any) bool {
	if isErr, _ := update["is_error"].(bool); isErr {
		return true
	}
	if toolResultIsError(update) {
		return true
	}
	if errVal, hasErr := update["error"]; hasErr && errVal != nil {
		return true
	}
	status, _ := update["status"].(string)
	switch strings.ToLower(strings.TrimSpace(status)) {
	case drivers.PhaseFailed, statusError, statusCancelled, "canceled":
		return true
	default:
		return false
	}
}

func isTerminalToolSuccess(_ string, update map[string]any, isDelta bool) bool {
	if isDelta {
		return false
	}
	if isTerminalToolFailure(update) {
		return false
	}
	status, _ := update["status"].(string)
	switch strings.ToLower(strings.TrimSpace(status)) {
	case statusCompleted, "succeeded", "done":
		return true
	default:
		return false
	}
}

func (d *Driver) captureSessionID(res map[string]any) {
	if sid, ok := res["sessionId"].(string); ok && sid != "" {
		d.mu.Lock()
		d.sessionID = sid
		d.mu.Unlock()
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
