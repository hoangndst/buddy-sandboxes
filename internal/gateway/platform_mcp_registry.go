package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

func mcpToolAnnotations(readOnly, destructive, idempotent, openWorld bool) map[string]any {
	return map[string]any{
		"readOnlyHint":    readOnly,
		"destructiveHint": destructive,
		"idempotentHint":  idempotent,
		"openWorldHint":   openWorld,
	}
}

// PlatformMCPCapabilities describes which Platform MCP tools are active for an execution.
type PlatformMCPCapabilities struct {
	HasConnectorsRead bool
	HasCallConnector  bool
	HasSearchTools    bool
	HasCallTool       bool
	HasScheduleRead   bool
	HasScheduleWrite  bool
	HasMemoriesRead   bool
	HasMemoriesWrite  bool
}

type mcpExecEnv struct {
	h           *PlatformMCPHandler
	ctx         context.Context
	capRow      *store.PlatformMCPCapability
	boundLoaded bool
	bound       []resolvedBoundConnector
	boundErr    error
}

func newMCPExecEnv(h *PlatformMCPHandler, ctx context.Context, capRow *store.PlatformMCPCapability) *mcpExecEnv {
	return &mcpExecEnv{
		h:      h,
		ctx:    ctx,
		capRow: capRow,
	}
}

// boundConnectors loads and memoizes bound connectors once per request so tools/list
// and tool availability checks share a single ListBindings pass per target.
func (e *mcpExecEnv) boundConnectors() ([]resolvedBoundConnector, error) {
	if !e.boundLoaded {
		e.boundLoaded = true
		e.bound, e.boundErr = e.h.resolveBoundConnectors(e.ctx, e.capRow)
	}
	return e.bound, e.boundErr
}

func (e *mcpExecEnv) hasBoundKind(kind string) bool {
	entries, err := e.boundConnectors()
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.kind == kind {
			return true
		}
	}
	return false
}

func (e *mcpExecEnv) hasBoundHTTPConnector() bool {
	return e.hasBoundKind(connectors.KindHTTP)
}

func (e *mcpExecEnv) hasBoundMCPConnector() bool {
	return e.hasBoundKind(connectors.KindMCP)
}

type mcpToolRequest struct {
	handler *PlatformMCPHandler
	ctx     context.Context
	env     *mcpExecEnv
	capRow  *store.PlatformMCPCapability
	args    map[string]any
	xReqID  string
}

type mcpToolResult struct {
	payload       any
	toolErrMsg    string
	rpcErrCode    int
	rpcErrMsg     string
	auditTarget   string
	auditDecision string
	auditReason   string
}

func mcpAllowResult(targetID, reason string, payload any) mcpToolResult {
	return mcpToolResult{
		payload:       payload,
		auditTarget:   targetID,
		auditDecision: store.PlatformMCPDecisionAllow,
		auditReason:   reason,
	}
}

func mcpToolErrResult(targetID, reason, message string) mcpToolResult {
	return mcpToolResult{
		toolErrMsg:    message,
		auditTarget:   targetID,
		auditDecision: store.PlatformMCPDecisionError,
		auditReason:   reason,
	}
}

func mcpRPCErrorResult(targetID, decision, reason string, code int, message string) mcpToolResult {
	return mcpToolResult{
		rpcErrCode:    code,
		rpcErrMsg:     message,
		auditTarget:   targetID,
		auditDecision: decision,
		auditReason:   reason,
	}
}

type mcpTool struct {
	Name          string
	Description   string
	Annotations   map[string]any
	InputSchema   map[string]any
	RequiredScope string
	Available     func(h *PlatformMCPHandler, env *mcpExecEnv) bool
	Execute       func(r *mcpToolRequest) mcpToolResult
}

func (t mcpTool) schema() map[string]any {
	return map[string]any{
		"name":        t.Name,
		"description": t.Description,
		"annotations": t.Annotations,
		"inputSchema": t.InputSchema,
	}
}

func (t mcpTool) isAvailable(h *PlatformMCPHandler, env *mcpExecEnv) bool {
	return t.Available == nil || t.Available(h, env)
}

var platformMCPTools []mcpTool

