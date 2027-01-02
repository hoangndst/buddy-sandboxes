package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ThreadStore persists and retrieves multi-turn agent threads.
type ThreadStore interface {
	CreateThread(ctx context.Context, th *store.Thread) (*store.Thread, error)
	GetThread(ctx context.Context, id string) (*store.Thread, error)
	ListThreads(ctx context.Context, filter store.ThreadFilter) ([]store.Thread, int, error)
	UpdateThread(ctx context.Context, id string, title, status *string) (*store.Thread, error)
	DeleteThread(ctx context.Context, id string) error
	ListThreadTurns(ctx context.Context, threadID string, limit int) ([]store.ThreadTurn, error)
}

// AgentMemoryAPIStore manages persistent agent memories exposed via the REST API.
type AgentMemoryAPIStore interface {
	ListAgentMemoriesForAPI(ctx context.Context, agentID, namespace, workspaceName string, globalOnly bool, limit int) ([]store.AgentMemory, error)
	PutAgentMemory(ctx context.Context, agentID, namespace, workspaceName, key, content string) (*store.AgentMemory, error)
	DeleteAgentMemory(ctx context.Context, agentID, namespace, workspaceName, key string) error
}

// ThreadRouter returns a Chi router for /threads operations.
func (h *TaskHandlers) ThreadRouter() chi.Router {
	r := chi.NewRouter()
	r.Post("/", h.CreateThreadHandler)
	r.Get("/", h.ListThreadsHandler)
	r.Route("/{id}", func(th chi.Router) {
		th.Get("/", func(w http.ResponseWriter, r *http.Request) {
			h.GetThreadHandler(w, r, chi.URLParam(r, "id"))
		})
		th.Patch("/", func(w http.ResponseWriter, r *http.Request) {
			h.UpdateThreadHandler(w, r, chi.URLParam(r, "id"))
		})
		th.Delete("/", func(w http.ResponseWriter, r *http.Request) {
			h.DeleteThreadHandler(w, r, chi.URLParam(r, "id"))
		})
	})
	return r
}

func (h *TaskHandlers) threadStore() (ThreadStore, bool) {
	ts, ok := h.store.(ThreadStore)
	return ts, ok
}

func (h *TaskHandlers) memoryAPIStore() (AgentMemoryAPIStore, bool) {
	ms, ok := h.store.(AgentMemoryAPIStore)
	return ms, ok
}

func canAccessThread(principal identity.Principal, canManageNS bool, th *store.Thread) bool {
	if canManageNS || principal.Role == roleAdmin {
		return true
	}
	return th.UserID != nil && *th.UserID == principal.ID
}

func (h *TaskHandlers) requirePrincipal(w http.ResponseWriter, r *http.Request) (identity.Principal, string, bool) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok || principal.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return identity.Principal{}, "", false
	}
	ns, _ := TenantNamespaceFromContext(r.Context())
	if ns == "" && principal.Role != roleAdmin {
		http.Error(w, "Forbidden: no active namespace", http.StatusForbidden)
		return identity.Principal{}, "", false
	}
	return principal, ns, true
}

func parsePagination(q map[string][]string, defaultLimit, maxLimit int) (int, int) {
	limit := defaultLimit
	offset := 0
	if vals := q["limit"]; len(vals) > 0 && vals[0] != "" {
		if l, err := strconv.Atoi(vals[0]); err == nil && l > 0 && l <= maxLimit {
			limit = l
		}
	}
	if vals := q["offset"]; len(vals) > 0 && vals[0] != "" {
		if o, err := strconv.Atoi(vals[0]); err == nil && o >= 0 {
			offset = o
		}
	}
	return limit, offset
}

