CREATE TABLE IF NOT EXISTS execution_events (
    execution_id text NOT NULL REFERENCES executions(id) ON DELETE CASCADE,
    seq integer NOT NULL,
    type text NOT NULL,
    data jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (execution_id, seq)
);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT ON TABLE execution_events TO buddy_runtime;
    END IF;
END
$$;
