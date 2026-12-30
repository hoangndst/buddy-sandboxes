package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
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
	if strings.Contains(rendered, "$BUDDY_BROKER_URL/mcp/cloudflare") {
		t.Fatalf("direct mcp line must not print raw /mcp/cloudflare url when search_tools+call_tool are active, got:\n%s", rendered)
	}
	withDisabled := string(RenderBuddyConnectorsIndexWithCaps([]ConnectorIndexEntry{
		{Slug: "cloudflare", Description: "Cloudflare MCP", Kind: connectors.KindMCP, Lazy: false},
		{Slug: "repo", Description: "Git Repo", Kind: connectors.KindGit},
	}, PlatformMCPCapabilities{}))
	if !strings.Contains(withDisabled, "$BUDDY_BROKER_URL/mcp/cloudflare") {
		t.Fatalf("expected direct mcp url when Platform MCP tools are disabled, got:\n%s", withDisabled)
	}
	if !strings.Contains(withDisabled, "$BUDDY_BROKER_URL/git/repo") {
		t.Fatalf("expected git url, got:\n%s", withDisabled)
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
		case mcpMethodInitialize:
			w.Header().Set("Mcp-Session-Id", "sess-123")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`))
		case mcpMethodNotificationsInitialized:
			w.WriteHeader(http.StatusAccepted)
		case mcpMethodToolsCall:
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
		t.Fatalf("expected DELETE session cleanup when ExecutionID is empty")
	}
	if caller.issued != 1 || caller.activated != 1 || caller.revoked != 1 {
		t.Fatalf("unexpected capability lifecycle: %+v", caller)
	}
	if !strings.Contains(body, `"omitted":true`) || !strings.Contains(body, `"truncated":true`) {
		t.Fatalf("expected image omitted and text truncated cleanly, got len=%d", len(body))
	}
}

type ctxCapturingToolCache struct {
	mu      sync.Mutex
	seenErr error
	tools   []connectors.StoredDiscoveredTool
}

func (c *ctxCapturingToolCache) ListDiscoveredToolsForConnectors(ctx context.Context, _ string, _ []string) ([]connectors.StoredDiscoveredTool, error) {
	c.mu.Lock()
	c.seenErr = ctx.Err()
	c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.tools, nil
}

func TestPlatformMCPSearchToolsCacheUsesOuterContextAfterExpiry(t *testing.T) {
	now := time.Now().UTC()
	capRow := &store.PlatformMCPCapability{
		ID:        "pmcp_ctx",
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
		},
		bindings: map[string][]connectors.Binding{
			connectors.TargetAgent: {
				{ConnectorID: "c-ok", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "*", Effect: connectors.EffectAllow}}},
			},
		},
	}
	cache := &ctxCapturingToolCache{
		tools: []connectors.StoredDiscoveredTool{
			{ConnectorID: "c-ok", Name: "list_projects", Description: "List projects"},
		},
	}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store:      &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors: reader,
		ToolCache:  cache,
	})

	outerCtx := context.Background()
	expiredCtx, cancel := context.WithCancel(context.WithValue(outerCtx, platformMCPOuterCtxKey{}, outerCtx))
	cancel()

	res := execSearchTools(&mcpToolRequest{
		handler: h,
		ctx:     expiredCtx,
		env:     newMCPExecEnv(h, expiredCtx, capRow),
		capRow:  capRow,
		args:    map[string]any{"query": "projects"},
	})

	cache.mu.Lock()
	seenErr := cache.seenErr
	cache.mu.Unlock()
	if seenErr != nil {
		t.Fatalf("expected non-expired cache context derived from outerRequestContext, got: %v", seenErr)
	}
	encoded, err := json.Marshal(res.payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	if !strings.Contains(string(encoded), "list_projects") {
		t.Fatalf("expected cached tool returned, got: %s", string(encoded))
	}
}

func TestTruncateUTF8BytesAndFormatCallToolResult(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		maxBytes int
		want     string
	}{
		{name: "emoji split boundary", input: "a🚀b", maxBytes: 3, want: "a"},
		{name: "emoji exact boundary", input: "a🚀b", maxBytes: 5, want: "a🚀"},
		{name: "cjk split boundary", input: "你好世界", maxBytes: 5, want: "你"},
		{name: "zero max", input: "hello", maxBytes: 0, want: ""},
		{name: "fits entirely", input: "hello", maxBytes: 10, want: "hello"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateUTF8Bytes(tc.input, tc.maxBytes)
			if got != tc.want {
				t.Fatalf("truncateUTF8Bytes(%q, %d) = %q, want %q", tc.input, tc.maxBytes, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("truncateUTF8Bytes produced invalid UTF-8: %x", []byte(got))
			}
		})
	}

	// Verify formatCallToolResult truncates both text and resource.text on rune boundaries.
	prefix := strings.Repeat("a", callToolMaxTextBytes-2)
	textPayload, _ := json.Marshal(map[string]any{
		"result": map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": prefix + "🚀tail"},
			},
		},
	})
	res, isErr := formatCallToolResult("neon", "run_sql", textPayload)
	if isErr {
		t.Fatalf("expected non-error result")
	}
	if res["truncated"] != true {
		t.Fatalf("expected truncated=true")
	}
	content := res["content"].([]map[string]any)
	gotText := content[0]["text"].(string)
	wantText := agents.FenceExternalContent(prefix)
	if !utf8.ValidString(gotText) || gotText != wantText {
		t.Fatalf("expected clean fenced UTF-8 truncation at rune boundary, valid=%v len=%d wantLen=%d", utf8.ValidString(gotText), len(gotText), len(wantText))
	}

	resourcePayload, _ := json.Marshal(map[string]any{
		"result": map[string]any{
			"content": []map[string]any{
				{"type": "resource", "resource": map[string]any{"uri": "file:///a", "text": prefix + "你好"}},
			},
		},
	})
	res2, isErr2 := formatCallToolResult("neon", "read_file", resourcePayload)
	if isErr2 {
		t.Fatalf("expected non-error resource result")
	}
	if res2["truncated"] != true {
		t.Fatalf("expected truncated=true for resource.text")
	}
	content2 := res2["content"].([]map[string]any)
	gotResText := content2[0]["text"].(string)
	wantResText := agents.FenceExternalContent(prefix)
	if !utf8.ValidString(gotResText) || gotResText != wantResText {
		t.Fatalf("expected clean fenced UTF-8 truncation for resource.text, valid=%v len=%d wantLen=%d", utf8.ValidString(gotResText), len(gotResText), len(wantResText))
	}
}

func TestDiscoverAndCacheConnectorSingleflightDetachedContext(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var (
		mu         sync.Mutex
		calls      int
		dialCtxErr error
		dialDone   = make(chan struct{})
	)

	h := NewConnectorHandlers(nil)
	h.SetDiscoverOptions(connectors.DiscoverOptions{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			mu.Lock()
			calls++
			if calls == 1 {
				close(started)
			}
			mu.Unlock()
			<-release
			mu.Lock()
			dialCtxErr = ctx.Err()
			mu.Unlock()
			close(dialDone)
			return nil, errors.New("upstream dial sentinel")
		},
	})
	conn := &ConnectorRecord{
		ID:          "c-sf",
		Namespace:   "ns-a",
		Slug:        "sf",
		UpstreamURL: "https://example.com/mcp",
		Kind:        connectors.KindMCP,
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	err1Ch := make(chan error, 1)
	go func() {
		_, err := h.discoverAndCacheConnector(ctx1, conn)
		err1Ch <- err
	}()

	<-started

	err2Ch := make(chan error, 1)
	go func() {
		_, err := h.discoverAndCacheConnector(context.Background(), conn)
		err2Ch <- err
	}()

	// Wait briefly for the second caller to join the inflight call, then cancel caller 1.
	time.Sleep(30 * time.Millisecond)
	cancel1()

	err1 := <-err1Ch
	if !errors.Is(err1, context.Canceled) {
		t.Fatalf("expected caller 1 to receive context.Canceled, got: %v", err1)
	}

	close(release)
	<-dialDone
	err2 := <-err2Ch
	if err2 == nil || !strings.Contains(err2.Error(), "upstream dial sentinel") {
		t.Fatalf("expected caller 2 to receive shared discovery result, got: %v", err2)
	}
	mu.Lock()
	gotCalls := calls
	gotDialCtxErr := dialCtxErr
	mu.Unlock()
	if gotDialCtxErr != nil {
		t.Fatalf("expected detached discovery context not canceled when caller 1 canceled, got: %v", gotDialCtxErr)
	}
	if gotCalls != 1 {
		t.Fatalf("expected exactly 1 upstream dial call, got %d", gotCalls)
	}
}

func assertPlatformMCPFencedOK(t *testing.T, rr *httptest.ResponseRecorder, label string) {
	t.Helper()
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "ok") || !strings.Contains(rr.Body.String(), "[BEGIN EXTERNAL CONTENT]") {
		t.Fatalf("%s failed: status=%d body=%s", label, rr.Code, rr.Body.String())
	}
}

type fakeSessionBroker struct {
	mu             sync.Mutex
	initCount      int
	notifCount     int
	deleteCount    int
	callSessions   []string
	callProtoVers  []string
	staleSessionID string
}

func (b *fakeSessionBroker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		b.mu.Lock()
		b.deleteCount++
		b.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var req map[string]any
	_ = json.NewDecoder(r.Body).Decode(&req)
	switch req["method"] {
	case mcpMethodInitialize:
		b.mu.Lock()
		b.initCount++
		sid := fmt.Sprintf("sess-%d", b.initCount)
		b.mu.Unlock()
		w.Header().Set(mcpSessionIDHeader, sid)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`))
	case mcpMethodNotificationsInitialized:
		b.mu.Lock()
		b.notifCount++
		b.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	case mcpMethodToolsCall:
		sid := r.Header.Get(mcpSessionIDHeader)
		pv := r.Header.Get(mcpProtocolVersionHeader)
		b.mu.Lock()
		b.callSessions = append(b.callSessions, sid)
		b.callProtoVers = append(b.callProtoVers, pv)
		isStale := b.staleSessionID != "" && sid == b.staleSessionID
		if isStale {
			b.staleSessionID = ""
		}
		b.mu.Unlock()
		if isStale {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"error":{"code":-32001,"message":"Session not found"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"ok"}]}}`))
	}
}

func TestPlatformMCPCallToolSessionReuseAndEviction(t *testing.T) {
	state := &fakeSessionBroker{}
	broker := httptest.NewServer(state)
	defer broker.Close()

	capRow := &store.PlatformMCPCapability{
		ID:          "pmcp_1",
		ExecutionID: "exec-1",
		Namespace:   "ns-a",
		AgentID:     "agent-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead},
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
			bindings: []connectors.Binding{{
				ConnectorID:  "c1",
				Enabled:      true,
				AllowedTools: []connectors.ToolRule{{Name: "list_projects", Effect: connectors.EffectAllow}},
			}},
		},
		ConnectorCaller: caller,
		BrokerBaseURL:   broker.URL,
		HTTPClient:      broker.Client(),
	})

	const (
		testSessionID1               = "sess-1"
		testCallNeonListProjectsBody = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"slug":"neon","tool":"list_projects","arguments":{}}}}`
	)

	// First two calls for exec-1 should initialize once and reuse sess-1 without DELETE.
	for i := 0; i < 2; i++ {
		rr := postPlatformMCPBody(h, testCallNeonListProjectsBody)
		assertPlatformMCPFencedOK(t, rr, fmt.Sprintf("call %d", i+1))
	}
	state.mu.Lock()
	if state.initCount != 1 || state.notifCount != 1 || state.deleteCount != 0 {
		t.Fatalf("expected 1 init, 1 notif, 0 delete; got init=%d notif=%d delete=%d", state.initCount, state.notifCount, state.deleteCount)
	}
	if len(state.callSessions) != 2 || state.callSessions[0] != testSessionID1 || state.callSessions[1] != testSessionID1 {
		t.Fatalf("expected reused sess-1, got %v", state.callSessions)
	}
	if state.callProtoVers[0] != "2025-03-26" || state.callProtoVers[1] != "2025-03-26" {
		t.Fatalf("expected protocol version header 2025-03-26, got %v", state.callProtoVers)
	}
	state.mu.Unlock()
	if caller.issued != 2 || caller.activated != 2 || caller.revoked != 2 {
		t.Fatalf("expected fresh capability token per call, got %+v", caller)
	}

	// Simulate 404 on sess-1: should evict, re-initialize once (sess-2), and succeed.
	state.mu.Lock()
	state.staleSessionID = testSessionID1
	state.mu.Unlock()
	rr3 := postPlatformMCPBody(h, testCallNeonListProjectsBody)
	assertPlatformMCPFencedOK(t, rr3, "call 3 after 404")
	state.mu.Lock()
	if state.initCount != 2 || state.notifCount != 2 || state.deleteCount != 0 {
		t.Fatalf("after 404 expected 2 inits, 2 notifs, 0 deletes; got init=%d notif=%d delete=%d", state.initCount, state.notifCount, state.deleteCount)
	}
	if len(state.callSessions) != 4 || state.callSessions[2] != testSessionID1 || state.callSessions[3] != "sess-2" {
		t.Fatalf("expected stale sess-1 then retry sess-2, got %v", state.callSessions)
	}
	state.mu.Unlock()
}

