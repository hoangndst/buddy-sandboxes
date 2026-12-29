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
	"unicode"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	// HeaderPlatformMCPToken is the sole authentication header accepted on the internal Platform MCP listener.
	HeaderPlatformMCPToken = "X-Buddy-Platform-MCP-Token"

	// PlatformMCPPath is the sole HTTP path served on the internal Platform MCP listener.
	PlatformMCPPath = "/mcp"

	toolCallConnector = "call_connector"
	defaultTimezone   = "UTC"

	// PlatformMCPProtocolVersion is the default MCP protocol version returned by initialize.
	PlatformMCPProtocolVersion = "2025-03-26"

	maxPlatformMCPBodyBytes        = 1 << 20 // 1 MiB
	maxConnectorsIndexBytes        = 4096    // 4 KiB
	maxConnectorIndexDescChars     = 120
	maxCallConnectorResponseBytes  = 32 << 10 // 32 KiB
	callConnectorCapTTL            = 30 * time.Second
	callConnectorTimeout           = 30 * time.Second
	callConnectorRevokeTimeout     = 5 * time.Second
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
// so call_connector routes strictly through the connector gateway.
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

// PlatformMCPHandlerConfig configures the internal Platform MCP HTTP handler.
type PlatformMCPHandlerConfig struct {
	Store           PlatformMCPStore
	Connectors      PlatformMCPConnectorReader
	ConnectorCaller PlatformMCPConnectorCaller
	ScheduleWriter  PlatformMCPScheduleWriter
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
	toolCache       PlatformMCPToolCache
	toolDiscoverer  PlatformMCPToolDiscoverer
	httpClient      *http.Client
	brokerBaseURL   string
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
	return &PlatformMCPHandler{
		store:           cfg.Store,
		connectors:      cfg.Connectors,
		connectorCaller: caller,
		scheduleWriter:  schedWriter,
		toolCache:       toolCache,
		toolDiscoverer:  cfg.ToolDiscoverer,
		httpClient:      &httpClient,
		brokerBaseURL:   base,
	}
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
	case "initialize":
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
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "ping":
		writeJSONRPCResult(w, req.ID, map[string]any{})
	case "tools/list":
		writeJSONRPCResult(w, req.ID, map[string]any{
			"tools": h.authorizedTools(ctx, capRow),
		})
	case "tools/call":
		h.handleToolCall(ctx, w, capRow, req, reqID)
	default:
		writeJSONRPCError(w, req.ID, jsonRPCErrorMethodNotFound, "method not found")
	}
}

func mcpToolAnnotations(readOnly, destructive, idempotent, openWorld bool) map[string]any {
	return map[string]any{
		"readOnlyHint":    readOnly,
		"destructiveHint": destructive,
		"idempotentHint":  idempotent,
		"openWorldHint":   openWorld,
	}
}

func (h *PlatformMCPHandler) hasBoundHTTPConnector(ctx context.Context, capRow *store.PlatformMCPCapability) bool {
	entries, err := h.resolveBoundConnectors(ctx, capRow)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.kind == connectors.KindHTTP {
			return true
		}
	}
	return false
}

