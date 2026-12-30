package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	toolCallConnector             = "call_connector"
	maxCallConnectorResponseBytes = 32 << 10 // 32 KiB
	callConnectorCapTTL           = 30 * time.Second
	callConnectorTimeout          = 30 * time.Second
	callConnectorRevokeTimeout    = 5 * time.Second
	platformMCPAuthTypeNone       = "none"
)

type platformMCPConnectorSummary struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"displayName"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"`
	ProxyURL    string `json:"proxyUrl"`
	Enabled     bool   `json:"enabled"`
}

type platformMCPConnectorDetail struct {
	Slug                  string                `json:"slug"`
	DisplayName           string                `json:"displayName"`
	Description           string                `json:"description,omitempty"`
	Kind                  string                `json:"kind"`
	ProxyURL              string                `json:"proxyUrl"`
	AuthType              string                `json:"authType"`
	EffectiveRules        []connectors.Rule     `json:"effectiveRules"`
	EffectiveAllowedTools []connectors.ToolRule `json:"effectiveAllowedTools"`
	RateLimitRPS          int                   `json:"rateLimitRps"`
	UsageHint             string                `json:"usageHint"`
}

type resolvedBoundConnector struct {
	connector connectors.Connector
	bindings  []connectors.Binding
	kind      string
}

// resolveBoundConnectors returns enabled connectors bound across task, sandbox, thread, and agent
// targets using union semantics for discovery and effective rule display.
func (h *PlatformMCPHandler) resolveBoundConnectors(ctx context.Context, capRow *store.PlatformMCPCapability) ([]resolvedBoundConnector, error) {
	if h.connectors == nil || capRow == nil {
		return nil, nil
	}
	targets := []struct {
		targetType string
		targetID   string
	}{
		{connectors.TargetTask, strings.TrimSpace(capRow.TaskID)},
		{connectors.TargetSandbox, strings.TrimSpace(capRow.SandboxName)},
		{connectors.TargetThread, strings.TrimSpace(capRow.ThreadID)},
		{connectors.TargetAgent, strings.TrimSpace(capRow.AgentID)},
	}
	byConnectorID := make(map[string][]connectors.Binding)
	for _, t := range targets {
		if t.targetID == "" {
			continue
		}
		bindings, err := h.connectors.ListBindings(ctx, capRow.Namespace, t.targetType, t.targetID)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			if b.Enabled && b.ConnectorID != "" {
				byConnectorID[b.ConnectorID] = append(byConnectorID[b.ConnectorID], b)
			}
		}
	}
	if len(byConnectorID) == 0 {
		return nil, nil
	}
	conns, err := h.connectors.ListConnectors(ctx, capRow.Namespace)
	if err != nil {
		return nil, err
	}
	out := make([]resolvedBoundConnector, 0, len(byConnectorID))
	for _, c := range conns {
		if !c.Enabled {
			continue
		}
		binds, ok := byConnectorID[c.ID]
		if !ok {
			continue
		}
		kind := c.Kind
		if kind == "" {
			kind = connectors.KindHTTP
		}
		out = append(out, resolvedBoundConnector{
			connector: c,
			bindings:  binds,
			kind:      kind,
		})
	}
	slices.SortFunc(out, func(a, b resolvedBoundConnector) int {
		return strings.Compare(a.connector.Slug, b.connector.Slug)
	})
	return out, nil
}

func (h *PlatformMCPHandler) connectorProxyURL(kind, slug string) string {
	switch kind {
	case connectors.KindMCP:
		return h.brokerBaseURL + "/mcp/" + slug
	case connectors.KindGit:
		return h.brokerBaseURL + "/git/" + slug
	default:
		return h.brokerBaseURL + "/c/" + slug
	}
}

