CREATE TABLE IF NOT EXISTS execution_events (
    execution_id text NOT NULL REFERENCES executions(id) ON DELETE CASCADE,
    seq integer NOT NULL,
    type text NOT NULL,
    data jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (execution_id, seq)
);
