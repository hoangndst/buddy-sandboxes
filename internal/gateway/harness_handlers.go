package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const maxHarnessRequestBytes = 8 << 10

// HarnessHandlers serves admin harness registry endpoints.
type HarnessHandlers struct {
	store store.HarnessStore
}

// NewHarnessHandlers constructs a HarnessHandlers instance.
func NewHarnessHandlers(harnessStore store.HarnessStore) *HarnessHandlers {
	return &HarnessHandlers{store: harnessStore}
}

type patchHarnessRequest struct {
	Image             *string   `json:"image,omitempty"`
	Entrypoint        *string   `json:"entrypoint,omitempty"`
	Provider          *string   `json:"provider,omitempty"`
	RequiresWorkspace *bool     `json:"requiresWorkspace,omitempty"`
	ModelAllowlist    *[]string `json:"modelAllowlist,omitempty"`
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

	updated, err := h.store.UpdateHarness(r.Context(), actorID, id, patch)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			http.Error(w, "Harness not found", http.StatusNotFound)
		case errors.Is(err, store.ErrBuiltinHarnessImmutable), errors.Is(err, store.ErrInvalidInput):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, "Unable to update harness", http.StatusInternalServerError)
		}
		return
	}
	writeJSON(w, http.StatusOK, updated)
}
