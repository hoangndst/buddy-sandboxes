package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/agents/prompts"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const msgInternalServerError = "Internal server error"

// AgentRouter returns a Chi router for /agents operations.
func (h *TaskHandlers) AgentRouter() chi.Router {
	r := chi.NewRouter()
	r.Post("/", h.CreateAgentHandler)
	r.Get("/", h.ListAgentsHandler)
	r.Route("/{id}", func(agent chi.Router) {
		agent.Get("/", func(w http.ResponseWriter, r *http.Request) {
			h.GetAgentHandler(w, r, chi.URLParam(r, "id"))
		})
		agent.Patch("/", func(w http.ResponseWriter, r *http.Request) {
			h.UpdateAgentHandler(w, r, chi.URLParam(r, "id"))
		})
		agent.Delete("/", func(w http.ResponseWriter, r *http.Request) {
			h.DeleteAgentHandler(w, r, chi.URLParam(r, "id"))
		})
		agent.Get("/memories", func(w http.ResponseWriter, r *http.Request) {
			h.ListAgentMemoriesHandler(w, r, chi.URLParam(r, "id"))
		})
		agent.Put("/memories", func(w http.ResponseWriter, r *http.Request) {
			h.PutAgentMemoryHandler(w, r, chi.URLParam(r, "id"))
		})
		agent.Delete("/memories/{key}", func(w http.ResponseWriter, r *http.Request) {
			h.DeleteAgentMemoryHandler(w, r, chi.URLParam(r, "id"), chi.URLParam(r, "key"))
		})
		agent.Get("/skills", func(w http.ResponseWriter, r *http.Request) {
			h.ListAgentSkillsHandler(w, r, chi.URLParam(r, "id"))
		})
		agent.Put("/skills/{skillId}", func(w http.ResponseWriter, r *http.Request) {
			h.BindAgentSkillHandler(w, r, chi.URLParam(r, "id"), chi.URLParam(r, "skillId"))
		})
		agent.Delete("/skills/{skillId}", func(w http.ResponseWriter, r *http.Request) {
			h.UnbindAgentSkillHandler(w, r, chi.URLParam(r, "id"), chi.URLParam(r, "skillId"))
		})
	})
	return r
}

func (h *TaskHandlers) validateHarnessForAgent(r *http.Request, harnessID, ownerKind, ownerNamespace string) (string, int, string) {
	hid := agents.CanonicalHarnessID(harnessID)
	if hid == "" {
		return "", http.StatusBadRequest, "harnessId is required"
	}
	if !agents.IsSupportedAgentHarness(hid) && !h.customHarnesses.Enabled {
		return "", http.StatusBadRequest, fmt.Sprintf(
			"Harness %q is not a supported agent harness (supported: codex, claude-code, opencode, hermes, antigravity)",
			hid,
		)
	}
	if h.harnesses == nil {
		return hid, 0, ""
	}
	harness, err := h.harnesses.GetHarness(r.Context(), hid)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", http.StatusBadRequest, fmt.Sprintf("Harness %q not found", hid)
		}
		return "", http.StatusInternalServerError, msgInternalServerError
	}
	if !harness.Enabled {
		return "", http.StatusBadRequest, fmt.Sprintf("Harness %q is disabled", harness.ID)
	}
	if !harness.Builtin && !h.customHarnesses.Enabled {
		return "", http.StatusForbidden, msgCustomHarnessesDisabled
	}
	if len(harness.AllowedNamespaces) > 0 && ownerKind != agents.OwnerKindPlatform && !slices.Contains(harness.AllowedNamespaces, ownerNamespace) {
		return "", http.StatusForbidden, fmt.Sprintf("Harness %q is not allowed in namespace %q", harness.ID, ownerNamespace)
	}
	if h.customHarnesses.RequirePinnedDigests {
		resolved := agents.ResolveHarness(&agents.HarnessSpec{
			ID:      harness.ID,
			Image:   harness.Image,
			Builtin: harness.Builtin,
		})
		if err := agents.ValidatePinnedImage(resolved.Image, true); err != nil {
			return "", http.StatusBadRequest, fmt.Sprintf("Harness %q image failed digest pinning check: %v", harness.ID, err)
		}
	}
	return harness.ID, 0, ""
}

