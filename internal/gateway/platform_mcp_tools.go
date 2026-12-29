package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	toolSearchTools = "search_tools"
	toolCallTool    = "call_tool"

	callToolCapTTL           = 90 * time.Second
	callToolTimeout          = 60 * time.Second
	callToolCleanupTimeout   = 5 * time.Second
	searchToolsMissBudget    = 15 * time.Second
	searchToolsDefaultLimit  = 5
	searchToolsBrowseLimit   = 15
	searchToolsMaxLimit      = 15
	searchToolsMaxRespBytes  = 28 << 10 // 28 KiB
	searchToolsBrowseDescMax = 160
	searchToolsSchemaDescMax = 600
	callToolMaxEnvelopeBytes = 1 << 20  // 1 MiB
	callToolMaxTextBytes     = 32 << 10 // 32 KiB
	mcpProtocolVersionHeader = "Mcp-Protocol-Version"
	mcpSessionIDHeader       = "Mcp-Session-Id"
)

// PlatformMCPToolCache reads persisted unfiltered MCP tool definitions.
type PlatformMCPToolCache interface {
	ListDiscoveredToolsForConnectors(ctx context.Context, namespace string, connectorIDs []string) ([]connectors.StoredDiscoveredTool, error)
}

// PlatformMCPToolDiscoverer fetches and persists unfiltered MCP tools for a single connector.
type PlatformMCPToolDiscoverer func(ctx context.Context, namespace, connectorID string) ([]connectors.DiscoveredTool, error)

type effectiveMCPBinding struct {
	connector connectors.Connector
	binding   connectors.Binding
}

// resolveEffectiveMCPBindings returns enabled MCP connectors bound to capRow, selecting the
// single most-specific enabled binding per connector (task > sandbox > thread > agent)
// to match connectors.Store.ResolveConnectorAndBinding policy evaluation.
func (h *PlatformMCPHandler) resolveEffectiveMCPBindings(
	ctx context.Context,
	capRow *store.PlatformMCPCapability,
	slugFilter string,
) ([]effectiveMCPBinding, error) {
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
	bestBinding := make(map[string]connectors.Binding)
	for _, t := range targets {
		if t.targetID == "" {
			continue
		}
		bindings, err := h.connectors.ListBindings(ctx, capRow.Namespace, t.targetType, t.targetID)
		if err != nil {
			return nil, err
		}
		for _, b := range bindings {
			if !b.Enabled || b.ConnectorID == "" {
				continue
			}
			// Keep the first (highest-priority) enabled binding seen for each connector.
			if _, exists := bestBinding[b.ConnectorID]; !exists {
				bestBinding[b.ConnectorID] = b
			}
		}
	}
	if len(bestBinding) == 0 {
		return nil, nil
	}
	conns, err := h.connectors.ListConnectors(ctx, capRow.Namespace)
	if err != nil {
		return nil, err
	}
	wantSlug := strings.ToLower(strings.TrimSpace(slugFilter))
	out := make([]effectiveMCPBinding, 0, len(bestBinding))
	for _, c := range conns {
		if !c.Enabled || c.Kind != connectors.KindMCP {
			continue
		}
		if wantSlug != "" && strings.ToLower(c.Slug) != wantSlug {
			continue
		}
		b, ok := bestBinding[c.ID]
		if !ok {
			continue
		}
		out = append(out, effectiveMCPBinding{connector: c, binding: b})
	}
	return out, nil
}

func (h *PlatformMCPHandler) hasBoundMCPConnector(ctx context.Context, capRow *store.PlatformMCPCapability) bool {
	entries, err := h.resolveEffectiveMCPBindings(ctx, capRow, "")
	if err != nil {
		return false
	}
	return len(entries) > 0
}

type searchToolsArgs struct {
	query         string
	slug          string
	limit         int
	includeSchema bool
}

