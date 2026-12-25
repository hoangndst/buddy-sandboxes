package gateway

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"strings"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// ErrManagedNamespaceNotFound indicates a namespace is unknown or not managed by tenant provisioning.
var ErrManagedNamespaceNotFound = errors.New("managed namespace not found")

// TenantPolicyManager coordinates runtime reads and updates for managed namespace quota policies.
type TenantPolicyManager interface {
	GetNamespacePolicy(ctx context.Context, namespace string) (apiv1.NamespacePolicyResponse, error)
	UpdateNamespacePolicy(ctx context.Context, actorID, namespace string, policy apiv1.TenantPolicy, customOverride bool) (apiv1.NamespacePolicyResponse, error)
	ResetNamespacePolicy(ctx context.Context, actorID, namespace string, defaultPolicy apiv1.TenantPolicy) (apiv1.NamespacePolicyResponse, error)
	SyncDefaultPolicyToExisting(ctx context.Context, actorID string, policy apiv1.TenantPolicy) (int, error)
	SyncTenantQuotaLimit(ctx context.Context, tenantLimit int) error
}

// SetTenantPolicyManager wires runtime tenant quota policy management into IdentityHandlers.
func (h *IdentityHandlers) SetTenantPolicyManager(manager TenantPolicyManager) {
	h.tenantPolicyManager = manager
}

// GetNamespacePolicy returns the effective quota policy and live usage for a managed namespace.
func (h *IdentityHandlers) GetNamespacePolicy(w http.ResponseWriter, r *http.Request, namespace string) {
	if !h.requireAdminPolicyRequest(w, r, namespace) {
		return
	}
	policy, err := h.tenantPolicyManager.GetNamespacePolicy(r.Context(), namespace)
	if err != nil {
		writeTenantPolicyError(w, r, "Unable to load namespace policy", err)
		return
	}
	writeJSON(w, http.StatusOK, policy)
}

// UpdateNamespacePolicy merges partial quota overrides onto a managed namespace's effective policy.
func (h *IdentityHandlers) UpdateNamespacePolicy(w http.ResponseWriter, r *http.Request, actorID, namespace string) {
	if !h.requireAdminPolicyRequest(w, r, namespace) {
		return
	}
	var req apiv1.UpdateNamespacePolicyRequest
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	current, err := h.tenantPolicyManager.GetNamespacePolicy(r.Context(), namespace)
	if err != nil {
		writeTenantPolicyError(w, r, "Unable to load namespace policy", err)
		return
	}
	merged := mergeTenantPolicy(current.Policy, req)
	if err := identity.ValidateTenantPolicy(merged); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	updated, err := h.tenantPolicyManager.UpdateNamespacePolicy(r.Context(), actorID, namespace, merged, true)
	if err != nil {
		writeTenantPolicyError(w, r, "Unable to update namespace policy", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// ResetNamespacePolicy clears a namespace override and restores the global default tenant policy.
func (h *IdentityHandlers) ResetNamespacePolicy(w http.ResponseWriter, r *http.Request, actorID, namespace string) {
	if !h.requireAdminPolicyRequest(w, r, namespace) {
		return
	}
	settingsStore, ok := h.store.(systemSettingsStore)
	if !ok {
		http.Error(w, "System settings store is unavailable", http.StatusServiceUnavailable)
		return
	}
	settings, err := settingsStore.GetSystemSettings(r.Context())
	if err != nil {
		http.Error(w, "Unable to load system settings", http.StatusInternalServerError)
		return
	}
	if settings.DefaultTenantPolicy == nil {
		http.Error(w, "Default tenant policy is not configured", http.StatusConflict)
		return
	}
	if err := identity.ValidateTenantPolicy(*settings.DefaultTenantPolicy); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	updated, err := h.tenantPolicyManager.ResetNamespacePolicy(r.Context(), actorID, namespace, *settings.DefaultTenantPolicy)
	if err != nil {
		writeTenantPolicyError(w, r, "Unable to reset namespace policy", err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *IdentityHandlers) requireAdminPolicyRequest(w http.ResponseWriter, r *http.Request, namespace string) bool {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.Role != identity.RoleAdmin {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return false
	}
	if !validNamespace(namespace) {
		http.Error(w, "Invalid namespace", http.StatusBadRequest)
		return false
	}
	if h.tenantPolicyManager == nil {
		http.Error(w, "Tenant policy management is unavailable", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func writeTenantPolicyError(w http.ResponseWriter, r *http.Request, fallback string, err error) {
	switch {
	case errors.Is(err, ErrManagedNamespaceNotFound), errors.Is(err, provisioning.ErrOperation):
		http.NotFound(w, r)
	case errors.Is(err, identity.ErrInvalidSetting):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		slog.Error("tenant policy operation failed", "error", err)
		http.Error(w, fallback, http.StatusInternalServerError)
	}
}

func mergeTenantPolicy(base apiv1.TenantPolicy, patch apiv1.UpdateNamespacePolicyRequest) apiv1.TenantPolicy {
	return apiv1.TenantPolicy{
		ResourceQuota:   mergeStringMap(base.ResourceQuota, patch.ResourceQuota),
		DefaultRequests: mergeStringMap(base.DefaultRequests, patch.DefaultRequests),
		DefaultLimits:   mergeStringMap(base.DefaultLimits, patch.DefaultLimits),
	}
}

func mergeStringMap(base, overlay map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(overlay))
	maps.Copy(out, base)
	for k, v := range overlay {
		trimmedKey := strings.TrimSpace(k)
		if trimmedKey == "" {
			continue
		}
		out[trimmedKey] = strings.TrimSpace(v)
	}
	return out
}

func systemSettingsToResponse(s identity.SystemSettings) apiv1.SystemSettingsResponse {
	var policyCopy *apiv1.TenantPolicy
	if s.DefaultTenantPolicy != nil {
		p := apiv1.TenantPolicy{
			ResourceQuota:   maps.Clone(s.DefaultTenantPolicy.ResourceQuota),
			DefaultRequests: maps.Clone(s.DefaultTenantPolicy.DefaultRequests),
			DefaultLimits:   maps.Clone(s.DefaultTenantPolicy.DefaultLimits),
		}
		policyCopy = &p
	}
	return apiv1.SystemSettingsResponse{
		DefaultMaxOwnedNamespaces:   s.DefaultMaxOwnedNamespaces,
		ProvisioningEnabled:         s.ProvisioningEnabled,
		ProvisioningTenantLimit:     s.ProvisioningTenantLimit,
		ProvisioningConcurrentLimit: s.ProvisioningConcurrentLimit,
		DefaultTenantPolicy:         policyCopy,
	}
}
