package connectors

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeMCPSessionStore struct {
	mu       sync.Mutex
	sessions map[string]*fakeMCPSessionRow
}

type fakeMCPSessionRow struct {
	connectorID  string
	hash         [32]byte
	executionKey string
	namespace    string
	expiresAt    time.Time
	revokedAt    *time.Time
}

func newFakeMCPSessionStore() *fakeMCPSessionStore {
	return &fakeMCPSessionStore{sessions: make(map[string]*fakeMCPSessionRow)}
}

func mcpSessionMapKey(connectorID string, hash [32]byte) string {
	return connectorID + ":" + string(hash[:])
}

func (f *fakeMCPSessionStore) UpsertMCPSession(_ context.Context, namespace, connectorID, sessionID, executionKey string, expiresAt time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	hash := sha256.Sum256([]byte(sessionID))
	k := mcpSessionMapKey(connectorID, hash)
	if row, ok := f.sessions[k]; ok {
		if row.executionKey != executionKey || row.namespace != namespace || row.revokedAt != nil {
			return ErrMCPSessionCollision
		}
		return nil
	}
	f.sessions[k] = &fakeMCPSessionRow{
		connectorID:  connectorID,
		hash:         hash,
		executionKey: executionKey,
		namespace:    namespace,
		expiresAt:    expiresAt,
	}
	return nil
}

func (f *fakeMCPSessionStore) VerifyMCPSession(_ context.Context, namespace, connectorID, sessionID, executionKey string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	hash := sha256.Sum256([]byte(sessionID))
	row, ok := f.sessions[mcpSessionMapKey(connectorID, hash)]
	if !ok {
		return false, nil
	}
	return row.executionKey == executionKey && row.namespace == namespace && row.revokedAt == nil && row.expiresAt.After(time.Now()), nil
}

func (f *fakeMCPSessionStore) RevokeMCPSession(_ context.Context, namespace, connectorID, sessionID, executionKey string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	hash := sha256.Sum256([]byte(sessionID))
	row, ok := f.sessions[mcpSessionMapKey(connectorID, hash)]
	if ok && row.executionKey == executionKey && row.namespace == namespace && row.revokedAt == nil {
		now := time.Now()
		row.revokedAt = &now
	}
	return nil
}

func (f *fakeMCPSessionStore) SweepExpiredMCPSessions(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var deleted int64
	cutoff := time.Now().Add(-time.Hour)
	for k, row := range f.sessions {
		if !row.expiresAt.After(time.Now()) || (row.revokedAt != nil && !row.revokedAt.After(cutoff)) {
			delete(f.sessions, k)
			deleted++
		}
	}
	return deleted, nil
}

type fakeAuditErr struct{ err error }

func (f fakeAuditErr) WriteAuditEvent(context.Context, AuditEvent) error { return f.err }

type fakeMCPAuth struct {
	caps map[string]Capability
}

func (f fakeMCPAuth) AuthenticateToken(_ context.Context, rawToken string) (Capability, error) {
	c, ok := f.caps[rawToken]
	if !ok {
		return Capability{}, ErrUnauthorized
	}
	return c, nil
}

func newTestMCPBroker(
	t *testing.T,
	kind string,
	connTools, bindTools []ToolRule,
	sessions MCPSessionStore,
	audit AuditWriter,
	upstream http.HandlerFunc,
) (*Broker, *fakeAudit) {
	t.Helper()
	srv := httptest.NewServer(upstream)
	t.Cleanup(srv.Close)

	var fa *fakeAudit
	if audit == nil {
		fa = &fakeAudit{}
		audit = fa
	}
	conn := Connector{
		ID:           "conn_mcp1",
		Namespace:    "team-a",
		Slug:         "linear-mcp",
		UpstreamURL:  "https://mcp.example.com/v1/mcp",
		CredentialID: "ccred_1",
		Enabled:      true,
		Kind:         kind,
		AllowedTools: connTools,
		RateLimitRPS: 100,
	}
	binding := Binding{
		ID:           "cbind_1",
		Namespace:    "team-a",
		ConnectorID:  conn.ID,
		Enabled:      true,
		AllowedTools: bindTools,
	}
	auth := fakeMCPAuth{
		caps: map[string]Capability{
			"tok-a": {ID: "ccap_a", Namespace: "team-a", ExecutionID: "exec-a", ExpiresAt: time.Now().Add(time.Hour)},
			"tok-b": {ID: "ccap_b", Namespace: "team-a", ExecutionID: "exec-b", ExpiresAt: time.Now().Add(time.Hour)},
		},
	}
	broker := NewBroker(BrokerConfig{
		Authenticator: auth,
		Resolver: &fakeResolver{
			conn:    conn,
			binding: binding,
		},
		Secrets: &fakeSecrets{
			secret: CredentialSecret{AuthType: AuthBearer, Value: "upstream-secret-token"},
		},
		Audit:       audit,
		MCPSessions: sessions,
		TransportFactory: func(_ string) http.RoundTripper {
			return roundTripFunc(func(r *http.Request) (*http.Response, error) {
				reqCopy := r.Clone(r.Context())
				reqCopy.URL.Scheme = "http"
				reqCopy.URL.Host = strings.TrimPrefix(srv.URL, "http://")
				return srv.Client().Transport.RoundTrip(reqCopy)
			})
		},
	})
	return broker, fa
}