func (h *PlatformMCPHandler) buildConnectorDetail(rc resolvedBoundConnector, caps PlatformMCPCapabilities) platformMCPConnectorDetail {
	authType := platformMCPAuthTypeNone
	if strings.TrimSpace(rc.connector.CredentialID) != "" {
		authType = "managed"
	}
	proxyURL := h.connectorProxyURL(rc.kind, rc.connector.Slug)
	effectiveRules := []connectors.Rule{}
	effectiveTools := []connectors.ToolRule{}
	var usageHint string
	switch rc.kind {
	case connectors.KindMCP:
		effectiveTools = narrowToolRules(rc.connector.AllowedTools, rc.bindings)
		if caps.HasSearchTools && caps.HasCallTool {
			usageHint = "Discover tools with search_tools and invoke them with call_tool."
		} else {
			usageHint = fmt.Sprintf("Send MCP JSON-RPC requests to %s with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.", proxyURL)
		}
	case connectors.KindGit:
		effectiveRules = narrowHTTPRules(rc.connector.Rules, rc.bindings)
		usageHint = fmt.Sprintf("Use Git smart-HTTP against %s/<owner>/<repo>.git with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.", proxyURL)
	default:
		effectiveRules = narrowHTTPRules(rc.connector.Rules, rc.bindings)
		if caps.HasCallConnector {
			usageHint = "Call this connector with call_connector (slug, method, path, query, body)."
		} else {
			usageHint = fmt.Sprintf("Send HTTP requests to %s with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.", proxyURL)
		}
	}
	return platformMCPConnectorDetail{
		Slug:                  rc.connector.Slug,
		DisplayName:           rc.connector.DisplayName,
		Description:           rc.connector.Description,
		Kind:                  rc.kind,
		ProxyURL:              proxyURL,
		AuthType:              authType,
		EffectiveRules:        effectiveRules,
		EffectiveAllowedTools: effectiveTools,
		RateLimitRPS:          rc.connector.RateLimitRPS,
		UsageHint:             usageHint,
	}
}

func execListConnectors(r *mcpToolRequest) mcpToolResult {
	kindFilter, err := parseListConnectorsArgs(r.args)
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	entries, err := r.env.boundConnectors()
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionError, "connector_lookup_failed", jsonRPCErrorInvalidRequest, "failed to load connectors")
	}
	items := make([]platformMCPConnectorSummary, 0, len(entries))
	for _, entry := range entries {
		if kindFilter != "" && entry.kind != kindFilter {
			continue
		}
		items = append(items, platformMCPConnectorSummary{
			Slug:        entry.connector.Slug,
			DisplayName: entry.connector.DisplayName,
			Description: entry.connector.Description,
			Kind:        entry.kind,
			ProxyURL:    r.handler.connectorProxyURL(entry.kind, entry.connector.Slug),
			Enabled:     entry.connector.Enabled,
		})
	}
	return mcpAllowResult("", "", map[string]any{"connectors": items})
}

func execDescribeConnector(r *mcpToolRequest) mcpToolResult {
	slug, err := parseDescribeConnectorArgs(r.args)
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	entries, err := r.env.boundConnectors()
	if err != nil {
		return mcpRPCErrorResult(slug, store.PlatformMCPDecisionError, "connector_lookup_failed", jsonRPCErrorInvalidRequest, "failed to load connectors")
	}
	var matched *resolvedBoundConnector
	for i := range entries {
		if entries[i].connector.Slug == slug {
			matched = &entries[i]
			break
		}
	}
	if matched == nil {
		return mcpRPCErrorResult(slug, store.PlatformMCPDecisionDeny, "connector_not_bound", jsonRPCErrorNotFoundOrNotBound, "connector not found or not bound")
	}
	caps := r.handler.activeCapabilities(r.capRow, r.env)
	detail := r.handler.buildConnectorDetail(*matched, caps)
	return mcpAllowResult(matched.connector.Slug, "", detail)
}

func parseListConnectorsArgs(args map[string]any) (string, error) {
	if err := checkAllowedKeys(args, "kind"); err != nil {
		return "", err
	}
	rawKind, ok := args["kind"]
	if !ok || rawKind == nil {
		return "", nil
	}
	kind, ok := rawKind.(string)
	if !ok {
		return "", fmt.Errorf("kind must be a string")
	}
	switch kind {
	case connectors.KindHTTP, connectors.KindMCP, connectors.KindGit:
		return kind, nil
	default:
		return "", fmt.Errorf("kind must be \"http\", \"mcp\", or \"git\"")
	}
}

