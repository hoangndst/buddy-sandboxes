package agents

import (
	"strings"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	OwnerKindPlatform  = "platform"
	OwnerKindNamespace = "namespace"
	OwnerKindUser      = "user"
)

// NormalizeOwnerKind trims, lowercases, and defaults an empty owner kind to "user".
func NormalizeOwnerKind(kind string) string {
	norm := strings.ToLower(strings.TrimSpace(kind))
	if norm == "" {
		return OwnerKindUser
	}
	return norm
}

// IsValidOwnerKind reports whether kind is one of platform, namespace, or user.
func IsValidOwnerKind(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case OwnerKindPlatform, OwnerKindNamespace, OwnerKindUser:
		return true
	default:
		return false
	}
}

func effectiveNamespace(principal identity.Principal, namespace string) string {
	ns := strings.TrimSpace(namespace)
	if ns != "" {
		return ns
	}
	return strings.TrimSpace(principal.Namespace)
}

// CanViewAgent reports whether the principal in namespace may view the agent.
func CanViewAgent(principal identity.Principal, namespace string, agent *store.Agent) bool {
	if agent == nil || strings.TrimSpace(principal.ID) == "" {
		return false
	}
	if principal.Role == identity.RoleAdmin {
		return true
	}

	effNS := effectiveNamespace(principal, namespace)
	ownerNS := strings.TrimSpace(agent.OwnerNamespace)
	switch strings.ToLower(strings.TrimSpace(agent.OwnerKind)) {
	case OwnerKindPlatform:
		return ownerNS == "" || (effNS != "" && ownerNS == effNS)
	case OwnerKindNamespace, OwnerKindUser:
		return effNS != "" && ownerNS == effNS
	default:
		return false
	}
}

// CanUseAgent reports whether the principal in namespace may dispatch tasks using the agent.
func CanUseAgent(principal identity.Principal, namespace string, agent *store.Agent) bool {
	if agent == nil || !agent.Enabled {
		return false
	}
	return CanViewAgent(principal, namespace, agent)
}

// CanManageAgent reports whether the principal in namespace may create, update, or delete the agent.
func CanManageAgent(principal identity.Principal, namespace string, agent *store.Agent) bool {
	return CanManageAgentWithRole(principal, namespace, identity.NamespaceRoleOwner, agent)
}

// CanManageAgentWithRole reports whether the principal holding namespaceRole in namespace may create, update, or delete the agent.
func CanManageAgentWithRole(principal identity.Principal, namespace, namespaceRole string, agent *store.Agent) bool {
	if agent == nil || strings.TrimSpace(principal.ID) == "" {
		return false
	}
	if principal.Role == identity.RoleAdmin {
		return true
	}

	effNS := effectiveNamespace(principal, namespace)
	ownerNS := strings.TrimSpace(agent.OwnerNamespace)
	switch strings.ToLower(strings.TrimSpace(agent.OwnerKind)) {
	case OwnerKindPlatform:
		return false
	case OwnerKindNamespace, OwnerKindUser:
		return effNS != "" && ownerNS == effNS && identity.CanManageNamespaceResources(namespaceRole)
	default:
		return false
	}
}