// CreateThreadHandler handles POST /api/v1/threads.
func (h *TaskHandlers) CreateThreadHandler(w http.ResponseWriter, r *http.Request) {
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	ts, ok := h.threadStore()
	if !ok {
		http.Error(w, "Thread store not configured", http.StatusServiceUnavailable)
		return
	}

	var req apiv1.CreateThreadRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Invalid JSON: %v", err), http.StatusBadRequest)
		return
	}
	if req.Namespace != "" && req.Namespace != ns {
		if principal.Role != roleAdmin {
			http.Error(w, "Forbidden: cannot target different namespace", http.StatusForbidden)
			return
		}
		ns = req.Namespace
	}
	req.Title = strings.TrimSpace(req.Title)
	if len(req.Title) > 120 {
		http.Error(w, "title exceeds 120 characters", http.StatusBadRequest)
		return
	}
	req.WorkspaceName = strings.TrimSpace(req.WorkspaceName)

	trimmedAgentID, status, errMsg := h.validateTaskAgent(r, principal, ns, req.AgentID)
	if status != 0 {
		http.Error(w, errMsg, status)
		return
	}

	uid := principal.ID
	created, err := ts.CreateThread(r.Context(), &store.Thread{
		ID:            generateID("thr"),
		Namespace:     ns,
		UserID:        &uid,
		AgentID:       &trimmedAgentID,
		WorkspaceName: req.WorkspaceName,
		Title:         req.Title,
		Status:        store.ThreadStatusActive,
	})
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to create thread: %v", err), http.StatusInternalServerError)
		return
	}

	SetAuditResource(r.Context(), created.ID, created.Title)
	writeJSON(w, http.StatusCreated, threadToResponse(created))
}

// ListThreadsHandler handles GET /api/v1/threads.
func (h *TaskHandlers) ListThreadsHandler(w http.ResponseWriter, r *http.Request) {
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	ts, ok := h.threadStore()
	if !ok {
		http.Error(w, "Thread store not configured", http.StatusServiceUnavailable)
		return
	}

	q := r.URL.Query()
	limit, offset := parsePagination(q, 20, 100)
	requestedNS := q.Get("namespace")
	if requestedNS == "" {
		requestedNS = ns
	} else if requestedNS != ns && principal.Role != roleAdmin {
		http.Error(w, "Forbidden: cannot list threads in another namespace", http.StatusForbidden)
		return
	}

	filter := store.ThreadFilter{
		Namespace:     requestedNS,
		AgentID:       strings.TrimSpace(q.Get("agentId")),
		WorkspaceName: strings.TrimSpace(q.Get("workspace")),
		Status:        strings.TrimSpace(q.Get("status")),
		Limit:         limit,
		Offset:        offset,
	}
	if !canManageActiveNamespace(r.Context(), principal) && principal.Role != roleAdmin {
		filter.UserID = principal.ID
	}

	threads, total, err := ts.ListThreads(r.Context(), filter)
	if err != nil {
		http.Error(w, fmt.Sprintf("List threads: %v", err), http.StatusInternalServerError)
		return
	}
	items := make([]apiv1.ThreadResponse, 0, len(threads))
	for i := range threads {
		items = append(items, threadToResponse(&threads[i]))
	}
	writeJSON(w, http.StatusOK, apiv1.ListThreadsResponse{
		Threads: items,
		Total:   total,
		Limit:   limit,
		Offset:  offset,
	})
}

