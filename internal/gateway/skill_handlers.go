package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type skillStore interface {
	ListSkills(ctx context.Context, namespace string) ([]store.Skill, error)
	GetSkillByName(ctx context.Context, namespace, name string) (*store.Skill, error)
	CreateSkill(ctx context.Context, s store.Skill) (*store.Skill, error)
	UpdateSkill(ctx context.Context, namespace, name string, patch store.SkillPatch) (*store.Skill, error)
	DeleteSkill(ctx context.Context, namespace, name string) error
}

// SkillRouter returns a Chi router for /skills CRUD operations scoped to the active tenant namespace.
func (h *TaskHandlers) SkillRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.ListSkillsHandler)
	r.Post("/", h.CreateSkillHandler)
	r.Get("/{name}", func(w http.ResponseWriter, r *http.Request) {
		h.GetSkillHandler(w, r, chi.URLParam(r, "name"))
	})
	r.Patch("/{name}", func(w http.ResponseWriter, r *http.Request) {
		h.UpdateSkillHandler(w, r, chi.URLParam(r, "name"))
	})
	r.Delete("/{name}", func(w http.ResponseWriter, r *http.Request) {
		h.DeleteSkillHandler(w, r, chi.URLParam(r, "name"))
	})
	return r
}

func skillToResponse(s *store.Skill) apiv1.SkillResponse {
	return apiv1.SkillResponse{
		ID:          s.ID,
		Name:        s.Name,
		Namespace:   s.Namespace,
		Description: s.Description,
		Content:     s.Content,
		Enabled:     s.Enabled,
		CreatedAt:   s.CreatedAt,
		UpdatedAt:   s.UpdatedAt,
	}
}

func (h *TaskHandlers) skillStoreOrError(w http.ResponseWriter) (skillStore, bool) {
	ss, ok := h.store.(skillStore)
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "Skill store unavailable")
		return nil, false
	}
	return ss, true
}

func (h *TaskHandlers) ListSkillsHandler(w http.ResponseWriter, r *http.Request) {
	ss, ok := h.skillStoreOrError(w)
	if !ok {
		return
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	items, err := ss.ListSkills(r.Context(), ns)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	out := apiv1.ListSkillsResponse{Skills: make([]apiv1.SkillResponse, 0, len(items))}
	for i := range items {
		out.Skills = append(out.Skills, skillToResponse(&items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *TaskHandlers) GetSkillHandler(w http.ResponseWriter, r *http.Request, name string) {
	ss, ok := h.skillStoreOrError(w)
	if !ok {
		return
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	item, err := ss.GetSkillByName(r.Context(), ns, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Skill not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, skillToResponse(item))
}

func (h *TaskHandlers) CreateSkillHandler(w http.ResponseWriter, r *http.Request) {
	ss, ok := h.skillStoreOrError(w)
	if !ok {
		return
	}
	var req apiv1.CreateSkillRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		writeJSONError(w, http.StatusBadRequest, "name is required")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	principal, _ := PrincipalFromContext(r.Context())
	created, err := ss.CreateSkill(r.Context(), store.Skill{
		ID:          generateID("skill"),
		Name:        req.Name,
		Namespace:   ns,
		Description: req.Description,
		Content:     req.Content,
		Enabled:     enabled,
		CreatedBy:   principal.ID,
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeJSONError(w, http.StatusConflict, "Skill already exists")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, skillToResponse(created))
}

func (h *TaskHandlers) UpdateSkillHandler(w http.ResponseWriter, r *http.Request, name string) {
	ss, ok := h.skillStoreOrError(w)
	if !ok {
		return
	}
	var req apiv1.UpdateSkillRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	updated, err := ss.UpdateSkill(r.Context(), ns, name, store.SkillPatch{
		Description: req.Description,
		Content:     req.Content,
		Enabled:     req.Enabled,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Skill not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, skillToResponse(updated))
}

func (h *TaskHandlers) DeleteSkillHandler(w http.ResponseWriter, r *http.Request, name string) {
	ss, ok := h.skillStoreOrError(w)
	if !ok {
		return
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	if err := ss.DeleteSkill(r.Context(), ns, name); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Skill not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