func TestBrokerMCPKindMismatch(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	brokerHTTP, auditHTTP := newTestMCPBroker(t, KindHTTP, nil, nil, sessions, nil, func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("upstream must not be called")
	})
	req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("X-Buddy-Connector-Token", "tok-a")
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	brokerHTTP.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d body=%s", rr.Code, rr.Body.String())
	}
	if len(auditHTTP.events) != 1 || auditHTTP.events[0].Reason != "connector_kind_mismatch" {
		t.Fatalf("unexpected audit: %+v", auditHTTP.events)
	}

	brokerMCP, auditMCP := newTestMCPBroker(t, KindMCP, nil, nil, sessions, nil, func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("upstream must not be called")
	})
	req2 := httptest.NewRequest(http.MethodGet, "/c/linear-mcp/issues", nil)
	req2.Header.Set("X-Buddy-Connector-Token", "tok-a")
	rr2 := httptest.NewRecorder()
	brokerMCP.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d body=%s", rr2.Code, rr2.Body.String())
	}
	if len(auditMCP.events) != 1 || auditMCP.events[0].Reason != "connector_kind_mismatch" {
		t.Fatalf("unexpected audit: %+v", auditMCP.events)
	}
}

func TestBrokerMCPMethodAllowlist(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	upstreamCalls := 0
	broker, audit := newTestMCPBroker(
		t,
		KindMCP,
		[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
		[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
		sessions,
		nil,
		func(w http.ResponseWriter, _ *http.Request) {
			upstreamCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		},
	)

	reqPing := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	reqPing.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqPing.Header.Set("Content-Type", "application/json")
	rrPing := httptest.NewRecorder()
	broker.ServeHTTP(rrPing, reqPing)
	if rrPing.Code != http.StatusOK || upstreamCalls != 1 {
		t.Fatalf("expected ping allowed (status=200 calls=1), got status=%d calls=%d body=%s", rrPing.Code, upstreamCalls, rrPing.Body.String())
	}

	deniedMethods := []string{
		"resources/list",
		"resources/read",
		"prompts/list",
		"prompts/get",
	}
	for _, method := range deniedMethods {
		t.Run(method, func(t *testing.T) {
			callsBefore := upstreamCalls
			payload := `{"jsonrpc":"2.0","id":2,"method":"` + method + `"}`
			req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(payload))
			req.Header.Set("X-Buddy-Connector-Token", "tok-a")
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			broker.ServeHTTP(rr, req)
			if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "-32601") {
				t.Fatalf("expected HTTP 200 -32601 for %s, got %d body=%s", method, rr.Code, rr.Body.String())
			}
			if upstreamCalls != callsBefore {
				t.Fatalf("denied method %s must not reach upstream", method)
			}
			lastEv := audit.events[len(audit.events)-1]
			if lastEv.Decision != DecisionDeny || lastEv.Reason != "mcp_method_denied" {
				t.Fatalf("unexpected audit for %s: %+v", method, lastEv)
			}
		})
	}
}

func TestBrokerMCPToolsListAndCallFiltering(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	upstreamCalls := 0
	var gotAuth, gotAcceptEnc string
	broker, audit := newTestMCPBroker(
		t,
		KindMCP,
		[]ToolRule{{Name: "get_*", Effect: EffectAllow}, {Name: "list_*", Effect: EffectAllow}, {Name: "delete_*", Effect: EffectDeny}},
		[]ToolRule{{Name: "get_issue", Effect: EffectAllow}, {Name: "list_issues", Effect: EffectAllow}},
		sessions,
		nil,
		func(w http.ResponseWriter, r *http.Request) {
			upstreamCalls++
			gotAuth = r.Header.Get("Authorization")
			gotAcceptEnc = r.Header.Get("Accept-Encoding")
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(string(body), "tools/list") {
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"get_issue"},{"name":"list_issues"},{"name":"delete_issue"}]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"ok":true}}`))
		},
	)

	// tools/list JSON filtered.
	reqList := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	reqList.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqList.Header.Set("Content-Type", "application/json; charset=utf-8")
	reqList.Header.Set("Accept-Encoding", "gzip")
	rrList := httptest.NewRecorder()
	broker.ServeHTTP(rrList, reqList)
	if rrList.Code != http.StatusOK {
		t.Fatalf("tools/list status=%d body=%s", rrList.Code, rrList.Body.String())
	}
	if gotAuth != "Bearer upstream-secret-token" {
		t.Fatalf("expected injected bearer auth, got %q", gotAuth)
	}
	if gotAcceptEnc != "identity" {
		t.Fatalf("expected Accept-Encoding identity, got %q", gotAcceptEnc)
	}
	if strings.Contains(rrList.Body.String(), "delete_issue") || !strings.Contains(rrList.Body.String(), "get_issue") {
		t.Fatalf("unexpected filtered tools/list: %s", rrList.Body.String())
	}

	// tools/call denied must NOT hit upstream and must return HTTP 200 JSON-RPC -32003.
	callsBefore := upstreamCalls
	reqDeny := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"delete_issue"}}`))
	reqDeny.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqDeny.Header.Set("Content-Type", "application/json")
	rrDeny := httptest.NewRecorder()
	broker.ServeHTTP(rrDeny, reqDeny)
	if rrDeny.Code != http.StatusOK || !strings.Contains(rrDeny.Body.String(), "-32003") {
		t.Fatalf("expected HTTP 200 -32003, got %d body=%s", rrDeny.Code, rrDeny.Body.String())
	}
	if upstreamCalls != callsBefore {
		t.Fatal("denied tool call must not reach upstream")
	}
	lastEv := audit.events[len(audit.events)-1]
	if lastEv.Decision != DecisionDeny || lastEv.Reason != "tool_denied" || lastEv.Path != "/tools/delete_issue" {
		t.Fatalf("unexpected deny audit: %+v", lastEv)
	}

	// tools/call allowed reaches upstream.
	reqAllow := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_issue"}}`))
	reqAllow.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqAllow.Header.Set("Content-Type", "application/json")
	rrAllow := httptest.NewRecorder()
	broker.ServeHTTP(rrAllow, reqAllow)
	if rrAllow.Code != http.StatusOK || !strings.Contains(rrAllow.Body.String(), `"ok":true`) {
		t.Fatalf("expected allowed tool call ok, got %d body=%s", rrAllow.Code, rrAllow.Body.String())
	}
}

