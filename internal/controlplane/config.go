package controlplane

import (
	"fmt"
	"os"
	"strings"
)

const (
	// DefaultSystemNamespace is the fallback namespace for control-plane workloads
	// when neither BUDDY_SYSTEM_NAMESPACE nor POD_NAMESPACE is set.
	DefaultSystemNamespace = "buddy-sandboxes-system"

	// DefaultAPIServiceAccount is the default ServiceAccount name used by buddy-api.
	DefaultAPIServiceAccount = "buddy-api"

	// EnvSystemNamespace overrides the control-plane namespace.
	EnvSystemNamespace = "BUDDY_SYSTEM_NAMESPACE"
	// EnvPodNamespace is the standard Downward API fallback for the current pod namespace.
	EnvPodNamespace = "POD_NAMESPACE"
	// EnvAPIServiceAccount overrides the buddy-api ServiceAccount name used in RoleBindings.
	EnvAPIServiceAccount = "BUDDY_API_SERVICE_ACCOUNT"
	// EnvEgressGatewayAddr overrides the host:port for the egress proxy gateway.
	EnvEgressGatewayAddr = "BUDDY_EGRESS_GATEWAY_ADDR"
	// EnvAPIInternalURL overrides the internal HTTP base URL for buddy-api.
	EnvAPIInternalURL = "BUDDY_API_INTERNAL_URL"
	// EnvPlatformMCPURL overrides the internal Platform MCP endpoint URL.
	EnvPlatformMCPURL = "PLATFORM_MCP_URL"
	// EnvConnectorGatewayURL overrides the internal connector gateway base URL.
	EnvConnectorGatewayURL = "CONNECTOR_GATEWAY_URL"
)

// Config holds resolved control-plane namespace and internal service endpoints.
type Config struct {
	SystemNamespace     string
	APIServiceAccount   string
	EgressGatewayAddr   string
	APIInternalURL      string
	PlatformMCPURL      string
	ConnectorGatewayURL string
}

// DefaultEgressGatewayAddr returns the default egress gateway address for namespace.
func DefaultEgressGatewayAddr(namespace string) string {
	ns := ResolveSystemNamespace(namespace)
	return fmt.Sprintf("buddy-sandboxes-egress-gateway.%s.svc.cluster.local:8080", ns)
}

// DefaultAPIInternalURL returns the default internal buddy-api base URL for namespace.
func DefaultAPIInternalURL(namespace string) string {
	ns := ResolveSystemNamespace(namespace)
	return fmt.Sprintf("http://buddy-api.%s.svc:8080", ns)
}

// DefaultPlatformMCPURL returns the default internal Platform MCP URL for namespace.
func DefaultPlatformMCPURL(namespace string) string {
	ns := ResolveSystemNamespace(namespace)
	return fmt.Sprintf("http://buddy-api.%s.svc:8082/mcp", ns)
}

// DefaultConnectorGatewayURL returns the default connector gateway base URL for namespace.
func DefaultConnectorGatewayURL(namespace string) string {
	ns := ResolveSystemNamespace(namespace)
	return fmt.Sprintf("http://buddy-connector-gateway.%s.svc:8080", ns)
}

// ResolveSystemNamespace returns explicit if non-empty, otherwise checks
// BUDDY_SYSTEM_NAMESPACE, POD_NAMESPACE, and finally DefaultSystemNamespace.
func ResolveSystemNamespace(explicit string) string {
	if ns := strings.TrimSpace(explicit); ns != "" {
		return ns
	}
	if ns := strings.TrimSpace(os.Getenv(EnvSystemNamespace)); ns != "" {
		return ns
	}
	if ns := strings.TrimSpace(os.Getenv(EnvPodNamespace)); ns != "" {
		return ns
	}
	return DefaultSystemNamespace
}

// LoadFromEnv resolves control-plane settings from environment variables with
// namespace-derived defaults.
func LoadFromEnv() Config {
	return Config{
		SystemNamespace:     ResolveSystemNamespace(""),
		APIServiceAccount:   strings.TrimSpace(os.Getenv(EnvAPIServiceAccount)),
		EgressGatewayAddr:   strings.TrimSpace(os.Getenv(EnvEgressGatewayAddr)),
		APIInternalURL:      strings.TrimSpace(os.Getenv(EnvAPIInternalURL)),
		PlatformMCPURL:      strings.TrimSpace(os.Getenv(EnvPlatformMCPURL)),
		ConnectorGatewayURL: strings.TrimSpace(os.Getenv(EnvConnectorGatewayURL)),
	}.WithDefaults()
}

// WithDefaults fills any empty fields using SystemNamespace-derived defaults.
func (c Config) WithDefaults() Config {
	c.SystemNamespace = ResolveSystemNamespace(c.SystemNamespace)
	if sa := strings.TrimSpace(c.APIServiceAccount); sa != "" {
		c.APIServiceAccount = sa
	} else {
		c.APIServiceAccount = DefaultAPIServiceAccount
	}
	if addr := strings.TrimSpace(c.EgressGatewayAddr); addr != "" {
		c.EgressGatewayAddr = addr
	} else {
		c.EgressGatewayAddr = DefaultEgressGatewayAddr(c.SystemNamespace)
	}
	if u := strings.TrimRight(strings.TrimSpace(c.APIInternalURL), "/"); u != "" {
		c.APIInternalURL = u
	} else {
		c.APIInternalURL = DefaultAPIInternalURL(c.SystemNamespace)
	}
	if u := strings.TrimRight(strings.TrimSpace(c.PlatformMCPURL), "/"); u != "" {
		c.PlatformMCPURL = u
	} else {
		c.PlatformMCPURL = DefaultPlatformMCPURL(c.SystemNamespace)
	}
	if u := strings.TrimRight(strings.TrimSpace(c.ConnectorGatewayURL), "/"); u != "" {
		c.ConnectorGatewayURL = u
	} else {
		c.ConnectorGatewayURL = DefaultConnectorGatewayURL(c.SystemNamespace)
	}
	return c
}
