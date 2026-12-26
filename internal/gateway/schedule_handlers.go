package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const msgThreadNotFound = "Thread not found"

type scheduleStore interface {
	CreateSchedule(ctx context.Context, s store.Schedule) (*store.Schedule, error)
	GetSchedule(ctx context.Context, namespace, id string) (*store.Schedule, error)
	ListSchedules(ctx context.Context, namespace string) ([]store.Schedule, error)
	UpdateSchedule(ctx context.Context, namespace, id string, patch store.SchedulePatch) (*store.Schedule, error)
	DeleteSchedule(ctx context.Context, namespace, id string) error
	TriggerScheduleNow(ctx context.Context, namespace, id, actorUserID string) (*store.ScheduleTriggerResult, error)
}

// ScheduleRouter returns a Chi router for /schedules CRUD and manual trigger operations.
func (h *TaskHandlers) ScheduleRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/", h.ListSchedulesHandler)
	r.Post("/", h.CreateScheduleHandler)
	r.Route("/{id}", func(sr chi.Router) {
		sr.Get("/", func(w http.ResponseWriter, r *http.Request) {
			h.GetScheduleHandler(w, r, chi.URLParam(r, "id"))
		})
		sr.Patch("/", func(w http.ResponseWriter, r *http.Request) {
			h.UpdateScheduleHandler(w, r, chi.URLParam(r, "id"))
		})
		sr.Delete("/", func(w http.ResponseWriter, r *http.Request) {
			h.DeleteScheduleHandler(w, r, chi.URLParam(r, "id"))
		})
		sr.Post("/trigger", func(w http.ResponseWriter, r *http.Request) {
			h.TriggerScheduleHandler(w, r, chi.URLParam(r, "id"))
		})
		sr.Get("/runs", func(w http.ResponseWriter, r *http.Request) {
			h.ListScheduleRunsHandler(w, r, chi.URLParam(r, "id"))
		})
	})
	return r
}

func (h *TaskHandlers) scheduleStoreOrError(w http.ResponseWriter) (scheduleStore, bool) {
	ss, ok := h.store.(scheduleStore)
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "Schedule store unavailable")
		return nil, false
	}
	return ss, true
}

func scheduleToResponse(s *store.Schedule) apiv1.ScheduleResponse {
	return apiv1.ScheduleResponse{
		ID:                      s.ID,
		Namespace:               s.Namespace,
		UserID:                  s.UserID,
		Name:                    s.Name,
		CronExpr:                s.CronExpr,
		Timezone:                s.Timezone,
		AgentID:                 s.AgentID,
		ThreadID:                s.ThreadID,
		WorkspaceName:           s.WorkspaceName,
		Prompt:                  s.Prompt,
		ConcurrencyPolicy:       s.ConcurrencyPolicy,
		StartingDeadlineSeconds: s.StartingDeadlineSeconds,
		PreWakeSeconds:          s.PreWakeSeconds,
		Suspended:               s.Suspended,
		NextRunAt:               s.NextRunAt,
		PreWakeAt:               s.PreWakeAt,
		PreWokenForRunAt:        s.PreWokenForRunAt,
		LastRunAt:               s.LastRunAt,
		LastTaskID:              s.LastTaskID,
		CreatedAt:               s.CreatedAt,
		UpdatedAt:               s.UpdatedAt,
	}
}

func (h *TaskHandlers) validateScheduleThread(r *http.Request, ns string, threadID *string) (int, string) {
	if threadID == nil || strings.TrimSpace(*threadID) == "" {
		return 0, ""
	}
	ts, ok := h.threadStore()
	if !ok {
		return http.StatusServiceUnavailable, "Thread store unavailable"
	}
	th, err := ts.GetThread(r.Context(), strings.TrimSpace(*threadID))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return http.StatusBadRequest, msgThreadNotFound
		}
		return http.StatusInternalServerError, msgInternalServerError
	}
	if th.Namespace != ns {
		return http.StatusForbidden, "Forbidden: thread belongs to another namespace"
	}
	return 0, ""
}

