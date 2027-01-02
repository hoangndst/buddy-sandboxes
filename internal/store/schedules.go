package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/robfig/cron/v3"
)

const (
	ConcurrencyAllow   = "Allow"
	ConcurrencyForbid  = "Forbid"
	ConcurrencyReplace = "Replace"

	DefaultPreWakeSeconds = 45
	MaxPreWakeSeconds     = 600
)

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// Schedule represents a recurring cron schedule stored in PostgreSQL.
type Schedule struct {
	ID                      string     `json:"id"`
	Namespace               string     `json:"namespace"`
	UserID                  *string    `json:"userId,omitempty"`
	Name                    string     `json:"name"`
	CronExpr                string     `json:"cronExpr"`
	Timezone                string     `json:"timezone"`
	AgentID                 string     `json:"agentId"`
	ThreadID                *string    `json:"threadId,omitempty"`
	WorkspaceName           string     `json:"workspaceName,omitempty"`
	Prompt                  string     `json:"prompt"`
	ConcurrencyPolicy       string     `json:"concurrencyPolicy"`
	StartingDeadlineSeconds *int       `json:"startingDeadlineSeconds,omitempty"`
	PreWakeSeconds          int        `json:"preWakeSeconds"`
	Suspended               bool       `json:"suspended"`
	NextRunAt               time.Time  `json:"nextRunAt"`
	PreWakeAt               *time.Time `json:"preWakeAt,omitempty"`
	PreWokenForRunAt        *time.Time `json:"preWokenForRunAt,omitempty"`
	LastRunAt               *time.Time `json:"lastRunAt,omitempty"`
	LastTaskID              *string    `json:"lastTaskId,omitempty"`
	CreatedAt               time.Time  `json:"createdAt"`
	UpdatedAt               time.Time  `json:"updatedAt"`
}

// SchedulePatch holds partial updates to a schedule.
type SchedulePatch struct {
	Name                    *string
	CronExpr                *string
	Timezone                *string
	AgentID                 *string
	ThreadID                *string
	WorkspaceName           *string
	Prompt                  *string
	ConcurrencyPolicy       *string
	StartingDeadlineSeconds *int
	PreWakeSeconds          *int
	Suspended               *bool
}

// PreWakeCandidate represents a schedule whose warm sandbox should be pre-woken before next_run_at.
type PreWakeCandidate struct {
	ScheduleID      string
	Namespace       string
	ThreadID        *string
	WarmSandboxName string
	NextRunAt       time.Time
}

// ScheduleTriggerResult summarizes the outcome of claiming or manually triggering a schedule.
type ScheduleTriggerResult struct {
	ScheduleID       string
	Namespace        string
	TaskID           string
	ExecutionID      string
	CancelledTaskIDs []string
	Skipped          bool
	SkipReason       string
}

const scheduleColumns = `
	id, namespace, user_id, name, cron_expr, timezone, agent_id, thread_id,
	workspace_name, prompt, concurrency_policy, starting_deadline_seconds,
	pre_wake_seconds, suspended, next_run_at, pre_wake_at, pre_woken_for_run_at,
	last_run_at, last_task_id, created_at, updated_at
`

func scanSchedule(row pgx.Row) (Schedule, error) {
	var s Schedule
	err := row.Scan(
		&s.ID, &s.Namespace, &s.UserID, &s.Name, &s.CronExpr, &s.Timezone,
		&s.AgentID, &s.ThreadID, &s.WorkspaceName, &s.Prompt,
		&s.ConcurrencyPolicy, &s.StartingDeadlineSeconds, &s.PreWakeSeconds,
		&s.Suspended, &s.NextRunAt, &s.PreWakeAt, &s.PreWokenForRunAt,
		&s.LastRunAt, &s.LastTaskID, &s.CreatedAt, &s.UpdatedAt,
	)
	return s, err
}

func generateScheduleRandomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(b))
}

