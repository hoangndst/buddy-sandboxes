package client

import (
	"context"
	"net/http"
	"net/url"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// GetSystemSettings retrieves runtime-configurable platform settings (admin only).
func (c *Client) GetSystemSettings(ctx context.Context) (*apiv1.SystemSettingsResponse, error) {
	var out apiv1.SystemSettingsResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/admin/settings", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateSystemSettings updates runtime-configurable platform settings (admin only).
func (c *Client) UpdateSystemSettings(
	ctx context.Context,
	req *apiv1.UpdateSystemSettingsRequest,
) (*apiv1.SystemSettingsResponse, error) {
	var out apiv1.SystemSettingsResponse
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/admin/settings", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetNamespacePolicy retrieves the effective quota policy and live usage for a namespace (admin only).
func (c *Client) GetNamespacePolicy(
	ctx context.Context,
	namespace string,
) (*apiv1.NamespacePolicyResponse, error) {
	var out apiv1.NamespacePolicyResponse
	path := "/api/v1/admin/namespaces/" + url.PathEscape(namespace) + "/policy"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateNamespacePolicy merges partial quota overrides onto a namespace's effective policy (admin only).
func (c *Client) UpdateNamespacePolicy(
	ctx context.Context,
	namespace string,
	req *apiv1.UpdateNamespacePolicyRequest,
) (*apiv1.NamespacePolicyResponse, error) {
	var out apiv1.NamespacePolicyResponse
	path := "/api/v1/admin/namespaces/" + url.PathEscape(namespace) + "/policy"
	if err := c.doJSON(ctx, http.MethodPatch, path, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ResetNamespacePolicy resets a namespace to the global default tenant policy (admin only).
func (c *Client) ResetNamespacePolicy(
	ctx context.Context,
	namespace string,
) (*apiv1.NamespacePolicyResponse, error) {
	var out apiv1.NamespacePolicyResponse
	path := "/api/v1/admin/namespaces/" + url.PathEscape(namespace) + "/policy"
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetUserQuota sets or clears a user's owned-namespace quota override (admin only).
// Passing nil for maxOwnedNamespaces clears the override so the global default applies.
func (c *Client) SetUserQuota(
	ctx context.Context,
	userID string,
	maxOwnedNamespaces *int,
) (*apiv1.User, error) {
	var out apiv1.User
	path := "/api/v1/admin/users/" + url.PathEscape(userID) + "/quota"
	req := apiv1.UpdateUserQuotaRequest{MaxOwnedNamespaces: maxOwnedNamespaces}
	if err := c.doJSON(ctx, http.MethodPatch, path, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
