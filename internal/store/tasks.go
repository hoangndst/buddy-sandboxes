package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrNotFound          = errors.New("resource not found")
	ErrConflict          = errors.New("resource conflict")
	ErrInvalidStatus     = errors.New("invalid status transition")
	ErrWorkspaceBusy     = errors.New("workspace is currently executing another task")
	ErrBudgetExceeded    = errors.New("task budget exceeded")
	ErrUnknownModelPrice = errors.New("model has no configured price for cost-budgeted task")
)

const (
	statusPending               = "pending"
	statusScheduled             = "scheduled"
	statusRunning               = "running"
	statusVerifying             = "verifying"
	statusSucceeded             = "succeeded"
	statusFailed                = "failed"
	statusCancelled             = "cancelled"
	statusTestTamperingDetected = "TestTamperingDetected"
	statusBudgetExceeded        = "BudgetExceeded"
)

type Task struct {
	ID                     string     `json:"id"`
	UserID                 string     `json:"userId"`
	Namespace              string     `json:"namespace"`
	ThreadID               *string    `json:"threadId,omitempty"`
	ScheduleID             *string    `json:"scheduleId,omitempty"`
	AgentID                *string    `json:"agentId,omitempty"`
	AgentName              *string    `json:"agentName,omitempty"`
	CredentialID           *string    `json:"credentialId,omitempty"`
	CredentialName         *string    `json:"credentialName,omitempty"`
	CredentialService      *string    `json:"credentialService,omitempty"`
	ModelName              *string    `json:"modelName,omitempty"`
	WorkspaceName          string     `json:"workspaceName"`
	Prompt                 string     `json:"prompt"`
	TargetBranch           *string    `json:"targetBranch,omitempty"`
	TestOracle             []string   `json:"testOracle,omitempty"`
	IdempotencyKey         string     `json:"idempotencyKey"`
	Status                 string     `json:"status"` // pending, running, succeeded, failed, cancelled, TestTamperingDetected, BudgetExceeded
	MaxAttempts            int        `json:"maxAttempts"`
	MaxTotalTokens         *int64     `json:"maxTotalTokens,omitempty"`
	MaxCostMicrocents      *int64     `json:"maxCostMicrocents,omitempty"`
	MaxTurns               *int       `json:"maxTurns,omitempty"`
	UsedInputTokens        int64      `json:"usedInputTokens"`
	UsedOutputTokens       int64      `json:"usedOutputTokens"`
	UsedCachedTokens       int64      `json:"usedCachedTokens"`
	UsedTurns              int        `json:"usedTurns"`
	UsedCostMicrocents     int64      `json:"usedCostMicrocents"`
	ReservedTokens         int64      `json:"reservedTokens"`
	ReservedTurns          int        `json:"reservedTurns"`
	ReservedCostMicrocents int64      `json:"reservedCostMicrocents"`
	ActiveExecutionID      *string    `json:"activeExecutionId,omitempty"`
	CreatedAt              time.Time  `json:"createdAt"`
	UpdatedAt              time.Time  `json:"updatedAt"`
	CompletedAt            *time.Time `json:"completedAt,omitempty"`
	CreatedBy              string     `json:"createdBy,omitempty"`
	CreatedByDisplayName   string     `json:"createdByDisplayName,omitempty"`
	UpdatedBy              string     `json:"updatedBy,omitempty"`
	UpdatedByDisplayName   string     `json:"updatedByDisplayName,omitempty"`
}

type TaskFilter struct {
	BeforeTime    time.Time
	BeforeID      string
	UserID        string
	Namespace     string
	ThreadID      string
	ScheduleID    string
	WorkspaceName string
	Status        string
	Search        string
	Limit         int
	Offset        int
}

// EscapeILIKEPattern escapes SQL LIKE wildcards (\, %, _) for literal substring matching with ESCAPE '\'.
func EscapeILIKEPattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

func buildTaskWhere(filter TaskFilter, includeCursor bool) (whereSQL string, args []any, needsAgentJoin bool) {
	var clauses []string
	addArg := func(val any) string {
		args = append(args, val)
		return fmt.Sprintf("$%d", len(args))
	}

	if filter.UserID != "" {
		clauses = append(clauses, "t.user_id = "+addArg(filter.UserID))
	}
	if filter.Namespace != "" {
		clauses = append(clauses, "t.namespace = "+addArg(filter.Namespace))
	}
	if filter.WorkspaceName != "" {
		clauses = append(clauses, "t.workspace_name = "+addArg(filter.WorkspaceName))
	}
	if filter.Status != "" {
		clauses = append(clauses, "t.status = "+addArg(filter.Status))
	}
	if filter.ThreadID != "" {
		clauses = append(clauses, "t.thread_id = "+addArg(filter.ThreadID))
	}
	if filter.ScheduleID != "" {
		clauses = append(clauses, "t.schedule_id = "+addArg(filter.ScheduleID))
	}
	if q := strings.TrimSpace(filter.Search); q != "" {
		ph := addArg(EscapeILIKEPattern(q))
		clauses = append(clauses, fmt.Sprintf(
			`(t.id ILIKE %s ESCAPE '\' OR t.prompt ILIKE %s ESCAPE '\' OR t.workspace_name ILIKE %s ESCAPE '\' OR COALESCE(a.name, '') ILIKE %s ESCAPE '\')`,
			ph, ph, ph, ph,
		))
		needsAgentJoin = true
	}
	if includeCursor && filter.BeforeID != "" {
		tsPh := addArg(filter.BeforeTime)
		idPh := addArg(filter.BeforeID)
		clauses = append(clauses, fmt.Sprintf("(t.created_at, t.id) < (%s, %s)", tsPh, idPh))
	}
	if len(clauses) == 0 {
		return "TRUE", args, needsAgentJoin
	}
	return strings.Join(clauses, " AND "), args, needsAgentJoin
}

