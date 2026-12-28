package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type fakePlatformMCPCaller struct {
	issued    int
	activated int
	revoked   int
	lastToken string
}

func (f *fakePlatformMCPCaller) IssueCapability(_ context.Context, _ connectors.IssueCapabilityInput) (string, *connectors.Capability, error) {
	f.issued++
	f.lastToken = "cap-secret-tok"
	return f.lastToken, &connectors.Capability{ID: "ccap_1", TokenHash: []byte{1, 2, 3}}, nil
}

func (f *fakePlatformMCPCaller) ActivateCapability(_ context.Context, _ []byte, _ string) error {
	f.activated++
	return nil
}

func (f *fakePlatformMCPCaller) RevokeCapability(_ context.Context, _ []byte) error {
	f.revoked++
	return nil
}

type fakePlatformMCPScheduleWriter struct {
	schedules map[string]store.Schedule
	mutations int
	maxMut    int
}

func (f *fakePlatformMCPScheduleWriter) ConsumePlatformMCPMutation(_ context.Context, _ string) error {
	if f.maxMut > 0 && f.mutations >= f.maxMut {
		return store.ErrPlatformMCPMutationLimit
	}
	f.mutations++
	return nil
}

func (f *fakePlatformMCPScheduleWriter) CreateSchedule(_ context.Context, s store.Schedule) (*store.Schedule, error) {
	s.ID = "sched_new"
	f.schedules[s.ID] = s
	cp := s
	return &cp, nil
}

func (f *fakePlatformMCPScheduleWriter) GetSchedule(_ context.Context, ns, id string) (*store.Schedule, error) {
	s, ok := f.schedules[id]
	if !ok || s.Namespace != ns {
		return nil, store.ErrNotFound
	}
	cp := s
	return &cp, nil
}

func (f *fakePlatformMCPScheduleWriter) UpdateSchedule(_ context.Context, ns, id string, patch store.SchedulePatch) (*store.Schedule, error) {
	s, ok := f.schedules[id]
	if !ok || s.Namespace != ns {
		return nil, store.ErrNotFound
	}
	if patch.Suspended != nil {
		s.Suspended = *patch.Suspended
	}
	f.schedules[id] = s
	cp := s
	return &cp, nil
}

func (f *fakePlatformMCPScheduleWriter) DeleteSchedule(_ context.Context, ns, id string) error {
	s, ok := f.schedules[id]
	if !ok || s.Namespace != ns {
		return store.ErrNotFound
	}
	delete(f.schedules, id)
	return nil
}

type fakePlatformMCPStoreSimple struct {
	capRow *store.PlatformMCPCapability
}

func (s *fakePlatformMCPStoreSimple) VerifyPlatformMCPCapability(_ context.Context, _ string) (*store.PlatformMCPCapability, error) {
	return s.capRow, nil
}

func (s *fakePlatformMCPStoreSimple) InsertPlatformMCPAuditEvent(_ context.Context, _ store.PlatformMCPAuditEvent) error {
	return nil
}

func (s *fakePlatformMCPStoreSimple) ListSchedulesForCapability(_ context.Context, _, _, _ string, _ bool, _ int) ([]store.PlatformMCPScheduleSummary, error) {
	return nil, nil
}

type fakePlatformMCPConnectorReaderSimple struct {
	conns    []connectors.Connector
	bindings []connectors.Binding
}

func (r *fakePlatformMCPConnectorReaderSimple) ListConnectors(_ context.Context, _ string) ([]connectors.Connector, error) {
	return r.conns, nil
}

func (r *fakePlatformMCPConnectorReaderSimple) ListBindings(_ context.Context, _, targetType, _ string) ([]connectors.Binding, error) {
	if targetType == connectors.TargetAgent {
		return r.bindings, nil
	}
	return nil, nil
}

func postPlatformMCPJSON(t *testing.T, h *PlatformMCPHandler, payload string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, PlatformMCPPath, bytes.NewBufferString(payload))
	req.Header.Set(HeaderPlatformMCPToken, store.PlatformMCPTokenPrefix+"test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode json-rpc: %v", err)
	}
	return out
}

