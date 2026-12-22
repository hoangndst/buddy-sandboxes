CREATE INDEX IF NOT EXISTS tasks_ns_created_id_idx ON tasks(namespace, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS tasks_ns_status_created_id_idx ON tasks(namespace, status, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS agents_owner_ns_created_id_idx ON agents(owner_namespace, owner_kind, created_at DESC, id DESC);
