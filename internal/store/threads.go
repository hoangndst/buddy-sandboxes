package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	ThreadStatusActive   = "active"
	ThreadStatusArchived = "archived"

	ThreadWarmStateNone        = "none"
	ThreadWarmStateWaking      = "waking"
	ThreadWarmStateRunningTurn = "running_turn"
	ThreadWarmStateIdleWarm    = "idle_warm"
	ThreadWarmStateSuspending  = "suspending"
	ThreadWarmStateSleeping    = "sleeping"
)

// Thread groups sequential tasks into a multi-turn agent conversation.
type Thread struct {
	HarnessSessionID, SessionFingerprint string     `json:"-"`
	ID                                   string     `json:"id"`
	Namespace                            string     `json:"namespace"`
	UserID                               *string    `json:"userId,omitempty"`
	AgentID                              *string    `json:"agentId,omitempty"`
	AgentName                            *string    `json:"agentName,omitempty"`
	WorkspaceName                        string     `json:"workspaceName"`
	Title                                string     `json:"title"`
	Status                               string     `json:"status"`
	WarmSandboxName                      string     `json:"warmSandboxName,omitempty"`
	WarmState                            string     `json:"warmState,omitempty"`
	IdleExpiresAt                        *time.Time `json:"idleExpiresAt,omitempty"`
	CreatedAt                            time.Time  `json:"createdAt"`
	UpdatedAt                            time.Time  `json:"updatedAt"`
	LastTaskAt                           *time.Time `json:"lastTaskAt,omitempty"`
}

// ThreadFilter scopes thread listing queries.
type ThreadFilter struct {
	Namespace     string
	UserID        string
	AgentID       string
	WorkspaceName string
	Status        string
	Limit         int
	Offset        int
}

// ThreadTurn summarizes a single task turn and its latest execution output.
type ThreadTurn struct {
	TaskID          string     `json:"taskId"`
	ExecutionID     string     `json:"executionId,omitempty"`
	ExecutionStatus string     `json:"executionStatus,omitempty"`
	Prompt          string     `json:"prompt"`
	Response        string     `json:"response,omitempty"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"createdAt"`
	CompletedAt     *time.Time `json:"completedAt,omitempty"`
}

const threadSelectColumns = `
	th.id, th.namespace, th.user_id, th.agent_id, a.name,
	th.workspace_name, th.title, th.status,
	th.warm_sandbox_name, th.warm_state, th.idle_expires_at,
	th.created_at, th.updated_at, th.last_task_at, th.harness_session_id, th.session_fingerprint
`

func scanThread(row pgx.Row) (Thread, error) {
	var th Thread
	err := row.Scan(
		&th.ID, &th.Namespace, &th.UserID, &th.AgentID, &th.AgentName,
		&th.WorkspaceName, &th.Title, &th.Status,
		&th.WarmSandboxName, &th.WarmState, &th.IdleExpiresAt,
		&th.CreatedAt, &th.UpdatedAt, &th.LastTaskAt, &th.HarnessSessionID, &th.SessionFingerprint,
	)
	return th, err
}

// CreateThread persists a new thread in Postgres.
func (p *Postgres) CreateThread(ctx context.Context, th *Thread) (*Thread, error) {
	if th == nil || strings.TrimSpace(th.ID) == "" || strings.TrimSpace(th.Namespace) == "" {
		return nil, fmt.Errorf("required thread fields missing")
	}
	status := strings.TrimSpace(th.Status)
	if status == "" {
		status = ThreadStatusActive
	}
	_, err := p.Pool.Exec(ctx, `
		INSERT INTO threads (id, namespace, user_id, agent_id, workspace_name, title, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), NOW())
	`, th.ID, th.Namespace, th.UserID, th.AgentID, strings.TrimSpace(th.WorkspaceName), strings.TrimSpace(th.Title), status)
	if err != nil {
		return nil, fmt.Errorf("insert thread: %w", err)
	}
	return p.GetThread(ctx, th.ID)
}

