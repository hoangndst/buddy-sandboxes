package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// TaskStore defines the persistence interface required by TaskHandlers and TaskDispatcher.
type TaskStore interface {
	CreateTask(ctx context.Context, task *store.Task, initialExecutionID string) (*store.Task, bool, error)
	GetTask(ctx context.Context, id string) (*store.Task, error)
	ListTasks(ctx context.Context, filter store.TaskFilter) ([]store.Task, error)
	CancelTask(ctx context.Context, id string) error
	GetExecution(ctx context.Context, id string) (*store.Execution, error)
	ListExecutionsByTask(ctx context.Context, taskID string) ([]store.Execution, error)
	CreateAgent(ctx context.Context, agent *store.Agent) error
	GetAgent(ctx context.Context, id string) (*store.Agent, error)
	ListAgents(ctx context.Context) ([]store.Agent, error)
	UpdateAgent(ctx context.Context, id string, patch store.AgentUpdate) (*store.Agent, error)
	DeleteAgent(ctx context.Context, id string) error
	ClaimNextExecution(ctx context.Context, workerID string) (*store.Execution, error)
	UpdateExecutionHeartbeat(ctx context.Context, executionID string) error
	AppendExecutionLog(ctx context.Context, executionID string, chunk string) error
	RecordExecutionSnapshot(ctx context.Context, executionID string, snap store.ExecutionSnapshot) error
	BindExecutionRunner(ctx context.Context, executionID string, leaseName, sandboxName string) error
	TransitionExecutionToVerifying(ctx context.Context, executionID string) error
	CompleteExecution(ctx context.Context, executionID string, res store.ExecutionResult, nextExecutionID string) (bool, error)
	ReapOrphanExecutions(ctx context.Context, orphanTimeout time.Duration) ([]store.Execution, error)
}

const defaultTenantNamespace = "default"

// TaskHandlers handles HTTP endpoints for tasks, executions, and agent profiles.
type TaskHandlers struct {
	streams         streamLimits
	inputs          *execInputRouter
	activity        *SandboxActivityTracker
	coldResume      coldResumeFunc
	server          *Server
	store           TaskStore
	credentials     credentialIDLookup
	harnesses       HarnessReader
	customHarnesses CustomHarnessConfig
	dispatcher      *TaskDispatcher
	router          chi.Router
}

type credentialIDLookup interface {
	GetByIDInNamespace(ctx context.Context, id, userID, namespace, sandboxName string) (credentials.Metadata, error)
}

// SetCredentials configures the credential lookup used for agent and task validation.
func (h *TaskHandlers) SetCredentials(lookup credentialIDLookup) {
	h.credentials = lookup
}

// SetHarnesses configures the harness reader and custom harness policy for task submission checks.
func (h *TaskHandlers) SetHarnesses(harnesses HarnessReader, custom CustomHarnessConfig) {
	h.harnesses = harnesses
	h.customHarnesses = custom
}

// NewTaskHandlers creates a new TaskHandlers instance.
func NewTaskHandlers(server *Server, store TaskStore, dispatcher *TaskDispatcher) *TaskHandlers {
	var creds credentialIDLookup
	if server != nil && server.providerCredentials != nil {
		creds = server.providerCredentials
	}
	h := &TaskHandlers{
		server:      server,
		store:       store,
		credentials: creds,
		dispatcher:  dispatcher,
	}
	h.router = h.initRouter()
	return h
}

func generateID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(b))
}

// TaskRouter returns a Chi router for /tasks operations.
func (h *TaskHandlers) TaskRouter() chi.Router {
	r := chi.NewRouter()
	r.Post("/", h.CreateTaskHandler)
	r.Get("/", h.ListTasksHandler)
	r.Route("/{id}", func(task chi.Router) {
		task.Get("/", func(w http.ResponseWriter, r *http.Request) {
			h.GetTaskHandler(w, r, chi.URLParam(r, "id"))
		})
		task.Delete("/", func(w http.ResponseWriter, r *http.Request) {
			h.CancelTaskHandler(w, r, chi.URLParam(r, "id"))
		})
		task.Post("/cancel", func(w http.ResponseWriter, r *http.Request) {
			h.CancelTaskHandler(w, r, chi.URLParam(r, "id"))
		})
		task.Get("/executions", func(w http.ResponseWriter, r *http.Request) {
			h.ListTaskExecutionsHandler(w, r, chi.URLParam(r, "id"))
		})
	})
	return r
}

