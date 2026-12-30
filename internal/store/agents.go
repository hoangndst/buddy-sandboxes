package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// MaxAgentIdentityBytes is the maximum byte length for an agent's identity field.
const MaxAgentIdentityBytes = 2048

// MaxAgentSoulBytes is the maximum byte length for an agent's system prompt (soul) field.
const MaxAgentSoulBytes = 8192

func validateAgentIdentity(identity string) error {
	if !utf8.ValidString(identity) {
		return fmt.Errorf("%w: identity must be valid UTF-8", ErrInvalidInput)
	}
	if len(identity) > MaxAgentIdentityBytes {
		return fmt.Errorf("%w: identity exceeds %d bytes", ErrInvalidInput, MaxAgentIdentityBytes)
	}
	return nil
}

func validateAgentSoul(systemPrompt string) error {
	if !utf8.ValidString(systemPrompt) {
		return fmt.Errorf("%w: systemPrompt must be valid UTF-8", ErrInvalidInput)
	}
	if len(systemPrompt) > MaxAgentSoulBytes {
		return fmt.Errorf("%w: systemPrompt exceeds %d bytes", ErrInvalidInput, MaxAgentSoulBytes)
	}
	return nil
}

// Agent represents a persisted agent configuration.
type Agent struct {
	ID                         string     `json:"id"`
	Name                       string     `json:"name"`
	Description                string     `json:"description,omitempty"`
	HarnessType                string     `json:"harnessType,omitempty"`
	HarnessID                  *string    `json:"harnessId,omitempty"`
	OwnerKind                  string     `json:"ownerKind,omitempty"`
	OwnerNamespace             string     `json:"ownerNamespace,omitempty"`
	CredentialID               *string    `json:"credentialId,omitempty"`
	CredentialName             *string    `json:"credentialName,omitempty"`
	CredentialService          *string    `json:"credentialService,omitempty"`
	Enabled                    bool       `json:"enabled"`
	ModelName                  string     `json:"modelName"`
	SystemPrompt               string     `json:"systemPrompt,omitempty"`
	Identity                   string     `json:"identity,omitempty"`
	VerificationCommand        string     `json:"verificationCommand,omitempty"`
	MaxSteps                   int        `json:"maxSteps"`
	TimeoutSeconds             int        `json:"timeoutSeconds"`
	VerificationTimeoutSeconds int        `json:"verificationTimeoutSeconds"`
	ThreadCount                int        `json:"threadCount"`
	TaskCount                  int        `json:"taskCount"`
	LastActiveAt               *time.Time `json:"lastActiveAt,omitempty"`
	CreatedAt                  time.Time  `json:"createdAt"`
	UpdatedAt                  time.Time  `json:"updatedAt"`
	CreatedBy                  string     `json:"createdBy,omitempty"`
	CreatedByDisplayName       string     `json:"createdByDisplayName,omitempty"`
	UpdatedBy                  string     `json:"updatedBy,omitempty"`
	UpdatedByDisplayName       string     `json:"updatedByDisplayName,omitempty"`
}

// AgentUpdate describes fields to patch on an existing agent.
type AgentUpdate struct {
	Name                       *string
	Description                *string
	HarnessID                  *string
	CredentialID               *string
	ModelName                  *string
	SystemPrompt               *string
	Identity                   *string
	VerificationCommand        *string
	MaxSteps                   *int
	TimeoutSeconds             *int
	VerificationTimeoutSeconds *int
	Enabled                    *bool
	UpdatedBy                  *string
}

const agentSelectCols = `id, name, description, harness_id, owner_kind, owner_namespace, credential_id, enabled, model_name, system_prompt, identity, verification_command, max_steps, timeout_seconds, verification_timeout_seconds, created_at, updated_at, COALESCE(created_by, '') AS created_by, COALESCE(updated_by, '') AS updated_by`

