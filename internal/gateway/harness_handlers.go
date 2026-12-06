package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const maxHarnessRequestBytes = 8 << 10

// CustomHarnessConfig controls custom harness registration and hardened execution.
type CustomHarnessConfig struct {
	Enabled              bool
	RegistryAllowlist    []string
	RuntimeClassName     string
	RequirePinnedDigests bool
}

// LoadCustomHarnessConfigFromEnv reads custom harness feature flags and runtime settings from environment variables.
func LoadCustomHarnessConfigFromEnv() CustomHarnessConfig {
	rawEnabled := strings.TrimSpace(os.Getenv("BUDDY_CUSTOM_HARNESSES"))
	enabled := strings.EqualFold(rawEnabled, "true") || rawEnabled == "1"

	var allowlist []string
	for _, entry := range strings.Split(os.Getenv("BUDDY_CUSTOM_HARNESS_REGISTRY_ALLOWLIST"), ",") {
		trimmed := strings.TrimSpace(entry)
		if trimmed != "" {
			allowlist = append(allowlist, trimmed)
		}
	}

	return CustomHarnessConfig{
		Enabled:              enabled,
		RegistryAllowlist:    allowlist,
		RuntimeClassName:     strings.TrimSpace(os.Getenv("BUDDY_CUSTOM_HARNESS_RUNTIME_CLASS")),
		RequirePinnedDigests: agents.RequirePinnedDigestsEnabled(),
	}
}

// HarnessHandlers serves admin harness registry endpoints.
type HarnessHandlers struct {
	store         store.HarnessStore
	custom        CustomHarnessConfig
	imageResolver agents.ImageDigestResolver
	onMutate      func()
}

// NewHarnessHandlers constructs a HarnessHandlers instance.
func NewHarnessHandlers(harnessStore store.HarnessStore) *HarnessHandlers {
	return &HarnessHandlers{
		store:         harnessStore,
		imageResolver: agents.NewRegistryDigestResolver(),
	}
}

// SetCustomConfig configures custom harness feature flags and allowlists.
func (h *HarnessHandlers) SetCustomConfig(cfg CustomHarnessConfig) {
	h.custom = cfg
}

// SetImageResolver overrides the registry digest resolver (primarily for tests).
func (h *HarnessHandlers) SetImageResolver(resolver agents.ImageDigestResolver) {
	h.imageResolver = resolver
}

// SetOnMutate registers a callback invoked after a harness is created, updated, or deleted.
func (h *HarnessHandlers) SetOnMutate(fn func()) {
	h.onMutate = fn
}

type createHarnessRequest struct {
	Name              string   `json:"name"`
	Image             string   `json:"image"`
	Entrypoint        string   `json:"entrypoint,omitempty"`
	Provider          string   `json:"provider,omitempty"`
	RequiresWorkspace *bool    `json:"requiresWorkspace,omitempty"`
	ModelAllowlist    []string `json:"modelAllowlist,omitempty"`
	AllowedNamespaces []string `json:"allowedNamespaces,omitempty"`
	Enabled           *bool    `json:"enabled,omitempty"`
}

type patchHarnessRequest struct {
	Image             *string   `json:"image,omitempty"`
	Entrypoint        *string   `json:"entrypoint,omitempty"`
	Provider          *string   `json:"provider,omitempty"`
	RequiresWorkspace *bool     `json:"requiresWorkspace,omitempty"`
	ModelAllowlist    *[]string `json:"modelAllowlist,omitempty"`
	AllowedNamespaces *[]string `json:"allowedNamespaces,omitempty"`
	Enabled           *bool     `json:"enabled,omitempty"`
}