func TestPlatformMCPCallToolSessionIsolationAcrossExecutions(t *testing.T) {
	var (
		mu           sync.Mutex
		initCount    int
		callSessions []string
	)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req["method"] {
		case mcpMethodInitialize:
			mu.Lock()
			initCount++
			sid := fmt.Sprintf("exec-sess-%d", initCount)
			mu.Unlock()
			w.Header().Set(mcpSessionIDHeader, sid)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`))
		case mcpMethodNotificationsInitialized:
			w.WriteHeader(http.StatusAccepted)
		case mcpMethodToolsCall:
			mu.Lock()
			callSessions = append(callSessions, r.Header.Get(mcpSessionIDHeader))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		}
	}))
	defer broker.Close()

	capA := &store.PlatformMCPCapability{
		ID:          "pmcp_a",
		ExecutionID: "exec-a",
		Namespace:   "ns-a",
		AgentID:     "agent-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead},
	}
	capB := &store.PlatformMCPCapability{
		ID:          "pmcp_b",
		ExecutionID: "exec-b",
		Namespace:   "ns-a",
		AgentID:     "agent-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead},
	}
	storeStub := &fakePlatformMCPStoreSimple{capRow: capA}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store: storeStub,
		Connectors: &fakePlatformMCPConnectorReaderSimple{
			conns: []connectors.Connector{{
				ID:           "c1",
				Slug:         "neon",
				Kind:         connectors.KindMCP,
				Enabled:      true,
				AllowedTools: []connectors.ToolRule{{Name: "list_projects", Effect: connectors.EffectAllow}},
			}},
			bindings: []connectors.Binding{{
				ConnectorID:  "c1",
				Enabled:      true,
				AllowedTools: []connectors.ToolRule{{Name: "list_projects", Effect: connectors.EffectAllow}},
			}},
		},
		ConnectorCaller: &fakePlatformMCPCaller{},
		BrokerBaseURL:   broker.URL,
		HTTPClient:      broker.Client(),
	})

	callBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"slug":"neon","tool":"list_projects","arguments":{}}}}`
	rrA := postPlatformMCPBody(h, callBody)
	if rrA.Code != http.StatusOK {
		t.Fatalf("exec-a failed: %d %s", rrA.Code, rrA.Body.String())
	}
	storeStub.capRow = capB
	rrB := postPlatformMCPBody(h, callBody)
	if rrB.Code != http.StatusOK {
		t.Fatalf("exec-b failed: %d %s", rrB.Code, rrB.Body.String())
	}
	storeStub.capRow = capA
	rrA2 := postPlatformMCPBody(h, callBody)
	if rrA2.Code != http.StatusOK {
		t.Fatalf("exec-a second call failed: %d %s", rrA2.Code, rrA2.Body.String())
	}

	mu.Lock()
	defer mu.Unlock()
	if initCount != 2 {
		t.Fatalf("expected 2 initializations (one per execution), got %d", initCount)
	}
	if len(callSessions) != 3 || callSessions[0] != "exec-sess-1" || callSessions[1] != "exec-sess-2" || callSessions[2] != "exec-sess-1" {
		t.Fatalf("unexpected session isolation sequence: %v", callSessions)
	}
}

func TestPlatformMCPCleanupDelete405CachesNoDelete(t *testing.T) {
	var (
		mu          sync.Mutex
		deleteCalls int
	)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			deleteCalls++
			mu.Unlock()
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer broker.Close()

	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		BrokerBaseURL: broker.URL,
		HTTPClient:    broker.Client(),
	})

	h.cleanupBrokerMCPSession(context.Background(), "conn-neon-1", broker.URL+"/mcp/neon", "tok", "req-1", "sess-1", "2025-03-26")
	h.cleanupBrokerMCPSession(context.Background(), "conn-neon-1", broker.URL+"/mcp/neon", "tok", "req-2", "sess-2", "2025-03-26")

	mu.Lock()
	got := deleteCalls
	mu.Unlock()
	if got != 1 {
		t.Fatalf("expected 405 on first DELETE to suppress second DELETE, got %d DELETE calls", got)
	}

	// Different connector ID sharing the same slug/endpoint URL must remain isolated.
	h.cleanupBrokerMCPSession(context.Background(), "conn-neon-2", broker.URL+"/mcp/neon", "tok", "req-3", "sess-3", "2025-03-26")
	mu.Lock()
	got = deleteCalls
	mu.Unlock()
	if got != 2 {
		t.Fatalf("expected different connectorID to attempt DELETE independently, got %d DELETE calls", got)
	}
}