// ScheduleIdempotencyKey returns the deterministic task idempotency key for a scheduled tick.
func ScheduleIdempotencyKey(scheduleID string, runAt time.Time) string {
	return fmt.Sprintf("sched:%s:%d", scheduleID, runAt.UTC().Unix())
}

// NextCronRun parses a 5-field cron expression and IANA timezone and returns the next scheduled instant after `after` in UTC.
func NextCronRun(cronExpr, timezone string, after time.Time) (time.Time, error) {
	expr := strings.TrimSpace(cronExpr)
	if expr == "" {
		return time.Time{}, fmt.Errorf("cronExpr is required")
	}
	sched, err := cronParser.Parse(expr)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid cronExpr: %w", err)
	}
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		tz = defaultScheduleTimezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid timezone %q: %w", tz, err)
	}
	next := sched.Next(after.In(loc))
	if next.IsZero() {
		return time.Time{}, fmt.Errorf("cronExpr %q has no future run time", expr)
	}
	return next.UTC(), nil
}

// ValidateScheduleFields validates cron expression, timezone, concurrency policy, and bounds.
func ValidateScheduleFields(cronExpr, timezone, concurrencyPolicy string, startingDeadlineSeconds *int, preWakeSeconds int) error {
	if _, err := NextCronRun(cronExpr, timezone, time.Now()); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	switch concurrencyPolicy {
	case ConcurrencyAllow, ConcurrencyForbid, ConcurrencyReplace:
	default:
		return fmt.Errorf("%w: invalid concurrencyPolicy %q: must be Allow, Forbid, or Replace", ErrInvalidInput, concurrencyPolicy)
	}
	if startingDeadlineSeconds != nil && *startingDeadlineSeconds <= 0 {
		return fmt.Errorf("%w: startingDeadlineSeconds must be > 0", ErrInvalidInput)
	}
	if preWakeSeconds < 0 || preWakeSeconds > MaxPreWakeSeconds {
		return fmt.Errorf("%w: preWakeSeconds must be between 0 and %d", ErrInvalidInput, MaxPreWakeSeconds)
	}
	return nil
}

const defaultScheduleTimezone = "UTC"

func computePreWakeAt(nextRunAt time.Time, preWakeSeconds int) time.Time {
	return nextRunAt.UTC().Add(-time.Duration(preWakeSeconds) * time.Second)
}

// CreateSchedule persists a new schedule and computes its initial next_run_at.
func (p *Postgres) CreateSchedule(ctx context.Context, s Schedule) (*Schedule, error) {
	s.Namespace = strings.TrimSpace(s.Namespace)
	s.Name = strings.TrimSpace(s.Name)
	s.CronExpr = strings.TrimSpace(s.CronExpr)
	s.Timezone = strings.TrimSpace(s.Timezone)
	if s.Timezone == "" {
		s.Timezone = defaultScheduleTimezone
	}
	s.AgentID = strings.TrimSpace(s.AgentID)
	s.WorkspaceName = strings.TrimSpace(s.WorkspaceName)
	s.Prompt = strings.TrimSpace(s.Prompt)
	if s.ConcurrencyPolicy == "" {
		s.ConcurrencyPolicy = ConcurrencyForbid
	}
	if s.ID == "" {
		s.ID = generateScheduleRandomID("sched")
	}
	if s.Namespace == "" || s.Name == "" || s.AgentID == "" || s.Prompt == "" {
		return nil, fmt.Errorf("namespace, name, agentId, and prompt are required")
	}
	if err := ValidateScheduleFields(s.CronExpr, s.Timezone, s.ConcurrencyPolicy, s.StartingDeadlineSeconds, s.PreWakeSeconds); err != nil {
		return nil, err
	}
	if s.NextRunAt.IsZero() {
		next, err := NextCronRun(s.CronExpr, s.Timezone, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		s.NextRunAt = next
	}

	preWakeAt := computePreWakeAt(s.NextRunAt, s.PreWakeSeconds)
	row := p.Pool.QueryRow(ctx, `
		INSERT INTO agent_schedules (
			id, namespace, user_id, name, cron_expr, timezone, agent_id, thread_id,
			workspace_name, prompt, concurrency_policy, starting_deadline_seconds,
			pre_wake_seconds, suspended, next_run_at, pre_wake_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, NOW(), NOW())
		RETURNING `+scheduleColumns,
		s.ID, s.Namespace, s.UserID, s.Name, s.CronExpr, s.Timezone, s.AgentID, s.ThreadID,
		s.WorkspaceName, s.Prompt, s.ConcurrencyPolicy, s.StartingDeadlineSeconds,
		s.PreWakeSeconds, s.Suspended, s.NextRunAt.UTC(), preWakeAt,
	)
	created, err := scanSchedule(row)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23505" {
				return nil, ErrConflict
			}
			if pgErr.Code == "23503" {
				return nil, fmt.Errorf("referenced agent, thread, or namespace not found: %w", ErrNotFound)
			}
		}
		return nil, fmt.Errorf("insert schedule: %w", err)
	}
	return &created, nil
}

