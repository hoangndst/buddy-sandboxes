package connectors

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
)

const (
	discoverTimeout      = 15 * time.Second
	discoverCleanup      = 5 * time.Second
	acceptEncodingHeader = "Accept-Encoding"
	acceptEncodingValue  = "identity"
	discoverToolsListID  = "2"
)

// DiscoveredToolAnnotations carries untrusted tool metadata reported by an upstream MCP server.
// These hints must be rendered strictly as UI labels and never used to bypass allow/deny policy.
type DiscoveredToolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

// DiscoveredTool represents a single tool returned by an MCP server's tools/list response.
type DiscoveredTool struct {
	Name         string                     `json:"name"`
	Description  string                     `json:"description,omitempty"`
	InputSchema  map[string]any             `json:"inputSchema,omitempty"`
	Annotations  *DiscoveredToolAnnotations `json:"annotations,omitempty"`
	SchemaDigest string                     `json:"schemaDigest"`
}

// DiscoverOptions configures outbound MCP tool discovery requests.
type DiscoverOptions struct {
	Resolver    *net.Resolver
	Timeout     time.Duration
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

// DiscoverTools connects to an upstream MCP connector using its decrypted credential,
// runs initialize + tools/list with strict JSON validation, cleans up the ephemeral session
// via DELETE, and returns discovered tools with SHA-256 schemaDigest values.
// Discovery never modifies connector allowed_tools.
func DiscoverTools(ctx context.Context, conn Connector, secret CredentialSecret, opts DiscoverOptions) ([]DiscoveredTool, error) {
	if conn.Kind != KindMCP {
		return nil, fmt.Errorf("%w: tool discovery requires kind=mcp", ErrInvalidInput)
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
		timeout = discoverTimeout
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
			ResponseHeaderTimeout: 10 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	endpointURL := applyDiscoverAuthQueryAndPath(u, secret)
	if endpointURL == "" {
		return nil, fmt.Errorf("%w: failed to construct upstream endpoint URL", ErrInvalidInput)
	}

	// 1. Send initialize request to establish ephemeral MCP session.
	initBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{},
			"clientInfo": map[string]any{
				"name":    "buddy-sandboxes-discovery",
				"version": "1.0.0",
			},
		},
	})
	if err != nil {
		return nil, err
	}
	initResp, initSessionID, err := doMCPPost(ctx, client, endpointURL, secret, "", initBody)
	if err != nil {
		return nil, fmt.Errorf("mcp initialize: %w", err)
	}
	if _, err := decodeStrictJSONValue(initResp); err != nil {
		return nil, fmt.Errorf("mcp initialize response: %w", err)
	}

	// Always clean up ephemeral upstream session on return.
	if initSessionID != "" {
		defer deleteMCPSession(ctx, client, endpointURL, secret, initSessionID)
	}

	// 2. Send tools/list request.
	listBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  mcpMethodToolsList,
		"params":  map[string]any{},
	})
	if err != nil {
		return nil, err
	}
	listResp, listSessionID, err := doMCPPost(ctx, client, endpointURL, secret, initSessionID, listBody)
	if err != nil {
		return nil, fmt.Errorf("mcp tools/list: %w", err)
	}
	if initSessionID == "" && listSessionID != "" {
		defer deleteMCPSession(ctx, client, endpointURL, secret, listSessionID)
	}

	return parseDiscoveredTools(listResp)
}

func applyDiscoverAuthQueryAndPath(u *url.URL, secret CredentialSecret) string {
	cloned := *u
	switch secret.AuthType {
	case AuthQuery:
		if secret.QueryParam != "" && secret.Value != "" {
			q := cloned.Query()
			q.Set(secret.QueryParam, secret.Value)
			cloned.RawQuery = q.Encode()
		}
	case AuthPathToken:
		if secret.Value != "" && strings.Contains(cloned.Path, PathTokenPlaceholder) {
			cloned.Path = strings.ReplaceAll(cloned.Path, PathTokenPlaceholder, url.PathEscape(secret.Value))
		}
	}
	return cloned.String()
}