// GetThread returns a thread by ID.
func (p *Postgres) GetThread(ctx context.Context, id string) (*Thread, error) {
	th, err := scanThread(p.Pool.QueryRow(ctx, `
		SELECT `+threadSelectColumns+`
		FROM threads th
		LEFT JOIN agents a ON a.id = th.agent_id
		WHERE th.id = $1
	`, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get thread: %w", err)
	}
	return &th, nil
}

// ListThreads returns paginated threads matching filter and total count.
func (p *Postgres) ListThreads(ctx context.Context, filter ThreadFilter) ([]Thread, int, error) {
	if filter.Limit <= 0 || filter.Limit > 100 {
		filter.Limit = 20
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	var conds []string
	var args []any
	addCond := func(col string, val any) {
		args = append(args, val)
		conds = append(conds, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if filter.Namespace != "" {
		addCond("th.namespace", filter.Namespace)
	}
	if filter.UserID != "" {
		addCond("th.user_id", filter.UserID)
	}
	if filter.AgentID != "" {
		addCond("th.agent_id", filter.AgentID)
	}
	if filter.WorkspaceName != "" {
		addCond("th.workspace_name", filter.WorkspaceName)
	}
	if filter.Status != "" {
		addCond("th.status", filter.Status)
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int
	if err := p.Pool.QueryRow(ctx, "SELECT COUNT(*) FROM threads th "+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count threads: %w", err)
	}

	query := fmt.Sprintf(`
		SELECT %s
		FROM threads th
		LEFT JOIN agents a ON a.id = th.agent_id
		%s
		ORDER BY th.updated_at DESC, th.id DESC
		LIMIT $%d OFFSET $%d
	`, threadSelectColumns, whereClause, len(args)+1, len(args)+2)
	args = append(args, filter.Limit, filter.Offset)

	rows, err := p.Pool.Query(ctx, query, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list threads: %w", err)
	}
	defer rows.Close()

	var out []Thread
	for rows.Next() {
		th, err := scanThread(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scan thread: %w", err)
		}
		out = append(out, th)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate threads: %w", err)
	}
	return out, total, nil
}

// UpdateThread updates mutable fields (title, status) on a thread.
func (p *Postgres) UpdateThread(ctx context.Context, id string, title, status *string) (*Thread, error) {
	if title == nil && status == nil {
		return p.GetThread(ctx, id)
	}
	var sets []string
	var args []any
	if title != nil {
		args = append(args, strings.TrimSpace(*title))
		sets = append(sets, fmt.Sprintf("title = $%d", len(args)))
	}
	if status != nil {
		args = append(args, strings.TrimSpace(*status))
		sets = append(sets, fmt.Sprintf("status = $%d", len(args)))
	}
	sets = append(sets, "updated_at = NOW()")
	args = append(args, id)

	tag, err := p.Pool.Exec(ctx, fmt.Sprintf("UPDATE threads SET %s WHERE id = $%d", strings.Join(sets, ", "), len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("update thread: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	return p.GetThread(ctx, id)
}

// DeleteThread deletes a thread unless an active task or warm operation is in progress.
func (p *Postgres) DeleteThread(ctx context.Context, id string) error {
	_, _, err := p.DeleteThreadWithSandbox(ctx, id)
	return err
}

// DeleteThreadWithSandbox deletes a thread and returns its namespace and warm sandbox name (if any) for K8s cleanup.
func (p *Postgres) DeleteThreadWithSandbox(ctx context.Context, id string) (string, string, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return "", "", fmt.Errorf("begin delete thread: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var ns, warmSandbox, warmState string
	err = tx.QueryRow(ctx, `
		SELECT namespace, warm_sandbox_name, warm_state
		FROM threads WHERE id = $1 FOR UPDATE
	`, id).Scan(&ns, &warmSandbox, &warmState)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", ErrNotFound
		}
		return "", "", fmt.Errorf("lock thread for delete: %w", err)
	}
	if warmState == ThreadWarmStateWaking || warmState == ThreadWarmStateRunningTurn || warmState == ThreadWarmStateSuspending {
		return "", "", ErrConflict
	}

	var hasActive bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM tasks
			WHERE thread_id = $1 AND status IN ('pending', 'running')
		)
	`, id).Scan(&hasActive); err != nil {
		return "", "", fmt.Errorf("check active thread tasks: %w", err)
	}
	if hasActive {
		return "", "", ErrConflict
	}

	if _, err := tx.Exec(ctx, `DELETE FROM threads WHERE id = $1`, id); err != nil {
		return "", "", fmt.Errorf("delete thread: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", fmt.Errorf("commit delete thread: %w", err)
	}
	return ns, warmSandbox, nil
}

// SetThreadRunningTurn transitions a waking thread to running_turn and records its warm sandbox name.
func (p *Postgres) SetThreadRunningTurn(ctx context.Context, threadID, sandboxName string) error {
	_, err := p.Pool.Exec(ctx, `
		UPDATE threads
		SET warm_sandbox_name = $2,
		    warm_state = 'running_turn',
		    idle_expires_at = NULL,
		    updated_at = NOW()
		WHERE id = $1
	`, threadID, sandboxName)
	return err
}

// ClearThreadWarmSandbox resets a thread's warm sandbox association to none.
func (p *Postgres) ClearThreadWarmSandbox(ctx context.Context, threadID string) error {
	_, err := p.Pool.Exec(ctx, `
		UPDATE threads
		SET warm_sandbox_name = '',
		    warm_state = 'none',
		    idle_expires_at = NULL,
		    updated_at = NOW()
		WHERE id = $1
	`, threadID)
	return err
}

// ClaimExpiredWarmThreads atomically marks expired idle_warm threads as suspending for the idle sweeper.
func (p *Postgres) ClaimExpiredWarmThreads(ctx context.Context, limit int) ([]Thread, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := p.Pool.Query(ctx, `
		WITH expired AS (
			SELECT id
			FROM threads
			WHERE warm_state = 'idle_warm'
			  AND idle_expires_at IS NOT NULL
			  AND idle_expires_at <= NOW()
			ORDER BY idle_expires_at ASC
			FOR UPDATE SKIP LOCKED
			LIMIT $1
		)
		UPDATE threads th
		SET warm_state = 'suspending',
		    updated_at = NOW()
		FROM expired
		WHERE th.id = expired.id
		RETURNING th.id, th.namespace, th.user_id, th.agent_id, NULL::text,
		          th.workspace_name, th.title, th.status,
		          th.warm_sandbox_name, th.warm_state, th.idle_expires_at,
		          th.created_at, th.updated_at, th.last_task_at, th.harness_session_id, th.session_fingerprint
	`, limit)
	if err != nil {
		return nil, fmt.Errorf("claim expired warm threads: %w", err)
	}
	defer rows.Close()

	var out []Thread
	for rows.Next() {
		th, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan expired warm thread: %w", err)
		}
		out = append(out, th)
	}
	return out, rows.Err()
}

// CompleteThreadSuspend transitions a suspending thread to sleeping (or none if sandbox no longer exists).
func (p *Postgres) CompleteThreadSuspend(ctx context.Context, threadID string, sandboxExists bool) error {
	if !sandboxExists {
		_, err := p.Pool.Exec(ctx, `
			UPDATE threads
			SET warm_sandbox_name = '',
			    warm_state = 'none',
			    idle_expires_at = NULL,
			    updated_at = NOW()
			WHERE id = $1 AND warm_state IN ('suspending', 'idle_warm', 'waking')
		`, threadID)
		return err
	}
	_, err := p.Pool.Exec(ctx, `
		UPDATE threads
		SET warm_state = 'sleeping',
		    idle_expires_at = NULL,
		    updated_at = NOW()
		WHERE id = $1 AND warm_state IN ('suspending', 'idle_warm', 'waking')
	`, threadID)
	return err
}

// SyncThreadSuspensionState aligns a thread's warm_state and idle_expires_at with manual
// sandbox suspend/resume requests without overwriting active turn states.
func (p *Postgres) SyncThreadSuspensionState(ctx context.Context, threadID string, suspend bool, idleTTL time.Duration) error {
	if suspend {
		_, err := p.Pool.Exec(ctx, `
			UPDATE threads
			SET warm_state = 'sleeping',
			    idle_expires_at = NULL,
			    updated_at = NOW()
			WHERE id = $1
			  AND warm_state NOT IN ('waking', 'running_turn', 'suspending')
		`, threadID)
		return err
	}
	if idleTTL <= 0 {
		idleTTL = 5 * time.Minute
	}
	interval := fmt.Sprintf("%d milliseconds", idleTTL.Milliseconds())
	_, err := p.Pool.Exec(ctx, `
		UPDATE threads
		SET warm_state = 'idle_warm',
		    idle_expires_at = NOW() + $2::interval,
		    updated_at = NOW()
		WHERE id = $1
		  AND warm_state NOT IN ('waking', 'running_turn', 'suspending')
	`, threadID, interval)
	return err
}

// RecoverStuckSuspendingThreads atomically claims threads stuck in suspending longer than staleAfter.
func (p *Postgres) RecoverStuckSuspendingThreads(ctx context.Context, staleAfter time.Duration) ([]Thread, error) {
	ms := fmt.Sprintf("%d milliseconds", staleAfter.Milliseconds())
	rows, err := p.Pool.Query(ctx, `
		WITH stuck AS (
			SELECT id
			FROM threads
			WHERE warm_state = 'suspending'
			  AND updated_at < NOW() - $1::interval
			ORDER BY updated_at ASC
			FOR UPDATE SKIP LOCKED
			LIMIT 20
		)
		UPDATE threads th
		SET updated_at = NOW()
		FROM stuck
		WHERE th.id = stuck.id
		RETURNING th.id, th.namespace, th.user_id, th.agent_id, NULL::text,
		          th.workspace_name, th.title, th.status,
		          th.warm_sandbox_name, th.warm_state, th.idle_expires_at,
		          th.created_at, th.updated_at, th.last_task_at, th.harness_session_id, th.session_fingerprint
	`, ms)
	if err != nil {
		return nil, fmt.Errorf("claim stuck suspending threads: %w", err)
	}
	defer rows.Close()

	var out []Thread
	for rows.Next() {
		th, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan stuck suspending thread: %w", err)
		}
		out = append(out, th)
	}
	return out, rows.Err()
}

// ClaimIdleWarmThreadsOnWorkspace atomically marks idle_warm threads holding workspaceName as suspending.
func (p *Postgres) ClaimIdleWarmThreadsOnWorkspace(ctx context.Context, namespace, workspaceName, excludeThreadID string) ([]Thread, error) {
	if strings.TrimSpace(workspaceName) == "" {
		return nil, nil
	}
	rows, err := p.Pool.Query(ctx, `
		WITH target AS (
			SELECT id
			FROM threads
			WHERE namespace = $1
			  AND workspace_name = $2
			  AND warm_state = 'idle_warm'
			  AND id <> $3
			FOR UPDATE SKIP LOCKED
		)
		UPDATE threads th
		SET warm_state = 'suspending',
		    updated_at = NOW()
		FROM target
		WHERE th.id = target.id
		RETURNING th.id, th.namespace, th.user_id, th.agent_id, NULL::text,
		          th.workspace_name, th.title, th.status,
		          th.warm_sandbox_name, th.warm_state, th.idle_expires_at,
		          th.created_at, th.updated_at, th.last_task_at, th.harness_session_id, th.session_fingerprint
	`, namespace, workspaceName, excludeThreadID)
	if err != nil {
		return nil, fmt.Errorf("claim idle warm threads on workspace: %w", err)
	}
	defer rows.Close()

	var out []Thread
	for rows.Next() {
		th, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, th)
	}
	return out, rows.Err()
}

// ListThreadTurns returns chronological turns (tasks + latest execution response) for a thread.
func (p *Postgres) ListThreadTurns(ctx context.Context, threadID string, limit int) ([]ThreadTurn, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := p.Pool.Query(ctx, `
		SELECT task_id, execution_id, execution_status, prompt, response, status, created_at, completed_at
		FROM (
			SELECT t.id AS task_id, COALESCE(le.id, '') AS execution_id,
			       COALESCE(le.status, '') AS execution_status, t.prompt,
			       COALESCE(le.response, '') AS response, t.status, t.created_at, t.completed_at
			FROM tasks t
			LEFT JOIN LATERAL (
				SELECT e.id, e.status, e.response
				FROM executions e
				WHERE e.task_id = t.id
				ORDER BY e.attempt_number DESC
				LIMIT 1
			) le ON true
			WHERE t.thread_id = $1
			ORDER BY t.created_at DESC, t.id DESC
			LIMIT $2
		) recent
		ORDER BY created_at ASC, task_id ASC
	`, threadID, limit)
	if err != nil {
		return nil, fmt.Errorf("list thread turns: %w", err)
	}
	defer rows.Close()

	var turns []ThreadTurn
	for rows.Next() {
		var turn ThreadTurn
		if err := rows.Scan(
			&turn.TaskID, &turn.ExecutionID, &turn.ExecutionStatus, &turn.Prompt, &turn.Response,
			&turn.Status, &turn.CreatedAt, &turn.CompletedAt,
		); err != nil {
			return nil, fmt.Errorf("scan thread turn: %w", err)
		}
		turns = append(turns, turn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate thread turns: %w", err)
	}
	return turns, nil
}

// ListRecentCompletedThreadTurns returns the most recent completed turns for prompt-history injection,
// excluding excludeTaskID and ordered chronologically (oldest first).
func (p *Postgres) ListRecentCompletedThreadTurns(ctx context.Context, threadID, excludeTaskID string, limit int) ([]ThreadTurn, error) {
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	rows, err := p.Pool.Query(ctx, `
		SELECT task_id, execution_id, prompt, response, status, created_at, completed_at
		FROM (
			SELECT t.id AS task_id, COALESCE(le.id, '') AS execution_id, t.prompt,
			       COALESCE(le.response, '') AS response, t.status, t.created_at, t.completed_at
			FROM tasks t
			LEFT JOIN LATERAL (
				SELECT e.id, e.response
				FROM executions e
				WHERE e.task_id = t.id
				ORDER BY e.attempt_number DESC
				LIMIT 1
			) le ON true
			WHERE t.thread_id = $1
			  AND t.id <> $2
			  AND t.status IN ('succeeded', 'failed', 'BudgetExceeded')
			ORDER BY t.created_at DESC, t.id DESC
			LIMIT $3
		) recent
		ORDER BY created_at ASC, task_id ASC
	`, threadID, excludeTaskID, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent thread turns: %w", err)
	}
	defer rows.Close()

	var turns []ThreadTurn
	for rows.Next() {
		var turn ThreadTurn
		if err := rows.Scan(
			&turn.TaskID, &turn.ExecutionID, &turn.Prompt, &turn.Response,
			&turn.Status, &turn.CreatedAt, &turn.CompletedAt,
		); err != nil {
			return nil, fmt.Errorf("scan recent thread turn: %w", err)
		}
		turns = append(turns, turn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate recent thread turns: %w", err)
	}
	return turns, nil
}