type Execution struct {
	ID                    string     `json:"id"`
	TaskID                string     `json:"taskId"`
	Namespace             string     `json:"namespace"`
	ThreadID              *string    `json:"threadId,omitempty"`
	WorkspaceName         string     `json:"workspaceName"`
	AttemptNumber         int        `json:"attemptNumber"`
	WorkerID              *string    `json:"workerId,omitempty"`
	LeaseName             *string    `json:"leaseName,omitempty"`
	SandboxName           *string    `json:"sandboxName,omitempty"`
	ResolvedAgentID       *string    `json:"resolvedAgentId,omitempty"`
	ResolvedHarnessID     *string    `json:"resolvedHarnessId,omitempty"`
	ResolvedHarnessImage  *string    `json:"resolvedHarnessImage,omitempty"`
	ResolvedImage         *string    `json:"resolvedImage,omitempty"`
	ResolvedModel         *string    `json:"resolvedModel,omitempty"`
	ResolvedCredentialID  *string    `json:"resolvedCredentialId,omitempty"`
	CredentialName        *string    `json:"credentialName,omitempty"`
	CredentialService     *string    `json:"credentialService,omitempty"`
	ResolvedCredentialKey *string    `json:"resolvedCredentialKey,omitempty"`
	ResolvedWorkspace     *string    `json:"resolvedWorkspace,omitempty"`
	ResolvedBaseRef       *string    `json:"resolvedBaseRef,omitempty"`
	Status                string     `json:"status"` // scheduled, running, verifying, waiting_for_input, succeeded, failed, cancelled, TestTamperingDetected, BudgetExceeded
	PendingInputRequestID string     `json:"pendingInputRequestId,omitempty"`
	ExitCode              *int       `json:"exitCode,omitempty"`
	VerificationPassed    *bool      `json:"verificationPassed,omitempty"`
	VerificationOutput    *string    `json:"verificationOutput,omitempty"`
	TamperDetected        bool       `json:"tamperDetected,omitempty"`
	DiffStat              *string    `json:"diffStat,omitempty"`
	Diff                  *string    `json:"diff,omitempty"`
	ErrorMessage          *string    `json:"errorMessage,omitempty"`
	LogBuffer             *string    `json:"logBuffer,omitempty"`
	Response              *string    `json:"response,omitempty"`
	UsedInputTokens       int64      `json:"usedInputTokens"`
	UsedOutputTokens      int64      `json:"usedOutputTokens"`
	UsedCachedTokens      int64      `json:"usedCachedTokens"`
	UsedTurns             int        `json:"usedTurns"`
	UsedCostMicrocents    int64      `json:"usedCostMicrocents"`
	StartedAt             *time.Time `json:"startedAt,omitempty"`
	LastHeartbeatAt       *time.Time `json:"lastHeartbeatAt,omitempty"`
	CompletedAt           *time.Time `json:"completedAt,omitempty"`
	CreatedAt             time.Time  `json:"createdAt"`
}

const (
	maxOutputCap   = 64 * 1024 // 64 KB truncation cap for logs and diffs
	maxResponseCap = 1 << 20   // 1 MiB cap for structured execution responses
)

func truncateTail(s string) string {
	if len(s) <= maxOutputCap {
		return s
	}
	const marker = "[TRUNCATED]\n"
	if strings.HasPrefix(s, "[TRUNCATED") {
		if idx := strings.Index(s, "\n"); idx != -1 {
			s = s[idx+1:]
		}
	}
	avail := maxOutputCap - len(marker)
	if len(s) > avail {
		s = s[len(s)-avail:]
	}
	// Snap forward to the next valid UTF-8 rune start so we never produce partial multibyte sequences.
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return marker + s
}

func truncateHead(s string) string {
	return truncateHeadLimit(s, maxOutputCap)
}

func truncateResponse(s string) string {
	return truncateHeadLimit(s, maxResponseCap)
}

func truncateHeadLimit(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	const marker = "\n[TRUNCATED]"
	avail := limit - len(marker)
	cut := s[:avail]
	// Snap backward to avoid cutting in the middle of a UTF-8 rune sequence.
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + marker
}

func truncateOutput(s string) string {
	return truncateTail(s)
}

const harnessClaudeCode = "claude-code"

const taskSelectColumns = `
	t.id, t.user_id, t.namespace, t.thread_id, t.schedule_id, t.agent_id, t.credential_id, t.model_name, t.workspace_name,
	t.prompt, t.target_branch, t.test_oracle, t.idempotency_key, t.status, t.max_attempts,
	t.max_total_tokens, t.max_cost_microcents, t.max_turns,
	t.used_input_tokens, t.used_output_tokens, t.used_cached_tokens, t.used_turns,
	t.used_cost_microcents, t.reserved_tokens, t.reserved_turns, t.reserved_cost_microcents,
	t.created_at, t.updated_at, t.completed_at,
	(SELECT id FROM executions WHERE task_id = t.id ORDER BY attempt_number DESC LIMIT 1)
`

const taskEnrichedSelectColumns = taskSelectColumns + `,
	a.name, NULLIF(sc.target_key, ''), NULLIF(sc.service, ''),
	COALESCE(cu.display_name, ''), COALESCE(t.updated_by, ''), COALESCE(uu.display_name, '')
`

const taskEnrichedJoins = `
	LEFT JOIN agents a ON a.id = t.agent_id
	LEFT JOIN service_credentials sc ON sc.id = t.credential_id
		AND sc.service <> 'github'
		AND (sc.user_id = t.user_id OR (sc.scope = 'namespace' AND sc.namespace = t.namespace))
	LEFT JOIN users cu ON cu.id = t.user_id
	LEFT JOIN users uu ON uu.id = t.updated_by
`

func scanTask(row pgx.Row) (Task, error) {
	var t Task
	var activeExecID *string
	var oracleJSON []byte
	err := row.Scan(
		&t.ID, &t.UserID, &t.Namespace, &t.ThreadID, &t.ScheduleID, &t.AgentID, &t.CredentialID, &t.ModelName, &t.WorkspaceName,
		&t.Prompt, &t.TargetBranch, &oracleJSON, &t.IdempotencyKey, &t.Status, &t.MaxAttempts,
		&t.MaxTotalTokens, &t.MaxCostMicrocents, &t.MaxTurns,
		&t.UsedInputTokens, &t.UsedOutputTokens, &t.UsedCachedTokens, &t.UsedTurns,
		&t.UsedCostMicrocents, &t.ReservedTokens, &t.ReservedTurns, &t.ReservedCostMicrocents,
		&t.CreatedAt, &t.UpdatedAt, &t.CompletedAt, &activeExecID,
	)
	if err != nil {
		return Task{}, err
	}
	t.TestOracle = decodeTestOracleJSON(oracleJSON)
	t.ActiveExecutionID = activeExecID
	return t, nil
}

func scanEnrichedTask(row pgx.Row) (Task, error) {
	var t Task
	var activeExecID *string
	var oracleJSON []byte
	err := row.Scan(
		&t.ID, &t.UserID, &t.Namespace, &t.ThreadID, &t.ScheduleID, &t.AgentID, &t.CredentialID, &t.ModelName, &t.WorkspaceName,
		&t.Prompt, &t.TargetBranch, &oracleJSON, &t.IdempotencyKey, &t.Status, &t.MaxAttempts,
		&t.MaxTotalTokens, &t.MaxCostMicrocents, &t.MaxTurns,
		&t.UsedInputTokens, &t.UsedOutputTokens, &t.UsedCachedTokens, &t.UsedTurns,
		&t.UsedCostMicrocents, &t.ReservedTokens, &t.ReservedTurns, &t.ReservedCostMicrocents,
		&t.CreatedAt, &t.UpdatedAt, &t.CompletedAt, &activeExecID,
		&t.AgentName, &t.CredentialName, &t.CredentialService,
		&t.CreatedByDisplayName, &t.UpdatedBy, &t.UpdatedByDisplayName,
	)
	if err != nil {
		return Task{}, err
	}
	t.CreatedBy = t.UserID
	t.TestOracle = decodeTestOracleJSON(oracleJSON)
	t.ActiveExecutionID = activeExecID
	return t, nil
}