func (h *TaskHandlers) resolveHarnessSpec(ctx context.Context, harnessID string) agents.HarnessSpec {
	var spec agents.HarnessSpec
	if builtinSpec, ok := agents.BuiltinHarness(harnessID); ok && builtinSpec != nil {
		spec = *builtinSpec
	}
	if h.harnesses != nil {
		if stored, hErr := h.harnesses.GetHarness(ctx, harnessID); hErr == nil {
			if resolved := agents.ResolveHarness(&agents.HarnessSpec{
				ID:       stored.ID,
				Name:     stored.Name,
				Image:    stored.Image,
				Provider: stored.Provider,
				Builtin:  stored.Builtin,
			}); resolved != nil {
				spec = *resolved
			}
		}
	}
	return spec
}

func (h *TaskHandlers) validateCredentialForHarness(
	ctx context.Context,
	principal identity.Principal,
	lookupNS string,
	harnessID string,
	credentialID string,
) (int, string) {
	if h.credentials == nil {
		return http.StatusServiceUnavailable, "Provider credential store is unavailable"
	}
	meta, err := h.credentials.GetByIDInNamespace(ctx, credentialID, principal.ID, lookupNS, "")
	if err != nil {
		return http.StatusBadRequest, "Referenced credential was not found or is not accessible"
	}
	desc, ok := credentials.LookupService(meta.Service)
	if !ok || desc.Kind != credentials.ServiceKindProvider {
		return http.StatusBadRequest, fmt.Sprintf("Credential %q is not a provider credential", credentialID)
	}
	if meta.Scope != credentials.ScopeNamespace {
		return http.StatusBadRequest, "Agents and tasks require a namespace-scoped credential"
	}
	spec := h.resolveHarnessSpec(ctx, harnessID)
	if err := agents.ValidateHarnessProvider(spec, meta.Service); err != nil {
		return http.StatusBadRequest, err.Error()
	}
	return 0, ""
}

// CreateAgentHandler creates a new agent configuration.
func (h *TaskHandlers) CreateAgentHandler(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	if ns == "" && principal.Role != roleAdmin {
		http.Error(w, "Forbidden: no active namespace", http.StatusForbidden)
		return
	}

	var req apiv1.CreateAgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Invalid agent payload: %v", err), http.StatusBadRequest)
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.ModelName = strings.TrimSpace(req.ModelName)
	if req.Name == "" || strings.TrimSpace(req.HarnessID) == "" {
		http.Error(w, "name and harnessId are required", http.StatusBadRequest)
		return
	}
	if req.ModelName != "" {
		if err := credentials.ValidateModelName(req.ModelName); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if err := validateAgentTextFields(req.Identity, req.SystemPrompt); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	ownerKind := agents.NormalizeOwnerKind(req.OwnerKind)
	if !agents.IsValidOwnerKind(ownerKind) {
		http.Error(w, fmt.Sprintf("Invalid ownerKind %q", req.OwnerKind), http.StatusBadRequest)
		return
	}

	ownerNamespace := strings.TrimSpace(req.OwnerNamespace)
	if ownerKind == agents.OwnerKindNamespace && (ownerNamespace == "" || principal.Role != roleAdmin) {
		ownerNamespace = ns
	}

	candidate := &store.Agent{
		OwnerKind:      ownerKind,
		OwnerNamespace: ownerNamespace,
	}
	nsRole := effectiveNamespaceRole(r.Context(), principal, ns)
	if !agents.CanManageAgentWithRole(principal, ns, nsRole, candidate) {
		http.Error(w, "Forbidden: cannot create agent with requested ownership", http.StatusForbidden)
		return
	}

	harnessID, status, errMsg := h.validateHarnessForAgent(r, req.HarnessID, ownerKind, ownerNamespace)
	if status != 0 {
		http.Error(w, errMsg, status)
		return
	}

	agentID := strings.TrimSpace(req.ID)
	if agentID == "" {
		agentID = generateID("agent")
	}

	enabled, maxSteps, timeout, verifyTimeout := applyCreateAgentDefaults(req)

	var credID *string
	if req.CredentialID != nil && strings.TrimSpace(*req.CredentialID) != "" {
		if ownerKind == agents.OwnerKindPlatform {
			http.Error(w, "Platform agents cannot bind a credentialId", http.StatusBadRequest)
			return
		}
		trimmed := strings.TrimSpace(*req.CredentialID)
		if status, errMsg := h.validateCredentialForHarness(r.Context(), principal, ownerNamespace, harnessID, trimmed); status != 0 {
			http.Error(w, errMsg, status)
			return
		}
		credID = &trimmed
	}

	agent := &store.Agent{
		ID:                         agentID,
		Name:                       req.Name,
		Description:                req.Description,
		HarnessType:                harnessID,
		HarnessID:                  &harnessID,
		OwnerKind:                  ownerKind,
		OwnerNamespace:             ownerNamespace,
		CredentialID:               credID,
		Enabled:                    enabled,
		ModelName:                  req.ModelName,
		Identity:                   req.Identity,
		SystemPrompt:               req.SystemPrompt,
		VerificationCommand:        req.VerificationCommand,
		MaxSteps:                   maxSteps,
		TimeoutSeconds:             timeout,
		VerificationTimeoutSeconds: verifyTimeout,
		CreatedBy:                  principal.ID,
		UpdatedBy:                  principal.ID,
	}

	if err := h.store.CreateAgent(r.Context(), agent); err != nil {
		switch {
		case errors.Is(err, store.ErrConflict):
			http.Error(w, err.Error(), http.StatusConflict)
		case errors.Is(err, store.ErrInvalidInput):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, fmt.Sprintf("Create agent: %v", err), http.StatusInternalServerError)
		}
		return
	}

	SetAuditResource(r.Context(), agent.ID, agent.Name)
	writeJSON(w, http.StatusCreated, agentToResponse(agent))
}