func init() {
	platformMCPTools = []mcpTool{
		{
			Name:          "list_connectors",
			Description:   "List external connectors explicitly bound to this execution.",
			Annotations:   mcpToolAnnotations(true, false, true, false),
			RequiredScope: store.PlatformMCPScopeConnectorsRead,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind": map[string]any{
						"type": "string",
						"enum": []string{connectors.KindHTTP, connectors.KindMCP, connectors.KindGit},
					},
				},
				"additionalProperties": false,
			},
			Execute: execListConnectors,
		},
		{
			Name:          "describe_connector",
			Description:   "Return effective narrowed rules and proxy URL for a bound connector.",
			Annotations:   mcpToolAnnotations(true, false, true, false),
			RequiredScope: store.PlatformMCPScopeConnectorsRead,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug": map[string]any{
						"type": "string",
					},
				},
				"required":             []string{"slug"},
				"additionalProperties": false,
			},
			Execute: execDescribeConnector,
		},
		{
			Name:          toolCallConnector,
			Description:   "Call a bound HTTP connector through the gateway. Pass query parameters in query, never in path.",
			Annotations:   mcpToolAnnotations(false, true, false, true),
			RequiredScope: store.PlatformMCPScopeConnectorsRead,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.connectorCaller != nil && env.hasBoundHTTPConnector()
			},
			InputSchema: map[string]any{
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
			Execute: execCallConnector,
		},
		{
			Name:          toolSearchTools,
			Description:   "Search cached MCP tools across bound connectors and return their exact names and inputSchemas (or omit query to browse names). If truncated is true, check toolNames ({slug, name}) for the full list of matching tools before concluding a tool does not exist. Call call_tool with separate slug and bare tool name.",
			Annotations:   mcpToolAnnotations(true, false, true, false),
			RequiredScope: store.PlatformMCPScopeConnectorsRead,
			Available: func(_ *PlatformMCPHandler, env *mcpExecEnv) bool {
				return env.hasBoundMCPConnector()
			},
			InputSchema: map[string]any{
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
			Execute: execSearchTools,
		},
		{
			Name:          toolCallTool,
			Description:   "Execute a tool on a bound MCP connector through the gateway. Use search_tools first to discover exact tool names and arguments.",
			Annotations:   mcpToolAnnotations(false, true, false, true),
			RequiredScope: store.PlatformMCPScopeConnectorsRead,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.connectorCaller != nil && env.hasBoundMCPConnector()
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"slug": map[string]any{
						"type":        "string",
						"description": "Bound MCP connector slug.",
					},
					"tool": map[string]any{
						"type":        "string",
						"description": "Bare tool name returned by search_tools (never prefix with \"<slug>:\"; pass slug separately).",
					},
					"arguments": map[string]any{
						"type":        "object",
						"description": "JSON object of tool arguments matching the tool inputSchema (pass an object, not a JSON-encoded string).",
					},
				},
				"required":             []string{"slug", "tool"},
				"additionalProperties": false,
			},
			Execute: execCallTool,
		},
		{
			Name:          "list_schedules",
			Description:   "List recurring schedules owned by this user and agent in the current namespace.",
			Annotations:   mcpToolAnnotations(true, false, true, false),
			RequiredScope: store.PlatformMCPScopeSchedulesRead,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"includeSuspended": map[string]any{
						"type": "boolean",
					},
				},
				"additionalProperties": false,
			},
			Execute: execListSchedules,
		},
		{
			Name:          "get_schedule",
			Description:   "Get full details for a single schedule owned by this user and agent, including its prompt and nextRunLocal.",
			Annotations:   mcpToolAnnotations(true, false, true, false),
			RequiredScope: store.PlatformMCPScopeSchedulesRead,
			Available: func(h *PlatformMCPHandler, _ *mcpExecEnv) bool {
				return h.getScheduleReader() != nil
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string"},
				},
				"required":             []string{"id"},
				"additionalProperties": false,
			},
			Execute: execGetSchedule,
		},
		{
			Name:          "create_schedule",
			Description:   "Create a recurring schedule owned by this user and agent.",
			Annotations:   mcpToolAnnotations(false, false, false, false),
			RequiredScope: store.PlatformMCPScopeSchedulesWrite,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.scheduleWriter != nil && env != nil && env.capRow != nil && strings.TrimSpace(env.capRow.AgentID) != ""
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":                    map[string]any{"type": "string"},
					"cronExpr":                map[string]any{"type": "string", "description": "Cron expression evaluated in timezone (do not pre-convert to UTC)."},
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
			Execute: execCreateSchedule,
		},
		{
			Name:          "update_schedule",
			Description:   "Pause, resume, or update a schedule owned by this user and agent. Omit unchanged fields. Call get_schedule first if you need to read the current prompt.",
			Annotations:   mcpToolAnnotations(false, false, true, false),
			RequiredScope: store.PlatformMCPScopeSchedulesWrite,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.scheduleWriter != nil && env != nil && env.capRow != nil && strings.TrimSpace(env.capRow.AgentID) != ""
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":                      map[string]any{"type": "string"},
					"name":                    map[string]any{"type": "string"},
					"cronExpr":                map[string]any{"type": "string", "description": "Cron expression evaluated in timezone (do not pre-convert to UTC)."},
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
			Execute: execUpdateSchedule,
		},
		{
			Name:          "delete_schedule",
			Description:   "Delete a schedule owned by this user and agent.",
			Annotations:   mcpToolAnnotations(false, true, true, false),
			RequiredScope: store.PlatformMCPScopeSchedulesWrite,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.scheduleWriter != nil && env != nil && env.capRow != nil && strings.TrimSpace(env.capRow.AgentID) != ""
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string"},
				},
				"required":             []string{"id"},
				"additionalProperties": false,
			},
			Execute: execDeleteSchedule,
		},
		{
			Name:          toolListMemories,
			Description:   "List saved long-term memory keys and 1-line summaries for this agent. Supports optional scope, pinned, and kind filters.",
			Annotations:   mcpToolAnnotations(true, false, true, false),
			RequiredScope: store.PlatformMCPScopeMemoriesRead,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.memoryStore != nil && env != nil && env.capRow != nil && strings.TrimSpace(env.capRow.AgentID) != ""
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope":  map[string]any{"type": "string", "enum": []string{memoryScopeGlobal, memoryScopeWS}},
					"pinned": map[string]any{"type": "boolean"},
					"kind": map[string]any{
						"type": "string",
						"enum": []string{
							store.AgentMemoryKindUser,
							store.AgentMemoryKindConvention,
							store.AgentMemoryKindToolNote,
							store.AgentMemoryKindFact,
							store.AgentMemoryKindPreference,
							store.AgentMemoryKindTopic,
						},
					},
				},
				"additionalProperties": false,
			},
			Execute: execListMemories,
		},
		{
			Name:          toolGetMemory,
			Description:   "Read the full content of one saved memory by key.",
			Annotations:   mcpToolAnnotations(true, false, true, false),
			RequiredScope: store.PlatformMCPScopeMemoriesRead,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.memoryStore != nil && env != nil && env.capRow != nil && strings.TrimSpace(env.capRow.AgentID) != ""
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":   map[string]any{"type": "string"},
					"scope": map[string]any{"type": "string", "enum": []string{memoryScopeGlobal, memoryScopeWS}},
				},
				"required":             []string{"key"},
				"additionalProperties": false,
			},
			Execute: execGetMemory,
		},
		{
			Name:          toolSaveMemory,
			Description:   "Save or update a durable memory entry for this agent across threads. kind must be one of user, convention, tool_note, fact, preference, or topic (topic cannot be pinned). Caps: 2 KiB when pinned, 16 KiB when unpinned, 160-char summary. User-managed entries cannot be overwritten.",
			Annotations:   mcpToolAnnotations(false, false, true, false),
			RequiredScope: store.PlatformMCPScopeMemoriesWrite,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.memoryStore != nil && env != nil && env.capRow != nil && strings.TrimSpace(env.capRow.AgentID) != ""
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":     map[string]any{"type": "string", "description": "Slug-safe key matching ^[a-z0-9][a-z0-9_-]{0,127}$"},
					"content": map[string]any{"type": "string", "description": "Durable memory content (max 2 KiB if pinned, 16 KiB otherwise)"},
					"summary": map[string]any{"type": "string", "description": "Optional 1-line index summary stating what the note covers and when to read it (max 160 chars)"},
					"kind": map[string]any{
						"type":        "string",
						"description": "Memory category (defaults to fact when pinned, topic when unpinned; topic cannot be pinned).",
						"enum": []string{
							store.AgentMemoryKindUser,
							store.AgentMemoryKindConvention,
							store.AgentMemoryKindToolNote,
							store.AgentMemoryKindFact,
							store.AgentMemoryKindPreference,
							store.AgentMemoryKindTopic,
						},
					},
					"pinned": map[string]any{"type": "boolean", "description": "Always include full content in system prompt (default false)"},
					"scope":  map[string]any{"type": "string", "enum": []string{memoryScopeGlobal, memoryScopeWS}},
				},
				"required":             []string{"key", "content"},
				"additionalProperties": false,
			},
			Execute: execSaveMemory,
		},
		{
			Name:          toolDeleteMemory,
			Description:   "Delete a saved memory for this agent by key. User-managed entries cannot be deleted.",
			Annotations:   mcpToolAnnotations(false, true, true, false),
			RequiredScope: store.PlatformMCPScopeMemoriesWrite,
			Available: func(h *PlatformMCPHandler, env *mcpExecEnv) bool {
				return h.memoryStore != nil && env != nil && env.capRow != nil && strings.TrimSpace(env.capRow.AgentID) != ""
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":   map[string]any{"type": "string"},
					"scope": map[string]any{"type": "string", "enum": []string{memoryScopeGlobal, memoryScopeWS}},
				},
				"required":             []string{"key"},
				"additionalProperties": false,
			},
			Execute: execDeleteMemory,
		},
	}
}