// CreateTask creates a task and its initial execution attempt atomically.
// If a task with (user_id, idempotency_key) already exists, it returns the existing task with isNew=false.
func (p *Postgres) CreateTask(ctx context.Context, task *Task, initialExecutionID string) (*Task, bool, error) {
	if task.ID == "" || task.UserID == "" || task.Prompt == "" || task.IdempotencyKey == "" {
		return nil, false, fmt.Errorf("required task fields missing")
	}
	if task.Namespace == "" {
		task.Namespace = "default"
	}
	if task.MaxAttempts <= 0 {
		task.MaxAttempts = 1
	}
	task.Status = "pending"

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Check if already exists for this idempotency key
	existing, err := scanEnrichedTask(tx.QueryRow(ctx, `
		SELECT `+taskEnrichedSelectColumns+`
		FROM tasks t
		`+taskEnrichedJoins+`
		WHERE t.user_id = $1 AND t.idempotency_key = $2
	`, task.UserID, task.IdempotencyKey))
	if err == nil {
		_ = tx.Commit(ctx)
		return &existing, false, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, fmt.Errorf("query existing task: %w", err)
	}

	oracleJSON, err := encodeTestOracleJSON(task.TestOracle)
	if err != nil {
		return nil, false, err
	}

	// Insert task with ON CONFLICT to protect against concurrent key insertion race
	insertTaskQuery := `
		INSERT INTO tasks (
			id, user_id, namespace, thread_id, agent_id, credential_id, model_name, workspace_name, prompt,
			target_branch, test_oracle, idempotency_key, status, max_attempts,
			max_total_tokens, max_cost_microcents, max_turns, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, NOW(), NOW())
		ON CONFLICT (user_id, idempotency_key) DO NOTHING
		RETURNING created_at, updated_at
	`
	err = tx.QueryRow(ctx, insertTaskQuery,
		task.ID, task.UserID, task.Namespace, task.ThreadID, task.AgentID, task.CredentialID, task.ModelName, task.WorkspaceName,
		task.Prompt, task.TargetBranch, oracleJSON, task.IdempotencyKey, task.Status, task.MaxAttempts,
		task.MaxTotalTokens, task.MaxCostMicrocents, task.MaxTurns,
	).Scan(&task.CreatedAt, &task.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Row was inserted concurrently by another request with the same idempotency key
			existing, err = scanEnrichedTask(tx.QueryRow(ctx, `
				SELECT `+taskEnrichedSelectColumns+`
				FROM tasks t
				`+taskEnrichedJoins+`
				WHERE t.user_id = $1 AND t.idempotency_key = $2
			`, task.UserID, task.IdempotencyKey))
			if err != nil {
				return nil, false, fmt.Errorf("query concurrent task: %w", err)
			}
			_ = tx.Commit(ctx)
			return &existing, false, nil
		}
		return nil, false, fmt.Errorf("insert task: %w", err)
	}

	// Insert initial execution attempt
	if initialExecutionID == "" {
		initialExecutionID = "exec_" + task.ID
	}
	insertExecQuery := `
		INSERT INTO executions (
			id, task_id, namespace, thread_id, workspace_name, attempt_number, status, created_at
		) VALUES ($1, $2, $3, $4, $5, 1, 'scheduled', NOW())
	`
	_, err = tx.Exec(ctx, insertExecQuery, initialExecutionID, task.ID, task.Namespace, task.ThreadID, task.WorkspaceName)
	if err != nil {
		return nil, false, fmt.Errorf("insert initial execution: %w", err)
	}
	if task.ThreadID != nil && *task.ThreadID != "" {
		if _, err := tx.Exec(ctx, `UPDATE threads SET last_task_at = NOW(), updated_at = NOW() WHERE id = $1`, *task.ThreadID); err != nil {
			return nil, false, fmt.Errorf("update thread last_task_at: %w", err)
		}
	}

	enriched, err := scanEnrichedTask(tx.QueryRow(ctx, `
		SELECT `+taskEnrichedSelectColumns+`
		FROM tasks t
		`+taskEnrichedJoins+`
		WHERE t.id = $1
	`, task.ID))
	if err != nil {
		return nil, false, fmt.Errorf("fetch enriched task: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, false, fmt.Errorf("commit task creation: %w", err)
	}

	*task = enriched
	return &enriched, true, nil
}

func (p *Postgres) GetTask(ctx context.Context, id string) (*Task, error) {
	query := `
		SELECT ` + taskEnrichedSelectColumns + `
		FROM tasks t
		` + taskEnrichedJoins + `
		WHERE t.id = $1
	`
	t, err := scanEnrichedTask(p.Pool.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get task: %w", err)
	}
	return &t, nil
}

