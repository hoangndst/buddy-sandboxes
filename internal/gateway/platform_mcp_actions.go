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
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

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

type platformMCPOuterCtxKey struct{}

func outerRequestContext(ctx context.Context) context.Context {
	if outer, ok := ctx.Value(platformMCPOuterCtxKey{}).(context.Context); ok && outer != nil {
		return outer
	}
	return ctx
}

func (h *PlatformMCPHandler) executeCallConnectorHTTP(
	ctx context.Context,
	w http.ResponseWriter,
	reqID json.RawMessage,
	parsed callConnectorArgs,
	rawToken string,
	writeAudit platformMCPAuditFn,
) {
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
		if writeAudit(parsed.slug, store.PlatformMCPDecisionError, "request_build_failed") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, "failed to build request")
		}
		return
	}
	httpReq.Header.Set("X-Buddy-Connector-Token", rawToken)
	if len(parsed.body) > 0 {
		httpReq.Header.Set("Content-Type", "application/json")
	}

	resp, err := h.httpClient.Do(httpReq)
	if err != nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionError, "upstream_request_failed") {
			writeMCPToolError(w, reqID, "connector request failed")
		}
		return
	}
	defer func() { _ = resp.Body.Close() }()

	contentType := resp.Header.Get("Content-Type")
	if isBinaryContentType(contentType) {
		n, _ := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		if writeAudit(parsed.slug, store.PlatformMCPDecisionAllow, "") {
			writeMCPToolResult(w, reqID, map[string]any{
				"status":      resp.StatusCode,
				"contentType": contentType,
				"binary":      true,
				"sizeBytes":   n,
			})
		}
		return
	}

	limited, err := io.ReadAll(io.LimitReader(resp.Body, maxCallConnectorResponseBytes+1))
	if err != nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionError, "response_read_failed") {
			writeMCPToolError(w, reqID, "failed to read connector response")
		}
		return
	}
	truncated := len(limited) > maxCallConnectorResponseBytes
	if truncated {
		limited = limited[:maxCallConnectorResponseBytes]
	}
	result := map[string]any{
		"status":      resp.StatusCode,
		"contentType": contentType,
		"body":        string(limited),
		"truncated":   truncated,
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if loc := resp.Header.Get("Location"); loc != "" {
			result["location"] = loc
		}
	}
	if writeAudit(parsed.slug, store.PlatformMCPDecisionAllow, "") {
		writeMCPToolResult(w, reqID, result)
	}
}

func (h *PlatformMCPHandler) callCallConnector(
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
	if h.connectorCaller == nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "call_connector_unavailable") {
			writeJSONRPCError(w, reqID, jsonRPCErrorMethodNotFound, "call_connector unavailable")
		}
		return
	}
	parsed, err := parseCallConnectorArgs(args)
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	entries, err := h.resolveBoundConnectors(ctx, capRow)
	if err != nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionError, "connector_lookup_failed") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidRequest, "failed to load connectors")
		}
		return
	}
	var matched *resolvedBoundConnector
	for i := range entries {
		if entries[i].connector.Slug == parsed.slug {
			matched = &entries[i]
			break
		}
	}
	if matched == nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionDeny, "connector_not_bound") {
			writeJSONRPCError(w, reqID, jsonRPCErrorNotFoundOrNotBound, "connector not found or not bound")
		}
		return
	}
	if matched.kind != connectors.KindHTTP {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionDeny, "connector_not_http") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, "call_connector supports only http connectors")
		}
		return
	}

	rawToken, issued, err := h.connectorCaller.IssueCapability(ctx, connectors.IssueCapabilityInput{
		Namespace:    capRow.Namespace,
		SandboxName:  capRow.SandboxName,
		CreationID:   capRow.CreationID,
		TaskID:       capRow.TaskID,
		ExecutionID:  capRow.ExecutionID,
		AgentID:      capRow.AgentID,
		ThreadID:     capRow.ThreadID,
		ConnectorIDs: []string{matched.connector.ID},
		ExpiresAt:    time.Now().UTC().Add(callConnectorCapTTL),
	})
	if err != nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionError, "capability_issue_failed") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidRequest, "failed to issue connector capability")
		}
		return
	}
	defer func() {
		revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callConnectorRevokeTimeout)
		defer cancel()
		_ = h.connectorCaller.RevokeCapability(revokeCtx, issued.TokenHash)
	}()
	if err := h.connectorCaller.ActivateCapability(ctx, issued.TokenHash, capRow.SandboxUID); err != nil {
		if writeAudit(parsed.slug, store.PlatformMCPDecisionError, "capability_activate_failed") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidRequest, "failed to activate connector capability")
		}
		return
	}
	h.executeCallConnectorHTTP(ctx, w, reqID, parsed, rawToken, writeAudit)
}

