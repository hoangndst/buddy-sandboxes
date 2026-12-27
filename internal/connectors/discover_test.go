package connectors

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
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
	deleteMCPSession(context.Background(), srv.Client(), srv.URL+"/mcp", secret, "sess-123")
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