const agentEnrichedCols = `a.id, a.name, a.description, a.harness_id, a.owner_kind, a.owner_namespace, a.credential_id, NULLIF(sc.target_key, ''), NULLIF(sc.service, ''), a.enabled, a.model_name, a.system_prompt, a.identity, a.verification_command, a.max_steps, a.timeout_seconds, a.verification_timeout_seconds, COALESCE(th_agg.cnt, 0), COALESCE(tk_agg.cnt, 0), CASE WHEN th_agg.last_at IS NULL THEN tk_agg.last_at WHEN tk_agg.last_at IS NULL THEN th_agg.last_at ELSE GREATEST(th_agg.last_at, tk_agg.last_at) END, a.created_at, a.updated_at, COALESCE(a.created_by, ''), COALESCE(cu.display_name, ''), COALESCE(a.updated_by, ''), COALESCE(uu.display_name, '')`

func agentEnrichedJoinForNS(nsExpr string) string {
	return fmt.Sprintf(
		`LEFT JOIN service_credentials sc ON sc.id = a.credential_id AND sc.service <> 'github' `+
			`LEFT JOIN users cu ON cu.id = a.created_by `+
			`LEFT JOIN users uu ON uu.id = a.updated_by `+
			`LEFT JOIN LATERAL (SELECT COUNT(*)::int AS cnt, MAX(COALESCE(last_task_at, updated_at)) AS last_at FROM threads WHERE agent_id = a.id AND (%s = '' OR namespace = %s)) th_agg ON true `+
			`LEFT JOIN LATERAL (SELECT COUNT(*)::int AS cnt, MAX(updated_at) AS last_at FROM tasks WHERE agent_id = a.id AND (%s = '' OR namespace = %s)) tk_agg ON true`,
		nsExpr, nsExpr, nsExpr, nsExpr,
	)
}

var agentEnrichedJoin = agentEnrichedJoinForNS("''")

func canonicalAgentHarnessID(harnessID *string, harnessType string) string {
	if harnessID != nil && strings.TrimSpace(*harnessID) != "" {
		return strings.TrimSpace(*harnessID)
	}
	switch strings.ToLower(strings.TrimSpace(harnessType)) {
	case "claude", harnessClaudeCode:
		return harnessClaudeCode
	case "custom":
		return "shell"
	default:
		return strings.TrimSpace(harnessType)
	}
}

func populateAgentFields(agent *Agent, harnessID string, desc, sysPrompt, identity, verifyCmd, credID *string) {
	agent.HarnessID = &harnessID
	agent.HarnessType = harnessID
	if credID != nil && strings.TrimSpace(*credID) != "" {
		trimmed := strings.TrimSpace(*credID)
		agent.CredentialID = &trimmed
	}
	if desc != nil {
		agent.Description = *desc
	}
	if sysPrompt != nil {
		agent.SystemPrompt = *sysPrompt
	}
	if identity != nil {
		agent.Identity = *identity
	}
	if verifyCmd != nil {
		agent.VerificationCommand = *verifyCmd
	}
}

func scanAgent(row pgx.Row) (*Agent, error) {
	var agent Agent
	var harnessID string
	var desc, sysPrompt, identity, verifyCmd, credID *string
	err := row.Scan(
		&agent.ID, &agent.Name, &desc, &harnessID, &agent.OwnerKind, &agent.OwnerNamespace, &credID, &agent.Enabled,
		&agent.ModelName, &sysPrompt, &identity, &verifyCmd, &agent.MaxSteps,
		&agent.TimeoutSeconds, &agent.VerificationTimeoutSeconds, &agent.CreatedAt, &agent.UpdatedAt,
		&agent.CreatedBy, &agent.UpdatedBy,
	)
	if err != nil {
		return nil, err
	}
	populateAgentFields(&agent, harnessID, desc, sysPrompt, identity, verifyCmd, credID)
	return &agent, nil
}

func scanEnrichedAgent(row pgx.Row) (*Agent, error) {
	var agent Agent
	var harnessID string
	var desc, sysPrompt, identity, verifyCmd, credID, credName, credService *string
	err := row.Scan(
		&agent.ID, &agent.Name, &desc, &harnessID, &agent.OwnerKind, &agent.OwnerNamespace, &credID, &credName, &credService, &agent.Enabled,
		&agent.ModelName, &sysPrompt, &identity, &verifyCmd, &agent.MaxSteps,
		&agent.TimeoutSeconds, &agent.VerificationTimeoutSeconds, &agent.ThreadCount, &agent.TaskCount, &agent.LastActiveAt, &agent.CreatedAt, &agent.UpdatedAt,
		&agent.CreatedBy, &agent.CreatedByDisplayName, &agent.UpdatedBy, &agent.UpdatedByDisplayName,
	)
	if err != nil {
		return nil, err
	}
	populateAgentFields(&agent, harnessID, desc, sysPrompt, identity, verifyCmd, credID)
	agent.CredentialName = credName
	agent.CredentialService = credService
	return &agent, nil
}