func TestPlatformMCPCallTool404RetriesOnceAnd200ErrorDoesNotRetry(t *testing.T) {
	var (
		mu          sync.Mutex
		initCount   int
		callCount   int
		always404   bool
		return200Er bool
	)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req["method"] {
		case mcpMethodInitialize:
			mu.Lock()
			initCount++
			sid := fmt.Sprintf("sess-%d", initCount)
			mu.Unlock()
			w.Header().Set(mcpSessionIDHeader, sid)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`))
		case mcpMethodNotificationsInitialized:
			w.WriteHeader(http.StatusAccepted)
		case mcpMethodToolsCall:
			mu.Lock()
			callCount++
			send404 := always404
			send200Er := return200Er
			mu.Unlock()
			if send404 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if send200Er {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"downstream session not found in remote API"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		}
	}))
	defer broker.Close()

	capRow := &store.PlatformMCPCapability{
		ID:          "pmcp_retry",
		ExecutionID: "exec-retry",
		Namespace:   "ns-a",
		AgentID:     "agent-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead},
	}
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
			bindings: []connectors.Binding{{
				ConnectorID:  "c1",
				Enabled:      true,
				AllowedTools: []connectors.ToolRule{{Name: "list_projects", Effect: connectors.EffectAllow}},
			}},
		},
		ConnectorCaller: &fakePlatformMCPCaller{},
		BrokerBaseURL:   broker.URL,
		HTTPClient:      broker.Client(),
	})

	callBody := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"slug":"neon","tool":"list_projects","arguments":{}}}}`

	// Seed session cache.
	rr := postPlatformMCPBody(h, callBody)
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "ok") || !strings.Contains(rr.Body.String(), "[BEGIN EXTERNAL CONTENT]") {
		t.Fatalf("seed call failed: %d %s", rr.Code, rr.Body.String())
	}

	// HTTP 200 JSON-RPC error mentioning "session" and "not found" must NOT retry.
	mu.Lock()
	return200Er = true
	initCount = 0
	callCount = 0
	mu.Unlock()
	_ = postPlatformMCPBody(h, callBody)
	mu.Lock()
	if initCount != 0 || callCount != 1 {
		t.Fatalf("expected 200 JSON-RPC error not to retry; got init=%d call=%d", initCount, callCount)
	}
	return200Er = false
	always404 = true
	initCount = 0
	callCount = 0
	mu.Unlock()

	// Empty HTTP 404 evicts and retries exactly once (stops after 2nd 404).
	_ = postPlatformMCPBody(h, callBody)
	mu.Lock()
	if initCount != 1 || callCount != 2 {
		t.Fatalf("expected empty 404 to retry exactly once; got init=%d call=%d", initCount, callCount)
	}
	mu.Unlock()
}