func parseDescribeConnectorArgs(args map[string]any) (string, error) {
	if err := checkAllowedKeys(args, "slug"); err != nil {
		return "", err
	}
	rawSlug, ok := args["slug"]
	if !ok {
		return "", fmt.Errorf("slug is required")
	}
	slug, ok := rawSlug.(string)
	if !ok || strings.TrimSpace(slug) == "" {
		return "", fmt.Errorf("slug must be a non-empty string")
	}
	slug = strings.TrimSpace(slug)
	if err := connectors.ValidateSlug(slug); err != nil {
		return "", fmt.Errorf("invalid slug")
	}
	return slug, nil
}

// narrowHTTPRules returns the narrowed rule view combining connector rules and the union
// of binding allow rules (default-deny; explicit deny overrides allow).
func narrowHTTPRules(connRules []connectors.Rule, bindings []connectors.Binding) []connectors.Rule {
	out := make([]connectors.Rule, 0, len(connRules))
	for _, cr := range connRules {
		if cr.Effect == connectors.EffectDeny {
			out = append(out, cr)
			continue
		}
		if cr.Effect != connectors.EffectAllow {
			continue
		}
		for _, b := range bindings {
			for _, br := range b.Rules {
				if br.Effect == connectors.EffectAllow {
					if methods := intersectMethods(cr.Methods, br.Methods); len(methods) > 0 {
						path := narrowerPattern(cr.PathPattern, br.PathPattern)
						if path != "" {
							out = append(out, connectors.Rule{
								Methods:     methods,
								PathPattern: path,
								Effect:      connectors.EffectAllow,
							})
						}
					}
				}
			}
		}
	}
	for _, b := range bindings {
		for _, br := range b.Rules {
			if br.Effect == connectors.EffectDeny {
				out = append(out, br)
			}
		}
	}
	return out
}

func intersectMethods(a, b []string) []string {
	aWild := containsMethod(a, "*")
	bWild := containsMethod(b, "*")
	if aWild && bWild {
		return []string{"*"}
	}
	if aWild {
		return slices.Clone(b)
	}
	if bWild {
		return slices.Clone(a)
	}
	var out []string
	for _, m := range a {
		if containsMethod(b, m) && !containsMethod(out, m) {
			out = append(out, strings.ToUpper(m))
		}
	}
	return out
}

func containsMethod(list []string, target string) bool {
	upper := strings.ToUpper(target)
	for _, m := range list {
		if strings.ToUpper(m) == upper {
			return true
		}
	}
	return false
}

func narrowerPattern(a, b string) string {
	if a == b {
		return a
	}
	if connectors.MatchPathPattern(a, b) {
		return b
	}
	if connectors.MatchPathPattern(b, a) {
		return a
	}
	return ""
}

// narrowToolRules returns the narrowed MCP tool allow/deny rules across the connector and bindings.
func narrowToolRules(connRules []connectors.ToolRule, bindings []connectors.Binding) []connectors.ToolRule {
	out := make([]connectors.ToolRule, 0, len(connRules))
	for _, cr := range connRules {
		if cr.Effect == connectors.EffectDeny {
			out = append(out, cr)
			continue
		}
		if cr.Effect != connectors.EffectAllow {
			continue
		}
		for _, b := range bindings {
			for _, br := range b.AllowedTools {
				if br.Effect != connectors.EffectAllow {
					continue
				}
				if pat := narrowerToolPattern(cr.Name, br.Name); pat != "" {
					out = append(out, connectors.ToolRule{
						Name:   pat,
						Effect: connectors.EffectAllow,
					})
				}
			}
		}
	}
	for _, b := range bindings {
		for _, br := range b.AllowedTools {
			if br.Effect == connectors.EffectDeny {
				out = append(out, br)
			}
		}
	}
	return out
}