func (h *PlatformMCPHandler) authorizedTools(ctx context.Context, capRow *store.PlatformMCPCapability) []map[string]any {
	tools := make([]map[string]any, 0, 7)
	if capRow.HasScope(store.PlatformMCPScopeConnectorsRead) {
		tools = append(tools,
			map[string]any{
				"name":        "list_connectors",
				"description": "List external connectors explicitly bound to this execution.",
				"annotations": mcpToolAnnotations(true, false, true, false),
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"kind": map[string]any{
							"type": "string",
							"enum": []string{connectors.KindHTTP, connectors.KindMCP, connectors.KindGit},
						},
					},
					"additionalProperties": false,
				},
			},
			map[string]any{
				"name":        "describe_connector",
				"description": "Return effective narrowed rules and proxy URL for a bound connector.",
				"annotations": mcpToolAnnotations(true, false, true, false),
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"slug": map[string]any{
							"type": "string",
						},
					},
					"required":             []string{"slug"},
					"additionalProperties": false,
				},
			},
		)
		if h.connectorCaller != nil && h.hasBoundHTTPConnector(ctx, capRow) {
			tools = append(tools, map[string]any{
				"name":        toolCallConnector,
				"description": "Call a bound HTTP connector through the gateway.",
				"annotations": mcpToolAnnotations(false, true, false, true),
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"slug":   map[string]any{"type": "string"},
						"method": map[string]any{"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE"}},
						"path":   map[string]any{"type": "string"},
						"query":  map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
						"body": map[string]any{
							"description": "JSON request body (pass a structured object or array, not a JSON-encoded string).",
						},
					},
					"required":             []string{"slug", "method", "path"},
					"additionalProperties": false,
				},
			})
		}
		if h.hasBoundMCPConnector(ctx, capRow) {
			tools = append(tools,
				map[string]any{
					"name":        toolSearchTools,
					"description": "Search cached MCP tools across bound connectors and return their exact names and inputSchemas (or omit query to browse names). Call call_tool to execute a returned tool.",
					"annotations": mcpToolAnnotations(true, false, true, false),
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"query": map[string]any{
								"type":        "string",
								"description": "Keywords or tool name to search (e.g. 'list postgres databases'). Omit to browse tool names.",
							},
							"slug": map[string]any{
								"type":        "string",
								"description": "Optional bound MCP connector slug to restrict search or browse.",
							},
							"limit": map[string]any{
								"type":    "integer",
								"minimum": 1,
								"maximum": searchToolsMaxLimit,
							},
							"includeSchema": map[string]any{
								"type":        "boolean",
								"description": "Include inputSchema for each returned tool (default true when query is set, false when browsing).",
							},
						},
						"additionalProperties": false,
					},
				},
			)
			if h.connectorCaller != nil {
				tools = append(tools, map[string]any{
					"name":        toolCallTool,
					"description": "Execute a tool on a bound MCP connector through the gateway. Use search_tools first to discover exact tool names and arguments.",
					"annotations": mcpToolAnnotations(false, true, false, true),
					"inputSchema": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"slug": map[string]any{
								"type":        "string",
								"description": "Bound MCP connector slug.",
							},
							"tool": map[string]any{
								"type":        "string",
								"description": "Exact tool name returned by search_tools.",
							},
							"arguments": map[string]any{
								"type":        "object",
								"description": "JSON object of tool arguments matching the tool inputSchema (pass an object, not a JSON-encoded string).",
							},
						},
						"required":             []string{"slug", "tool"},
						"additionalProperties": false,
					},
				})
			}
		}
	}
	if capRow.HasScope(store.PlatformMCPScopeSchedulesRead) {
		tools = append(tools, map[string]any{
			"name":        "list_schedules",
			"description": "List recurring schedules owned by this user and agent in the current namespace.",
			"annotations": mcpToolAnnotations(true, false, true, false),
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"includeSuspended": map[string]any{
						"type": "boolean",
					},
				},
				"additionalProperties": false,
			},
		})
	}
	if h.scheduleWriter != nil && capRow.HasScope(store.PlatformMCPScopeSchedulesWrite) {
		tools = append(tools,
			map[string]any{
				"name":        "create_schedule",
				"description": "Create a recurring schedule owned by this user and agent.",
				"annotations": mcpToolAnnotations(false, false, false, false),
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name":                    map[string]any{"type": "string"},
						"cronExpr":                map[string]any{"type": "string"},
						"timezone":                map[string]any{"type": "string"},
						"prompt":                  map[string]any{"type": "string"},
						"concurrencyPolicy":       map[string]any{"type": "string", "enum": []string{store.ConcurrencyAllow, store.ConcurrencyForbid, store.ConcurrencyReplace}},
						"suspended":               map[string]any{"type": "boolean"},
						"useCurrentThread":        map[string]any{"type": "boolean", "description": "Bind scheduled runs to the current thread."},
						"preWakeSeconds":          map[string]any{"type": "integer", "minimum": 0, "maximum": store.MaxPreWakeSeconds},
						"startingDeadlineSeconds": map[string]any{"type": "integer", "minimum": 1},
					},
					"required":             []string{"name", "cronExpr", "prompt"},
					"additionalProperties": false,
				},
			},
			map[string]any{
				"name":        "update_schedule",
				"description": "Pause, resume, or update a schedule owned by this user and agent.",
				"annotations": mcpToolAnnotations(false, false, true, false),
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":                      map[string]any{"type": "string"},
						"name":                    map[string]any{"type": "string"},
						"cronExpr":                map[string]any{"type": "string"},
						"timezone":                map[string]any{"type": "string"},
						"prompt":                  map[string]any{"type": "string"},
						"concurrencyPolicy":       map[string]any{"type": "string", "enum": []string{store.ConcurrencyAllow, store.ConcurrencyForbid, store.ConcurrencyReplace}},
						"suspended":               map[string]any{"type": "boolean"},
						"preWakeSeconds":          map[string]any{"type": "integer", "minimum": 0, "maximum": store.MaxPreWakeSeconds},
						"startingDeadlineSeconds": map[string]any{"type": "integer", "minimum": 1},
					},
					"required":             []string{"id"},
					"additionalProperties": false,
				},
			},
			map[string]any{
				"name":        "delete_schedule",
				"description": "Delete a schedule owned by this user and agent.",
				"annotations": mcpToolAnnotations(false, true, true, false),
				"inputSchema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id": map[string]any{"type": "string"},
					},
					"required":             []string{"id"},
					"additionalProperties": false,
				},
			},
		)
	}
	return tools
}

