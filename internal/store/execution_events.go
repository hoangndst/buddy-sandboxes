package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type ExecutionEvent struct {
	Seq  int             `json:"seq"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
	TS   time.Time       `json:"ts"`
}

type EventTotals struct{ Last, Count, Bytes, Logs int }

func (p *Postgres) ExecutionEventTotals(ctx context.Context, id string) (EventTotals, error) {
	var t EventTotals
	err := p.Pool.QueryRow(ctx, `SELECT coalesce(max(seq),0),count(*) filter(where type <> 'log'),
 coalesce(sum(octet_length(data::text)) filter(where type <> 'log'),0),
 coalesce(sum(octet_length(data::text)) filter(where type = 'log'),0)
 FROM execution_events WHERE execution_id=$1`, id).Scan(&t.Last, &t.Count, &t.Bytes, &t.Logs)
	return t, err
}

func (p *Postgres) AppendExecutionEvents(ctx context.Context, id string, events []ExecutionEvent) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var exists int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM executions WHERE id = $1 FOR UPDATE`, id).Scan(&exists); err != nil {
		return err
	}
	var baseSeq int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(seq), 0) FROM execution_events WHERE execution_id = $1`, id).Scan(&baseSeq); err != nil {
		return err
	}
	_, err = tx.CopyFrom(
		ctx,
		pgx.Identifier{"execution_events"},
		[]string{"execution_id", "seq", "type", "data", "created_at"},
		pgx.CopyFromSlice(len(events), func(i int) ([]any, error) {
			e := events[i]
			return []any{id, baseSeq + 1 + i, e.Type, e.Data, e.TS}, nil
		}),
	)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *Postgres) ExecutionEvents(ctx context.Context, id string, after int) ([]ExecutionEvent, error) {
	rows, err := p.Pool.Query(ctx, `SELECT seq,type,data,created_at FROM execution_events WHERE execution_id=$1 AND seq>$2 ORDER BY seq LIMIT 64`, id, after)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ExecutionEvent])
}

// AppendExecutionEvent inserts a single event with the next monotonic sequence number,
// locking the parent execution row to prevent seq collisions with concurrent batch appends.
func (p *Postgres) AppendExecutionEvent(ctx context.Context, id string, event ExecutionEvent) (ExecutionEvent, error) {
	ts := event.TS
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return ExecutionEvent{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var exists int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM executions WHERE id = $1 FOR UPDATE`, id).Scan(&exists); err != nil {
		return ExecutionEvent{}, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO execution_events (execution_id, seq, type, data, created_at)
		VALUES ($1, (SELECT COALESCE(MAX(seq), 0) + 1 FROM execution_events WHERE execution_id = $1), $2, $3, $4)
		RETURNING seq, type, data, created_at
	`, id, event.Type, event.Data, ts).Scan(&event.Seq, &event.Type, &event.Data, &event.TS)
	if err != nil {
		return ExecutionEvent{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return ExecutionEvent{}, err
	}
	return event, nil
}

// InputNotifyChannel is the PostgreSQL LISTEN/NOTIFY channel for execution input routing.
const InputNotifyChannel = "buddy_exec_input"

// InputNotification is the pointer-only payload sent over PostgreSQL NOTIFY.
// Raw input payloads are persisted in execution_events and never sent over NOTIFY.
type InputNotification struct {
	ExecID   string `json:"exec_id"`
	ReqID    string `json:"req_id"`
	EventSeq int    `json:"event_seq"`
	NS       string `json:"ns,omitempty"`
}

// ConsumeInputResult captures the persisted event and routing metadata returned by
// ConsumeAndNotifyExecutionInput.
type ConsumeInputResult struct {
	Event        ExecutionEvent
	InputOwnerID string
	Namespace    string
}

// ErrInputNotWaiting reports that an execution is not waiting for input or request_id does not match.
var ErrInputNotWaiting = pgx.ErrNoRows

// SetExecutionWaitingForInput marks an active execution as waiting_for_input for requestID.
// It refuses to overwrite a different pending input or connector approval request slot.
func (p *Postgres) SetExecutionWaitingForInput(ctx context.Context, id, requestID string) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET status = 'waiting_for_input',
		    pending_input_request_id = $2,
		    last_heartbeat_at = NOW()
		WHERE id = $1
		  AND status IN ('running', 'verifying', 'waiting_for_input')
		  AND (pending_input_request_id = '' OR pending_input_request_id = $2)
	`, id, requestID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ConsumeExecutionInput atomically verifies requestID matches the pending prompt and resumes running status.
func (p *Postgres) ConsumeExecutionInput(ctx context.Context, id, requestID string) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET status = 'running',
		    pending_input_request_id = '',
		    last_heartbeat_at = NOW()
		WHERE id = $1
		  AND status = 'waiting_for_input'
		  AND pending_input_request_id = $2
	`, id, requestID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrInputNotWaiting
	}
	return nil
}

// DefaultInputOwnerStaleAfter is the age beyond which an input_owner_id's heartbeat
// is considered dead during ConsumeAndNotifyExecutionInput (15x the 2s heartbeat).
const DefaultInputOwnerStaleAfter = 30 * time.Second

// ConsumeAndNotifyExecutionInput atomically verifies requestID matches the pending prompt,
// transitions the execution back to running, clears input_owner_id if the pre-update heartbeat
// is stale, inserts the input_response event with the next monotonic seq, and emits a
// pointer-only pg_notify on InputNotifyChannel in one transaction.
func (p *Postgres) ConsumeAndNotifyExecutionInput(ctx context.Context, id, requestID string, event ExecutionEvent) (ConsumeInputResult, error) {
	ts := event.TS
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	tx, err := p.Pool.Begin(ctx)
	if err != nil {
		return ConsumeInputResult{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var ownerID, ns string
	err = tx.QueryRow(ctx, `
		WITH prev AS (
			SELECT id, input_owner_id, namespace, last_heartbeat_at
			FROM executions
			WHERE id = $1
			  AND status = 'waiting_for_input'
			  AND pending_input_request_id = $2
			FOR UPDATE
		),
		updated AS (
			UPDATE executions e
			SET status = 'running',
			    pending_input_request_id = '',
			    last_heartbeat_at = NOW(),
			    input_owner_id = CASE
			        WHEN prev.input_owner_id <> ''
			         AND (prev.last_heartbeat_at IS NULL OR prev.last_heartbeat_at < NOW() - ($3::bigint * INTERVAL '1 millisecond'))
			        THEN ''
			        ELSE prev.input_owner_id
			    END
			FROM prev
			WHERE e.id = prev.id
			RETURNING e.input_owner_id, e.namespace
		)
		SELECT input_owner_id, namespace FROM updated
	`, id, requestID, DefaultInputOwnerStaleAfter.Milliseconds()).Scan(&ownerID, &ns)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ConsumeInputResult{}, ErrInputNotWaiting
		}
		return ConsumeInputResult{}, err
	}

	var inserted ExecutionEvent
	err = tx.QueryRow(ctx, `
		INSERT INTO execution_events (execution_id, seq, type, data, created_at)
		VALUES ($1, (SELECT COALESCE(MAX(seq), 0) + 1 FROM execution_events WHERE execution_id = $1), $2, $3, $4)
		RETURNING seq, type, data, created_at
	`, id, event.Type, event.Data, ts).Scan(&inserted.Seq, &inserted.Type, &inserted.Data, &inserted.TS)
	if err != nil {
		return ConsumeInputResult{}, err
	}

	payload, err := json.Marshal(InputNotification{
		ExecID:   id,
		ReqID:    requestID,
		EventSeq: inserted.Seq,
		NS:       ns,
	})
	if err != nil {
		return ConsumeInputResult{}, fmt.Errorf("encode input notification: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, InputNotifyChannel, string(payload)); err != nil {
		return ConsumeInputResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return ConsumeInputResult{}, err
	}
	return ConsumeInputResult{
		Event:        inserted,
		InputOwnerID: ownerID,
		Namespace:    ns,
	}, nil
}

// SetExecutionInputOwner records the replica instance holding the active stdin stream for id.
func (p *Postgres) SetExecutionInputOwner(ctx context.Context, id, ownerID string) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET input_owner_id = $2,
		    last_heartbeat_at = NOW()
		WHERE id = $1
		  AND status IN ('scheduled', 'running', 'verifying', 'waiting_for_input')
	`, id, ownerID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearExecutionInputOwner clears input_owner_id only if it still matches ownerID.
func (p *Postgres) ClearExecutionInputOwner(ctx context.Context, id, ownerID string) error {
	_, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET input_owner_id = ''
		WHERE id = $1 AND input_owner_id = $2
	`, id, ownerID)
	return err
}

// MarkExecutionInputDelivered advances input_delivered_seq monotonically after a frame is written.
func (p *Postgres) MarkExecutionInputDelivered(ctx context.Context, id string, seq int) error {
	_, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET input_delivered_seq = GREATEST(input_delivered_seq, $2)
		WHERE id = $1
	`, id, seq)
	return err
}

