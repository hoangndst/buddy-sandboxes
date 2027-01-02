package connectors

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// MaxApprovalArgumentsPreviewBytes caps serialized tool arguments stored for approval cards.
	MaxApprovalArgumentsPreviewBytes = 8 * 1024
	// DefaultApprovalWaitTimeout is the fast-path inline wait while the sandbox is warm.
	// Kept below common harness MCP client timeouts (~30s) so the broker returns a clean
	// approval_pending message before the client cancels and retries.
	// If still pending after this window, wait_active flips to false and the card remains
	// pending until ExpiresAt (30m foreground / 3h background).
	DefaultApprovalWaitTimeout = 20 * time.Second
	// ApprovalExpiryForeground is the card TTL for interactive chat tool calls.
	ApprovalExpiryForeground = 30 * time.Minute
	// ApprovalExpiryBackground is the card TTL for scheduled/background tool calls.
	ApprovalExpiryBackground = 3 * time.Hour

	approvalPollInterval       = 2 * time.Second
	approvalCleanupTimeout     = 5 * time.Second
	jsonRPCErrorApprovalDenied = -32004
	jsonRPCErrorApprovalBusy   = -32005
)

// ErrApprovalInProgress indicates another pending input request already holds the execution slot.
var ErrApprovalInProgress = errors.New("approval or input request already in progress for execution")

// ToolApproval represents a connector_tool_approvals row.
type ToolApproval struct {
	ID                   string          `json:"id"`
	RequestID            string          `json:"requestId"`
	Namespace            string          `json:"namespace"`
	ExecutionID          string          `json:"executionId"`
	TaskID               string          `json:"taskId"`
	ConnectorID          string          `json:"connectorId"`
	ConnectorSlug        string          `json:"connectorSlug"`
	ToolName             string          `json:"toolName"`
	ArgumentsDigest      string          `json:"argumentsDigest"`
	ArgumentsPreview     json.RawMessage `json:"argumentsPreview"`
	ArgumentsJSON        json.RawMessage `json:"-"`
	Status               string          `json:"status"`
	Decision             string          `json:"decision,omitempty"`
	DecisionBy           string          `json:"decisionBy,omitempty"`
	DecisionReason       string          `json:"decisionReason,omitempty"`
	AttentionMode        string          `json:"attentionMode"`
	ScheduleID           string          `json:"scheduleId,omitempty"`
	ThreadID             string          `json:"threadId,omitempty"`
	HarnessSessionID     string          `json:"-"`
	ReissuedFromID       string          `json:"reissuedFromId,omitempty"`
	ExecutionState       string          `json:"executionState"`
	WaitActive           bool            `json:"waitActive"`
	ConnectorDisplayName string          `json:"connectorDisplayName,omitempty"`
	ConnectorIconKey     string          `json:"connectorIconKey,omitempty"`
	ConnectorIconURL     string          `json:"connectorIconUrl,omitempty"`
	ThreadTitle          string          `json:"threadTitle,omitempty"`
	AgentID              string          `json:"agentId,omitempty"`
	AgentName            string          `json:"agentName,omitempty"`
	ExpiresAt            time.Time       `json:"expiresAt"`
	CreatedAt            time.Time       `json:"createdAt"`
	ResolvedAt           *time.Time      `json:"resolvedAt,omitempty"`
}

// ToolGrant represents a durable standing grant created via always_allow.
type ToolGrant struct {
	ID                   string     `json:"id"`
	Namespace            string     `json:"namespace"`
	ConnectorID          string     `json:"connectorId"`
	ConnectorSlug        string     `json:"connectorSlug"`
	ToolName             string     `json:"toolName"`
	ScopeType            string     `json:"scopeType"`
	ScopeID              string     `json:"scopeId,omitempty"`
	GrantedBy            string     `json:"grantedBy"`
	SourceApprovalID     string     `json:"sourceApprovalId,omitempty"`
	CreatedAt            time.Time  `json:"createdAt"`
	ExpiresAt            *time.Time `json:"expiresAt,omitempty"`
	RevokedAt            *time.Time `json:"revokedAt,omitempty"`
	RevokedBy            string     `json:"revokedBy,omitempty"`
	ConnectorDisplayName string     `json:"connectorDisplayName,omitempty"`
	ConnectorIconKey     string     `json:"connectorIconKey,omitempty"`
	ConnectorIconURL     string     `json:"connectorIconUrl,omitempty"`
	AgentName            string     `json:"agentName,omitempty"`
}

// ApprovalRequest carries inputs to create a pending connector_tool_approvals row.
type ApprovalRequest struct {
	Namespace        string
	ExecutionID      string
	TaskID           string
	ConnectorID      string
	ConnectorSlug    string
	ToolName         string
	ArgumentsDigest  string
	ArgumentsPreview json.RawMessage
	ArgumentsJSON    json.RawMessage
	AttentionMode    string
	ScheduleID       string
	ThreadID         string
	HarnessSessionID string
	ReissuedFromID   string
	WaitActive       *bool
	ExpiresAt        time.Time
}

// ApprovalNotification is the pointer-only payload sent over pg_notify(ApprovalNotifyChannel).
// Raw tool arguments are never included in notifications.
type ApprovalNotification struct {
	EventID     int64  `json:"event_id,omitempty"`
	ID          string `json:"id"`
	RequestID   string `json:"request_id"`
	Namespace   string `json:"namespace"`
	ExecutionID string `json:"execution_id"`
	Status      string `json:"status"`
}