func (p *Postgres) ListTasks(ctx context.Context, filter TaskFilter) ([]Task, error) {
	whereSQL, args, _ := buildTaskWhere(filter, true)
	limit := filter.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	args = append(args, limit, filter.Offset)
	limitPh := fmt.Sprintf("$%d", len(args)-1)
	offsetPh := fmt.Sprintf("$%d", len(args))
	query := `
		SELECT ` + taskEnrichedSelectColumns + `
		FROM tasks t
		` + taskEnrichedJoins + `
		WHERE ` + whereSQL + `
		ORDER BY t.created_at DESC, t.id DESC
		LIMIT ` + limitPh + ` OFFSET ` + offsetPh
	rows, err := p.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()

	var tasks []Task
	for rows.Next() {
		t, err := scanEnrichedTask(rows)
		if err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

// CountTasks returns the total number of tasks matching filter, ignoring cursor, limit, and offset.
func (p *Postgres) CountTasks(ctx context.Context, filter TaskFilter) (int, error) {
	whereSQL, args, needsAgentJoin := buildTaskWhere(filter, false)
	joinSQL := ""
	if needsAgentJoin {
		joinSQL = "LEFT JOIN agents a ON a.id = t.agent_id"
	}
	query := fmt.Sprintf("SELECT COUNT(*) FROM tasks t %s WHERE %s", joinSQL, whereSQL)
	var total int
	if err := p.Pool.QueryRow(ctx, query, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count tasks: %w", err)
	}
	return total, nil
}

func (p *Postgres) CancelTask(ctx context.Context, id string) error {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentStatus string
	var threadID *string
	err = tx.QueryRow(ctx, "SELECT status, thread_id FROM tasks WHERE id = $1 FOR UPDATE", id).Scan(&currentStatus, &threadID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("get task status: %w", err)
	}
	if currentStatus == statusSucceeded || currentStatus == statusFailed || currentStatus == statusCancelled || currentStatus == statusTestTamperingDetected || currentStatus == statusBudgetExceeded {
		_ = tx.Commit(ctx)
		return nil
	}

	_, err = tx.Exec(ctx, `
		UPDATE tasks
		SET status = 'cancelled', updated_at = NOW(), completed_at = NOW()
		WHERE id = $1
	`, id)
	if err != nil {
		return fmt.Errorf("update task cancelled: %w", err)
	}

	_, err = tx.Exec(ctx, `
		UPDATE executions
		SET status = 'cancelled', pending_input_request_id = '', completed_at = NOW()
		WHERE task_id = $1 AND status IN ('scheduled', 'running', 'verifying', 'waiting_for_input')
	`, id)
	if err != nil {
		return fmt.Errorf("cancel executions: %w", err)
	}

	if err := releaseThreadWarmStateOnCompletion(ctx, tx, threadID, "", ExecutionResult{Status: statusCancelled}); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

const executionEnrichedSelect = `
	SELECT e.id, e.task_id, e.namespace, e.thread_id, e.workspace_name, e.attempt_number, e.worker_id,
	       e.lease_name, e.sandbox_name, e.resolved_agent_id, e.resolved_harness_id,
	       e.resolved_harness_image, e.resolved_image, e.resolved_model,
	       e.resolved_credential_id, NULLIF(sc.target_key, ''), NULLIF(sc.service, ''),
	       e.resolved_credential_key, e.resolved_workspace, e.resolved_base_ref,
	       e.status, e.pending_input_request_id, e.exit_code, e.verification_passed,
	       e.verification_output, e.tamper_detected, e.diff_stat, e.diff, e.error_message, e.log_buffer, e.response,
	       e.used_input_tokens, e.used_output_tokens, e.used_cached_tokens, e.used_turns, e.used_cost_microcents,
	       e.started_at, e.last_heartbeat_at, e.completed_at, e.created_at
	FROM executions e
	LEFT JOIN tasks t ON t.id = e.task_id
	LEFT JOIN service_credentials sc ON sc.id = e.resolved_credential_id
		AND sc.service <> 'github'
		AND (sc.user_id = t.user_id OR (sc.scope = 'namespace' AND sc.namespace = e.namespace))
`

func scanExecution(row pgx.Row) (Execution, error) {
	var e Execution
	err := row.Scan(
		&e.ID, &e.TaskID, &e.Namespace, &e.ThreadID, &e.WorkspaceName, &e.AttemptNumber, &e.WorkerID,
		&e.LeaseName, &e.SandboxName, &e.ResolvedAgentID, &e.ResolvedHarnessID,
		&e.ResolvedHarnessImage, &e.ResolvedImage, &e.ResolvedModel,
		&e.ResolvedCredentialID, &e.CredentialName, &e.CredentialService,
		&e.ResolvedCredentialKey, &e.ResolvedWorkspace, &e.ResolvedBaseRef,
		&e.Status, &e.PendingInputRequestID, &e.ExitCode, &e.VerificationPassed,
		&e.VerificationOutput, &e.TamperDetected, &e.DiffStat, &e.Diff, &e.ErrorMessage, &e.LogBuffer, &e.Response,
		&e.UsedInputTokens, &e.UsedOutputTokens, &e.UsedCachedTokens, &e.UsedTurns, &e.UsedCostMicrocents,
		&e.StartedAt, &e.LastHeartbeatAt, &e.CompletedAt, &e.CreatedAt,
	)
	return e, err
}

func (p *Postgres) GetExecution(ctx context.Context, id string) (*Execution, error) {
	e, err := scanExecution(p.Pool.QueryRow(ctx, executionEnrichedSelect+` WHERE e.id = $1`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get execution: %w", err)
	}
	return &e, nil
}

func (p *Postgres) ListExecutionsByTask(ctx context.Context, taskID string) ([]Execution, error) {
	rows, err := p.Pool.Query(ctx, executionEnrichedSelect+` WHERE e.task_id = $1 ORDER BY e.attempt_number ASC`, taskID)
	if err != nil {
		return nil, fmt.Errorf("list executions: %w", err)
	}
	defer rows.Close()

	var execs []Execution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, fmt.Errorf("scan execution: %w", err)
		}
		execs = append(execs, e)
	}
	return execs, nil
}

// ClaimNextExecution claims the next scheduled execution using FOR UPDATE SKIP LOCKED
// while ensuring no active execution exists on the same (namespace, workspace_name).
func (p *Postgres) ClaimNextExecution(ctx context.Context, workerID string) (*Execution, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	query := `
		WITH eligible_execution AS (
			SELECT e.id
			FROM executions e
			WHERE e.status = 'scheduled'
			  AND (
				  e.workspace_name = ''
				  OR (
					  NOT EXISTS (
						  SELECT 1 FROM executions active
						  WHERE active.namespace = e.namespace
						    AND active.workspace_name = e.workspace_name
						    AND active.status IN ('running', 'verifying', 'waiting_for_input')
					  )
					  AND NOT EXISTS (
						  SELECT 1 FROM threads th_ws
						  WHERE th_ws.namespace = e.namespace
						    AND th_ws.workspace_name = e.workspace_name
						    AND th_ws.warm_state IN ('waking', 'running_turn')
						    AND (e.thread_id IS NULL OR th_ws.id <> e.thread_id)
					  )
				  )
			  )
			  AND (
				  e.thread_id IS NULL
				  OR (
					  EXISTS (
						  SELECT 1 FROM threads th_ready
						  WHERE th_ready.id = e.thread_id
						    AND th_ready.warm_state IN ('none', 'idle_warm', 'sleeping')
					  )
					  AND NOT EXISTS (
						  SELECT 1 FROM executions active_thread
						  WHERE active_thread.thread_id = e.thread_id
						    AND active_thread.status IN ('running', 'verifying', 'waiting_for_input')
					  )
					  AND NOT EXISTS (
						  SELECT 1 FROM tasks earlier
						  JOIN tasks cur ON cur.id = e.task_id
						  WHERE earlier.thread_id = e.thread_id
						    AND earlier.status IN ('pending', 'running')
						    AND (earlier.created_at, earlier.id) < (cur.created_at, cur.id)
					  )
				  )
			  )
			ORDER BY e.created_at ASC
			FOR UPDATE OF e SKIP LOCKED
			LIMIT 1
		)
		UPDATE executions
		SET status = 'running',
		    worker_id = $1,
		    started_at = NOW(),
		    last_heartbeat_at = NOW()
		FROM eligible_execution
		WHERE executions.id = eligible_execution.id
		RETURNING executions.id, executions.task_id, executions.namespace, executions.thread_id, executions.workspace_name,
		          executions.attempt_number, executions.worker_id, executions.status,
		          executions.used_input_tokens, executions.used_output_tokens, executions.used_cached_tokens,
		          executions.used_turns, executions.used_cost_microcents,
		          executions.started_at, executions.last_heartbeat_at, executions.created_at
	`
	var e Execution
	err = tx.QueryRow(ctx, query, workerID).Scan(
		&e.ID, &e.TaskID, &e.Namespace, &e.ThreadID, &e.WorkspaceName,
		&e.AttemptNumber, &e.WorkerID, &e.Status,
		&e.UsedInputTokens, &e.UsedOutputTokens, &e.UsedCachedTokens,
		&e.UsedTurns, &e.UsedCostMicrocents,
		&e.StartedAt, &e.LastHeartbeatAt, &e.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil // No scheduled execution available
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, nil // Concurrent worker claimed another execution on same workspace
		}
		return nil, fmt.Errorf("claim next execution: %w", err)
	}

	if e.ThreadID != nil && *e.ThreadID != "" {
		var warmState string
		if err := tx.QueryRow(ctx, `SELECT warm_state FROM threads WHERE id = $1 FOR UPDATE`, *e.ThreadID).Scan(&warmState); err != nil {
			return nil, fmt.Errorf("lock thread on claim: %w", err)
		}
		if warmState != ThreadWarmStateNone && warmState != ThreadWarmStateIdleWarm && warmState != ThreadWarmStateSleeping {
			return nil, nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE threads
			SET warm_state = 'waking', idle_expires_at = NULL, updated_at = NOW()
			WHERE id = $1
		`, *e.ThreadID); err != nil {
			return nil, fmt.Errorf("update thread warm_state to waking: %w", err)
		}
	}

	// Update task status from pending to running
	_, err = tx.Exec(ctx, `
		UPDATE tasks
		SET status = 'running', updated_at = NOW()
		WHERE id = $1 AND status = 'pending'
	`, e.TaskID)
	if err != nil {
		return nil, fmt.Errorf("update task status to running: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit execution claim: %w", err)
	}
	return &e, nil
}

func (p *Postgres) UpdateExecutionHeartbeat(ctx context.Context, executionID string) error {
	query := `
		UPDATE executions
		SET last_heartbeat_at = NOW()
		WHERE id = $1 AND status IN ('running', 'verifying', 'waiting_for_input')
	`
	tag, err := p.Pool.Exec(ctx, query, executionID)
	if err != nil {
		return fmt.Errorf("update execution heartbeat: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AppendExecutionLog appends incremental output to an active execution log buffer and updates heartbeat.
// Uses direct UPDATE with tail truncation so concurrent updates do not drop chunks under READ COMMITTED.
func (p *Postgres) AppendExecutionLog(ctx context.Context, executionID string, chunk string) error {
	if chunk == "" {
		return nil
	}
	query := `
		UPDATE executions
		SET log_buffer = CASE
			WHEN OCTET_LENGTH(COALESCE(log_buffer, '') || $2) <= 65536
			THEN COALESCE(log_buffer, '') || $2
			ELSE E'[TRUNCATED]\n' || RIGHT(
				REGEXP_REPLACE(COALESCE(log_buffer, ''), '^(\[TRUNCATED[^\n]*\]\n)?', '') || $2,
				65524
			)
		END,
		last_heartbeat_at = NOW()
		WHERE id = $1 AND status IN ('running', 'verifying', 'waiting_for_input')
	`
	tag, err := p.Pool.Exec(ctx, query, executionID, chunk)
	if err != nil {
		return fmt.Errorf("append execution log: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ExecutionSnapshot captures the immutable resolved execution parameters at dispatch time.
type ExecutionSnapshot struct {
	AgentID       string
	HarnessID     string
	Image         string
	Model         string
	CredentialID  string
	CredentialKey string
	Workspace     string
	BaseRef       string
}

// RecordExecutionSnapshot persists the resolved execution plan snapshot onto an execution row.
func (p *Postgres) RecordExecutionSnapshot(ctx context.Context, executionID string, snap ExecutionSnapshot) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET resolved_agent_id = NULLIF($2, ''),
		    resolved_harness_id = NULLIF($3, ''),
		    resolved_image = NULLIF($4, ''),
		    resolved_harness_image = NULLIF($4, ''),
		    resolved_model = NULLIF($5, ''),
		    resolved_credential_id = NULLIF($6, ''),
		    resolved_credential_key = NULLIF($7, ''),
		    resolved_workspace = NULLIF($8, ''),
		    resolved_base_ref = NULLIF($9, '')
		WHERE id = $1
	`, executionID, snap.AgentID, snap.HarnessID, snap.Image, snap.Model, snap.CredentialID, snap.CredentialKey, snap.Workspace, snap.BaseRef)
	if err != nil {
		return fmt.Errorf("record execution snapshot: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) BindExecutionRunner(ctx context.Context, executionID string, leaseName, sandboxName string) error {
	query := `
		UPDATE executions
		SET lease_name = $2, sandbox_name = $3
		WHERE id = $1
	`
	tag, err := p.Pool.Exec(ctx, query, executionID, leaseName, sandboxName)
	if err != nil {
		return fmt.Errorf("bind execution runner: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *Postgres) TransitionExecutionToVerifying(ctx context.Context, executionID string) error {
	query := `
		UPDATE executions
		SET status = 'verifying', last_heartbeat_at = NOW()
		WHERE id = $1 AND status = 'running'
	`
	tag, err := p.Pool.Exec(ctx, query, executionID)
	if err != nil {
		return fmt.Errorf("transition to verifying: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

type ExecutionResult struct {
	HarnessSessionID, SessionFingerprint string
	Status                               string // succeeded, failed, cancelled, TestTamperingDetected
	ExitCode                             *int
	VerificationPassed                   *bool
	VerificationOutput                   string
	TamperDetected                       bool
	DiffStat                             string
	Diff                                 string
	ErrorMessage                         string
	LogBuffer                            string
	Response                             string
	TraceID                              string
	TerminationReason                    string
	TerminationExitCode                  *int
	QueueToStartMS                       *int64
	SandboxAcquireMS                     *int64
	LLMTotalMS                           *int64
	ToolTotalMS                          *int64
}

// CompleteExecution records terminal results for an execution and evaluates retry budget.
// If retry is triggered, creates a new execution attempt with status 'scheduled'.
func (p *Postgres) CompleteExecution(ctx context.Context, executionID string, res ExecutionResult, nextExecutionID string) (bool, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Fetch execution and task details
	var taskID, namespace, workspaceName, execStatus string
	var threadID *string
	var attemptNumber, maxAttempts int
	var taskStatus string
	query := `
		SELECT e.task_id, e.namespace, e.thread_id, e.workspace_name, e.attempt_number, e.status,
		       t.max_attempts, t.status
		FROM executions e
		JOIN tasks t ON t.id = e.task_id
		WHERE e.id = $1
		FOR UPDATE OF e, t
	`
	err = tx.QueryRow(ctx, query, executionID).Scan(
		&taskID, &namespace, &threadID, &workspaceName, &attemptNumber, &execStatus,
		&maxAttempts, &taskStatus,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, fmt.Errorf("fetch execution for completion: %w", err)
	}

	if isTerminalExecutionStatus(execStatus) {
		committed := false
		if execStatus == statusBudgetExceeded {
			if err := updateBudgetExceededExecutionDiagnostics(ctx, tx, executionID, res); err != nil {
				return false, err
			}
			committed = true
		}
		if threadID != nil && *threadID != "" {
			if err := releaseThreadWarmStateOnCompletion(ctx, tx, threadID, executionID, ExecutionResult{Status: execStatus}); err != nil {
				return false, err
			}
			committed = true
		}
		if committed {
			if err := tx.Commit(ctx); err != nil {
				return false, fmt.Errorf("commit complete execution: %w", err)
			}
		}
		return false, nil
	}

	verificationOutput := truncateTail(res.VerificationOutput)
	diffStat := truncateHead(res.DiffStat)
	diff := truncateHead(res.Diff)
	logBuffer := truncateTail(res.LogBuffer)
	response := truncateResponse(res.Response)

	updateExecQuery := `
		UPDATE executions
		SET status = CASE WHEN status IN ('cancelled', 'BudgetExceeded') THEN status ELSE $2 END,
		    pending_input_request_id = '',
		    exit_code = $3,
		    verification_passed = $4,
		    verification_output = $5,
		    tamper_detected = $6,
		    diff_stat = $7,
		    diff = $8,
		    error_message = $9,
		    log_buffer = $10,
		    response = NULLIF($11, ''),
		    trace_id = COALESCE(NULLIF($12, ''), trace_id),
		    termination_reason = COALESCE(NULLIF($13, ''), termination_reason),
		    termination_exit_code = COALESCE($14, termination_exit_code),
		    queue_to_start_ms = COALESCE($15, queue_to_start_ms),
		    sandbox_acquire_ms = COALESCE($16, sandbox_acquire_ms),
		    llm_total_ms = COALESCE($17, llm_total_ms),
		    tool_total_ms = COALESCE($18, tool_total_ms),
		    completed_at = NOW()
		WHERE id = $1
	`
	_, err = tx.Exec(ctx, updateExecQuery,
		executionID, res.Status, res.ExitCode, res.VerificationPassed,
		verificationOutput, res.TamperDetected, diffStat, diff, res.ErrorMessage, logBuffer, response,
		res.TraceID, res.TerminationReason, res.TerminationExitCode,
		res.QueueToStartMS, res.SandboxAcquireMS, res.LLMTotalMS, res.ToolTotalMS,
	)
	if err != nil {
		return false, fmt.Errorf("update execution terminal state: %w", err)
	}

	retried, err := applyExecutionOutcome(
		ctx, tx, taskID, namespace, threadID, workspaceName, taskStatus,
		attemptNumber, maxAttempts, res.Status, nextExecutionID,
	)
	if err != nil {
		return false, err
	}
	if err := releaseThreadWarmStateOnCompletion(ctx, tx, threadID, executionID, res); err != nil {
		return false, err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit complete execution: %w", err)
	}
	return retried, nil
}

func releaseThreadWarmStateOnCompletion(ctx context.Context, tx pgx.Tx, threadID *string, executionID string, res ExecutionResult) error {
	if threadID == nil || *threadID == "" {
		return nil
	}
	if res.Status != statusSucceeded || len(res.HarnessSessionID) > 128 {
		res.HarnessSessionID = ""
		res.SessionFingerprint = ""
	}
	invalidateCoverage := res.Status == statusFailed || res.Status == statusBudgetExceeded
	if _, err := tx.Exec(ctx, `
		UPDATE threads
		SET harness_session_id=CASE WHEN $3 <> '' THEN $3 ELSE harness_session_id END,
		    session_fingerprint=CASE WHEN $5 THEN '' WHEN $3 <> '' THEN $4 ELSE session_fingerprint END,
		    warm_state = CASE WHEN warm_sandbox_name <> '' THEN 'idle_warm' ELSE 'none' END,
		    idle_expires_at = CASE WHEN warm_sandbox_name <> '' THEN NOW() + interval '5 minutes' ELSE NULL END,
		    updated_at = NOW()
		WHERE id = $1
		  AND warm_state IN ('waking', 'running_turn')
		  AND NOT EXISTS (
			  SELECT 1
			  FROM executions e2
			  JOIN tasks t2 ON t2.id = e2.task_id
			  WHERE t2.thread_id = $1
			    AND e2.id <> $2
			    AND e2.status IN ('running', 'verifying', 'waiting_for_input')
		  )
	`, *threadID, executionID, res.HarnessSessionID, res.SessionFingerprint, invalidateCoverage); err != nil {
		return fmt.Errorf("transition thread warm_state on completion: %w", err)
	}
	return nil
}

func updateBudgetExceededExecutionDiagnostics(ctx context.Context, tx pgx.Tx, executionID string, res ExecutionResult) error {
	verificationOutput := truncateTail(res.VerificationOutput)
	diffStat := truncateHead(res.DiffStat)
	diff := truncateHead(res.Diff)
	logBuffer := truncateTail(res.LogBuffer)
	response := truncateResponse(res.Response)

	_, err := tx.Exec(ctx, `
		UPDATE executions
		SET exit_code = COALESCE($2, exit_code),
		    verification_passed = COALESCE($3, verification_passed),
		    verification_output = CASE WHEN $4 <> '' THEN $4 ELSE verification_output END,
		    tamper_detected = tamper_detected OR $5,
		    diff_stat = CASE WHEN $6 <> '' THEN $6 ELSE diff_stat END,
		    diff = CASE WHEN $7 <> '' THEN $7 ELSE diff END,
		    error_message = CASE WHEN COALESCE(error_message, '') <> '' THEN error_message ELSE $8 END,
		    log_buffer = CASE WHEN $9 <> '' THEN $9 ELSE log_buffer END,
		    response = CASE WHEN $10 <> '' THEN $10 ELSE response END,
		    completed_at = COALESCE(completed_at, NOW())
		WHERE id = $1
	`, executionID, res.ExitCode, res.VerificationPassed, verificationOutput, res.TamperDetected, diffStat, diff, res.ErrorMessage, logBuffer, response)
	if err != nil {
		return fmt.Errorf("update budget-exceeded execution diagnostics: %w", err)
	}
	return nil
}

func isTerminalExecutionStatus(status string) bool {
	switch status {
	case statusSucceeded, statusFailed, statusCancelled, statusTestTamperingDetected, statusBudgetExceeded:
		return true
	default:
		return false
	}
}

func applyExecutionOutcome(
	ctx context.Context,
	tx pgx.Tx,
	taskID, namespace string,
	threadID *string,
	workspaceName, taskStatus string,
	attemptNumber, maxAttempts int,
	resStatus, nextExecutionID string,
) (bool, error) {
	if resStatus == statusCancelled {
		_, err := tx.Exec(ctx, `
			UPDATE tasks
			SET status = 'cancelled', completed_at = NOW(), updated_at = NOW()
			WHERE id = $1 AND status != 'BudgetExceeded'
		`, taskID)
		if err != nil {
			return false, fmt.Errorf("update task cancelled: %w", err)
		}
		return false, nil
	}

	if taskStatus == statusCancelled || taskStatus == statusBudgetExceeded {
		return false, nil
	}

	if resStatus == statusFailed && attemptNumber < maxAttempts && nextExecutionID != "" {
		insertRetry := `
			INSERT INTO executions (
				id, task_id, namespace, thread_id, workspace_name, attempt_number, status, created_at
			) VALUES ($1, $2, $3, $4, $5, $6, 'scheduled', NOW())
		`
		if _, err := tx.Exec(ctx, insertRetry, nextExecutionID, taskID, namespace, threadID, workspaceName, attemptNumber+1); err != nil {
			return false, fmt.Errorf("insert retry execution: %w", err)
		}
		return true, nil
	}

	switch resStatus {
	case statusSucceeded, statusFailed, statusTestTamperingDetected, statusBudgetExceeded:
		_, err := tx.Exec(ctx, `
			UPDATE tasks
			SET status = $2, completed_at = NOW(), updated_at = NOW()
			WHERE id = $1 AND status NOT IN ('cancelled', 'BudgetExceeded')
		`, taskID, resStatus)
		if err != nil {
			return false, fmt.Errorf("update task %s: %w", resStatus, err)
		}
	}
	return false, nil
}

// ReapOrphanExecutions identifies executions with stale heartbeats, marks them failed,
// and schedules retry if retry budget remains.
func (p *Postgres) ReapOrphanExecutions(ctx context.Context, orphanTimeout time.Duration) ([]Execution, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	query := `
		SELECT id, task_id, namespace, thread_id, workspace_name, attempt_number, lease_name, sandbox_name
		FROM executions
		WHERE (status IN ('running', 'verifying') AND last_heartbeat_at < NOW() - $1::interval)
		   OR (status = 'waiting_for_input' AND COALESCE(last_heartbeat_at, started_at, created_at) < NOW() - INTERVAL '24 hours')
		FOR UPDATE SKIP LOCKED
	`
	intervalStr := fmt.Sprintf("%d seconds", int(orphanTimeout.Seconds()))
	rows, err := tx.Query(ctx, query, intervalStr)
	if err != nil {
		return nil, fmt.Errorf("query orphan executions: %w", err)
	}
	defer rows.Close()

	var orphans []Execution
	for rows.Next() {
		var e Execution
		if err := rows.Scan(
			&e.ID, &e.TaskID, &e.Namespace, &e.ThreadID, &e.WorkspaceName, &e.AttemptNumber,
			&e.LeaseName, &e.SandboxName,
		); err != nil {
			return nil, fmt.Errorf("scan orphan: %w", err)
		}
		orphans = append(orphans, e)
	}
	rows.Close()

	for _, orphan := range orphans {
		res := ExecutionResult{
			Status:       statusFailed,
			ErrorMessage: "worker heartbeat timeout; execution orphaned",
		}
		nextExecID := fmt.Sprintf("%s-att%d", orphan.TaskID, orphan.AttemptNumber+1)
		var maxAttempts int
		var taskStatus string
		err = tx.QueryRow(ctx, "SELECT max_attempts, status FROM tasks WHERE id = $1 FOR UPDATE", orphan.TaskID).Scan(&maxAttempts, &taskStatus)
		if err != nil {
			continue
		}

		_, _ = tx.Exec(ctx, `
			UPDATE executions
			SET status = CASE WHEN status IN ('cancelled', 'BudgetExceeded') THEN status ELSE 'failed' END,
			    pending_input_request_id = '',
			    error_message = $2,
			    completed_at = NOW()
			WHERE id = $1
		`, orphan.ID, res.ErrorMessage)

		if orphan.AttemptNumber < maxAttempts && taskStatus != statusCancelled && taskStatus != statusBudgetExceeded {
			_, _ = tx.Exec(ctx, `
				INSERT INTO executions (
					id, task_id, namespace, thread_id, workspace_name, attempt_number, status, created_at
				) VALUES ($1, $2, $3, $4, $5, $6, 'scheduled', NOW())
			`, nextExecID, orphan.TaskID, orphan.Namespace, orphan.ThreadID, orphan.WorkspaceName, orphan.AttemptNumber+1)
		} else if taskStatus != statusCancelled && taskStatus != statusBudgetExceeded {
			_, _ = tx.Exec(ctx, `
				UPDATE tasks
				SET status = 'failed', completed_at = NOW(), updated_at = NOW()
				WHERE id = $1 AND status NOT IN ('cancelled', 'BudgetExceeded')
			`, orphan.TaskID)
		}
		if orphan.ThreadID != nil && *orphan.ThreadID != "" {
			orphanSandboxName := ""
			if orphan.SandboxName != nil {
				orphanSandboxName = *orphan.SandboxName
			}
			_, _ = tx.Exec(ctx, `
				UPDATE threads
				SET warm_state = CASE WHEN warm_sandbox_name <> '' OR $2 <> '' THEN 'suspending' ELSE 'none' END,
				    idle_expires_at = NULL,
				    updated_at = NOW()
				WHERE id = $1 AND warm_state IN ('waking', 'running_turn')
			`, *orphan.ThreadID, orphanSandboxName)
		}
	}

	// Self-heal any thread left stuck in waking/running_turn with no active execution.
	if _, err := tx.Exec(ctx, `
		UPDATE threads
		SET warm_state = CASE WHEN warm_sandbox_name <> '' THEN 'idle_warm' ELSE 'none' END,
		    idle_expires_at = CASE WHEN warm_sandbox_name <> '' THEN NOW() + interval '5 minutes' ELSE NULL END,
		    updated_at = NOW()
		WHERE warm_state IN ('waking', 'running_turn')
		  AND updated_at < NOW() - interval '30 seconds'
		  AND NOT EXISTS (
			  SELECT 1
			  FROM executions e
			  JOIN tasks t ON t.id = e.task_id
			  WHERE t.thread_id = threads.id
			    AND e.status IN ('running', 'verifying', 'waiting_for_input')
		  )
	`); err != nil {
		return nil, fmt.Errorf("heal stuck thread warm_state: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit orphan reap: %w", err)
	}
	return orphans, nil
}

// TaskBudgetReconciliation captures actual usage and released reservations for a single completed LLM call.
type TaskBudgetReconciliation struct {
	ExecutionID            string
	InputTokens            int64
	OutputTokens           int64
	CachedTokens           int64
	Turns                  int
	CostMicrocents         int64
	ReleasedTokens         int64
	ReleasedTurns          int
	ReleasedCostMicrocents int64
}

// ReserveTaskBudget atomically reserves estimated tokens, cost, and 1 turn for an active task.
// Returns ErrUnknownModelPrice if max_cost_microcents is configured and priceKnown is false.
// Returns ErrBudgetExceeded if the task is already BudgetExceeded or if any configured limit would be exceeded.
func (p *Postgres) ReserveTaskBudget(ctx context.Context, taskID string, reserveTokens, reserveCostMicrocents int64, priceKnown bool) (*Task, error) {
	if reserveTokens < 0 || reserveCostMicrocents < 0 {
		return nil, fmt.Errorf("budget reservation must be non-negative")
	}
	query := `
		UPDATE tasks t
		SET reserved_tokens = t.reserved_tokens + $2,
		    reserved_cost_microcents = t.reserved_cost_microcents + $3,
		    reserved_turns = t.reserved_turns + 1,
		    updated_at = NOW()
		WHERE t.id = $1
		  AND t.status IN ('pending', 'running')
		  AND (t.max_total_tokens IS NULL OR t.used_input_tokens + t.used_output_tokens + t.used_cached_tokens + t.reserved_tokens + $2 <= t.max_total_tokens)
		  AND (t.max_cost_microcents IS NULL OR ($4 AND t.used_cost_microcents + t.reserved_cost_microcents + $3 <= t.max_cost_microcents))
		  AND (t.max_turns IS NULL OR t.used_turns + t.reserved_turns + 1 <= t.max_turns)
		RETURNING ` + taskSelectColumns
	t, err := scanTask(p.Pool.QueryRow(ctx, query, taskID, reserveTokens, reserveCostMicrocents, priceKnown))
	if err == nil {
		return &t, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("reserve task budget: %w", err)
	}

	var status string
	var maxCostMicrocents *int64
	err = p.Pool.QueryRow(ctx, "SELECT status, max_cost_microcents FROM tasks WHERE id = $1", taskID).Scan(&status, &maxCostMicrocents)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("check task status for budget reservation: %w", err)
	}
	if status != statusBudgetExceeded && status != statusPending && status != statusRunning {
		return nil, ErrInvalidStatus
	}
	if status == statusBudgetExceeded {
		return nil, ErrBudgetExceeded
	}
	if !priceKnown && maxCostMicrocents != nil {
		return nil, ErrUnknownModelPrice
	}
	return nil, ErrBudgetExceeded
}

// ReconcileTaskBudget atomically records actual token/turn/cost usage and releases reserved amounts.
// If rec.ExecutionID is non-empty, the corresponding execution usage counters are also incremented.
func (p *Postgres) ReconcileTaskBudget(ctx context.Context, taskID string, rec TaskBudgetReconciliation) (*Task, error) {
	if rec.InputTokens < 0 || rec.OutputTokens < 0 || rec.CachedTokens < 0 || rec.Turns < 0 ||
		rec.CostMicrocents < 0 || rec.ReleasedTokens < 0 || rec.ReleasedTurns < 0 || rec.ReleasedCostMicrocents < 0 {
		return nil, fmt.Errorf("budget reconciliation values must be non-negative")
	}

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	query := `
		UPDATE tasks t
		SET used_input_tokens = t.used_input_tokens + $2,
		    used_output_tokens = t.used_output_tokens + $3,
		    used_cached_tokens = t.used_cached_tokens + $4,
		    used_turns = t.used_turns + $5,
		    used_cost_microcents = t.used_cost_microcents + $6,
		    reserved_tokens = GREATEST(0, t.reserved_tokens - $7),
		    reserved_turns = GREATEST(0, t.reserved_turns - $8),
		    reserved_cost_microcents = GREATEST(0, t.reserved_cost_microcents - $9),
		    updated_at = NOW()
		WHERE t.id = $1
		RETURNING ` + taskSelectColumns
	t, err := scanTask(tx.QueryRow(ctx, query,
		taskID,
		rec.InputTokens, rec.OutputTokens, rec.CachedTokens, rec.Turns, rec.CostMicrocents,
		rec.ReleasedTokens, rec.ReleasedTurns, rec.ReleasedCostMicrocents,
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("reconcile task budget: %w", err)
	}

	if rec.ExecutionID != "" {
		_, err = tx.Exec(ctx, `
			UPDATE executions
			SET used_input_tokens = used_input_tokens + $2,
			    used_output_tokens = used_output_tokens + $3,
			    used_cached_tokens = used_cached_tokens + $4,
			    used_turns = used_turns + $5,
			    used_cost_microcents = used_cost_microcents + $6
			WHERE id = $1 AND task_id = $7
		`, rec.ExecutionID, rec.InputTokens, rec.OutputTokens, rec.CachedTokens, rec.Turns, rec.CostMicrocents, taskID)
		if err != nil {
			return nil, fmt.Errorf("reconcile execution budget: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit budget reconciliation: %w", err)
	}
	return &t, nil
}

// MarkTaskBudgetExceeded atomically transitions an active task and its active executions to BudgetExceeded.
// If the task is already in a terminal state, that terminal state is preserved.
func (p *Postgres) MarkTaskBudgetExceeded(ctx context.Context, taskID, reason string) (*Task, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	query := `
		UPDATE tasks t
		SET status = 'BudgetExceeded',
		    completed_at = COALESCE(t.completed_at, NOW()),
		    updated_at = NOW()
		WHERE t.id = $1
		  AND t.status IN ('pending', 'running')
		RETURNING ` + taskSelectColumns
	t, err := scanTask(tx.QueryRow(ctx, query, taskID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			_ = tx.Rollback(ctx)
			existing, getErr := p.GetTask(ctx, taskID)
			if getErr != nil {
				return nil, getErr
			}
			return existing, nil
		}
		return nil, fmt.Errorf("mark task budget exceeded: %w", err)
	}

	_, err = tx.Exec(ctx, `
		UPDATE executions
		SET status = 'BudgetExceeded',
		    pending_input_request_id = '',
		    error_message = COALESCE(NULLIF($2, ''), error_message, 'task budget exceeded'),
		    completed_at = COALESCE(completed_at, NOW())
		WHERE task_id = $1 AND status IN ('scheduled', 'running', 'verifying', 'waiting_for_input')
	`, taskID, reason)
	if err != nil {
		return nil, fmt.Errorf("mark executions budget exceeded: %w", err)
	}

	if err := releaseThreadWarmStateOnCompletion(ctx, tx, t.ThreadID, "", ExecutionResult{Status: statusBudgetExceeded}); err != nil {
		return nil, err
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit mark task budget exceeded: %w", err)
	}
	return &t, nil
}

func encodeTestOracleJSON(patterns []string) ([]byte, error) {
	if len(patterns) == 0 {
		return []byte("[]"), nil
	}
	raw, err := json.Marshal(patterns)
	if err != nil {
		return nil, fmt.Errorf("marshal test_oracle: %w", err)
	}
	return raw, nil
}

func decodeTestOracleJSON(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// OverviewSeriesPoint represents one hourly bucket of task and token usage for a namespace.
type OverviewSeriesPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Tasks     int       `json:"tasks"`
	Tokens    int64     `json:"tokens"`
}

// ListOverviewSeries24h returns 24 hourly UTC buckets of task counts and total token usage.
func (p *Postgres) ListOverviewSeries24h(ctx context.Context, namespace string) ([]OverviewSeriesPoint, error) {
	ns := strings.TrimSpace(namespace)
	rows, err := p.Pool.Query(ctx, `
		WITH buckets AS (
			SELECT generate_series(
				date_trunc('hour', NOW()) - interval '23 hours',
				date_trunc('hour', NOW()),
				interval '1 hour'
			) AS bucket
		)
		SELECT
			b.bucket,
			COUNT(t.id)::int AS tasks,
			COALESCE(SUM(t.used_input_tokens + t.used_output_tokens + t.used_cached_tokens), 0)::bigint AS tokens
		FROM buckets b
		LEFT JOIN tasks t
			ON t.namespace = $1
			AND t.created_at >= b.bucket
			AND t.created_at < b.bucket + interval '1 hour'
		GROUP BY b.bucket
		ORDER BY b.bucket ASC
	`, ns)
	if err != nil {
		return nil, fmt.Errorf("list overview series for namespace %s: %w", ns, err)
	}
	defer rows.Close()
	points := make([]OverviewSeriesPoint, 0, 24)
	for rows.Next() {
		var pt OverviewSeriesPoint
		if err := rows.Scan(&pt.Timestamp, &pt.Tasks, &pt.Tokens); err != nil {
			return nil, fmt.Errorf("scan overview series point: %w", err)
		}
		pt.Timestamp = pt.Timestamp.UTC()
		points = append(points, pt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate overview series points: %w", err)
	}
	return points, nil
}

// CountOverview returns aggregate task and agent counts for a namespace.
func (p *Postgres) CountOverview(ctx context.Context, namespace string) (tasksTotal, tasksActive, agentsTotal int, err error) {
	ns := strings.TrimSpace(namespace)
	err = p.Pool.QueryRow(ctx, `
		SELECT
			(SELECT COUNT(*) FROM tasks WHERE namespace = $1),
			(SELECT COUNT(*) FROM tasks WHERE namespace = $1 AND status IN ('pending', 'running')),
			(SELECT COUNT(*) FROM agents WHERE (owner_kind = 'platform' AND (COALESCE(owner_namespace, '') = '' OR owner_namespace = $1)) OR (owner_kind IN ('namespace', 'user') AND owner_namespace = $1))
	`, ns).Scan(&tasksTotal, &tasksActive, &agentsTotal)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("count overview for namespace %s: %w", ns, err)
	}
	return tasksTotal, tasksActive, agentsTotal, nil
}