// ExecutionRouter returns a Chi router for /executions operations.
func (h *TaskHandlers) ExecutionRouter() chi.Router {
	r := chi.NewRouter()
	r.Route("/{id}", func(exec chi.Router) {
		exec.Get("/", func(w http.ResponseWriter, r *http.Request) {
			h.GetExecutionHandler(w, r, chi.URLParam(r, "id"))
		})
		exec.Get("/events", h.executionEvents)
		exec.Post("/input", h.executionInput)
		exec.Get("/logs", func(w http.ResponseWriter, r *http.Request) {
			h.GetExecutionLogsHandler(w, r, chi.URLParam(r, "id"))
		})
	})
	return r
}

func (h *TaskHandlers) initRouter() chi.Router {
	r := chi.NewRouter()
	r.Mount("/api/v1/tasks", h.TaskRouter())
	r.Mount("/api/v1/executions", h.ExecutionRouter())
	r.Mount("/api/v1/agents", h.AgentRouter())
	r.Mount("/api/v1/threads", h.ThreadRouter())
	r.Mount("/api/v1/schedules", h.ScheduleRouter())
	r.Mount("/tasks", h.TaskRouter())
	r.Mount("/executions", h.ExecutionRouter())
	r.Mount("/agents", h.AgentRouter())
	r.Mount("/threads", h.ThreadRouter())
	r.Mount("/schedules", h.ScheduleRouter())
	return r
}

// ServeHTTP routes task, execution, and profile requests.
func (h *TaskHandlers) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		http.Error(w, "Task store not configured", http.StatusServiceUnavailable)
		return
	}
	if h.router == nil {
		h.router = h.initRouter()
	}
	h.router.ServeHTTP(w, r)
}

func (h *TaskHandlers) validateTaskAgent(r *http.Request, principal identity.Principal, ns, rawAgentID string) (string, int, string) {
	trimmedAgentID := strings.TrimSpace(rawAgentID)
	if trimmedAgentID == "" {
		return "", http.StatusBadRequest, "agentId is required"
	}
	agent, err := h.store.GetAgent(r.Context(), trimmedAgentID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", http.StatusBadRequest, fmt.Sprintf("Agent %q not found", trimmedAgentID)
		}
		return "", http.StatusInternalServerError, msgInternalServerError
	}
	if !agents.CanViewAgent(principal, ns, agent) {
		return "", http.StatusForbidden, fmt.Sprintf("Forbidden: cannot use agent %q", trimmedAgentID)
	}
	if !agent.Enabled {
		return "", http.StatusBadRequest, fmt.Sprintf("Agent %q is disabled", agent.ID)
	}
	if h.harnesses != nil {
		harnessID := agents.CanonicalHarnessID(agent.HarnessType)
		if agent.HarnessID != nil && strings.TrimSpace(*agent.HarnessID) != "" {
			harnessID = strings.TrimSpace(*agent.HarnessID)
		}
		harness, hErr := h.harnesses.GetHarness(r.Context(), harnessID)
		if hErr != nil {
			if errors.Is(hErr, store.ErrNotFound) {
				return "", http.StatusBadRequest, fmt.Sprintf("Harness %q not found", harnessID)
			}
			return "", http.StatusInternalServerError, msgInternalServerError
		}
		if !harness.Enabled {
			return "", http.StatusBadRequest, fmt.Sprintf("Harness %q is disabled", harness.ID)
		}
		if !harness.Builtin && !h.customHarnesses.Enabled {
			return "", http.StatusForbidden, "Custom harnesses are disabled"
		}
		if len(harness.AllowedNamespaces) > 0 && !slices.Contains(harness.AllowedNamespaces, ns) {
			return "", http.StatusForbidden, fmt.Sprintf("Harness %q is not allowed in namespace %q", harness.ID, ns)
		}
	}
	return trimmedAgentID, 0, ""
}

