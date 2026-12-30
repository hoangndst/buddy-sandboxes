package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	// PlatformMCPTokenPrefix identifies raw Platform MCP capability tokens.
	PlatformMCPTokenPrefix = "bmcp_"

	// PlatformMCP scope constants.
	PlatformMCPScopeConnectorsRead = "connectors:read"
	PlatformMCPScopeSchedulesRead  = "schedules:read"
	PlatformMCPScopeSchedulesWrite = "schedules:write"
	PlatformMCPScopeMemoriesRead   = "memories:read"
	PlatformMCPScopeMemoriesWrite  = "memories:write"

	// PlatformMCP capability lifecycle states.
	PlatformMCPStatePending = "pending"
	PlatformMCPStateActive  = "active"
	PlatformMCPStateRevoked = "revoked"
	PlatformMCPStateExpired = "expired"

	// PlatformMCP audit decision values.
	PlatformMCPDecisionAllow = "allow"
	PlatformMCPDecisionDeny  = "deny"
	PlatformMCPDecisionError = "error"

	defaultPlatformMCPScheduleLimit = 100
)

// ErrPlatformMCPUnauthorized is returned when a Platform MCP capability token is invalid,
// inactive, revoked, expired, or its bound user is disabled / no longer a namespace member.
var ErrPlatformMCPUnauthorized = errors.New("platform mcp unauthorized")