// GetAgentHandler retrieves a single agent by ID if visible to the caller.
func (h *TaskHandlers) GetAgentHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, _ := PrincipalFromContext(r.Context())
	ns, _ := TenantNamespaceFromContext(r.Context())

	type agentInNamespaceGetter interface {
		GetAgentInNamespace(context.Context, string, string) (*store.Agent, error)
	}
	var (
		agent *store.Agent
		err   error
	)
	if getter, ok := h.store.(agentInNamespaceGetter); ok {
		scopeNS := ns
		if principal.Role == roleAdmin {
			scopeNS = ""
		}
		agent, err = getter.GetAgentInNamespace(r.Context(), id, scopeNS)
	} else {
		agent, err = h.store.GetAgent(r.Context(), id)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Agent not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Get agent: %v", err), http.StatusInternalServerError)
		return
	}

	if !agents.CanViewAgent(principal, ns, agent) {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}

	writeJSON(w, http.StatusOK, agentToResponse(agent))
}

type listAgentsQuery struct {
	search        string
	enabledFilter *bool
	limit         int
	offset        int
	namespace     string
}

func parseListAgentsQuery(r *http.Request) (listAgentsQuery, error) {
	q := r.URL.Query()
	search, err := parseSearchQuery(q.Get("q"))
	if err != nil {
		return listAgentsQuery{}, err
	}
	enabledFilter, err := parseAgentStatusFilter(q.Get("status"))
	if err != nil {
		return listAgentsQuery{}, err
	}
	limit := 0
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			return listAgentsQuery{}, fmt.Errorf("limit must be between 1 and 100")
		}
		limit = n
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return listAgentsQuery{}, fmt.Errorf("offset must be a non-negative integer")
		}
		offset = n
	}
	return listAgentsQuery{
		search:        search,
		enabledFilter: enabledFilter,
		limit:         limit,
		offset:        offset,
		namespace:     strings.TrimSpace(q.Get("namespace")),
	}, nil
}

func agentMatchesSearch(a *store.Agent, searchLower string) bool {
	if searchLower == "" {
		return true
	}
	hid := a.HarnessType
	if a.HarnessID != nil && *a.HarnessID != "" {
		hid = *a.HarnessID
	}
	return strings.Contains(strings.ToLower(a.ID), searchLower) ||
		strings.Contains(strings.ToLower(a.Name), searchLower) ||
		strings.Contains(strings.ToLower(a.Description), searchLower) ||
		strings.Contains(strings.ToLower(hid), searchLower) ||
		strings.Contains(strings.ToLower(a.ModelName), searchLower)
}

