package controlplane

import "testing"

func TestLoadFromEnvDefaults(t *testing.T) {
	t.Setenv(EnvSystemNamespace, "")
	t.Setenv(EnvPodNamespace, "")
	t.Setenv(EnvAPIServiceAccount, "")
	t.Setenv(EnvEgressGatewayAddr, "")
	t.Setenv(EnvAPIInternalURL, "")
	t.Setenv(EnvPlatformMCPURL, "")
	t.Setenv(EnvConnectorGatewayURL, "")

	cfg := LoadFromEnv()
	if cfg.SystemNamespace != DefaultSystemNamespace {
		t.Fatalf("SystemNamespace = %q, want %q", cfg.SystemNamespace, DefaultSystemNamespace)
	}
	if cfg.APIServiceAccount != DefaultAPIServiceAccount {
		t.Fatalf("APIServiceAccount = %q, want %q", cfg.APIServiceAccount, DefaultAPIServiceAccount)
	}
	if cfg.EgressGatewayAddr != "buddy-sandboxes-egress-gateway.buddy-sandboxes-system.svc.cluster.local:8080" {
		t.Fatalf("EgressGatewayAddr = %q", cfg.EgressGatewayAddr)
	}
	if cfg.APIInternalURL != "http://buddy-api.buddy-sandboxes-system.svc:8080" {
		t.Fatalf("APIInternalURL = %q", cfg.APIInternalURL)
	}
	if cfg.PlatformMCPURL != "http://buddy-api.buddy-sandboxes-system.svc:8082/mcp" {
		t.Fatalf("PlatformMCPURL = %q", cfg.PlatformMCPURL)
	}
	if cfg.ConnectorGatewayURL != "http://buddy-connector-gateway.buddy-sandboxes-system.svc:8080" {
		t.Fatalf("ConnectorGatewayURL = %q", cfg.ConnectorGatewayURL)
	}
}

func TestLoadFromEnvPodNamespaceFallback(t *testing.T) {
	t.Setenv(EnvSystemNamespace, "")
	t.Setenv(EnvPodNamespace, "platform-cp")

	cfg := LoadFromEnv()
	if cfg.SystemNamespace != "platform-cp" {
		t.Fatalf("SystemNamespace = %q, want platform-cp", cfg.SystemNamespace)
	}
	if cfg.EgressGatewayAddr != "buddy-sandboxes-egress-gateway.platform-cp.svc.cluster.local:8080" {
		t.Fatalf("EgressGatewayAddr = %q", cfg.EgressGatewayAddr)
	}
	if cfg.APIInternalURL != "http://buddy-api.platform-cp.svc:8080" {
		t.Fatalf("APIInternalURL = %q", cfg.APIInternalURL)
	}
	if cfg.PlatformMCPURL != "http://buddy-api.platform-cp.svc:8082/mcp" {
		t.Fatalf("PlatformMCPURL = %q", cfg.PlatformMCPURL)
	}
	if cfg.ConnectorGatewayURL != "http://buddy-connector-gateway.platform-cp.svc:8080" {
		t.Fatalf("ConnectorGatewayURL = %q", cfg.ConnectorGatewayURL)
	}
}

func TestLoadFromEnvExplicitOverrides(t *testing.T) {
	t.Setenv(EnvSystemNamespace, "custom-sys")
	t.Setenv(EnvPodNamespace, "ignored-pod-ns")
	t.Setenv(EnvAPIServiceAccount, "rel-buddy-api")
	t.Setenv(EnvEgressGatewayAddr, "rel-egress.custom-sys.svc.cluster.local:9080")
	t.Setenv(EnvAPIInternalURL, "http://rel-api.custom-sys.svc:8080/")
	t.Setenv(EnvPlatformMCPURL, "http://rel-api.custom-sys.svc:8082/mcp/")
	t.Setenv(EnvConnectorGatewayURL, "http://rel-connector.custom-sys.svc:8080/")

	cfg := LoadFromEnv()
	if cfg.SystemNamespace != "custom-sys" {
		t.Fatalf("SystemNamespace = %q, want custom-sys", cfg.SystemNamespace)
	}
	if cfg.APIServiceAccount != "rel-buddy-api" {
		t.Fatalf("APIServiceAccount = %q, want rel-buddy-api", cfg.APIServiceAccount)
	}
	if cfg.EgressGatewayAddr != "rel-egress.custom-sys.svc.cluster.local:9080" {
		t.Fatalf("EgressGatewayAddr = %q", cfg.EgressGatewayAddr)
	}
	if cfg.APIInternalURL != "http://rel-api.custom-sys.svc:8080" {
		t.Fatalf("APIInternalURL = %q", cfg.APIInternalURL)
	}
	if cfg.PlatformMCPURL != "http://rel-api.custom-sys.svc:8082/mcp" {
		t.Fatalf("PlatformMCPURL = %q", cfg.PlatformMCPURL)
	}
	if cfg.ConnectorGatewayURL != "http://rel-connector.custom-sys.svc:8080" {
		t.Fatalf("ConnectorGatewayURL = %q", cfg.ConnectorGatewayURL)
	}
}