// ApprovalOutboxEvent is a durable, monotonic event row for SSE replay.
type ApprovalOutboxEvent struct {
	ID         int64     `json:"eventId"`
	ApprovalID string    `json:"approvalId"`
	Namespace  string    `json:"namespace"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
}

// ApprovalStore defines persistence operations used by the connector gateway for ask enforcement.
type ApprovalStore interface {
	ClaimToolApproval(ctx context.Context, req ApprovalRequest) (ToolApproval, error)
	GetToolApproval(ctx context.Context, namespace, id string) (ToolApproval, error)
	ResolveToolApproval(ctx context.Context, namespace, id, newStatus, decisionBy, decisionReason string) (ToolApproval, error)
	CancelOrExpireToolApproval(ctx context.Context, id, newStatus, reason string) (ToolApproval, error)
	VerifyActiveForApproval(ctx context.Context, capID string) (bool, error)
	ExpireStaleToolApprovals(ctx context.Context) (int, error)
}

// StandingGrantChecker optionally checks durable standing grants on ask tools.
type StandingGrantChecker interface {
	HasActiveToolGrant(ctx context.Context, namespace, connectorID, toolName, scheduleID string) (bool, error)
}

// TaskStandingGrantChecker checks durable grants including per-agent scopes resolved from taskID.
type TaskStandingGrantChecker interface {
	HasActiveToolGrantForTask(ctx context.Context, namespace, connectorID, toolName, taskID, scheduleID string) (bool, error)
}

// ApprovalWaitDetacher optionally detaches an inline waiter without expiring the approval card.
// Returns detached=true when a pending row transitioned to wait_active=false.
// Returns detached=false if the row was already resolved (for example, approved right as the inline wait timed out).
type ApprovalWaitDetacher interface {
	MarkApprovalWaitDetached(ctx context.Context, id string) (bool, error)
}

// ComputeArgumentsDigestAndPreview computes the lowercase hex SHA-256 of canonicalized
// arguments JSON and returns a bounded preview (<= 8 KiB).
func ComputeArgumentsDigestAndPreview(args any) (string, json.RawMessage) {
	if args == nil {
		args = map[string]any{}
	}
	canonical, err := json.Marshal(args)
	if err != nil {
		canonical = []byte("{}")
	}
	sum := sha256.Sum256(canonical)
	digest := hex.EncodeToString(sum[:])

	if len(canonical) > MaxApprovalArgumentsPreviewBytes {
		placeholder, _ := json.Marshal(map[string]any{
			"_truncated": true,
			"bytes":      len(canonical),
		})
		return digest, placeholder
	}
	return digest, json.RawMessage(canonical)
}

func computeCanonicalArgumentsJSON(args any) json.RawMessage {
	if args == nil {
		return json.RawMessage(`{}`)
	}
	canonical, err := json.Marshal(args)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(canonical)
}

// ApprovalExpiryForMode returns the card TTL for the given attention mode.
func ApprovalExpiryForMode(mode string) time.Duration {
	if mode == ApprovalAttentionBackground {
		return ApprovalExpiryBackground
	}
	return ApprovalExpiryForeground
}

func newApprovalID(prefix string) (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

const approvalSelectColumns = `
	id, request_id, namespace, execution_id, task_id,
	connector_id, connector_slug, tool_name,
	arguments_digest, arguments_preview, arguments_json, status,
	decision, decision_by, decision_reason,
	attention_mode, schedule_id, thread_id, harness_session_id,
	reissued_from_id, execution_state, wait_active,
	expires_at, created_at, resolved_at`

func scanToolApproval(row interface{ Scan(dest ...any) error }) (ToolApproval, error) {
	var out ToolApproval
	var previewBytes, rawArgsBytes []byte
	err := row.Scan(
		&out.ID, &out.RequestID, &out.Namespace, &out.ExecutionID, &out.TaskID,
		&out.ConnectorID, &out.ConnectorSlug, &out.ToolName,
		&out.ArgumentsDigest, &previewBytes, &rawArgsBytes, &out.Status,
		&out.Decision, &out.DecisionBy, &out.DecisionReason,
		&out.AttentionMode, &out.ScheduleID, &out.ThreadID, &out.HarnessSessionID,
		&out.ReissuedFromID, &out.ExecutionState, &out.WaitActive,
		&out.ExpiresAt, &out.CreatedAt, &out.ResolvedAt,
	)
	if err != nil {
		return ToolApproval{}, err
	}
	out.ArgumentsPreview = json.RawMessage(previewBytes)
	out.ArgumentsJSON = json.RawMessage(rawArgsBytes)
	return out, nil
}

// ClaimToolApproval inserts a pending connector_tool_approvals row (allowing multiple
// concurrent pending cards per execution/task), sets executions.pending_input_request_id
// if the slot is currently empty, and emits a pointer-only pg_notify event.
func (s *Store) ClaimToolApproval(ctx context.Context, req ApprovalRequest) (ToolApproval, error) {
	if req.ExecutionID == "" || req.Namespace == "" || req.ConnectorID == "" || req.ToolName == "" {
		return ToolApproval{}, fmt.Errorf("%w: missing required approval fields", ErrInvalidInput)
	}
	id, err := newApprovalID("appr_")
	if err != nil {
		return ToolApproval{}, err
	}
	reqID, err := newApprovalID(ApprovalRequestIDPrefix)
	if err != nil {
		return ToolApproval{}, err
	}
	preview := req.ArgumentsPreview
	if len(preview) == 0 {
		preview = json.RawMessage(`{}`)
	}
	rawArgs := req.ArgumentsJSON
	if len(rawArgs) == 0 {
		rawArgs = preview
	}
	mode := req.AttentionMode
	if mode != ApprovalAttentionBackground {
		mode = ApprovalAttentionForeground
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ToolApproval{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Best-effort populate thread/schedule context from task & execution rows when absent.
	threadID := req.ThreadID
	scheduleID := req.ScheduleID
	harnessSessionID := req.HarnessSessionID
	if threadID == "" || harnessSessionID == "" {
		_ = tx.QueryRow(ctx, `
			SELECT COALESCE(e.thread_id, ''), COALESCE(th.harness_session_id, '')
			FROM executions e
			LEFT JOIN threads th ON th.id = e.thread_id
			WHERE e.id = $1
		`, req.ExecutionID).Scan(&threadID, &harnessSessionID)
	}

	// Dedup identical in-flight pending approvals (e.g., harness MCP client retrying after timeout).
	if req.ReissuedFromID == "" {
		dedupKey := "claim:" + req.ExecutionID + ":" + req.ConnectorID + ":" + req.ToolName + ":" + req.ArgumentsDigest
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, dedupKey); err != nil {
			return ToolApproval{}, err
		}
		existing, eErr := scanToolApproval(tx.QueryRow(ctx, `
			SELECT `+approvalSelectColumns+`
			FROM connector_tool_approvals
			WHERE execution_id = $1
			  AND connector_id = $2
			  AND tool_name = $3
			  AND arguments_digest = $4
			  AND status = 'pending'
			  AND expires_at > NOW()
			ORDER BY created_at DESC
			LIMIT 1
		`, req.ExecutionID, req.ConnectorID, req.ToolName, req.ArgumentsDigest))
		if eErr == nil {
			return existing, nil
		}
		if !errors.Is(eErr, pgx.ErrNoRows) {
			return ToolApproval{}, eErr
		}
	}

	// Set waiting_for_input when the slot is free; allow concurrent approvals without failing.
	waitActive := true
	if req.WaitActive != nil {
		waitActive = *req.WaitActive
	}
	if waitActive {
		_, _ = tx.Exec(ctx, `
			UPDATE executions
			SET status = 'waiting_for_input',
			    pending_input_request_id = $2,
			    last_heartbeat_at = NOW()
			WHERE id = $1
			  AND status = 'running'
			  AND pending_input_request_id = ''
		`, req.ExecutionID, reqID)
	}

	out, err := scanToolApproval(tx.QueryRow(ctx, `
		INSERT INTO connector_tool_approvals (
			id, request_id, namespace, execution_id, task_id,
			connector_id, connector_slug, tool_name,
			arguments_digest, arguments_preview, arguments_json, status,
			attention_mode, schedule_id, thread_id, harness_session_id,
			reissued_from_id, execution_state, wait_active, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,'none',$18,$19)
		RETURNING `+approvalSelectColumns,
		id, reqID, req.Namespace, req.ExecutionID, req.TaskID,
		req.ConnectorID, req.ConnectorSlug, req.ToolName,
		req.ArgumentsDigest, []byte(preview), []byte(rawArgs), ApprovalStatusPending,
		mode, scheduleID, threadID, harnessSessionID,
		req.ReissuedFromID, waitActive, req.ExpiresAt,
	))
	if err != nil {
		return ToolApproval{}, err
	}

	if err := notifyApprovalTx(ctx, tx, ApprovalNotification{
		ID:          out.ID,
		RequestID:   out.RequestID,
		Namespace:   out.Namespace,
		ExecutionID: out.ExecutionID,
		Status:      out.Status,
	}); err != nil {
		return ToolApproval{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return ToolApproval{}, err
	}
	return out, nil
}

// GetToolApproval returns a single approval scoped by namespace.
func (s *Store) GetToolApproval(ctx context.Context, namespace, id string) (ToolApproval, error) {
	out, err := scanToolApproval(s.pool.QueryRow(ctx, `
		SELECT `+approvalSelectColumns+`
		FROM connector_tool_approvals
		WHERE id = $1 AND namespace = $2
	`, id, namespace))
	if errors.Is(err, pgx.ErrNoRows) {
		return ToolApproval{}, ErrNotFound
	}
	return out, err
}

// GetToolApprovalTaskOwner returns the user_id of the task associated with an approval in namespace.
func (s *Store) GetToolApprovalTaskOwner(ctx context.Context, namespace, id string) (string, error) {
	var userID string
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(t.user_id, '')
		FROM connector_tool_approvals a
		LEFT JOIN tasks t ON t.id = a.task_id
		WHERE a.id = $1 AND a.namespace = $2
	`, id, namespace).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return userID, err
}