// CreateAgent persists a new agent configuration.
func (p *Postgres) CreateAgent(ctx context.Context, agent *Agent) error {
	if agent == nil {
		return fmt.Errorf("%w: agent is required", ErrInvalidInput)
	}
	harnessID := canonicalAgentHarnessID(agent.HarnessID, agent.HarnessType)
	if strings.TrimSpace(agent.ID) == "" || strings.TrimSpace(agent.Name) == "" || harnessID == "" {
		return fmt.Errorf("%w: id, name, and harnessId are required", ErrInvalidInput)
	}
	agent.ID = strings.TrimSpace(agent.ID)
	agent.Name = strings.TrimSpace(agent.Name)
	agent.ModelName = strings.TrimSpace(agent.ModelName)
	agent.HarnessID = &harnessID
	if agent.HarnessType == "" {
		agent.HarnessType = harnessID
	}
	const (
		ownerPlatform  = "platform"
		ownerNamespace = "namespace"
	)
	ownerKind := strings.ToLower(strings.TrimSpace(agent.OwnerKind))
	if ownerKind == "" {
		ownerKind = ownerNamespace
	}
	if ownerKind != ownerPlatform && ownerKind != ownerNamespace {
		return fmt.Errorf("%w: invalid ownerKind %q", ErrInvalidInput, ownerKind)
	}
	agent.OwnerKind = ownerKind
	agent.OwnerNamespace = strings.TrimSpace(agent.OwnerNamespace)
	if agent.MaxSteps <= 0 {
		agent.MaxSteps = 30
	}
	if agent.TimeoutSeconds <= 0 {
		agent.TimeoutSeconds = 3600
	}
	if agent.VerificationTimeoutSeconds <= 0 {
		agent.VerificationTimeoutSeconds = 300
	}
	if err := validateAgentIdentity(agent.Identity); err != nil {
		return err
	}
	if err := validateAgentSoul(agent.SystemPrompt); err != nil {
		return err
	}

	var credID *string
	if agent.CredentialID != nil && strings.TrimSpace(*agent.CredentialID) != "" {
		trimmed := strings.TrimSpace(*agent.CredentialID)
		credID = &trimmed
	}

	created, err := scanEnrichedAgent(p.Pool.QueryRow(ctx, `
		WITH a AS (
			INSERT INTO agents (
				id, name, description, harness_id, owner_kind, owner_namespace, credential_id, enabled,
				model_name, system_prompt, identity, verification_command, max_steps,
				timeout_seconds, verification_timeout_seconds, created_by, updated_by, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, NULLIF($16, ''), NULLIF($17, ''), NOW(), NOW())
			RETURNING `+agentSelectCols+`
		)
		SELECT `+agentEnrichedCols+` FROM a `+agentEnrichedJoin,
		agent.ID, agent.Name, agent.Description, harnessID, ownerKind, agent.OwnerNamespace, credID, agent.Enabled,
		agent.ModelName, agent.SystemPrompt, agent.Identity, agent.VerificationCommand, agent.MaxSteps,
		agent.TimeoutSeconds, agent.VerificationTimeoutSeconds, agent.CreatedBy, agent.UpdatedBy,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23505" {
				return fmt.Errorf("%w: agent %q already exists", ErrConflict, agent.ID)
			}
			if pgErr.Code == "23503" {
				return mapAgentForeignKeyError(pgErr, harnessID)
			}
		}
		return fmt.Errorf("insert agent: %w", err)
	}
	*agent = *created
	return nil
}

// GetAgent retrieves an agent by ID with platform-wide activity aggregates.
func (p *Postgres) GetAgent(ctx context.Context, id string) (*Agent, error) {
	return p.GetAgentInNamespace(ctx, id, "")
}