func parseSearchToolsArgs(args map[string]any) (searchToolsArgs, error) {
	if err := checkAllowedKeys(args, "query", "slug", "limit", "includeSchema"); err != nil {
		return searchToolsArgs{}, err
	}
	var out searchToolsArgs
	if rawQuery, exists := args["query"]; exists && rawQuery != nil {
		q, ok := rawQuery.(string)
		if !ok {
			return searchToolsArgs{}, errors.New("query must be a string")
		}
		out.query = strings.TrimSpace(q)
	}
	if rawSlug, exists := args["slug"]; exists && rawSlug != nil {
		s, ok := rawSlug.(string)
		if !ok {
			return searchToolsArgs{}, errors.New("slug must be a string")
		}
		s = strings.TrimSpace(s)
		if s != "" {
			if err := connectors.ValidateSlug(s); err != nil {
				return searchToolsArgs{}, err
			}
		}
		out.slug = s
	}
	if out.query != "" {
		out.limit = searchToolsDefaultLimit
		out.includeSchema = true
	} else {
		out.limit = searchToolsBrowseLimit
		out.includeSchema = false
	}
	if lim, err := parseOptionalIntArg(args, "limit"); err != nil {
		return searchToolsArgs{}, err
	} else if lim != nil {
		if *lim < 1 || *lim > searchToolsMaxLimit {
			return searchToolsArgs{}, fmt.Errorf("limit must be between 1 and %d", searchToolsMaxLimit)
		}
		out.limit = *lim
	}
	if rawInc, exists := args["includeSchema"]; exists && rawInc != nil {
		inc, ok := rawInc.(bool)
		if !ok {
			return searchToolsArgs{}, errors.New("includeSchema must be a boolean")
		}
		out.includeSchema = inc
	}
	return out, nil
}

type searchToolResultItem struct {
	Slug        string                                `json:"slug"`
	Name        string                                `json:"name"`
	Description string                                `json:"description,omitempty"`
	Annotations *connectors.DiscoveredToolAnnotations `json:"annotations,omitempty"`
	InputSchema map[string]any                        `json:"inputSchema,omitempty"`
}

func (h *PlatformMCPHandler) callSearchTools(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	reqID json.RawMessage,
	args map[string]any,
	writeAudit platformMCPAuditFn,
) {
	if !capRow.HasScope(store.PlatformMCPScopeConnectorsRead) {
		if writeAudit("", store.PlatformMCPDecisionDeny, "scope_denied") {
			writeJSONRPCError(w, reqID, jsonRPCErrorForbidden, "scope connectors:read required")
		}
		return
	}
	parsed, err := parseSearchToolsArgs(args)
	if err != nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	if h.connectors == nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionError, "connectors_unavailable") {
			writeJSONRPCError(w, reqID, jsonRPCErrorNotFoundOrNotBound, "connectors unavailable")
		}
		return
	}

	effBindings, err := h.resolveEffectiveMCPBindings(ctx, capRow, parsed.slug)
	if err != nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionError, "resolve_failed") {
			writeMCPToolError(w, reqID, "failed to resolve bound MCP connectors")
		}
		return
	}
	if parsed.slug != "" && len(effBindings) == 0 {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionDeny, "connector_not_bound") {
			writeJSONRPCError(w, reqID, jsonRPCErrorNotFoundOrNotBound, fmt.Sprintf("MCP connector %q is not bound to this execution", parsed.slug))
		}
		return
	}
	if len(effBindings) == 0 {
		payload := map[string]any{
			"tools":        []searchToolResultItem{},
			"totalMatched": 0,
			"truncated":    false,
		}
		if writeAudit("", store.PlatformMCPDecisionAllow, "empty") {
			writeMCPToolResult(w, reqID, payload)
		}
		return
	}

	warnings := make([]string, 0)
	byConnID := make(map[string]effectiveMCPBinding, len(effBindings))
	connIDs := make([]string, 0, len(effBindings))
	missing := make([]effectiveMCPBinding, 0)
	for _, eb := range effBindings {
		byConnID[eb.connector.ID] = eb
		connIDs = append(connIDs, eb.connector.ID)
		if eb.connector.ToolsDiscoveredAt == nil {
			missing = append(missing, eb)
		}
	}

	// Best-effort parallel discovery for uncached connectors with a bounded 15s budget.
	freshByConn := make(map[string][]connectors.StoredDiscoveredTool)
	if len(missing) > 0 && h.toolDiscoverer != nil {
		freshByConn, warnings = h.discoverMissingMCPTools(ctx, capRow.Namespace, missing)
	}

	candidates := make([]connectors.StoredDiscoveredTool, 0)
	if h.toolCache != nil {
		cacheCtx, cacheCancel := context.WithTimeout(outerRequestContext(ctx), platformMCPRequestTimeout)
		defer cacheCancel()
		cached, cErr := h.toolCache.ListDiscoveredToolsForConnectors(cacheCtx, capRow.Namespace, connIDs)
		if cErr != nil {
			warnings = append(warnings, "failed to read cached tool index")
		} else {
			candidates = append(candidates, cached...)
		}
	}
	// Include freshly discovered results for connectors that were not yet persisted or cache is nil.
	cachedSeen := make(map[string]struct{}, len(candidates))
	for _, t := range candidates {
		cachedSeen[t.ConnectorID] = struct{}{}
	}
	for connID, tools := range freshByConn {
		if _, exists := cachedSeen[connID]; !exists {
			candidates = append(candidates, tools...)
		}
	}

	items, totalMatched, truncated := rankAndFormatSearchTools(parsed, byConnID, candidates)
	resp := map[string]any{
		"tools":        items,
		"totalMatched": totalMatched,
		"truncated":    truncated,
	}
	if len(warnings) > 0 {
		resp["warnings"] = warnings
	}
	if writeAudit(parsed.slug, store.PlatformMCPDecisionAllow, fmt.Sprintf("matched=%d", len(items))) {
		writeMCPToolResult(w, reqID, resp)
	}
}