// ListSchedulesHandler lists schedules in the active tenant namespace.
func (h *TaskHandlers) ListSchedulesHandler(w http.ResponseWriter, r *http.Request) {
	ss, ok := h.scheduleStoreOrError(w)
	if !ok {
		return
	}
	_, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	items, err := ss.ListSchedules(r.Context(), ns)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	out := apiv1.ListSchedulesResponse{Schedules: make([]apiv1.ScheduleResponse, 0, len(items))}
	for i := range items {
		out.Schedules = append(out.Schedules, scheduleToResponse(&items[i]))
	}
	writeJSON(w, http.StatusOK, out)
}

// GetScheduleHandler retrieves a schedule by ID in the active tenant namespace.
func (h *TaskHandlers) GetScheduleHandler(w http.ResponseWriter, r *http.Request, id string) {
	ss, ok := h.scheduleStoreOrError(w)
	if !ok {
		return
	}
	_, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	item, err := ss.GetSchedule(r.Context(), ns, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Schedule not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, scheduleToResponse(item))
}

// CreateScheduleHandler creates a recurring schedule in the active tenant namespace.
func (h *TaskHandlers) CreateScheduleHandler(w http.ResponseWriter, r *http.Request) {
	ss, ok := h.scheduleStoreOrError(w)
	if !ok {
		return
	}
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	var req apiv1.CreateScheduleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.CronExpr = strings.TrimSpace(req.CronExpr)
	req.Timezone = strings.TrimSpace(req.Timezone)
	if req.Timezone == "" {
		req.Timezone = "UTC"
	}
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.WorkspaceName = strings.TrimSpace(req.WorkspaceName)
	if req.ConcurrencyPolicy == "" {
		req.ConcurrencyPolicy = store.ConcurrencyForbid
	}
	if req.Name == "" || req.CronExpr == "" || req.Prompt == "" {
		writeJSONError(w, http.StatusBadRequest, "name, cronExpr, and prompt are required")
		return
	}

	preWake := store.DefaultPreWakeSeconds
	if req.PreWakeSeconds != nil {
		preWake = *req.PreWakeSeconds
	}
	if err := store.ValidateScheduleFields(req.CronExpr, req.Timezone, req.ConcurrencyPolicy, req.StartingDeadlineSeconds, preWake); err != nil {
		if errors.Is(err, store.ErrInvalidInput) {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}

	agentID, status, msg := h.validateTaskAgent(r, principal, ns, req.AgentID)
	if status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	if thStatus, thMsg := h.validateScheduleThread(r, ns, req.ThreadID); thStatus != 0 {
		writeJSONError(w, thStatus, thMsg)
		return
	}

	var threadID *string
	if req.ThreadID != nil && strings.TrimSpace(*req.ThreadID) != "" {
		v := strings.TrimSpace(*req.ThreadID)
		threadID = &v
	}
	suspended := false
	if req.Suspended != nil {
		suspended = *req.Suspended
	}
	var userID *string
	if principal.ID != "" {
		uid := principal.ID
		userID = &uid
	}

	created, err := ss.CreateSchedule(r.Context(), store.Schedule{
		ID:                      generateID("sched"),
		Namespace:               ns,
		UserID:                  userID,
		Name:                    req.Name,
		CronExpr:                req.CronExpr,
		Timezone:                req.Timezone,
		AgentID:                 agentID,
		ThreadID:                threadID,
		WorkspaceName:           req.WorkspaceName,
		Prompt:                  req.Prompt,
		ConcurrencyPolicy:       req.ConcurrencyPolicy,
		StartingDeadlineSeconds: req.StartingDeadlineSeconds,
		PreWakeSeconds:          preWake,
		Suspended:               suspended,
	})
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeJSONError(w, http.StatusConflict, "Schedule with this name already exists")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, scheduleToResponse(created))
}

