package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type fakeToolCache struct {
	tools []connectors.StoredDiscoveredTool
}

func (f *fakeToolCache) ListDiscoveredToolsForConnectors(_ context.Context, _ string, connectorIDs []string) ([]connectors.StoredDiscoveredTool, error) {
	want := make(map[string]struct{}, len(connectorIDs))
	for _, id := range connectorIDs {
		want[id] = struct{}{}
	}
	out := make([]connectors.StoredDiscoveredTool, 0, len(f.tools))
	for _, t := range f.tools {
		if _, ok := want[t.ConnectorID]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

type fakeScopedConnectorReader struct {
	conns    []connectors.Connector
	bindings map[string][]connectors.Binding
}

func (r *fakeScopedConnectorReader) ListConnectors(_ context.Context, _ string) ([]connectors.Connector, error) {
	return r.conns, nil
}

func (r *fakeScopedConnectorReader) ListBindings(_ context.Context, _, targetType, _ string) ([]connectors.Binding, error) {
	return r.bindings[targetType], nil
}

func TestRenderBuddyConnectorsIndexLazyMCP(t *testing.T) {
	rendered := string(RenderBuddyConnectorsIndex([]ConnectorIndexEntry{
		{Slug: "neon", Description: "Neon Postgres MCP", Kind: connectors.KindMCP, Lazy: true},
		{Slug: "cloudflare", Description: "Cloudflare MCP", Kind: connectors.KindMCP, Lazy: false},
	}))
	if !strings.Contains(rendered, "- neon (mcp, lazy): Neon Postgres MCP") {
		t.Fatalf("expected lazy mcp line, got:\n%s", rendered)
	}
	if strings.Contains(rendered, "/mcp/neon") {
		t.Fatalf("lazy mcp line must not print raw /mcp/neon url, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "search_tools") || !strings.Contains(rendered, "call_tool") {
		t.Fatalf("expected lazy mcp hint, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "$BUDDY_BROKER_URL/mcp/cloudflare") {
		t.Fatalf("expected direct mcp url for cloudflare, got:\n%s", rendered)
	}
}

func postPlatformMCPBody(h *PlatformMCPHandler, raw string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, PlatformMCPPath, strings.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderPlatformMCPToken, store.PlatformMCPTokenPrefix+"test")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestPlatformMCPLazyToolsConditionalExposure(t *testing.T) {
	capRow := &store.PlatformMCPCapability{
		ID:        "pmcp_1",
		Namespace: "ns-a",
		AgentID:   "agent-1",
		Scopes:    []string{store.PlatformMCPScopeConnectorsRead},
	}

	httpOnly := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store: &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors: &fakePlatformMCPConnectorReaderSimple{
			conns:    []connectors.Connector{{ID: "c1", Slug: "tg", Kind: connectors.KindHTTP, Enabled: true}},
			bindings: []connectors.Binding{{ConnectorID: "c1", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "list_projects", Effect: connectors.EffectAllow}}}},
		},
		ConnectorCaller: &fakePlatformMCPCaller{},
	})
	rrHTTP := postPlatformMCPBody(httpOnly, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if strings.Contains(rrHTTP.Body.String(), `"search_tools"`) || strings.Contains(rrHTTP.Body.String(), `"call_tool"`) {
		t.Fatalf("expected search_tools/call_tool hidden on HTTP-only execution, got: %s", rrHTTP.Body.String())
	}

	withMCP := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store: &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors: &fakePlatformMCPConnectorReaderSimple{
			conns:    []connectors.Connector{{ID: "c2", Slug: "neon", Kind: connectors.KindMCP, Enabled: true}},
			bindings: []connectors.Binding{{ConnectorID: "c2", Enabled: true}},
		},
		ConnectorCaller: &fakePlatformMCPCaller{},
	})
	rrMCP := postPlatformMCPBody(withMCP, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	body := rrMCP.Body.String()
	if !strings.Contains(body, `"search_tools"`) || !strings.Contains(body, `"call_tool"`) {
		t.Fatalf("expected search_tools/call_tool exposed on MCP execution, got: %s", body)
	}
}