func rankAndFormatSearchTools(
	parsed searchToolsArgs,
	byConnID map[string]effectiveMCPBinding,
	candidates []connectors.StoredDiscoveredTool,
) ([]searchToolResultItem, int, bool) {
	queryTokens := tokenizeSearchText(parsed.query)
	type scoredEntry struct {
		slug  string
		tool  connectors.StoredDiscoveredTool
		score int
	}
	scored := make([]scoredEntry, 0, len(candidates))
	for _, t := range candidates {
		eb, ok := byConnID[t.ConnectorID]
		if !ok {
			continue
		}
		if !connectors.EvaluateToolPolicy(eb.connector.AllowedTools, eb.binding.AllowedTools, t.Name) {
			continue
		}
		if parsed.query == "" {
			scored = append(scored, scoredEntry{slug: eb.connector.Slug, tool: t, score: 1})
			continue
		}
		if sc := scoreSearchTool(parsed.query, queryTokens, eb.connector.Slug, t); sc > 0 {
			scored = append(scored, scoredEntry{slug: eb.connector.Slug, tool: t, score: sc})
		}
	}
	slices.SortFunc(scored, func(a, b scoredEntry) int {
		if a.score != b.score {
			return b.score - a.score
		}
		if cmp := strings.Compare(a.slug, b.slug); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.tool.Name, b.tool.Name)
	})

	totalMatched := len(scored)
	truncated := totalMatched > parsed.limit
	limit := min(parsed.limit, len(scored))
	descMax := searchToolsBrowseDescMax
	if parsed.includeSchema {
		descMax = searchToolsSchemaDescMax
	}

	items := make([]searchToolResultItem, 0, limit)
	usedBytes := 256
	for i := 0; i < limit; i++ {
		e := scored[i]
		item := searchToolResultItem{
			Slug:        e.slug,
			Name:        e.tool.Name,
			Description: sanitizeConnectorIndexText(e.tool.Description, descMax),
			Annotations: e.tool.Annotations,
		}
		if parsed.includeSchema && len(e.tool.InputSchema) > 0 {
			item.InputSchema = e.tool.InputSchema
		}
		encoded, err := json.Marshal(item)
		if err != nil {
			continue
		}
		if len(items) > 0 && usedBytes+len(encoded)+1 > searchToolsMaxRespBytes {
			truncated = true
			break
		}
		usedBytes += len(encoded) + 1
		items = append(items, item)
	}
	return items, totalMatched, truncated
}