// UpdateScheduleHandler updates an existing schedule by ID.
func (h *TaskHandlers) UpdateScheduleHandler(w http.ResponseWriter, r *http.Request, id string) {
	ss, ok := h.scheduleStoreOrError(w)
	if !ok {
		return
	}
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	var req apiv1.UpdateScheduleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}

	if req.AgentID != nil {
		agentID, status, msg := h.validateTaskAgent(r, principal, ns, *req.AgentID)
		if status != 0 {
			writeJSONError(w, status, msg)
			return
		}
		req.AgentID = &agentID
	}
	if thStatus, thMsg := h.validateScheduleThread(r, ns, req.ThreadID); thStatus != 0 {
		writeJSONError(w, thStatus, thMsg)
		return
	}

	updated, err := ss.UpdateSchedule(r.Context(), ns, id, store.SchedulePatch{
		Name:                    req.Name,
		CronExpr:                req.CronExpr,
		Timezone:                req.Timezone,
		AgentID:                 req.AgentID,
		ThreadID:                req.ThreadID,
		WorkspaceName:           req.WorkspaceName,
		Prompt:                  req.Prompt,
		ConcurrencyPolicy:       req.ConcurrencyPolicy,
		StartingDeadlineSeconds: req.StartingDeadlineSeconds,
		PreWakeSeconds:          req.PreWakeSeconds,
		Suspended:               req.Suspended,
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Schedule not found")
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeJSONError(w, http.StatusConflict, "Schedule with this name already exists")
			return
		}
		if errors.Is(err, store.ErrInvalidInput) {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, scheduleToResponse(updated))
}

// DeleteScheduleHandler deletes a schedule by ID.
func (h *TaskHandlers) DeleteScheduleHandler(w http.ResponseWriter, r *http.Request, id string) {
	ss, ok := h.scheduleStoreOrError(w)
	if !ok {
		return
	}
	_, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	if err := ss.DeleteSchedule(r.Context(), ns, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Schedule not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// TriggerScheduleHandler manually triggers a schedule immediately.
func (h *TaskHandlers) TriggerScheduleHandler(w http.ResponseWriter, r *http.Request, id string) {
	ss, ok := h.scheduleStoreOrError(w)
	if !ok {
		return
	}
	principal, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	res, err := ss.TriggerScheduleNow(r.Context(), ns, id, principal.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Schedule not found")
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeJSONError(w, http.StatusConflict, "Schedule already has an active run and concurrencyPolicy is Forbid")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	if h.dispatcher != nil {
		for _, tid := range res.CancelledTaskIDs {
			h.dispatcher.CancelTaskExecution(tid)
		}
	}
	task, err := h.store.GetTask(r.Context(), res.TaskID)
	if err != nil {
		writeJSON(w, http.StatusCreated, map[string]string{
			"id":          res.TaskID,
			"executionId": res.ExecutionID,
			"scheduleId":  res.ScheduleID,
		})
		return
	}
	writeJSON(w, http.StatusCreated, taskToResponse(task))
}

// ListScheduleRunsHandler lists task runs spawned by a schedule in the active tenant namespace.
func (h *TaskHandlers) ListScheduleRunsHandler(w http.ResponseWriter, r *http.Request, id string) {
	ss, ok := h.scheduleStoreOrError(w)
	if !ok {
		return
	}
	_, ns, ok := h.requirePrincipal(w, r)
	if !ok {
		return
	}
	if _, err := ss.GetSchedule(r.Context(), ns, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Schedule not found")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}

	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 99 {
			writeJSONError(w, http.StatusBadRequest, "limit must be between 1 and 99")
			return
		}
		limit = n
	}
	var c resourceCursor
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(b, &c) != nil || c.ID == "" || c.Time.IsZero() {
			writeJSONError(w, http.StatusBadRequest, "Invalid cursor")
			return
		}
	}
	status, err := parseTaskStatusFilter(q.Get("status"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	includeTotal, err := parseIncludeTotal(q.Get("includeTotal"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	filter := store.TaskFilter{
		Namespace:  ns,
		ScheduleID: id,
		Status:     status,
		Limit:      limit + 1,
		BeforeTime: c.Time,
		BeforeID:   c.ID,
	}
	rows, err := h.store.ListTasks(r.Context(), filter)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	out := apiv1.ListTasksResponse{Tasks: make([]apiv1.TaskResponse, 0, len(rows))}
	for i := range rows {
		if i == limit {
			out.NextCursor = encodeResourceCursor(rows[i-1].CreatedAt, rows[i-1].ID)
			break
		}
		out.Tasks = append(out.Tasks, taskToResponse(&rows[i]))
	}
	if filter.BeforeID == "" || includeTotal {
		if counter, ok := h.store.(interface {
			CountTasks(context.Context, store.TaskFilter) (int, error)
		}); ok {
			total, err := counter.CountTasks(r.Context(), filter)
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
				return
			}
			out.Total = &total
		}
	}
	writeJSON(w, http.StatusOK, out)
}