func (h *PlatformMCPHandler) handleToolCall(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	req strictJSONRPCRequest,
	reqID string,
) {
	start := time.Now()
	if req.Params == nil {
		writeJSONRPCError(w, req.ID, jsonRPCErrorInvalidParams, "params object is required")
		return
	}
	toolName, ok := req.Params["name"].(string)
	if !ok || strings.TrimSpace(toolName) == "" {
		writeJSONRPCError(w, req.ID, jsonRPCErrorInvalidParams, "params.name must be a non-empty string")
		return
	}
	toolName = strings.TrimSpace(toolName)
	var args map[string]any
	if rawArgs, exists := req.Params["arguments"]; exists && rawArgs != nil {
		argsObj, ok := rawArgs.(map[string]any)
		if !ok {
			writeJSONRPCError(w, req.ID, jsonRPCErrorInvalidParams, "params.arguments must be an object")
			return
		}
		args = argsObj
	} else {
		args = map[string]any{}
	}

	writeAudit := func(targetID, decision, reason string) bool {
		auditCtx, cancel := context.WithTimeout(outerRequestContext(ctx), platformMCPRequestTimeout)
		defer cancel()
		err := h.store.InsertPlatformMCPAuditEvent(auditCtx, store.PlatformMCPAuditEvent{
			Namespace:        capRow.Namespace,
			CapabilityID:     capRow.ID,
			UserID:           capRow.UserID,
			ExecutionID:      capRow.ExecutionID,
			TaskID:           capRow.TaskID,
			AgentID:          capRow.AgentID,
			ThreadID:         capRow.ThreadID,
			ParentScheduleID: capRow.ParentScheduleID,
			SandboxName:      capRow.SandboxName,
			ToolName:         toolName,
			TargetID:         targetID,
			Decision:         decision,
			Reason:           reason,
			LatencyMS:        int(time.Since(start).Milliseconds()),
			RequestID:        reqID,
		})
		if err != nil {
			http.Error(w, "audit log unavailable", http.StatusServiceUnavailable)
			return false
		}
		return true
	}

	switch toolName {
	case "list_connectors":
		h.callListConnectors(ctx, w, capRow, req.ID, args, writeAudit)
	case "describe_connector":
		h.callDescribeConnector(ctx, w, capRow, req.ID, args, writeAudit)
	case toolCallConnector:
		h.callCallConnector(ctx, w, capRow, req.ID, args, writeAudit)
	case toolSearchTools:
		h.callSearchTools(ctx, w, capRow, req.ID, args, writeAudit)
	case toolCallTool:
		h.callCallTool(ctx, w, capRow, req.ID, args, reqID, writeAudit)
	case "list_schedules":
		h.callListSchedules(ctx, w, capRow, req.ID, args, writeAudit)
	case "create_schedule":
		h.callCreateSchedule(ctx, w, capRow, req.ID, args, writeAudit)
	case "update_schedule":
		h.callUpdateSchedule(ctx, w, capRow, req.ID, args, writeAudit)
	case "delete_schedule":
		h.callDeleteSchedule(ctx, w, capRow, req.ID, args, writeAudit)
	default:
		if writeAudit(toolName, store.PlatformMCPDecisionDeny, "unknown_tool") {
			writeJSONRPCError(w, req.ID, jsonRPCErrorMethodNotFound, "unknown tool")
		}
	}
}

type platformMCPAuditFn func(targetID, decision, reason string) bool

