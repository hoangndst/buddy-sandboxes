package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

func TestACPSkipsSessionLoadWhenUnsupported(t *testing.T) {
	var proc *mockProc
	var mu sync.Mutex
	var order []string

	d := New(func(_ context.Context, _ string, _ []string, _ string, _ []string) (drivers.Process, error) {
		proc = newMockProc(func(line string) {
			var req map[string]any
			if json.Unmarshal([]byte(line), &req) != nil {
				return
			}
			method, _ := req["method"].(string)
			mu.Lock()
			order = append(order, method)
			mu.Unlock()
			id := req["id"]
			switch method {
			case testMethodInitialize:
				go func() {
					_, _ = fmt.Fprintf(proc.outW,
						`{"jsonrpc":"2.0","id":%v,"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":false}}}`+"\n", id)
				}()
			case methodSessionNew:
				go func() {
					_, _ = fmt.Fprintf(proc.outW, `{"jsonrpc":"2.0","id":%v,"result":{"sessionId":"fresh-1"}}`+"\n", id)
				}()
			}
		})
		return proc, nil
	})
	if err := d.Start(context.Background(), drivers.RunConfig{
		Binary:    "/usr/local/bin/agent",
		SessionID: "old-1",
		WorkDir:   "/workspace",
	}); err != nil {
		t.Fatal(err)
	}
	if d.SessionID() != "fresh-1" {
		t.Fatalf("expected fresh-1, got %q", d.SessionID())
	}
	select {
	case ev := <-d.Events():
		if ev.Type != drivers.EventWarning || ev.Data["code"] != "resume_unsupported" {
			t.Fatalf("expected resume_unsupported warning, got %+v", ev)
		}
	default:
		t.Fatal("expected resume_unsupported warning event")
	}
	mu.Lock()
	got := strings.Join(order, ",")
	mu.Unlock()
	if got != "initialize,session/new" {
		t.Fatalf("expected initialize,session/new, got %s", got)
	}
	_ = proc.outW.Close()
	_ = d.Close()
}

func TestSupportsSessionLoad(t *testing.T) {
	cases := []struct {
		name string
		res  map[string]any
		want bool
	}{
		{"nil result", nil, true},
		{"no capabilities", map[string]any{}, true},
		{"capability absent", map[string]any{"agentCapabilities": map[string]any{}}, true},
		{"enabled", map[string]any{"agentCapabilities": map[string]any{"loadSession": true}}, true},
		{"disabled", map[string]any{"agentCapabilities": map[string]any{"loadSession": false}}, false},
	}
	for _, tc := range cases {
		if got := supportsSessionLoad(tc.res); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestACPMCPResultIsErrorSurfacedAsFailed(t *testing.T) {
	cases := map[string]map[string]any{
		"rawOutput": {"rawOutput": map[string]any{"isError": true, "content": []any{}}},
		"result":    {"result": map[string]any{"isError": true}},
		"top level": {"isError": true},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			d := New(nil)
			d.mu.Lock()
			d.promptID = 1
			d.mu.Unlock()
			update := map[string]any{
				"sessionUpdate": "tool_call_update",
				"toolCallId":    "mcp-1",
				"title":         "platform/tool",
				"status":        "completed",
			}
			for k, v := range extra {
				update[k] = v
			}
			d.trackOpenTool("mcp-1")
			d.handleUpdate(map[string]any{"update": update})
			ev := <-d.Events()
			if ev.Type != drivers.EventToolResult {
				t.Fatalf("expected tool_result, got %q", ev.Type)
			}
			if ev.Data["is_error"] != true || ev.Data["status"] != drivers.PhaseFailed {
				t.Fatalf("expected is_error and failed status, got %+v", ev.Data)
			}
			if ids := d.takeOpenToolIDs(); len(ids) != 0 {
				t.Fatalf("expected tool closed, still open: %v", ids)
			}
		})
	}
}

func TestACPToolResultWithoutErrorStaysCompleted(t *testing.T) {
	d := New(nil)
	d.mu.Lock()
	d.promptID = 1
	d.mu.Unlock()
	d.handleUpdate(map[string]any{"update": map[string]any{
		"sessionUpdate": "tool_call_update",
		"toolCallId":    "mcp-2",
		"title":         "platform/tool",
		"status":        "completed",
		"rawOutput":     map[string]any{"isError": false},
	}})
	ev := <-d.Events()
	if ev.Data["status"] != "completed" {
		t.Fatalf("expected completed, got %+v", ev.Data)
	}
	if _, has := ev.Data["is_error"]; has {
		t.Fatalf("unexpected is_error: %+v", ev.Data)
	}
}

func TestACPStartUsesManifestArgsWithoutDuplicate(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{name: "empty defaults to acp", in: nil, want: []string{"acp"}},
		{name: "manifest acp not duplicated", in: []string{"acp"}, want: []string{"acp"}},
		{name: "custom args pass through", in: []string{"serve", "--acp"}, want: []string{"serve", "--acp"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotArgs []string
			starter := func(_ context.Context, _ string, args []string, _ string, _ []string) (drivers.Process, error) {
				gotArgs = append([]string(nil), args...)
				return nil, fmt.Errorf("stop after capture")
			}
			d := New(starter)
			_ = d.Start(context.Background(), drivers.RunConfig{
				Binary: "/usr/local/bin/buddy-harness",
				Args:   tc.in,
			})
			if len(gotArgs) != len(tc.want) {
				t.Fatalf("got args %v, want %v", gotArgs, tc.want)
			}
			for i := range tc.want {
				if gotArgs[i] != tc.want[i] {
					t.Fatalf("got args %v, want %v", gotArgs, tc.want)
				}
			}
		})
	}
}
