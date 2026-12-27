package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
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

type scopedSkillStore interface {
	GetSkillByID(ctx context.Context, namespace, id string) (*store.Skill, error)
	ListAgentSkills(ctx context.Context, namespace, agentID string) ([]store.Skill, error)
	BindAgentSkill(ctx context.Context, namespace, agentID, skillID, createdBy string) error
	UnbindAgentSkill(ctx context.Context, namespace, agentID, skillID string) error
	ListScopedSkills(ctx context.Context, namespace, agentID string, connectorSlugs []string) ([]store.Skill, error)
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
	connSlug := ""
	if s.ConnectorSlug != nil {
		connSlug = *s.ConnectorSlug
	}
	sourceType := s.SourceType
	if sourceType == "" {
		sourceType = "inline"
	}
	return apiv1.SkillResponse{
		ID:                  s.ID,
		Name:                s.Name,
		Namespace:           s.Namespace,
		Description:         s.Description,
		Content:             s.Content,
		Enabled:             s.Enabled,
		SourceType:          sourceType,
		ConnectorSlug:       connSlug,
		DefaultForNamespace: s.DefaultForNamespace,
		SourceRepo:          s.SourceRepo,
		PinnedCommitSHA:     s.PinnedCommitSHA,
		Subpath:             s.Subpath,
		CreatedAt:           s.CreatedAt,
		UpdatedAt:           s.UpdatedAt,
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

func (h *TaskHandlers) scopedSkillStoreOrError(w http.ResponseWriter) (scopedSkillStore, bool) {
	ss, ok := h.store.(scopedSkillStore)
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "Scoped skill store unavailable")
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
	defaultForNS := false
	if req.DefaultForNamespace != nil {
		defaultForNS = *req.DefaultForNamespace
	}
	var connSlug *string
	if cs := strings.TrimSpace(req.ConnectorSlug); cs != "" {
		connSlug = &cs
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	principal, _ := PrincipalFromContext(r.Context())
	created, err := ss.CreateSkill(r.Context(), store.Skill{
		ID:                  generateID("skill"),
		Name:                req.Name,
		Namespace:           ns,
		Description:         req.Description,
		Content:             req.Content,
		Enabled:             enabled,
		SourceType:          "inline",
		ConnectorSlug:       connSlug,
		DefaultForNamespace: defaultForNS,
		CreatedBy:           principal.ID,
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
	patch := store.SkillPatch{
		Description:         req.Description,
		Content:             req.Content,
		Enabled:             req.Enabled,
		DefaultForNamespace: req.DefaultForNamespace,
	}
	if req.ConnectorSlug != nil {
		trimmed := strings.TrimSpace(*req.ConnectorSlug)
		if trimmed == "" {
			patch.ClearConnectorSlug = true
		} else {
			patch.ConnectorSlug = &trimmed
		}
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	updated, err := ss.UpdateSkill(r.Context(), ns, name, patch)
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

func (h *TaskHandlers) authorizeAgentSkillAccess(w http.ResponseWriter, r *http.Request, agentID string, requireManage bool) (string, string, bool) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
		return "", "", false
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	agent, err := h.store.GetAgent(r.Context(), agentID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Agent not found")
			return "", "", false
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return "", "", false
	}
	if agent.OwnerNamespace != ns && agent.OwnerKind != agents.OwnerKindPlatform {
		writeJSONError(w, http.StatusNotFound, "Agent not found")
		return "", "", false
	}
	if requireManage {
		nsRole := effectiveNamespaceRole(r.Context(), principal, ns)
		if !isNamespaceAdminOrOwner(principal, nsRole) {
			writeJSONError(w, http.StatusForbidden, "Forbidden: namespace admin or owner required")
			return "", "", false
		}
	}
	return ns, principal.ID, true
}

func isNamespaceAdminOrOwner(p identity.Principal, nsRole string) bool {
	if p.Role == identity.RoleAdmin {
		return true
	}
	role := strings.ToLower(strings.TrimSpace(nsRole))
	return role == identity.NamespaceRoleOwner || role == identity.NamespaceRoleAdmin
}

// ListAgentSkillsHandler handles GET /api/v1/agents/{agentId}/skills.
func (h *TaskHandlers) ListAgentSkillsHandler(w http.ResponseWriter, r *http.Request, agentID string) {
	ss, ok := h.scopedSkillStoreOrError(w)
	if !ok {
		return
	}
	ns, _, ok := h.authorizeAgentSkillAccess(w, r, agentID, false)
	if !ok {
		return
	}
	items, err := ss.ListAgentSkills(r.Context(), ns, agentID)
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

// BindAgentSkillHandler handles PUT /api/v1/agents/{agentId}/skills/{skillId}.
func (h *TaskHandlers) BindAgentSkillHandler(w http.ResponseWriter, r *http.Request, agentID, skillID string) {
	ss, ok := h.scopedSkillStoreOrError(w)
	if !ok {
		return
	}
	ns, actorID, ok := h.authorizeAgentSkillAccess(w, r, agentID, true)
	if !ok {
		return
	}
	skillID = strings.TrimSpace(skillID)
	if skillID == "" {
		writeJSONError(w, http.StatusBadRequest, "skillId is required")
		return
	}
	if _, err := ss.GetSkillByID(r.Context(), ns, skillID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Skill not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	if err := ss.BindAgentSkill(r.Context(), ns, agentID, skillID, actorID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Skill or agent not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// UnbindAgentSkillHandler handles DELETE /api/v1/agents/{agentId}/skills/{skillId}.
func (h *TaskHandlers) UnbindAgentSkillHandler(w http.ResponseWriter, r *http.Request, agentID, skillID string) {
	ss, ok := h.scopedSkillStoreOrError(w)
	if !ok {
		return
	}
	ns, _, ok := h.authorizeAgentSkillAccess(w, r, agentID, true)
	if !ok {
		return
	}
	if err := ss.UnbindAgentSkill(r.Context(), ns, agentID, strings.TrimSpace(skillID)); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Agent skill binding not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