// GetSchedule returns a schedule by ID within a namespace.
func (p *Postgres) GetSchedule(ctx context.Context, namespace, id string) (*Schedule, error) {
	s, err := scanSchedule(p.Pool.QueryRow(ctx,
		`SELECT `+scheduleColumns+` FROM agent_schedules WHERE namespace = $1 AND id = $2`,
		strings.TrimSpace(namespace), strings.TrimSpace(id),
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get schedule: %w", err)
	}
	return &s, nil
}

// ListSchedules returns all schedules in a namespace ordered by creation time descending.
func (p *Postgres) ListSchedules(ctx context.Context, namespace string) ([]Schedule, error) {
	rows, err := p.Pool.Query(ctx,
		`SELECT `+scheduleColumns+` FROM agent_schedules WHERE namespace = $1 ORDER BY created_at DESC, id DESC`,
		strings.TrimSpace(namespace),
	)
	if err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	defer rows.Close()

	var items []Schedule
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			return nil, fmt.Errorf("scan schedule: %w", err)
		}
		items = append(items, s)
	}
	return items, rows.Err()
}

// applySchedulePatch mutates cur in place and reports whether next_run_at must be recomputed.
func applySchedulePatch(cur *Schedule, patch SchedulePatch, now time.Time) (bool, error) {
	recomputeNext := false
	if patch.Name != nil {
		cur.Name = strings.TrimSpace(*patch.Name)
	}
	if patch.CronExpr != nil {
		if v := strings.TrimSpace(*patch.CronExpr); v != cur.CronExpr {
			cur.CronExpr = v
			recomputeNext = true
		}
	}
	if patch.Timezone != nil {
		v := strings.TrimSpace(*patch.Timezone)
		if v == "" {
			v = defaultScheduleTimezone
		}
		if v != cur.Timezone {
			cur.Timezone = v
			recomputeNext = true
		}
	}
	if patch.AgentID != nil {
		cur.AgentID = strings.TrimSpace(*patch.AgentID)
	}
	if patch.ThreadID != nil {
		if v := strings.TrimSpace(*patch.ThreadID); v == "" {
			cur.ThreadID = nil
		} else {
			cur.ThreadID = &v
		}
	}
	if patch.WorkspaceName != nil {
		cur.WorkspaceName = strings.TrimSpace(*patch.WorkspaceName)
	}
	if patch.Prompt != nil {
		cur.Prompt = strings.TrimSpace(*patch.Prompt)
	}
	if patch.ConcurrencyPolicy != nil {
		cur.ConcurrencyPolicy = strings.TrimSpace(*patch.ConcurrencyPolicy)
	}
	if patch.StartingDeadlineSeconds != nil {
		if *patch.StartingDeadlineSeconds == 0 {
			cur.StartingDeadlineSeconds = nil
		} else {
			v := *patch.StartingDeadlineSeconds
			cur.StartingDeadlineSeconds = &v
		}
	}
	if patch.PreWakeSeconds != nil {
		cur.PreWakeSeconds = *patch.PreWakeSeconds
	}
	if patch.Suspended != nil {
		wasSuspended := cur.Suspended
		cur.Suspended = *patch.Suspended
		if wasSuspended && !cur.Suspended && !cur.NextRunAt.After(now) {
			recomputeNext = true
		}
	}

	if cur.Name == "" || cur.AgentID == "" || cur.Prompt == "" {
		return false, fmt.Errorf("%w: name, agentId, and prompt cannot be empty", ErrInvalidInput)
	}
	if err := ValidateScheduleFields(
		cur.CronExpr, cur.Timezone, cur.ConcurrencyPolicy,
		cur.StartingDeadlineSeconds, cur.PreWakeSeconds,
	); err != nil {
		return false, err
	}
	return recomputeNext, nil
}