func TestBrokerMCPSSEAndContentTypeFailClosed(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	mode := "sse"
	broker, audit := newTestMCPBroker(
		t,
		KindMCP,
		[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
		[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
		sessions,
		nil,
		func(w http.ResponseWriter, r *http.Request) {
			if mode == "bad-ct" {
				w.Header().Set("Content-Type", "text/plain")
				_, _ = w.Write([]byte("unexpected"))
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"tools\":[{\"name\":\"get_issue\"},{\"name\":\"delete_issue\"}]}}\n\n"))
			_, _ = w.Write([]byte("event: ping\ndata: {}\n\n"))
		},
	)

	req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("X-Buddy-Connector-Token", "tok-a")
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	broker.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("sse status=%d body=%s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "delete_issue") || !strings.Contains(rr.Body.String(), "get_issue") {
		t.Fatalf("expected SSE tools/list filtered, got %s", rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "event: ping\ndata: {}") {
		t.Fatalf("expected non-tools event passed verbatim, got %s", rr.Body.String())
	}

	mode = "bad-ct"
	req2 := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req2.Header.Set("X-Buddy-Connector-Token", "tok-a")
	req2.Header.Set("Content-Type", "application/json")
	rr2 := httptest.NewRecorder()
	broker.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for bad content-type on tools/list, got %d", rr2.Code)
	}
	if audit.events[len(audit.events)-1].Reason != "unexpected_content_type" {
		t.Fatalf("expected unexpected_content_type audit, got %+v", audit.events[len(audit.events)-1])
	}
}

func TestBrokerMCPMultiReplicaSessionIsolationAndDelete(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	var gotLastEventID string
	upstreamHandler := func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			w.Header().Set("Mcp-Session-Id", "sess-abc-123")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
		case http.MethodGet:
			gotLastEventID = r.Header.Get("Last-Event-ID")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: ok\n\n"))
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		}
	}
	broker1, _ := newTestMCPBroker(t, KindMCP, []ToolRule{{Name: "*", Effect: EffectAllow}}, []ToolRule{{Name: "*", Effect: EffectAllow}}, sessions, nil, upstreamHandler)
	broker2, audit2 := newTestMCPBroker(t, KindMCP, []ToolRule{{Name: "*", Effect: EffectAllow}}, []ToolRule{{Name: "*", Effect: EffectAllow}}, sessions, nil, upstreamHandler)

	// Execution A initializes session on replica 1.
	reqInit := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	reqInit.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqInit.Header.Set("Content-Type", "application/json")
	rrInit := httptest.NewRecorder()
	broker1.ServeHTTP(rrInit, reqInit)
	if rrInit.Code != http.StatusOK || rrInit.Header().Get("Mcp-Session-Id") != "sess-abc-123" {
		t.Fatalf("init failed: %d headers=%v", rrInit.Code, rrInit.Header())
	}

	// Execution B attempts hijack on replica 2 for POST, GET, DELETE.
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		var body io.Reader
		if method == http.MethodPost {
			body = bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
		}
		req := httptest.NewRequest(method, "/mcp/linear-mcp", body)
		req.Header.Set("X-Buddy-Connector-Token", "tok-b")
		req.Header.Set("Mcp-Session-Id", "sess-abc-123")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		}
		rr := httptest.NewRecorder()
		broker2.ServeHTTP(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("%s hijack expected 403, got %d", method, rr.Code)
		}
		if audit2.events[len(audit2.events)-1].Reason != "session_not_owned" {
			t.Fatalf("%s hijack expected session_not_owned, got %+v", method, audit2.events[len(audit2.events)-1])
		}
	}

	// Execution A GET with Last-Event-ID succeeds on replica 2.
	reqGet := httptest.NewRequest(http.MethodGet, "/mcp/linear-mcp", nil)
	reqGet.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqGet.Header.Set("Mcp-Session-Id", "sess-abc-123")
	reqGet.Header.Set("Last-Event-ID", "evt-42")
	rrGet := httptest.NewRecorder()
	broker2.ServeHTTP(rrGet, reqGet)
	if rrGet.Code != http.StatusOK || gotLastEventID != "evt-42" {
		t.Fatalf("get failed: code=%d lastEventID=%q", rrGet.Code, gotLastEventID)
	}

	// Execution A DELETE revokes session across all replicas.
	reqDel := httptest.NewRequest(http.MethodDelete, "/mcp/linear-mcp", nil)
	reqDel.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqDel.Header.Set("Mcp-Session-Id", "sess-abc-123")
	rrDel := httptest.NewRecorder()
	broker1.ServeHTTP(rrDel, reqDel)
	if rrDel.Code != http.StatusNoContent {
		t.Fatalf("delete failed: %d", rrDel.Code)
	}

	// Reuse after delete fails on replica 2.
	reqReuse := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"ping"}`))
	reqReuse.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqReuse.Header.Set("Content-Type", "application/json")
	reqReuse.Header.Set("Mcp-Session-Id", "sess-abc-123")
	rrReuse := httptest.NewRecorder()
	broker2.ServeHTTP(rrReuse, reqReuse)
	if rrReuse.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after delete, got %d", rrReuse.Code)
	}
}

func TestBrokerMCPContentEncodingAndAuditFailClosed(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	broker, _ := newTestMCPBroker(t, KindMCP, []ToolRule{{Name: "*", Effect: EffectAllow}}, []ToolRule{{Name: "*", Effect: EffectAllow}}, sessions, nil, func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("upstream must not be called")
	})

	req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{}`))
	req.Header.Set("X-Buddy-Connector-Token", "tok-a")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	rr := httptest.NewRecorder()
	broker.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415, got %d", rr.Code)
	}

	reqBadCT := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{}`))
	reqBadCT.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqBadCT.Header.Set("Content-Type", "text/plain")
	rrBadCT := httptest.NewRecorder()
	broker.ServeHTTP(rrBadCT, reqBadCT)
	if rrBadCT.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415, got %d", rrBadCT.Code)
	}

	// Fail-closed audit returns 503.
	brokerFailAudit, _ := newTestMCPBroker(t, KindMCP, nil, nil, sessions, fakeAuditErr{err: errors.New("db down")}, func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("upstream must not be called when audit fails")
	})
	reqDeny := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"foo"}}`))
	reqDeny.Header.Set("X-Buddy-Connector-Token", "tok-a")
	reqDeny.Header.Set("Content-Type", "application/json")
	rrDeny := httptest.NewRecorder()
	brokerFailAudit.ServeHTTP(rrDeny, reqDeny)
	if rrDeny.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on audit failure, got %d", rrDeny.Code)
	}
}

