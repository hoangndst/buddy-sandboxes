package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func TestPlatformMCPRegistryCompleteness(t *testing.T) {
	if len(platformMCPTools) == 0 {
		t.Fatal("platformMCPTools must not be empty")
	}
	seen := make(map[string]struct{}, len(platformMCPTools))
	for _, tool := range platformMCPTools {
		if strings.TrimSpace(tool.Name) == "" {
			t.Fatal("tool with empty Name")
		}
		if _, dup := seen[tool.Name]; dup {
			t.Fatalf("duplicate tool name %q", tool.Name)
		}
		seen[tool.Name] = struct{}{}
		if strings.TrimSpace(tool.Description) == "" {
			t.Fatalf("tool %q has empty Description", tool.Name)
		}
		if len(tool.InputSchema) == 0 {
			t.Fatalf("tool %q has empty InputSchema", tool.Name)
		}
		if tool.Execute == nil {
			t.Fatalf("tool %q has nil Execute", tool.Name)
		}
		if strings.TrimSpace(tool.RequiredScope) == "" {
			t.Fatalf("tool %q has empty RequiredScope", tool.Name)
		}
	}
}

func TestPlatformMCPDispatcherWritesExactlyOneAuditPerCall(t *testing.T) {
	mcpStore := newFakePlatformMCPStore()
	token := "bmcp_audit_once_token"
	capRow := activeTestCap(token)
	capRow.Scopes = []string{store.PlatformMCPScopeConnectorsRead}
	mcpStore.caps[token] = capRow

	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store: mcpStore,
		Connectors: &fakePlatformMCPConnectors{
			conns: []connectors.Connector{
				{ID: "c1", Namespace: "tenant-a", Slug: "api", Kind: connectors.KindHTTP, Enabled: true},
			},
			bindings: map[string][]connectors.Binding{
				"tenant-a|agent|agent-1": {{ConnectorID: "c1", Enabled: true}},
			},
		},
		ConnectorCaller: nil, // call_connector unavailable
	})

	cases := []struct {
		name     string
		body     string
		decision string
		reason   string
	}{
		{
			name:     "allow",
			body:     `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_connectors","arguments":{}}}`,
			decision: store.PlatformMCPDecisionAllow,
			reason:   "",
		},
		{
			name:     "unknown tool",
			body:     `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"does_not_exist","arguments":{}}}`,
			decision: store.PlatformMCPDecisionDeny,
			reason:   "unknown_tool",
		},
		{
			name:     "scope denied",
			body:     `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_schedules","arguments":{}}}`,
			decision: store.PlatformMCPDecisionDeny,
			reason:   "scope_denied",
		},
		{
			name:     "tool unavailable",
			body:     `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"call_connector","arguments":{"slug":"api","method":"GET","path":"/"}}}`,
			decision: store.PlatformMCPDecisionDeny,
			reason:   "tool_unavailable",
		},
		{
			name:     "invalid params",
			body:     `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"list_connectors","arguments":{"bad":true}}}`,
			decision: store.PlatformMCPDecisionDeny,
			reason:   "invalid_params",
		},
		{
			name:     "not bound",
			body:     `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"describe_connector","arguments":{"slug":"missing"}}}`,
			decision: store.PlatformMCPDecisionDeny,
			reason:   "connector_not_bound",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(mcpStore.audits)
			rec := postPlatformMCP(h, token, tc.body, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			after := len(mcpStore.audits)
			if after-before != 1 {
				t.Fatalf("expected exactly 1 audit event, got %d", after-before)
			}
			ev := mcpStore.audits[after-1]
			if ev.Decision != tc.decision || ev.Reason != tc.reason {
				t.Fatalf("audit = (%q, %q), want (%q, %q)", ev.Decision, ev.Reason, tc.decision, tc.reason)
			}
		})
	}
}

type countingConnectorReader struct {
	mu       sync.Mutex
	calls    map[string]int
	conns    []connectors.Connector
	bindings []connectors.Binding
}

func (r *countingConnectorReader) ListConnectors(_ context.Context, _ string) ([]connectors.Connector, error) {
	return r.conns, nil
}

func (r *countingConnectorReader) ListBindings(_ context.Context, _, targetType, targetID string) ([]connectors.Binding, error) {
	r.mu.Lock()
	r.calls[targetType+":"+targetID]++
	r.mu.Unlock()
	if targetType == connectors.TargetAgent {
		return r.bindings, nil
	}
	return nil, nil
}