// UpdateSchedule applies partial updates to a schedule and recomputes next_run_at when cron/timezone/resume changes.
func (p *Postgres) UpdateSchedule(ctx context.Context, namespace, id string, patch SchedulePatch) (*Schedule, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cur, err := scanSchedule(tx.QueryRow(ctx,
		`SELECT `+scheduleColumns+` FROM agent_schedules WHERE namespace = $1 AND id = $2 FOR UPDATE`,
		strings.TrimSpace(namespace), strings.TrimSpace(id),
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock schedule: %w", err)
	}

	recomputeNext, err := applySchedulePatch(&cur, patch, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if recomputeNext {
		next, err := NextCronRun(cur.CronExpr, cur.Timezone, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		cur.NextRunAt = next
		cur.PreWokenForRunAt = nil
	}

	preWakeAt := computePreWakeAt(cur.NextRunAt, cur.PreWakeSeconds)
	updated, err := scanSchedule(tx.QueryRow(ctx, `
		UPDATE agent_schedules
		SET name = $3,
		    cron_expr = $4,
		    timezone = $5,
		    agent_id = $6,
		    thread_id = $7,
		    workspace_name = $8,
		    prompt = $9,
		    concurrency_policy = $10,
		    starting_deadline_seconds = $11,
		    pre_wake_seconds = $12,
		    suspended = $13,
		    next_run_at = $14,
		    pre_wake_at = $15,
		    pre_woken_for_run_at = $16,
		    updated_at = NOW()
		WHERE namespace = $1 AND id = $2
		RETURNING `+scheduleColumns,
		cur.Namespace, cur.ID, cur.Name, cur.CronExpr, cur.Timezone,
		cur.AgentID, cur.ThreadID, cur.WorkspaceName, cur.Prompt,
		cur.ConcurrencyPolicy, cur.StartingDeadlineSeconds, cur.PreWakeSeconds,
		cur.Suspended, cur.NextRunAt.UTC(), preWakeAt, cur.PreWokenForRunAt,
	))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "23505" {
				return nil, ErrConflict
			}
			if pgErr.Code == "23503" {
				return nil, fmt.Errorf("referenced agent or thread not found: %w", ErrNotFound)
			}
		}
		return nil, fmt.Errorf("update schedule: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit schedule update: %w", err)
	}
	return &updated, nil
}

// DeleteSchedule deletes a schedule by ID within a namespace.
func (p *Postgres) DeleteSchedule(ctx context.Context, namespace, id string) error {
	ns := strings.TrimSpace(namespace)
	schedID := strings.TrimSpace(id)
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin delete schedule: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`DELETE FROM agent_schedules WHERE namespace = $1 AND id = $2`,
		ns, schedID,
	)
	if err != nil {
		return fmt.Errorf("delete schedule: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(ctx, `
		UPDATE connector_tool_grants
		SET revoked_at = NOW(), revoked_by = 'schedule_deleted'
		WHERE namespace = $1 AND scope_type = 'schedule' AND scope_id = $2 AND revoked_at IS NULL
	`, ns, schedID); err != nil {
		return fmt.Errorf("revoke schedule grants: %w", err)
	}
	rows, err := tx.Query(ctx, `
		UPDATE connector_tool_approvals
		SET status = 'superseded', decision_reason = 'schedule_deleted', wait_active = false, resolved_at = NOW()
		WHERE namespace = $1 AND schedule_id = $2 AND status = 'pending'
		RETURNING id, execution_id, request_id
	`, ns, schedID)
	if err != nil {
		return fmt.Errorf("supersede schedule approvals: %w", err)
	}
	type supersededRef struct {
		id, execID, reqID string
	}
	var refs []supersededRef
	for rows.Next() {
		var r supersededRef
		if err := rows.Scan(&r.id, &r.execID, &r.reqID); err != nil {
			rows.Close()
			return fmt.Errorf("scan superseded schedule approval: %w", err)
		}
		refs = append(refs, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate superseded schedule approvals: %w", err)
	}
	for _, r := range refs {
		if _, err := tx.Exec(ctx, `
			UPDATE executions
			SET status = 'running', pending_input_request_id = '', last_heartbeat_at = NOW()
			WHERE id = $1 AND status = 'waiting_for_input' AND pending_input_request_id = $2
		`, r.execID, r.reqID); err != nil {
			return fmt.Errorf("clear execution waiting slot: %w", err)
		}
		var evID int64
		if err := tx.QueryRow(ctx, `
			INSERT INTO connector_approval_events (approval_id, namespace, status)
			VALUES ($1, $2, 'superseded')
			RETURNING id
		`, r.id, ns).Scan(&evID); err != nil {
			return fmt.Errorf("insert approval outbox event: %w", err)
		}
		if _, err := tx.Exec(ctx, `SELECT pg_notify('connector_approval_events', $1)`, fmt.Sprintf("%d", evID)); err != nil {
			return fmt.Errorf("notify approval superseded: %w", err)
		}
	}
	return tx.Commit(ctx)
}

// ClaimDuePreWakeSchedules atomically claims schedules whose pre_wake_at <= now and marks pre_woken_for_run_at = next_run_at.
func (p *Postgres) ClaimDuePreWakeSchedules(ctx context.Context, now time.Time, limit int) ([]PreWakeCandidate, error) {
	if limit <= 0 {
		limit = 50
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin pre-wake tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT s.id, s.namespace, s.thread_id, COALESCE(th.warm_sandbox_name, ''), s.next_run_at
		FROM agent_schedules s
		LEFT JOIN threads th ON th.id = s.thread_id
		WHERE NOT s.suspended
		  AND s.pre_wake_seconds > 0
		  AND s.pre_wake_at <= $1
		  AND s.next_run_at > $1
		  AND (s.pre_woken_for_run_at IS NULL OR s.pre_woken_for_run_at < s.next_run_at)
		ORDER BY s.pre_wake_at ASC
		LIMIT $2
		FOR UPDATE OF s SKIP LOCKED
	`, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("query due pre-wake schedules: %w", err)
	}

	var candidates []PreWakeCandidate
	for rows.Next() {
		var c PreWakeCandidate
		if err := rows.Scan(&c.ScheduleID, &c.Namespace, &c.ThreadID, &c.WarmSandboxName, &c.NextRunAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan pre-wake candidate: %w", err)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate pre-wake candidates: %w", err)
	}
	rows.Close()

	for _, c := range candidates {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_schedules
			SET pre_woken_for_run_at = next_run_at, updated_at = NOW()
			WHERE id = $1
		`, c.ScheduleID); err != nil {
			return nil, fmt.Errorf("mark pre_woken_for_run_at for %s: %w", c.ScheduleID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit pre-wake tx: %w", err)
	}
	return candidates, nil
}

// ClaimDueTriggerSchedules atomically claims due schedules, enforces startingDeadlineSeconds and concurrencyPolicy,
// enqueues tasks with deterministic idempotency keys, and advances next_run_at.
func (p *Postgres) ClaimDueTriggerSchedules(ctx context.Context, now time.Time, limit int) ([]ScheduleTriggerResult, error) {
	if limit <= 0 {
		limit = 50
	}
	nowUTC := now.UTC()

	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin trigger tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT `+scheduleColumns+`
		FROM agent_schedules
		WHERE NOT suspended AND next_run_at <= $1
		ORDER BY next_run_at ASC
		LIMIT $2
		FOR UPDATE SKIP LOCKED
	`, nowUTC, limit)
	if err != nil {
		return nil, fmt.Errorf("query due schedules: %w", err)
	}

	var due []Schedule
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan due schedule: %w", err)
		}
		due = append(due, s)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate due schedules: %w", err)
	}
	rows.Close()

	results := make([]ScheduleTriggerResult, 0, len(due))
	for _, s := range due {
		nextFutureRun, err := NextCronRun(s.CronExpr, s.Timezone, nowUTC)
		if err != nil {
			return nil, fmt.Errorf("compute next_run_at for schedule %s: %w", s.ID, err)
		}

		nextPreWakeAt := computePreWakeAt(nextFutureRun, s.PreWakeSeconds)

		// Check startingDeadlineSeconds.
		if s.StartingDeadlineSeconds != nil && nowUTC.Sub(s.NextRunAt) > time.Duration(*s.StartingDeadlineSeconds)*time.Second {
			if _, err := tx.Exec(ctx, `
				UPDATE agent_schedules
				SET next_run_at = $2, pre_wake_at = $3, updated_at = NOW()
				WHERE id = $1
			`, s.ID, nextFutureRun, nextPreWakeAt); err != nil {
				return nil, fmt.Errorf("advance missed schedule %s: %w", s.ID, err)
			}
			results = append(results, ScheduleTriggerResult{
				ScheduleID: s.ID,
				Namespace:  s.Namespace,
				Skipped:    true,
				SkipReason: "starting_deadline_exceeded",
			})
			continue
		}

		// Check active tasks/executions for this schedule.
		activeTaskIDs, err := listActiveScheduleTaskIDsTx(ctx, tx, s.ID)
		if err != nil {
			return nil, fmt.Errorf("list active tasks for schedule %s: %w", s.ID, err)
		}

		if len(activeTaskIDs) > 0 && s.ConcurrencyPolicy == ConcurrencyForbid {
			if _, err := tx.Exec(ctx, `
				UPDATE agent_schedules
				SET next_run_at = $2, pre_wake_at = $3, updated_at = NOW()
				WHERE id = $1
			`, s.ID, nextFutureRun, nextPreWakeAt); err != nil {
				return nil, fmt.Errorf("advance forbid schedule %s: %w", s.ID, err)
			}
			results = append(results, ScheduleTriggerResult{
				ScheduleID: s.ID,
				Namespace:  s.Namespace,
				Skipped:    true,
				SkipReason: "concurrency_forbid",
			})
			continue
		}

		userID, err := resolveScheduleUserIDTx(ctx, tx, s.Namespace, s.UserID)
		if err != nil {
			if _, updErr := tx.Exec(ctx, `
				UPDATE agent_schedules
				SET next_run_at = $2, pre_wake_at = $3, updated_at = NOW()
				WHERE id = $1
			`, s.ID, nextFutureRun, nextPreWakeAt); updErr != nil {
				return nil, fmt.Errorf("advance schedule %s after user resolution failure: %w", s.ID, updErr)
			}
			results = append(results, ScheduleTriggerResult{
				ScheduleID: s.ID,
				Namespace:  s.Namespace,
				Skipped:    true,
				SkipReason: "no_schedule_owner",
			})
			continue
		}

		var cancelledIDs []string
		if len(activeTaskIDs) > 0 && s.ConcurrencyPolicy == ConcurrencyReplace {
			if err := cancelActiveScheduleTasksTx(ctx, tx, activeTaskIDs); err != nil {
				return nil, fmt.Errorf("cancel active tasks for schedule %s: %w", s.ID, err)
			}
			cancelledIDs = activeTaskIDs
		}

		idemKey := ScheduleIdempotencyKey(s.ID, s.NextRunAt)
		taskID, execID, inserted, err := enqueueScheduledTaskTx(ctx, tx, s, userID, idemKey)
		if err != nil {
			return nil, fmt.Errorf("enqueue scheduled task for %s: %w", s.ID, err)
		}

		if inserted {
			if _, err := tx.Exec(ctx, `
				UPDATE agent_schedules
				SET next_run_at = $2, pre_wake_at = $3, last_run_at = $4, last_task_id = $5, updated_at = NOW()
				WHERE id = $1
			`, s.ID, nextFutureRun, nextPreWakeAt, nowUTC, taskID); err != nil {
				return nil, fmt.Errorf("update schedule %s after trigger: %w", s.ID, err)
			}
		} else {
			if _, err := tx.Exec(ctx, `
				UPDATE agent_schedules
				SET next_run_at = $2, pre_wake_at = $3, updated_at = NOW()
				WHERE id = $1
			`, s.ID, nextFutureRun, nextPreWakeAt); err != nil {
				return nil, fmt.Errorf("advance duplicate schedule %s: %w", s.ID, err)
			}
		}

		results = append(results, ScheduleTriggerResult{
			ScheduleID:       s.ID,
			Namespace:        s.Namespace,
			TaskID:           taskID,
			ExecutionID:      execID,
			CancelledTaskIDs: cancelledIDs,
			Skipped:          !inserted,
			SkipReason:       skipReasonIfDuplicate(inserted),
		})
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit trigger tx: %w", err)
	}
	return results, nil
}