func TestPlatformMCPSearchToolsBindingPrecedenceAndModes(t *testing.T) {
	now := time.Now().UTC()
	capRow := &store.PlatformMCPCapability{
		ID:          "pmcp_1",
		Namespace:   "ns-a",
		AgentID:     "agent-1",
		ThreadID:    "thr-1",
		SandboxName: "sbx-1",
		TaskID:      "task-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead},
	}
	reader := &fakeScopedConnectorReader{
		conns: []connectors.Connector{
			{
				ID:                "c-neon",
				Slug:              "neon",
				Kind:              connectors.KindMCP,
				Enabled:           true,
				AllowedTools:      []connectors.ToolRule{{Name: "*", Effect: connectors.EffectAllow}},
				ToolsDiscoveredAt: &now,
				ToolsCount:        3,
			},
		},
		bindings: map[string][]connectors.Binding{
			// Task binding is highest priority and restricts to listPostgresDatabases only.
			connectors.TargetTask: {
				{ConnectorID: "c-neon", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "listPostgresDatabases", Effect: connectors.EffectAllow}}},
			},
			// Agent binding is broader, but must NOT union with task binding.
			connectors.TargetAgent: {
				{ConnectorID: "c-neon", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "*", Effect: connectors.EffectAllow}}},
			},
		},
	}
	cache := &fakeToolCache{
		tools: []connectors.StoredDiscoveredTool{
			{
				ConnectorID: "c-neon",
				Name:        "listPostgresDatabases",
				Description: "Lists Postgres databases\x00\n" + strings.Repeat("a", 700),
				InputSchema: map[string]any{"type": "object", "properties": map[string]any{"projectId": map[string]any{"type": "string"}}},
			},
			{
				ConnectorID: "c-neon",
				Name:        "deleteProject",
				Description: "Deletes a project",
				InputSchema: map[string]any{"type": "object"},
			},
		},
	}

	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store:      &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors: reader,
		ToolCache:  cache,
	})

	// Query mode: camelCase/token match, includeSchema defaults true, description truncated to 600.
	rr := postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_tools","arguments":{"query":"postgres databases"}}}`)
	body := rr.Body.String()
	if strings.Contains(body, "deleteProject") {
		t.Fatalf("expected agent binding not to override task binding; got deleteProject: %s", body)
	}
	if !strings.Contains(body, "listPostgresDatabases") || !strings.Contains(body, "inputSchema") {
		t.Fatalf("expected matched tool with inputSchema, got: %s", body)
	}

	// Browse mode (no query): includeSchema defaults false.
	rrBrowse := postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search_tools","arguments":{"slug":"neon"}}}`)
	browseBody := rrBrowse.Body.String()
	if strings.Contains(browseBody, "inputSchema") {
		t.Fatalf("expected browse mode to omit inputSchema by default, got: %s", browseBody)
	}
	if !strings.Contains(browseBody, "listPostgresDatabases") {
		t.Fatalf("expected allowed tool in browse response, got: %s", browseBody)
	}
}

