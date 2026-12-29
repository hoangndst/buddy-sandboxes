package drivers

import (
	"os"
	"path/filepath"
	"testing"
)

const testPlatformMCPName = "buddy-platform"

func TestBoundMCPServersFromEnvAndFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "connectors.json")
	data := `[
		{"slug": "cloudflare", "kind": "mcp"},
		{"slug": "github", "kind": "http"},
		{"slug": "my-repo", "kind": "git"},
		{"slug": "buddy-platform", "kind": "mcp"},
		{"slug": "bad/slug", "kind": "mcp"},
		{"slug": "cloudflare", "kind": "mcp"},
		{"slug": "vercel-prod", "kind": "MCP"}
	]`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("write connectors.json: %v", err)
	}

	env := []string{
		"BUDDY_PLATFORM_MCP_URL=http://buddy-api:8082/mcp",
		"BUDDY_PLATFORM_MCP_TOKEN=bmcp_test_tok",
		"BUDDY_BROKER_URL=http://buddy-connector-gateway:8080/",
		"BUDDY_BROKER_TOKEN=bconn_test_tok",
	}

	got := BoundMCPServersFromEnvAndFile(env, path)
	if len(got) != 3 {
		t.Fatalf("expected 3 servers, got %d: %+v", len(got), got)
	}
	if got[0].Name != testPlatformMCPName ||
		got[0].URL != "http://buddy-api:8082/mcp" ||
		got[0].HeaderName != HeaderPlatformMCPToken ||
		got[0].Token != "bmcp_test_tok" {
		t.Fatalf("unexpected server[0]: %+v", got[0])
	}
	if got[1].Name != "cloudflare" ||
		got[1].URL != "http://buddy-connector-gateway:8080/mcp/cloudflare" ||
		got[1].HeaderName != HeaderConnectorToken ||
		got[1].HeaderEnv != EnvBrokerToken ||
		got[1].Token != "bconn_test_tok" {
		t.Fatalf("unexpected server[1]: %+v", got[1])
	}
	if got[2].Name != "vercel-prod" || got[2].URL != "http://buddy-connector-gateway:8080/mcp/vercel-prod" {
		t.Fatalf("unexpected server[2]: %+v", got[2])
	}

	// Missing connectors file still returns buddy-platform without error.
	onlyPlatform := BoundMCPServersFromEnvAndFile(env, filepath.Join(dir, "missing.json"))
	if len(onlyPlatform) != 1 || onlyPlatform[0].Name != testPlatformMCPName {
		t.Fatalf("expected only buddy-platform when file missing, got %+v", onlyPlatform)
	}

	// Missing broker token skips bound connectors.
	noBrokerTok := BoundMCPServersFromEnvAndFile([]string{
		"BUDDY_BROKER_URL=http://buddy-connector-gateway:8080",
	}, path)
	if len(noBrokerTok) != 0 {
		t.Fatalf("expected 0 servers without broker token, got %+v", noBrokerTok)
	}
}

func TestBoundMCPServersSkipsLazyEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "connectors.json")
	data := `[
		{"slug": "neon", "kind": "mcp", "lazy": true},
		{"slug": "vercel", "kind": "mcp", "lazy": false},
		{"slug": "linear", "kind": "mcp"}
	]`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatalf("write connectors.json: %v", err)
	}

	env := []string{
		"BUDDY_PLATFORM_MCP_URL=http://buddy-api:8082/mcp",
		"BUDDY_PLATFORM_MCP_TOKEN=bmcp_test_tok",
		"BUDDY_BROKER_URL=http://buddy-connector-gateway:8080",
		"BUDDY_BROKER_TOKEN=bconn_test_tok",
	}

	got := BoundMCPServersFromEnvAndFile(env, path)
	if len(got) != 3 {
		t.Fatalf("expected 3 servers (buddy-platform, vercel, linear), got %d: %+v", len(got), got)
	}
	if got[0].Name != testPlatformMCPName || got[1].Name != "vercel" || got[2].Name != "linear" {
		t.Fatalf("unexpected mounted servers: %+v", got)
	}
}