func TestPlatformMCPCallToolSameExecutionDifferentConnectors(t *testing.T) {
	var (
		mu       sync.Mutex
		sessions = make(map[string][]string)
		seq      int
	)
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req["method"] {
		case mcpMethodInitialize:
			mu.Lock()
			seq++
			sid := fmt.Sprintf("%s-sess-%d", r.URL.Path, seq)
			mu.Unlock()
			w.Header().Set(mcpSessionIDHeader, sid)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`))
		case mcpMethodNotificationsInitialized:
			w.WriteHeader(http.StatusAccepted)
		case mcpMethodToolsCall:
			mu.Lock()
			sessions[r.URL.Path] = append(sessions[r.URL.Path], r.Header.Get(mcpSessionIDHeader))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		}
	}))
	defer broker.Close()

	capRow := &store.PlatformMCPCapability{
		ID:          "pmcp_multi",
		ExecutionID: "exec-shared",
		Namespace:   "ns-a",
		AgentID:     "agent-1",
		Scopes:      []string{store.PlatformMCPScopeConnectorsRead},
	}
	h := NewPlatformMCPHandler(PlatformMCPHandlerConfig{
		Store: &fakePlatformMCPStoreSimple{capRow: capRow},
		Connectors: &fakePlatformMCPConnectorReaderSimple{
			conns: []connectors.Connector{
				{ID: "c1", Slug: "neon", Kind: connectors.KindMCP, Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "ping", Effect: connectors.EffectAllow}}},
				{ID: "c2", Slug: "cf", Kind: connectors.KindMCP, Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "ping", Effect: connectors.EffectAllow}}},
			},
			bindings: []connectors.Binding{
				{ConnectorID: "c1", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "ping", Effect: connectors.EffectAllow}}},
				{ConnectorID: "c2", Enabled: true, AllowedTools: []connectors.ToolRule{{Name: "ping", Effect: connectors.EffectAllow}}},
			},
		},
		ConnectorCaller: &fakePlatformMCPCaller{},
		BrokerBaseURL:   broker.URL,
		HTTPClient:      broker.Client(),
	})

	_ = postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"call_tool","arguments":{"slug":"neon","tool":"ping","arguments":{}}}}`)
	_ = postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"call_tool","arguments":{"slug":"cf","tool":"ping","arguments":{}}}}`)
	_ = postPlatformMCPBody(h, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"call_tool","arguments":{"slug":"neon","tool":"ping","arguments":{}}}}`)

	mu.Lock()
	defer mu.Unlock()
	if got := sessions["/mcp/neon"]; len(got) != 2 || got[0] != got[1] {
		t.Fatalf("expected neon to reuse its own session, got %v", got)
	}
	if got := sessions["/mcp/cf"]; len(got) != 1 || got[0] == sessions["/mcp/neon"][0] {
		t.Fatalf("expected cf to use distinct session, got cf=%v neon=%v", got, sessions["/mcp/neon"])
	}
}