func (h *PlatformMCPHandler) ensureScheduleWriteAllowed(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	reqID json.RawMessage,
	targetID string,
	writeAudit platformMCPAuditFn,
) bool {
	if !capRow.HasScope(store.PlatformMCPScopeSchedulesWrite) {
		if writeAudit(targetID, store.PlatformMCPDecisionDeny, "scope_denied") {
			writeJSONRPCError(w, reqID, jsonRPCErrorForbidden, "scope schedules:write required")
		}
		return false
	}
	if h.scheduleWriter == nil {
		if writeAudit(targetID, store.PlatformMCPDecisionDeny, "schedule_writer_unavailable") {
			writeJSONRPCError(w, reqID, jsonRPCErrorMethodNotFound, "schedule write tools unavailable")
		}
		return false
	}
	if strings.TrimSpace(capRow.AgentID) == "" {
		if writeAudit(targetID, store.PlatformMCPDecisionDeny, "agent_scope_required") {
			writeJSONRPCError(w, reqID, jsonRPCErrorForbidden, "agent-scoped capability required for schedule mutations")
		}
		return false
	}
	if err := h.scheduleWriter.ConsumePlatformMCPMutation(ctx, capRow.ID); err != nil {
		if errors.Is(err, store.ErrPlatformMCPMutationLimit) {
			if writeAudit(targetID, store.PlatformMCPDecisionDeny, "mutation_limit_exceeded") {
				writeJSONRPCError(w, reqID, jsonRPCErrorRateLimited, "mutation limit exceeded for this execution")
			}
			return false
		}
		if writeAudit(targetID, store.PlatformMCPDecisionError, "mutation_budget_failed") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidRequest, "failed to verify mutation budget")
		}
		return false
	}
	return true
}

func scheduleOwnedByCapability(s *store.Schedule, capRow *store.PlatformMCPCapability) bool {
	if s == nil || capRow == nil {
		return false
	}
	if s.Namespace != capRow.Namespace {
		return false
	}
	if s.UserID == nil || *s.UserID != capRow.UserID {
		return false
	}
	return strings.TrimSpace(capRow.AgentID) != "" && s.AgentID == capRow.AgentID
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

func (h *PlatformMCPHandler) callCreateSchedule(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	reqID json.RawMessage,
	args map[string]any,
	writeAudit platformMCPAuditFn,
) {
	if err := checkAllowedKeys(args, "name", "cronExpr", "timezone", "prompt", "concurrencyPolicy", "suspended", "useCurrentThread", "preWakeSeconds", "startingDeadlineSeconds"); err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	name, _ := args["name"].(string)
	cronExpr, _ := args["cronExpr"].(string)
	prompt, _ := args["prompt"].(string)
	name = strings.TrimSpace(name)
	cronExpr = strings.TrimSpace(cronExpr)
	prompt = strings.TrimSpace(prompt)
	if name == "" || cronExpr == "" || prompt == "" {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, "name, cronExpr, and prompt are required")
		}
		return
	}
	tz, _ := args["timezone"].(string)
	tz = strings.TrimSpace(tz)
	if tz == "" {
		tz = defaultTimezone
	}
	policy, _ := args["concurrencyPolicy"].(string)
	policy = strings.TrimSpace(policy)
	if policy == "" {
		policy = store.ConcurrencyForbid
	}
	suspended, _ := args["suspended"].(bool)
	if rawSusp, exists := args["suspended"]; exists {
		b, ok := rawSusp.(bool)
		if !ok {
			if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
				writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, "suspended must be a boolean")
			}
			return
		}
		suspended = b
	}
	var threadID *string
	if rawUseThread, exists := args["useCurrentThread"]; exists {
		b, ok := rawUseThread.(bool)
		if !ok {
			if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
				writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, "useCurrentThread must be a boolean")
			}
			return
		}
		if b {
			tid := strings.TrimSpace(capRow.ThreadID)
			if tid == "" {
				if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
					writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, "current execution is not attached to a thread")
				}
				return
			}
			threadID = &tid
		}
	}
	preWakePtr, err := parseOptionalIntArg(args, "preWakeSeconds")
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	preWake := 0
	if preWakePtr != nil {
		preWake = *preWakePtr
	}
	deadlinePtr, err := parseOptionalIntArg(args, "startingDeadlineSeconds")
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	if err := store.ValidateScheduleFields(cronExpr, tz, policy, deadlinePtr, preWake); err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	if !h.ensureScheduleWriteAllowed(ctx, w, capRow, reqID, "", writeAudit) {
		return
	}
	uid := capRow.UserID
	created, err := h.scheduleWriter.CreateSchedule(ctx, store.Schedule{
		Namespace:               capRow.Namespace,
		UserID:                  &uid,
		Name:                    name,
		CronExpr:                cronExpr,
		Timezone:                tz,
		AgentID:                 capRow.AgentID,
		ThreadID:                threadID,
		Prompt:                  prompt,
		ConcurrencyPolicy:       policy,
		StartingDeadlineSeconds: deadlinePtr,
		PreWakeSeconds:          preWake,
		Suspended:               suspended,
	})
	if err != nil {
		if writeAudit("", store.PlatformMCPDecisionError, "create_schedule_failed") {
			writeMCPToolError(w, reqID, err.Error())
		}
		return
	}
	if writeAudit(created.ID, store.PlatformMCPDecisionAllow, "") {
		writeMCPToolResult(w, reqID, map[string]any{"schedule": created})
	}
}