func (h *TaskHandlers) validateTaskCredential(
	r *http.Request,
	principal identity.Principal,
	ns, agentID string,
	rawCredID *string,
) (*string, int, string) {
	agent, err := h.store.GetAgent(r.Context(), agentID)
	if err != nil {
		return nil, http.StatusInternalServerError, msgInternalServerError
	}
	harnessID := agents.CanonicalHarnessID(agent.HarnessType)
	if agent.HarnessID != nil && strings.TrimSpace(*agent.HarnessID) != "" {
		harnessID = strings.TrimSpace(*agent.HarnessID)
	}
	var effectiveCredID string
	if rawCredID != nil && strings.TrimSpace(*rawCredID) != "" {
		effectiveCredID = strings.TrimSpace(*rawCredID)
	} else if agent.CredentialID != nil && strings.TrimSpace(*agent.CredentialID) != "" {
		effectiveCredID = strings.TrimSpace(*agent.CredentialID)
	}
	if effectiveCredID == "" {
		if h.credentials != nil {
			spec := h.resolveHarnessSpec(r.Context(), harnessID)
			provider, pErr := agents.ResolveHarnessProvider(spec, agents.AgentFromStore(agent))
			if pErr != nil {
				return nil, http.StatusBadRequest, pErr.Error()
			}
			if provider != "" {
				return nil, http.StatusBadRequest, "credentialId is required for this agent"
			}
		}
		return nil, 0, ""
	}
	if status, errMsg := h.validateCredentialForHarness(r.Context(), principal, ns, harnessID, effectiveCredID); status != 0 {
		return nil, status, errMsg
	}
	return &effectiveCredID, 0, ""
}