// ListHarnesses returns all registered harnesses.
func (h *HarnessHandlers) ListHarnesses(w http.ResponseWriter, r *http.Request) {
	items, err := h.store.ListHarnesses(r.Context())
	if err != nil {
		http.Error(w, "Unable to list harnesses", http.StatusInternalServerError)
		return
	}
	if items == nil {
		items = []store.Harness{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// GetHarness returns a single harness by ID.
func (h *HarnessHandlers) GetHarness(w http.ResponseWriter, r *http.Request, id string) {
	item, err := h.store.GetHarness(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Harness not found", http.StatusNotFound)
			return
		}
		http.Error(w, "Unable to get harness", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// CreateHarness registers a new custom harness when custom harnesses are enabled and configured.
func (h *HarnessHandlers) CreateHarness(w http.ResponseWriter, r *http.Request, actorID string) {
	if !h.custom.Enabled {
		http.Error(w, "Custom harnesses are disabled", http.StatusForbidden)
		return
	}
	if len(h.custom.RegistryAllowlist) == 0 || strings.TrimSpace(h.custom.RuntimeClassName) == "" {
		http.Error(w, "Custom harness registry allowlist and runtime class must be configured", http.StatusServiceUnavailable)
		return
	}

	var req createHarnessRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxHarnessRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "Invalid harness create payload", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "Invalid harness create payload", http.StatusBadRequest)
		return
	}

	if err := agents.ValidateName(req.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, isBuiltin := agents.BuiltinHarness(req.Name); isBuiltin {
		http.Error(w, "Harness name conflicts with a built-in harness", http.StatusBadRequest)
		return
	}
	resolvedImage := strings.TrimSpace(req.Image)
	if err := agents.ValidateCustomImageAllowlist(resolvedImage, h.custom.RegistryAllowlist); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !agents.HasPinnedDigest(resolvedImage) && !agents.IsLocalDevImage(resolvedImage) {
		pinned, err := agents.ResolveAndPinImage(r.Context(), h.imageResolver, resolvedImage)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resolvedImage = pinned
	}
	if err := agents.ValidateCustomImage(resolvedImage, h.custom.RegistryAllowlist); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	entrypoint := agents.DefaultEntrypoint
	if req.Entrypoint != "" {
		if err := agents.ValidateEntrypoint(req.Entrypoint); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		entrypoint = req.Entrypoint
	}

	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider != "" && !credentials.IsProviderService(provider) {
		http.Error(w, "Unsupported provider", http.StatusBadRequest)
		return
	}

	if err := agents.ValidateNamespaces(req.AllowedNamespaces); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	requiresWorkspace := true
	if req.RequiresWorkspace != nil {
		requiresWorkspace = *req.RequiresWorkspace
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	created, err := h.store.CreateHarness(r.Context(), actorID, store.Harness{
		ID:                generateID("harness"),
		Name:              req.Name,
		Image:             resolvedImage,
		Entrypoint:        entrypoint,
		Provider:          provider,
		RequiresWorkspace: requiresWorkspace,
		ModelAllowlist:    req.ModelAllowlist,
		AllowedNamespaces: req.AllowedNamespaces,
		Builtin:           false,
		SpecVersion:       agents.SpecVersion,
		Enabled:           enabled,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrInvalidInput):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.Is(err, store.ErrConflict):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			http.Error(w, "Unable to create harness", http.StatusInternalServerError)
		}
		return
	}
	if h.onMutate != nil {
		h.onMutate()
	}
	writeJSON(w, http.StatusCreated, created)
}

// UpdateHarness patches allowed fields on a harness.
func (h *HarnessHandlers) UpdateHarness(w http.ResponseWriter, r *http.Request, actorID, id string) {
	var req patchHarnessRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxHarnessRequestBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "Invalid harness patch payload", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "Invalid harness patch payload", http.StatusBadRequest)
		return
	}

	if req.AllowedNamespaces != nil {
		if err := agents.ValidateNamespaces(*req.AllowedNamespaces); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	if req.Image != nil && h.custom.RequirePinnedDigests {
		trimmed := strings.TrimSpace(*req.Image)
		if trimmed != "" {
			resolved, err := agents.ResolveAndPinImage(r.Context(), h.imageResolver, trimmed)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if err := agents.ValidatePinnedImage(resolved, true); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			req.Image = &resolved
		}
	}

	patch := store.HarnessUpdate{
		Image:             req.Image,
		Entrypoint:        req.Entrypoint,
		Provider:          req.Provider,
		RequiresWorkspace: req.RequiresWorkspace,
		Enabled:           req.Enabled,
	}
	if req.ModelAllowlist != nil {
		patch.HasModelAllowlist = true
		patch.ModelAllowlist = *req.ModelAllowlist
	}
	if req.AllowedNamespaces != nil {
		patch.HasAllowedNamespaces = true
		patch.AllowedNamespaces = *req.AllowedNamespaces
	}

	updated, err := h.store.UpdateHarness(r.Context(), actorID, id, patch)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			http.Error(w, "Harness not found", http.StatusNotFound)
		case errors.Is(err, store.ErrBuiltinHarnessImmutable), errors.Is(err, store.ErrCustomHarnessImmutable), errors.Is(err, store.ErrInvalidInput):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, "Unable to update harness", http.StatusInternalServerError)
		}
		return
	}
	if h.onMutate != nil {
		h.onMutate()
	}
	writeJSON(w, http.StatusOK, updated)
}

// DeleteHarness deletes a non-builtin harness if it is not referenced by profiles or active executions.
func (h *HarnessHandlers) DeleteHarness(w http.ResponseWriter, r *http.Request, actorID, id string) {
	if err := h.store.DeleteHarness(r.Context(), actorID, id); err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			http.Error(w, "Harness not found", http.StatusNotFound)
		case errors.Is(err, store.ErrBuiltinHarnessDeleteForbidden):
			http.Error(w, err.Error(), http.StatusForbidden)
		case errors.Is(err, store.ErrHarnessInUse), errors.Is(err, store.ErrConflict):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			http.Error(w, "Unable to delete harness", http.StatusInternalServerError)
		}
		return
	}
	if h.onMutate != nil {
		h.onMutate()
	}
	w.WriteHeader(http.StatusNoContent)
}