func TestPlatformMCPToolsListMemoizesListBindings(t *testing.T) {
	reader := &countingConnectorReader{
		calls: make(map[string]int),
		conns: []connectors.Connector{
			{ID: "c1", Slug: "api", Kind: connectors.KindHTTP, Enabled: true},
			{ID: "c2", Slug: "neon", Kind: connectors.KindMCP, Enabled: true},
		},
		bindings: []connectors.Binding{
			{ConnectorID: "c1", Enabled: true},
			{ConnectorID: "c2", Enabled: true},
		},
	}
	capRow := &store.PlatformMCPCapability{
		ID:          "pmcp_memo",
		Namespace:   "ns-a",
		AgentID:     "agent-1",
		ThreadID:    "thr-1",
		SandboxName: "sbx-1",
		TaskID:      "task-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead},
	}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store:           &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors:      reader,
		ConnectorCaller: &fakePlatformMCPCaller{},
	})

	rec := postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list = %d: %s", rec.Code, rec.Body.String())
	}
	for target, count := range reader.calls {
		if count != 1 {
			t.Fatalf("ListBindings called %d times for %s during tools/list, want 1", count, target)
		}
	}
}

type capturingCreationIDCaller struct {
	lastCreationID string
}

func (c *capturingCreationIDCaller) IssueCapability(_ context.Context, in connectors.IssueCapabilityInput) (string, *connectors.Capability, error) {
	c.lastCreationID = in.CreationID
	return "cap-tok", &connectors.Capability{ID: "ccap_1", TokenHash: []byte{1, 2, 3}}, nil
}

func (c *capturingCreationIDCaller) ActivateCapability(_ context.Context, _ []byte, _ string) error {
	return nil
}

func (c *capturingCreationIDCaller) RevokeCapability(_ context.Context, _ []byte) error {
	return nil
}

func TestPlatformMCPCallToolUsesCapabilityCreationID(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26","content":[{"type":"text","text":"ok"}]}}`))
	}))
	defer broker.Close()

	capRow := &store.PlatformMCPCapability{
		ID:          "pmcp_cid",
		Namespace:   "ns-a",
		AgentID:     "agent-1",
		SandboxName: "sbx-1",
		CreationID:  "creation-xyz-99",
		SandboxUID:  "uid-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead},
		State:       store.PlatformMCPStateActive,
		ExpiresAt:   time.Now().Add(time.Hour),
	}
	caller := &capturingCreationIDCaller{}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store: &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors: &fakePlatformMCPConnectorReaderSimple{
			conns: []connectors.Connector{{
				ID:           "c1",
				Slug:         "neon",
				Kind:         connectors.KindMCP,
				Enabled:      true,
				AllowedTools: []connectors.ToolRule{{Name: "ping", Effect: connectors.EffectAllow}},
			}},
			bindings: []connectors.Binding{{ConnectorID: "c1", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "ping", Effect: connectors.EffectAllow}}}},
		},
		ConnectorCaller: caller,
		BrokerBaseURL:   broker.URL,
		HTTPClient:      broker.Client(),
	})

	rec := postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"slug":"neon","tool":"ping","arguments":{}}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if caller.lastCreationID != "creation-xyz-99" {
		t.Fatalf("IssueCapability CreationID = %q, want %q", caller.lastCreationID, "creation-xyz-99")
	}
}

func TestPlatformMCPCapabilityDerivedHints(t *testing.T) {
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		BrokerBaseURL: "http://broker:8080",
	})

	httpRC := resolvedBoundConnector{connector: connectors.Connector{Slug: "api"}, kind: connectors.KindHTTP}
	mcpRC := resolvedBoundConnector{connector: connectors.Connector{Slug: "neon"}, kind: connectors.KindMCP}
	gitRC := resolvedBoundConnector{connector: connectors.Connector{Slug: "repo"}, kind: connectors.KindGit}

	// HTTP with call_connector
	d := h.buildConnectorDetail(httpRC, PlatformMCPCapabilities{HasCallConnector: true})
	if d.UsageHint != "Call this connector with call_connector (slug, method, path, query, body)." {
		t.Fatalf("unexpected HTTP proxy hint: %q", d.UsageHint)
	}
	// HTTP without call_connector
	d = h.buildConnectorDetail(httpRC, PlatformMCPCapabilities{})
	if !strings.Contains(d.UsageHint, "http://broker:8080/c/api") || !strings.Contains(d.UsageHint, "X-Buddy-Connector-Token") {
		t.Fatalf("unexpected HTTP fallback hint: %q", d.UsageHint)
	}
	// MCP with search_tools and call_tool
	d = h.buildConnectorDetail(mcpRC, PlatformMCPCapabilities{HasSearchTools: true, HasCallTool: true})
	if d.UsageHint != "Discover tools with search_tools and invoke them with call_tool." {
		t.Fatalf("unexpected MCP proxy hint: %q", d.UsageHint)
	}
	// MCP without both proxy tools
	d = h.buildConnectorDetail(mcpRC, PlatformMCPCapabilities{HasSearchTools: true})
	if !strings.Contains(d.UsageHint, "http://broker:8080/mcp/neon") || !strings.Contains(d.UsageHint, "X-Buddy-Connector-Token") {
		t.Fatalf("unexpected MCP fallback hint: %q", d.UsageHint)
	}
	// Git
	d = h.buildConnectorDetail(gitRC, PlatformMCPCapabilities{HasCallConnector: true})
	if d.UsageHint != "Use Git smart-HTTP against http://broker:8080/git/repo/<owner>/<repo>.git with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN." {
		t.Fatalf("unexpected Git hint: %q", d.UsageHint)
	}

	// RenderBuddyConnectorsIndexWithCaps footer matches active capabilities.
	rendered := string(RenderBuddyConnectorsIndexWithCaps([]ConnectorIndexEntry{
		{Slug: "api", Kind: connectors.KindHTTP, Description: "API"},
		{Slug: "neon", Kind: connectors.KindMCP, Description: "Neon", Lazy: true},
	}, PlatformMCPCapabilities{
		HasConnectorsRead: true,
		HasCallConnector:  true,
		HasSearchTools:    true,
		HasCallTool:       true,
		HasScheduleRead:   true,
	}))
	for _, want := range []string{"list_connectors", "describe_connector", "call_connector", "search_tools", "call_tool", "list_schedules"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected active tool %q in index footer:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "create_schedule") || strings.Contains(rendered, "not webfetch") || strings.Contains(rendered, "without call_connector") {
		t.Fatalf("unexpected inactive tool or defensive wording in index:\n%s", rendered)
	}
	if strings.Contains(rendered, "$BUDDY_BROKER_URL/c/api") {
		t.Fatalf("expected broker url to be omitted for http connector when call_connector is active:\n%s", rendered)
	}
	if !strings.Contains(rendered, "public URLs can be accessed directly") {
		t.Fatalf("expected public URL note in index footer:\n%s", rendered)
	}
}