func (h *TaskHandlers) CreateTaskHandler(w http.ResponseWriter, r *http.Request) {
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

	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" {
		http.Error(w, "Idempotency-Key header is required", http.StatusBadRequest)
		return
	}
	if len(idempotencyKey) > 128 {
		http.Error(w, "Idempotency-Key exceeds 128 characters", http.StatusBadRequest)
		return
	}

	var req apiv1.CreateTaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Invalid request payload: %v", err), http.StatusBadRequest)
		return
	}
	req.WorkspaceName = strings.TrimSpace(req.WorkspaceName)
	if strings.TrimSpace(req.Prompt) == "" {
		http.Error(w, "prompt is required", http.StatusBadRequest)
		return
	}
	if req.Namespace != "" && req.Namespace != ns {
		if principal.Role != roleAdmin {
			http.Error(w, "Forbidden: cannot target different namespace", http.StatusForbidden)
			return
		}
		ns = req.Namespace
	}
	threadID, errStatus, errMsg := h.resolveTaskThread(r, principal, ns, &req)
	if errStatus != 0 {
		http.Error(w, errMsg, errStatus)
		return
	}

	trimmedAgentID, status, errMsg := h.validateTaskAgent(r, principal, ns, req.AgentID)
	if status != 0 {
		http.Error(w, errMsg, status)
		return
	}

	if err := agents.ValidateTestOraclePatterns(req.TestOracle); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	maxAttempts := 1
	if req.MaxAttempts != nil && *req.MaxAttempts > 0 {
		maxAttempts = *req.MaxAttempts
	}

	if req.MaxTotalTokens != nil && *req.MaxTotalTokens <= 0 {
		http.Error(w, "maxTotalTokens must be greater than 0", http.StatusBadRequest)
		return
	}
	var maxCostMicrocents *int64
	if req.MaxCostCents != nil {
		if *req.MaxCostCents <= 0 {
			http.Error(w, "maxCostCents must be greater than 0", http.StatusBadRequest)
			return
		}
		if *req.MaxCostCents > math.MaxInt64/MicrocentsPerCent {
			http.Error(w, "maxCostCents exceeds maximum supported value", http.StatusBadRequest)
			return
		}
		v := *req.MaxCostCents * MicrocentsPerCent
		maxCostMicrocents = &v
	}
	if req.MaxTurns != nil && *req.MaxTurns <= 0 {
		http.Error(w, "maxTurns must be greater than 0", http.StatusBadRequest)
		return
	}

	var modelName *string
	if req.ModelName != nil && strings.TrimSpace(*req.ModelName) != "" {
		trimmedModel := strings.TrimSpace(*req.ModelName)
		if err := credentials.ValidateModelName(trimmedModel); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		modelName = &trimmedModel
	}

	taskID := generateID("task")
	execID := generateID("exec")

	credID, status, errMsg := h.validateTaskCredential(r, principal, ns, trimmedAgentID, req.CredentialID)
	if status != 0 {
		http.Error(w, errMsg, status)
		return
	}

	task := &store.Task{
		ID:                taskID,
		UserID:            principal.ID,
		Namespace:         ns,
		ThreadID:          threadID,
		AgentID:           &trimmedAgentID,
		CredentialID:      credID,
		ModelName:         modelName,
		WorkspaceName:     req.WorkspaceName,
		Prompt:            req.Prompt,
		TargetBranch:      req.TargetBranch,
		TestOracle:        req.TestOracle,
		IdempotencyKey:    idempotencyKey,
		MaxAttempts:       maxAttempts,
		MaxTotalTokens:    req.MaxTotalTokens,
		MaxCostMicrocents: maxCostMicrocents,
		MaxTurns:          req.MaxTurns,
	}

	created, isNew, err := h.store.CreateTask(r.Context(), task, execID)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to create task: %v", err), http.StatusInternalServerError)
		return
	}

	SetAuditResource(r.Context(), created.ID, created.WorkspaceName)
	resp := taskToResponse(created)
	w.Header().Set("Content-Type", "application/json")
	if isNew {
		w.WriteHeader(http.StatusCreated)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func authorizeTask(task *store.Task, principal identity.Principal, ns string) bool {
	if principal.Role == roleAdmin {
		return true
	}
	return ns != "" && task.Namespace == ns
}

func authorizeTaskCancel(ctx context.Context, task *store.Task, principal identity.Principal, ns string) bool {
	if principal.Role == roleAdmin {
		return true
	}
	if ns == "" || task.Namespace != ns {
		return false
	}
	if task.UserID == principal.ID {
		return true
	}
	return identity.CanManageNamespaceResources(effectiveNamespaceRole(ctx, principal, ns))
}

func (h *TaskHandlers) GetTaskHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, _ := PrincipalFromContext(r.Context())
	ns, _ := TenantNamespaceFromContext(r.Context())

	task, err := h.store.GetTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Task not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Get task: %v", err), http.StatusInternalServerError)
		return
	}

	if !authorizeTask(task, principal, ns) {
		http.Error(w, "Task not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(taskToResponse(task))
}

func (h *TaskHandlers) ListTasksHandler(w http.ResponseWriter, r *http.Request) {
	principal, _ := PrincipalFromContext(r.Context())
	ns, _ := TenantNamespaceFromContext(r.Context())

	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			http.Error(w, "limit must be between 1 and 100", http.StatusBadRequest)
			return
		}
		limit = n
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			http.Error(w, "offset must be a non-negative integer", http.StatusBadRequest)
			return
		}
		offset = n
	}
	search, err := parseSearchQuery(q.Get("q"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	status, err := parseTaskStatusFilter(q.Get("status"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	requestedNS := strings.TrimSpace(q.Get("namespace"))
	if principal.Role != roleAdmin {
		if requestedNS != "" && requestedNS != ns {
			http.Error(w, "Forbidden: cannot list tasks in another namespace", http.StatusForbidden)
			return
		}
		requestedNS = ns
	}

	filter := store.TaskFilter{
		Namespace:     requestedNS,
		ThreadID:      strings.TrimSpace(q.Get("threadId")),
		ScheduleID:    strings.TrimSpace(q.Get("scheduleId")),
		WorkspaceName: q.Get("workspace"),
		Status:        status,
		Search:        search,
		Limit:         limit,
		Offset:        offset,
	}
	if filter.Namespace == "" && principal.Role != roleAdmin {
		filter.UserID = principal.ID
	}
	if principal.Role == roleAdmin && q.Get("user") != "" {
		filter.UserID = q.Get("user")
	}

	tasks, err := h.store.ListTasks(r.Context(), filter)
	if err != nil {
		http.Error(w, fmt.Sprintf("List tasks: %v", err), http.StatusInternalServerError)
		return
	}

	var totalPtr *int
	if counter, ok := h.store.(interface {
		CountTasks(context.Context, store.TaskFilter) (int, error)
	}); ok {
		total, err := counter.CountTasks(r.Context(), filter)
		if err != nil {
			http.Error(w, fmt.Sprintf("Count tasks: %v", err), http.StatusInternalServerError)
			return
		}
		totalPtr = &total
	}

	items := make([]apiv1.TaskResponse, 0, len(tasks))
	for _, t := range tasks {
		items = append(items, taskToResponse(&t))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(apiv1.ListTasksResponse{Tasks: items, Total: totalPtr})
}

func (h *TaskHandlers) CancelTaskHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, _ := PrincipalFromContext(r.Context())
	ns, _ := TenantNamespaceFromContext(r.Context())

	task, err := h.store.GetTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Task not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Get task: %v", err), http.StatusInternalServerError)
		return
	}

	if !authorizeTask(task, principal, ns) {
		http.Error(w, "Task not found", http.StatusNotFound)
		return
	}
	if !authorizeTaskCancel(r.Context(), task, principal, ns) {
		http.Error(w, "Forbidden: you can only cancel your own tasks", http.StatusForbidden)
		return
	}

	err = h.store.CancelTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Task not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Cancel task: %v", err), http.StatusInternalServerError)
		return
	}

	if h.dispatcher != nil {
		h.dispatcher.CancelTaskExecution(id)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"id":     id,
		"status": string(apiv1.TaskStateCancelled),
	})
}