func (h *PlatformMCPHandler) discoverMissingMCPTools(
	ctx context.Context,
	namespace string,
	missing []effectiveMCPBinding,
) (map[string][]connectors.StoredDiscoveredTool, []string) {
	discCtx, cancel := context.WithTimeout(outerRequestContext(ctx), searchToolsMissBudget)
	defer cancel()

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		results  = make(map[string][]connectors.StoredDiscoveredTool)
		warnings []string
	)
	for _, eb := range missing {
		wg.Add(1)
		go func(eb effectiveMCPBinding) {
			defer wg.Done()
			tools, err := h.toolDiscoverer(discCtx, namespace, eb.connector.ID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("connector %s not yet indexed: %s", eb.connector.Slug, sanitizeConnectorIndexText(err.Error(), 120)))
				return
			}
			now := time.Now().UTC()
			stored := make([]connectors.StoredDiscoveredTool, 0, len(tools))
			for _, t := range tools {
				stored = append(stored, connectors.StoredDiscoveredTool{
					ConnectorID:  eb.connector.ID,
					Namespace:    namespace,
					Name:         t.Name,
					Description:  t.Description,
					InputSchema:  t.InputSchema,
					Annotations:  t.Annotations,
					SchemaDigest: t.SchemaDigest,
					DiscoveredAt: now,
				})
			}
			results[eb.connector.ID] = stored
		}(eb)
	}
	wg.Wait()
	slices.Sort(warnings)
	return results, warnings
}