func TestPlatformMCPNonAgentCapabilityHidesScheduleWriteTools(t *testing.T) {
	capRow := &store.PlatformMCPCapability{
		ID:        "pmcp_non_agent",
		Namespace: "ns-a",
		UserID:    "user-1",
		AgentID:   "",
		Scopes:    []string{store.PlatformMCPScopeSchedulesRead, store.PlatformMCPScopeSchedulesWrite},
		State:     store.PlatformMCPStateActive,
		ExpiresAt: time.Now().Add(time.Hour),
	}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store:          &fakePlatformMCPStoreSimple{capRow: capRow},
		ScheduleWriter: &fakePlatformMCPScheduleWriter{},
	})

	env := newMCPExecEnv(h, context.Background(), capRow)
	caps := h.activeCapabilities(capRow, env)
	if caps.HasScheduleWrite {
		t.Fatal("expected HasScheduleWrite == false for non-agent capability")
	}

	rec := postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal tools/list response: %v", err)
	}
	for _, tool := range resp.Result.Tools {
		switch tool.Name {
		case "create_schedule", "update_schedule", "delete_schedule":
			t.Fatalf("unexpected schedule write tool %q advertised for non-agent capability", tool.Name)
		}
	}
}

func TestRenderBuddyConnectorsIndexDisabledCapsPreservesBrokerURLs(t *testing.T) {
	rendered := string(RenderBuddyConnectorsIndexWithCaps([]ConnectorIndexEntry{
		{Slug: "api", Kind: connectors.KindHTTP, Description: "API"},
		{Slug: "neon", Kind: connectors.KindMCP, Description: "Neon", Lazy: true},
	}, PlatformMCPCapabilities{}))

	for _, want := range []string{
		"$BUDDY_BROKER_URL/c/<slug>",
		"$BUDDY_BROKER_URL/mcp/<slug>",
		"X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected %q in disabled-caps index:\n%s", want, rendered)
		}
	}
	for _, unwanted := range []string{"buddy-platform tools:", "call_connector", "search_tools", "call_tool", "list_connectors", "create_schedule"} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("unexpected %q in disabled-caps index:\n%s", unwanted, rendered)
		}
	}
}

func TestPlatformMCPExecuteCallConnectorHTTPTruncatesUTF8(t *testing.T) {
	// Place a 4-byte rune straddling maxCallConnectorResponseBytes.
	prefix := strings.Repeat("a", maxCallConnectorResponseBytes-1)
	payload := prefix + "🚀tail"

	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(payload))
	}))
	defer broker.Close()

	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		BrokerBaseURL: broker.URL,
		HTTPClient:    broker.Client(),
	})
	res := h.executeCallConnectorHTTP(context.Background(), callConnectorArgs{
		slug:   "api",
		method: http.MethodGet,
		path:   "/utf8",
	}, "tok-1")
	if res.rpcErrCode != 0 || res.toolErrMsg != "" {
		t.Fatalf("unexpected error result: %+v", res)
	}
	m, ok := res.payload.(map[string]any)
	if !ok {
		t.Fatalf("unexpected payload type %T", res.payload)
	}
	if truncated, _ := m["truncated"].(bool); !truncated {
		t.Fatal("expected truncated == true")
	}
	body, _ := m["body"].(string)
	if !utf8.ValidString(body) {
		t.Fatal("expected truncated response body to remain valid UTF-8")
	}
	wantBody := agents.FenceExternalContent(prefix)
	if body != wantBody {
		t.Fatalf("len(body) = %d, want %d (fenced prefix before split rune)", len(body), len(wantBody))
	}
}