func TestBrokerMCPDuplicateKeyAndBatchRejected(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	broker, _ := newTestMCPBroker(t, KindMCP, []ToolRule{{Name: "*", Effect: EffectAllow}}, []ToolRule{{Name: "*", Effect: EffectAllow}}, sessions, nil, func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("upstream must not be called")
	})

	for _, payload := range []string{
		`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"a","name":"b"}}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(payload))
		req.Header.Set("X-Buddy-Connector-Token", "tok-a")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		broker.ServeHTTP(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d", payload, rr.Code)
		}
	}
}

func TestFakeMCPSessionSweep(t *testing.T) {
	store := newFakeMCPSessionStore()
	ctx := context.Background()
	_ = store.UpsertMCPSession(ctx, "ns", "c1", "active", "e1", time.Now().Add(time.Hour))
	_ = store.UpsertMCPSession(ctx, "ns", "c1", "expired", "e1", time.Now().Add(-time.Minute))
	_ = store.UpsertMCPSession(ctx, "ns", "c1", "old-revoked", "e1", time.Now().Add(time.Hour))
	oldRevoked := time.Now().Add(-2 * time.Hour)
	hash := sha256.Sum256([]byte("old-revoked"))
	store.sessions[mcpSessionMapKey("c1", hash)].revokedAt = &oldRevoked

	deleted, err := store.SweepExpiredMCPSessions(ctx)
	if err != nil || deleted != 2 {
		t.Fatalf("expected 2 swept, got %d err=%v", deleted, err)
	}
	if ok, _ := store.VerifyMCPSession(ctx, "ns", "c1", "active", "e1"); !ok {
		t.Fatal("active session should remain")
	}
}

func TestBrokerMCPUpstreamErrorSecretScrubbedAndNoRedirect(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	mode := "secret-err"
	broker, _ := newTestMCPBroker(t, KindMCP, []ToolRule{{Name: "*", Effect: EffectAllow}}, []ToolRule{{Name: "*", Effect: EffectAllow}}, sessions, nil, func(w http.ResponseWriter, r *http.Request) {
		if mode == "redirect" {
			w.Header().Set("Location", "https://evil.example.com/steal")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad token upstream-secret-token"}`))
	})

	req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("X-Buddy-Connector-Token", "tok-a")
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	broker.ServeHTTP(rr, req)
	if strings.Contains(rr.Body.String(), "upstream-secret-token") || !strings.Contains(rr.Body.String(), scrubbedMarker) {
		t.Fatalf("expected scrubbed secret, got %s", rr.Body.String())
	}

	mode = "redirect"
	req2 := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"ping"}`))
	req2.Header.Set("X-Buddy-Connector-Token", "tok-a")
	req2.Header.Set("Content-Type", "application/json")
	rr2 := httptest.NewRecorder()
	broker.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusFound {
		t.Fatalf("expected 302 returned unfollowed, got %d", rr2.Code)
	}
}

func TestBrokerMCPJSONRPCErrorHelper(t *testing.T) {
	raw := jsonRPCErrorPayload(json.RawMessage(`"abc"`), jsonRPCErrorToolDenied, "tool access denied")
	var decoded struct {
		JSONRPC string `json:"jsonrpc"`
		ID      string `json:"id"`
		Error   struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.JSONRPC != "2.0" || decoded.ID != "abc" || decoded.Error.Code != -32003 {
		t.Fatalf("unexpected payload: %s", string(raw))
	}
}

func TestBrokerMCPUpstreamContentEncodingFailClosed(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	cases := []struct {
		name   string
		method string
		status int
		ct     string
		body   string
		enc    string
	}{
		{"post tools/list gzip", http.MethodPost, http.StatusOK, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}`, "gzip"},
		{"post 400 gzip", http.MethodPost, http.StatusBadRequest, "application/json", `{"error":"upstream-secret-token"}`, "gzip"},
		{"post 500 br", http.MethodPost, http.StatusInternalServerError, "application/json", `{"error":"upstream-secret-token"}`, "br"},
		{"get 400 gzip", http.MethodGet, http.StatusBadRequest, "text/plain", `upstream-secret-token`, "gzip"},
		{"delete 500 gzip", http.MethodDelete, http.StatusInternalServerError, "text/plain", `upstream-secret-token`, "gzip"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.method == http.MethodDelete {
				_ = sessions.UpsertMCPSession(context.Background(), "team-a", "conn_mcp1", "sess-ce-del", "exec-a", time.Now().Add(time.Hour))
			}
			broker, audit := newTestMCPBroker(
				t,
				KindMCP,
				[]ToolRule{{Name: "*", Effect: EffectAllow}},
				[]ToolRule{{Name: "*", Effect: EffectAllow}},
				sessions,
				nil,
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Encoding", tc.enc)
					w.Header().Set("Content-Type", tc.ct)
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				},
			)
			var reqBody io.Reader
			if tc.method == http.MethodPost {
				reqBody = strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
			}
			req := httptest.NewRequest(tc.method, "/mcp/linear-mcp", reqBody)
			req.Header.Set("X-Buddy-Connector-Token", "tok-a")
			if tc.method == http.MethodPost {
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.method == http.MethodDelete {
				req.Header.Set("Mcp-Session-Id", "sess-ce-del")
			}
			rr := httptest.NewRecorder()
			broker.ServeHTTP(rr, req)
			if rr.Code != http.StatusBadGateway {
				t.Fatalf("expected 502, got %d body=%s", rr.Code, rr.Body.String())
			}
			if len(audit.events) == 0 || audit.events[len(audit.events)-1].Reason != "unsupported_content_encoding" {
				t.Fatalf("expected unsupported_content_encoding audit, got %+v", audit.events)
			}
		})
	}
}