// GetThreadHandler handles GET /api/v1/threads/{id}.
func (h *TaskHandlers) GetThreadHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	ts, ok := h.threadStore()
	if !ok {
		http.Error(w, "Thread store not configured", http.StatusServiceUnavailable)
		return
	}

	th, err := ts.GetThread(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Thread not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	if th.Namespace != ns && principal.Role != roleAdmin {
		http.Error(w, "Thread not found", http.StatusNotFound)
		return
	}
	if !canAccessThread(principal, canManageActiveNamespace(r.Context(), principal), th) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	turns, err := ts.ListThreadTurns(r.Context(), th.ID, 100)
	if err != nil {
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	respTurns := make([]apiv1.ThreadTurnResponse, 0, len(turns))
	for _, turn := range turns {
		respTurns = append(respTurns, apiv1.ThreadTurnResponse{
			TaskID:          turn.TaskID,
			ExecutionID:     turn.ExecutionID,
			ExecutionStatus: turn.ExecutionStatus,
			Prompt:          turn.Prompt,
			Response:        turn.Response,
			Status:          turn.Status,
			CreatedAt:       turn.CreatedAt,
			CompletedAt:     turn.CompletedAt,
		})
	}
	writeJSON(w, http.StatusOK, apiv1.GetThreadResponse{
		Thread: threadToResponse(th),
		Turns:  respTurns,
	})
}

// UpdateThreadHandler handles PATCH /api/v1/threads/{id}.
func (h *TaskHandlers) UpdateThreadHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	ts, ok := h.threadStore()
	if !ok {
		http.Error(w, "Thread store not configured", http.StatusServiceUnavailable)
		return
	}

	th, err := ts.GetThread(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Thread not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	if th.Namespace != ns && principal.Role != roleAdmin {
		http.Error(w, "Thread not found", http.StatusNotFound)
		return
	}
	if !canAccessThread(principal, canManageActiveNamespace(r.Context(), principal), th) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	var req apiv1.UpdateThreadRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Invalid JSON: %v", err), http.StatusBadRequest)
		return
	}
	if req.Title != nil && len(strings.TrimSpace(*req.Title)) > 120 {
		http.Error(w, "title exceeds 120 characters", http.StatusBadRequest)
		return
	}
	if req.Status != nil {
		trimmed := strings.TrimSpace(*req.Status)
		if trimmed != store.ThreadStatusActive && trimmed != store.ThreadStatusArchived {
			http.Error(w, "status must be active or archived", http.StatusBadRequest)
			return
		}
		req.Status = &trimmed
	}

	updated, err := ts.UpdateThread(r.Context(), id, req.Title, req.Status)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Thread not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}

	SetAuditResource(r.Context(), updated.ID, updated.Title)
	writeJSON(w, http.StatusOK, threadToResponse(updated))
}

// DeleteThreadHandler handles DELETE /api/v1/threads/{id}.
func (h *TaskHandlers) DeleteThreadHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	ts, ok := h.threadStore()
	if !ok {
		http.Error(w, "Thread store not configured", http.StatusServiceUnavailable)
		return
	}

	th, err := ts.GetThread(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Thread not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	if th.Namespace != ns && principal.Role != roleAdmin {
		http.Error(w, "Thread not found", http.StatusNotFound)
		return
	}
	if !canAccessThread(principal, canManageActiveNamespace(r.Context(), principal), th) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	var warmNS, warmSandbox string
	type sandboxDeletingThreadStore interface {
		DeleteThreadWithSandbox(ctx context.Context, id string) (string, string, error)
	}
	if dts, ok := h.store.(sandboxDeletingThreadStore); ok {
		warmNS, warmSandbox, err = dts.DeleteThreadWithSandbox(r.Context(), id)
	} else {
		err = ts.DeleteThread(r.Context(), id)
	}
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			http.Error(w, "Conflict: cannot delete thread while a task is active", http.StatusConflict)
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Thread not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	if h.dispatcher != nil && h.dispatcher.client != nil {
		cleanNS := warmNS
		if cleanNS == "" {
			cleanNS = th.Namespace
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), warmThreadCleanupTimeout)
		defer cancel()
		if warmSandbox != "" {
			if delErr := h.dispatcher.client.Delete(cleanupCtx, &sandboxesv1alpha1.Sandbox{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: cleanNS,
					Name:      warmSandbox,
				},
			}); delErr != nil && !k8serrors.IsNotFound(delErr) {
				slog.Warn("failed to delete thread sandbox",
					"thread_id", th.ID, "namespace", cleanNS, "sandbox", warmSandbox, "error", delErr)
			}
		}
		sandboxNames := []string{fmt.Sprintf("sbx-%s", cleanResourceID(th.ID))}
		if warmSandbox != "" && warmSandbox != sandboxNames[0] {
			sandboxNames = append(sandboxNames, warmSandbox)
		}
		for _, sbxName := range sandboxNames {
			var pvcList corev1.PersistentVolumeClaimList
			if listErr := h.dispatcher.client.List(
				cleanupCtx,
				&pvcList,
				client.InNamespace(cleanNS),
				client.MatchingLabels{"sandboxes.buddy.io/sandbox": sbxName},
			); listErr != nil {
				slog.Warn("failed to list thread pvcs for deletion",
					"thread_id", th.ID, "namespace", cleanNS, "sandbox", sbxName, "error", listErr)
				continue
			}
			for i := range pvcList.Items {
				pvc := &pvcList.Items[i]
				if delErr := h.dispatcher.client.Delete(cleanupCtx, pvc); delErr != nil && !k8serrors.IsNotFound(delErr) {
					slog.Warn("failed to delete thread pvc",
						"thread_id", th.ID, "namespace", cleanNS, "pvc", pvc.Name, "error", delErr)
				}
			}
		}
	}

	SetAuditResource(r.Context(), th.ID, th.Title)
	w.WriteHeader(http.StatusNoContent)
}