func TestPlatformMCPSearchToolsLazyMissPartialWarning(t *testing.T) {
	now := time.Now().UTC()
	capRow := &store.PlatformMCPCapability{
		ID:        "pmcp_1",
		Namespace: "ns-a",
		AgentID:   "agent-1",
		Scopes:    []string{store.PlatformMCPScopeConnectorsRead},
	}
	reader := &fakeScopedConnectorReader{
		conns: []connectors.Connector{
			{
				ID:                "c-ok",
				Slug:              "neon",
				Kind:              connectors.KindMCP,
				Enabled:           true,
				AllowedTools:      []connectors.ToolRule{{Name: "*", Effect: connectors.EffectAllow}},
				ToolsDiscoveredAt: &now,
				ToolsCount:        1,
			},
			{
				ID:           "c-miss",
				Slug:         "broken",
				Kind:         connectors.KindMCP,
				Enabled:      true,
				AllowedTools: []connectors.ToolRule{{Name: "*", Effect: connectors.EffectAllow}},
			},
		},
		bindings: map[string][]connectors.Binding{
			connectors.TargetAgent: {
				{ConnectorID: "c-ok", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "*", Effect: connectors.EffectAllow}}},
				{ConnectorID: "c-miss", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "*", Effect: connectors.EffectAllow}}},
			},
		},
	}
	cache := &fakeToolCache{
		tools: []connectors.StoredDiscoveredTool{
			{ConnectorID: "c-ok", Name: "list_projects", Description: "List projects"},
		},
	}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store:      &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors: reader,
		ToolCache:  cache,
		ToolDiscoverer: func(_ context.Context, _, connectorID string) ([]connectors.DiscoveredTool, error) {
			if connectorID == "c-miss" {
				return nil, errors.New("upstream timeout")
			}
			return nil, nil
		},
	})
	rr := postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_tools","arguments":{"query":"projects"}}}`)
	body := rr.Body.String()
	if !strings.Contains(body, "list_projects") {
		t.Fatalf("expected cached tool returned on partial miss, got: %s", body)
	}
	if !strings.Contains(body, "broken not yet indexed") {
		t.Fatalf("expected warning for unindexed connector, got: %s", body)
	}
}

func TestPlatformMCPCallToolSSEBinaryAndTruncation(t *testing.T) {
	var seenReqID string
	var seenDelete bool
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenReqID = r.Header.Get("X-Request-Id")
		if r.Method == http.MethodDelete {
			seenDelete = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req["method"] {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-123")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			big := strings.Repeat("x", callToolMaxTextBytes+500)
			payload, _ := json.Marshal(map[string]any{
				"jsonrpc": "2.0",
				"id":      2,
				"result": map[string]any{
					"content": []map[string]any{
						{"type": "image", "mimeType": "image/png", "data": "YWJjZA=="},
						{"type": "text", "text": big},
					},
				},
			})
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\ndata: " + string(payload) + "\n\n"))
		}
	}))
	defer broker.Close()

	capRow := &store.PlatformMCPCapability{
		ID:               "pmcp_sched",
		Namespace:        "ns-a",
		AgentID:          "agent-1",
		ParentScheduleID: "sched-1",
		MaxMutations:     0, // Scheduled runs have zero mutation budget.
		Scopes:           []string{store.PlatformMCPScopeConnectorsRead},
	}
	caller := &fakePlatformMCPCaller{}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store: &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors: &fakePlatformMCPConnectorReaderSimple{
			conns: []connectors.Connector{{
				ID:           "c1",
				Slug:         "neon",
				Kind:         connectors.KindMCP,
				Enabled:      true,
				AllowedTools: []connectors.ToolRule{{Name: "list_projects", Effect: connectors.EffectAllow}},
			}},
			bindings: []connectors.Binding{{ConnectorID: "c1", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "list_projects", Effect: connectors.EffectAllow}}}},
		},
		ConnectorCaller: caller,
		BrokerBaseURL:   broker.URL,
		HTTPClient:      broker.Client(),
	})

	req := httptest.NewRequest(http.MethodPost, PlatformMCPPath, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"call_tool","arguments":{"slug":"neon","tool":"neon_list_projects","arguments":{}}}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderPlatformMCPToken, store.PlatformMCPTokenPrefix+"test")
	req.Header.Set("X-Request-Id", "req-corr-42")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	body := rr.Body.String()
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, body)
	}
	if seenReqID != "req-corr-42" {
		t.Fatalf("expected X-Request-Id propagated, got %q", seenReqID)
	}
	if !seenDelete {
		t.Fatalf("expected DELETE session cleanup")
	}
	if caller.issued != 1 || caller.activated != 1 || caller.revoked != 1 {
		t.Fatalf("unexpected capability lifecycle: %+v", caller)
	}
	if !strings.Contains(body, `"omitted":true`) || !strings.Contains(body, `"truncated":true`) {
		t.Fatalf("expected image omitted and text truncated cleanly, got len=%d", len(body))
	}
}