func TestBrokerMCPToolsListAndSSEFailClosed(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	jsonCases := []struct {
		name string
		body string
	}{
		{"batch array", `[{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"delete_issue"}]}}]`},
		{"malformed json", `{"jsonrpc":"2.0","id":1,`},
		{"mismatched id", `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"get_issue"}]}}`},
		{"duplicate tools key", `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"get_issue"}],"tools":[{"name":"delete_issue"}]}}`},
	}

	for _, tc := range jsonCases {
		t.Run("json_"+tc.name, func(t *testing.T) {
			broker, audit := newTestMCPBroker(
				t,
				KindMCP,
				[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
				[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
				sessions,
				nil,
				func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				},
			)
			req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			req.Header.Set("X-Buddy-Connector-Token", "tok-a")
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			broker.ServeHTTP(rr, req)
			if rr.Code != http.StatusBadGateway {
				t.Fatalf("expected 502, got %d body=%s", rr.Code, rr.Body.String())
			}
			if len(audit.events) == 0 || audit.events[len(audit.events)-1].Reason != "response_filter_failed" {
				t.Fatalf("expected response_filter_failed audit, got %+v", audit.events)
			}
		})
	}

	// SSE: mismatched id with result.tools is still filtered; duplicate tools key stops stream fail-closed.
	t.Run("sse_mismatched_id_filtered", func(t *testing.T) {
		broker, _ := newTestMCPBroker(
			t,
			KindMCP,
			[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
			[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
			sessions,
			nil,
			func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":99,\"result\":{\"tools\":[{\"name\":\"get_issue\"},{\"name\":\"delete_issue\"}]}}\n\n"))
			},
		)
		req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("X-Buddy-Connector-Token", "tok-a")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		broker.ServeHTTP(rr, req)
		if strings.Contains(rr.Body.String(), "delete_issue") || !strings.Contains(rr.Body.String(), "get_issue") {
			t.Fatalf("expected SSE mismatched id filtered, got %s", rr.Body.String())
		}
	})

	t.Run("sse_duplicate_tools_dropped", func(t *testing.T) {
		broker, _ := newTestMCPBroker(
			t,
			KindMCP,
			[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
			[]ToolRule{{Name: "get_issue", Effect: EffectAllow}},
			sessions,
			nil,
			func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"tools\":[{\"name\":\"get_issue\"}],\"tools\":[{\"name\":\"delete_issue\"}]}}\n\n"))
			},
		)
		req := httptest.NewRequest(http.MethodPost, "/mcp/linear-mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("X-Buddy-Connector-Token", "tok-a")
		req.Header.Set("Content-Type", "application/json")
		rr := httptest.NewRecorder()
		broker.ServeHTTP(rr, req)
		if strings.Contains(rr.Body.String(), "delete_issue") {
			t.Fatalf("duplicate tools SSE event must not leak, got %s", rr.Body.String())
		}
	})
}