func buildAgentFilter(principal identity.Principal, ns string, params listAgentsQuery) store.AgentFilter {
	filter := store.AgentFilter{
		Enabled: params.enabledFilter,
		Search:  params.search,
		Limit:   params.limit,
		Offset:  params.offset,
	}
	if principal.Role == roleAdmin {
		filter.Namespace = params.namespace
		return filter
	}
	effNS := strings.TrimSpace(ns)
	if effNS == "" {
		effNS = strings.TrimSpace(principal.Namespace)
	}
	filter.OwnerNamespace = effNS
	filter.IncludePlatformGlobal = true
	return filter
}

// ListAgentsHandler returns all agents visible to the caller.
func (h *TaskHandlers) ListAgentsHandler(w http.ResponseWriter, r *http.Request) {
	principal, _ := PrincipalFromContext(r.Context())
	ns, _ := TenantNamespaceFromContext(r.Context())

	params, err := parseListAgentsQuery(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if filteredStore, ok := h.store.(interface {
		ListAgentsFiltered(context.Context, store.AgentFilter) ([]store.Agent, error)
		CountAgentsFiltered(context.Context, store.AgentFilter) (int, error)
	}); ok {
		filter := buildAgentFilter(principal, ns, params)
		rows, err := filteredStore.ListAgentsFiltered(r.Context(), filter)
		if err != nil {
			http.Error(w, fmt.Sprintf("List agents: %v", err), http.StatusInternalServerError)
			return
		}
		total, err := filteredStore.CountAgentsFiltered(r.Context(), filter)
		if err != nil {
			http.Error(w, fmt.Sprintf("Count agents: %v", err), http.StatusInternalServerError)
			return
		}
		items := make([]apiv1.AgentResponse, 0, len(rows))
		for i := range rows {
			items = append(items, agentToResponse(&rows[i]))
		}
		writeJSON(w, http.StatusOK, apiv1.ListAgentsResponse{Agents: items, Total: &total})
		return
	}

	all, err := h.store.ListAgents(r.Context())
	if err != nil {
		http.Error(w, fmt.Sprintf("List agents: %v", err), http.StatusInternalServerError)
		return
	}

	searchLower := strings.ToLower(params.search)
	matchedRows := make([]*store.Agent, 0, len(all))
	for i := range all {
		a := &all[i]
		if !agents.CanViewAgent(principal, ns, a) {
			continue
		}
		if principal.Role == roleAdmin && params.namespace != "" && a.OwnerNamespace != params.namespace {
			continue
		}
		if params.enabledFilter != nil && a.Enabled != *params.enabledFilter {
			continue
		}
		if !agentMatchesSearch(a, searchLower) {
			continue
		}
		matchedRows = append(matchedRows, a)
	}
	slices.SortFunc(matchedRows, func(a, b *store.Agent) int {
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		if a.CreatedAt.Before(b.CreatedAt) {
			return 1
		}
		return strings.Compare(b.ID, a.ID)
	})
	matched := make([]apiv1.AgentResponse, 0, len(matchedRows))
	for _, a := range matchedRows {
		matched = append(matched, agentToResponse(a))
	}

	total := len(matched)
	if params.offset >= len(matched) {
		matched = []apiv1.AgentResponse{}
	} else {
		matched = matched[params.offset:]
		if params.limit > 0 && len(matched) > params.limit {
			matched = matched[:params.limit]
		}
	}

	writeJSON(w, http.StatusOK, apiv1.ListAgentsResponse{Agents: matched, Total: &total})
}

// UpdateAgentHandler applies a partial update to an agent.
func (h *TaskHandlers) UpdateAgentHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	ns, _ := TenantNamespaceFromContext(r.Context())

	existing, err := h.store.GetAgent(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Agent not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Get agent: %v", err), http.StatusInternalServerError)
		return
	}

	if !agents.CanViewAgent(principal, ns, existing) {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}
	nsRole := effectiveNamespaceRole(r.Context(), principal, ns)
	if !agents.CanManageAgentWithRole(principal, ns, nsRole, existing) {
		http.Error(w, "Forbidden: cannot manage agent", http.StatusForbidden)
		return
	}

	var req apiv1.UpdateAgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Invalid agent update payload: %v", err), http.StatusBadRequest)
		return
	}

	patch := store.AgentUpdate{
		Name:                       req.Name,
		Description:                req.Description,
		CredentialID:               req.CredentialID,
		ModelName:                  req.ModelName,
		Identity:                   req.Identity,
		SystemPrompt:               req.SystemPrompt,
		VerificationCommand:        req.VerificationCommand,
		MaxSteps:                   req.MaxSteps,
		TimeoutSeconds:             req.TimeoutSeconds,
		VerificationTimeoutSeconds: req.VerificationTimeoutSeconds,
		Enabled:                    req.Enabled,
	}
	if req.Identity != nil {
		if err := validateAgentTextField("identity", *req.Identity, store.MaxAgentIdentityBytes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if req.SystemPrompt != nil {
		if err := validateAgentTextField("systemPrompt", *req.SystemPrompt, prompts.MaxAgentSoulBytes); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	effectiveHarnessID := agents.CanonicalHarnessID(existing.HarnessType)
	if existing.HarnessID != nil && strings.TrimSpace(*existing.HarnessID) != "" {
		effectiveHarnessID = strings.TrimSpace(*existing.HarnessID)
	}
	if req.HarnessID != nil {
		hid, status, errMsg := h.validateHarnessForAgent(r, *req.HarnessID, existing.OwnerKind, existing.OwnerNamespace)
		if status != 0 {
			http.Error(w, errMsg, status)
			return
		}
		patch.HarnessID = &hid
		effectiveHarnessID = hid
	}

	var credToValidate string
	if req.CredentialID != nil {
		credToValidate = strings.TrimSpace(*req.CredentialID)
	} else if req.HarnessID != nil && existing.CredentialID != nil {
		credToValidate = strings.TrimSpace(*existing.CredentialID)
	}
	if credToValidate != "" {
		if existing.OwnerKind == agents.OwnerKindPlatform {
			http.Error(w, "Platform agents cannot bind a credentialId", http.StatusBadRequest)
			return
		}
		if status, errMsg := h.validateCredentialForHarness(r.Context(), principal, existing.OwnerNamespace, effectiveHarnessID, credToValidate); status != 0 {
			http.Error(w, errMsg, status)
			return
		}
	}
	if req.ModelName != nil && strings.TrimSpace(*req.ModelName) != "" {
		if err := credentials.ValidateModelName(strings.TrimSpace(*req.ModelName)); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	if principal.ID != "" {
		patch.UpdatedBy = &principal.ID
	}
	updated, err := h.store.UpdateAgent(r.Context(), id, patch)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			http.Error(w, "Agent not found", http.StatusNotFound)
		case errors.Is(err, store.ErrInvalidInput):
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			http.Error(w, fmt.Sprintf("Update agent: %v", err), http.StatusInternalServerError)
		}
		return
	}

	SetAuditResource(r.Context(), updated.ID, updated.Name)
	writeJSON(w, http.StatusOK, agentToResponse(updated))
}

// DeleteAgentHandler deletes an unreferenced agent or soft-disables an agent referenced by tasks.
func (h *TaskHandlers) DeleteAgentHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	ns, _ := TenantNamespaceFromContext(r.Context())

	existing, err := h.store.GetAgent(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Agent not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Get agent: %v", err), http.StatusInternalServerError)
		return
	}

	if !agents.CanViewAgent(principal, ns, existing) {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}
	nsRole := effectiveNamespaceRole(r.Context(), principal, ns)
	if !agents.CanManageAgentWithRole(principal, ns, nsRole, existing) {
		http.Error(w, "Forbidden: cannot manage agent", http.StatusForbidden)
		return
	}

	type agentDeleterWithResult interface {
		DeleteAgentWithResult(ctx context.Context, id string) (*store.AgentDeleteResult, error)
	}
	if dr, ok := h.store.(agentDeleterWithResult); ok {
		res, err := dr.DeleteAgentWithResult(r.Context(), id)
		if err != nil {
			if errors.Is(err, store.ErrAgentHasActiveTasks) {
				http.Error(w, "Conflict: cannot delete agent while tasks are active", http.StatusConflict)
				return
			}
			if errors.Is(err, store.ErrNotFound) {
				http.Error(w, "Agent not found", http.StatusNotFound)
				return
			}
			slog.Error("delete agent failed", "agent_id", id, "err", err)
			http.Error(w, msgInternalServerError, http.StatusInternalServerError)
			return
		}
		warmDeleted := 0
		if h.dispatcher != nil && h.dispatcher.client != nil {
			for _, sbx := range res.WarmSandboxes {
				if sbx.Namespace == "" || sbx.Name == "" {
					continue
				}
				delErr := h.dispatcher.client.Delete(r.Context(), &sandboxesv1alpha1.Sandbox{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: sbx.Namespace,
						Name:      sbx.Name,
					},
				})
				if delErr == nil {
					warmDeleted++
				} else if !apierrors.IsNotFound(delErr) {
					slog.Warn("failed to delete warm sandbox for deleted agent",
						"agent_id", id,
						"namespace", sbx.Namespace,
						"sandbox", sbx.Name,
						"err", delErr,
					)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":               res.Status,
			"reason":               res.Reason,
			"suspendedSchedules":   res.SuspendedSchedules,
			"warmSandboxesDeleted": warmDeleted,
		})
		return
	}

	if err := h.store.DeleteAgent(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrAgentHasActiveTasks) {
			http.Error(w, "Conflict: cannot delete agent while tasks are active", http.StatusConflict)
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Agent not found", http.StatusNotFound)
			return
		}
		slog.Error("delete agent failed", "agent_id", id, "err", err)
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "deleted",
	})
}

