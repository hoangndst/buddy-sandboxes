ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS input_owner_id text NOT NULL DEFAULT '';

ALTER TABLE executions
    ADD COLUMN IF NOT EXISTS input_delivered_seq integer NOT NULL DEFAULT 0;
