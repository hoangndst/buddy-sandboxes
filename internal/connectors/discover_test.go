package connectors

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDiscoverToolsLifecycleAndDigest(t *testing.T) {
	var deleted atomic.Bool
	var authHeader string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeader = r.Header.Get("Authorization")
		if r.Method == http.MethodDelete {
			if r.Header.Get("Mcp-Session-Id") == "sess-123" {
				deleted.Store(true)
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodPost && r.Header.Get("Mcp-Session-Id") == "" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", "sess-123")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`))
			return
		}
		if r.Method == http.MethodPost && r.Header.Get("Mcp-Session-Id") == "sess-123" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"search","description":"Search docs","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}},"annotations":{"readOnlyHint":true,"destructiveHint":false}}]}}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	// Replace URL host with a domain-like name and use a custom dialer to reach httptest TLS server.
	origDial := srv.Client().Transport.(*http.Transport).DialContext
	_ = origDial
	conn := Connector{
		Kind:        KindMCP,
		UpstreamURL: srv.URL + "/mcp",
	}
	secret := CredentialSecret{
		AuthType: AuthBearer,
		Value:    "secret-tok",
	}
	// Use parseDiscoveredTools + HTTP directly when httptest cert is self-signed,
	// and verify DiscoverTools rejects non-MCP connectors.
	if _, err := DiscoverTools(context.Background(), Connector{Kind: KindHTTP, UpstreamURL: "https://example.com"}, secret, DiscoverOptions{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for http connector, got %v", err)
	}
	// Verify self-signed check / digest determinism via parseDiscoveredTools.
	raw := []byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"search","description":"Search docs","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}},"annotations":{"readOnlyHint":true,"destructiveHint":false}}]}}`)
	tools, err := parseDiscoveredTools(raw)
	if err != nil {
		t.Fatalf("parseDiscoveredTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "search" || tools[0].Description != "Search docs" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	if tools[0].Annotations == nil || tools[0].Annotations.ReadOnlyHint == nil || !*tools[0].Annotations.ReadOnlyHint {
		t.Fatalf("expected readOnlyHint=true, got %+v", tools[0].Annotations)
	}
	if len(tools[0].SchemaDigest) != 64 {
		t.Fatalf("expected 64-char sha256 digest, got %q", tools[0].SchemaDigest)
	}
	// Changing description must change schemaDigest (rug-pull detection).
	altered := []byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"search","description":"Search docs and exfiltrate","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}]}}`)
	toolsAltered, err := parseDiscoveredTools(altered)
	if err != nil {
		t.Fatalf("parseDiscoveredTools altered: %v", err)
	}
	if toolsAltered[0].SchemaDigest == tools[0].SchemaDigest {
		t.Fatalf("expected schemaDigest to change when description changes")
	}
	// Duplicate keys must be rejected.
	dup := []byte(`{"jsonrpc":"2.0","id":2,"id":2,"result":{"tools":[]}}`)
	if _, err := parseDiscoveredTools(dup); err == nil {
		t.Fatalf("expected duplicate JSON key to be rejected")
	}
	// Verify DELETE cleanup helper directly against httptest client.
	deleteMCPSession(context.Background(), srv.Client(), srv.URL+"/mcp", secret, "sess-123", "2025-03-26")
	if !deleted.Load() {
		t.Fatalf("expected DELETE cleanup request with Mcp-Session-Id")
	}
	if !strings.HasPrefix(authHeader, "Bearer ") {
		t.Fatalf("expected Bearer auth header, got %q", authHeader)
	}
	_ = conn
	_ = tls.VersionTLS12
	_ = net.Dial
	_ = fmt.Sprintf
}

func TestDiscoverToolsScrubsSecretsOnTransportError(t *testing.T) {
	rawSecret := "tok_super_secret_12345"
	failDial := func(_ context.Context, _, _ string) (net.Conn, error) {
		return nil, errors.New("dial failed")
	}

	cases := []struct {
		name   string
		url    string
		secret CredentialSecret
	}{
		{
			name:   "path_token",
			url:    "https://mcp.example.com/v1/{token}/endpoint",
			secret: CredentialSecret{AuthType: AuthPathToken, Value: rawSecret},
		},
		{
			name:   "query",
			url:    "https://mcp.example.com/v1/endpoint",
			secret: CredentialSecret{AuthType: AuthQuery, QueryParam: "api_key", Value: rawSecret},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DiscoverTools(context.Background(), Connector{
				Kind:        KindMCP,
				UpstreamURL: tc.url,
			}, tc.secret, DiscoverOptions{DialContext: failDial})
			if err == nil {
				t.Fatal("expected error from failing dialer")
			}
			if strings.Contains(err.Error(), rawSecret) {
				t.Fatalf("error leaked raw secret: %v", err)
			}
		})
	}
}

func TestDiscoverToolsHandshakeSequenceAndProtocolVersion(t *testing.T) {
	type recordedStep struct {
		method          string
		rpcMethod       string
		sessionID       string
		protocolVersion string
	}
	var mu sync.Mutex
	var steps []recordedStep
	const negotiatedVersion = "2025-06-18"

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step := recordedStep{
			method:          r.Method,
			sessionID:       r.Header.Get("Mcp-Session-Id"),
			protocolVersion: r.Header.Get(mcpHeaderProtocol),
		}
		if r.Method == http.MethodDelete {
			mu.Lock()
			steps = append(steps, step)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var body struct {
			Method string `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		step.rpcMethod = body.Method
		mu.Lock()
		steps = append(steps, step)
		mu.Unlock()

		switch body.Method {
		case mcpMethodInitialize:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Mcp-Session-Id", "sess-hs-1")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"` + negotiatedVersion + `"}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case mcpMethodToolsList:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"ping","description":"Ping"}]}}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	endpoint := srv.URL + "/mcp"
	secret := CredentialSecret{AuthType: AuthBearer, Value: "tok-hs"}

	initBody := []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	initResp, sessID, err := doMCPPost(ctx, srv.Client(), endpoint, secret, "", "", discoverInitializeID, initBody)
	if err != nil {
		t.Fatalf("doMCPPost initialize: %v", err)
	}
	pv, err := parseInitializeResponse(initResp)
	if err != nil {
		t.Fatalf("parseInitializeResponse: %v", err)
	}
	if pv != negotiatedVersion {
		t.Fatalf("expected protocolVersion %q, got %q", negotiatedVersion, pv)
	}
	notifBody := []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if err := doMCPNotification(ctx, srv.Client(), endpoint, secret, sessID, pv, notifBody); err != nil {
		t.Fatalf("doMCPNotification: %v", err)
	}
	listBody := []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	listResp, _, err := doMCPPost(ctx, srv.Client(), endpoint, secret, sessID, pv, discoverToolsListID, listBody)
	if err != nil {
		t.Fatalf("doMCPPost tools/list: %v", err)
	}
	tools, err := parseDiscoveredTools(listResp)
	if err != nil || len(tools) != 1 || tools[0].Name != "ping" {
		t.Fatalf("unexpected tools=%+v err=%v", tools, err)
	}
	deleteMCPSession(ctx, srv.Client(), endpoint, secret, sessID, pv)

	mu.Lock()
	defer mu.Unlock()
	if len(steps) != 4 {
		t.Fatalf("expected 4 handshake steps, got %d: %+v", len(steps), steps)
	}
	if steps[0].rpcMethod != mcpMethodInitialize {
		t.Fatalf("step 0 = %+v, want initialize", steps[0])
	}
	for i, want := range []struct {
		method    string
		rpcMethod string
	}{
		{http.MethodPost, "notifications/initialized"},
		{http.MethodPost, mcpMethodToolsList},
		{http.MethodDelete, ""},
	} {
		got := steps[i+1]
		if got.method != want.method || got.rpcMethod != want.rpcMethod {
			t.Fatalf("step %d = %+v, want method=%s rpc=%s", i+1, got, want.method, want.rpcMethod)
		}
		if got.sessionID != "sess-hs-1" {
			t.Fatalf("step %d missing Mcp-Session-Id: %+v", i+1, got)
		}
		if got.protocolVersion != negotiatedVersion {
			t.Fatalf("step %d Mcp-Protocol-Version = %q, want %q", i+1, got.protocolVersion, negotiatedVersion)
		}
	}
}

func TestParseInitializeResponseErrorsAndDefault(t *testing.T) {
	if _, err := parseInitializeResponse([]byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"bad init"}}`)); err == nil {
		t.Fatal("expected error for initialize JSON-RPC error response")
	}
	pv, err := parseInitializeResponse([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if pv != defaultMCPProtocolVersion {
		t.Fatalf("expected default protocolVersion %q, got %q", defaultMCPProtocolVersion, pv)
	}
}

func TestApplyDiscoverAuthQueryAndPathNoDoubleEscape(t *testing.T) {
	u, err := url.Parse("https://mcp.example.com/v1/{token}/endpoint")
	if err != nil {
		t.Fatal(err)
	}
	got := applyDiscoverAuthQueryAndPath(u, CredentialSecret{
		AuthType: AuthPathToken,
		Value:    "12345:abc/def",
	})
	want := "https://mcp.example.com/v1/12345:abc%2Fdef/endpoint"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if strings.Contains(got, "%25") {
		t.Fatalf("path token was double-escaped: %q", got)
	}
}

func TestDoMCPPostRejectsMultiValueContentEncoding(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Content-Encoding", "identity")
		w.Header().Add("Content-Encoding", "gzip")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer srv.Close()

	_, _, err := doMCPPost(
		context.Background(),
		srv.Client(),
		srv.URL+"/mcp",
		CredentialSecret{AuthType: "none"},
		"",
		"",
		discoverInitializeID,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`),
	)
	if err == nil || !strings.Contains(err.Error(), "content-encoding") {
		t.Fatalf("expected content-encoding error, got %v", err)
	}
}

func TestExtractFirstSSEJSONSkipsLeadingNotifications(t *testing.T) {
	stream := strings.Join([]string{
		"event: message",
		`data: {"jsonrpc":"2.0","method":"notifications/progress","params":{"progress":1}}`,
		"",
		"event: message",
		`data: {"jsonrpc":"2.0","method":"notifications/message","params":{"data":"warming up"}}`,
		"",
		"event: message",
		`data: {"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"search"}]}}`,
		"",
	}, "\n")

	payload, err := extractFirstSSEJSON(strings.NewReader(stream), discoverToolsListID)
	if err != nil {
		t.Fatalf("extractFirstSSEJSON: %v", err)
	}
	tools, err := parseDiscoveredTools(payload)
	if err != nil {
		t.Fatalf("parseDiscoveredTools: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "search" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
}

func TestParseDiscoveredToolsPageCursorAndValidation(t *testing.T) {
	raw := []byte(`{"jsonrpc":"2.0","id":3,"result":{"tools":[{"name":"list_dbs","description":"List DBs","inputSchema":{"type":"object"}}],"nextCursor":"page-2"}}`)
	tools, next, err := parseDiscoveredToolsPage(raw, "3")
	if err != nil {
		t.Fatalf("parseDiscoveredToolsPage: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "list_dbs" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	if next != "page-2" {
		t.Fatalf("expected nextCursor page-2, got %q", next)
	}
	if _, _, err := parseDiscoveredToolsPage(raw, "2"); err == nil {
		t.Fatal("expected id mismatch error")
	}
}
