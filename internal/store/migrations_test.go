package store

import (
	"regexp"
	"strings"
	"testing"
)

func TestIdentityMigrationReservesNamespacesAcrossRoles(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/001_identity_credentials.sql")
	if err != nil {
		t.Fatal(err)
	}
	statement := regexp.MustCompile(`(?i)create\s+unique\s+index\s+if\s+not\s+exists\s+users_namespace_unique\s+on\s+users\s*\(\s*namespace\s*\)\s+where\s+namespace\s+is\s+not\s+null`).FindString(string(sql))
	if statement == "" {
		t.Fatalf("identity migration must reserve every non-null namespace assignment; migration SQL:\n%s", strings.TrimSpace(string(sql)))
	}
}

func TestCustomProviderEndpointsMigrationAddsColumns(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/002_custom_provider_endpoints.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	if !strings.Contains(content, "base_url") || !strings.Contains(content, "default_model") || !strings.Contains(content, "auth_type") {
		t.Fatalf("custom provider endpoints migration missing expected columns: %s", content)
	}
}

func TestCLICredentialsMigrationAddsDistinctCredentialKind(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/021_cli_credentials.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{"'api','session','cli'", "client_label", "auth_tokens_cli_active_idx"} {
		if !strings.Contains(content, required) {
			t.Errorf("CLI credentials migration missing %q", required)
		}
	}
}

func TestCLIDeviceAuthorizationMigrationStoresHashedOneTimeCodes(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/022_cli_device_authorizations.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{"cli_device_authorizations", "device_secret_hash", "user_code_hash", "consumed_at", "'pending','approved','denied','consumed'", "cli_device_rate_limits"} {
		if !strings.Contains(content, required) {
			t.Errorf("CLI device authorization migration missing %q", required)
		}
	}
}

func TestPersonalTenantProvisioningMigrationDefinesAdmissionAndOwnershipState(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/023_personal_tenant_provisioning.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{
		"personal_tenant_capacity",
		"tenant_limit integer NOT NULL DEFAULT 0",
		"concurrent_limit integer NOT NULL DEFAULT 0",
		"personal_tenant_operations",
		"lease_generation bigint NOT NULL DEFAULT 0",
		"external_identities",
		"PRIMARY KEY (issuer, subject)",
		"provisioning_idempotency",
		"github_oauth_transactions",
		"pkce_verifier_ciphertext",
		"browser_handoffs",
		"login_attempts",
	} {
		if !strings.Contains(content, required) {
			t.Errorf("personal tenant migration missing %q", required)
		}
	}
}

func TestTenantPolicySnapshotMigrationPersistsOperationPolicy(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/024_tenant_policy_snapshot.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	if !strings.Contains(content, "personal_tenant_operations") || !strings.Contains(content, "policy_template jsonb NOT NULL") {
		t.Fatalf("tenant policy migration must snapshot the policy with every operation: %s", content)
	}
}

func TestServiceCredentialsMigrationPreservesProviderRecords(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/003_service_credentials.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{"service_credentials", "git_sandbox_bindings", "git_clone_claims", "host = 'github.com'", "scope IN ('user', 'sandbox')", "outcome IN ('claimed', 'failed', 'succeeded')", "FROM provider_credentials", "ON CONFLICT (id) DO NOTHING"} {
		if !strings.Contains(content, required) {
			t.Errorf("Git credentials migration missing %q", required)
		}
	}
	if strings.Contains(content, "git_credentials (") {
		t.Fatal("GitHub credential values must use shared service credential storage")
	}
}

func TestSessionsMigrationDefinesSessionTableAndIndexes(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/004_sessions.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{
		"sandbox_sessions",
		"user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE",
		"state text NOT NULL CHECK (state IN ('pending', 'running', 'completed', 'failed', 'terminated'))",
		"sandbox_sessions_sandbox_idx",
		"sandbox_sessions_user_idx",
		"sandbox_sessions_active_idx",
	} {
		if !strings.Contains(content, required) {
			t.Errorf("Sessions migration missing %q", required)
		}
	}
}

