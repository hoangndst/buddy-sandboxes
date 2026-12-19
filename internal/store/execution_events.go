package store

import (
	"context"
	"encoding/json"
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
	_, err := p.Pool.CopyFrom(ctx, pgx.Identifier{"execution_events"}, []string{"execution_id", "seq", "type", "data", "created_at"}, pgx.CopyFromSlice(len(events), func(i int) ([]any, error) {
		e := events[i]
		return []any{id, e.Seq, e.Type, e.Data, e.TS}, nil
	}))
	return err
}

func (p *Postgres) ExecutionEvents(ctx context.Context, id string, after int) ([]ExecutionEvent, error) {
	rows, err := p.Pool.Query(ctx, `SELECT seq,type,data,created_at FROM execution_events WHERE execution_id=$1 AND seq>$2 ORDER BY seq LIMIT 64`, id, after)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ExecutionEvent])
}

// AppendExecutionEvent inserts a single event with the next monotonic sequence number.
func (p *Postgres) AppendExecutionEvent(ctx context.Context, id string, event ExecutionEvent) (ExecutionEvent, error) {
	ts := event.TS
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	err := p.Pool.QueryRow(ctx, `
		INSERT INTO execution_events (execution_id, seq, type, data, created_at)
		VALUES ($1, (SELECT COALESCE(MAX(seq), 0) + 1 FROM execution_events WHERE execution_id = $1), $2, $3, $4)
		RETURNING seq, type, data, created_at
	`, id, event.Type, event.Data, ts).Scan(&event.Seq, &event.Type, &event.Data, &event.TS)
	return event, err
}

// ErrInputNotWaiting reports that an execution is not waiting for input or request_id does not match.
var ErrInputNotWaiting = pgx.ErrNoRows

// SetExecutionWaitingForInput marks an active execution as waiting_for_input for requestID.
func (p *Postgres) SetExecutionWaitingForInput(ctx context.Context, id, requestID string) error {
	tag, err := p.Pool.Exec(ctx, `
		UPDATE executions
		SET status = 'waiting_for_input',
		    pending_input_request_id = $2,
		    last_heartbeat_at = NOW()
		WHERE id = $1 AND status IN ('running', 'verifying', 'waiting_for_input')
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
