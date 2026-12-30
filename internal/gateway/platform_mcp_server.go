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
	"slices"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	// HeaderPlatformMCPToken is the sole authentication header accepted on the internal Platform MCP listener.
	HeaderPlatformMCPToken = "X-Buddy-Platform-MCP-Token"

	// PlatformMCPPath is the sole HTTP path served on the internal Platform MCP listener.
	PlatformMCPPath = "/mcp"

	defaultTimezone = "UTC"

	// PlatformMCPProtocolVersion is the default MCP protocol version returned by initialize.
	PlatformMCPProtocolVersion = "2025-03-26"

	mcpMethodInitialize               = "initialize"
	mcpMethodNotificationsInitialized = "notifications/initialized"
	mcpMethodToolsCall                = "tools/call"

	maxPlatformMCPBodyBytes        = 1 << 20 // 1 MiB
	defaultPlatformMCPScheduleCap  = 100
	platformMCPRequestTimeout      = 10 * time.Second
	jsonRPCErrorInvalidRequest     = -32600
	jsonRPCErrorMethodNotFound     = -32601
	jsonRPCErrorInvalidParams      = -32602
	jsonRPCErrorForbidden          = -32003
	jsonRPCErrorNotFoundOrNotBound = -32004
	jsonRPCErrorRateLimited        = -32029
)

var (
	supportedPlatformMCPProtocolVersions = []string{
		"2025-06-18",
		"2025-03-26",
		"2024-11-05",
	}

	errPlatformMCPBatch    = errors.New("batch JSON-RPC requests are not supported")
	errPlatformMCPInvalid  = errors.New("invalid JSON-RPC request")
	errPlatformMCPDupKey   = errors.New("duplicate JSON object key")
	errPlatformMCPTooLarge = errors.New("request body exceeds 1 MiB limit")
)

func negotiatePlatformMCPProtocolVersion(requested string) string {
	trimmed := strings.TrimSpace(requested)
	if slices.Contains(supportedPlatformMCPProtocolVersions, trimmed) {
		return trimmed
	}
	return PlatformMCPProtocolVersion
}

// PlatformMCPCapabilityLifecycle manages internal Platform MCP capability tokens.
type PlatformMCPCapabilityLifecycle interface {
	IssuePlatformMCPCapability(ctx context.Context, in store.IssuePlatformMCPCapabilityInput) (string, *store.PlatformMCPCapability, error)
	ActivatePlatformMCPCapability(ctx context.Context, tokenHash []byte, sandboxUID string) error
	RevokePlatformMCPCapability(ctx context.Context, tokenHash []byte) error
	RevokeSandboxPlatformMCPCapabilities(ctx context.Context, namespace, sandboxName, creationID string) error
	SweepExpiredPlatformMCPCapabilities(ctx context.Context) (int64, error)
}

// PlatformMCPStore provides capability verification, audit logging, and scoped schedule reads.
type PlatformMCPStore interface {
	VerifyPlatformMCPCapability(ctx context.Context, rawToken string) (*store.PlatformMCPCapability, error)
	InsertPlatformMCPAuditEvent(ctx context.Context, ev store.PlatformMCPAuditEvent) error
	ListSchedulesForCapability(ctx context.Context, namespace, userID, agentID string, includeSuspended bool, limit int) ([]store.PlatformMCPScheduleSummary, error)
}

// PlatformMCPConnectorReader reads namespace connectors and bindings for execution-scoped discovery.
type PlatformMCPConnectorReader interface {
	ListConnectors(ctx context.Context, namespace string) ([]connectors.Connector, error)
	ListBindings(ctx context.Context, namespace, targetType, targetID string) ([]connectors.Binding, error)
}

// PlatformMCPConnectorCaller mints and revokes short-lived single-connector capabilities
// so call_connector and call_tool route strictly through the connector gateway.
type PlatformMCPConnectorCaller interface {
	IssueCapability(ctx context.Context, in connectors.IssueCapabilityInput) (string, *connectors.Capability, error)
	ActivateCapability(ctx context.Context, tokenHash []byte, sandboxUID string) error
	RevokeCapability(ctx context.Context, tokenHash []byte) error
}