func TestTasksExecutionsMigrationDefinesTablesAndMutexIndexes(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/005_tasks_executions.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{
		"agent_profiles",
		"tasks",
		"executions",
		"user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE",
		"task_id text NOT NULL REFERENCES tasks(id) ON DELETE CASCADE",
		"status text NOT NULL CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'cancelled'))",
		"status text NOT NULL CHECK (status IN ('scheduled', 'running', 'verifying', 'succeeded', 'failed', 'cancelled'))",
		"executions_active_workspace_idx",
		"executions_claim_idx",
		"executions_heartbeat_idx",
		"tasks_user_idx",
		"tasks_workspace_status_idx",
	} {
		if !strings.Contains(content, required) {
			t.Errorf("Tasks/Executions migration missing %q", required)
		}
	}
}

func TestProviderOptionsSyncMigrationPreservesMergedOptions(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/006_provider_options_sync.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{
		"CREATE OR REPLACE FUNCTION sync_legacy_provider_credential()",
		"options=service_credentials.options || EXCLUDED.options",
	} {
		if !strings.Contains(content, required) {
			t.Errorf("Provider options sync migration missing %q", required)
		}
	}
}

func TestSessionSandboxUIDMigrationAddsColumnAndIndex(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/014_session_sandbox_uid.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{
		"sandbox_sessions",
		"sandbox_uid text NOT NULL DEFAULT ''",
		"sandbox_sessions_uid_idx",
		"(namespace, sandbox_name, sandbox_uid, state)",
	} {
		if !strings.Contains(content, required) {
			t.Errorf("Session sandbox UID migration missing %q", required)
		}
	}
}

func TestAgentsAndTasksMigration(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/010_agents_and_tasks.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{
		"ALTER TABLE agent_profiles RENAME TO agents",
		"ALTER TABLE agents DROP COLUMN harness_type",
		"ALTER COLUMN harness_id SET NOT NULL",
		"owner_kind text NOT NULL DEFAULT 'user'",
		"owner_namespace text NOT NULL DEFAULT ''",
		"enabled boolean NOT NULL DEFAULT true",
		"ALTER TABLE tasks RENAME COLUMN agent_profile_id TO agent_id",
		"resolved_agent_id text",
		"resolved_harness_id text",
		"resolved_image text",
		"resolved_model text",
		"resolved_credential_key text",
		"resolved_workspace text",
		"resolved_base_ref text",
	} {
		if !strings.Contains(content, required) {
			t.Errorf("Agents and tasks migration missing %q", required)
		}
	}
}

func TestAgentLegacyOwnerBackfillMigration(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/015_agent_legacy_owner_backfill.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	for _, required := range []string{
		"UPDATE agents",
		"SET owner_kind = 'platform'",
		"WHERE owner_kind = 'user'",
		"owner_namespace = ''",
	} {
		if !strings.Contains(content, required) {
			t.Errorf("Legacy owner backfill migration missing %q", required)
		}
	}
}

func TestCredentialIDsMigrationBackfillsCapabilitiesBeforeRename(t *testing.T) {
	sql, err := migrationFiles.ReadFile("migrations/029_credential_ids.sql")
	if err != nil {
		t.Fatal(err)
	}
	content := string(sql)
	backfillIdx := strings.Index(content, "UPDATE broker_capabilities bc")
	renameIdx := strings.Index(content, "UPDATE service_credentials")
	if backfillIdx < 0 || renameIdx < 0 || backfillIdx > renameIdx {
		t.Fatalf("029_credential_ids.sql must backfill broker_capabilities.credential_id before renaming service_credentials.target_key (backfillIdx=%d, renameIdx=%d)", backfillIdx, renameIdx)
	}
}