func TestBrokerMCPGetAndDeleteErrorBodiesScrubbed(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	authSecrets := []struct {
		name   string
		secret CredentialSecret
	}{
		{"path_token", CredentialSecret{AuthType: AuthPathToken, Value: "super-secret-path-token"}},
		{"query", CredentialSecret{AuthType: AuthQuery, QueryParam: "api_key", Value: "super-secret-query-key"}},
	}

	cases := []struct {
		method string
		status int
	}{
		{http.MethodGet, http.StatusUnauthorized},
		{http.MethodGet, http.StatusMethodNotAllowed},
		{http.MethodDelete, http.StatusBadRequest},
		{http.MethodDelete, http.StatusNotFound},
	}

	for _, as := range authSecrets {
		for _, tc := range cases {
			t.Run(as.name+"_"+tc.method+"_"+http.StatusText(tc.status), func(t *testing.T) {
				sessID := "sess-err-" + as.name + "-" + tc.method + "-" + http.StatusText(tc.status)
				sessID = strings.ReplaceAll(sessID, " ", "-")
				_ = sessions.UpsertMCPSession(context.Background(), "team-a", "conn_mcp1", sessID, "exec-a", time.Now().Add(time.Hour))

				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "text/plain")
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte("failed using secret=" + as.secret.Value))
				}))
				t.Cleanup(srv.Close)

				upstreamURL := "https://mcp.example.com/v1/mcp"
				if as.secret.AuthType == AuthPathToken {
					upstreamURL = "https://mcp.example.com/v1/" + PathTokenPlaceholder + "/mcp"
				}
				conn := Connector{
					ID:           "conn_mcp1",
					Namespace:    "team-a",
					Slug:         "linear-mcp",
					UpstreamURL:  upstreamURL,
					CredentialID: "ccred_1",
					Enabled:      true,
					Kind:         KindMCP,
					AllowedTools: []ToolRule{{Name: "*", Effect: EffectAllow}},
					RateLimitRPS: 100,
				}
				binding := Binding{
					ID:           "cbind_1",
					Namespace:    "team-a",
					ConnectorID:  conn.ID,
					Enabled:      true,
					AllowedTools: []ToolRule{{Name: "*", Effect: EffectAllow}},
				}
				broker := NewBroker(BrokerConfig{
					Authenticator: fakeMCPAuth{
						caps: map[string]Capability{
							"tok-a": {ID: "ccap_a", Namespace: "team-a", ExecutionID: "exec-a", ExpiresAt: time.Now().Add(time.Hour)},
						},
					},
					Resolver:    &fakeResolver{conn: conn, binding: binding},
					Secrets:     &fakeSecrets{secret: as.secret},
					Audit:       &fakeAudit{},
					MCPSessions: sessions,
					TransportFactory: func(_ string) http.RoundTripper {
						return roundTripFunc(func(r *http.Request) (*http.Response, error) {
							reqCopy := r.Clone(r.Context())
							reqCopy.URL.Scheme = "http"
							reqCopy.URL.Host = strings.TrimPrefix(srv.URL, "http://")
							return srv.Client().Transport.RoundTrip(reqCopy)
						})
					},
				})

				req := httptest.NewRequest(tc.method, "/mcp/linear-mcp", nil)
				req.Header.Set("X-Buddy-Connector-Token", "tok-a")
				req.Header.Set("Mcp-Session-Id", sessID)
				rr := httptest.NewRecorder()
				broker.ServeHTTP(rr, req)
				if rr.Code != tc.status {
					t.Fatalf("expected %d, got %d body=%s", tc.status, rr.Code, rr.Body.String())
				}
				if strings.Contains(rr.Body.String(), as.secret.Value) || !strings.Contains(rr.Body.String(), scrubbedMarker) {
					t.Fatalf("expected secret scrubbed with %s, got %q", scrubbedMarker, rr.Body.String())
				}
			})
		}
	}
}