func (h *PlatformMCPHandler) callListConnectors(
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
	kindFilter, err := parseListConnectorsArgs(args)
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	entries, err := h.resolveBoundConnectors(ctx, capRow)
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionError, "connector_lookup_failed") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidRequest, "failed to load connectors")
		}
		return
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
			ProxyURL:    h.connectorProxyURL(entry.kind, entry.connector.Slug),
			Enabled:     entry.connector.Enabled,
		})
	}
	if writeAudit("", store.PlatformMCPDecisionAllow, "") {
		writeMCPToolResult(w, reqID, map[string]any{"connectors": items})
	}
}

func (h *PlatformMCPHandler) callDescribeConnector(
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
	slug, err := parseDescribeConnectorArgs(args)
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	entries, err := h.resolveBoundConnectors(ctx, capRow)
	if err != nil {
		if writeAudit(slug, store.PlatformMCPDecisionError, "connector_lookup_failed") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidRequest, "failed to load connectors")
		}
		return
	}
	var matched *resolvedBoundConnector
	for i := range entries {
		if entries[i].connector.Slug == slug {
			matched = &entries[i]
			break
		}
	}
	if matched == nil {
		if writeAudit(slug, store.PlatformMCPDecisionDeny, "connector_not_bound") {
			writeJSONRPCError(w, reqID, jsonRPCErrorNotFoundOrNotBound, "connector not found or not bound")
		}
		return
	}
	detail := h.buildConnectorDetail(*matched)
	if writeAudit(matched.connector.Slug, store.PlatformMCPDecisionAllow, "") {
		writeMCPToolResult(w, reqID, detail)
	}
}

func (h *PlatformMCPHandler) callListSchedules(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	reqID json.RawMessage,
	args map[string]any,
	writeAudit platformMCPAuditFn,
) {
	if !capRow.HasScope(store.PlatformMCPScopeSchedulesRead) {
		if writeAudit("", store.PlatformMCPDecisionDeny, "scope_denied") {
			writeJSONRPCError(w, reqID, jsonRPCErrorForbidden, "scope schedules:read required")
		}
		return
	}
	includeSuspended, err := parseListSchedulesArgs(args)
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	schedules, err := h.store.ListSchedulesForCapability(
		ctx,
		capRow.Namespace,
		capRow.UserID,
		capRow.AgentID,
		includeSuspended,
		defaultPlatformMCPScheduleCap,
	)
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionError, "schedule_lookup_failed") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidRequest, "failed to load schedules")
		}
		return
	}
	if schedules == nil {
		schedules = []store.PlatformMCPScheduleSummary{}
	}
	if writeAudit("", store.PlatformMCPDecisionAllow, "") {
		writeMCPToolResult(w, reqID, map[string]any{"schedules": schedules})
	}
}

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

const platformMCPAuthTypeNone = "none"

