package store

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPlatformMCPMigrationSchemaAndGrants(t *testing.T) {
	raw, err := migrationFiles.ReadFile("migrations/055_platform_mcp.sql")
	if err != nil {
		t.Fatalf("read 055_platform_mcp.sql: %v", err)
	}
	sql := string(raw)

	for _, required := range []string{
		"platform_mcp_capabilities",
		"token_hash bytea NOT NULL UNIQUE",
		"parent_schedule_id text NOT NULL DEFAULT ''",
		"mutation_count integer NOT NULL DEFAULT 0",
		"max_mutations integer NOT NULL DEFAULT 0",
		"platform_mcp_audit_events",
		"public.buddy_reject_platform_mcp_audit_update()",
		"BEFORE UPDATE ON platform_mcp_audit_events",
		"GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE platform_mcp_capabilities TO buddy_runtime;",
		"GRANT SELECT, INSERT ON TABLE platform_mcp_audit_events TO buddy_runtime;",
		"GRANT USAGE, SELECT ON SEQUENCE platform_mcp_audit_events_id_seq TO buddy_runtime;",
	} {
		if !strings.Contains(sql, required) {
			t.Errorf("055_platform_mcp.sql missing %q", required)
		}
	}

	if strings.Contains(sql, "UPDATE, DELETE ON TABLE platform_mcp_audit_events") ||
		strings.Contains(sql, "DELETE ON TABLE platform_mcp_audit_events") {
		t.Fatal("platform_mcp_audit_events must remain append-only for buddy_runtime")
	}
}

func TestGenerateAndHashPlatformMCPToken(t *testing.T) {
	raw1, hash1, err := GeneratePlatformMCPToken()
	if err != nil {
		t.Fatalf("GeneratePlatformMCPToken: %v", err)
	}
	raw2, hash2, err := GeneratePlatformMCPToken()
	if err != nil {
		t.Fatalf("GeneratePlatformMCPToken second: %v", err)
	}
	if !strings.HasPrefix(raw1, PlatformMCPTokenPrefix) {
		t.Fatalf("expected prefix %q, got %q", PlatformMCPTokenPrefix, raw1)
	}
	if raw1 == raw2 {
		t.Fatal("generated tokens must be unique")
	}
	if !bytes.Equal(hash1, HashPlatformMCPToken(raw1)) {
		t.Fatal("hash mismatch")
	}
	if bytes.Equal(hash1, hash2) {
		t.Fatal("hashes must differ")
	}
}

func TestPlatformMCPCapabilityHasScope(t *testing.T) {
	capRow := &PlatformMCPCapability{
		Scopes: []string{PlatformMCPScopeConnectorsRead, PlatformMCPScopeSchedulesRead},
	}
	if !capRow.HasScope(PlatformMCPScopeConnectorsRead) {
		t.Error("expected connectors:read")
	}
	if !capRow.HasScope(PlatformMCPScopeSchedulesRead) {
		t.Error("expected schedules:read")
	}
	if capRow.HasScope(PlatformMCPScopeSchedulesWrite) {
		t.Error("schedules:write must not be granted in v1")
	}
	var nilCap *PlatformMCPCapability
	if nilCap.HasScope(PlatformMCPScopeConnectorsRead) {
		t.Error("nil capability must return false")
	}
}

func TestPlatformMCPCapabilityColumnsMatchAliased(t *testing.T) {
	plain := strings.Split(platformMCPCapabilityColumns, ", ")
	aliased := strings.Split(platformMCPCapabilityColumnsAliased, ", ")
	if len(plain) != len(aliased) {
		t.Fatalf("column count mismatch: plain=%d aliased=%d", len(plain), len(aliased))
	}
	for i := range plain {
		if aliased[i] != "c."+plain[i] {
			t.Fatalf("column %d mismatch: got %q, want %q", i, aliased[i], "c."+plain[i])
		}
	}
}

func TestPlatformMCPCapabilityIssueActivateVerifyPostgres(t *testing.T) {
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN not set")
	}

	ctx := context.Background()
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer db.Close()

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	userID := "usr-pmcp-verify-test"
	ns := "pmcp-verify-ns"
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO namespace_registry (name)
		VALUES ($1)
		ON CONFLICT (name) DO NOTHING`, ns); err != nil {
		t.Fatalf("seed namespace: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO users (id, display_name, email, role, disabled)
		VALUES ($1, $1, $1 || '@example.com', 'admin', false)
		ON CONFLICT (id) DO NOTHING`, userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}

	rawToken, issued, err := db.IssuePlatformMCPCapability(ctx, IssuePlatformMCPCapabilityInput{
		Namespace:          ns,
		UserID:             userID,
		ExecutionID:        "exec-pmcp-verify-test",
		TaskID:             "task-pmcp-verify-test",
		AgentID:            "agent-pmcp-verify-test",
		WorkspaceName:      "ws-verify",
		SandboxName:        "sbx-pmcp-verify-test",
		CreationID:         "cid-pmcp-verify-test",
		Scopes:             []string{PlatformMCPScopeMemoriesRead, PlatformMCPScopeMemoriesWrite},
		MaxMemoryMutations: 25,
		ExpiresAt:          time.Now().Add(10 * time.Minute),
	})
	if err != nil {
		t.Fatalf("IssuePlatformMCPCapability: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM platform_mcp_capabilities WHERE id = $1`, issued.ID)
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, userID)
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	if err := db.ActivatePlatformMCPCapability(ctx, issued.TokenHash, "uid-pmcp-verify-test"); err != nil {
		t.Fatalf("ActivatePlatformMCPCapability: %v", err)
	}

	verified, err := db.VerifyPlatformMCPCapability(ctx, rawToken)
	if err != nil {
		t.Fatalf("VerifyPlatformMCPCapability: %v", err)
	}
	if verified.WorkspaceName != "ws-verify" || verified.MaxMemoryMutations != 25 || verified.MemoryMutationCount != 0 {
		t.Fatalf("unexpected memory fields on verified cap: %+v", verified)
	}
}
