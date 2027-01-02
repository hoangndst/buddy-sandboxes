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

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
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
	searchToolsDefaultLimit  = 8
	searchToolsBrowseLimit   = 50
	searchToolsMaxLimit      = 50
	searchToolsMaxRespBytes  = 28 << 10 // 28 KiB
	searchToolsBrowseDescMax = 160
	searchToolsSchemaDescMax = 600
	callToolMaxEnvelopeBytes = 1 << 20  // 1 MiB
	callToolMaxTextBytes     = 32 << 10 // 32 KiB
	mcpProtocolVersionHeader = "Mcp-Protocol-Version"
	mcpSessionIDHeader       = "Mcp-Session-Id"
	// Keep strictly below minMCPSessionTTL (11m) in internal/connectors/broker_mcp.go.
	mcpSessionCacheTTL        = 10 * time.Minute
	mcpSessionCacheMaxEntries = 256
)

type mcpSessionCacheKey struct {
	namespace   string
	executionID string
	connectorID string
}

type mcpSessionEntry struct {
	sessionID       string
	protocolVersion string
	expiresAt       time.Time
	lastUsedAt      time.Time
}

type mcpSessionCache struct {
	mu         sync.Mutex
	sessions   map[mcpSessionCacheKey]mcpSessionEntry
	noDelete   map[string]time.Time
	maxEntries int
	ttl        time.Duration
	now        func() time.Time
}

func newMCPSessionCache(maxEntries int, ttl time.Duration) *mcpSessionCache {
	return &mcpSessionCache{
		sessions:   make(map[mcpSessionCacheKey]mcpSessionEntry),
		noDelete:   make(map[string]time.Time),
		maxEntries: maxEntries,
		ttl:        ttl,
		now:        time.Now,
	}
}

func (c *mcpSessionCache) get(key mcpSessionCacheKey) (mcpSessionEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.sessions[key]
	if !ok {
		return mcpSessionEntry{}, false
	}
	now := c.now()
	if !now.Before(entry.expiresAt) {
		delete(c.sessions, key)
		return mcpSessionEntry{}, false
	}
	entry.lastUsedAt = now
	c.sessions[key] = entry
	return entry, true
}

func (c *mcpSessionCache) put(key mcpSessionCacheKey, sessionID, protocolVersion string) {
	if key.executionID == "" || key.connectorID == "" || sessionID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k, v := range c.sessions {
		if !now.Before(v.expiresAt) {
			delete(c.sessions, k)
		}
	}
	if _, exists := c.sessions[key]; !exists && len(c.sessions) >= c.maxEntries {
		var (
			evictKey   mcpSessionCacheKey
			evictEntry mcpSessionEntry
			haveEvict  bool
		)
		for k, v := range c.sessions {
			if !haveEvict || v.lastUsedAt.Before(evictEntry.lastUsedAt) ||
				(v.lastUsedAt.Equal(evictEntry.lastUsedAt) && v.expiresAt.Before(evictEntry.expiresAt)) {
				evictKey = k
				evictEntry = v
				haveEvict = true
			}
		}
		if haveEvict {
			delete(c.sessions, evictKey)
		}
	}
	c.sessions[key] = mcpSessionEntry{
		sessionID:       sessionID,
		protocolVersion: protocolVersion,
		expiresAt:       now.Add(c.ttl),
		lastUsedAt:      now,
	}
}

func (c *mcpSessionCache) delete(key mcpSessionCacheKey, expectedSessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if expectedSessionID != "" {
		if cur, ok := c.sessions[key]; !ok || cur.sessionID != expectedSessionID {
			return
		}
	}
	delete(c.sessions, key)
}

func (c *mcpSessionCache) isNoDelete(connectorID string) bool {
	if connectorID == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	exp, ok := c.noDelete[connectorID]
	if !ok {
		return false
	}
	if !c.now().Before(exp) {
		delete(c.noDelete, connectorID)
		return false
	}
	return true
}

