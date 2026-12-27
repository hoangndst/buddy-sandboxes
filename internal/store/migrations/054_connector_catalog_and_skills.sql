-- Connector catalog templates, plugin archive pointers, and scoped agent skills.

-- 1. Platform-wide connector catalog templates (zero secrets).
CREATE TABLE IF NOT EXISTS connector_catalog (
    id text PRIMARY KEY,
    slug text NOT NULL UNIQUE,
    display_name text NOT NULL,
    description text NOT NULL DEFAULT '',
    icon_url text NOT NULL DEFAULT '',
    category text NOT NULL DEFAULT 'general',
    kind text NOT NULL DEFAULT 'http' CHECK (kind IN ('http', 'mcp')),
    default_upstream_url text NOT NULL DEFAULT '',
    default_auth_type text NOT NULL DEFAULT 'bearer'
        CHECK (default_auth_type IN ('none', 'bearer', 'header', 'query', 'basic', 'path_token')),
    default_header_name text NOT NULL DEFAULT '',
    default_query_param text NOT NULL DEFAULT '',
    suggested_rules jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(suggested_rules) = 'array'),
    suggested_allowed_tools jsonb NOT NULL DEFAULT '[]'::jsonb
        CHECK (jsonb_typeof(suggested_allowed_tools) = 'array'),
    plugin_source_repo text NOT NULL DEFAULT '',
    plugin_commit_sha text NOT NULL DEFAULT '',
    plugin_subpath text NOT NULL DEFAULT '',
    plugin_version text NOT NULL DEFAULT '',
    plugin_etag text NOT NULL DEFAULT '',
    plugin_archive_sha256 text NOT NULL DEFAULT '',
    plugin_imported_at timestamptz,
    enabled boolean NOT NULL DEFAULT true,
    built_in boolean NOT NULL DEFAULT false,
    created_by text REFERENCES users(id) ON DELETE SET NULL,
    updated_by text REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (
        plugin_commit_sha = ''
        OR plugin_commit_sha ~ '^[0-9a-f]{40}$'
    )
);

CREATE INDEX IF NOT EXISTS connector_catalog_category_idx
    ON connector_catalog (category, slug)
    WHERE enabled = true;

-- 2. Track optional template origin on namespace connector instances.
ALTER TABLE connectors
    ADD COLUMN IF NOT EXISTS catalog_slug text
        REFERENCES connector_catalog(slug) ON DELETE SET NULL;

-- 3. Extend skills for scoping and pointer-backed plugin bundles.
-- default_for_namespace defaults to false with no backfill (strict default-deny).
ALTER TABLE skills
    ADD COLUMN IF NOT EXISTS source_type text NOT NULL DEFAULT 'inline'
        CHECK (source_type IN ('inline', 'git_pointer')),
    ADD COLUMN IF NOT EXISTS connector_slug text,
    ADD COLUMN IF NOT EXISTS default_for_namespace boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS source_repo text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS pinned_commit_sha text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS subpath text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS archive_sha256 text NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'skills_namespace_id_unique' AND conrelid = 'skills'::regclass) THEN
        ALTER TABLE skills
            ADD CONSTRAINT skills_namespace_id_unique UNIQUE (namespace, id);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'skills_git_pointer_check' AND conrelid = 'skills'::regclass) THEN
        ALTER TABLE skills
            ADD CONSTRAINT skills_git_pointer_check CHECK (
                (source_type = 'inline' AND source_repo = '' AND pinned_commit_sha = '')
                OR (
                    source_type = 'git_pointer'
                    AND source_repo <> ''
                    AND pinned_commit_sha ~ '^[0-9a-f]{40}$'
                )
            );
    END IF;
END
$$;

CREATE INDEX IF NOT EXISTS skills_connector_slug_idx
    ON skills (namespace, connector_slug)
    WHERE enabled = true AND connector_slug IS NOT NULL;

CREATE INDEX IF NOT EXISTS skills_default_ns_idx
    ON skills (namespace)
    WHERE enabled = true AND default_for_namespace = true;

-- 4. Explicit agent-to-skill bindings.
CREATE TABLE IF NOT EXISTS agent_skills (
    namespace text NOT NULL REFERENCES namespace_registry(name) ON DELETE CASCADE,
    agent_id text NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    skill_id text NOT NULL,
    created_by text REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (agent_id, skill_id),
    FOREIGN KEY (namespace, skill_id)
        REFERENCES skills(namespace, id)
        ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS agent_skills_ns_agent_idx
    ON agent_skills (namespace, agent_id);

-- 5. Least-privilege runtime grants.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'buddy_runtime') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE
            connector_catalog,
            agent_skills
        TO buddy_runtime;
    END IF;
END
$$;