func tokenizeSearchText(s string) []string {
	if s == "" {
		return nil
	}
	var tokens []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	runes := []rune(s)
	for i, r := range runes {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if i > 0 && unicode.IsUpper(r) && len(cur) > 0 && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1])) {
				flush()
			}
			cur = append(cur, r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func scoreSearchTool(rawQuery string, queryTokens []string, slug string, tool connectors.StoredDiscoveredTool) int {
	qLower := strings.ToLower(strings.TrimSpace(rawQuery))
	nameLower := strings.ToLower(tool.Name)
	fullLower := strings.ToLower(slug) + "_" + nameLower

	score := 0
	if nameLower == qLower || fullLower == qLower || (strings.ToLower(slug)+":"+nameLower) == qLower {
		score += 100
	} else if strings.HasPrefix(nameLower, qLower) || strings.HasPrefix(fullLower, qLower) {
		score += 50
	} else if strings.Contains(nameLower, qLower) {
		score += 25
	}

	if len(queryTokens) == 0 {
		return score
	}
	nameTokens := make(map[string]struct{})
	for _, t := range tokenizeSearchText(tool.Name) {
		nameTokens[t] = struct{}{}
	}
	slugTokens := make(map[string]struct{})
	for _, t := range tokenizeSearchText(slug) {
		slugTokens[t] = struct{}{}
	}
	descTokens := make(map[string]struct{})
	for _, t := range tokenizeSearchText(tool.Description) {
		descTokens[t] = struct{}{}
	}
	propTokens := make(map[string]struct{})
	if props, ok := tool.InputSchema["properties"].(map[string]any); ok {
		for k := range props {
			for _, t := range tokenizeSearchText(k) {
				propTokens[t] = struct{}{}
			}
		}
	}

	matchedAny := score > 0
	for _, qt := range queryTokens {
		if _, ok := nameTokens[qt]; ok {
			score += 12
			matchedAny = true
			continue
		}
		if _, ok := slugTokens[qt]; ok {
			score += 6
			matchedAny = true
			continue
		}
		if _, ok := propTokens[qt]; ok {
			score += 5
			matchedAny = true
			continue
		}
		if _, ok := descTokens[qt]; ok {
			score += 3
			matchedAny = true
			continue
		}
		// Partial substring match on tool name tokens (e.g. "db" -> "databases", "proj" -> "projects").
		for nt := range nameTokens {
			if strings.Contains(nt, qt) {
				score += 4
				matchedAny = true
				break
			}
		}
	}
	if !matchedAny {
		return 0
	}
	return score
}

type callToolArgs struct {
	slug      string
	tool      string
	arguments map[string]any
}

func parseCallToolArgs(args map[string]any) (callToolArgs, error) {
	if err := checkAllowedKeys(args, "slug", "tool", "arguments"); err != nil {
		return callToolArgs{}, err
	}
	rawSlug, ok := args["slug"].(string)
	if !ok || strings.TrimSpace(rawSlug) == "" {
		return callToolArgs{}, errors.New("slug must be a non-empty string")
	}
	slug := strings.TrimSpace(rawSlug)
	if err := connectors.ValidateSlug(slug); err != nil {
		return callToolArgs{}, err
	}
	rawTool, ok := args["tool"].(string)
	if !ok || strings.TrimSpace(rawTool) == "" {
		return callToolArgs{}, errors.New("tool must be a non-empty string")
	}
	tool := strings.TrimSpace(rawTool)
	if strings.ContainsAny(tool, "\r\n\t ") {
		return callToolArgs{}, errors.New("tool name must not contain whitespace or control characters")
	}
	arguments := map[string]any{}
	if rawArgs, exists := args["arguments"]; exists && rawArgs != nil {
		obj, ok := rawArgs.(map[string]any)
		if !ok {
			return callToolArgs{}, errors.New("arguments must be a JSON object")
		}
		arguments = obj
	}
	return callToolArgs{slug: slug, tool: tool, arguments: arguments}, nil
}

func (h *PlatformMCPHandler) callCallTool(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	reqID json.RawMessage,
	args map[string]any,
	xReqID string,
	writeAudit platformMCPAuditFn,
) {
	if !capRow.HasScope(store.PlatformMCPScopeConnectorsRead) {
		if writeAudit("", store.PlatformMCPDecisionDeny, "scope_denied") {
			writeJSONRPCError(w, reqID, jsonRPCErrorForbidden, "scope connectors:read required")
		}
		return
	}
	parsed, err := parseCallToolArgs(args)
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	targetAudit := parsed.slug + ":" + parsed.tool
	if h.connectorCaller == nil {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, "connector_caller_unavailable") {
			writeJSONRPCError(w, reqID, jsonRPCErrorNotFoundOrNotBound, "call_tool is not enabled")
		}
		return
	}
	effBindings, err := h.resolveEffectiveMCPBindings(ctx, capRow, parsed.slug)
	if err != nil {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, "resolve_failed") {
			writeMCPToolError(w, reqID, "failed to resolve bound MCP connector")
		}
		return
	}
	if len(effBindings) == 0 {
		if writeAudit(targetAudit, store.PlatformMCPDecisionDeny, "connector_not_bound") {
			writeJSONRPCError(w, reqID, jsonRPCErrorNotFoundOrNotBound, fmt.Sprintf("MCP connector %q is not bound to this execution", parsed.slug))
		}
		return
	}
	eb := effBindings[0]
	toolName := parsed.tool
	if !connectors.EvaluateToolPolicy(eb.connector.AllowedTools, eb.binding.AllowedTools, toolName) {
		// Accept accidental "<slug>_<tool>" prefix only if the stripped name is explicitly allowed.
		prefix := eb.connector.Slug + "_"
		if strings.HasPrefix(toolName, prefix) {
			stripped := strings.TrimPrefix(toolName, prefix)
			if stripped != "" && connectors.EvaluateToolPolicy(eb.connector.AllowedTools, eb.binding.AllowedTools, stripped) {
				toolName = stripped
				targetAudit = parsed.slug + ":" + toolName
			} else {
				if writeAudit(targetAudit, store.PlatformMCPDecisionDeny, "tool_not_allowed") {
					writeJSONRPCError(w, reqID, jsonRPCErrorForbidden, fmt.Sprintf("tool %q is not allowed on connector %q", parsed.tool, parsed.slug))
				}
				return
			}
		} else {
			if writeAudit(targetAudit, store.PlatformMCPDecisionDeny, "tool_not_allowed") {
				writeJSONRPCError(w, reqID, jsonRPCErrorForbidden, fmt.Sprintf("tool %q is not allowed on connector %q", parsed.tool, parsed.slug))
			}
			return
		}
	}

	rawToken, issuedCap, err := h.connectorCaller.IssueCapability(ctx, connectors.IssueCapabilityInput{
		Namespace:    capRow.Namespace,
		SandboxName:  capRow.SandboxName,
		CreationID:   fmt.Sprintf("calltool-%d", time.Now().UnixNano()),
		TaskID:       capRow.TaskID,
		ExecutionID:  capRow.ExecutionID,
		AgentID:      capRow.AgentID,
		ThreadID:     capRow.ThreadID,
		ConnectorIDs: []string{eb.connector.ID},
		ExpiresAt:    time.Now().UTC().Add(callToolCapTTL),
	})
	if err != nil {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, "capability_issue_failed") {
			writeMCPToolError(w, reqID, "failed to issue connector capability")
		}
		return
	}
	defer func() {
		revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callConnectorRevokeTimeout)
		defer cancel()
		_ = h.connectorCaller.RevokeCapability(revokeCtx, issuedCap.TokenHash)
	}()
	if err := h.connectorCaller.ActivateCapability(ctx, issuedCap.TokenHash, capRow.SandboxUID); err != nil {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, "capability_activate_failed") {
			writeMCPToolError(w, reqID, "failed to activate connector capability")
		}
		return
	}

	h.executeCallToolMCP(ctx, w, reqID, eb.connector.Slug, toolName, parsed.arguments, rawToken, xReqID, writeAudit)
}