func encodeApprovalCursor(createdAt time.Time, id string) string {
	raw := createdAt.UTC().Format(time.RFC3339Nano) + "|" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeApprovalCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if err != nil {
		return time.Time{}, "", err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return time.Time{}, "", errors.New("invalid cursor")
	}
	ts, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return time.Time{}, "", err
	}
	return ts, parts[1], nil
}

// ListToolApprovals lists approvals in a namespace newest-first. When includeAll is false,
// results are scoped to approvals whose associated task belongs to userID.
func (s *Store) ListToolApprovals(ctx context.Context, namespace, status, userID string, includeAll bool, limit int) ([]ToolApproval, error) {
	items, _, err := s.ListToolApprovalsPage(ctx, namespace, status, userID, includeAll, "", limit)
	return items, err
}

// ListToolApprovalsPage lists approvals newest-first with optional keyset cursor pagination.
func (s *Store) ListToolApprovalsPage(ctx context.Context, namespace, status, userID string, includeAll bool, cursor string, limit int) ([]ToolApproval, string, error) {
	return s.ListToolApprovalsPageForAgent(ctx, namespace, status, "", userID, includeAll, cursor, limit)
}

// ListToolApprovalsPageForAgent lists approvals newest-first, optionally filtered to a single agentID.
func (s *Store) ListToolApprovalsPageForAgent(ctx context.Context, namespace, status, agentID, userID string, includeAll bool, cursor string, limit int) ([]ToolApproval, string, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	args := []any{namespace}
	clauses := []string{"a.namespace = $1"}
	if st := strings.TrimSpace(status); st != "" {
		args = append(args, st)
		clauses = append(clauses, fmt.Sprintf("a.status = $%d", len(args)))
	}
	if aid := strings.TrimSpace(agentID); aid != "" {
		args = append(args, aid)
		clauses = append(clauses, fmt.Sprintf("t.agent_id = $%d", len(args)))
	}
	if !includeAll {
		args = append(args, userID)
		clauses = append(clauses, fmt.Sprintf("t.user_id = $%d", len(args)))
	}
	if strings.TrimSpace(cursor) != "" {
		ts, id, err := decodeApprovalCursor(cursor)
		if err != nil {
			return nil, "", fmt.Errorf("%w: invalid cursor", ErrInvalidInput)
		}
		args = append(args, ts, id)
		clauses = append(clauses, fmt.Sprintf("(a.created_at, a.id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	args = append(args, limit+1)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT a.id, a.request_id, a.namespace, a.execution_id, a.task_id,
		       a.connector_id, a.connector_slug, a.tool_name,
		       a.arguments_digest, a.arguments_preview, a.arguments_json, a.status,
		       a.decision, a.decision_by, a.decision_reason,
		       a.attention_mode, a.schedule_id, a.thread_id, a.harness_session_id,
		       a.reissued_from_id, a.execution_state, a.wait_active,
		       a.expires_at, a.created_at, a.resolved_at,
		       COALESCE(c.display_name, ''), COALESCE(c.icon_key, ''), COALESCE(c.icon_url, ''),
		       COALESCE(th.title, ''), COALESCE(t.agent_id, ''), COALESCE(ag.name, '')
		FROM connector_tool_approvals a
		LEFT JOIN tasks t ON t.id = a.task_id
		LEFT JOIN connectors c ON c.id = a.connector_id
		LEFT JOIN threads th ON th.id = NULLIF(a.thread_id, '')
		LEFT JOIN agents ag ON ag.id = t.agent_id
		WHERE %s
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT $%d
	`, strings.Join(clauses, " AND "), len(args)), args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	out := make([]ToolApproval, 0)
	for rows.Next() {
		var item ToolApproval
		var previewBytes, rawArgsBytes []byte
		if err := rows.Scan(
			&item.ID, &item.RequestID, &item.Namespace, &item.ExecutionID, &item.TaskID,
			&item.ConnectorID, &item.ConnectorSlug, &item.ToolName,
			&item.ArgumentsDigest, &previewBytes, &rawArgsBytes, &item.Status,
			&item.Decision, &item.DecisionBy, &item.DecisionReason,
			&item.AttentionMode, &item.ScheduleID, &item.ThreadID, &item.HarnessSessionID,
			&item.ReissuedFromID, &item.ExecutionState, &item.WaitActive,
			&item.ExpiresAt, &item.CreatedAt, &item.ResolvedAt,
			&item.ConnectorDisplayName, &item.ConnectorIconKey, &item.ConnectorIconURL,
			&item.ThreadTitle, &item.AgentID, &item.AgentName,
		); err != nil {
			return nil, "", err
		}
		item.ArgumentsPreview = json.RawMessage(previewBytes)
		item.ArgumentsJSON = json.RawMessage(rawArgsBytes)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	nextCursor := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		nextCursor = encodeApprovalCursor(last.CreatedAt, last.ID)
	}
	return out, nextCursor, nil
}

// ResolveToolApproval atomically transitions a pending approval in namespace to approved or denied,
// releases the matching executions.pending_input_request_id slot, and emits pg_notify.
func (s *Store) ResolveToolApproval(ctx context.Context, namespace, id, newStatus, decisionBy, decisionReason string) (ToolApproval, error) {
	decision := ApprovalDecisionAllowOnce
	if newStatus == ApprovalStatusDenied {
		decision = ApprovalDecisionDeny
	}
	appr, _, err := s.ResolveToolApprovalWithGrant(ctx, namespace, id, decision, "", decisionBy, decisionReason)
	return appr, err
}

// ResolveToolApprovalWithGrant resolves a pending approval with allow_once, always_allow, or deny.
// When decision is always_allow, a durable connector_tool_grants row is created atomically.
func (s *Store) ResolveToolApprovalWithGrant(ctx context.Context, namespace, id, decision, grantScope, decisionBy, decisionReason string) (ToolApproval, *ToolGrant, error) {
	var newStatus string
	switch decision {
	case "approve", ApprovalDecisionAllowOnce:
		decision = ApprovalDecisionAllowOnce
		newStatus = ApprovalStatusApproved
	case ApprovalDecisionAlwaysAllow:
		newStatus = ApprovalStatusApproved
	case ApprovalDecisionDeny:
		decision = ApprovalDecisionDeny
		newStatus = ApprovalStatusDenied
	default:
		return ToolApproval{}, nil, fmt.Errorf("%w: invalid approval decision %q", ErrInvalidInput, decision)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ToolApproval{}, nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	out, err := scanToolApproval(tx.QueryRow(ctx, `
		UPDATE connector_tool_approvals
		SET status = $3,
		    decision = $4,
		    decision_by = $5,
		    decision_reason = $6,
		    resolved_at = NOW()
		WHERE id = $1 AND namespace = $2 AND status = 'pending' AND expires_at > NOW()
		RETURNING `+approvalSelectColumns,
		id, namespace, newStatus, decision, decisionBy, decisionReason,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return ToolApproval{}, nil, ErrConflict
	}
	if err != nil {
		return ToolApproval{}, nil, err
	}

	var grant *ToolGrant
	if decision == ApprovalDecisionAlwaysAllow {
		scopeType := ""
		scopeID := ""
		switch grantScope {
		case GrantScopeSchedule:
			if out.ScheduleID == "" {
				return ToolApproval{}, nil, fmt.Errorf("%w: schedule grant requires a scheduleId", ErrInvalidInput)
			}
			scopeType = GrantScopeSchedule
			scopeID = out.ScheduleID
		case GrantScopeConnectorTool:
			scopeType = GrantScopeConnectorTool
			scopeID = ""
		default: // "" or GrantScopeAgentTool -> require task agent_id; never silently widen to workspace-wide.
			var taskAgentID string
			_ = tx.QueryRow(ctx, `SELECT COALESCE(agent_id, '') FROM tasks WHERE id = $1`, out.TaskID).Scan(&taskAgentID)
			if taskAgentID == "" {
				return ToolApproval{}, nil, fmt.Errorf("%w: agent_tool grant requires a task with an agentId", ErrInvalidInput)
			}
			scopeType = GrantScopeAgentTool
			scopeID = taskAgentID
		}
		grantID, idErr := newApprovalID("grant_")
		if idErr != nil {
			return ToolApproval{}, nil, idErr
		}
		var g ToolGrant
		err = tx.QueryRow(ctx, `
			INSERT INTO connector_tool_grants (
				id, namespace, connector_id, connector_slug, tool_name,
				scope_type, scope_id, granted_by, source_approval_id
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (namespace, connector_id, tool_name, scope_type, scope_id)
			WHERE revoked_at IS NULL
			DO UPDATE SET granted_by = EXCLUDED.granted_by
			RETURNING id, namespace, connector_id, connector_slug, tool_name,
			          scope_type, scope_id, granted_by, source_approval_id,
			          created_at, expires_at, revoked_at, revoked_by
		`, grantID, out.Namespace, out.ConnectorID, out.ConnectorSlug, out.ToolName,
			scopeType, scopeID, decisionBy, out.ID,
		).Scan(
			&g.ID, &g.Namespace, &g.ConnectorID, &g.ConnectorSlug, &g.ToolName,
			&g.ScopeType, &g.ScopeID, &g.GrantedBy, &g.SourceApprovalID,
			&g.CreatedAt, &g.ExpiresAt, &g.RevokedAt, &g.RevokedBy,
		)
		if err != nil {
			return ToolApproval{}, nil, err
		}
		grant = &g
	}

	_, _ = tx.Exec(ctx, `
		UPDATE executions
		SET status = 'running',
		    pending_input_request_id = '',
		    last_heartbeat_at = NOW()
		WHERE id = $1
		  AND status = 'waiting_for_input'
		  AND pending_input_request_id = $2
	`, out.ExecutionID, out.RequestID)

	if err := notifyApprovalTx(ctx, tx, ApprovalNotification{
		ID:          out.ID,
		RequestID:   out.RequestID,
		Namespace:   out.Namespace,
		ExecutionID: out.ExecutionID,
		Status:      out.Status,
	}); err != nil {
		return ToolApproval{}, nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return ToolApproval{}, nil, err
	}
	return out, grant, nil
}

// MarkApprovalWaitDetached flips wait_active=false when the inline 20s wait ends while the
// approval is still pending. The card remains pending until ExpiresAt (30m / 3h).
// Returns detached=true when a pending row was updated, or detached=false if already resolved.
func (s *Store) MarkApprovalWaitDetached(ctx context.Context, id string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var execID, reqID string
	err = tx.QueryRow(ctx, `
		UPDATE connector_tool_approvals
		SET wait_active = false
		WHERE id = $1 AND status = 'pending'
		RETURNING execution_id, request_id
	`, id).Scan(&execID, &reqID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, _ = tx.Exec(ctx, `
		UPDATE executions
		SET status = 'running',
		    pending_input_request_id = '',
		    last_heartbeat_at = NOW()
		WHERE id = $1
		  AND status = 'waiting_for_input'
		  AND pending_input_request_id = $2
	`, execID, reqID)
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// CancelOrExpireToolApproval atomically transitions a pending approval to cancelled or expired
// without requiring namespace scoping (used by the gateway on disconnect/timeout).
func (s *Store) CancelOrExpireToolApproval(ctx context.Context, id, newStatus, reason string) (ToolApproval, error) {
	if newStatus != ApprovalStatusCancelled && newStatus != ApprovalStatusExpired {
		return ToolApproval{}, fmt.Errorf("%w: invalid terminal status %q", ErrInvalidInput, newStatus)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ToolApproval{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	out, err := scanToolApproval(tx.QueryRow(ctx, `
		UPDATE connector_tool_approvals
		SET status = $2,
		    decision_reason = $3,
		    wait_active = false,
		    resolved_at = NOW()
		WHERE id = $1 AND status = 'pending'
		RETURNING `+approvalSelectColumns,
		id, newStatus, reason,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return ToolApproval{}, ErrConflict
	}
	if err != nil {
		return ToolApproval{}, err
	}

	_, _ = tx.Exec(ctx, `
		UPDATE executions
		SET status = 'running',
		    pending_input_request_id = '',
		    last_heartbeat_at = NOW()
		WHERE id = $1
		  AND status = 'waiting_for_input'
		  AND pending_input_request_id = $2
	`, out.ExecutionID, out.RequestID)

	if err := notifyApprovalTx(ctx, tx, ApprovalNotification{
		ID:          out.ID,
		RequestID:   out.RequestID,
		Namespace:   out.Namespace,
		ExecutionID: out.ExecutionID,
		Status:      out.Status,
	}); err != nil {
		return ToolApproval{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ToolApproval{}, err
	}
	return out, nil
}

// ReissueExpiredToolApproval creates a fresh pending approval with the exact same bound action
// and arguments_digest. Only expired approvals may be reissued; denied approvals return ErrConflict.
// Idempotent: if a pending reissue already exists for orig.ID, it returns that row instead of creating a duplicate.
func (s *Store) ReissueExpiredToolApproval(ctx context.Context, namespace, id string, newExpiresAt time.Time) (ToolApproval, error) {
	orig, err := s.GetToolApproval(ctx, namespace, id)
	if err != nil {
		return ToolApproval{}, err
	}
	if orig.Status != ApprovalStatusExpired {
		return ToolApproval{}, fmt.Errorf("%w: only expired approvals can be reissued (status=%s)", ErrConflict, orig.Status)
	}

	// Prevent concurrent double-clicks across replicas from creating duplicate pending reissues.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ToolApproval{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "reissue:"+orig.ID); err != nil {
		return ToolApproval{}, err
	}
	existing, err := scanToolApproval(tx.QueryRow(ctx, `
		SELECT `+approvalSelectColumns+`
		FROM connector_tool_approvals
		WHERE reissued_from_id = $1 AND namespace = $2 AND status = 'pending'
		ORDER BY created_at DESC
		LIMIT 1
	`, orig.ID, namespace))
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ToolApproval{}, err
	}
	// Hold the transaction-scoped advisory lock across the duplicate check and insert
	// so concurrent double-clicks across replicas cannot create two pending reissues.
	if newExpiresAt.IsZero() {
		newExpiresAt = time.Now().Add(ApprovalExpiryForMode(orig.AttentionMode))
	}
	waitFalse := false
	fresh, err := s.claimToolApprovalInTx(ctx, tx, ApprovalRequest{
		Namespace:        orig.Namespace,
		ExecutionID:      orig.ExecutionID,
		TaskID:           orig.TaskID,
		ConnectorID:      orig.ConnectorID,
		ConnectorSlug:    orig.ConnectorSlug,
		ToolName:         orig.ToolName,
		ArgumentsDigest:  orig.ArgumentsDigest,
		ArgumentsPreview: orig.ArgumentsPreview,
		ArgumentsJSON:    orig.ArgumentsJSON,
		AttentionMode:    orig.AttentionMode,
		ScheduleID:       orig.ScheduleID,
		ThreadID:         orig.ThreadID,
		HarnessSessionID: orig.HarnessSessionID,
		ReissuedFromID:   orig.ID,
		WaitActive:       &waitFalse,
		ExpiresAt:        newExpiresAt,
	})
	if err != nil {
		return ToolApproval{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ToolApproval{}, err
	}
	return fresh, nil
}

// claimToolApprovalInTx inserts a pending approval row and emits an outbox event within tx.
func (s *Store) claimToolApprovalInTx(ctx context.Context, tx pgx.Tx, req ApprovalRequest) (ToolApproval, error) {
	if req.ExecutionID == "" || req.Namespace == "" || req.ConnectorID == "" || req.ToolName == "" {
		return ToolApproval{}, fmt.Errorf("%w: missing required approval fields", ErrInvalidInput)
	}
	id, err := newApprovalID("appr_")
	if err != nil {
		return ToolApproval{}, err
	}
	reqID, err := newApprovalID(ApprovalRequestIDPrefix)
	if err != nil {
		return ToolApproval{}, err
	}
	preview := req.ArgumentsPreview
	if len(preview) == 0 {
		preview = json.RawMessage(`{}`)
	}
	rawArgs := req.ArgumentsJSON
	if len(rawArgs) == 0 {
		rawArgs = preview
	}
	mode := req.AttentionMode
	if mode != ApprovalAttentionBackground {
		mode = ApprovalAttentionForeground
	}

	threadID := req.ThreadID
	scheduleID := req.ScheduleID
	harnessSessionID := req.HarnessSessionID
	if threadID == "" || harnessSessionID == "" {
		_ = tx.QueryRow(ctx, `
			SELECT COALESCE(e.thread_id, ''), COALESCE(th.harness_session_id, '')
			FROM executions e
			LEFT JOIN threads th ON th.id = e.thread_id
			WHERE e.id = $1
		`, req.ExecutionID).Scan(&threadID, &harnessSessionID)
	}

	// Dedup identical in-flight pending approvals (e.g., harness MCP client retrying after timeout).
	if req.ReissuedFromID == "" {
		dedupKey := "claim:" + req.ExecutionID + ":" + req.ConnectorID + ":" + req.ToolName + ":" + req.ArgumentsDigest
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, dedupKey); err != nil {
			return ToolApproval{}, err
		}
		existing, eErr := scanToolApproval(tx.QueryRow(ctx, `
			SELECT `+approvalSelectColumns+`
			FROM connector_tool_approvals
			WHERE execution_id = $1
			  AND connector_id = $2
			  AND tool_name = $3
			  AND arguments_digest = $4
			  AND status = 'pending'
			  AND expires_at > NOW()
			ORDER BY created_at DESC
			LIMIT 1
		`, req.ExecutionID, req.ConnectorID, req.ToolName, req.ArgumentsDigest))
		if eErr == nil {
			return existing, nil
		}
		if !errors.Is(eErr, pgx.ErrNoRows) {
			return ToolApproval{}, eErr
		}
	}

	waitActive := true
	if req.WaitActive != nil {
		waitActive = *req.WaitActive
	}
	if waitActive {
		_, _ = tx.Exec(ctx, `
			UPDATE executions
			SET status = 'waiting_for_input',
			    pending_input_request_id = $2,
			    last_heartbeat_at = NOW()
			WHERE id = $1
			  AND status = 'running'
			  AND pending_input_request_id = ''
		`, req.ExecutionID, reqID)
	}

	out, err := scanToolApproval(tx.QueryRow(ctx, `
		INSERT INTO connector_tool_approvals (
			id, request_id, namespace, execution_id, task_id,
			connector_id, connector_slug, tool_name,
			arguments_digest, arguments_preview, arguments_json, status,
			attention_mode, schedule_id, thread_id, harness_session_id,
			reissued_from_id, execution_state, wait_active, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,'none',$18,$19)
		RETURNING `+approvalSelectColumns,
		id, reqID, req.Namespace, req.ExecutionID, req.TaskID,
		req.ConnectorID, req.ConnectorSlug, req.ToolName,
		req.ArgumentsDigest, []byte(preview), []byte(rawArgs), ApprovalStatusPending,
		mode, scheduleID, threadID, harnessSessionID,
		req.ReissuedFromID, waitActive, req.ExpiresAt,
	))
	if err != nil {
		return ToolApproval{}, err
	}
	if err := notifyApprovalTx(ctx, tx, ApprovalNotification{
		ID:          out.ID,
		RequestID:   out.RequestID,
		Namespace:   out.Namespace,
		ExecutionID: out.ExecutionID,
		Status:      out.Status,
	}); err != nil {
		return ToolApproval{}, err
	}
	return out, nil
}

// ClaimApprovalExecution atomically transitions an approved detached card from
// execution_state='none' to 'executing' so it executes at most once across replicas.
func (s *Store) ClaimApprovalExecution(ctx context.Context, namespace, id string) (ToolApproval, error) {
	out, err := scanToolApproval(s.pool.QueryRow(ctx, `
		UPDATE connector_tool_approvals
		SET execution_state = 'executing'
		WHERE id = $1 AND namespace = $2 AND status = 'approved' AND execution_state = 'none'
		RETURNING `+approvalSelectColumns, id, namespace))
	if errors.Is(err, pgx.ErrNoRows) {
		return ToolApproval{}, ErrConflict
	}
	return out, err
}

// FinishApprovalExecution records the terminal execution_state ('executed' or 'failed')
// and bounded result summary for a replayed approval.
func (s *Store) FinishApprovalExecution(ctx context.Context, id, state string, summary json.RawMessage) error {
	if len(summary) == 0 {
		summary = json.RawMessage(`{}`)
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE connector_tool_approvals
		SET execution_state = $2,
		    result_summary = $3
		WHERE id = $1
	`, id, state, []byte(summary))
	return err
}

// SupersedePendingScheduleApprovals cancels older pending approvals parked for a recurring schedule.
func (s *Store) SupersedePendingScheduleApprovals(ctx context.Context, scheduleID string) (int, error) {
	if strings.TrimSpace(scheduleID) == "" {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		UPDATE connector_tool_approvals
		SET status = 'superseded',
		    decision_reason = 'superseded_by_newer_run',
		    wait_active = false,
		    resolved_at = NOW()
		WHERE schedule_id = $1 AND status = 'pending'
		RETURNING id, request_id, namespace, execution_id
	`, scheduleID)
	if err != nil {
		return 0, err
	}
	type rowItem struct{ id, reqID, ns, execID string }
	var items []rowItem
	for rows.Next() {
		var it rowItem
		if err := rows.Scan(&it.id, &it.reqID, &it.ns, &it.execID); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, it := range items {
		_, _ = tx.Exec(ctx, `
			UPDATE executions
			SET status = 'running',
			    pending_input_request_id = '',
			    last_heartbeat_at = NOW()
			WHERE id = $1
			  AND status = 'waiting_for_input'
			  AND pending_input_request_id = $2
		`, it.execID, it.reqID)
		if err := notifyApprovalTx(ctx, tx, ApprovalNotification{
			ID:          it.id,
			RequestID:   it.reqID,
			Namespace:   it.ns,
			ExecutionID: it.execID,
			Status:      ApprovalStatusSuperseded,
		}); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(items), nil
}

// HasActiveToolGrant reports whether a durable non-revoked, non-expired standing grant covers
// (namespace, connectorID, toolName) globally or for scheduleID.
func (s *Store) HasActiveToolGrant(ctx context.Context, namespace, connectorID, toolName, scheduleID string) (bool, error) {
	return s.HasActiveToolGrantForTask(ctx, namespace, connectorID, toolName, "", scheduleID)
}

// HasActiveToolGrantForTask checks workspace-wide, per-agent (via taskID), and per-schedule grants.
func (s *Store) HasActiveToolGrantForTask(ctx context.Context, namespace, connectorID, toolName, taskID, scheduleID string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM connector_tool_grants g
			WHERE g.namespace = $1
			  AND g.connector_id = $2
			  AND g.tool_name = $3
			  AND g.revoked_at IS NULL
			  AND (g.expires_at IS NULL OR g.expires_at > NOW())
			  AND (
			      g.scope_type = 'connector_tool'
			      OR (g.scope_type = 'schedule' AND g.scope_id = $4 AND $4 <> '')
			      OR (g.scope_type = 'agent_tool' AND $5 <> '' AND g.scope_id = (SELECT COALESCE(agent_id, '') FROM tasks WHERE id = $5))
			  )
		)
	`, namespace, connectorID, toolName, scheduleID, taskID).Scan(&ok)
	return ok, err
}

// ListToolGrants lists standing grants in a namespace.
func (s *Store) ListToolGrants(ctx context.Context, namespace string, includeRevoked bool, limit int) ([]ToolGrant, error) {
	return s.ListToolGrantsForAgent(ctx, namespace, "", includeRevoked, limit)
}

// ListToolGrantsForAgent lists standing grants in a namespace, optionally filtered to agentID
// (returns only that agent's agent_tool grants plus any workspace-wide connector_tool grants).
func (s *Store) ListToolGrantsForAgent(ctx context.Context, namespace, agentID string, includeRevoked bool, limit int) ([]ToolGrant, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	args := []any{namespace}
	clauses := []string{"g.namespace = $1"}
	if !includeRevoked {
		clauses = append(clauses, "g.revoked_at IS NULL")
	}
	if aid := strings.TrimSpace(agentID); aid != "" {
		args = append(args, aid)
		clauses = append(clauses, fmt.Sprintf("(g.scope_type = 'connector_tool' OR (g.scope_type = 'agent_tool' AND g.scope_id = $%d))", len(args)))
	}
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT g.id, g.namespace, g.connector_id, g.connector_slug, g.tool_name,
		       g.scope_type, g.scope_id, g.granted_by, g.source_approval_id,
		       g.created_at, g.expires_at, g.revoked_at, g.revoked_by,
		       COALESCE(c.display_name, ''), COALESCE(c.icon_key, ''), COALESCE(c.icon_url, ''),
		       COALESCE(ag.name, '')
		FROM connector_tool_grants g
		LEFT JOIN connectors c ON c.id = g.connector_id
		LEFT JOIN agents ag ON g.scope_type = 'agent_tool' AND ag.id = g.scope_id
		WHERE %s
		ORDER BY g.created_at DESC
		LIMIT $%d
	`, strings.Join(clauses, " AND "), len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ToolGrant, 0)
	for rows.Next() {
		var g ToolGrant
		if err := rows.Scan(
			&g.ID, &g.Namespace, &g.ConnectorID, &g.ConnectorSlug, &g.ToolName,
			&g.ScopeType, &g.ScopeID, &g.GrantedBy, &g.SourceApprovalID,
			&g.CreatedAt, &g.ExpiresAt, &g.RevokedAt, &g.RevokedBy,
			&g.ConnectorDisplayName, &g.ConnectorIconKey, &g.ConnectorIconURL,
			&g.AgentName,
		); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// RevokeToolGrant revokes a standing grant scoped to namespace.
func (s *Store) RevokeToolGrant(ctx context.Context, namespace, id, revokedBy string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE connector_tool_grants
		SET revoked_at = NOW(),
		    revoked_by = $3
		WHERE id = $1 AND namespace = $2 AND revoked_at IS NULL
	`, id, namespace, revokedBy)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeScheduleToolGrants revokes all active standing grants scoped to scheduleID.
func (s *Store) RevokeScheduleToolGrants(ctx context.Context, scheduleID, revokedBy string) (int, error) {
	if strings.TrimSpace(scheduleID) == "" {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE connector_tool_grants
		SET revoked_at = NOW(),
		    revoked_by = $2
		WHERE scope_type = 'schedule' AND scope_id = $1 AND revoked_at IS NULL
	`, scheduleID, revokedBy)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// ExpireStaleToolApprovals expires all pending approvals past expires_at and clears their
// matching executions.pending_input_request_id slot (fail closed, never auto-approve).
func (s *Store) ExpireStaleToolApprovals(ctx context.Context) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		UPDATE connector_tool_approvals
		SET status = 'expired',
		    decision_reason = 'approval_expired',
		    wait_active = false,
		    resolved_at = NOW()
		WHERE status = 'pending' AND expires_at <= NOW()
		RETURNING id, request_id, namespace, execution_id
	`)
	if err != nil {
		return 0, err
	}
	type expiredRow struct{ id, reqID, ns, execID string }
	var expired []expiredRow
	for rows.Next() {
		var r expiredRow
		if err := rows.Scan(&r.id, &r.reqID, &r.ns, &r.execID); err != nil {
			rows.Close()
			return 0, err
		}
		expired = append(expired, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, r := range expired {
		_, _ = tx.Exec(ctx, `
			UPDATE executions
			SET status = 'running',
			    pending_input_request_id = '',
			    last_heartbeat_at = NOW()
			WHERE id = $1
			  AND status = 'waiting_for_input'
			  AND pending_input_request_id = $2
		`, r.execID, r.reqID)
		if err := notifyApprovalTx(ctx, tx, ApprovalNotification{
			ID:          r.id,
			RequestID:   r.reqID,
			Namespace:   r.ns,
			ExecutionID: r.execID,
			Status:      ApprovalStatusExpired,
		}); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(expired), nil
}

// VerifyActiveForApproval re-verifies in Postgres that the capability token is active,
// unrevoked, unexpired, and its execution is still running.
func (s *Store) VerifyActiveForApproval(ctx context.Context, capID string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM connector_capabilities c
			JOIN executions e ON e.id = c.execution_id
			WHERE c.id = $1
			  AND c.state = 'active'
			  AND c.revoked_at IS NULL
			  AND c.expires_at > NOW()
			  AND e.status = 'running'
		)
	`, capID).Scan(&ok)
	return ok, err
}

func notifyApprovalTx(ctx context.Context, tx pgx.Tx, n ApprovalNotification) error {
	var eventID int64
	if err := tx.QueryRow(ctx, `
		INSERT INTO connector_approval_events (approval_id, namespace, status)
		VALUES ($1, $2, $3)
		RETURNING id
	`, n.ID, n.Namespace, n.Status).Scan(&eventID); err != nil {
		return err
	}
	n.EventID = eventID
	payload, err := json.Marshal(n)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `SELECT pg_notify($1, $2)`, ApprovalNotifyChannel, string(payload))
	return err
}

// ListApprovalEventsAfter returns durable outbox events in namespace with id > afterID.
func (s *Store) ListApprovalEventsAfter(ctx context.Context, namespace string, afterID int64, limit int) ([]ApprovalOutboxEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, approval_id, namespace, status, created_at
		FROM connector_approval_events
		WHERE namespace = $1 AND id > $2
		ORDER BY id ASC
		LIMIT $3
	`, namespace, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ApprovalOutboxEvent, 0)
	for rows.Next() {
		var ev ApprovalOutboxEvent
		if err := rows.Scan(&ev.ID, &ev.ApprovalID, &ev.Namespace, &ev.Status, &ev.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// LatestApprovalEventID returns the current highest outbox event id in namespace (0 if empty).
func (s *Store) LatestApprovalEventID(ctx context.Context, namespace string) (int64, error) {
	var maxID int64
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(MAX(id), 0)
		FROM connector_approval_events
		WHERE namespace = $1
	`, namespace).Scan(&maxID)
	return maxID, err
}

// ApprovalNotifier fans out pg_notify events on ApprovalNotifyChannel to local waiters.
type ApprovalNotifier struct {
	mu        sync.Mutex
	waiters   map[string][]chan struct{}
	nsWaiters map[string][]chan struct{}
	logger    *slog.Logger
}

// NewApprovalNotifier creates an in-process fan-out hub for approval notifications.
func NewApprovalNotifier(logger *slog.Logger) *ApprovalNotifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &ApprovalNotifier{
		waiters:   make(map[string][]chan struct{}),
		nsWaiters: make(map[string][]chan struct{}),
		logger:    logger,
	}
}

// SubscribeNamespace registers a buffered wakeup channel for any approval change in namespace.
func (n *ApprovalNotifier) SubscribeNamespace(namespace string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	n.nsWaiters[namespace] = append(n.nsWaiters[namespace], ch)
	n.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			n.mu.Lock()
			list := n.nsWaiters[namespace]
			for i, item := range list {
				if item == ch {
					n.nsWaiters[namespace] = append(list[:i], list[i+1:]...)
					break
				}
			}
			if len(n.nsWaiters[namespace]) == 0 {
				delete(n.nsWaiters, namespace)
			}
			n.mu.Unlock()
		})
	}
}

// NotifyNamespace wakes all local SSE subscribers for namespace.
func (n *ApprovalNotifier) NotifyNamespace(namespace string) {
	n.mu.Lock()
	list := append([]chan struct{}(nil), n.nsWaiters[namespace]...)
	n.mu.Unlock()
	for _, ch := range list {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Subscribe registers a buffered notification channel for approvalID.
func (n *ApprovalNotifier) Subscribe(approvalID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	n.mu.Lock()
	n.waiters[approvalID] = append(n.waiters[approvalID], ch)
	n.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			n.mu.Lock()
			list := n.waiters[approvalID]
			for i, item := range list {
				if item == ch {
					n.waiters[approvalID] = append(list[:i], list[i+1:]...)
					break
				}
			}
			if len(n.waiters[approvalID]) == 0 {
				delete(n.waiters, approvalID)
			}
			n.mu.Unlock()
		})
	}
}

// Notify wakes all local waiters registered for approvalID.
func (n *ApprovalNotifier) Notify(approvalID string) {
	n.mu.Lock()
	list := append([]chan struct{}(nil), n.waiters[approvalID]...)
	n.mu.Unlock()
	for _, ch := range list {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// RunListenLoop listens on ApprovalNotifyChannel using a dedicated Postgres connection
// and fans out events until ctx is cancelled.
func (n *ApprovalNotifier) RunListenLoop(ctx context.Context, listenURL string) {
	for ctx.Err() == nil {
		if err := n.listenOnce(ctx, listenURL); err != nil && ctx.Err() == nil {
			n.logger.Warn("approval LISTEN loop error; reconnecting", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}

func (n *ApprovalNotifier) listenOnce(ctx context.Context, listenURL string) error {
	conn, err := pgx.Connect(ctx, listenURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()

	if _, err := conn.Exec(ctx, "LISTEN "+ApprovalNotifyChannel); err != nil {
		return err
	}
	for ctx.Err() == nil {
		notif, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		var payload ApprovalNotification
		if err := json.Unmarshal([]byte(notif.Payload), &payload); err != nil {
			continue
		}
		if payload.ID != "" {
			n.Notify(payload.ID)
		}
		if payload.Namespace != "" {
			n.NotifyNamespace(payload.Namespace)
		}
	}
	return nil
}

// awaitToolApproval enforces "ask" rules with standing grant bypass and hybrid wait:
//  1. Active durable standing grant -> allow immediately (reason="standing_grant").
//  2. Create pending approval card with tiered expiresAt (30m foreground / 3h background).
//  3. Fast-path inline wait up to min(20s, remainingCapabilityTTL).
//     - Approved within 20s -> re-verify & forward immediately inline.
//     - Denied / superseded -> fail closed immediately.
//     - Still pending at 20s -> detach waiter (wait_active=false) WITHOUT expiring the card!
//     Return a structured approval_pending MCP result telling the caller the card stays pending until expiresAt.
func (b *Broker) awaitToolApproval(
	w http.ResponseWriter,
	r *http.Request,
	capRow Capability,
	conn Connector,
	parsed parsedMCPRequest,
	event *AuditEvent,
	start time.Time,
) bool {
	if b.approvals == nil || capRow.ExecutionID == "" {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusOK
		event.Reason = "approval_unavailable"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return false
		}
		writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorApprovalDenied, "tool approval required but unavailable"))
		return false
	}

	// 1. Check durable standing grants ("always_allow", including per-agent scopes).
	if granted := b.hasActiveStandingGrant(r.Context(), capRow.Namespace, conn.ID, parsed.ToolName, capRow.TaskID); granted {
		auditGrant := *event
		auditGrant.Decision = DecisionAllow
		auditGrant.StatusCode = http.StatusOK
		auditGrant.Reason = "standing_grant"
		auditGrant.LatencyMS = int(time.Since(start).Milliseconds())
		return b.recordAuditFailClosed(r.Context(), w, auditGrant)
	}

	waitTimeout := DefaultApprovalWaitTimeout
	if !capRow.ExpiresAt.IsZero() {
		rem := time.Until(capRow.ExpiresAt)
		if rem <= 0 {
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusOK
			event.Reason = "approval_capability_expired"
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, *event) {
				return false
			}
			writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorApprovalDenied, "capability expired before approval"))
			return false
		}
		if rem < waitTimeout {
			waitTimeout = rem
		}
	}

	digest, preview := ComputeArgumentsDigestAndPreview(parsed.Arguments)
	rawArgs := computeCanonicalArgumentsJSON(parsed.Arguments)
	mode := ApprovalAttentionForeground
	cardExpiry := time.Now().Add(ApprovalExpiryForMode(mode))
	waitDeadline := time.Now().Add(waitTimeout)

	appr, err := b.approvals.ClaimToolApproval(r.Context(), ApprovalRequest{
		Namespace:        capRow.Namespace,
		ExecutionID:      capRow.ExecutionID,
		TaskID:           capRow.TaskID,
		ConnectorID:      conn.ID,
		ConnectorSlug:    conn.Slug,
		ToolName:         parsed.ToolName,
		ArgumentsDigest:  digest,
		ArgumentsPreview: preview,
		ArgumentsJSON:    rawArgs,
		AttentionMode:    mode,
		ExpiresAt:        cardExpiry,
	})
	if err != nil {
		b.logger.Error("failed to claim tool approval", "execution_id", capRow.ExecutionID, "tool", parsed.ToolName, "error", err)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = "approval_claim_failed"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return false
		}
		writeJSONError(w, http.StatusBadGateway, "approval unavailable")
		return false
	}

	status := b.waitForApprovalDecision(r.Context(), appr.Namespace, appr.ID, waitDeadline)
	cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(r.Context()), approvalCleanupTimeout)
	defer cleanupCancel()

	switch status {
	case ApprovalStatusApproved:
		return b.finalizeApprovedInline(r.Context(), cleanupCtx, w, capRow, conn, parsed, event, start)

	case ApprovalStatusDenied:
		event.Decision = DecisionAsk
		event.StatusCode = http.StatusOK
		event.Reason = "denied"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(cleanupCtx, w, *event) {
			return false
		}
		writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorApprovalDenied, "tool call denied by user; do not retry or route around this denial"))
		return false

	case ApprovalStatusSuperseded:
		event.Decision = DecisionAsk
		event.StatusCode = http.StatusOK
		event.Reason = "superseded"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(cleanupCtx, w, *event) {
			return false
		}
		writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorApprovalDenied, "approval superseded by a newer run"))
		return false

	case ApprovalStatusCancelled:
		if detacher, ok := b.approvals.(ApprovalWaitDetacher); ok {
			_, _ = detacher.MarkApprovalWaitDetached(cleanupCtx, appr.ID)
		} else {
			_, _ = b.approvals.CancelOrExpireToolApproval(cleanupCtx, appr.ID, ApprovalStatusCancelled, "client_disconnected")
		}
		event.Decision = DecisionAsk
		event.StatusCode = http.StatusOK
		event.Reason = "detached_client_disconnect"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		_ = b.recordAuditFailClosed(cleanupCtx, w, *event)
		return false

	default: // inline wait window elapsed: keep approval card pending until cardExpiry!
		if detacher, ok := b.approvals.(ApprovalWaitDetacher); ok {
			detached, dErr := detacher.MarkApprovalWaitDetached(cleanupCtx, appr.ID)
			if dErr == nil && !detached {
				// Race guard: user resolved right as the inline wait timed out while wait_active=true.
				if latest, gErr := b.approvals.GetToolApproval(cleanupCtx, capRow.Namespace, appr.ID); gErr == nil {
					if latest.Status == ApprovalStatusApproved {
						return b.finalizeApprovedInline(r.Context(), cleanupCtx, w, capRow, conn, parsed, event, start)
					}
					if latest.Status == ApprovalStatusDenied {
						event.Decision = DecisionAsk
						event.StatusCode = http.StatusOK
						event.Reason = "denied"
						event.LatencyMS = int(time.Since(start).Milliseconds())
						if !b.recordAuditFailClosed(cleanupCtx, w, *event) {
							return false
						}
						writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorApprovalDenied, "tool call denied by user; do not retry or route around this denial"))
						return false
					}
				}
			}
		}
		b.handleDetachedApprovalPending(cleanupCtx, w, appr.ID, parsed.ID, cardExpiry, event, start)
		return false
	}
}

func (b *Broker) finalizeApprovedInline(
	reqCtx, cleanupCtx context.Context,
	w http.ResponseWriter,
	capRow Capability,
	conn Connector,
	parsed parsedMCPRequest,
	event *AuditEvent,
	start time.Time,
) bool {
	active, vErr := b.approvals.VerifyActiveForApproval(reqCtx, capRow.ID)
	if vErr != nil || !active {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusOK
		event.Reason = "approval_execution_inactive"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(cleanupCtx, w, *event) {
			return false
		}
		writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorApprovalDenied, "execution or capability is no longer active"))
		return false
	}
	if b.resolver != nil {
		latestConn, latestBinding, rErr := b.resolver.ResolveConnectorAndBinding(reqCtx, capRow.Namespace, conn.Slug, capRow)
		if rErr != nil || !latestConn.Enabled || !latestBinding.Enabled {
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusOK
			event.Reason = "approval_policy_revoked"
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(cleanupCtx, w, *event) {
				return false
			}
			writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorApprovalDenied, "connector disabled while awaiting approval"))
			return false
		}
		if EvaluateToolPolicyDecision(latestConn.AllowedTools, latestBinding.AllowedTools, parsed.ToolName) == EffectDeny {
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusOK
			event.Reason = "tool_denied_after_approval"
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(cleanupCtx, w, *event) {
				return false
			}
			writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorToolDenied, "tool access denied"))
			return false
		}
	}
	auditApproved := *event
	auditApproved.Decision = DecisionAsk
	auditApproved.StatusCode = http.StatusOK
	auditApproved.Reason = "approved"
	auditApproved.LatencyMS = int(time.Since(start).Milliseconds())
	return b.recordAuditFailClosed(reqCtx, w, auditApproved)
}

func (b *Broker) hasActiveStandingGrant(ctx context.Context, namespace, connectorID, toolName, taskID string) bool {
	if taskChecker, ok := b.approvals.(TaskStandingGrantChecker); ok {
		granted, err := taskChecker.HasActiveToolGrantForTask(ctx, namespace, connectorID, toolName, taskID, "")
		return err == nil && granted
	}
	if checker, ok := b.approvals.(StandingGrantChecker); ok {
		granted, err := checker.HasActiveToolGrant(ctx, namespace, connectorID, toolName, "")
		return err == nil && granted
	}
	return false
}

func (b *Broker) handleDetachedApprovalPending(
	cleanupCtx context.Context,
	w http.ResponseWriter,
	approvalID string,
	rpcID any,
	cardExpiry time.Time,
	event *AuditEvent,
	start time.Time,
) {
	event.Decision = DecisionAsk
	event.StatusCode = http.StatusOK
	event.Reason = "pending_async"
	event.LatencyMS = int(time.Since(start).Milliseconds())
	if !b.recordAuditFailClosed(cleanupCtx, w, *event) {
		return
	}
	// Return a normal structured MCP tool result (not a JSON-RPC error) so every harness
	// passes the exact status to the LLM instead of showing a generic gateway failure.
	msg := "Action paused for user approval. Stop calling this tool for this attempt. Do not retry, delegate, or work around it. Tell the user in one short sentence what action is waiting for their approval; omit internal approval IDs and timestamps unless asked."
	textJSON, _ := json.Marshal(map[string]any{
		"status":     "approval_pending",
		"approvalId": approvalID,
		"expiresAt":  cardExpiry.UTC().Format(time.RFC3339),
		"message":    msg,
	})
	resPayload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      rpcID,
		"result": map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": string(textJSON)},
			},
			"isError": false,
		},
	})
	writeJSONRPCPayload(w, resPayload)
}

func (b *Broker) waitForApprovalDecision(ctx context.Context, namespace, approvalID string, deadline time.Time) string {
	var notifyCh <-chan struct{}
	var unsub func()
	if b.approvalNotifier != nil {
		notifyCh, unsub = b.approvalNotifier.Subscribe(approvalID)
		defer unsub()
	}

	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	ticker := time.NewTicker(approvalPollInterval)
	defer ticker.Stop()

	for {
		if ctx.Err() != nil {
			return ApprovalStatusCancelled
		}
		appr, err := b.approvals.GetToolApproval(ctx, namespace, approvalID)
		if err == nil && appr.Status != ApprovalStatusPending {
			return appr.Status
		}
		if !time.Now().Before(deadline) {
			return ApprovalStatusPending
		}
		select {
		case <-ctx.Done():
			return ApprovalStatusCancelled
		case <-timer.C:
			return ApprovalStatusPending
		case <-notifyCh:
		case <-ticker.C:
		}
	}
}