func agentToResponse(a *store.Agent) apiv1.AgentResponse {
	harnessID := a.HarnessType
	if a.HarnessID != nil && *a.HarnessID != "" {
		harnessID = *a.HarnessID
	}
	return apiv1.AgentResponse{
		ID:                         a.ID,
		Name:                       a.Name,
		Description:                a.Description,
		HarnessID:                  harnessID,
		OwnerKind:                  a.OwnerKind,
		OwnerNamespace:             a.OwnerNamespace,
		CredentialID:               a.CredentialID,
		CredentialName:             a.CredentialName,
		CredentialService:          a.CredentialService,
		Enabled:                    a.Enabled,
		ModelName:                  a.ModelName,
		Identity:                   a.Identity,
		SystemPrompt:               a.SystemPrompt,
		VerificationCommand:        a.VerificationCommand,
		MaxSteps:                   a.MaxSteps,
		TimeoutSeconds:             a.TimeoutSeconds,
		VerificationTimeoutSeconds: a.VerificationTimeoutSeconds,
		ThreadCount:                a.ThreadCount,
		TaskCount:                  a.TaskCount,
		LastActiveAt:               a.LastActiveAt,
		CreatedAt:                  a.CreatedAt,
		UpdatedAt:                  a.UpdatedAt,
		Attribution: apiv1.Attribution{
			CreatedBy:            a.CreatedBy,
			CreatedByDisplayName: a.CreatedByDisplayName,
			UpdatedBy:            a.UpdatedBy,
			UpdatedByDisplayName: a.UpdatedByDisplayName,
		},
	}
}