func TestBrokerMCPGet405CacheHitAndAudit(t *testing.T) {
	sessions := newFakeMCPSessionStore()
	upstreamCalls := 0
	broker, audit := newTestMCPBroker(
		t,
		KindMCP,
		[]ToolRule{{Name: "*", Effect: EffectAllow}},
		[]ToolRule{{Name: "*", Effect: EffectAllow}},
		sessions,
		nil,
		func(w http.ResponseWriter, r *http.Request) {
			upstreamCalls++
			if r.Method != http.MethodGet {
				t.Fatalf("expected GET, got %s", r.Method)
			}
			w.WriteHeader(http.StatusMethodNotAllowed)
		},
	)

	for i := 1; i <= 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/mcp/linear-mcp", nil)
		req.Header.Set("X-Buddy-Connector-Token", "tok-a")
		rr := httptest.NewRecorder()
		broker.ServeHTTP(rr, req)
		if rr.Code != http.StatusMethodNotAllowed {
			t.Fatalf("request %d: expected 405, got %d body=%s", i, rr.Code, rr.Body.String())
		}
		if i == 2 {
			if got := rr.Header().Get("Allow"); got != "POST, DELETE" {
				t.Fatalf("request %d: expected Allow=POST, DELETE on cached 405, got %q", i, got)
			}
		}
	}

	if upstreamCalls != 1 {
		t.Fatalf("expected 1 upstream call, got %d", upstreamCalls)
	}
	if len(audit.events) != 2 {
		t.Fatalf("expected 2 audit events, got %d", len(audit.events))
	}
	for i, ev := range audit.events {
		if ev.Decision != DecisionAllow || ev.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("audit %d: unexpected event %+v", i, ev)
		}
	}

	// Expire entry and confirm upstream is called again.
	broker.mcpGet405Mu.Lock()
	for k, entry := range broker.mcpGet405Cache {
		if !strings.Contains(k, "\x00") {
			broker.mcpGet405Mu.Unlock()
			t.Fatalf("expected connector ID and normalized URL cache key, got %q", k)
		}
		entry.expiresAt = time.Now().Add(-time.Second)
	}
	broker.mcpGet405Mu.Unlock()

	req3 := httptest.NewRequest(http.MethodGet, "/mcp/linear-mcp", nil)
	req3.Header.Set("X-Buddy-Connector-Token", "tok-a")
	rr3 := httptest.NewRecorder()
	broker.ServeHTTP(rr3, req3)
	if rr3.Code != http.StatusMethodNotAllowed {
		t.Fatalf("request 3: expected 405, got %d", rr3.Code)
	}
	if upstreamCalls != 2 {
		t.Fatalf("expected 2 upstream calls after expiry, got %d", upstreamCalls)
	}
}

func TestBrokerMCPGet405CacheTTLExpiry(t *testing.T) {
	b := NewBroker(BrokerConfig{})
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	u := "https://mcp.example.com/v1/mcp"

	b.cacheMCPGet405(u, base)
	if !b.isMCPGet405Cached(u, base.Add(mcpGet405CacheTTL-time.Second)) {
		t.Fatal("expected cache hit before TTL expiry")
	}
	if b.isMCPGet405Cached(u, base.Add(mcpGet405CacheTTL)) {
		t.Fatal("expected cache miss at TTL expiry")
	}
	b.mcpGet405Mu.Lock()
	if len(b.mcpGet405Cache) != 0 {
		t.Fatalf("expected expired entry deleted, got %d entries", len(b.mcpGet405Cache))
	}
	b.mcpGet405Mu.Unlock()
}

func TestBrokerMCPGet405CacheLRUCap(t *testing.T) {
	b := NewBroker(BrokerConfig{})
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	for i := 0; i < maxCachedMCPGet405; i++ {
		u := "https://mcp.example.com/" + strconv.Itoa(i)
		b.cacheMCPGet405(u, base.Add(time.Duration(i)*time.Millisecond))
	}

	// Touch entry 0 so entry 1 becomes the least recently used.
	u0 := "https://mcp.example.com/0"
	u1 := "https://mcp.example.com/1"
	touchTime := base.Add(time.Duration(maxCachedMCPGet405) * time.Millisecond)
	if !b.isMCPGet405Cached(u0, touchTime) {
		t.Fatal("expected entry 0 cached")
	}

	uNew := "https://mcp.example.com/new"
	b.cacheMCPGet405(uNew, touchTime.Add(time.Millisecond))

	b.mcpGet405Mu.Lock()
	size := len(b.mcpGet405Cache)
	b.mcpGet405Mu.Unlock()
	if size != maxCachedMCPGet405 {
		t.Fatalf("expected cache size %d, got %d", maxCachedMCPGet405, size)
	}
	if !b.isMCPGet405Cached(u0, touchTime.Add(2*time.Millisecond)) {
		t.Fatal("expected recently touched entry 0 retained")
	}
	if b.isMCPGet405Cached(u1, touchTime.Add(2*time.Millisecond)) {
		t.Fatal("expected least recently used entry 1 evicted")
	}
	if !b.isMCPGet405Cached(uNew, touchTime.Add(2*time.Millisecond)) {
		t.Fatal("expected new entry cached")
	}
}