// GetExecutionInputStatus returns the current input owner and highest delivered event sequence.
func (p *Postgres) GetExecutionInputStatus(ctx context.Context, id string) (ownerID string, deliveredSeq int, err error) {
	err = p.Pool.QueryRow(ctx, `
		SELECT input_owner_id, input_delivered_seq
		FROM executions
		WHERE id = $1
	`, id).Scan(&ownerID, &deliveredSeq)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	return ownerID, deliveredSeq, err
}

// GetExecutionEventBySeq loads a single persisted execution event by execution ID and sequence number.
func (p *Postgres) GetExecutionEventBySeq(ctx context.Context, id string, seq int) (ExecutionEvent, error) {
	var ev ExecutionEvent
	err := p.Pool.QueryRow(ctx, `
		SELECT seq, type, data, created_at
		FROM execution_events
		WHERE execution_id = $1 AND seq = $2
	`, id, seq).Scan(&ev.Seq, &ev.Type, &ev.Data, &ev.TS)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExecutionEvent{}, ErrNotFound
	}
	return ev, err
}

// FindInputResponseEvent returns the latest input_response event matching requestID for id.
func (p *Postgres) FindInputResponseEvent(ctx context.Context, id, requestID string) (ExecutionEvent, error) {
	var ev ExecutionEvent
	err := p.Pool.QueryRow(ctx, `
		SELECT seq, type, data, created_at
		FROM execution_events
		WHERE execution_id = $1
		  AND type = 'input_response'
		  AND data->>'request_id' = $2
		ORDER BY seq DESC
		LIMIT 1
	`, id, requestID).Scan(&ev.Seq, &ev.Type, &ev.Data, &ev.TS)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExecutionEvent{}, ErrNotFound
	}
	return ev, err
}

// PruneExecutionEvents deletes up to batchLimit execution_events rows older than retention
// belonging to terminal executions. Active executions are never pruned.
func (p *Postgres) PruneExecutionEvents(ctx context.Context, retention time.Duration, batchLimit int) (int64, error) {
	if retention <= 0 {
		return 0, fmt.Errorf("execution event retention must be positive")
	}
	if batchLimit <= 0 {
		batchLimit = 10000
	}
	cutoff := time.Now().UTC().Add(-retention)
	tag, err := p.Pool.Exec(ctx, `
		DELETE FROM execution_events ee
		WHERE (ee.execution_id, ee.seq) IN (
			SELECT sub.execution_id, sub.seq
			FROM execution_events sub
			JOIN executions e ON e.id = sub.execution_id
			WHERE sub.created_at < $1
			  AND e.status NOT IN ('queued', 'running', 'waiting_for_input')
			ORDER BY sub.created_at ASC
			LIMIT $2
		)
	`, cutoff, batchLimit)
	if err != nil {
		return 0, fmt.Errorf("prune execution events: %w", err)
	}
	return tag.RowsAffected(), nil
}