func (h *PlatformMCPHandler) executeCallToolMCP(
	ctx context.Context,
	w http.ResponseWriter,
	reqID json.RawMessage,
	slug, toolName string,
	arguments map[string]any,
	rawToken, xReqID string,
	writeAudit platformMCPAuditFn,
) {
	targetAudit := slug + ":" + toolName
	endpointURL := h.connectorProxyURL(connectors.KindMCP, slug)
	callCtx, cancel := context.WithTimeout(outerRequestContext(ctx), callToolTimeout)
	defer cancel()

	// 1. initialize
	initBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": PlatformMCPProtocolVersion,
			"capabilities":    map[string]any{},
			"clientInfo": map[string]any{
				"name":    "buddy-platform-mcp",
				"version": "1.0.0",
			},
		},
	})
	if err != nil {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, "marshal_failed") {
			writeMCPToolError(w, reqID, "failed to encode initialize request")
		}
		return
	}
	initStatus, initResp, sessionID, err := h.doBrokerMCPPost(callCtx, endpointURL, rawToken, xReqID, "", "", "1", initBody)
	if err != nil {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, "initialize_failed") {
			writeMCPToolError(w, reqID, err.Error())
		}
		return
	}
	if initStatus >= 300 {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, fmt.Sprintf("init_http_%d", initStatus)) {
			writeMCPToolError(w, reqID, fmt.Sprintf("upstream MCP initialize failed with HTTP %d", initStatus))
		}
		return
	}
	protocolVersion := extractProtocolVersion(initResp)
	if sessionID != "" {
		defer h.cleanupBrokerMCPSession(ctx, endpointURL, rawToken, xReqID, sessionID, protocolVersion)
	}

	// 2. notifications/initialized (best-effort; some servers return 202 or 204).
	notifBody := []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	_, _, _, _ = h.doBrokerMCPPost(callCtx, endpointURL, rawToken, xReqID, sessionID, protocolVersion, "", notifBody)

	// 3. tools/call
	callBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      toolName,
			"arguments": arguments,
		},
	})
	if err != nil {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, "marshal_failed") {
			writeMCPToolError(w, reqID, "failed to encode tools/call request")
		}
		return
	}
	status, rawResp, _, err := h.doBrokerMCPPost(callCtx, endpointURL, rawToken, xReqID, sessionID, protocolVersion, "2", callBody)
	if err != nil {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, "call_failed") {
			writeMCPToolError(w, reqID, err.Error())
		}
		return
	}
	if status == http.StatusForbidden {
		if writeAudit(targetAudit, store.PlatformMCPDecisionDeny, "broker_forbidden") {
			writeJSONRPCError(w, reqID, jsonRPCErrorForbidden, fmt.Sprintf("tool %q denied by connector policy", toolName))
		}
		return
	}
	if status == http.StatusTooManyRequests {
		if writeAudit(targetAudit, store.PlatformMCPDecisionDeny, "rate_limited") {
			writeJSONRPCError(w, reqID, jsonRPCErrorRateLimited, "connector rate limit exceeded")
		}
		return
	}
	if status >= 300 {
		if writeAudit(targetAudit, store.PlatformMCPDecisionError, fmt.Sprintf("http_%d", status)) {
			writeMCPToolError(w, reqID, fmt.Sprintf("upstream MCP tools/call failed with HTTP %d", status))
		}
		return
	}

	payload, isErr := formatCallToolResult(slug, toolName, rawResp)
	reason := "ok"
	if isErr {
		reason = "tool_error"
	}
	if writeAudit(targetAudit, store.PlatformMCPDecisionAllow, reason) {
		writeMCPToolResult(w, reqID, payload)
	}
}