func (c *mcpSessionCache) markNoDelete(connectorID string) {
	if connectorID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for k, exp := range c.noDelete {
		if !now.Before(exp) {
			delete(c.noDelete, k)
		}
	}
	if _, exists := c.noDelete[connectorID]; !exists && len(c.noDelete) >= c.maxEntries {
		var (
			evictKey string
			evictExp time.Time
			have     bool
		)
		for k, exp := range c.noDelete {
			if !have || exp.Before(evictExp) {
				evictKey = k
				evictExp = exp
				have = true
			}
		}
		if have {
			delete(c.noDelete, evictKey)
		}
	}
	c.noDelete[connectorID] = now.Add(c.ttl)
}

func mcpSessionExecutionKey(capRow *store.PlatformMCPCapability) string {
	if capRow == nil {
		return ""
	}
	return strings.TrimSpace(capRow.ExecutionID)
}

type effectiveMCPBinding struct {
	connector connectors.Connector
	binding   connectors.Binding
}

// resolveEffectiveMCPBindings returns enabled MCP connectors bound to capRow using single
// highest-priority semantics per connector (task > sandbox > thread > agent) to match
// connectors.Store.ResolveConnectorAndBinding policy evaluation.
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

func execSearchTools(r *mcpToolRequest) mcpToolResult {
	parsed, err := parseSearchToolsArgs(r.args)
	if err != nil {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	if r.handler.connectors == nil {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionError, "connectors_unavailable", jsonRPCErrorNotFoundOrNotBound, "connectors unavailable")
	}

	effBindings, err := r.handler.resolveEffectiveMCPBindings(r.ctx, r.capRow, parsed.slug)
	if err != nil {
		return mcpToolErrResult(parsed.slug, "resolve_failed", "failed to resolve bound MCP connectors")
	}
	if parsed.slug != "" && len(effBindings) == 0 {
		return mcpRPCErrorResult(parsed.slug, store.PlatformMCPDecisionDeny, "connector_not_bound", jsonRPCErrorNotFoundOrNotBound, fmt.Sprintf("MCP connector %q is not bound to this execution", parsed.slug))
	}
	if len(effBindings) == 0 {
		return mcpAllowResult("", "empty", map[string]any{
			"tools":        []searchToolResultItem{},
			"totalMatched": 0,
			"truncated":    false,
		})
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
	if len(missing) > 0 && r.handler.toolDiscoverer != nil {
		freshByConn, warnings = r.handler.discoverMissingMCPTools(r.ctx, r.capRow.Namespace, missing)
	}

	candidates := make([]connectors.StoredDiscoveredTool, 0)
	if r.handler.toolCache != nil {
		cacheCtx, cacheCancel := context.WithTimeout(outerRequestContext(r.ctx), platformMCPRequestTimeout)
		defer cacheCancel()
		cached, cErr := r.handler.toolCache.ListDiscoveredToolsForConnectors(cacheCtx, r.capRow.Namespace, connIDs)
		if cErr != nil {
			warnings = append(warnings, "failed to read cached tool index")
		} else {
			candidates = append(candidates, cached...)
		}
	}
	// Include freshly discovered results for connectors that were not yet persisted or when cache is nil.
	cachedSeen := make(map[string]struct{}, len(candidates))
	for _, t := range candidates {
		cachedSeen[t.ConnectorID] = struct{}{}
	}
	for connID, tools := range freshByConn {
		if _, exists := cachedSeen[connID]; !exists {
			candidates = append(candidates, tools...)
		}
	}

	items, allNames, totalMatched, truncated, toolNamesTruncated := rankAndFormatSearchTools(parsed, byConnID, candidates)
	resp := map[string]any{
		"tools":        items,
		"totalMatched": totalMatched,
		"truncated":    truncated,
	}
	if truncated && len(allNames) > 0 {
		resp["toolNames"] = allNames
		if toolNamesTruncated {
			resp["toolNamesTruncated"] = true
		}
	}
	if len(warnings) > 0 {
		resp["warnings"] = warnings
	}
	return mcpAllowResult(parsed.slug, fmt.Sprintf("matched=%d", len(items)), resp)
}

type searchToolNameRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func rankAndFormatSearchTools(
	parsed searchToolsArgs,
	byConnID map[string]effectiveMCPBinding,
	candidates []connectors.StoredDiscoveredTool,
) ([]searchToolResultItem, []searchToolNameRef, int, bool, bool) {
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
		if !connectors.ToolVisibleInList(eb.connector.AllowedTools, eb.binding.AllowedTools, t.Name) {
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
	var allNames []searchToolNameRef
	toolNamesTruncated := false
	if truncated {
		allNames = make([]searchToolNameRef, 0, len(scored))
		for _, e := range scored {
			ref := searchToolNameRef{Slug: e.slug, Name: e.tool.Name}
			encoded, err := json.Marshal(ref)
			if err != nil {
				continue
			}
			if usedBytes+len(encoded)+1 > searchToolsMaxRespBytes {
				toolNamesTruncated = true
				break
			}
			usedBytes += len(encoded) + 1
			allNames = append(allNames, ref)
		}
	}
	return items, allNames, totalMatched, truncated, toolNamesTruncated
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
		if hasTokenOrPlural(nameTokens, qt) {
			score += 12
			matchedAny = true
			continue
		}
		if hasTokenOrPlural(slugTokens, qt) {
			score += 6
			matchedAny = true
			continue
		}
		if hasTokenOrPlural(propTokens, qt) {
			score += 5
			matchedAny = true
			continue
		}
		if hasTokenOrPlural(descTokens, qt) {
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
	score += searchToolActionBoost(nameLower)
	if score < 1 {
		score = 1
	}
	return score
}

func hasTokenOrPlural(tokens map[string]struct{}, qt string) bool {
	if _, ok := tokens[qt]; ok {
		return true
	}
	if _, ok := tokens[qt+"s"]; ok {
		return true
	}
	if strings.HasSuffix(qt, "s") && len(qt) > 2 {
		if _, ok := tokens[strings.TrimSuffix(qt, "s")]; ok {
			return true
		}
	}
	return false
}

func searchToolActionBoost(nameLower string) int {
	for _, prefix := range []string{"search_", "list_", "get_", "find_"} {
		if strings.HasPrefix(nameLower, prefix) {
			return 3
		}
	}
	for _, prefix := range []string{"apply_sensitive_", "trash_", "untrash_", "mark_", "unmark_", "delete_"} {
		if strings.HasPrefix(nameLower, prefix) {
			return -4
		}
	}
	return 0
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

func execCallTool(r *mcpToolRequest) mcpToolResult {
	parsed, err := parseCallToolArgs(r.args)
	if err != nil {
		return mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "invalid_params", jsonRPCErrorInvalidParams, err.Error())
	}
	targetAudit := parsed.slug + ":" + parsed.tool
	effBindings, err := r.handler.resolveEffectiveMCPBindings(r.ctx, r.capRow, parsed.slug)
	if err != nil {
		return mcpToolErrResult(targetAudit, "resolve_failed", "failed to resolve bound MCP connector")
	}
	if len(effBindings) == 0 {
		return mcpRPCErrorResult(targetAudit, store.PlatformMCPDecisionDeny, "connector_not_bound", jsonRPCErrorNotFoundOrNotBound, fmt.Sprintf("MCP connector %q is not bound to this execution", parsed.slug))
	}
	eb := effBindings[0]
	toolName := parsed.tool
	if !connectors.ToolVisibleInList(eb.connector.AllowedTools, eb.binding.AllowedTools, toolName) {
		// Accept accidental "<slug>_<tool>" prefix only if the stripped name is visible (allow or ask).
		prefix := eb.connector.Slug + "_"
		if strings.HasPrefix(toolName, prefix) {
			stripped := strings.TrimPrefix(toolName, prefix)
			if stripped != "" && connectors.ToolVisibleInList(eb.connector.AllowedTools, eb.binding.AllowedTools, stripped) {
				toolName = stripped
				targetAudit = parsed.slug + ":" + toolName
			} else {
				return mcpRPCErrorResult(targetAudit, store.PlatformMCPDecisionDeny, "tool_not_allowed", jsonRPCErrorForbidden, fmt.Sprintf("tool %q is not allowed on connector %q", parsed.tool, parsed.slug))
			}
		} else {
			return mcpRPCErrorResult(targetAudit, store.PlatformMCPDecisionDeny, "tool_not_allowed", jsonRPCErrorForbidden, fmt.Sprintf("tool %q is not allowed on connector %q", parsed.tool, parsed.slug))
		}
	}

	rawToken, issuedCap, err := r.handler.connectorCaller.IssueCapability(r.ctx, connectors.IssueCapabilityInput{
		Namespace:    r.capRow.Namespace,
		SandboxName:  r.capRow.SandboxName,
		CreationID:   r.capRow.CreationID,
		TaskID:       r.capRow.TaskID,
		ExecutionID:  r.capRow.ExecutionID,
		AgentID:      r.capRow.AgentID,
		ThreadID:     r.capRow.ThreadID,
		ConnectorIDs: []string{eb.connector.ID},
		ExpiresAt:    time.Now().UTC().Add(callToolCapTTL),
	})
	if err != nil {
		return mcpToolErrResult(targetAudit, "capability_issue_failed", "failed to issue connector capability")
	}
	defer func() {
		revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), callConnectorRevokeTimeout)
		defer cancel()
		_ = r.handler.connectorCaller.RevokeCapability(revokeCtx, issuedCap.TokenHash)
	}()
	if err := r.handler.connectorCaller.ActivateCapability(r.ctx, issuedCap.TokenHash, r.capRow.SandboxUID); err != nil {
		return mcpToolErrResult(targetAudit, "capability_activate_failed", "failed to activate connector capability")
	}

	return r.handler.executeCallToolMCP(
		r.ctx,
		r.capRow.Namespace,
		mcpSessionExecutionKey(r.capRow),
		eb.connector.ID,
		eb.connector.Slug,
		toolName,
		parsed.arguments,
		rawToken,
		r.xReqID,
	)
}

func (h *PlatformMCPHandler) executeCallToolMCP(
	ctx context.Context,
	namespace, execID, connectorID, slug, toolName string,
	arguments map[string]any,
	rawToken, xReqID string,
) mcpToolResult {
	targetAudit := slug + ":" + toolName
	endpointURL := h.connectorProxyURL(connectors.KindMCP, slug)
	callCtx, cancel := context.WithTimeout(outerRequestContext(ctx), callToolTimeout)
	defer cancel()

	callBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  mcpMethodToolsCall,
		"params": map[string]any{
			"name":      toolName,
			"arguments": arguments,
		},
	})
	if err != nil {
		return mcpToolErrResult(targetAudit, "marshal_failed", "failed to encode tools/call request")
	}

	cache := h.sessions
	cacheKey := mcpSessionCacheKey{namespace: namespace, executionID: execID, connectorID: connectorID}
	cacheable := cache != nil && cacheKey.executionID != "" && cacheKey.connectorID != ""

	// Reuse a cached session when available; evict and re-initialize once strictly on HTTP 404.
	if cacheable {
		if cached, ok := cache.get(cacheKey); ok {
			status, rawResp, _, err := h.doBrokerMCPPost(callCtx, endpointURL, rawToken, xReqID, cached.sessionID, cached.protocolVersion, "2", callBody)
			if err != nil {
				return mcpToolErrResult(targetAudit, "call_failed", err.Error())
			}
			if status != http.StatusNotFound {
				return buildCallToolResult(slug, toolName, status, rawResp)
			}
			cache.delete(cacheKey, cached.sessionID)
		}
	}

	// 1. initialize
	initBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  mcpMethodInitialize,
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
		return mcpToolErrResult(targetAudit, "marshal_failed", "failed to encode initialize request")
	}
	initStatus, initResp, sessionID, err := h.doBrokerMCPPost(callCtx, endpointURL, rawToken, xReqID, "", "", "1", initBody)
	if err != nil {
		return mcpToolErrResult(targetAudit, "initialize_failed", err.Error())
	}
	if initStatus >= 300 {
		return mcpToolErrResult(targetAudit, fmt.Sprintf("init_http_%d", initStatus), fmt.Sprintf("upstream MCP initialize failed with HTTP %d", initStatus))
	}
	protocolVersion := extractProtocolVersion(initResp)
	if sessionID != "" && !cacheable {
		defer h.cleanupBrokerMCPSession(ctx, connectorID, endpointURL, rawToken, xReqID, sessionID, protocolVersion)
	}

	// 2. notifications/initialized (best-effort; some servers return 202 or 204).
	notifBody := []byte(`{"jsonrpc":"2.0","method":"` + mcpMethodNotificationsInitialized + `"}`)
	_, _, _, notifErr := h.doBrokerMCPPost(callCtx, endpointURL, rawToken, xReqID, sessionID, protocolVersion, "", notifBody)
	cachedNewSession := false
	if cacheable && sessionID != "" {
		if notifErr == nil {
			cache.put(cacheKey, sessionID, protocolVersion)
			cachedNewSession = true
		} else {
			defer h.cleanupBrokerMCPSession(ctx, connectorID, endpointURL, rawToken, xReqID, sessionID, protocolVersion)
		}
	}

	// 3. tools/call
	status, rawResp, _, err := h.doBrokerMCPPost(callCtx, endpointURL, rawToken, xReqID, sessionID, protocolVersion, "2", callBody)
	if err != nil {
		return mcpToolErrResult(targetAudit, "call_failed", err.Error())
	}
	if cachedNewSession && status == http.StatusNotFound {
		cache.delete(cacheKey, sessionID)
	}
	return buildCallToolResult(slug, toolName, status, rawResp)
}