// PlatformMCPScheduleWriter supports capability-scoped schedule mutations gated by schedules:write.
type PlatformMCPScheduleWriter interface {
	ConsumePlatformMCPMutation(ctx context.Context, capID string) error
	CreateSchedule(ctx context.Context, s store.Schedule) (*store.Schedule, error)
	GetSchedule(ctx context.Context, namespace, id string) (*store.Schedule, error)
	UpdateSchedule(ctx context.Context, namespace, id string, patch store.SchedulePatch) (*store.Schedule, error)
	DeleteSchedule(ctx context.Context, namespace, id string) error
}

// PlatformMCPToolCache reads persisted unfiltered MCP tool definitions.
type PlatformMCPToolCache interface {
	ListDiscoveredToolsForConnectors(ctx context.Context, namespace string, connectorIDs []string) ([]connectors.StoredDiscoveredTool, error)
}

// PlatformMCPToolDiscoverer fetches and persists unfiltered MCP tools for a single connector.
type PlatformMCPToolDiscoverer func(ctx context.Context, namespace, connectorID string) ([]connectors.DiscoveredTool, error)

// PlatformMCPHandlerConfig configures the internal Platform MCP HTTP handler.
type PlatformMCPHandlerConfig struct {
	Store           PlatformMCPStore
	Connectors      PlatformMCPConnectorReader
	ConnectorCaller PlatformMCPConnectorCaller
	ScheduleWriter  PlatformMCPScheduleWriter
	MemoryStore     PlatformMCPMemoryStore
	ToolCache       PlatformMCPToolCache
	ToolDiscoverer  PlatformMCPToolDiscoverer
	HTTPClient      *http.Client
	BrokerBaseURL   string
}

// PlatformMCPHandler serves the internal Platform MCP JSON-RPC 2.0 endpoint on :8082.
type PlatformMCPHandler struct {
	store           PlatformMCPStore
	connectors      PlatformMCPConnectorReader
	connectorCaller PlatformMCPConnectorCaller
	scheduleWriter  PlatformMCPScheduleWriter
	memoryStore     PlatformMCPMemoryStore
	toolCache       PlatformMCPToolCache
	toolDiscoverer  PlatformMCPToolDiscoverer
	httpClient      *http.Client
	brokerBaseURL   string
	sessions        *mcpSessionCache
}

// NewPlatformMCPHandler constructs a new PlatformMCPHandler.
func NewPlatformMCPHandler(cfg PlatformMCPHandlerConfig) *PlatformMCPHandler {
	base := strings.TrimRight(strings.TrimSpace(cfg.BrokerBaseURL), "/")
	if base == "" {
		base = connectorGatewayURL()
	}
	caller := cfg.ConnectorCaller
	if caller == nil && cfg.Connectors != nil {
		if c, ok := cfg.Connectors.(PlatformMCPConnectorCaller); ok {
			caller = c
		}
	}
	schedWriter := cfg.ScheduleWriter
	if schedWriter == nil && cfg.Store != nil {
		if sw, ok := cfg.Store.(PlatformMCPScheduleWriter); ok {
			schedWriter = sw
		}
	}
	var httpClient http.Client
	if cfg.HTTPClient != nil {
		httpClient = *cfg.HTTPClient
	} else {
		httpClient.Timeout = callConnectorTimeout
	}
	// Never follow upstream 3xx redirects: doing so would bypass the broker's SSRF dialer
	// and leak X-Buddy-Connector-Token to arbitrary redirect targets.
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	toolCache := cfg.ToolCache
	if toolCache == nil && cfg.Connectors != nil {
		if tc, ok := cfg.Connectors.(PlatformMCPToolCache); ok {
			toolCache = tc
		}
	}
	memStore := cfg.MemoryStore
	if memStore == nil && cfg.Store != nil {
		if ms, ok := cfg.Store.(PlatformMCPMemoryStore); ok {
			memStore = ms
		}
	}
	return &PlatformMCPHandler{
		store:           cfg.Store,
		connectors:      cfg.Connectors,
		connectorCaller: caller,
		scheduleWriter:  schedWriter,
		memoryStore:     memStore,
		toolCache:       toolCache,
		toolDiscoverer:  cfg.ToolDiscoverer,
		httpClient:      &httpClient,
		brokerBaseURL:   base,
		sessions:        newMCPSessionCache(mcpSessionCacheMaxEntries, mcpSessionCacheTTL),
	}
}