// PlatformMCPCapability represents an issued internal Platform MCP capability token row.
type PlatformMCPCapability struct {
	ID                  string     `json:"id"`
	TokenHash           []byte     `json:"-"`
	Namespace           string     `json:"namespace"`
	UserID              string     `json:"userId"`
	ExecutionID         string     `json:"executionId"`
	TaskID              string     `json:"taskId"`
	AgentID             string     `json:"agentId,omitempty"`
	ThreadID            string     `json:"threadId,omitempty"`
	WorkspaceName       string     `json:"workspaceName,omitempty"`
	ParentScheduleID    string     `json:"parentScheduleId,omitempty"`
	SandboxName         string     `json:"sandboxName"`
	CreationID          string     `json:"creationId"`
	SandboxUID          string     `json:"sandboxUid,omitempty"`
	Scopes              []string   `json:"scopes"`
	MutationCount       int        `json:"mutationCount"`
	MaxMutations        int        `json:"maxMutations"`
	MemoryMutationCount int        `json:"memoryMutationCount"`
	MaxMemoryMutations  int        `json:"maxMemoryMutations"`
	State               string     `json:"state"`
	ExpiresAt           time.Time  `json:"expiresAt"`
	RevokedAt           *time.Time `json:"revokedAt,omitempty"`
	CreatedAt           time.Time  `json:"createdAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
}

// HasScope reports whether the capability includes the requested scope.
func (c *PlatformMCPCapability) HasScope(scope string) bool {
	if c == nil || scope == "" {
		return false
	}
	return slices.Contains(c.Scopes, scope)
}

// IssuePlatformMCPCapabilityInput specifies parameters for issuing a capability token.
type IssuePlatformMCPCapabilityInput struct {
	Namespace          string
	UserID             string
	ExecutionID        string
	TaskID             string
	AgentID            string
	ThreadID           string
	WorkspaceName      string
	ParentScheduleID   string
	SandboxName        string
	CreationID         string
	Scopes             []string
	MaxMutations       int
	MaxMemoryMutations int
	ExpiresAt          time.Time
}

// PlatformMCPAuditEvent represents a single append-only audit log entry.
type PlatformMCPAuditEvent struct {
	EventID          string
	Namespace        string
	CapabilityID     string
	UserID           string
	ExecutionID      string
	TaskID           string
	AgentID          string
	ThreadID         string
	ParentScheduleID string
	SandboxName      string
	ToolName         string
	TargetID         string
	Decision         string
	Reason           string
	LatencyMS        int
	RequestID        string
}

// PlatformMCPScheduleSummary is the read-only schedule view exposed to Platform MCP v1.
// It intentionally omits Prompt to prevent leaking instructions across threads or agents.
type PlatformMCPScheduleSummary struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	CronExpr          string     `json:"cronExpr"`
	Timezone          string     `json:"timezone"`
	AgentID           string     `json:"agentId"`
	ThreadID          *string    `json:"threadId,omitempty"`
	WorkspaceName     string     `json:"workspaceName,omitempty"`
	ConcurrencyPolicy string     `json:"concurrencyPolicy"`
	Suspended         bool       `json:"suspended"`
	NextRunAt         time.Time  `json:"nextRunAt"`
	LastRunAt         *time.Time `json:"lastRunAt,omitempty"`
	LastTaskID        *string    `json:"lastTaskId,omitempty"`
}

// GeneratePlatformMCPToken creates a fresh bmcp_-prefixed random token and its SHA-256 digest.
func GeneratePlatformMCPToken() (string, []byte, error) {
	var rawBytes [32]byte
	if _, err := rand.Read(rawBytes[:]); err != nil {
		return "", nil, fmt.Errorf("generate platform mcp token: %w", err)
	}
	raw := PlatformMCPTokenPrefix + base64.RawURLEncoding.EncodeToString(rawBytes[:])
	return raw, HashPlatformMCPToken(raw), nil
}

// HashPlatformMCPToken returns the SHA-256 digest of a raw Platform MCP token.
func HashPlatformMCPToken(raw string) []byte {
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

func generatePlatformMCPID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

const platformMCPCapabilityColumns = `
	id, token_hash, namespace, user_id, execution_id, task_id,
	agent_id, thread_id, parent_schedule_id, sandbox_name, creation_id, sandbox_uid,
	scopes, mutation_count, max_mutations, memory_mutation_count, max_memory_mutations,
	workspace_name, state, expires_at, revoked_at, created_at, updated_at
`

func scanPlatformMCPCapability(row pgx.Row) (*PlatformMCPCapability, error) {
	var c PlatformMCPCapability
	if err := row.Scan(
		&c.ID, &c.TokenHash, &c.Namespace, &c.UserID, &c.ExecutionID, &c.TaskID,
		&c.AgentID, &c.ThreadID, &c.ParentScheduleID, &c.SandboxName, &c.CreationID, &c.SandboxUID,
		&c.Scopes, &c.MutationCount, &c.MaxMutations, &c.MemoryMutationCount, &c.MaxMemoryMutations,
		&c.WorkspaceName, &c.State, &c.ExpiresAt, &c.RevokedAt, &c.CreatedAt, &c.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if c.Scopes == nil {
		c.Scopes = []string{}
	}
	return &c, nil
}

// IssuePlatformMCPCapability creates a pending Platform MCP capability token and returns the raw token.
func (p *Postgres) IssuePlatformMCPCapability(ctx context.Context, in IssuePlatformMCPCapabilityInput) (string, *PlatformMCPCapability, error) {
	ns := strings.TrimSpace(in.Namespace)
	userID := strings.TrimSpace(in.UserID)
	execID := strings.TrimSpace(in.ExecutionID)
	taskID := strings.TrimSpace(in.TaskID)
	sbxName := strings.TrimSpace(in.SandboxName)
	creationID := strings.TrimSpace(in.CreationID)
	if ns == "" || userID == "" || execID == "" || taskID == "" || sbxName == "" || creationID == "" {
		return "", nil, fmt.Errorf("%w: namespace, userId, executionId, taskId, sandboxName, and creationId are required", ErrInvalidInput)
	}
	if in.ExpiresAt.IsZero() {
		return "", nil, fmt.Errorf("%w: expiresAt is required", ErrInvalidInput)
	}
	if in.MaxMutations < 0 || in.MaxMemoryMutations < 0 {
		return "", nil, fmt.Errorf("%w: maxMutations and maxMemoryMutations must be non-negative", ErrInvalidInput)
	}
	scopes := make([]string, 0, len(in.Scopes))
	for _, s := range in.Scopes {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" || slices.Contains(scopes, trimmed) {
			continue
		}
		scopes = append(scopes, trimmed)
	}

	rawToken, tokenHash, err := GeneratePlatformMCPToken()
	if err != nil {
		return "", nil, err
	}
	id := generatePlatformMCPID("pmcp")
	row := p.Pool.QueryRow(ctx, `
		INSERT INTO platform_mcp_capabilities (
			id, token_hash, namespace, user_id, execution_id, task_id,
			agent_id, thread_id, parent_schedule_id, sandbox_name, creation_id, sandbox_uid,
			scopes, mutation_count, max_mutations, memory_mutation_count, max_memory_mutations,
			workspace_name, state, expires_at, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, '',
			$12, 0, $13, 0, $14,
			$15, 'pending', $16, NOW(), NOW()
		)
		RETURNING `+platformMCPCapabilityColumns,
		id, tokenHash, ns, userID, execID, taskID,
		strings.TrimSpace(in.AgentID), strings.TrimSpace(in.ThreadID), strings.TrimSpace(in.ParentScheduleID),
		sbxName, creationID, scopes, in.MaxMutations, in.MaxMemoryMutations,
		strings.TrimSpace(in.WorkspaceName), in.ExpiresAt.UTC(),
	)
	capRow, err := scanPlatformMCPCapability(row)
	if err != nil {
		return "", nil, fmt.Errorf("issue platform mcp capability: %w", err)
	}
	return rawToken, capRow, nil
}

// ActivatePlatformMCPCapability transitions a pending capability to active with its sandbox UID.
func (p *Postgres) ActivatePlatformMCPCapability(ctx context.Context, tokenHash []byte, sandboxUID string) error {
	if len(tokenHash) == 0 {
		return fmt.Errorf("%w: tokenHash is required", ErrInvalidInput)
	}
	uid := strings.TrimSpace(sandboxUID)
	if uid == "" {
		return fmt.Errorf("%w: sandboxUID is required", ErrInvalidInput)
	}
	tag, err := p.Pool.Exec(ctx, `
		UPDATE platform_mcp_capabilities
		SET state = 'active', sandbox_uid = $2, updated_at = NOW()
		WHERE token_hash = $1
		  AND state IN ('pending', 'active')
		  AND revoked_at IS NULL
		  AND expires_at > NOW()
	`, tokenHash, uid)
	if err != nil {
		return fmt.Errorf("activate platform mcp capability: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// VerifyPlatformMCPCapability validates a raw bmcp_ token, ensuring it is active,
// bound to a sandbox UID, unrevoked, unexpired, and owned by an active user with
// namespace access (or admin role).
func (p *Postgres) VerifyPlatformMCPCapability(ctx context.Context, rawToken string) (*PlatformMCPCapability, error) {
	if !strings.HasPrefix(rawToken, PlatformMCPTokenPrefix) || len(rawToken) <= len(PlatformMCPTokenPrefix) {
		return nil, ErrPlatformMCPUnauthorized
	}
	tokenHash := HashPlatformMCPToken(rawToken)
	row := p.Pool.QueryRow(ctx, `
		SELECT
			c.id, c.token_hash, c.namespace, c.user_id, c.execution_id, c.task_id,
			c.agent_id, c.thread_id, c.parent_schedule_id, c.sandbox_name, c.creation_id, c.sandbox_uid,
			c.scopes, c.mutation_count, c.max_mutations, c.memory_mutation_count, c.max_memory_mutations,
			c.workspace_name, c.state, c.expires_at, c.revoked_at, c.created_at, c.updated_at
		FROM platform_mcp_capabilities c
		JOIN users u ON u.id = c.user_id
		WHERE c.token_hash = $1
		  AND c.state = 'active'
		  AND c.sandbox_uid <> ''
		  AND c.revoked_at IS NULL
		  AND c.expires_at > NOW()
		  AND u.disabled = false
		  AND (
			u.role = 'admin'
			OR EXISTS (
				SELECT 1
				FROM tenant_memberships nm
				WHERE nm.namespace = c.namespace AND nm.user_id = u.id
			)
		  )
	`, tokenHash)
	capRow, err := scanPlatformMCPCapability(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPlatformMCPUnauthorized
		}
		return nil, fmt.Errorf("verify platform mcp capability: %w", err)
	}
	return capRow, nil
}

// RevokePlatformMCPCapability immediately revokes a single capability by token hash.
func (p *Postgres) RevokePlatformMCPCapability(ctx context.Context, tokenHash []byte) error {
	if len(tokenHash) == 0 {
		return nil
	}
	if _, err := p.Pool.Exec(ctx, `
		UPDATE platform_mcp_capabilities
		SET state = 'revoked', revoked_at = COALESCE(revoked_at, NOW()), updated_at = NOW()
		WHERE token_hash = $1
		  AND state IN ('pending', 'active')
	`, tokenHash); err != nil {
		return fmt.Errorf("revoke platform mcp capability: %w", err)
	}
	return nil
}

// RevokeSandboxPlatformMCPCapabilities revokes all active/pending capabilities for a sandbox creation.
func (p *Postgres) RevokeSandboxPlatformMCPCapabilities(ctx context.Context, namespace, sandboxName, creationID string) error {
	ns := strings.TrimSpace(namespace)
	sbx := strings.TrimSpace(sandboxName)
	cid := strings.TrimSpace(creationID)
	if ns == "" || sbx == "" {
		return nil
	}
	if cid == "" {
		if _, err := p.Pool.Exec(ctx, `
			UPDATE platform_mcp_capabilities
			SET state = 'revoked', revoked_at = COALESCE(revoked_at, NOW()), updated_at = NOW()
			WHERE namespace = $1 AND sandbox_name = $2
			  AND state IN ('pending', 'active')
		`, ns, sbx); err != nil {
			return fmt.Errorf("revoke sandbox platform mcp capabilities: %w", err)
		}
		return nil
	}
	if _, err := p.Pool.Exec(ctx, `
		UPDATE platform_mcp_capabilities
		SET state = 'revoked', revoked_at = COALESCE(revoked_at, NOW()), updated_at = NOW()
		WHERE namespace = $1 AND sandbox_name = $2 AND creation_id = $3
		  AND state IN ('pending', 'active')
	`, ns, sbx, cid); err != nil {
		return fmt.Errorf("revoke sandbox platform mcp capabilities: %w", err)
	}
	return nil
}

// SweepExpiredPlatformMCPCapabilities marks expired pending/active capabilities as expired
// and prunes expired or revoked capability rows older than 24 hours.
func (p *Postgres) SweepExpiredPlatformMCPCapabilities(ctx context.Context) (int64, error) {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE platform_mcp_capabilities
		SET state = 'expired', updated_at = NOW()
		WHERE state IN ('pending', 'active')
		  AND expires_at <= NOW()
	`)
	if err != nil {
		return 0, fmt.Errorf("sweep expired platform mcp capabilities: %w", err)
	}
	if _, err := p.Pool.Exec(ctx, `
		DELETE FROM platform_mcp_capabilities
		WHERE state IN ('expired', 'revoked')
		  AND updated_at <= NOW() - interval '24 hours'
	`); err != nil {
		return tag.RowsAffected(), fmt.Errorf("prune stale platform mcp capabilities: %w", err)
	}
	return tag.RowsAffected(), nil
}