func validateAgentTextField(name, value string, maxBytes int) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s must be valid UTF-8", name)
	}
	if len(value) > maxBytes {
		return fmt.Errorf("%s exceeds %d bytes", name, maxBytes)
	}
	return nil
}

func validateAgentTextFields(identityText, systemPrompt string) error {
	if err := validateAgentTextField("identity", identityText, store.MaxAgentIdentityBytes); err != nil {
		return err
	}
	return validateAgentTextField("systemPrompt", systemPrompt, prompts.MaxAgentSoulBytes)
}

func applyCreateAgentDefaults(req apiv1.CreateAgentRequest) (enabled bool, maxSteps, timeout, verifyTimeout int) {
	enabled = true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	maxSteps = 30
	if req.MaxSteps != nil && *req.MaxSteps > 0 {
		maxSteps = *req.MaxSteps
	}
	timeout = 3600
	if req.TimeoutSeconds != nil && *req.TimeoutSeconds > 0 {
		timeout = *req.TimeoutSeconds
	}
	verifyTimeout = 300
	if req.VerificationTimeoutSeconds != nil && *req.VerificationTimeoutSeconds > 0 {
		verifyTimeout = *req.VerificationTimeoutSeconds
	}
	return enabled, maxSteps, timeout, verifyTimeout
}