func TestMCPSessionCacheEdgeCasesAndConcurrency(t *testing.T) {
	now := time.Now()
	c := newMCPSessionCache(4, time.Minute)
	c.now = func() time.Time { return now }

	// Empty-key guards.
	c.put(mcpSessionCacheKey{namespace: "ns", executionID: "", connectorID: "c1"}, "s0", "2025-03-26")
	c.put(mcpSessionCacheKey{namespace: "ns", executionID: "e1", connectorID: ""}, "s0", "2025-03-26")
	c.markNoDelete("")
	if c.isNoDelete("") {
		t.Fatal("expected empty connectorID never marked noDelete")
	}

	// Compare-and-delete mismatch must keep the newer entry.
	k := mcpSessionCacheKey{namespace: "ns", executionID: "e1", connectorID: "c1"}
	c.put(k, "s-new", "2025-03-26")
	c.delete(k, "s-stale")
	if got, ok := c.get(k); !ok || got.sessionID != "s-new" {
		t.Fatalf("expected s-new preserved on CAS mismatch, got ok=%v entry=%+v", ok, got)
	}
	c.delete(k, "s-new")
	if _, ok := c.get(k); ok {
		t.Fatal("expected entry deleted on matching sessionID")
	}

	// noDelete TTL expiry and namespace/connectorID isolation.
	c.markNoDelete("conn-1")
	if !c.isNoDelete("conn-1") {
		t.Fatal("expected conn-1 marked noDelete")
	}
	if c.isNoDelete("conn-2") {
		t.Fatal("expected conn-2 not marked noDelete")
	}
	now = now.Add(2 * time.Minute)
	if c.isNoDelete("conn-1") {
		t.Fatal("expected conn-1 noDelete entry expired after TTL")
	}

	// Concurrent race check.
	conc := newMCPSessionCache(16, time.Minute)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			key := mcpSessionCacheKey{namespace: "ns", executionID: fmt.Sprintf("e-%d", id%3), connectorID: fmt.Sprintf("c-%d", id%2)}
			for i := 0; i < 50; i++ {
				sid := fmt.Sprintf("s-%d-%d", id, i)
				conc.put(key, sid, "2025-03-26")
				_, _ = conc.get(key)
				if i%5 == 0 {
					conc.delete(key, sid)
				}
				conc.markNoDelete(key.connectorID)
				_ = conc.isNoDelete(key.connectorID)
			}
		}(g)
	}
	wg.Wait()
}

