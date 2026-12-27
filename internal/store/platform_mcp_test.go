package store

import (
	"bytes"
	"strings"
	"testing"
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
