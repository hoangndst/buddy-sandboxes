package acp

import (
	"testing"
)

func TestBuildACPMCPServers(t *testing.T) {
	empty := buildACPMCPServers(nil)
	if len(empty) != 0 {
		t.Fatalf("expected empty slice when env unset, got %v", empty)
	}
	servers := buildACPMCPServers([]string{
		"BUDDY_PLATFORM_MCP_URL=http://buddy-api:8082/mcp",
		"BUDDY_PLATFORM_MCP_TOKEN=bmcp_acp_token",
	})
	if len(servers) != 1 {
		t.Fatalf("expected 1 MCP server, got %d", len(servers))
	}
	srv, ok := servers[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected server entry type: %T", servers[0])
	}
	if srv["name"] != "buddy-platform" || srv["type"] != "http" || srv["url"] != "http://buddy-api:8082/mcp" {
		t.Fatalf("unexpected server descriptor: %+v", srv)
	}
	headers, ok := srv["headers"].([]map[string]string)
	if !ok || len(headers) != 1 {
		t.Fatalf("unexpected headers: %+v", srv["headers"])
	}
	if headers[0]["name"] != "X-Buddy-Platform-MCP-Token" || headers[0]["value"] != "bmcp_acp_token" {
		t.Fatalf("unexpected header entry: %+v", headers[0])
	}
}
