package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type connectorApprovalStore interface {
	ListToolApprovalsPageForAgent(ctx context.Context, namespace, status, agentID, userID string, includeAll bool, cursor string, limit int) ([]connectors.ToolApproval, string, error)
	GetToolApproval(ctx context.Context, namespace, id string) (connectors.ToolApproval, error)
	GetToolApprovalTaskOwner(ctx context.Context, namespace, id string) (string, error)
	ResolveToolApprovalWithGrant(ctx context.Context, namespace, id, decision, grantScope, decisionBy, decisionReason string) (connectors.ToolApproval, *connectors.ToolGrant, error)
	ReissueExpiredToolApproval(ctx context.Context, namespace, id string, newExpiresAt time.Time) (connectors.ToolApproval, error)
	ListToolGrantsForAgent(ctx context.Context, namespace, agentID string, includeRevoked bool, limit int) ([]connectors.ToolGrant, error)
	RevokeToolGrant(ctx context.Context, namespace, id, revokedBy string) error
	ListApprovalEventsAfter(ctx context.Context, namespace string, afterID int64, limit int) ([]connectors.ApprovalOutboxEvent, error)
	LatestApprovalEventID(ctx context.Context, namespace string) (int64, error)
	ExpireStaleToolApprovals(ctx context.Context) (int, error)
	ClaimApprovalExecution(ctx context.Context, namespace, id string) (connectors.ToolApproval, error)
	FinishApprovalExecution(ctx context.Context, id, state string, summary json.RawMessage) error
}