func (h *PlatformMCPHandler) doBrokerMCPPost(
	ctx context.Context,
	endpointURL, rawToken, xReqID, sessionID, protocolVersion, expectedID string,
	body []byte,
) (int, []byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(body))
	if err != nil {
		return 0, nil, "", errors.New("failed to build MCP request")
	}
	req.Header.Set("Content-Type", providerJSONContentType)
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("X-Buddy-Connector-Token", rawToken)
	if xReqID != "" {
		req.Header.Set("X-Request-Id", xReqID)
	}
	if sessionID != "" {
		req.Header.Set(mcpSessionIDHeader, sessionID)
	}
	if protocolVersion != "" {
		req.Header.Set(mcpProtocolVersionHeader, protocolVersion)
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return 0, nil, "", errors.New("connector gateway request failed")
	}
	defer func() { _ = resp.Body.Close() }()

	returnedSession := strings.TrimSpace(resp.Header.Get(mcpSessionIDHeader))
	if expectedID == "" {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return resp.StatusCode, nil, returnedSession, nil
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, callToolMaxEnvelopeBytes+1))
	if readErr != nil {
		return resp.StatusCode, nil, returnedSession, errors.New("failed to read connector gateway response")
	}
	if len(data) > callToolMaxEnvelopeBytes {
		return resp.StatusCode, nil, returnedSession, errors.New("upstream MCP response exceeded 1 MiB limit")
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, data, returnedSession, nil
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if strings.EqualFold(mediaType, "text/event-stream") {
		ssePayload, sseErr := extractSSEJSONByID(data, expectedID)
		if sseErr != nil {
			return resp.StatusCode, nil, returnedSession, sseErr
		}
		return resp.StatusCode, ssePayload, returnedSession, nil
	}
	return resp.StatusCode, data, returnedSession, nil
}