func TestPlatformMCPConditionalCallConnectorAndAnnotations(t *testing.T) {
	capRow := &store.PlatformMCPCapability{
		ID:          "pmcp_1",
		Namespace:   "ns-a",
		UserID:      "u-1",
		AgentID:     "ag-1",
		SandboxName: "sbx-1",
		CreationID:  "cr-1",
		SandboxUID:  "uid-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead, store.PlatformMCPScopeSchedulesRead},
	}

	t.Run("hides call_connector when only MCP connectors bound", func(t *testing.T) {
		h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
			Store: &fakePlatformMCPStoreSimple{capRow: capRow},
			Connectors: &fakePlatformMCPConnectorReaderSimple{
				conns:    []connectors.Connector{{ID: "c1", Slug: "vercel", Kind: connectors.KindMCP, Enabled: true}},
				bindings: []connectors.Binding{{ConnectorID: "c1", Enabled: true}},
			},
			ConnectorCaller: &fakePlatformMCPCaller{},
		})
		resp := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		tools := resp["result"].(map[string]any)["tools"].([]any)
		for _, raw := range tools {
			tool := raw.(map[string]any)
			if tool["name"] == "call_connector" {
				t.Fatalf("call_connector must be omitted when no http connector is bound")
			}
			if _, ok := tool["annotations"].(map[string]any); !ok {
				t.Fatalf("tool %v missing annotations", tool["name"])
			}
		}
	})

	t.Run("exposes and runs call_connector with truncation and binary handling", func(t *testing.T) {
		var sawToken string
		broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sawToken = r.Header.Get("X-Buddy-Connector-Token")
			switch r.URL.Path {
			case "/c/telegram/big":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(strings.Repeat("a", maxCallConnectorResponseBytes+100)))
			case "/c/telegram/photo":
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write([]byte{0x89, 0x50, 0x4e, 0x47})
			default:
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true}`))
			}
		}))
		defer broker.Close()

		caller := &fakePlatformMCPCaller{}
		h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
			Store: &fakePlatformMCPStoreSimple{capRow: capRow},
			Connectors: &fakePlatformMCPConnectorReaderSimple{
				conns:    []connectors.Connector{{ID: "c-tg", Slug: "telegram", Kind: connectors.KindHTTP, Enabled: true}},
				bindings: []connectors.Binding{{ConnectorID: "c-tg", Enabled: true}},
			},
			ConnectorCaller: caller,
			BrokerBaseURL:   broker.URL,
		})

		listResp := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		found := false
		for _, raw := range listResp["result"].(map[string]any)["tools"].([]any) {
			if raw.(map[string]any)["name"] == "call_connector" {
				found = true
			}
		}
		if !found {
			t.Fatal("expected call_connector in tools/list when http connector is bound")
		}

		bigResp := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"call_connector","arguments":{"slug":"telegram","method":"GET","path":"/big"}}}`)
		text := bigResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		var bigBody map[string]any
		if err := json.Unmarshal([]byte(text), &bigBody); err != nil {
			t.Fatalf("decode tool body: %v", err)
		}
		if bigBody["truncated"] != true {
			t.Fatalf("expected truncated=true, got %+v", bigBody)
		}
		if sawToken != "cap-secret-tok" || caller.issued != 1 || caller.activated != 1 || caller.revoked != 1 {
			t.Fatalf("unexpected capability lifecycle: token=%q issued=%d activated=%d revoked=%d", sawToken, caller.issued, caller.activated, caller.revoked)
		}

		imgResp := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"call_connector","arguments":{"slug":"telegram","method":"GET","path":"/photo"}}}`)
		imgText := imgResp["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		var imgBody map[string]any
		_ = json.Unmarshal([]byte(imgText), &imgBody)
		if imgBody["binary"] != true || imgBody["sizeBytes"] != float64(4) {
			t.Fatalf("expected binary metadata response, got %+v", imgBody)
		}

		travResp := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"call_connector","arguments":{"slug":"telegram","method":"GET","path":"/../secret"}}}`)
		if _, hasErr := travResp["error"]; !hasErr {
			t.Fatalf("expected error on path traversal, got %+v", travResp)
		}
	})
}

func TestPlatformMCPScheduleWriteToolsAndBudget(t *testing.T) {
	uid := "u-1"
	otherUID := "u-other"
	sw := &fakePlatformMCPScheduleWriter{
		schedules: map[string]store.Schedule{
			"sched_other": {ID: "sched_other", Namespace: "ns-a", UserID: &otherUID, AgentID: "ag-1"},
		},
		maxMut: 2,
	}
	capRow := &store.PlatformMCPCapability{
		ID:        "pmcp_1",
		Namespace: "ns-a",
		UserID:    uid,
		AgentID:   "ag-1",
		Scopes:    []string{store.PlatformMCPScopeSchedulesRead, store.PlatformMCPScopeSchedulesWrite},
	}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store:          &fakePlatformMCPStoreSimple{capRow: capRow},
		ScheduleWriter: sw,
	})

	createResp := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_schedule","arguments":{"name":"daily","cronExpr":"0 9 * * *","prompt":"hi"}}}`)
	if _, hasErr := createResp["error"]; hasErr {
		t.Fatalf("create failed: %+v", createResp)
	}

	otherDel := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"delete_schedule","arguments":{"id":"sched_other"}}}`)
	if _, hasErr := otherDel["error"]; !hasErr {
		t.Fatalf("expected error deleting another user's schedule, got %+v", otherDel)
	}

	updResp := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"update_schedule","arguments":{"id":"sched_new","suspended":true}}}`)
	if _, hasErr := updResp["error"]; hasErr {
		t.Fatalf("update failed: %+v", updResp)
	}

	budgetErr := postPlatformMCPJSON(t, h, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"delete_schedule","arguments":{"id":"sched_new"}}}`)
	if _, hasErr := budgetErr["error"]; !hasErr {
		t.Fatalf("expected mutation limit error on 3rd write, got %+v", budgetErr)
	}
}

func TestRenderBuddyConnectorsIndexConditionalHTTPHint(t *testing.T) {
	mcpOnly := string(RenderBuddyConnectorsIndex([]ConnectorIndexEntry{
		{Slug: "vercel", Kind: connectors.KindMCP, Description: "Vercel"},
	}))
	if strings.Contains(mcpOnly, "X-Buddy-Connector-Token") {
		t.Fatalf("MCP-only index must not include HTTP curl hint: %s", mcpOnly)
	}

	withHTTP := string(RenderBuddyConnectorsIndex([]ConnectorIndexEntry{
		{Slug: "telegram", Kind: connectors.KindHTTP, Description: "Telegram"},
	}))
	if !strings.Contains(withHTTP, "X-Buddy-Connector-Token") {
		t.Fatalf("HTTP index must include X-Buddy-Connector-Token hint: %s", withHTTP)
	}
}