type connectorApprovalDecisionRequest struct {
	Decision   string `json:"decision"`
	GrantScope string `json:"grantScope,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func (s *Server) authorizeConnectorApprovalNamespace(r *http.Request) (ns string, principal identity.Principal, canManageAll bool, ok bool) {
	principal, hasPrincipal := PrincipalFromContext(r.Context())
	if !hasPrincipal {
		return "", identity.Principal{}, false, false
	}
	ns = strings.TrimSpace(chi.URLParam(r, "namespace"))
	if ns == "" {
		return "", principal, false, false
	}
	if principal.Role == roleAdmin {
		return ns, principal, true, true
	}
	tenantNS, hasTenantNS := TenantNamespaceFromContext(r.Context())
	if !hasTenantNS || tenantNS == "" || tenantNS != ns {
		return ns, principal, false, false
	}
	canManageAll = identity.CanManageNamespaceResources(effectiveNamespaceRole(r.Context(), principal, ns))
	return ns, principal, canManageAll, true
}

func (s *Server) approvalStore() connectorApprovalStore {
	if s.connectorHandlers == nil || s.connectorHandlers.store == nil {
		return nil
	}
	as, ok := s.connectorHandlers.store.(connectorApprovalStore)
	if !ok {
		return nil
	}
	return as
}

// ListConnectorApprovalsHandler handles GET /api/v1/namespaces/{namespace}/connector-approvals.
func (s *Server) ListConnectorApprovalsHandler(w http.ResponseWriter, r *http.Request) {
	approvalStore := s.approvalStore()
	if approvalStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, msgConnectorStoreUnavail)
		return
	}
	ns, principal, canManageAll, authorized := s.authorizeConnectorApprovalNamespace(r)
	if !authorized {
		writeJSONError(w, http.StatusForbidden, "Forbidden: namespace access required")
		return
	}

	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" &&
		status != connectors.ApprovalStatusPending &&
		status != connectors.ApprovalStatusApproved &&
		status != connectors.ApprovalStatusDenied &&
		status != connectors.ApprovalStatusExpired &&
		status != connectors.ApprovalStatusCancelled &&
		status != connectors.ApprovalStatusSuperseded {
		writeJSONError(w, http.StatusBadRequest, "Invalid approval status filter")
		return
	}
	limit := 20
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 || parsed > connectorMaxLimit {
			writeJSONError(w, http.StatusBadRequest, "Invalid limit")
			return
		}
		limit = parsed
	}
	cursor := strings.TrimSpace(r.URL.Query().Get("cursor"))
	agentID := strings.TrimSpace(r.URL.Query().Get("agentId"))

	items, nextCursor, err := approvalStore.ListToolApprovalsPageForAgent(r.Context(), ns, status, agentID, principal.ID, canManageAll, cursor, limit)
	if err != nil {
		if errors.Is(err, connectors.ErrInvalidInput) {
			writeJSONError(w, http.StatusBadRequest, "Invalid cursor")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to list connector approvals")
		return
	}
	resp := map[string]any{"approvals": items}
	if nextCursor != "" {
		resp["nextCursor"] = nextCursor
	}
	writeJSON(w, http.StatusOK, resp)
}

// DecideConnectorApprovalHandler handles POST /api/v1/namespaces/{namespace}/connector-approvals/{id}/decision.
func (s *Server) DecideConnectorApprovalHandler(w http.ResponseWriter, r *http.Request) {
	approvalStore := s.approvalStore()
	if approvalStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, msgConnectorStoreUnavail)
		return
	}
	ns, principal, canManageAll, authorized := s.authorizeConnectorApprovalNamespace(r)
	if !authorized {
		writeJSONError(w, http.StatusForbidden, "Forbidden: namespace access required")
		return
	}
	approvalID := strings.TrimSpace(chi.URLParam(r, "id"))
	if approvalID == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing approval ID")
		return
	}

	var req connectorApprovalDecisionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, msgConnectorInvalidJSON)
		return
	}
	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	switch decision {
	case "approve", connectors.ApprovalDecisionAllowOnce, connectors.ApprovalDecisionAlwaysAllow, connectors.ApprovalDecisionDeny:
	default:
		writeJSONError(w, http.StatusBadRequest, "decision must be approve, allow_once, always_allow, or deny")
		return
	}
	grantScope := strings.ToLower(strings.TrimSpace(req.GrantScope))
	if grantScope != "" && grantScope != connectors.GrantScopeConnectorTool && grantScope != connectors.GrantScopeAgentTool && grantScope != connectors.GrantScopeSchedule {
		writeJSONError(w, http.StatusBadRequest, "grantScope must be agent_tool, connector_tool, or schedule")
		return
	}
	if decision == connectors.ApprovalDecisionAlwaysAllow && grantScope == connectors.GrantScopeConnectorTool && !canManageAll {
		writeJSONError(w, http.StatusForbidden, msgConnectorAdminRequired)
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if len(reason) > 512 {
		writeJSONError(w, http.StatusBadRequest, "reason must not exceed 512 characters")
		return
	}

	if !canManageAll {
		ownerID, err := approvalStore.GetToolApprovalTaskOwner(r.Context(), ns, approvalID)
		if err != nil {
			if errors.Is(err, connectors.ErrNotFound) {
				writeJSONError(w, http.StatusNotFound, "Connector approval not found")
				return
			}
			writeJSONError(w, http.StatusInternalServerError, "Failed to verify approval owner")
			return
		}
		if ownerID == "" || ownerID != principal.ID {
			writeJSONError(w, http.StatusForbidden, "Forbidden: namespace admin, owner, or task owner required")
			return
		}
	}

	updated, grant, err := approvalStore.ResolveToolApprovalWithGrant(r.Context(), ns, approvalID, decision, grantScope, principal.ID, reason)
	if err != nil {
		if errors.Is(err, connectors.ErrInvalidInput) {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, connectors.ErrConflict) {
			if _, getErr := approvalStore.GetToolApproval(r.Context(), ns, approvalID); errors.Is(getErr, connectors.ErrNotFound) {
				writeJSONError(w, http.StatusNotFound, "Connector approval not found")
				return
			}
			writeJSONError(w, http.StatusConflict, "Connector approval is no longer pending")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to resolve connector approval")
		return
	}
	if !updated.WaitActive && updated.ThreadID != "" {
		replayCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 60*time.Second)
		go func(appr connectors.ToolApproval) {
			defer cancel()
			s.replayDetachedApproval(replayCtx, appr)
		}(updated)
	}
	if grant != nil {
		writeJSON(w, http.StatusOK, struct {
			connectors.ToolApproval
			Grant *connectors.ToolGrant `json:"grant,omitempty"`
		}{ToolApproval: updated, Grant: grant})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// ReissueConnectorApprovalHandler handles POST /api/v1/namespaces/{namespace}/connector-approvals/{id}/reissue.
// Only expired approvals can be reissued; denied approvals return 409 Conflict.
func (s *Server) ReissueConnectorApprovalHandler(w http.ResponseWriter, r *http.Request) {
	approvalStore := s.approvalStore()
	if approvalStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, msgConnectorStoreUnavail)
		return
	}
	ns, principal, canManageAll, authorized := s.authorizeConnectorApprovalNamespace(r)
	if !authorized {
		writeJSONError(w, http.StatusForbidden, "Forbidden: namespace access required")
		return
	}
	approvalID := strings.TrimSpace(chi.URLParam(r, "id"))
	if approvalID == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing approval ID")
		return
	}
	if !canManageAll {
		ownerID, err := approvalStore.GetToolApprovalTaskOwner(r.Context(), ns, approvalID)
		if err != nil {
			if errors.Is(err, connectors.ErrNotFound) {
				writeJSONError(w, http.StatusNotFound, "Connector approval not found")
				return
			}
			writeJSONError(w, http.StatusInternalServerError, "Failed to verify approval owner")
			return
		}
		if ownerID == "" || ownerID != principal.ID {
			writeJSONError(w, http.StatusForbidden, "Forbidden: namespace admin, owner, or task owner required")
			return
		}
	}
	fresh, err := approvalStore.ReissueExpiredToolApproval(r.Context(), ns, approvalID, time.Time{})
	if err != nil {
		if errors.Is(err, connectors.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Connector approval not found")
			return
		}
		if errors.Is(err, connectors.ErrConflict) {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to reissue connector approval")
		return
	}
	writeJSON(w, http.StatusCreated, fresh)
}

// ListConnectorGrantsHandler handles GET /api/v1/namespaces/{namespace}/connector-grants.
func (s *Server) ListConnectorGrantsHandler(w http.ResponseWriter, r *http.Request) {
	approvalStore := s.approvalStore()
	if approvalStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, msgConnectorStoreUnavail)
		return
	}
	ns, _, _, authorized := s.authorizeConnectorApprovalNamespace(r)
	if !authorized {
		writeJSONError(w, http.StatusForbidden, "Forbidden: namespace access required")
		return
	}
	includeRevoked := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("includeRevoked")), "true")
	agentID := strings.TrimSpace(r.URL.Query().Get("agentId"))
	limit := connectorDefaultLimit
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 || parsed > connectorMaxLimit {
			writeJSONError(w, http.StatusBadRequest, "Invalid limit")
			return
		}
		limit = parsed
	}
	grants, err := approvalStore.ListToolGrantsForAgent(r.Context(), ns, agentID, includeRevoked, limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to list connector grants")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
}

// RevokeConnectorGrantHandler handles DELETE /api/v1/namespaces/{namespace}/connector-grants/{id}.
func (s *Server) RevokeConnectorGrantHandler(w http.ResponseWriter, r *http.Request) {
	approvalStore := s.approvalStore()
	if approvalStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, msgConnectorStoreUnavail)
		return
	}
	ns, principal, canManageAll, authorized := s.authorizeConnectorApprovalNamespace(r)
	if !authorized {
		writeJSONError(w, http.StatusForbidden, "Forbidden: namespace access required")
		return
	}
	if !canManageAll {
		writeJSONError(w, http.StatusForbidden, msgConnectorAdminRequired)
		return
	}
	grantID := strings.TrimSpace(chi.URLParam(r, "id"))
	if grantID == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing grant ID")
		return
	}
	if err := approvalStore.RevokeToolGrant(r.Context(), ns, grantID, principal.ID); err != nil {
		if errors.Is(err, connectors.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Connector grant not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to revoke connector grant")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func shortApprovalID(id string) string {
	s := strings.TrimPrefix(id, "appr_")
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func (s *Server) writeReplayAudit(ctx context.Context, approvalStore connectorApprovalStore, appr connectors.ToolApproval, decision, reason string, statusCode, latencyMS int) {
	sink, ok := approvalStore.(interface {
		WriteAuditEvent(context.Context, connectors.AuditEvent) error
	})
	if !ok {
		return
	}
	_ = sink.WriteAuditEvent(ctx, connectors.AuditEvent{
		Namespace:     appr.Namespace,
		ConnectorID:   appr.ConnectorID,
		ConnectorSlug: appr.ConnectorSlug,
		ExecutionID:   appr.ExecutionID,
		TaskID:        appr.TaskID,
		Method:        "POST",
		Path:          "/mcp/tools/call/" + appr.ToolName,
		Decision:      decision,
		Reason:        reason,
		StatusCode:    statusCode,
		LatencyMS:     latencyMS,
	})
}

func (s *Server) replayDetachedApproval(ctx context.Context, appr connectors.ToolApproval) {
	approvalStore := s.approvalStore()
	if approvalStore == nil || s.taskStore == nil {
		return
	}
	origTask, err := s.taskStore.GetTask(ctx, appr.TaskID)
	if err != nil || origTask == nil {
		slog.Warn("approval replay skipped: original task not found", "approval_id", appr.ID, "task_id", appr.TaskID, "error", err)
		return
	}

	var followUpPrompt string
	if appr.Status == connectors.ApprovalStatusDenied {
		followUpPrompt = fmt.Sprintf(
			"The user declined your pending approval (%s) for %s:%s. Do not retry or route around this denial. Acknowledge briefly and continue any remaining work.",
			appr.ID, appr.ConnectorSlug, appr.ToolName,
		)
	} else if appr.Status == connectors.ApprovalStatusApproved {
		start := time.Now()
		claimed, cErr := approvalStore.ClaimApprovalExecution(ctx, appr.Namespace, appr.ID)
		if cErr != nil {
			// Already executing/executed by another replica.
			return
		}
		if s.connectorHandlers == nil || s.connectorHandlers.store == nil {
			s.writeReplayAudit(ctx, approvalStore, appr, connectors.DecisionDeny, "approval_replay_store_unavailable", http.StatusServiceUnavailable, int(time.Since(start).Milliseconds()))
			_ = approvalStore.FinishApprovalExecution(ctx, appr.ID, "failed", json.RawMessage(`{"error":"connector store unavailable"}`))
			return
		}
		connRec, gErr := s.connectorHandlers.store.GetConnectorBySlug(ctx, appr.Namespace, claimed.ConnectorSlug)
		if gErr != nil || connRec == nil {
			s.writeReplayAudit(ctx, approvalStore, appr, connectors.DecisionDeny, "approval_policy_revoked", http.StatusNotFound, int(time.Since(start).Milliseconds()))
			_ = approvalStore.FinishApprovalExecution(ctx, appr.ID, "failed", json.RawMessage(`{"error":"connector not found"}`))
			return
		}
		if !connRec.Enabled {
			s.writeReplayAudit(ctx, approvalStore, appr, connectors.DecisionDeny, "approval_policy_revoked", http.StatusForbidden, int(time.Since(start).Milliseconds()))
			_ = approvalStore.FinishApprovalExecution(ctx, appr.ID, "failed", json.RawMessage(`{"error":"connector disabled"}`))
			followUpPrompt = fmt.Sprintf("The user approved %s:%s, but the connector is now disabled so the action was not executed.", appr.ConnectorSlug, appr.ToolName)
		} else {
			var bindingTools []connectors.ToolRule
			if bindings, bErr := s.connectorHandlers.store.ListConnectorBindings(ctx, appr.Namespace, ConnectorBindingFilter{}); bErr == nil {
				taskAgentID := ""
				if origTask.AgentID != nil {
					taskAgentID = *origTask.AgentID
				}
				for _, b := range bindings {
					if b.ConnectorID != connRec.ID {
						continue
					}
					if taskAgentID != "" && b.TargetType == "agent" && b.TargetID == taskAgentID {
						bindingTools = b.AllowedTools
						break
					}
					if b.TargetType == "namespace" && bindingTools == nil {
						bindingTools = b.AllowedTools
					}
				}
			}
			if connectors.EvaluateToolPolicyDecision(connRec.AllowedTools, bindingTools, claimed.ToolName) == connectors.EffectDeny {
				s.writeReplayAudit(ctx, approvalStore, appr, connectors.DecisionDeny, "tool_denied_after_approval", http.StatusForbidden, int(time.Since(start).Milliseconds()))
				_ = approvalStore.FinishApprovalExecution(ctx, appr.ID, "failed", json.RawMessage(`{"error":"tool denied by policy"}`))
				followUpPrompt = fmt.Sprintf("The user approved %s:%s, but policy now denies this tool so it was not executed.", appr.ConnectorSlug, appr.ToolName)
			} else {
				var secret connectors.CredentialSecret
				if connRec.CredentialID != "" {
					if s.connectorHandlers.secretResolver == nil {
						s.writeReplayAudit(ctx, approvalStore, appr, connectors.DecisionDeny, "approval_replay_secret_unavailable", http.StatusServiceUnavailable, int(time.Since(start).Milliseconds()))
						_ = approvalStore.FinishApprovalExecution(ctx, appr.ID, "failed", json.RawMessage(`{"error":"secret resolver unavailable"}`))
						return
					}
					resolved, sErr := s.connectorHandlers.secretResolver.ResolveSecret(ctx, appr.Namespace, connRec.CredentialID)
					if sErr != nil {
						s.writeReplayAudit(ctx, approvalStore, appr, connectors.DecisionDeny, "approval_replay_secret_error", http.StatusInternalServerError, int(time.Since(start).Milliseconds()))
						_ = approvalStore.FinishApprovalExecution(ctx, appr.ID, "failed", json.RawMessage(`{"error":"failed to resolve credential"}`))
						return
					}
					secret = resolved
				}
				rawResult, callErr := connectors.CallMCPTool(ctx, connectors.Connector{
					ID:           connRec.ID,
					Namespace:    connRec.Namespace,
					Slug:         connRec.Slug,
					UpstreamURL:  connRec.UpstreamURL,
					CredentialID: connRec.CredentialID,
					Kind:         connRec.Kind,
				}, secret, claimed.ToolName, claimed.ArgumentsJSON, s.connectorHandlers.discoverOpts)
				if callErr != nil {
					s.writeReplayAudit(ctx, approvalStore, appr, connectors.DecisionAsk, "approved_replay_failed", http.StatusBadGateway, int(time.Since(start).Milliseconds()))
					errJSON, _ := json.Marshal(map[string]string{"error": callErr.Error()})
					_ = approvalStore.FinishApprovalExecution(ctx, appr.ID, "failed", errJSON)
					followUpPrompt = fmt.Sprintf(
						"The user approved %s:%s (%s), but executing it failed: %s. Report this plainly without retrying silently.",
						appr.ConnectorSlug, appr.ToolName, appr.ID, callErr.Error(),
					)
				} else {
					s.writeReplayAudit(ctx, approvalStore, appr, connectors.DecisionAsk, "approved_replay", http.StatusOK, int(time.Since(start).Milliseconds()))
					resultText := string(rawResult)
					resultText = strings.ReplaceAll(resultText, "[BEGIN EXTERNAL CONTENT]", "[escaped: BEGIN EXTERNAL CONTENT]")
					resultText = strings.ReplaceAll(resultText, "[END EXTERNAL CONTENT]", "[escaped: END EXTERNAL CONTENT]")
					if len(resultText) > 8192 {
						resultText = resultText[:8192] + "...(truncated)"
					}
					summary, _ := json.Marshal(map[string]any{"bytes": len(rawResult)})
					_ = approvalStore.FinishApprovalExecution(ctx, appr.ID, "executed", summary)
					followUpPrompt = fmt.Sprintf(
						"The user approved your pending call to %s:%s (%s) and it has now executed. Summarize the result concisely for the user.\n[BEGIN EXTERNAL CONTENT]\n%s\n[END EXTERNAL CONTENT]",
						appr.ConnectorSlug, appr.ToolName, appr.ID, resultText,
					)
				}
			}
		}
	} else {
		return
	}

	shortID := shortApprovalID(appr.ID)
	threadID := appr.ThreadID
	followUp := &store.Task{
		ID:                "task-" + shortID,
		UserID:            origTask.UserID,
		Namespace:         origTask.Namespace,
		ThreadID:          &threadID,
		AgentID:           origTask.AgentID,
		AgentName:         origTask.AgentName,
		CredentialID:      origTask.CredentialID,
		CredentialName:    origTask.CredentialName,
		CredentialService: origTask.CredentialService,
		ModelName:         origTask.ModelName,
		WorkspaceName:     origTask.WorkspaceName,
		Prompt:            followUpPrompt,
		IdempotencyKey:    "approval-replay:" + appr.ID,
		Status:            "pending",
		MaxAttempts:       1,
	}
	execID := "exec-" + shortID
	if _, _, err := s.taskStore.CreateTask(ctx, followUp, execID); err != nil {
		slog.Warn("failed to enqueue approval replay follow-up task", "approval_id", appr.ID, "thread_id", threadID, "error", err)
		return
	}
}

// StreamConnectorApprovalsHandler serves Server-Sent Events for approval state changes in a namespace.
// Supports Last-Event-ID replay from the durable connector_approval_events outbox, wakes via pg_notify,
// sends a 25s heartbeat comment, and runs a 30s reconciliation poll in case a wakeup is missed.
func (s *Server) StreamConnectorApprovalsHandler(w http.ResponseWriter, r *http.Request) {
	approvalStore := s.approvalStore()
	if approvalStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, msgConnectorStoreUnavail)
		return
	}
	ns, principal, canManageAll, authorized := s.authorizeConnectorApprovalNamespace(r)
	if !authorized {
		writeJSONError(w, http.StatusForbidden, "Forbidden: namespace access required")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "Streaming unsupported")
		return
	}

	var cursor int64
	rawCursor := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	if rawCursor == "" {
		rawCursor = strings.TrimSpace(r.URL.Query().Get("lastEventId"))
	}
	if rawCursor != "" {
		if parsed, err := strconv.ParseInt(rawCursor, 10, 64); err == nil && parsed >= 0 {
			cursor = parsed
		}
	} else {
		if latest, err := approvalStore.LatestApprovalEventID(r.Context(), ns); err == nil {
			cursor = latest
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, ": connected cursor=%d\n\n", cursor)
	flusher.Flush()

	var wakeCh <-chan struct{}
	var unsub func()
	if s.approvalNotifier != nil {
		wakeCh, unsub = s.approvalNotifier.SubscribeNamespace(ns)
		defer unsub()
	}

	flushOutbox := func() {
		events, err := approvalStore.ListApprovalEventsAfter(r.Context(), ns, cursor, 100)
		if err != nil {
			return
		}
		flushed := 0
		for _, ev := range events {
			cursor = ev.ID
			if !canManageAll {
				ownerID, oErr := approvalStore.GetToolApprovalTaskOwner(r.Context(), ns, ev.ApprovalID)
				if oErr != nil || ownerID == "" || ownerID != principal.ID {
					continue
				}
			}
			payload, mErr := json.Marshal(ev)
			if mErr != nil {
				continue
			}
			if _, wErr := fmt.Fprintf(w, "id: %d\nevent: approval\ndata: %s\n\n", ev.ID, payload); wErr != nil {
				return
			}
			flushed++
		}
		if flushed > 0 {
			flusher.Flush()
		}
	}

	// Replay any events missed before subscribing.
	flushOutbox()

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	reconcile := time.NewTicker(30 * time.Second)
	defer reconcile.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-wakeCh:
			flushOutbox()
		case <-reconcile.C:
			flushOutbox()
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