func narrowerToolPattern(a, b string) string {
	if a == b {
		return a
	}
	if a == "*" {
		return b
	}
	if b == "*" {
		return a
	}
	if strings.HasSuffix(a, "*") && strings.HasPrefix(b, strings.TrimSuffix(a, "*")) {
		return b
	}
	if strings.HasSuffix(b, "*") && strings.HasPrefix(a, strings.TrimSuffix(b, "*")) {
		return a
	}
	return ""
}

type callConnectorArgs struct {
	slug   string
	method string
	path   string
	query  map[string]string
	body   []byte
}

func parseCallConnectorArgs(args map[string]any) (callConnectorArgs, error) {
	if err := checkAllowedKeys(args, "slug", "method", "path", "query", "body"); err != nil {
		return callConnectorArgs{}, err
	}
	rawSlug, ok := args["slug"].(string)
	if !ok || strings.TrimSpace(rawSlug) == "" {
		return callConnectorArgs{}, errors.New("slug must be a non-empty string")
	}
	slug := strings.TrimSpace(rawSlug)
	if err := connectors.ValidateSlug(slug); err != nil {
		return callConnectorArgs{}, err
	}

	rawMethod, ok := args["method"].(string)
	if !ok || strings.TrimSpace(rawMethod) == "" {
		return callConnectorArgs{}, errors.New("method must be a non-empty string")
	}
	method := strings.ToUpper(strings.TrimSpace(rawMethod))
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return callConnectorArgs{}, fmt.Errorf("unsupported method %q", method)
	}

	rawPath, ok := args["path"].(string)
	if !ok || strings.TrimSpace(rawPath) == "" {
		return callConnectorArgs{}, errors.New("path must be a non-empty string")
	}
	cleanPath, err := sanitizeCallConnectorPath(rawPath)
	if err != nil {
		return callConnectorArgs{}, err
	}

	var query map[string]string
	if rawQuery, exists := args["query"]; exists && rawQuery != nil {
		qObj, ok := rawQuery.(map[string]any)
		if !ok {
			return callConnectorArgs{}, errors.New("query must be an object of string values")
		}
		query = make(map[string]string, len(qObj))
		for k, v := range qObj {
			s, ok := v.(string)
			if !ok {
				return callConnectorArgs{}, fmt.Errorf("query parameter %q must be a string", k)
			}
			query[k] = s
		}
	}

	var body []byte
	if rawBody, exists := args["body"]; exists && rawBody != nil {
		encoded, err := json.Marshal(rawBody)
		if err != nil {
			return callConnectorArgs{}, fmt.Errorf("encode body: %w", err)
		}
		body = encoded
	}

	return callConnectorArgs{
		slug:   slug,
		method: method,
		path:   cleanPath,
		query:  query,
		body:   body,
	}, nil
}

func sanitizeCallConnectorPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "?#\r\n\\") || strings.Contains(trimmed, "://") {
		return "", errors.New("invalid connector path")
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", errors.New("path traversal is not allowed")
		}
	}
	cleaned := path.Clean(trimmed)
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	return cleaned, nil
}

func isBinaryContentType(contentType string) bool {
	if contentType == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	mediaType = strings.ToLower(mediaType)
	switch {
	case strings.HasPrefix(mediaType, "image/"),
		strings.HasPrefix(mediaType, "audio/"),
		strings.HasPrefix(mediaType, "video/"),
		mediaType == "application/octet-stream",
		mediaType == "application/pdf",
		mediaType == "application/zip":
		return true
	default:
		return false
	}
}