type platformMCPOuterCtxKey struct{}

func outerRequestContext(ctx context.Context) context.Context {
	if outer, ok := ctx.Value(platformMCPOuterCtxKey{}).(context.Context); ok && outer != nil {
		return outer
	}
	return ctx
}

// ServeHTTP handles requests strictly on POST /mcp and returns 404 for all other paths.
func (h *PlatformMCPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != PlatformMCPPath {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.store == nil {
		http.Error(w, "platform mcp unavailable", http.StatusServiceUnavailable)
		return
	}

	rawToken := strings.TrimSpace(r.Header.Get(HeaderPlatformMCPToken))
	if !strings.HasPrefix(rawToken, store.PlatformMCPTokenPrefix) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), platformMCPRequestTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, platformMCPOuterCtxKey{}, r.Context())

	capRow, err := h.store.VerifyPlatformMCPCapability(ctx, rawToken)
	if err != nil {
		if errors.Is(err, store.ErrPlatformMCPUnauthorized) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}

	// Strict HTTP hygiene checks.
	if strings.TrimSpace(r.Header.Get("Content-Encoding")) != "" {
		http.Error(w, "content-encoding is not supported", http.StatusUnsupportedMediaType)
		return
	}
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != providerJSONContentType {
		http.Error(w, "content-type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	if cs := strings.ToLower(strings.TrimSpace(params["charset"])); cs != "" && cs != "utf-8" {
		http.Error(w, "unsupported charset", http.StatusUnsupportedMediaType)
		return
	}

	body, err := readLimitedBody(r.Body, maxPlatformMCPBodyBytes)
	if err != nil {
		if errors.Is(err, errPlatformMCPTooLarge) {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "failed to read request body", http.StatusBadRequest)
		return
	}

	req, err := parseStrictJSONRPCRequest(body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	reqID := strings.TrimSpace(r.Header.Get("X-Request-Id"))
	h.dispatch(ctx, w, capRow, req, reqID)
}

type strictJSONRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  map[string]any  `json:"params,omitempty"`
}

func readLimitedBody(r io.Reader, limit int64) ([]byte, error) {
	if r == nil {
		return nil, errPlatformMCPInvalid
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errPlatformMCPTooLarge
	}
	return data, nil
}

func parseStrictJSONRPCRequest(raw []byte) (strictJSONRPCRequest, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return strictJSONRPCRequest{}, errPlatformMCPInvalid
	}
	if trimmed[0] == '[' {
		return strictJSONRPCRequest{}, errPlatformMCPBatch
	}
	if trimmed[0] != '{' {
		return strictJSONRPCRequest{}, errPlatformMCPInvalid
	}

	val, err := decodeStrictJSON(trimmed)
	if err != nil {
		return strictJSONRPCRequest{}, err
	}
	obj, ok := val.(map[string]any)
	if !ok {
		return strictJSONRPCRequest{}, errPlatformMCPInvalid
	}

	var out strictJSONRPCRequest
	if v, ok := obj["jsonrpc"].(string); ok {
		out.JSONRPC = v
	}
	if out.JSONRPC != "2.0" {
		return strictJSONRPCRequest{}, errPlatformMCPInvalid
	}
	method, ok := obj["method"].(string)
	if !ok || method == "" {
		return strictJSONRPCRequest{}, errPlatformMCPInvalid
	}
	out.Method = method
	if idVal, exists := obj["id"]; exists {
		encoded, err := json.Marshal(idVal)
		if err != nil {
			return strictJSONRPCRequest{}, errPlatformMCPInvalid
		}
		out.ID = encoded
	}
	if paramsVal, exists := obj["params"]; exists && paramsVal != nil {
		paramsObj, ok := paramsVal.(map[string]any)
		if !ok {
			return strictJSONRPCRequest{}, errPlatformMCPInvalid
		}
		out.Params = paramsObj
	}
	return out, nil
}

func decodeStrictJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	val, err := readStrictJSONValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errPlatformMCPInvalid
	}
	return val, nil
}

func readStrictJSONValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, errPlatformMCPInvalid
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	switch delim {
	case '{':
		obj := make(map[string]any)
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, errPlatformMCPInvalid
			}
			key, ok := keyTok.(string)
			if !ok {
				return nil, errPlatformMCPInvalid
			}
			if _, dup := obj[key]; dup {
				return nil, errPlatformMCPDupKey
			}
			val, err := readStrictJSONValue(dec)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim('}') {
			return nil, errPlatformMCPInvalid
		}
		return obj, nil
	case '[':
		arr := make([]any, 0)
		for dec.More() {
			val, err := readStrictJSONValue(dec)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim(']') {
			return nil, errPlatformMCPInvalid
		}
		return arr, nil
	default:
		return nil, errPlatformMCPInvalid
	}
}

func (h *PlatformMCPHandler) dispatch(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	req strictJSONRPCRequest,
	reqID string,
) {
	switch req.Method {
	case mcpMethodInitialize:
		requested, _ := req.Params["protocolVersion"].(string)
		negotiated := negotiatePlatformMCPProtocolVersion(requested)
		w.Header().Set("Mcp-Protocol-Version", negotiated)
		writeJSONRPCResult(w, req.ID, map[string]any{
			"protocolVersion": negotiated,
			"serverInfo": map[string]any{
				"name":    "buddy-platform",
				"version": "1.0",
			},
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
		})
	case mcpMethodNotificationsInitialized:
		w.WriteHeader(http.StatusAccepted)
	case "ping":
		writeJSONRPCResult(w, req.ID, map[string]any{})
	case "tools/list":
		writeJSONRPCResult(w, req.ID, map[string]any{
			"tools": h.authorizedTools(ctx, capRow),
		})
	case mcpMethodToolsCall:
		h.handleToolCall(ctx, w, capRow, req, reqID)
	default:
		writeJSONRPCError(w, req.ID, jsonRPCErrorMethodNotFound, "method not found")
	}
}

func checkAllowedKeys(args map[string]any, allowed ...string) error {
	for k := range args {
		found := false
		for _, a := range allowed {
			if k == a {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unexpected argument %q", k)
		}
	}
	return nil
}

func parseOptionalIntArg(args map[string]any, key string) (*int, error) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return nil, nil
	}
	switch n := raw.(type) {
	case json.Number:
		v, err := n.Int64()
		if err != nil {
			return nil, fmt.Errorf("%s must be an integer", key)
		}
		iv := int(v)
		return &iv, nil
	case float64:
		if n != float64(int(n)) {
			return nil, fmt.Errorf("%s must be an integer", key)
		}
		iv := int(n)
		return &iv, nil
	case int:
		iv := n
		return &iv, nil
	default:
		return nil, fmt.Errorf("%s must be an integer", key)
	}
}

func writeMCPToolResult(w http.ResponseWriter, id json.RawMessage, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		writeJSONRPCError(w, id, jsonRPCErrorInvalidRequest, "failed to encode result")
		return
	}
	writeJSONRPCResult(w, id, map[string]any{
		"content": []map[string]any{
			{
				"type": "text",
				"text": string(raw),
			},
		},
		"structuredContent": payload,
	})
}

func writeMCPToolError(w http.ResponseWriter, id json.RawMessage, message string) {
	writeJSONRPCResult(w, id, map[string]any{
		"isError": true,
		"content": []map[string]any{{
			"type": "text",
			"text": message,
		}},
	})
}

func writeJSONRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"result":  result,
	}
	if len(id) > 0 {
		resp["id"] = id
	}
	writeJSONResponse(w, http.StatusOK, resp)
}

func writeJSONRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	resp := map[string]any{
		"jsonrpc": "2.0",
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
	if len(id) > 0 {
		resp["id"] = id
	}
	writeJSONResponse(w, http.StatusOK, resp)
}

func writeJSONResponse(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", providerJSONContentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
