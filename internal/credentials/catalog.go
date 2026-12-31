package credentials

import (
	"context"
	"slices"
	"strings"
	"time"
)

// ServiceKind selects a service's typed credential policy and delivery path.
type ServiceKind string

const (
	ServiceOpenAI                        = "openai"
	ServiceAnthropic                     = "anthropic"
	ServiceGitHub                        = "github"
	ServiceKindProvider      ServiceKind = "provider"
	ServiceKindGitRepository ServiceKind = "git-repository"
)

// ServiceDescriptor is the closed public catalog entry for one built-in service.
type ServiceDescriptor struct {
	ID                     string
	DisplayName            string
	Kind                   ServiceKind
	ValueEnvironment       string
	BaseURLEnvironment     string
	ModelEnvironment       string
	HostBaseURLEnvironment string
	HostModelEnvironment   string
	BrokerRoute            string
	// ClientBaseURL is the fallback URL for the default control-plane namespace.
	// Sandbox-facing callers should use ClientBaseURLFor with BUDDY_API_INTERNAL_URL.
	ClientBaseURL          string
	ClientBaseURLPath      string
	RequiresRepository     bool
	SupportsCustomEndpoint bool
	SupportsDefaultModel   bool
	SupportsAuthType       bool
}

// ProviderCredentialPolicy exposes provider credential selection to platform use cases.
type ProviderCredentialPolicy interface {
	HasForSandbox(context.Context, string, string, string, string) (bool, error)
	GetRecordForSandbox(context.Context, string, string, string, string) (Record, error)
}

// ProviderCapabilityLifecycle exposes broker capability transitions to platform use cases.
type ProviderCapabilityLifecycle interface {
	IssuePending(context.Context, string, string, string, string, string, string, time.Time, []string) (string, []byte, error)
	Activate(context.Context, []byte, string) error
	Revoke(context.Context, []byte) error
	RevokeSandbox(context.Context, string, string, string) error
}

var serviceCatalog = map[string]ServiceDescriptor{
	ServiceOpenAI: {
		ID: ServiceOpenAI, DisplayName: "OpenAI", Kind: ServiceKindProvider,
		ValueEnvironment: "OPENAI_API_KEY", BaseURLEnvironment: "OPENAI_BASE_URL", ModelEnvironment: "OPENAI_MODEL",
		HostBaseURLEnvironment: "OPENAI_BASE_URL", HostModelEnvironment: "OPENAI_MODEL",
		BrokerRoute:            "* /api/v1/provider/openai/v1/*",
		ClientBaseURL:          "http://buddy-api.buddy-sandboxes-system.svc:8080/api/v1/provider/openai/v1",
		ClientBaseURLPath:      "/api/v1/provider/openai/v1",
		SupportsCustomEndpoint: true, SupportsDefaultModel: true, SupportsAuthType: true,
	},
	ServiceAnthropic: {
		ID: ServiceAnthropic, DisplayName: "Anthropic", Kind: ServiceKindProvider,
		ValueEnvironment: "ANTHROPIC_API_KEY", BaseURLEnvironment: "ANTHROPIC_BASE_URL", ModelEnvironment: "ANTHROPIC_MODEL",
		HostModelEnvironment: "ANTHROPIC_MODEL",
		BrokerRoute:          "POST /api/v1/provider/anthropic/v1/messages",
		ClientBaseURL:        "http://buddy-api.buddy-sandboxes-system.svc:8080/api/v1/provider/anthropic",
		ClientBaseURLPath:    "/api/v1/provider/anthropic",
		SupportsDefaultModel: true, SupportsAuthType: true,
	},
	ServiceGitHub: {
		ID: ServiceGitHub, DisplayName: "GitHub", Kind: ServiceKindGitRepository,
		RequiresRepository: true,
	},
}

func init() {
	for id, service := range serviceCatalog {
		if service.ID != id || service.DisplayName == "" {
			panic("invalid built-in credential service descriptor: " + id)
		}
		if service.Kind == ServiceKindProvider && (service.BrokerRoute == "" || service.ClientBaseURL == "" || service.ClientBaseURLPath == "" || service.ValueEnvironment == "") {
			panic("provider service is missing broker configuration: " + id)
		}
		if service.Kind == ServiceKindGitRepository && !service.RequiresRepository {
			panic("Git service is missing repository scope: " + id)
		}
	}
}

// ClientBaseURLFor resolves the sandbox-facing broker base URL using apiInternalURL
// when provided, falling back to the default ClientBaseURL.
func (s ServiceDescriptor) ClientBaseURLFor(apiInternalURL string) string {
	base := strings.TrimRight(strings.TrimSpace(apiInternalURL), "/")
	if base == "" || s.ClientBaseURLPath == "" {
		return s.ClientBaseURL
	}
	return base + s.ClientBaseURLPath
}

// LookupService returns a descriptor only for a service implemented by this binary.
func LookupService(id string) (ServiceDescriptor, bool) {
	service, ok := serviceCatalog[id]
	return service, ok
}

// RegisteredServices returns the built-in service catalog in stable order.
func RegisteredServices() []ServiceDescriptor {
	ids := make([]string, 0, len(serviceCatalog))
	for id := range serviceCatalog {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	services := make([]ServiceDescriptor, 0, len(ids))
	for _, id := range ids {
		services = append(services, serviceCatalog[id])
	}
	return services
}

// ServiceIDs returns the supported identifiers for actionable validation errors.
func ServiceIDs() []string {
	services := RegisteredServices()
	ids := make([]string, 0, len(services))
	for _, service := range services {
		ids = append(ids, service.ID)
	}
	return ids
}

// IsProviderService reports whether the catalog routes a service through model-provider brokerage.
func IsProviderService(id string) bool {
	service, ok := LookupService(id)
	return ok && service.Kind == ServiceKindProvider
}

// IsGitRepositoryService reports whether the catalog routes a service through repository clone policy.
func IsGitRepositoryService(id string) bool {
	service, ok := LookupService(id)
	return ok && service.Kind == ServiceKindGitRepository
}

// IsManagedProviderEnv reports whether name is a provider credential environment variable managed by Buddy.
func IsManagedProviderEnv(name string) bool {
	for _, service := range serviceCatalog {
		if service.Kind == ServiceKindProvider && service.ValueEnvironment != "" && service.ValueEnvironment == name {
			return true
		}
	}
	return false
}

// ProviderEnvPrefixes returns sorted environment variable prefixes reserved for registered provider services.
func ProviderEnvPrefixes() []string {
	seen := make(map[string]struct{})
	for _, service := range serviceCatalog {
		if service.Kind != ServiceKindProvider {
			continue
		}
		seen[strings.ToUpper(service.ID)+"_"] = struct{}{}
		for _, envName := range []string{service.ValueEnvironment, service.BaseURLEnvironment, service.ModelEnvironment} {
			if idx := strings.IndexByte(envName, '_'); idx > 0 {
				seen[envName[:idx+1]] = struct{}{}
			}
		}
	}
	prefixes := make([]string, 0, len(seen))
	for prefix := range seen {
		prefixes = append(prefixes, prefix)
	}
	slices.Sort(prefixes)
	return prefixes
}
