package codex

import (
	"strings"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

func TestCodexBuildStartArgsWiresPlatformMCPViaEnvWithoutLeakingToken(t *testing.T) {
	const secretToken = "bmcp_super_secret_codex_token"
	args := BuildStartArgs(drivers.RunConfig{
		Env: []string{
			"BUDDY_PLATFORM_MCP_URL=http://buddy-api:8082/mcp",
			"BUDDY_PLATFORM_MCP_TOKEN=" + secretToken,
		},
	})
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "mcp_servers.buddy_platform.url=") {
		t.Fatalf("expected buddy_platform url override, got: %v", args)
	}
	if !strings.Contains(joined, "BUDDY_PLATFORM_MCP_TOKEN") {
		t.Fatalf("expected env var name in env_http_headers, got: %v", args)
	}
	if strings.Contains(joined, secretToken) {
		t.Fatalf("raw token leaked in codex argv: %v", args)
	}

	empty := BuildStartArgs(drivers.RunConfig{})
	if strings.Contains(strings.Join(empty, " "), "buddy_platform") {
		t.Fatalf("expected no buddy_platform override when env unset, got: %v", empty)
	}
}