func (h *PlatformMCPHandler) callUpdateSchedule(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	reqID json.RawMessage,
	args map[string]any,
	writeAudit platformMCPAuditFn,
) {
	if err := checkAllowedKeys(args, "id", "name", "cronExpr", "timezone", "prompt", "concurrencyPolicy", "suspended", "preWakeSeconds", "startingDeadlineSeconds"); err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	id, _ := args["id"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, "id is required")
		}
		return
	}
	if !capRow.HasScope(store.PlatformMCPScopeSchedulesWrite) || h.scheduleWriter == nil || strings.TrimSpace(capRow.AgentID) == "" {
		h.ensureScheduleWriteAllowed(ctx, w, capRow, reqID, id, writeAudit)
		return
	}
	existing, err := h.scheduleWriter.GetSchedule(ctx, capRow.Namespace, id)
	if err != nil || !scheduleOwnedByCapability(existing, capRow) {
		if writeAudit(id, store.PlatformMCPDecisionDeny, "schedule_not_found") {
			writeJSONRPCError(w, reqID, jsonRPCErrorNotFoundOrNotBound, "schedule not found or not owned by this execution")
		}
		return
	}
	patch, err := parseUpdateSchedulePatch(args)
	if err != nil {
		if writeAudit(id, store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	mergedCron := existing.CronExpr
	if patch.CronExpr != nil {
		mergedCron = *patch.CronExpr
	}
	mergedTZ := existing.Timezone
	if patch.Timezone != nil {
		mergedTZ = *patch.Timezone
	}
	mergedPolicy := existing.ConcurrencyPolicy
	if patch.ConcurrencyPolicy != nil {
		mergedPolicy = *patch.ConcurrencyPolicy
	}
	mergedDeadline := existing.StartingDeadlineSeconds
	if patch.StartingDeadlineSeconds != nil {
		mergedDeadline = patch.StartingDeadlineSeconds
	}
	mergedPreWake := existing.PreWakeSeconds
	if patch.PreWakeSeconds != nil {
		mergedPreWake = *patch.PreWakeSeconds
	}
	if err := store.ValidateScheduleFields(mergedCron, mergedTZ, mergedPolicy, mergedDeadline, mergedPreWake); err != nil {
		if writeAudit(id, store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	if !h.ensureScheduleWriteAllowed(ctx, w, capRow, reqID, id, writeAudit) {
		return
	}
	updated, err := h.scheduleWriter.UpdateSchedule(ctx, capRow.Namespace, id, patch)
	if err != nil {
		if writeAudit(id, store.PlatformMCPDecisionError, "update_schedule_failed") {
			writeMCPToolError(w, reqID, err.Error())
		}
		return
	}
	if writeAudit(id, store.PlatformMCPDecisionAllow, "") {
		writeMCPToolResult(w, reqID, map[string]any{"schedule": updated})
	}
}

func (h *PlatformMCPHandler) callDeleteSchedule(
	ctx context.Context,
	w http.ResponseWriter,
	capRow *store.PlatformMCPCapability,
	reqID json.RawMessage,
	args map[string]any,
	writeAudit platformMCPAuditFn,
) {
	if err := checkAllowedKeys(args, "id"); err != nil {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, err.Error())
		}
		return
	}
	id, _ := args["id"].(string)
	id = strings.TrimSpace(id)
	if id == "" {
		if writeAudit("", store.PlatformMCPDecisionDeny, "invalid_params") {
			writeJSONRPCError(w, reqID, jsonRPCErrorInvalidParams, "id is required")
		}
		return
	}
	if !capRow.HasScope(store.PlatformMCPScopeSchedulesWrite) || h.scheduleWriter == nil || strings.TrimSpace(capRow.AgentID) == "" {
		h.ensureScheduleWriteAllowed(ctx, w, capRow, reqID, id, writeAudit)
		return
	}
	existing, err := h.scheduleWriter.GetSchedule(ctx, capRow.Namespace, id)
	if err != nil || !scheduleOwnedByCapability(existing, capRow) {
		if writeAudit(id, store.PlatformMCPDecisionDeny, "schedule_not_found") {
			writeJSONRPCError(w, reqID, jsonRPCErrorNotFoundOrNotBound, "schedule not found or not owned by this execution")
		}
		return
	}
	if !h.ensureScheduleWriteAllowed(ctx, w, capRow, reqID, id, writeAudit) {
		return
	}
	if err := h.scheduleWriter.DeleteSchedule(ctx, capRow.Namespace, id); err != nil {
		if writeAudit(id, store.PlatformMCPDecisionError, "delete_schedule_failed") {
			writeMCPToolError(w, reqID, err.Error())
		}
		return
	}
	if writeAudit(id, store.PlatformMCPDecisionAllow, "") {
		writeMCPToolResult(w, reqID, map[string]any{"deleted": true, "id": id})
	}
}

func parseUpdateSchedulePatch(args map[string]any) (store.SchedulePatch, error) {
	var patch store.SchedulePatch
	fields := 0
	strField := func(key string, dst **string) error {
		raw, exists := args[key]
		if !exists {
			return nil
		}
		v, ok := raw.(string)
		if !ok {
			return fmt.Errorf("%s must be a string", key)
		}
		s := strings.TrimSpace(v)
		if s == "" {
			return fmt.Errorf("%s must not be empty", key)
		}
		*dst = &s
		fields++
		return nil
	}
	if err := strField("name", &patch.Name); err != nil {
		return patch, err
	}
	if err := strField("cronExpr", &patch.CronExpr); err != nil {
		return patch, err
	}
	if err := strField("timezone", &patch.Timezone); err != nil {
		return patch, err
	}
	if err := strField("prompt", &patch.Prompt); err != nil {
		return patch, err
	}
	if err := strField("concurrencyPolicy", &patch.ConcurrencyPolicy); err != nil {
		return patch, err
	}
	if raw, exists := args["suspended"]; exists {
		b, ok := raw.(bool)
		if !ok {
			return patch, errors.New("suspended must be a boolean")
		}
		patch.Suspended = &b
		fields++
	}
	if v, err := parseOptionalIntArg(args, "preWakeSeconds"); err != nil {
		return patch, err
	} else if v != nil {
		patch.PreWakeSeconds = v
		fields++
	}
	if v, err := parseOptionalIntArg(args, "startingDeadlineSeconds"); err != nil {
		return patch, err
	} else if v != nil {
		patch.StartingDeadlineSeconds = v
		fields++
	}
	if fields == 0 {
		return patch, errors.New("at least one schedule field must be provided")
	}
	return patch, nil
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

func writeMCPToolError(w http.ResponseWriter, id json.RawMessage, message string) {
	writeJSONRPCResult(w, id, map[string]any{
		"isError": true,
		"content": []map[string]any{{
			"type": "text",
			"text": message,
		}},
	})
}