func (h *PlatformMCPHandler) buildConnectorDetail(rc resolvedBoundConnector) platformMCPConnectorDetail {
	authType := platformMCPAuthTypeNone
	if strings.TrimSpace(rc.connector.CredentialID) != "" {
		authType = "managed"
	}
	proxyURL := h.connectorProxyURL(rc.kind, rc.connector.Slug)
	effectiveRules := []connectors.Rule{}
	effectiveTools := []connectors.ToolRule{}
	usageHint := fmt.Sprintf("Send HTTP requests to %s with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.", proxyURL)
	switch rc.kind {
	case connectors.KindMCP:
		effectiveTools = narrowToolRules(rc.connector.AllowedTools, rc.bindings)
		usageHint = fmt.Sprintf("Send MCP JSON-RPC requests to %s with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.", proxyURL)
	case connectors.KindGit:
		effectiveRules = narrowHTTPRules(rc.connector.Rules, rc.bindings)
		usageHint = fmt.Sprintf("Run Git smart-HTTP operations against %s/<owner>/<repo>.git with header X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN.", proxyURL)
	default:
		effectiveRules = narrowHTTPRules(rc.connector.Rules, rc.bindings)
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

func parseListConnectorsArgs(args map[string]any) (string, error) {
	for k := range args {
		if k != "kind" {
			return "", fmt.Errorf("unknown parameter %q", k)
		}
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
	for k := range args {
		if k != "slug" {
			return "", fmt.Errorf("unknown parameter %q", k)
		}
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

func parseListSchedulesArgs(args map[string]any) (bool, error) {
	for k := range args {
		if k != "includeSuspended" {
			return false, fmt.Errorf("unknown parameter %q", k)
		}
	}
	raw, ok := args["includeSuspended"]
	if !ok || raw == nil {
		return true, nil
	}
	v, ok := raw.(bool)
	if !ok {
		return false, fmt.Errorf("includeSuspended must be a boolean")
	}
	return v, nil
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

// ConnectorIndexEntry is a secret-free summary written into <buddy_connectors> and /run/buddy/connectors.json.
type ConnectorIndexEntry struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"displayName,omitempty"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"`
	ProxyURL    string `json:"proxyUrl"`
	Lazy        bool   `json:"lazy,omitempty"`
}

func sanitizeConnectorIndexText(s string, maxChars int) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || unicode.IsControl(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		switch r {
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
		lastSpace = r == ' '
	}
	out := strings.TrimSpace(b.String())
	if maxChars > 0 {
		runes := []rune(out)
		if len(runes) > maxChars {
			out = strings.TrimSpace(string(runes[:maxChars])) + "..."
		}
	}
	return out
}

// RenderBuddyConnectorsIndex renders the compact <buddy_connectors> startup block (max 4 KiB).
// Returns nil when entries is empty.
func RenderBuddyConnectorsIndex(entries []ConnectorIndexEntry) []byte {
	if len(entries) == 0 {
		return nil
	}
	const (
		header   = "<buddy_connectors>\nBound external connectors (authenticated via BUDDY_BROKER_TOKEN):\n"
		lazyHint = "For lazy mcp connectors, use buddy-platform search_tools to discover schemas and call_tool to execute them.\n"
		httpHint = "For http connectors without call_connector, use bash + curl (not webfetch) with header -H \"X-Buddy-Connector-Token: $BUDDY_BROKER_TOKEN\" (never print the token).\n"
		footer   = "Use platform MCP tools (list_connectors, describe_connector, list_schedules) when available for effective rules and schedule inspection.\n</buddy_connectors>"
		trunc    = "- ... (truncated; call list_connectors for full list)\n"
	)
	hasHTTP := false
	hasLazyMCP := false
	for _, e := range entries {
		if e.Kind == "" || e.Kind == connectors.KindHTTP {
			hasHTTP = true
		}
		if e.Kind == connectors.KindMCP && e.Lazy {
			hasLazyMCP = true
		}
	}
	tail := footer
	if hasHTTP {
		tail = httpHint + tail
	}
	if hasLazyMCP {
		tail = lazyHint + tail
	}
	var b strings.Builder
	b.WriteString(header)
	budget := maxConnectorsIndexBytes - len(tail) - len(trunc)
	for _, e := range entries {
		kind := e.Kind
		if kind == "" {
			kind = connectors.KindHTTP
		}
		label := sanitizeConnectorIndexText(e.Description, maxConnectorIndexDescChars)
		if label == "" {
			label = sanitizeConnectorIndexText(e.DisplayName, maxConnectorIndexDescChars)
		}
		var line string
		if kind == connectors.KindMCP && e.Lazy {
			if label != "" {
				line = fmt.Sprintf("- %s (mcp, lazy): %s\n", e.Slug, label)
			} else {
				line = fmt.Sprintf("- %s (mcp, lazy)\n", e.Slug)
			}
		} else {
			urlPart := "$BUDDY_BROKER_URL/c/" + e.Slug
			switch kind {
			case connectors.KindMCP:
				urlPart = "$BUDDY_BROKER_URL/mcp/" + e.Slug
			case connectors.KindGit:
				urlPart = "$BUDDY_BROKER_URL/git/" + e.Slug
			}
			if label != "" {
				line = fmt.Sprintf("- %s (%s): %s | url=%s\n", e.Slug, kind, label, urlPart)
			} else {
				line = fmt.Sprintf("- %s (%s) | url=%s\n", e.Slug, kind, urlPart)
			}
		}
		if b.Len()+len(line) > budget {
			b.WriteString(trunc)
			break
		}
		b.WriteString(line)
	}
	b.WriteString(tail)
	return []byte(b.String())
}

// AppendBuddyConnectorsIndex appends <buddy_connectors> to systemPromptText without altering SessionFingerprint.
func AppendBuddyConnectorsIndex(systemPromptText []byte, entries []ConnectorIndexEntry) []byte {
	block := RenderBuddyConnectorsIndex(entries)
	if len(block) == 0 {
		return systemPromptText
	}
	trimmed := bytes.TrimRight(systemPromptText, "\n")
	if len(trimmed) == 0 {
		return block
	}
	out := make([]byte, 0, len(trimmed)+2+len(block))
	out = append(out, trimmed...)
	out = append(out, '\n', '\n')
	out = append(out, block...)
	return out
}
