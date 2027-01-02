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

const testMethodInitialize = "initialize"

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
			case testMethodInitialize:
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
			case testMethodInitialize:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"protocolVersion":1}}`+"\n", id)
				}()
			case "session/load":
				go func() {
					_, _ = fmt.Fprintf(proc.outW,
						`{"jsonrpc":"2.0","id":%v,"error":{"code":-32002,"message":"session not found"}}`+"\n", id)
				}()
			case methodSessionNew:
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

func TestResolveACPModelOption(t *testing.T) {
	sessionRes := map[string]any{
		"configOptions": []any{
			map[string]any{
				"id": "model",
				"options": []any{
					map[string]any{"value": "buddy-openai/gpt-6-luna"},
					map[string]any{"value": "anthropic/claude-sonnet-4"},
					map[string]any{"value": "prov-a/shared-model"},
					map[string]any{"value": "prov-b/shared-model"},
				},
			},
		},
	}
	cases := []struct {
		name string
		res  map[string]any
		want string
		req  string
	}{
		{name: "exact match", res: sessionRes, req: "anthropic/claude-sonnet-4", want: "anthropic/claude-sonnet-4"},
		{name: "unique suffix match", res: sessionRes, req: "gpt-6-luna", want: "buddy-openai/gpt-6-luna"},
		{name: "ambiguous suffix skips", res: sessionRes, req: "shared-model", want: ""},
		{name: "unknown model skips", res: sessionRes, req: "nope", want: ""},
		{name: "missing configOptions skips", res: map[string]any{}, req: "gpt-6-luna", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveACPModelOption(tc.res, tc.req); got != tc.want {
				t.Fatalf("resolveACPModelOption(%q) = %q, want %q", tc.req, got, tc.want)
			}
		})
	}
}

func TestACPDriverCloseWithFloodedEventsAndPromptErrorAndLargeID(t *testing.T) {
	var proc *mockProc
	var promptRPCID any
	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc(func(line string) {
			var req map[string]any
			if json.Unmarshal([]byte(line), &req) != nil {
				return
			}
			method, _ := req["method"].(string)
			switch method {
			case testMethodInitialize:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"protocolVersion":1}}`+"\n", req["id"])
				}()
			case "session/new":
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"sessionId":"ses-big"}}`+"\n", req["id"])
				}()
			case "session/prompt":
				promptRPCID = req["id"]
				go func() {
					_, _ = fmt.Fprintf(proc.outW,
						`{"jsonrpc":"2.0","id":%v,"error":{"code":-32000,"message":"bad api key"}}`+"\n", promptRPCID)
				}()
			}
		})
		return proc, nil
	})
	ctx := context.Background()
	if err := d.Start(ctx, drivers.RunConfig{Binary: "/usr/local/bin/opencode", WorkDir: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	// Large integer ID >= 1_000_000 must match permOptions and RespondInput.
	go func() {
		_, _ = io.WriteString(proc.outW,
			`{"jsonrpc":"2.0","id":1000000,"method":"session/request_permission",`+
				`"params":{"options":[{"optionId":"allow-big","kind":"allow_once"}]}}`+"\n")
	}()
	ev := <-d.Events()
	if ev.Data["request_id"] != "1000000" {
		t.Fatalf("expected request_id 1000000, got %v", ev.Data["request_id"])
	}
	if err := d.RespondInput(ctx, drivers.InputResponse{RequestID: "1000000", Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(proc.stdinString(), `"optionId":"allow-big"`) ||
		!strings.Contains(proc.stdinString(), `"id":1000000`) {
		t.Fatalf("expected allow-big and numeric id:1000000, got %s", proc.stdinString())
	}

	// Prompt RPC error must emit EventError + failed status instead of hanging.
	if err := d.SendPrompt(ctx, "hello"); err != nil {
		t.Fatal(err)
	}
	evErr := <-d.Events()
	evStat := <-d.Events()
	if evErr.Type != drivers.EventError || evStat.Type != drivers.EventStatus || evStat.Data["phase"] != "failed" {
		t.Fatalf("expected EventError then failed status, got %+v and %+v", evErr, evStat)
	}

	// Flood >100 trailing events (exceeding 64-slot buffer) and confirm Close() does not deadlock.
	go func() {
		for i := 0; i < 100; i++ {
			_, _ = io.WriteString(proc.outW,
				`{"jsonrpc":"2.0","method":"session/update",`+
					`"params":{"update":{"sessionUpdate":"agent_message_chunk","text":"x"}}}`+"\n")
		}
		// 1.5 MiB single line must not truncate or crash scanner.
		big := strings.Repeat("a", 1500*1024)
		_, _ = fmt.Fprintf(proc.outW,
			`{"jsonrpc":"2.0","method":"session/update",`+
				`"params":{"update":{"sessionUpdate":"agent_message_chunk","text":"%s"}}}`+"\n", big)
		_ = proc.outW.Close()
	}()
	done := make(chan struct{})
	go func() {
		_ = d.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("context cancelled")
	}
}

func TestACPFileChangeEmittedOnlyOnCompletedUpdate(t *testing.T) {
	d := New(nil)
	d.mu.Lock()
	d.promptID = 1
	d.mu.Unlock()

	patch := "*** Begin Patch\n*** Update File: calc.py\n-a\n+b\n*** End Patch"

	// 1. Initial tool_call with patchText must emit tool_call, NOT file_change.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "tc-1",
			"title":         "apply_patch",
			"rawInput":      map[string]any{"patchText": patch},
		},
	})
	ev := <-d.Events()
	if ev.Type != drivers.EventToolCall {
		t.Fatalf("expected tool_call on initial patch call, got %q (%+v)", ev.Type, ev.Data)
	}

	// 2. Failed tool_call_update must emit tool_result with error, NOT file_change.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc-1",
			"title":         "apply_patch",
			"status":        "failed",
			"error":         "patch hunk did not match",
			"rawInput":      map[string]any{"patchText": patch},
		},
	})
	ev = <-d.Events()
	if ev.Type != drivers.EventToolResult {
		t.Fatalf("expected tool_result on failed patch update, got %q (%+v)", ev.Type, ev.Data)
	}
	if ev.Data["status"] != "failed" || ev.Data["error"] != "patch hunk did not match" {
		t.Fatalf("expected failure details preserved, got %+v", ev.Data)
	}

	// 3. Completed tool_call_update emits canonical file_change AND tool_result so the tool_call closes.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc-2",
			"title":         "apply_patch",
			"status":        "completed",
			"rawInput":      map[string]any{"patchText": patch},
		},
	})
	ev = <-d.Events()
	if ev.Type != drivers.EventFileChange {
		t.Fatalf("expected file_change on completed patch update, got %q (%+v)", ev.Type, ev.Data)
	}
	if ev.Data["path"] != "calc.py" || ev.Data["op"] != drivers.ToolKindEdit || ev.Data["key"] != "file:calc.py" {
		t.Fatalf("unexpected file_change payload: %+v", ev.Data)
	}
	evResult := <-d.Events()
	if evResult.Type != drivers.EventToolResult ||
		evResult.Data["id"] != "tc-2" ||
		evResult.Data["status"] != "completed" {
		t.Fatalf("expected closing tool_result for tc-2 after file_change, got %+v", evResult)
	}

	// 4. Diff carried only on initial tool_call is stashed and emitted on minimal completed tool_call_update.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "tc-3",
			"kind":          "edit",
			"title":         "write: ops.py",
			"content": []any{
				map[string]any{"type": "diff", "path": "ops.py", "newText": "def add(a, b): return a + b\n"},
			},
		},
	})
	ev = <-d.Events()
	if ev.Type != drivers.EventToolCall {
		t.Fatalf("expected tool_call for tc-3, got %q", ev.Type)
	}
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc-3",
			"status":        "completed",
		},
	})
	ev = <-d.Events()
	if ev.Type != drivers.EventFileChange || ev.Data["path"] != "ops.py" || ev.Data["id"] != "tc-3" {
		t.Fatalf("expected stashed file_change for ops.py on completed update, got %+v", ev)
	}
	evResult = <-d.Events()
	if evResult.Type != drivers.EventToolResult ||
		evResult.Data["id"] != "tc-3" ||
		evResult.Data["status"] != statusCompleted {
		t.Fatalf("expected closing tool_result for tc-3, got %+v", evResult)
	}
}

func TestACPFileChangeFlushAndInProgressStash(t *testing.T) {
	d := New(nil)
	d.mu.Lock()
	d.promptID = 1
	d.mu.Unlock()
	patch := "*** Begin Patch\n*** Update File: calc.py\n-a\n+b\n*** End Patch"

	// Non-terminal in_progress tool_call_update stashes patch until completed update arrives.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc-4",
			"kind":          "edit",
			"title":         "apply_patch",
			"status":        "in_progress",
			"rawInput":      map[string]any{"patchText": patch},
		},
	})
	ev := <-d.Events()
	if ev.Type != drivers.EventToolResult {
		t.Fatalf("expected tool_result for in_progress tc-4, got %q", ev.Type)
	}
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc-4",
			"status":        statusCompleted,
		},
	})
	ev = <-d.Events()
	if ev.Type != drivers.EventFileChange || ev.Data["path"] != "calc.py" || ev.Data["id"] != "tc-4" {
		t.Fatalf("expected stashed file_change for tc-4 on completed update, got %+v", ev)
	}
	evResult := <-d.Events()
	if evResult.Type != drivers.EventToolResult || evResult.Data["id"] != "tc-4" {
		t.Fatalf("expected closing tool_result for tc-4, got %+v", evResult)
	}

	// Clean prompt completion flushes unfailed stashed file_change + closing tool_result.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "tc-5",
			"kind":          "edit",
			"content": []any{
				map[string]any{"type": "diff", "path": "hello.py", "newText": "print('hi')"},
			},
		},
	})
	<-d.Events() // initial tool_call
	d.handleResponse(map[string]any{
		"id":     float64(1),
		"result": map[string]any{"stopReason": "end_turn"},
	})
	ev = <-d.Events()
	if ev.Type != drivers.EventFileChange || ev.Data["path"] != "hello.py" || ev.Data["id"] != "tc-5" {
		t.Fatalf("expected flushed file_change for tc-5 on end_turn, got %+v", ev)
	}
	evResult = <-d.Events()
	if evResult.Type != drivers.EventToolResult ||
		evResult.Data["id"] != "tc-5" ||
		evResult.Data["status"] != statusCompleted {
		t.Fatalf("expected closing tool_result for flushed tc-5, got %+v", evResult)
	}
	evStatus := <-d.Events()
	if evStatus.Type != drivers.EventStatus || evStatus.Data["phase"] != statusCompleted {
		t.Fatalf("expected completed status after flush, got %+v", evStatus)
	}

	// Cancelled stopReason does NOT flush pending file_change and emits cancelled phase.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "tc-6",
			"kind":          "edit",
			"content": []any{
				map[string]any{"type": "diff", "path": "skip.py", "newText": "x = 1"},
			},
		},
	})
	<-d.Events() // initial tool_call
	d.handleResponse(map[string]any{
		"id":     float64(1),
		"result": map[string]any{"stopReason": statusCancelled},
	})
	evStatus = <-d.Events()
	if evStatus.Type != drivers.EventStatus || evStatus.Data["phase"] != statusCancelled {
		t.Fatalf("expected cancelled status with no flushed file_change, got %+v", evStatus)
	}
}

func TestResolveACPAutoEditMode(t *testing.T) {
	resWithModes := map[string]any{
		"modes": map[string]any{
			"currentModeId": "default",
			"availableModes": []any{
				map[string]any{"id": "default"},
				map[string]any{"id": "accept_edits"},
			},
		},
	}
	if got := resolveACPAutoEditMode(resWithModes); got != "accept_edits" {
		t.Fatalf("expected accept_edits, got %q", got)
	}
	alreadySet := map[string]any{
		"modes": map[string]any{
			"currentModeId": "dont_ask",
			"availableModes": []any{
				map[string]any{"id": "accept_edits"},
			},
		},
	}
	if got := resolveACPAutoEditMode(alreadySet); got != "" {
		t.Fatalf("expected empty when currentModeId already customized, got %q", got)
	}
	if got := resolveACPAutoEditMode(map[string]any{}); got != "" {
		t.Fatalf("expected empty when modes absent, got %q", got)
	}
}

func TestIsReadOnlySkillsPermission(t *testing.T) {
	skillsRead := map[string]any{
		"toolCall": map[string]any{
			"kind": "read",
			"rawInput": map[string]any{
				"filepath":  "/run/buddy/skills/manifest.json",
				"parentDir": "/run/buddy/skills",
			},
			"locations": []any{
				map[string]any{"path": "/run/buddy/skills/manifest.json"},
			},
		},
	}
	roots := resolveSkillsRoots([]string{
		"/run/buddy/skills",
		"/home/sandbox/.agents/skills",
		"/home/sandbox/.claude/skills",
		"/home/sandbox/.hermes/skills",
	})
	if !isReadOnlySkillsPermission(skillsRead, roots) {
		t.Fatalf("expected /run/buddy/skills read to be auto-allowed")
	}

	for _, homeRoot := range []string{
		"/home/sandbox/.agents/skills/ai-sdk/SKILL.md",
		"/home/sandbox/.claude/skills/ai-sdk/references/guide.md",
		"/home/sandbox/.hermes/skills/ai-sdk/SKILL.md",
	} {
		homeRead := map[string]any{
			"toolCall": map[string]any{
				"kind":     "read",
				"rawInput": map[string]any{"filepath": homeRoot},
			},
		}
		if !isReadOnlySkillsPermission(homeRead, roots) {
			t.Fatalf("expected %s read to be auto-allowed", homeRoot)
		}
	}

	// Default roots only allow /run/buddy/skills (no legacy 4-path fallback).
	defaultRoots := resolveSkillsRoots(nil)
	if !isReadOnlySkillsPermission(skillsRead, defaultRoots) {
		t.Fatalf("expected /run/buddy/skills read to be auto-allowed under default roots")
	}
	unconfiguredHome := map[string]any{
		"toolCall": map[string]any{
			"kind":     "read",
			"rawInput": map[string]any{"filepath": "/home/sandbox/.hermes/skills/ai-sdk/SKILL.md"},
		},
	}
	if isReadOnlySkillsPermission(unconfiguredHome, defaultRoots) {
		t.Fatalf("expected unconfigured harness skills path to require approval under default roots")
	}

	mixedPath := map[string]any{
		"toolCall": map[string]any{
			"kind": "read",
			"rawInput": map[string]any{
				"filepath": "/workspace/.env",
			},
		},
	}
	if isReadOnlySkillsPermission(mixedPath, roots) {
		t.Fatalf("expected non-skills read to require approval")
	}

	skillsEdit := map[string]any{
		"toolCall": map[string]any{
			"kind": "edit",
			"rawInput": map[string]any{
				"filepath": "/run/buddy/skills/manifest.json",
			},
		},
	}
	if isReadOnlySkillsPermission(skillsEdit, roots) {
		t.Fatalf("expected edit kind to require approval even under skills path")
	}

	traversal := map[string]any{
		"toolCall": map[string]any{
			"kind": "read",
			"rawInput": map[string]any{
				"filepath": "/run/buddy/skills/../../workspace/.env",
			},
		},
	}
	if isReadOnlySkillsPermission(traversal, roots) {
		t.Fatalf("expected path traversal out of skills dir to require approval")
	}

	prefixTrick := map[string]any{
		"toolCall": map[string]any{
			"kind": "read",
			"rawInput": map[string]any{
				"filepath": "/run/buddy/skills-evil/secret",
			},
		},
	}
	if isReadOnlySkillsPermission(prefixTrick, roots) {
		t.Fatalf("expected sibling prefix path to require approval")
	}

	otherKind := map[string]any{
		"toolCall": map[string]any{
			"kind": "other",
			"rawInput": map[string]any{
				"filepath": "/run/buddy/skills/manifest.json",
			},
		},
	}
	if isReadOnlySkillsPermission(otherKind, roots) {
		t.Fatalf("expected kind=other to require approval")
	}

	emptyKind := map[string]any{
		"toolCall": map[string]any{
			"rawInput": map[string]any{
				"filepath": "/run/buddy/skills/manifest.json",
			},
		},
	}
	if isReadOnlySkillsPermission(emptyKind, roots) {
		t.Fatalf("expected empty kind to require approval")
	}
}

func TestResolveSkillsRootsSanitizes(t *testing.T) {
	got := resolveSkillsRoots([]string{
		"",
		"   ",
		"relative/skills",
		"/",
		"/run/buddy/skills/../skills",
		"/custom/skills/",
		"/custom/skills",
	})
	if len(got) != 2 || got[0] != "/run/buddy/skills" || got[1] != "/custom/skills" {
		t.Fatalf("unexpected sanitized roots: %v", got)
	}
}

func TestACPOpenToolClosesOnPromptResponse(t *testing.T) {
	d := New(nil)
	d.mu.Lock()
	d.promptID = 1
	d.mu.Unlock()

	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "tc-open-1",
			"kind":          "edit",
			"title":         "write: app.go",
			"content": []any{
				map[string]any{"type": "diff", "path": "app.go", "newText": "package main\n"},
			},
		},
	})
	ev := <-d.Events()
	if ev.Type != drivers.EventToolCall {
		t.Fatalf("expected tool_call, got %+v", ev)
	}

	// Final tool_call_update omits status: remains a delta and keeps tool open.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "tc-open-1",
			"output":        "wrote app.go",
		},
	})
	ev = <-d.Events()
	if ev.Type != drivers.EventToolResult || ev.Data["delta"] != true || ev.Data["output"] != "wrote app.go" {
		t.Fatalf("expected delta tool_result without premature close, got %+v", ev)
	}

	// Prompt response finishes the turn: flushes pending file_change and closes tc-open-1.
	d.handleResponse(map[string]any{
		"id":     float64(1),
		"result": map[string]any{"stopReason": "end_turn"},
	})
	evFC := <-d.Events()
	if evFC.Type != drivers.EventFileChange || evFC.Data["path"] != "app.go" || evFC.Data["id"] != "tc-open-1" {
		t.Fatalf("expected flushed file_change for tc-open-1, got %+v", evFC)
	}
	assertSyntheticToolClose(t, <-d.Events(), "tc-open-1")
	evStatus := <-d.Events()
	if evStatus.Type != drivers.EventStatus || evStatus.Data["phase"] != statusCompleted {
		t.Fatalf("expected completed status, got %+v", evStatus)
	}
}

func TestACPOpenToolStreamingDeltasStayOpen(t *testing.T) {
	d := New(nil)
	d.mu.Lock()
	d.promptID = 2
	d.mu.Unlock()

	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "tc-stream-1",
			"kind":          "execute",
			"title":         "bash",
		},
	})
	ev := <-d.Events()
	if ev.Type != drivers.EventToolCall {
		t.Fatalf("expected tool_call, got %+v", ev)
	}

	for _, chunk := range []string{"line 1\n", "line 2\n", "line 3\n"} {
		d.handleUpdate(map[string]any{
			"update": map[string]any{
				"sessionUpdate": "tool_call_update",
				"toolCallId":    "tc-stream-1",
				"output":        chunk,
			},
		})
		ev = <-d.Events()
		if ev.Type != drivers.EventToolResult || ev.Data["delta"] != true || ev.Data["output"] != chunk {
			t.Fatalf("expected delta chunk %q, got %+v", chunk, ev)
		}
		if _, hasStatus := ev.Data["status"]; hasStatus {
			t.Fatalf("expected no premature status on streaming delta, got %+v", ev.Data)
		}
	}

	// Prompt response closes the open streaming tool cleanly.
	d.handleResponse(map[string]any{
		"id":     float64(2),
		"result": map[string]any{"stopReason": "end_turn"},
	})
	assertSyntheticToolClose(t, <-d.Events(), "tc-stream-1")
	evStatus := <-d.Events()
	if evStatus.Type != drivers.EventStatus || evStatus.Data["phase"] != statusCompleted {
		t.Fatalf("expected completed status, got %+v", evStatus)
	}
}

func TestACPOpenToolFlushesOnCancelAndEOF(t *testing.T) {
	var proc *mockProc
	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc(func(line string) {
			var req map[string]any
			if json.Unmarshal([]byte(line), &req) != nil {
				return
			}
			switch req["method"] {
			case testMethodInitialize:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"protocolVersion":1}}`+"\n", req["id"])
				}()
			case methodSessionNew:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"sessionId":"ses-eof"}}`+"\n", req["id"])
				}()
			}
		})
		return proc, nil
	})
	ctx := context.Background()
	if err := d.Start(ctx, drivers.RunConfig{Binary: "/usr/local/bin/opencode", WorkDir: "/workspace"}); err != nil {
		t.Fatal(err)
	}
	if err := d.SendPrompt(ctx, "run"); err != nil {
		t.Fatal(err)
	}

	// Tool 1 opened with pending file change then flushed via Cancel.
	d.handleUpdate(map[string]any{
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "tc-cancel-1",
			"kind":          "edit",
			"title":         "write: cancelled.go",
			"content": []any{
				map[string]any{"type": "diff", "path": "cancelled.go", "newText": "package main\n"},
			},
		},
	})
	<-d.Events()
	if err := d.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	assertSyntheticToolCloseWithStatus(t, <-d.Events(), "tc-cancel-1", statusCancelled)

	// Tool 2 opened with pending file change then stream reaches EOF without session/prompt response.
	_, _ = io.WriteString(proc.outW,
		`{"jsonrpc":"2.0","method":"session/update",`+
			`"params":{"update":{"sessionUpdate":"tool_call","toolCallId":"tc-eof-1","kind":"edit","title":"write: eof.go",`+
			`"content":[{"type":"diff","path":"eof.go","newText":"package main\n"}]}}}`+"\n")
	_ = proc.outW.Close()

	evCall := <-d.Events()
	if evCall.Type != drivers.EventToolCall {
		t.Fatalf("expected tool_call for tc-eof-1, got %+v", evCall)
	}
	assertSyntheticToolCloseWithStatus(t, <-d.Events(), "tc-eof-1", drivers.PhaseFailed)
	if _, ok := <-d.Events(); ok {
		t.Fatalf("expected events channel closed after EOF")
	}
	_ = d.Close()
}

func assertSyntheticToolClose(t *testing.T, ev drivers.Event, toolID string) {
	t.Helper()
	assertSyntheticToolCloseWithStatus(t, ev, toolID, statusCompleted)
}

func assertSyntheticToolCloseWithStatus(t *testing.T, ev drivers.Event, toolID, wantStatus string) {
	t.Helper()
	if ev.Type != drivers.EventToolResult ||
		ev.Data["id"] != toolID ||
		ev.Data["key"] != "tool:"+toolID ||
		ev.Data["status"] != wantStatus {
		t.Fatalf("expected synthetic closing tool_result (%s) for %s, got %+v", wantStatus, toolID, ev)
	}
	if _, hasDelta := ev.Data["delta"]; hasDelta {
		t.Fatalf("synthetic closing tool_result must not set delta: %+v", ev.Data)
	}
	if _, hasOutput := ev.Data["output"]; hasOutput {
		t.Fatalf("synthetic closing tool_result must not overwrite output: %+v", ev.Data)
	}
}