// TriggerScheduleNow manually triggers a schedule immediately without advancing its regular cron next_run_at.
func (p *Postgres) TriggerScheduleNow(ctx context.Context, namespace, id, actorUserID string) (*ScheduleTriggerResult, error) {
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin manual trigger tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	s, err := scanSchedule(tx.QueryRow(ctx,
		`SELECT `+scheduleColumns+` FROM agent_schedules WHERE namespace = $1 AND id = $2 FOR UPDATE`,
		strings.TrimSpace(namespace), strings.TrimSpace(id),
	))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock schedule for manual trigger: %w", err)
	}

	activeTaskIDs, err := listActiveScheduleTaskIDsTx(ctx, tx, s.ID)
	if err != nil {
		return nil, fmt.Errorf("list active tasks for schedule %s: %w", s.ID, err)
	}
	if len(activeTaskIDs) > 0 && s.ConcurrencyPolicy == ConcurrencyForbid {
		return nil, ErrConflict
	}

	var cancelledIDs []string
	if len(activeTaskIDs) > 0 && s.ConcurrencyPolicy == ConcurrencyReplace {
		if err := cancelActiveScheduleTasksTx(ctx, tx, activeTaskIDs); err != nil {
			return nil, fmt.Errorf("cancel active tasks for schedule %s: %w", s.ID, err)
		}
		cancelledIDs = activeTaskIDs
	}

	owner := s.UserID
	if strings.TrimSpace(actorUserID) != "" {
		v := strings.TrimSpace(actorUserID)
		owner = &v
	}
	userID, err := resolveScheduleUserIDTx(ctx, tx, s.Namespace, owner)
	if err != nil {
		return nil, err
	}

	nowUTC := time.Now().UTC()
	idemKey := fmt.Sprintf("sched-manual:%s:%d", s.ID, nowUTC.UnixNano())
	taskID, execID, _, err := enqueueScheduledTaskTx(ctx, tx, s, userID, idemKey)
	if err != nil {
		return nil, fmt.Errorf("enqueue manual schedule task: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE agent_schedules
		SET last_run_at = $2, last_task_id = $3, updated_at = NOW()
		WHERE id = $1
	`, s.ID, nowUTC, taskID); err != nil {
		return nil, fmt.Errorf("update schedule last_run_at: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit manual trigger tx: %w", err)
	}

	return &ScheduleTriggerResult{
		ScheduleID:       s.ID,
		Namespace:        s.Namespace,
		TaskID:           taskID,
		ExecutionID:      execID,
		CancelledTaskIDs: cancelledIDs,
	}, nil
}

func skipReasonIfDuplicate(inserted bool) string {
	if !inserted {
		return "duplicate_idempotency_key"
	}
	return ""
}

func listActiveScheduleTaskIDsTx(ctx context.Context, tx pgx.Tx, scheduleID string) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT t.id
		FROM tasks t
		JOIN executions e ON e.task_id = t.id
		WHERE t.schedule_id = $1
		  AND e.status IN ('scheduled', 'running', 'verifying', 'waiting_for_input')
	`, scheduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func cancelActiveScheduleTasksTx(ctx context.Context, tx pgx.Tx, taskIDs []string) error {
	if len(taskIDs) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE tasks
		SET status = 'cancelled', completed_at = NOW(), updated_at = NOW()
		WHERE id = ANY($1) AND status IN ('pending', 'running')
	`, taskIDs); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE executions
		SET status = 'cancelled', pending_input_request_id = '', completed_at = NOW()
		WHERE task_id = ANY($1) AND status IN ('scheduled', 'running', 'verifying', 'waiting_for_input')
	`, taskIDs)
	return err
}

func resolveScheduleUserIDTx(ctx context.Context, tx pgx.Tx, namespace string, preferred *string) (string, error) {
	if preferred == nil || strings.TrimSpace(*preferred) == "" {
		return "", fmt.Errorf("schedule owner is missing for namespace %s", namespace)
	}
	userID := strings.TrimSpace(*preferred)
	var valid string
	err := tx.QueryRow(ctx, `
		SELECT u.id
		FROM users u
		WHERE u.id = $2
		  AND u.disabled = false
		  AND (
			u.role = 'admin'
			OR EXISTS (
				SELECT 1
				FROM tenant_memberships nm
				WHERE nm.namespace = $1 AND nm.user_id = u.id
			)
		  )
	`, namespace, userID).Scan(&valid)
	if err != nil {
		return "", fmt.Errorf("resolve schedule owner %s for namespace %s: %w", userID, namespace, err)
	}
	return valid, nil
}

func enqueueScheduledTaskTx(ctx context.Context, tx pgx.Tx, s Schedule, userID, idempotencyKey string) (string, string, bool, error) {
	taskID := generateScheduleRandomID("task")
	execID := "exec_" + taskID

	var insertedID string
	err := tx.QueryRow(ctx, `
		INSERT INTO tasks (
			id, user_id, namespace, thread_id, agent_id, workspace_name, prompt,
			idempotency_key, schedule_id, status, max_attempts, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 'pending', 1, NOW(), NOW())
		ON CONFLICT (user_id, idempotency_key) DO NOTHING
		RETURNING id
	`, taskID, userID, s.Namespace, s.ThreadID, s.AgentID, s.WorkspaceName, s.Prompt, idempotencyKey, s.ID).Scan(&insertedID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", false, nil
		}
		return "", "", false, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO executions (
			id, task_id, namespace, thread_id, workspace_name, attempt_number, status, created_at
		) VALUES ($1, $2, $3, $4, $5, 1, 'scheduled', NOW())
	`, execID, taskID, s.Namespace, s.ThreadID, s.WorkspaceName); err != nil {
		return "", "", false, err
	}

	if s.ThreadID != nil && *s.ThreadID != "" {
		if _, err := tx.Exec(ctx, `UPDATE threads SET last_task_at = NOW(), updated_at = NOW() WHERE id = $1`, *s.ThreadID); err != nil {
			return "", "", false, err
		}
	}
	return taskID, execID, true, nil
}