func execCallConnector(r *mcpToolRequest) mcpToolResult {
	parsed, err := parseCallConnectorArgs(r.args)
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	entries, err := r.env.boundConnectors()
	if err != nil {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionError, "connector_lookup_failed", jsonRPCErrorInvalidRequest, "failed to load connectors")
	}
	var matched *resolvedBoundConnector
	for i := range entries {
		if entries[i].connector.Slug == parsed.slug {
			matched = &entries[i]
			break
		}
	}
	if matched == nil {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionDeny, "connector_not_bound", jsonRPCErrorNotFoundOrNotBound, "connector not found or not bound")
	}
	if matched.kind != connectors.KindHTTP {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionDeny, "connector_not_http", jsonRPCErrorInvalidParams, "call_connector supports only http connectors")
	}

	rawToken, issued, err := r.handler.connectorCaller.IssueCapability(r.ctx, connectors.IssueCapabilityInput{
		Namespace:    r.capRow.Namespace,
		SandboxName:  r.capRow.SandboxName,
		CreationID:   r.capRow.CreationID,
		TaskID:       r.capRow.TaskID,
		ExecutionID:  r.capRow.ExecutionID,
		AgentID:      r.capRow.AgentID,
		ThreadID:     r.capRow.ThreadID,
		ConnectorIDs: []string{matched.connector.ID},
		ExpiresAt:    time.Now().UTC().Add(callConnectorCapTTL),
	})
	if err != nil {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionError, "capability_issue_failed", jsonRPCErrorInvalidRequest, "failed to issue connector capability")
	}
	defer func() {
		revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), callConnectorRevokeTimeout)
		defer cancel()
		_ = r.handler.connectorCaller.RevokeCapability(revokeCtx, issued.TokenHash)
	}()
	if err := r.handler.connectorCaller.ActivateCapability(r.ctx, issued.TokenHash, r.capRow.SandboxUID); err != nil {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionError, "capability_activate_failed", jsonRPCErrorInvalidRequest, "failed to activate connector capability")
	}
	return r.handler.executeCallConnectorHTTP(r.ctx, parsed, rawToken)
}

func (h *PlatformMCPHandler) executeCallConnectorHTTP(
	ctx context.Context,
	parsed callConnectorArgs,
	rawToken string,
) mcpToolResult {
	targetURL := h.connectorProxyURL(connectors.KindHTTP, parsed.slug) + parsed.path
	if len(parsed.query) > 0 {
		q := url.Values{}
		for k, v := range parsed.query {
			q.Set(k, v)
		}
		targetURL += "?" + q.Encode()
	}
	var bodyReader io.Reader
	if len(parsed.body) > 0 {
		bodyReader = bytes.NewReader(parsed.body)
	}
	reqCtx, cancel := context.WithTimeout(outerRequestContext(ctx), callConnectorTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, parsed.method, targetURL, bodyReader)
	if err != nil {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionError, "request_build_failed", jsonRPCErrorInvalidParams, "failed to build request")
	}
	httpReq.Header.Set("X-Buddy-Connector-Token", rawToken)
	if len(parsed.body) > 0 {
		httpReq.Header.Set("Content-Type", "application/json")
	}

	resp, err := h.httpClient.Do(httpReq)
	if err != nil {
		return mcpToolErrResult(parsed.slug, "upstream_request_failed", "connector request failed")
	}
	defer func() { _ = resp.Body.Close() }()

	contentType := resp.Header.Get("Content-Type")
	if isBinaryContentType(contentType) {
		n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return mcpAllowResult(parsed.slug, "", map[string]any{
			"status":      resp.StatusCode,
			"contentType": contentType,
			"binary":      true,
			"sizeBytes":   n,
		})
	}

	limited, err := io.ReadAll(io.LimitReader(resp.Body, maxCallConnectorResponseBytes+1))
	if err != nil {
		return mcpToolErrResult(parsed.slug, "response_read_failed", "failed to read connector response")
	}
	truncated := len(limited) > maxCallConnectorResponseBytes
	body := string(limited)
	if truncated {
		body = truncateUTF8Bytes(body, maxCallConnectorResponseBytes)
	}
	result := map[string]any{
		"status":      resp.StatusCode,
		"contentType": contentType,
		"body":        agents.FenceExternalContent(body),
		"truncated":   truncated,
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if loc := resp.Header.Get("Location"); loc != "" {
			result["location"] = loc
		}
	}
	return mcpAllowResult(parsed.slug, "", result)
}