// GetAgentInNamespace retrieves an agent by ID, scoping activity aggregates to namespace when non-empty.
func (p *Postgres) GetAgentInNamespace(ctx context.Context, id, namespace string) (*Agent, error) {
	ns := strings.TrimSpace(namespace)
	join := agentEnrichedJoinForNS("$2")
	agent, err := scanEnrichedAgent(p.Pool.QueryRow(ctx, `SELECT `+agentEnrichedCols+` FROM agents a `+join+` WHERE a.id = $1`, id, ns))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get agent: %w", err)
	}
	return agent, nil
}

// AgentFilter filters SQL queries against the agents table.
type AgentFilter struct {
	Namespace             string
	UserID                string
	OwnerNamespace        string
	IncludePlatformGlobal bool
	Enabled               *bool
	Search                string
	Limit                 int
	Offset                int
	BeforeTime            time.Time
	BeforeID              string
}

func buildAgentWhere(filter AgentFilter, includeCursor bool) (string, []any) {
	var clauses []string
	var args []any
	addArg := func(val any) string {
		args = append(args, val)
		return fmt.Sprintf("$%d", len(args))
	}

	if ns := strings.TrimSpace(filter.Namespace); ns != "" {
		clauses = append(clauses, "a.owner_namespace = "+addArg(ns))
	}
	if uid := strings.TrimSpace(filter.UserID); uid != "" {
		clauses = append(clauses, "a.created_by = "+addArg(uid))
	}
	if filter.IncludePlatformGlobal {
		nsPh := addArg(strings.TrimSpace(filter.OwnerNamespace))
		clauses = append(clauses, fmt.Sprintf(
			`((a.owner_kind = 'platform' AND (a.owner_namespace = '' OR (%s <> '' AND a.owner_namespace = %s))) OR (a.owner_kind = 'namespace' AND %s <> '' AND a.owner_namespace = %s))`,
			nsPh, nsPh, nsPh, nsPh,
		))
	} else if ownerNS := strings.TrimSpace(filter.OwnerNamespace); ownerNS != "" {
		clauses = append(clauses, "a.owner_namespace = "+addArg(ownerNS))
	}
	if filter.Enabled != nil {
		clauses = append(clauses, "a.enabled = "+addArg(*filter.Enabled))
	}
	if q := strings.TrimSpace(filter.Search); q != "" {
		ph := addArg(EscapeILIKEPattern(q))
		clauses = append(clauses, fmt.Sprintf(
			`(a.id ILIKE %s ESCAPE '\' OR a.name ILIKE %s ESCAPE '\' OR COALESCE(a.description, '') ILIKE %s ESCAPE '\' OR a.harness_id ILIKE %s ESCAPE '\' OR COALESCE(a.model_name, '') ILIKE %s ESCAPE '\')`,
			ph, ph, ph, ph, ph,
		))
	}
	if includeCursor && filter.BeforeID != "" {
		tsPh := addArg(filter.BeforeTime)
		idPh := addArg(filter.BeforeID)
		clauses = append(clauses, fmt.Sprintf("(a.created_at, a.id) < (%s, %s)", tsPh, idPh))
	}
	if len(clauses) == 0 {
		return "TRUE", args
	}
	return strings.Join(clauses, " AND "), args
}

// ListAgents returns all agents ordered by creation time.
func (p *Postgres) ListAgents(ctx context.Context) ([]Agent, error) {
	return p.listAgents(ctx, ` ORDER BY a.created_at ASC, a.id ASC`)
}

// ListAgentsFiltered returns agents matching filter using SQL predicates and optional pagination.
func (p *Postgres) ListAgentsFiltered(ctx context.Context, filter AgentFilter) ([]Agent, error) {
	whereSQL, args := buildAgentWhere(filter, true)
	suffix := ` WHERE ` + whereSQL + ` ORDER BY a.created_at DESC, a.id DESC`
	if filter.Limit > 0 {
		args = append(args, filter.Limit)
		suffix += fmt.Sprintf(" LIMIT $%d", len(args))
	}
	if filter.Offset > 0 {
		args = append(args, filter.Offset)
		suffix += fmt.Sprintf(" OFFSET $%d", len(args))
	}
	activityNS := strings.TrimSpace(filter.OwnerNamespace)
	if activityNS == "" {
		activityNS = strings.TrimSpace(filter.Namespace)
	}
	args = append(args, activityNS)
	nsPlaceholder := fmt.Sprintf("$%d", len(args))
	return p.listAgentsWithJoin(ctx, agentEnrichedJoinForNS(nsPlaceholder), suffix, args...)
}

