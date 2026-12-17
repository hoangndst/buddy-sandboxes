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