func doMCPPost(ctx context.Context, client *http.Client, endpointURL string, secret CredentialSecret, sessionID string, body []byte) ([]byte, string, error) {
	secretsToScrub := []string{secret.Value}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(body))
	if err != nil {
		return nil, "", errors.New(scrubError(err, secretsToScrub))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set(acceptEncodingHeader, acceptEncodingValue)
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	injectAuthHeader(req, secret)

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", errors.New(scrubError(err, secretsToScrub))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("upstream returned status %d", resp.StatusCode)
	}
	if ce := strings.TrimSpace(strings.ToLower(resp.Header.Get("Content-Encoding"))); ce != "" && ce != acceptEncodingValue {
		return nil, "", fmt.Errorf("unexpected content-encoding %q", ce)
	}

	returnedSessionID := strings.TrimSpace(resp.Header.Get("Mcp-Session-Id"))
	ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "text/event-stream") {
		payload, err := extractFirstSSEJSON(resp.Body)
		if err != nil {
			return nil, returnedSessionID, err
		}
		return payload, returnedSessionID, nil
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxMCPJSONResponseBytes+1))
	if err != nil {
		return nil, returnedSessionID, err
	}
	if len(data) > MaxMCPJSONResponseBytes {
		return nil, returnedSessionID, fmt.Errorf("response exceeds %d bytes", MaxMCPJSONResponseBytes)
	}
	return data, returnedSessionID, nil
}

func extractFirstSSEJSON(r io.Reader) ([]byte, error) {
	scanner := bufio.NewScanner(io.LimitReader(r, MaxMCPSSEEventBytes))
	scanner.Buffer(make([]byte, 0, 64*1024), MaxMCPSSEEventBytes)
	var dataLines []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(dataLines) > 0 {
				return []byte(strings.Join(dataLines, "\n")), nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if len(dataLines) > 0 {
		return []byte(strings.Join(dataLines, "\n")), nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("no JSON payload found in SSE stream")
}

func deleteMCPSession(parentCtx context.Context, client *http.Client, endpointURL string, secret CredentialSecret, sessionID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parentCtx), discoverCleanup)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpointURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("Mcp-Session-Id", sessionID)
	req.Header.Set(acceptEncodingHeader, acceptEncodingValue)
	injectAuthHeader(req, secret)
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

func parseDiscoveredTools(raw []byte) ([]DiscoveredTool, error) {
	val, err := decodeStrictJSONValue(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid tools/list JSON: %w", err)
	}
	top, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: tools/list response must be a JSON object", errInvalidJSONRPC)
	}
	idVal, hasID := top["id"]
	if !hasID {
		return nil, fmt.Errorf("%w: tools/list response missing id", errInvalidJSONRPC)
	}
	encodedID, err := json.Marshal(idVal)
	if err != nil || string(encodedID) != discoverToolsListID {
		return nil, fmt.Errorf("%w: tools/list response id mismatch", errInvalidJSONRPC)
	}
	if errObj, hasErr := top["error"]; hasErr && errObj != nil {
		return nil, fmt.Errorf("mcp tools/list returned error: %v", errObj)
	}
	resultObj, ok := top["result"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: tools/list missing result object", errInvalidJSONRPC)
	}
	toolsArr, ok := resultObj["tools"].([]any)
	if !ok {
		return nil, fmt.Errorf("%w: tools/list result.tools must be an array", errInvalidJSONRPC)
	}

	out := make([]DiscoveredTool, 0, len(toolsArr))
	for _, item := range toolsArr {
		toolObj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := toolObj["name"].(string)
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		desc, _ := toolObj["description"].(string)
		var inputSchema map[string]any
		if schema, ok := toolObj["inputSchema"].(map[string]any); ok {
			inputSchema = schema
		}
		var ann *DiscoveredToolAnnotations
		if annObj, ok := toolObj["annotations"].(map[string]any); ok {
			parsed := &DiscoveredToolAnnotations{}
			if v, ok := annObj["readOnlyHint"].(bool); ok {
				parsed.ReadOnlyHint = &v
			}
			if v, ok := annObj["destructiveHint"].(bool); ok {
				parsed.DestructiveHint = &v
			}
			if v, ok := annObj["idempotentHint"].(bool); ok {
				parsed.IdempotentHint = &v
			}
			if v, ok := annObj["openWorldHint"].(bool); ok {
				parsed.OpenWorldHint = &v
			}
			ann = parsed
		}
		digest := computeToolSchemaDigest(name, desc, inputSchema)
		out = append(out, DiscoveredTool{
			Name:         name,
			Description:  desc,
			InputSchema:  inputSchema,
			Annotations:  ann,
			SchemaDigest: digest,
		})
	}
	return out, nil
}

// computeToolSchemaDigest returns the lowercase hex SHA-256 of the canonical JSON
// encoding of a tool's name, full description, and inputSchema.
func computeToolSchemaDigest(name, description string, inputSchema map[string]any) string {
	payload := struct {
		Description string         `json:"description"`
		InputSchema map[string]any `json:"inputSchema"`
		Name        string         `json:"name"`
	}{
		Description: description,
		InputSchema: inputSchema,
		Name:        name,
	}
	canonical, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}
