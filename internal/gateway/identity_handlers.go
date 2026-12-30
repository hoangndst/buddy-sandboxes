package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/agents/prompts"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const (
	maxIdentityRequestBytes             = 8 << 10
	maxPlatformInstructionsRequestBytes = 32 << 10
)

var userIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)
var operationIDPattern = regexp.MustCompile(`^op_[a-z2-7]{26}$`)

type IdentityHandlers struct {
	store               IdentityDataStore
	userProvisioner     provisioning.UserProvisioner
	provisioningConfig  provisioning.AdmissionConfig
	tenantPolicyManager TenantPolicyManager
}

func NewIdentityHandlers(store IdentityDataStore) *IdentityHandlers {
	return &IdentityHandlers{store: store}
}

func (h *IdentityHandlers) SetProvisioning(provisioner provisioning.UserProvisioner, config provisioning.AdmissionConfig) {
	h.userProvisioner = provisioner
	h.provisioningConfig = config
}

func (h *IdentityHandlers) AdminUsersHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.Role != identity.RoleAdmin {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/admin/users")
	if path == "" || path == "/" {
		switch r.Method {
		case http.MethodGet:
			h.ListUsers(w, r)
		case http.MethodPost:
			h.CreateUser(w, r, principal.ID)
		default:
			methodNotAllowed(w)
		}
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || !userIDPattern.MatchString(parts[0]) {
		http.NotFound(w, r)
		return
	}
	userID := parts[0]
	if len(parts) == 1 {
		if r.Method != http.MethodPatch {
			methodNotAllowed(w)
			return
		}
		h.UpdateStatus(w, r, principal.ID, userID)
		return
	}
	switch {
	case len(parts) == 2 && parts[1] == "role" && r.Method == http.MethodPatch:
		h.UpdateRole(w, r, principal.ID, userID)
	case len(parts) == 2 && parts[1] == "quota" && r.Method == http.MethodPatch:
		h.UpdateQuota(w, r, principal.ID, userID)
	case len(parts) == 2 && parts[1] == pathSegmentTokens && r.Method == http.MethodPost:
		h.IssueToken(w, r, principal.ID, userID)
	case len(parts) == 3 && parts[1] == pathSegmentTokens && r.Method == http.MethodDelete:
		h.RevokeToken(w, r, principal.ID, userID, parts[2])
	default:
		http.NotFound(w, r)
	}
}

// ListUsers retrieves all registered users.
func (h *IdentityHandlers) ListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := h.store.ListUsers(r.Context())
	if err != nil {
		http.Error(w, "Unable to list users", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": users})
}

// CreateUser provisions a new tenant user.
func (h *IdentityHandlers) CreateUser(w http.ResponseWriter, r *http.Request, actorID string) {
	var req struct {
		Email       string `json:"email"`
		DisplayName string `json:"displayName"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	normalizedEmail, err := identity.NormalizeAndValidateEmail(req.Email)
	if err != nil {
		http.Error(w, "A valid email address is required", http.StatusBadRequest)
		return
	}
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if len(req.DisplayName) > 80 {
		http.Error(w, "Invalid user request", http.StatusBadRequest)
		return
	}
	if h.userProvisioner == nil {
		http.Error(w, "Personal namespace provisioning is unavailable", http.StatusServiceUnavailable)
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if len(idempotencyKey) < 16 || len(idempotencyKey) > 200 {
		http.Error(w, "A valid Idempotency-Key header is required", http.StatusBadRequest)
		return
	}
	operation, replayed, err := h.userProvisioner.Reserve(r.Context(), provisioning.ReservationRequest{
		ActorUserID: actorID, Source: "admin", Action: "create_user", Email: normalizedEmail, DisplayName: req.DisplayName,
		IdempotencyKey: idempotencyKey,
	}, h.provisioningConfig)
	if err != nil {
		switch {
		case errors.Is(err, provisioning.ErrDisabled):
			http.Error(w, "Personal namespace provisioning is unavailable", http.StatusServiceUnavailable)
		case errors.Is(err, provisioning.ErrEmailConflict):
			http.Error(w, "An account with this email already exists", http.StatusConflict)
		case errors.Is(err, provisioning.ErrCapacity):
			w.Header().Set("Retry-After", "60")
			http.Error(w, "Personal namespace capacity is exhausted", http.StatusTooManyRequests)
		case errors.Is(err, provisioning.ErrIdempotency):
			http.Error(w, "Idempotency key conflicts with another request", http.StatusConflict)
		default:
			http.Error(w, "Unable to request personal namespace provisioning", http.StatusInternalServerError)
		}
		return
	}
	if replayed {
		writeJSON(w, http.StatusOK, operation)
		return
	}
	writeJSON(w, http.StatusAccepted, operation)
}

func (h *IdentityHandlers) ProvisioningStatus(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.Role != identity.RoleAdmin {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if h.userProvisioner == nil {
		http.Error(w, "Personal namespace provisioning is unavailable", http.StatusServiceUnavailable)
		return
	}
	operationID := chi.URLParam(r, "operationID")
	if !operationIDPattern.MatchString(operationID) {
		http.NotFound(w, r)
		return
	}
	operation, err := h.userProvisioner.GetOperation(r.Context(), operationID)
	if errors.Is(err, provisioning.ErrOperation) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Unable to read provisioning status", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, operation)
}

// UpdateStatus sets disabled status for a user.
func (h *IdentityHandlers) UpdateStatus(w http.ResponseWriter, r *http.Request, actorID, userID string) {
	var req struct {
		Disabled bool `json:"disabled"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	err := h.store.SetDisabled(r.Context(), userID, req.Disabled)
	if err != nil {
		http.Error(w, "Unable to update user status", http.StatusConflict)
		return
	}
	_ = h.store.Audit(r.Context(), actorID, "set_user_disabled", userID, true)
	w.WriteHeader(http.StatusNoContent)
}

// UpdateRole updates the role for a user.
func (h *IdentityHandlers) UpdateRole(w http.ResponseWriter, r *http.Request, actorID, userID string) {
	var req struct {
		Role identity.Role `json:"role"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	if req.Role != identity.RoleAdmin && req.Role != identity.RoleUser {
		http.Error(w, "Invalid user role", http.StatusBadRequest)
		return
	}
	if err := h.store.SetRole(r.Context(), userID, req.Role); err != nil {
		http.Error(w, "Unable to update user role", http.StatusConflict)
		return
	}
	_ = h.store.Audit(r.Context(), actorID, "set_user_role", userID, true)
	w.WriteHeader(http.StatusNoContent)
}

// IssueToken generates a new token for a user.
func (h *IdentityHandlers) IssueToken(w http.ResponseWriter, r *http.Request, actorID, userID string) {
	token, err := h.store.IssueToken(r.Context(), userID)
	if err != nil {
		http.Error(w, "Unable to issue token", http.StatusConflict)
		return
	}
	_ = h.store.Audit(r.Context(), actorID, "issue_user_token", userID, true)
	writeJSON(w, http.StatusCreated, map[string]any{"id": token.ID, "token": token.Value, "expiresAt": token.ExpiresAt})
}

// RevokeToken invalidates a user token.
func (h *IdentityHandlers) RevokeToken(w http.ResponseWriter, r *http.Request, actorID, userID, tokenID string) {
	if !userIDPattern.MatchString(tokenID) {
		http.NotFound(w, r)
		return
	}
	if err := h.store.RevokeToken(r.Context(), userID, tokenID); err != nil {
		http.Error(w, "Unable to revoke token", http.StatusInternalServerError)
		return
	}
	_ = h.store.Audit(r.Context(), actorID, "revoke_user_token", userID+"/"+tokenID, true)
	w.WriteHeader(http.StatusNoContent)
}

func (h *IdentityHandlers) ListOwnTokens(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	includeRevoked := r.URL.Query().Get("includeRevoked") == queryTrue
	items, err := h.store.ListTokens(r.Context(), principal.ID, includeRevoked)
	if err != nil {
		http.Error(w, "Unable to list tokens", http.StatusInternalServerError)
		return
	}
	for i := range items {
		items[i].Current = items[i].ID == principal.TokenID
	}
	writeJSON(w, http.StatusOK, items)
}

func (h *IdentityHandlers) RevokeOwnToken(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	tokenID := chi.URLParam(r, "tokenID")
	if !userIDPattern.MatchString(tokenID) {
		http.NotFound(w, r)
		return
	}
	kind := ""
	if principal.TokenKind == identity.TokenKindSession {
		kind = "session-owner"
	} else if principal.TokenKind == identity.TokenKindCLI {
		kind = principal.TokenKind
	} else {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	revoked, err := h.store.RevokeOwnedToken(r.Context(), principal.ID, tokenID, kind)
	if err != nil {
		http.Error(w, "Unable to revoke token", http.StatusInternalServerError)
		return
	}
	if !revoked {
		http.NotFound(w, r)
		return
	}
	if err := h.store.Audit(r.Context(), principal.ID, "auth.token.revoked_by_owner", tokenID, true); err != nil {
		http.Error(w, "Unable to record token revocation", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type systemSettingsStore interface {
	GetSystemSettings(context.Context) (identity.SystemSettings, error)
	UpdateSystemSettings(context.Context, string, identity.SystemSettingsPatch) (identity.SystemSettings, error)
	UpdateUserQuota(context.Context, string, string, *int) (identity.User, error)
}

// GetSystemSettings returns runtime-configurable platform settings.
func (h *IdentityHandlers) GetSystemSettings(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, systemSettingsToResponse(settings))
}

// UpdateSystemSettings updates runtime-configurable platform settings.
func (h *IdentityHandlers) UpdateSystemSettings(w http.ResponseWriter, r *http.Request, actorID string) {
	settingsStore, ok := h.store.(systemSettingsStore)
	if !ok {
		http.Error(w, "System settings store is unavailable", http.StatusServiceUnavailable)
		return
	}
	var req apiv1.UpdateSystemSettingsRequest
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	if req.ApplyToExisting && req.DefaultTenantPolicy == nil {
		http.Error(w, "applyToExisting requires defaultTenantPolicy", http.StatusBadRequest)
		return
	}
	updated, err := settingsStore.UpdateSystemSettings(r.Context(), actorID, identity.SystemSettingsPatch{
		DefaultMaxOwnedNamespaces:   req.DefaultMaxOwnedNamespaces,
		ProvisioningEnabled:         req.ProvisioningEnabled,
		ProvisioningTenantLimit:     req.ProvisioningTenantLimit,
		ProvisioningConcurrentLimit: req.ProvisioningConcurrentLimit,
		DefaultTenantPolicy:         req.DefaultTenantPolicy,
	})
	if err != nil {
		if errors.Is(err, identity.ErrInvalidSetting) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "Unable to update system settings", http.StatusInternalServerError)
		return
	}
	if h.tenantPolicyManager != nil {
		var syncErrs []string
		if req.ProvisioningTenantLimit != nil {
			if err := h.tenantPolicyManager.SyncTenantQuotaLimit(r.Context(), *req.ProvisioningTenantLimit); err != nil {
				slog.Error("failed to sync tenant quota limit", "actorID", actorID, "tenantLimit", *req.ProvisioningTenantLimit, "error", err)
				syncErrs = append(syncErrs, "sync tenant quota limit: "+err.Error())
			}
		}
		if req.DefaultTenantPolicy != nil && req.ApplyToExisting {
			synced, err := h.tenantPolicyManager.SyncDefaultPolicyToExisting(r.Context(), actorID, *req.DefaultTenantPolicy)
			if err != nil {
				slog.Error("failed to sync default tenant policy to existing namespaces", "actorID", actorID, "error", err)
				syncErrs = append(syncErrs, "apply default policy to existing namespaces: "+err.Error())
			} else {
				slog.Info("synced default tenant policy to existing namespaces", "actorID", actorID, "count", synced)
			}
		}
		if len(syncErrs) > 0 {
			http.Error(w, "System settings saved, but failed to "+strings.Join(syncErrs, "; "), http.StatusInternalServerError)
			return
		}
	}
	writeJSON(w, http.StatusOK, systemSettingsToResponse(updated))
}

// UpdateQuota sets or clears a user's owned-namespace quota override.
func (h *IdentityHandlers) UpdateQuota(w http.ResponseWriter, r *http.Request, actorID, targetUserID string) {
	settingsStore, ok := h.store.(systemSettingsStore)
	if !ok {
		http.Error(w, "System settings store is unavailable", http.StatusServiceUnavailable)
		return
	}
	var req apiv1.UpdateUserQuotaRequest
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	updated, err := settingsStore.UpdateUserQuota(r.Context(), actorID, targetUserID, req.MaxOwnedNamespaces)
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrInvalidSetting):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.Is(err, identity.ErrUserNotFound):
			http.NotFound(w, r)
		default:
			http.Error(w, "Unable to update user quota", http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func decodeIdentityRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	return decodeLimitedJSONRequest(w, r, maxIdentityRequestBytes, target)
}

func decodeLimitedJSONRequest(w http.ResponseWriter, r *http.Request, maxBytes int64, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		http.Error(w, "Invalid request payload", http.StatusBadRequest)
		return false
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		http.Error(w, "Invalid request payload", http.StatusBadRequest)
		return false
	}
	return true
}

type platformInstructionsStore interface {
	GetPlatformInstructions(context.Context) (identity.PlatformInstructionsRecord, error)
	SetPlatformInstructions(context.Context, string, string) (identity.PlatformInstructionsRecord, error)
	ResetPlatformInstructions(context.Context, string) error
}

func defaultPlatformInstructionsResponse() apiv1.PlatformInstructionsResponse {
	def := prompts.PlatformInstructions()
	return apiv1.PlatformInstructionsResponse{
		Content:        def,
		IsDefault:      true,
		DefaultContent: def,
		MaxBytes:       prompts.MaxPlatformInstructionsBytes,
	}
}

func platformInstructionsRecordToResponse(rec identity.PlatformInstructionsRecord) apiv1.PlatformInstructionsResponse {
	def := prompts.PlatformInstructions()
	if !rec.HasOverride {
		return apiv1.PlatformInstructionsResponse{
			Content:        def,
			IsDefault:      true,
			DefaultContent: def,
			MaxBytes:       prompts.MaxPlatformInstructionsBytes,
		}
	}
	return apiv1.PlatformInstructionsResponse{
		Content:        rec.Content,
		IsDefault:      false,
		DefaultContent: def,
		UpdatedBy:      rec.UpdatedBy,
		UpdatedAt:      rec.UpdatedAt,
		MaxBytes:       prompts.MaxPlatformInstructionsBytes,
	}
}

// GetPlatformInstructions returns the effective platform instructions and embedded default.
func (h *IdentityHandlers) GetPlatformInstructions(w http.ResponseWriter, r *http.Request) {
	pis, ok := h.store.(platformInstructionsStore)
	if !ok {
		http.Error(w, "Platform instructions store is unavailable", http.StatusServiceUnavailable)
		return
	}
	rec, err := pis.GetPlatformInstructions(r.Context())
	if err != nil {
		http.Error(w, "Unable to load platform instructions", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, platformInstructionsRecordToResponse(rec))
}

// UpdatePlatformInstructions sets or replaces the admin platform instructions override.
func (h *IdentityHandlers) UpdatePlatformInstructions(w http.ResponseWriter, r *http.Request, actorID string) {
	pis, ok := h.store.(platformInstructionsStore)
	if !ok {
		http.Error(w, "Platform instructions store is unavailable", http.StatusServiceUnavailable)
		return
	}
	var req apiv1.UpdatePlatformInstructionsRequest
	if !decodeLimitedJSONRequest(w, r, maxPlatformInstructionsRequestBytes, &req) {
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		http.Error(w, "Platform instructions content must be non-empty", http.StatusBadRequest)
		return
	}
	if !utf8.ValidString(req.Content) {
		http.Error(w, "Platform instructions content must be valid UTF-8", http.StatusBadRequest)
		return
	}
	if len(req.Content) > prompts.MaxPlatformInstructionsBytes {
		http.Error(w, "Platform instructions content exceeds maximum size", http.StatusBadRequest)
		return
	}
	rec, err := pis.SetPlatformInstructions(r.Context(), actorID, req.Content)
	if err != nil {
		if errors.Is(err, identity.ErrInvalidSetting) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		http.Error(w, "Unable to update platform instructions", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, platformInstructionsRecordToResponse(rec))
}

// ResetPlatformInstructions deletes the platform instructions override and restores the embedded default.
func (h *IdentityHandlers) ResetPlatformInstructions(w http.ResponseWriter, r *http.Request, actorID string) {
	pis, ok := h.store.(platformInstructionsStore)
	if !ok {
		http.Error(w, "Platform instructions store is unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := pis.ResetPlatformInstructions(r.Context(), actorID); err != nil {
		http.Error(w, "Unable to reset platform instructions", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, defaultPlatformInstructionsResponse())
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func validNamespace(namespace string) bool {
	return len(namespace) > 0 && len(namespace) <= 63 && dnsSubdomainRegex.MatchString(namespace)
}

func methodNotAllowed(w http.ResponseWriter) {
	http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
}