// InsertPlatformMCPAuditEvent appends an immutable audit record to platform_mcp_audit_events.
func (p *Postgres) InsertPlatformMCPAuditEvent(ctx context.Context, ev PlatformMCPAuditEvent) error {
	eventID := strings.TrimSpace(ev.EventID)
	if eventID == "" {
		eventID = generatePlatformMCPID("pmcp_evt")
	}
	if _, err := p.Pool.Exec(ctx, `
		INSERT INTO platform_mcp_audit_events (
			event_id, namespace, capability_id, user_id, execution_id, task_id,
			agent_id, thread_id, parent_schedule_id, sandbox_name,
			tool_name, target_id, decision, reason, latency_ms, request_id, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10,
			$11, $12, $13, $14, $15, $16, NOW()
		)
	`,
		eventID,
		strings.TrimSpace(ev.Namespace),
		strings.TrimSpace(ev.CapabilityID),
		strings.TrimSpace(ev.UserID),
		strings.TrimSpace(ev.ExecutionID),
		strings.TrimSpace(ev.TaskID),
		strings.TrimSpace(ev.AgentID),
		strings.TrimSpace(ev.ThreadID),
		strings.TrimSpace(ev.ParentScheduleID),
		strings.TrimSpace(ev.SandboxName),
		strings.TrimSpace(ev.ToolName),
		strings.TrimSpace(ev.TargetID),
		strings.TrimSpace(ev.Decision),
		strings.TrimSpace(ev.Reason),
		ev.LatencyMS,
		strings.TrimSpace(ev.RequestID),
	); err != nil {
		return fmt.Errorf("insert platform mcp audit event: %w", err)
	}
	return nil
}