// ListAgentMemoriesHandler handles GET /api/v1/agents/{id}/memories.
func (h *TaskHandlers) ListAgentMemoriesHandler(w http.ResponseWriter, r *http.Request, agentID string) {
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	ms, ok := h.memoryAPIStore()
	if !ok {
		http.Error(w, "Agent memory store not configured", http.StatusServiceUnavailable)
		return
	}

	agent, err := h.store.GetAgent(r.Context(), agentID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Agent not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	if !agents.CanViewAgent(principal, ns, agent) {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}

	q := r.URL.Query()
	workspace := strings.TrimSpace(q.Get("workspace"))
	globalOnly := q.Get("global") == queryTrue
	kindFilter := strings.TrimSpace(q.Get("kind"))
	if kindFilter != "" {
		if err := store.ValidateAgentMemoryKind(kindFilter); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	var pinnedFilter *bool
	if pinnedRaw := strings.TrimSpace(q.Get("pinned")); pinnedRaw != "" {
		if pinnedRaw != queryTrue && pinnedRaw != queryFalse {
			http.Error(w, "Invalid pinned filter (must be true or false)", http.StatusBadRequest)
			return
		}
		pinnedVal := pinnedRaw == queryTrue
		pinnedFilter = &pinnedVal
	}
	var memories []store.AgentMemory
	var listErr error
	if kfms, ok := ms.(interface {
		ListAgentMemoriesForAPIWithKindFilter(ctx context.Context, agentID, namespace, workspaceName string, globalOnly bool, pinnedFilter *bool, kindFilter string, limit int) ([]store.AgentMemory, error)
	}); ok && (kindFilter != "" || pinnedFilter != nil) {
		memories, listErr = kfms.ListAgentMemoriesForAPIWithKindFilter(r.Context(), agent.ID, ns, workspace, globalOnly, pinnedFilter, kindFilter, store.DefaultAgentMemoryIndexLimit)
	} else if pinnedFilter != nil {
		if fms, ok := ms.(interface {
			ListAgentMemoriesForAPIWithFilter(ctx context.Context, agentID, namespace, workspaceName string, globalOnly bool, pinnedFilter *bool, limit int) ([]store.AgentMemory, error)
		}); ok {
			memories, listErr = fms.ListAgentMemoriesForAPIWithFilter(r.Context(), agent.ID, ns, workspace, globalOnly, pinnedFilter, store.DefaultAgentMemoryIndexLimit)
		} else {
			memories, listErr = ms.ListAgentMemoriesForAPI(r.Context(), agent.ID, ns, workspace, globalOnly, store.DefaultAgentMemoryIndexLimit)
		}
	} else {
		memories, listErr = ms.ListAgentMemoriesForAPI(r.Context(), agent.ID, ns, workspace, globalOnly, store.DefaultAgentMemoryIndexLimit)
	}
	if listErr != nil {
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	items := make([]apiv1.AgentMemoryResponse, 0, len(memories))
	for _, m := range memories {
		items = append(items, agentMemoryToResponse(m))
	}
	writeJSON(w, http.StatusOK, apiv1.ListAgentMemoriesResponse{Memories: items})
}

// PutAgentMemoryHandler handles PUT /api/v1/agents/{id}/memories.
func (h *TaskHandlers) PutAgentMemoryHandler(w http.ResponseWriter, r *http.Request, agentID string) {
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	ms, ok := h.memoryAPIStore()
	if !ok {
		http.Error(w, "Agent memory store not configured", http.StatusServiceUnavailable)
		return
	}

	agent, err := h.store.GetAgent(r.Context(), agentID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Agent not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	if !agents.CanViewAgent(principal, ns, agent) {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}
	if !canManageActiveNamespace(r.Context(), principal) {
		http.Error(w, "Forbidden: namespace owner or admin role required", http.StatusForbidden)
		return
	}

	var req apiv1.PutAgentMemoryRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Invalid JSON: %v", err), http.StatusBadRequest)
		return
	}
	kind := strings.TrimSpace(req.Kind)
	pinned := true
	if req.Pinned != nil {
		pinned = *req.Pinned
	} else if kind == store.AgentMemoryKindTopic {
		pinned = false
	}
	if kind == "" {
		if pinned {
			kind = store.AgentMemoryKindFact
		} else {
			kind = store.AgentMemoryKindTopic
		}
	}
	if err := store.ValidateAgentMemoryKind(kind); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if kind == store.AgentMemoryKindTopic && pinned {
		http.Error(w, "kind 'topic' cannot be pinned", http.StatusBadRequest)
		return
	}
	var mem *store.AgentMemory
	var putErr error
	if kws, ok := ms.(interface {
		PutAgentMemoryWithKindAndActor(ctx context.Context, agentID, namespace, workspaceName, key, content, summary, sourceTaskID, sourceExecID, kind, updatedBy string, pinned bool) (*store.AgentMemory, error)
	}); ok {
		mem, putErr = kws.PutAgentMemoryWithKindAndActor(r.Context(), agent.ID, ns, req.WorkspaceName, req.Key, req.Content, req.Summary, "", "", kind, store.AgentMemoryUpdatedByUser, pinned)
	} else if mws, ok := ms.(interface {
		PutAgentMemoryWithMeta(ctx context.Context, agentID, namespace, workspaceName, key, content, summary, sourceTaskID, sourceExecID string, pinned bool) (*store.AgentMemory, error)
	}); ok {
		mem, putErr = mws.PutAgentMemoryWithMeta(r.Context(), agent.ID, ns, req.WorkspaceName, req.Key, req.Content, req.Summary, "", "", pinned)
	} else {
		mem, putErr = ms.PutAgentMemory(r.Context(), agent.ID, ns, req.WorkspaceName, req.Key, req.Content)
	}
	if putErr != nil {
		http.Error(w, putErr.Error(), http.StatusBadRequest)
		return
	}

	SetAuditResource(r.Context(), agent.ID, mem.Key)
	writeJSON(w, http.StatusOK, agentMemoryToResponse(*mem))
}

// DeleteAgentMemoryHandler handles DELETE /api/v1/agents/{id}/memories/{key}.
func (h *TaskHandlers) DeleteAgentMemoryHandler(w http.ResponseWriter, r *http.Request, agentID, key string) {
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	ms, ok := h.memoryAPIStore()
	if !ok {
		http.Error(w, "Agent memory store not configured", http.StatusServiceUnavailable)
		return
	}

	agent, err := h.store.GetAgent(r.Context(), agentID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Agent not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}
	if !agents.CanViewAgent(principal, ns, agent) {
		http.Error(w, "Agent not found", http.StatusNotFound)
		return
	}
	if !canManageActiveNamespace(r.Context(), principal) {
		http.Error(w, "Forbidden: namespace owner or admin role required", http.StatusForbidden)
		return
	}

	workspace := strings.TrimSpace(r.URL.Query().Get("workspace"))
	if dms, ok := ms.(interface {
		DeleteAgentMemoryByActor(ctx context.Context, agentID, namespace, workspaceName, key, callerUpdatedBy string) error
	}); ok {
		err = dms.DeleteAgentMemoryByActor(r.Context(), agent.ID, ns, workspace, key, store.AgentMemoryUpdatedByUser)
	} else {
		err = ms.DeleteAgentMemory(r.Context(), agent.ID, ns, workspace, key)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Agent memory not found", http.StatusNotFound)
			return
		}
		http.Error(w, msgInternalServerError, http.StatusInternalServerError)
		return
	}

	SetAuditResource(r.Context(), agent.ID, key)
	w.WriteHeader(http.StatusNoContent)
}

func (h *TaskHandlers) resolveTaskThread(
	r *http.Request,
	principal identity.Principal,
	ns string,
	req *apiv1.CreateTaskRequest,
) (*string, int, string) {
	req.ThreadID = strings.TrimSpace(req.ThreadID)
	if req.ThreadID == "" {
		return nil, 0, ""
	}
	ts, ok := h.threadStore()
	if !ok {
		return nil, http.StatusServiceUnavailable, "Thread store not configured"
	}
	th, err := ts.GetThread(r.Context(), req.ThreadID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, http.StatusNotFound, "Thread not found"
		}
		return nil, http.StatusInternalServerError, msgInternalServerError
	}
	if th.Namespace != ns {
		return nil, http.StatusNotFound, "Thread not found"
	}
	if !canAccessThread(principal, canManageActiveNamespace(r.Context(), principal), th) {
		return nil, http.StatusForbidden, "Forbidden"
	}
	if th.Status == store.ThreadStatusArchived {
		return nil, http.StatusConflict, "Conflict: thread is archived"
	}
	if req.AgentID == "" {
		if th.AgentID == nil || strings.TrimSpace(*th.AgentID) == "" {
			return nil, http.StatusBadRequest, "agentId is required because thread agent was deleted"
		}
		req.AgentID = *th.AgentID
	} else if th.AgentID != nil && *th.AgentID != "" && req.AgentID != *th.AgentID {
		return nil, http.StatusConflict, "Conflict: agentId does not match thread agent"
	}
	if req.WorkspaceName == "" {
		req.WorkspaceName = th.WorkspaceName
	} else if req.WorkspaceName != th.WorkspaceName {
		return nil, http.StatusConflict, "Conflict: workspaceName does not match thread workspace"
	}
	return &th.ID, 0, ""
}

func threadToResponse(th *store.Thread) apiv1.ThreadResponse {
	return apiv1.ThreadResponse{
		ID:              th.ID,
		Namespace:       th.Namespace,
		UserID:          th.UserID,
		AgentID:         th.AgentID,
		AgentName:       th.AgentName,
		WorkspaceName:   th.WorkspaceName,
		Title:           th.Title,
		Status:          th.Status,
		WarmSandboxName: th.WarmSandboxName,
		WarmState:       th.WarmState,
		IdleExpiresAt:   th.IdleExpiresAt,
		CreatedAt:       th.CreatedAt,
		UpdatedAt:       th.UpdatedAt,
		LastTaskAt:      th.LastTaskAt,
	}
}

func agentMemoryToResponse(m store.AgentMemory) apiv1.AgentMemoryResponse {
	return apiv1.AgentMemoryResponse{
		ID:                m.ID,
		AgentID:           m.AgentID,
		Namespace:         m.Namespace,
		WorkspaceName:     m.WorkspaceName,
		Key:               m.Key,
		Content:           m.Content,
		Summary:           m.Summary,
		Kind:              m.Kind,
		UpdatedBy:         m.UpdatedBy,
		Pinned:            m.Pinned,
		SourceTaskID:      m.SourceTaskID,
		SourceExecutionID: m.SourceExecutionID,
		CreatedAt:         m.CreatedAt,
		UpdatedAt:         m.UpdatedAt,
	}
}