// CountAgentsFiltered returns the total number of agents matching filter, ignoring cursor, limit, and offset.
func (p *Postgres) CountAgentsFiltered(ctx context.Context, filter AgentFilter) (int, error) {
	whereSQL, args := buildAgentWhere(filter, false)
	var total int
	if err := p.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM agents a WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count agents: %w", err)
	}
	return total, nil
}

// ListAdminAgents returns agents across namespaces with optional namespace, creator, and cursor filters.
func (p *Postgres) ListAdminAgents(ctx context.Context, filter TaskFilter) ([]Agent, error) {
	limit := filter.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	return p.ListAgentsFiltered(ctx, AgentFilter{
		Namespace:  filter.Namespace,
		UserID:     filter.UserID,
		Search:     filter.Search,
		Limit:      limit,
		BeforeTime: filter.BeforeTime,
		BeforeID:   filter.BeforeID,
	})
}

func (p *Postgres) listAgents(ctx context.Context, suffix string, args ...any) ([]Agent, error) {
	return p.listAgentsWithJoin(ctx, agentEnrichedJoin, suffix, args...)
}

func (p *Postgres) listAgentsWithJoin(ctx context.Context, joinSQL, suffix string, args ...any) ([]Agent, error) {
	rows, err := p.Pool.Query(ctx, `SELECT `+agentEnrichedCols+` FROM agents a `+joinSQL+suffix, args...)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	defer rows.Close()

	var items []Agent
	for rows.Next() {
		agent, err := scanEnrichedAgent(rows)
		if err != nil {
			return nil, fmt.Errorf("scan agent: %w", err)
		}
		items = append(items, *agent)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate agents: %w", err)
	}
	return items, nil
}

type agentPatchValues struct {
	name          string
	description   string
	harnessID     string
	credentialID  *string
	modelName     string
	systemPrompt  string
	identity      string
	verifyCmd     string
	maxSteps      int
	timeoutSecs   int
	verifyTimeout int
	enabled       bool
}

func validateAndApplyAgentPatch(existing *Agent, patch AgentUpdate) (agentPatchValues, error) {
	out := agentPatchValues{
		name:          existing.Name,
		description:   existing.Description,
		modelName:     existing.ModelName,
		systemPrompt:  existing.SystemPrompt,
		identity:      existing.Identity,
		verifyCmd:     existing.VerificationCommand,
		maxSteps:      existing.MaxSteps,
		timeoutSecs:   existing.TimeoutSeconds,
		verifyTimeout: existing.VerificationTimeoutSeconds,
		enabled:       existing.Enabled,
	}
	if existing.HarnessID != nil {
		out.harnessID = *existing.HarnessID
	}
	if existing.CredentialID != nil {
		trimmed := strings.TrimSpace(*existing.CredentialID)
		if trimmed != "" {
			out.credentialID = &trimmed
		}
	}

	if patch.Name != nil {
		trimmed := strings.TrimSpace(*patch.Name)
		if trimmed == "" {
			return agentPatchValues{}, fmt.Errorf("%w: name cannot be empty", ErrInvalidInput)
		}
		out.name = trimmed
	}
	if patch.Description != nil {
		out.description = *patch.Description
	}
	if patch.HarnessID != nil {
		trimmed := canonicalAgentHarnessID(patch.HarnessID, "")
		if trimmed == "" {
			return agentPatchValues{}, fmt.Errorf("%w: harnessId cannot be empty", ErrInvalidInput)
		}
		out.harnessID = trimmed
	}
	if patch.CredentialID != nil {
		trimmed := strings.TrimSpace(*patch.CredentialID)
		if trimmed == "" {
			out.credentialID = nil
		} else {
			out.credentialID = &trimmed
		}
	}
	if patch.ModelName != nil {
		out.modelName = strings.TrimSpace(*patch.ModelName)
	}
	if patch.SystemPrompt != nil {
		if err := validateAgentSoul(*patch.SystemPrompt); err != nil {
			return agentPatchValues{}, err
		}
		out.systemPrompt = *patch.SystemPrompt
	}
	if patch.Identity != nil {
		if err := validateAgentIdentity(*patch.Identity); err != nil {
			return agentPatchValues{}, err
		}
		out.identity = *patch.Identity
	}
	if patch.VerificationCommand != nil {
		out.verifyCmd = *patch.VerificationCommand
	}
	if err := applyAgentNumericPatch(&out, patch); err != nil {
		return agentPatchValues{}, err
	}
	if patch.Enabled != nil {
		out.enabled = *patch.Enabled
	}
	return out, nil
}

