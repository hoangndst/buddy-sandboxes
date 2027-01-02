package store

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

const migrationLockID int64 = 0x4255444459534258

// Postgres owns the shared identity and credential state used by API replicas.
type Postgres struct {
	Pool        *pgxpool.Pool
	databaseURL string
}

// ListenURL returns the DSN used for dedicated LISTEN/NOTIFY connections.
// It prefers BUDDY_DATABASE_LISTEN_URL so transaction poolers can be bypassed.
func (p *Postgres) ListenURL() string {
	if p == nil {
		return ""
	}
	return ResolveListenDatabaseURL(p.databaseURL)
}

// ResolveListenDatabaseURL returns BUDDY_DATABASE_LISTEN_URL when set, otherwise fallback
// or BUDDY_DATABASE_URL.
func ResolveListenDatabaseURL(fallback string) string {
	if v := strings.TrimSpace(os.Getenv("BUDDY_DATABASE_LISTEN_URL")); v != "" {
		return v
	}
	if v := strings.TrimSpace(fallback); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv("BUDDY_DATABASE_URL"))
}

// Connect opens a PostgreSQL connection pool and verifies the connection.
func Connect(ctx context.Context, connectionString string) (*Postgres, error) {
	if strings.TrimSpace(connectionString) == "" {
		return nil, fmt.Errorf("database connection string is required")
	}
	config, err := pgxpool.ParseConfig(connectionString)
	if err != nil {
		return nil, fmt.Errorf("parse database connection string: %w", err)
	}
	config.MaxConns = 12
	config.MinConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("open PostgreSQL pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	return &Postgres{Pool: pool, databaseURL: connectionString}, nil
}

// Close releases the connection pool.
func (p *Postgres) Close() {
	if p != nil && p.Pool != nil {
		p.Pool.Close()
	}
}

// Ready reports whether PostgreSQL is currently reachable.
func (p *Postgres) Ready(ctx context.Context) error {
	if p == nil || p.Pool == nil {
		return fmt.Errorf("PostgreSQL is not configured")
	}
	return p.Pool.Ping(ctx)
}

// RequireCurrentSchema rejects startup until the one-shot migration job has completed.
func (p *Postgres) RequireCurrentSchema(ctx context.Context) error {
	var applied bool
	err := p.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version='007_execution_diff')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='008_harnesses')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='009_named_provider_credentials')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='010_agents_and_tasks')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='011_auth_sessions')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='012_ws_tickets')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='013_harness_allowed_namespaces')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='014_session_sandbox_uid')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='015_agent_legacy_owner_backfill')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='019_task_budgets')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='020_execution_response')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='021_cli_credentials')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='022_cli_device_authorizations')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='023_personal_tenant_provisioning')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='024_tenant_policy_snapshot')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='025_tenant_binding')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='026_oauth_generalization')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='027_user_email')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='028_namespace_memberships')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='029_credential_ids')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='030_membership_runtime_grants')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='031_deletion_support')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='032_namespace_agents_and_task_model')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='033_namespace_only_credentials')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='034_remove_sandbox_scope_credentials')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='035_multi_namespace_and_settings')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='036_decouple_users_namespace_check')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='037_attribution_and_namespace_audit')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='038_agent_threads')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='039_thread_warm_sandboxes')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='046_execution_input_routing')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='047_list_filter_indexes')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='048_credential_last_used')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='049_agent_schedules')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='050_tenant_policy_overrides')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='051_connectors')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='052_connector_path_token')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='053_connector_mcp')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='054_connector_catalog_and_skills')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='055_platform_mcp')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='056_connector_git')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='057_connector_icon_key')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='058_connector_oauth2')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='059_connector_catalog_oauth2')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='060_connector_catalog_oauth_client')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='061_oauth_refresh_lease_and_binding')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='062_oauth_launch_ticket')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='063_catalog_metadata_and_skills')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='064_connector_catalog_and_capability_indexes')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='065_connector_discovered_tools')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='066_sweeper_indexes_and_retention')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='067_agent_memory_tiers_and_mcp')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='068_platform_instructions_identity_memory_kinds')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='069_execution_observability')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='070_connector_policy_ask')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='071_connector_approval_grants_and_async')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='072_connector_approval_events_outbox')
		AND EXISTS(SELECT 1 FROM schema_migrations WHERE version='073_connector_grant_agent_scope')`).Scan(&applied)
	if err != nil {
		return fmt.Errorf("check identity schema version: %w", err)
	}
	if !applied {
		return fmt.Errorf("identity schema is not current; run buddy-api migrate")
	}
	return nil
}

// Migrate applies embedded, versioned SQL migrations under a PostgreSQL advisory lock.
// It is intended for a one-shot migration job, not API startup.
func (p *Postgres) Migrate(ctx context.Context) error {
	conn, err := p.Pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", migrationLockID); err != nil {
		return fmt.Errorf("lock schema migrations: %w", err)
	}
	defer func() { _, _ = conn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", migrationLockID) }()
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY,
		applied_at timestamptz NOT NULL DEFAULT now()
	)`); err != nil {
		return fmt.Errorf("create schema migration table: %w", err)
	}
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("list schema migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		version := strings.TrimSuffix(entry.Name(), ".sql")
		var applied bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version=$1)", version).Scan(&applied); err != nil {
			return fmt.Errorf("check migration %s: %w", version, err)
		}
		if applied {
			continue
		}
		sql, err := migrationFiles.ReadFile("migrations/" + entry.Name())
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}
		tx, err := conn.BeginTx(ctx, pgx.TxOptions{})
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", version, err)
		}
		if _, err = tx.Exec(ctx, string(sql)); err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO schema_migrations(version) VALUES ($1)", version)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %s: %w", version, err)
		}
	}
	return nil
}