func TestMCPSessionCacheExpiryAndEviction(t *testing.T) {
	now := time.Now()
	c := newMCPSessionCache(2, time.Minute)
	c.now = func() time.Time { return now }

	k1 := mcpSessionCacheKey{executionID: "e1", connectorID: "c1"}
	k2 := mcpSessionCacheKey{executionID: "e2", connectorID: "c1"}
	k3 := mcpSessionCacheKey{executionID: "e3", connectorID: "c1"}

	c.put(k1, "s1", "2025-03-26")
	now = now.Add(time.Second)
	c.put(k2, "s2", "2025-03-26")
	now = now.Add(time.Second)
	// Touch k1 so k2 is now least-recently-used.
	if _, ok := c.get(k1); !ok {
		t.Fatal("expected k1 hit")
	}
	now = now.Add(time.Second)
	c.put(k3, "s3", "2025-03-26")

	if _, ok := c.get(k2); ok {
		t.Fatal("expected LRU entry k2 to be evicted")
	}
	if _, ok := c.get(k1); !ok {
		t.Fatal("expected k1 retained")
	}
	if _, ok := c.get(k3); !ok {
		t.Fatal("expected k3 retained")
	}

	now = now.Add(2 * time.Minute)
	if _, ok := c.get(k1); ok {
		t.Fatal("expected k1 expired after TTL")
	}
}