func mapAgentForeignKeyError(pgErr *pgconn.PgError, harnessID string) error {
	if strings.Contains(pgErr.ConstraintName, "credential") {
		return fmt.Errorf("%w: invalid credentialId", ErrInvalidInput)
	}
	return fmt.Errorf("%w: unknown harness %q", ErrInvalidInput, harnessID)
}

func applyAgentNumericPatch(out *agentPatchValues, patch AgentUpdate) error {
	if patch.MaxSteps != nil {
		if *patch.MaxSteps <= 0 {
			return fmt.Errorf("%w: maxSteps must be positive", ErrInvalidInput)
		}
		out.maxSteps = *patch.MaxSteps
	}
	if patch.TimeoutSeconds != nil {
		if *patch.TimeoutSeconds <= 0 {
			return fmt.Errorf("%w: timeoutSeconds must be positive", ErrInvalidInput)
		}
		out.timeoutSecs = *patch.TimeoutSeconds
	}
	if patch.VerificationTimeoutSeconds != nil {
		if *patch.VerificationTimeoutSeconds <= 0 {
			return fmt.Errorf("%w: verificationTimeoutSeconds must be positive", ErrInvalidInput)
		}
		out.verifyTimeout = *patch.VerificationTimeoutSeconds
	}
	return nil
}