func TestBrokerMCPGet405CacheBypassesNon405(t *testing.T) {
	statuses := []int{
		http.StatusOK,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusInternalServerError,
		http.StatusBadGateway,
	}
	for _, status := range statuses {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			sessions := newFakeMCPSessionStore()
			upstreamCalls := 0
			broker, _ := newTestMCPBroker(
				t,
				KindMCP,
				[]ToolRule{{Name: "*", Effect: EffectAllow}},
				[]ToolRule{{Name: "*", Effect: EffectAllow}},
				sessions,
				nil,
				func(w http.ResponseWriter, _ *http.Request) {
					upstreamCalls++
					if status == http.StatusOK {
						w.Header().Set("Content-Type", "text/event-stream")
						w.WriteHeader(http.StatusOK)
						_, _ = w.Write([]byte("data: ok\n\n"))
						return
					}
					w.WriteHeader(status)
				},
			)

			for i := 1; i <= 2; i++ {
				req := httptest.NewRequest(http.MethodGet, "/mcp/linear-mcp", nil)
				req.Header.Set("X-Buddy-Connector-Token", "tok-a")
				rr := httptest.NewRecorder()
				broker.ServeHTTP(rr, req)
				if rr.Code != status {
					t.Fatalf("request %d: expected %d, got %d", i, status, rr.Code)
				}
			}

			if upstreamCalls != 2 {
				t.Fatalf("expected 2 upstream calls for status %d, got %d", status, upstreamCalls)
			}
			broker.mcpGet405Mu.Lock()
			size := len(broker.mcpGet405Cache)
			broker.mcpGet405Mu.Unlock()
			if size != 0 {
				t.Fatalf("expected empty 405 cache for status %d, got %d", status, size)
			}
		})
	}
}

func TestBrokerMCPGet405CacheConcurrent(t *testing.T) {
	b := NewBroker(BrokerConfig{})
	base := time.Now()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				u := "https://mcp.example.com/" + strconv.Itoa((id*13+i)%300)
				b.cacheMCPGet405(u, base.Add(time.Duration(i)*time.Millisecond))
				_ = b.isMCPGet405Cached(u, base.Add(time.Duration(i)*time.Millisecond))
			}
		}(g)
	}
	wg.Wait()
	b.mcpGet405Mu.Lock()
	size := len(b.mcpGet405Cache)
	b.mcpGet405Mu.Unlock()
	if size > maxCachedMCPGet405 {
		t.Fatalf("cache exceeded cap: got %d > %d", size, maxCachedMCPGet405)
	}
}

func TestBrokerMCPGet405CacheKeyURLChange(t *testing.T) {
	u1, err := url.Parse("https://user:secret@mcp.example.com/v1/mcp?token=abc#frag")
	if err != nil {
		t.Fatalf("parse u1: %v", err)
	}
	u1Clean, err := url.Parse("https://mcp.example.com/v1/mcp")
	if err != nil {
		t.Fatalf("parse u1Clean: %v", err)
	}
	u2, err := url.Parse("https://mcp.example.com/v2/mcp")
	if err != nil {
		t.Fatalf("parse u2: %v", err)
	}

	k1 := mcpGet405CacheKey("conn-1", u1)
	k1Clean := mcpGet405CacheKey("conn-1", u1Clean)
	k2 := mcpGet405CacheKey("conn-1", u2)

	want1 := "conn-1\x00https://mcp.example.com/v1/mcp"
	if k1 != want1 {
		t.Fatalf("k1 = %q, want %q", k1, want1)
	}
	if k1 != k1Clean {
		t.Fatalf("expected userinfo/query/fragment to be stripped: %q != %q", k1, k1Clean)
	}
	if strings.Contains(k1, "secret") || strings.Contains(k1, "token") || strings.Contains(k1, "frag") {
		t.Fatalf("cache key must not retain credentials/query/fragment: %q", k1)
	}
	if k1 == k2 {
		t.Fatalf("expected distinct cache keys for changed URL, both %q", k1)
	}
	if got := mcpGet405CacheKey("", u1); got != "https://mcp.example.com/v1/mcp" {
		t.Fatalf("empty connector ID key = %q, want normalized URL", got)
	}
	if got := mcpGet405CacheKey("conn-1", nil); got != "conn-1" {
		t.Fatalf("nil URL key = %q, want %q", got, "conn-1")
	}
	if got := mcpGet405CacheKey(" ", nil); got != "" {
		t.Fatalf("empty ID and nil URL key = %q, want empty", got)
	}
}
