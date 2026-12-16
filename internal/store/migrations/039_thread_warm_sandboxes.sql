ALTER TABLE threads ADD COLUMN IF NOT EXISTS warm_sandbox_name text NOT NULL DEFAULT '';
ALTER TABLE threads ADD COLUMN IF NOT EXISTS warm_state text NOT NULL DEFAULT 'none'
    CHECK (warm_state IN ('none', 'waking', 'running_turn', 'idle_warm', 'suspending', 'sleeping'));
ALTER TABLE threads ADD COLUMN IF NOT EXISTS idle_expires_at timestamptz;

CREATE INDEX IF NOT EXISTS threads_idle_warm_idx
    ON threads(idle_expires_at)
    WHERE warm_state = 'idle_warm';

CREATE INDEX IF NOT EXISTS threads_warm_workspace_idx
    ON threads(namespace, workspace_name)
    WHERE workspace_name <> '' AND warm_state IN ('waking', 'running_turn', 'idle_warm', 'suspending');