func (h *PlatformMCPHandler) cleanupBrokerMCPSession(
	parentCtx context.Context,
	endpointURL, rawToken, xReqID, sessionID, protocolVersion string,
) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(outerRequestContext(parentCtx)), callToolCleanupTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpointURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("X-Buddy-Connector-Token", rawToken)
	req.Header.Set(mcpSessionIDHeader, sessionID)
	if protocolVersion != "" {
		req.Header.Set(mcpProtocolVersionHeader, protocolVersion)
	}
	if xReqID != "" {
		req.Header.Set("X-Request-Id", xReqID)
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

func extractProtocolVersion(initResp []byte) string {
	var envelope struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal(initResp, &envelope); err == nil {
		if pv := strings.TrimSpace(envelope.Result.ProtocolVersion); pv != "" {
			return pv
		}
	}
	return PlatformMCPProtocolVersion
}

func extractSSEJSONByID(raw []byte, expectedID string) ([]byte, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), callToolMaxEnvelopeBytes)
	var dataLines []string
	flush := func() ([]byte, bool) {
		if len(dataLines) == 0 {
			return nil, false
		}
		payload := []byte(strings.Join(dataLines, "\n"))
		dataLines = dataLines[:0]
		var env struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(payload, &env); err == nil && strings.TrimSpace(string(env.ID)) == expectedID {
			return payload, true
		}
		return nil, false
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if payload, ok := flush(); ok {
				return payload, nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if payload, ok := flush(); ok {
		return payload, nil
	}
	return nil, errors.New("no matching JSON-RPC response in SSE stream")
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func formatCallToolResult(slug, toolName string, raw []byte) (map[string]any, bool) {
	var envelope struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return map[string]any{
			"slug":      slug,
			"tool":      toolName,
			"isError":   true,
			"error":     "invalid JSON-RPC response from upstream MCP server",
			"truncated": false,
		}, true
	}
	if envelope.Error != nil {
		msg, _ := envelope.Error["message"].(string)
		if msg == "" {
			msg = "upstream MCP error"
		}
		return map[string]any{
			"slug":      slug,
			"tool":      toolName,
			"isError":   true,
			"error":     sanitizeConnectorIndexText(msg, 1024),
			"truncated": false,
		}, true
	}
	result := envelope.Result
	isErr, _ := result["isError"].(bool)
	truncated := false
	remaining := callToolMaxTextBytes
	outContent := make([]map[string]any, 0)

	if rawContent, ok := result["content"].([]any); ok {
		for _, item := range rawContent {
			obj, ok := item.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := obj["type"].(string)
			switch typ {
			case "text":
				txt, _ := obj["text"].(string)
				if remaining <= 0 {
					truncated = true
					continue
				}
				if len(txt) > remaining {
					txt = truncateUTF8Bytes(txt, remaining)
					truncated = true
					remaining = 0
				} else {
					remaining -= len(txt)
				}
				outContent = append(outContent, map[string]any{
					"type": "text",
					"text": txt,
				})
			case "image", "audio":
				mimeType, _ := obj["mimeType"].(string)
				dataStr, _ := obj["data"].(string)
				outContent = append(outContent, map[string]any{
					"type":     typ,
					"mimeType": mimeType,
					"omitted":  true,
					"bytes":    len(dataStr) * 3 / 4,
				})
			case "resource":
				resObj, _ := obj["resource"].(map[string]any)
				uri, _ := resObj["uri"].(string)
				mimeType, _ := resObj["mimeType"].(string)
				if txt, hasTxt := resObj["text"].(string); hasTxt && remaining > 0 {
					if len(txt) > remaining {
						txt = truncateUTF8Bytes(txt, remaining)
						truncated = true
						remaining = 0
					} else {
						remaining -= len(txt)
					}
					outContent = append(outContent, map[string]any{
						"type": "resource",
						"uri":  uri,
						"text": txt,
					})
				} else {
					outContent = append(outContent, map[string]any{
						"type":     "resource",
						"uri":      uri,
						"mimeType": mimeType,
						"omitted":  true,
					})
				}
			default:
				encoded, err := json.Marshal(obj)
				if err != nil {
					continue
				}
				if len(encoded) > remaining {
					truncated = true
					continue
				}
				remaining -= len(encoded)
				outContent = append(outContent, obj)
			}
		}
	}

	out := map[string]any{
		"slug":      slug,
		"tool":      toolName,
		"isError":   isErr,
		"content":   outContent,
		"truncated": truncated,
	}
	if structured, ok := result["structuredContent"]; ok && structured != nil {
		encoded, err := json.Marshal(structured)
		if err == nil && len(encoded) <= remaining {
			out["structuredContent"] = structured
		} else if err == nil {
			out["truncated"] = true
		}
	}
	return out, isErr
}