func (h *TaskHandlers) ListTaskExecutionsHandler(w http.ResponseWriter, r *http.Request, taskID string) {
	principal, _ := PrincipalFromContext(r.Context())
	ns, _ := TenantNamespaceFromContext(r.Context())

	task, err := h.store.GetTask(r.Context(), taskID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Task not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Get task: %v", err), http.StatusInternalServerError)
		return
	}

	if !authorizeTask(task, principal, ns) {
		http.Error(w, "Task not found", http.StatusNotFound)
		return
	}

	execs, err := h.store.ListExecutionsByTask(r.Context(), taskID)
	if err != nil {
		http.Error(w, fmt.Sprintf("List executions: %v", err), http.StatusInternalServerError)
		return
	}

	items := make([]apiv1.ExecutionResponse, 0, len(execs))
	for _, e := range execs {
		items = append(items, executionToResponse(&e))
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(apiv1.ListExecutionsResponse{Executions: items})
}

func (h *TaskHandlers) GetExecutionHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, _ := PrincipalFromContext(r.Context())
	ns, _ := TenantNamespaceFromContext(r.Context())

	exec, err := h.store.GetExecution(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Execution not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Get execution: %v", err), http.StatusInternalServerError)
		return
	}

	task, err := h.store.GetTask(r.Context(), exec.TaskID)
	if err != nil {
		http.Error(w, "Execution not found", http.StatusNotFound)
		return
	}

	if !authorizeTask(task, principal, ns) {
		http.Error(w, "Execution not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(executionToResponse(exec))
}

func (h *TaskHandlers) GetExecutionLogsHandler(w http.ResponseWriter, r *http.Request, id string) {
	principal, _ := PrincipalFromContext(r.Context())
	ns, _ := TenantNamespaceFromContext(r.Context())

	exec, err := h.store.GetExecution(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "Execution not found", http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Get execution: %v", err), http.StatusInternalServerError)
		return
	}

	task, err := h.store.GetTask(r.Context(), exec.TaskID)
	if err != nil {
		http.Error(w, "Execution not found", http.StatusNotFound)
		return
	}

	if !authorizeTask(task, principal, ns) {
		http.Error(w, "Execution not found", http.StatusNotFound)
		return
	}

	logContent := ""
	if exec.LogBuffer != nil {
		logContent = *exec.LogBuffer
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(logContent))
}

func taskToResponse(t *store.Task) apiv1.TaskResponse {
	var maxCostCents *int64
	if t.MaxCostMicrocents != nil {
		v := *t.MaxCostMicrocents / MicrocentsPerCent
		maxCostCents = &v
	}
	return apiv1.TaskResponse{
		ID:                t.ID,
		UserID:            t.UserID,
		Namespace:         t.Namespace,
		ThreadID:          t.ThreadID,
		ScheduleID:        t.ScheduleID,
		AgentID:           t.AgentID,
		AgentName:         t.AgentName,
		CredentialID:      t.CredentialID,
		CredentialName:    t.CredentialName,
		CredentialService: t.CredentialService,
		ModelName:         t.ModelName,
		WorkspaceName:     t.WorkspaceName,
		Prompt:            t.Prompt,
		TargetBranch:      t.TargetBranch,
		TestOracle:        t.TestOracle,
		IdempotencyKey:    t.IdempotencyKey,
		Status:            apiv1.TaskState(t.Status),
		MaxAttempts:       t.MaxAttempts,
		MaxTotalTokens:    t.MaxTotalTokens,
		MaxCostCents:      maxCostCents,
		MaxTurns:          t.MaxTurns,
		UsedInputTokens:   t.UsedInputTokens,
		UsedOutputTokens:  t.UsedOutputTokens,
		UsedCachedTokens:  t.UsedCachedTokens,
		UsedTurns:         t.UsedTurns,
		UsedCostCents:     float64(t.UsedCostMicrocents) / float64(MicrocentsPerCent),
		ActiveExecutionID: t.ActiveExecutionID,
		CreatedAt:         t.CreatedAt,
		UpdatedAt:         t.UpdatedAt,
		CompletedAt:       t.CompletedAt,
		Attribution: apiv1.Attribution{
			CreatedBy:            t.UserID,
			CreatedByDisplayName: t.CreatedByDisplayName,
			UpdatedBy:            t.UpdatedBy,
			UpdatedByDisplayName: t.UpdatedByDisplayName,
		},
	}
}

func executionToResponse(e *store.Execution) apiv1.ExecutionResponse {
	return apiv1.ExecutionResponse{
		ID:                    e.ID,
		TaskID:                e.TaskID,
		Namespace:             e.Namespace,
		ThreadID:              e.ThreadID,
		WorkspaceName:         e.WorkspaceName,
		AttemptNumber:         e.AttemptNumber,
		WorkerID:              e.WorkerID,
		LeaseName:             e.LeaseName,
		SandboxName:           e.SandboxName,
		ResolvedCredentialID:  e.ResolvedCredentialID,
		CredentialName:        e.CredentialName,
		CredentialService:     e.CredentialService,
		Status:                apiv1.ExecutionState(e.Status),
		PendingInputRequestID: e.PendingInputRequestID,
		ExitCode:              e.ExitCode,
		VerificationPassed:    e.VerificationPassed,
		VerificationOutput:    e.VerificationOutput,
		TamperDetected:        e.TamperDetected,
		DiffStat:              e.DiffStat,
		Diff:                  e.Diff,
		ErrorMessage:          e.ErrorMessage,
		LogBuffer:             e.LogBuffer,
		Response:              e.Response,
		UsedInputTokens:       e.UsedInputTokens,
		UsedOutputTokens:      e.UsedOutputTokens,
		UsedCachedTokens:      e.UsedCachedTokens,
		UsedTurns:             e.UsedTurns,
		UsedCostCents:         float64(e.UsedCostMicrocents) / float64(MicrocentsPerCent),
		StartedAt:             e.StartedAt,
		LastHeartbeatAt:       e.LastHeartbeatAt,
		CompletedAt:           e.CompletedAt,
		CreatedAt:             e.CreatedAt,
	}
}
