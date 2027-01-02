package connectors

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
)

const (
	callMCPTimeout    = 30 * time.Second
	callMCPToolCallID = "2"
)

// CallMCPTool executes a single MCP tools/call against conn using the pinned-IP HTTPS
// transport and auth helpers shared with DiscoverTools.
func CallMCPTool(ctx context.Context, conn Connector, secret CredentialSecret, toolName string, argsJSON json.RawMessage, opts DiscoverOptions) (json.RawMessage, error) {
	if conn.Kind != KindMCP {
		return nil, fmt.Errorf("%w: tool call requires kind=mcp", ErrInvalidInput)
	}
	u, err := url.Parse(strings.TrimSpace(conn.UpstreamURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: upstream URL must be a valid https:// URL", ErrInvalidInput)
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("%w: upstream port must be 443", ErrInvalidInput)
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = callMCPTimeout
	}
	dialFn := opts.DialContext
	if dialFn == nil {
		dialFn = func(dialCtx context.Context, _ string, addr string) (net.Conn, error) {
			host, port, splitErr := net.SplitHostPort(addr)
			if splitErr != nil {
				return nil, fmt.Errorf("invalid upstream address: %w", splitErr)
			}
			if port == "" {
				port = "443"
			}
			if port != "443" {
				return nil, fmt.Errorf("%w: upstream port must be 443", ErrInvalidInput)
			}
			return egressgateway.DialPinnedIP(dialCtx, host, port, opts.Resolver)
		}
	}
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:           dialFn,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			DisableCompression:    true,
			ForceAttemptHTTP2:     false,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	endpointURL := applyDiscoverAuthQueryAndPath(u, secret)
	if endpointURL == "" {
		return nil, fmt.Errorf("%w: failed to construct upstream endpoint URL", ErrInvalidInput)
	}

	initBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      discoverInitializeID,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": defaultMCPProtocolVersion,
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "buddy-approval-replay", "version": "1.0"},
		},
	})
	initResp, sessionID, err := doMCPPost(ctx, client, endpointURL, secret, "", "", discoverInitializeID, initBody)
	if err != nil {
		return nil, fmt.Errorf("mcp initialize: %w", err)
	}
	protocolVersion, err := parseInitializeResponse(initResp)
	if err != nil {
		protocolVersion = defaultMCPProtocolVersion
	}
	if sessionID != "" {
		defer deleteMCPSession(ctx, client, endpointURL, secret, sessionID, protocolVersion)
	}

	notifBody, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	_ = doMCPNotification(ctx, client, endpointURL, secret, sessionID, protocolVersion, notifBody)

	var args any = map[string]any{}
	if len(argsJSON) > 0 {
		_ = json.Unmarshal(argsJSON, &args)
	}
	callBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      callMCPToolCallID,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": args,
		},
	})
	if err != nil {
		return nil, err
	}
	rawResp, _, err := doMCPPost(ctx, client, endpointURL, secret, sessionID, protocolVersion, callMCPToolCallID, callBody)
	if err != nil {
		return nil, fmt.Errorf("mcp tools/call: %w", err)
	}
	return json.RawMessage(rawResp), nil
}