// ListSchedulesForCapability returns read-only schedule summaries strictly scoped to
// (namespace, userID) and optional agentID. Prompt text is intentionally omitted.
func (p *Postgres) ListSchedulesForCapability(
	ctx context.Context,
	namespace, userID, agentID string,
	includeSuspended bool,
	limit int,
) ([]PlatformMCPScheduleSummary, error) {
	ns := strings.TrimSpace(namespace)
	uid := strings.TrimSpace(userID)
	aid := strings.TrimSpace(agentID)
	if ns == "" || uid == "" {
		return nil, fmt.Errorf("%w: namespace and userID are required", ErrInvalidInput)
	}
	if limit <= 0 || limit > defaultPlatformMCPScheduleLimit {
		limit = defaultPlatformMCPScheduleLimit
	}
	rows, err := p.Pool.Query(ctx, `
		SELECT
			id, name, cron_expr, timezone, agent_id, thread_id,
			workspace_name, concurrency_policy, suspended, next_run_at, last_run_at, last_task_id
		FROM agent_schedules
		WHERE namespace = $1
		  AND user_id = $2
		  AND ($3 = '' OR agent_id = $3)
		  AND ($4 OR suspended = false)
		ORDER BY created_at DESC, id DESC
		LIMIT $5
	`, ns, uid, aid, includeSuspended, limit)
	if err != nil {
		return nil, fmt.Errorf("list schedules for capability: %w", err)
	}
	defer rows.Close()

	out := make([]PlatformMCPScheduleSummary, 0)
	for rows.Next() {
		var s PlatformMCPScheduleSummary
		if err := rows.Scan(
			&s.ID, &s.Name, &s.CronExpr, &s.Timezone, &s.AgentID, &s.ThreadID,
			&s.WorkspaceName, &s.ConcurrencyPolicy, &s.Suspended, &s.NextRunAt, &s.LastRunAt, &s.LastTaskID,
		); err != nil {
			return nil, fmt.Errorf("scan schedule summary: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schedule summaries: %w", err)
	}
	return out, nil
}

// ErrPlatformMCPMutationLimit indicates a capability has exhausted its max_mutations budget.
var ErrPlatformMCPMutationLimit = errors.New("platform mcp mutation limit exceeded")

// ConsumePlatformMCPMutation atomically increments mutation_count for an active capability
// when within max_mutations (max_mutations = 0 means unlimited).
func (p *Postgres) ConsumePlatformMCPMutation(ctx context.Context, capID string) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE platform_mcp_capabilities
		SET mutation_count = mutation_count + 1, updated_at = NOW()
		WHERE id = $1
		  AND state = 'active'
		  AND (max_mutations = 0 OR mutation_count < max_mutations)
	`, strings.TrimSpace(capID))
	if err != nil {
		return fmt.Errorf("consume platform mcp mutation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPlatformMCPMutationLimit
	}
	return nil
}

// ConsumePlatformMCPMemoryMutation atomically increments memory_mutation_count for an active capability.
// Fails closed when max_memory_mutations <= 0 or the budget is exhausted.
func (p *Postgres) ConsumePlatformMCPMemoryMutation(ctx context.Context, capID string) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE platform_mcp_capabilities
		SET memory_mutation_count = memory_mutation_count + 1, updated_at = NOW()
		WHERE id = $1
		  AND state = 'active'
		  AND max_memory_mutations > 0
		  AND memory_mutation_count < max_memory_mutations
	`, strings.TrimSpace(capID))
	if err != nil {
		return fmt.Errorf("consume platform mcp memory mutation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPlatformMCPMutationLimit
	}
	return nil
}