// UpdateAgent applies a partial update to an existing agent.
func (p *Postgres) UpdateAgent(ctx context.Context, id string, patch AgentUpdate) (*Agent, error) {
	if patch.Name == nil && patch.Description == nil && patch.HarnessID == nil &&
		patch.CredentialID == nil && patch.ModelName == nil && patch.SystemPrompt == nil &&
		patch.Identity == nil && patch.VerificationCommand == nil && patch.MaxSteps == nil &&
		patch.TimeoutSeconds == nil && patch.VerificationTimeoutSeconds == nil &&
		patch.Enabled == nil {
		return nil, fmt.Errorf("%w: no updatable fields provided", ErrInvalidInput)
	}

	tx, err := p.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin agent update: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, err := scanAgent(tx.QueryRow(ctx, `SELECT `+agentSelectCols+` FROM agents WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock agent: %w", err)
	}

	vals, err := validateAndApplyAgentPatch(existing, patch)
	if err != nil {
		return nil, err
	}

	updatedBy := ""
	if patch.UpdatedBy != nil {
		updatedBy = strings.TrimSpace(*patch.UpdatedBy)
	}
	updated, err := scanEnrichedAgent(tx.QueryRow(ctx, `
		WITH a AS (
			UPDATE agents
			SET name = $2,
			    description = $3,
			    harness_id = $4,
			    credential_id = $5,
			    model_name = $6,
			    system_prompt = $7,
			    identity = $8,
			    verification_command = $9,
			    max_steps = $10,
			    timeout_seconds = $11,
			    verification_timeout_seconds = $12,
			    enabled = $13,
			    updated_by = COALESCE(NULLIF($14, ''), updated_by),
			    updated_at = NOW()
			WHERE id = $1
			RETURNING `+agentSelectCols+`
		)
		SELECT `+agentEnrichedCols+` FROM a `+agentEnrichedJoin,
		id, vals.name, vals.description, vals.harnessID, vals.credentialID, vals.modelName, vals.systemPrompt,
		vals.identity, vals.verifyCmd, vals.maxSteps, vals.timeoutSecs, vals.verifyTimeout, vals.enabled, updatedBy,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return nil, mapAgentForeignKeyError(pgErr, vals.harnessID)
		}
		return nil, fmt.Errorf("update agent: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit agent update: %w", err)
	}
	return updated, nil
}

// ErrAgentHasActiveTasks is returned when deleting an agent that still has active tasks.
var ErrAgentHasActiveTasks = errors.New("agent has active tasks")

// AgentWarmSandbox identifies an idle warm sandbox associated with an agent thread.
type AgentWarmSandbox struct {
	Namespace string
	Name      string
}

// AgentDeleteResult describes the outcome of DeleteAgentWithResult.
type AgentDeleteResult struct {
	Status             string
	Reason             string
	SuspendedSchedules int
	WarmSandboxes      []AgentWarmSandbox
}

// DeleteAgent soft-disables the agent if historic tasks reference it, or hard-deletes it otherwise.
func (p *Postgres) DeleteAgent(ctx context.Context, id string) error {
	_, err := p.DeleteAgentWithResult(ctx, id)
	return err
}

// DeleteAgentWithResult checks for active tasks, suspends active schedules owned by the agent,
// collects warm sandboxes for cleanup, and either soft-disables the agent (when historic tasks exist)
// or hard-deletes it otherwise.
func (p *Postgres) DeleteAgentWithResult(ctx context.Context, id string) (*AgentDeleteResult, error) {
	tx, err := p.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin agent delete: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existingID string
	if err := tx.QueryRow(ctx, `SELECT id FROM agents WHERE id = $1 FOR UPDATE`, id).Scan(&existingID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock agent for delete: %w", err)
	}

	var hasActive bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tasks WHERE agent_id = $1 AND status IN ('pending', 'running', 'waiting_for_input'))`, id).Scan(&hasActive); err != nil {
		return nil, fmt.Errorf("check active agent tasks: %w", err)
	}
	if hasActive {
		return nil, ErrAgentHasActiveTasks
	}

	tag, err := tx.Exec(ctx, `UPDATE agent_schedules SET suspended = true, updated_at = NOW() WHERE agent_id = $1 AND suspended = false`, id)
	if err != nil {
		return nil, fmt.Errorf("suspend agent schedules: %w", err)
	}

	rows, err := tx.Query(ctx, `
		SELECT namespace, warm_sandbox_name
		FROM threads
		WHERE agent_id = $1 AND warm_sandbox_name IS NOT NULL AND warm_sandbox_name <> ''
	`, id)
	if err != nil {
		return nil, fmt.Errorf("list agent warm sandboxes: %w", err)
	}
	var warmSandboxes []AgentWarmSandbox
	for rows.Next() {
		var s AgentWarmSandbox
		if err := rows.Scan(&s.Namespace, &s.Name); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan agent warm sandbox: %w", err)
		}
		warmSandboxes = append(warmSandboxes, s)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate agent warm sandboxes: %w", err)
	}
	rows.Close()

	if len(warmSandboxes) > 0 {
		if _, err := tx.Exec(ctx, `
			UPDATE threads
			SET warm_sandbox_name = NULL, warm_state = 'none', updated_at = NOW()
			WHERE agent_id = $1 AND warm_sandbox_name IS NOT NULL AND warm_sandbox_name <> ''
		`, id); err != nil {
			return nil, fmt.Errorf("clear agent warm sandboxes: %w", err)
		}
	}

	var referenced bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tasks WHERE agent_id = $1)`, id).Scan(&referenced); err != nil {
		return nil, fmt.Errorf("check agent task references: %w", err)
	}

	res := &AgentDeleteResult{
		SuspendedSchedules: int(tag.RowsAffected()),
		WarmSandboxes:      warmSandboxes,
	}
	if referenced {
		if _, err := tx.Exec(ctx, `UPDATE agents SET enabled = false, updated_at = NOW() WHERE id = $1`, id); err != nil {
			return nil, fmt.Errorf("soft-disable agent: %w", err)
		}
		res.Status = "disabled"
		res.Reason = "has_history"
	} else {
		if _, err := tx.Exec(ctx, `DELETE FROM agents WHERE id = $1`, id); err != nil {
			return nil, fmt.Errorf("hard-delete agent: %w", err)
		}
		res.Status = "deleted"
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit agent delete: %w", err)
	}
	return res, nil
}