func buildCallToolResult(slug, toolName string, status int, rawResp []byte) mcpToolResult {
	targetAudit := slug + ":" + toolName
	if status == http.StatusForbidden {
		return mcpRPCErrorResult(targetAudit, store.PlatformMCPDecisionDeny, "broker_forbidden", jsonRPCErrorForbidden, fmt.Sprintf("tool %q denied by connector policy", toolName))
	}
	if status == http.StatusTooManyRequests {
		return mcpRPCErrorResult(targetAudit, store.PlatformMCPDecisionDeny, "rate_limited", jsonRPCErrorRateLimited, "connector rate limit exceeded")
	}
	if status >= 300 {
		return mcpToolErrResult(targetAudit, fmt.Sprintf("http_%d", status), fmt.Sprintf("upstream MCP tools/call failed with HTTP %d", status))
	}

	payload, isErr := formatCallToolResult(slug, toolName, rawResp)
	reason := "ok"
	if isErr {
		reason = "tool_error"
	}
	return mcpAllowResult(targetAudit, reason, payload)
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
	connectorID, endpointURL, rawToken, xReqID, sessionID, protocolVersion string,
) {
	cache := h.sessions
	if cache != nil && cache.isNoDelete(connectorID) {
		return
	}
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
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusMethodNotAllowed && cache != nil {
		cache.markNoDelete(connectorID)
	}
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
					"text": agents.FenceExternalContent(txt),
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
						"text": agents.FenceExternalContent(txt),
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