func lookupPlatformMCPTool(name string) (mcpTool, bool) {
	for _, t := range platformMCPTools {
		if t.Name == name {
			return t, true
		}
	}
	return mcpTool{}, false
}

func (h *PlatformMCPHandler) activeCapabilities(capRow *store.PlatformMCPCapability, env *mcpExecEnv) PlatformMCPCapabilities {
	var caps PlatformMCPCapabilities
	for _, t := range platformMCPTools {
		if !capRow.HasScope(t.RequiredScope) || !t.isAvailable(h, env) {
			continue
		}
		switch t.Name {
		case "list_connectors":
			caps.HasConnectorsRead = true
		case toolCallConnector:
			caps.HasCallConnector = true
		case toolSearchTools:
			caps.HasSearchTools = true
		case toolCallTool:
			caps.HasCallTool = true
		case "list_schedules":
			caps.HasScheduleRead = true
		case "create_schedule":
			caps.HasScheduleWrite = true
		case toolListMemories:
			caps.HasMemoriesRead = true
		case toolSaveMemory:
			caps.HasMemoriesWrite = true
		}
	}
	return caps
}

func (h *PlatformMCPHandler) authorizedTools(ctx context.Context, capRow *store.PlatformMCPCapability) []map[string]any {
	env := newMCPExecEnv(h, ctx, capRow)
	tools := make([]map[string]any, 0, len(platformMCPTools))
	for _, t := range platformMCPTools {
		if !capRow.HasScope(t.RequiredScope) || !t.isAvailable(h, env) {
			continue
		}
		tools = append(tools, t.schema())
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

	env := newMCPExecEnv(h, ctx, capRow)
	toolCtx, toolSpan := otel.Tracer("buddy-api").Start(ctx, telemetry.SpanToolExecute,
		trace.WithAttributes(
			attribute.String(telemetry.AttrGenAIOperationName, "execute_tool"),
			attribute.String("gen_ai.tool.name", toolName),
			attribute.String(telemetry.AttrNamespace, capRow.Namespace),
			attribute.String(telemetry.AttrSandboxName, capRow.SandboxName),
		),
	)
	var res mcpToolResult
	tool, found := lookupPlatformMCPTool(toolName)
	switch {
	case !found:
		res = mcpRPCErrorResult(toolName, store.PlatformMCPDecisionDeny, "unknown_tool", jsonRPCErrorMethodNotFound, "unknown tool")
	case !capRow.HasScope(tool.RequiredScope):
		res = mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "scope_denied", jsonRPCErrorForbidden, fmt.Sprintf("scope %s required", tool.RequiredScope))
	case !tool.isAvailable(h, env):
		res = mcpRPCErrorResult("", store.PlatformMCPDecisionDeny, "tool_unavailable", jsonRPCErrorMethodNotFound, fmt.Sprintf("%s unavailable", tool.Name))
	default:
		res = tool.Execute(&mcpToolRequest{
			handler: h,
			ctx:     toolCtx,
			env:     env,
			capRow:  capRow,
			args:    args,
			xReqID:  reqID,
		})
	}
	var toolErr error
	if res.auditDecision != store.PlatformMCPDecisionAllow || res.rpcErrCode != 0 || res.toolErrMsg != "" {
		msg := res.toolErrMsg
		if msg == "" {
			msg = res.auditReason
		}
		toolErr = errors.New(msg)
	}
	toolSpan.End()
	toolDur := time.Since(start)
	telemetry.RecordToolExecution("platform_mcp", toolName, toolDur, toolErr)
	telemetry.RecordExecutionToolDuration(capRow.ExecutionID, toolDur)

	// Single guaranteed audit write using a detached context so cancellations do not drop audit events.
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
		TargetID:         res.auditTarget,
		Decision:         res.auditDecision,
		Reason:           res.auditReason,
		LatencyMS:        int(time.Since(start).Milliseconds()),
		RequestID:        reqID,
	})
	if err != nil {
		http.Error(w, "audit log unavailable", http.StatusServiceUnavailable)
		return
	}

	if res.rpcErrCode != 0 {
		writeJSONRPCError(w, req.ID, res.rpcErrCode, res.rpcErrMsg)
		return
	}
	if res.toolErrMsg != "" {
		writeMCPToolError(w, req.ID, res.toolErrMsg)
		return
	}
	writeMCPToolResult(w, req.ID, res.payload)
}
