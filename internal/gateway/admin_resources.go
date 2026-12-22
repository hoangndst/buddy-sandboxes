package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type resourceCursor struct {
	Time time.Time `json:"time"`
	ID   string    `json:"id"`
}

func encodeResourceCursor(created time.Time, id string) string {
	b, _ := json.Marshal(resourceCursor{Time: created, ID: id})
	return base64.RawURLEncoding.EncodeToString(b)
}

func adminResourceFilter(r *http.Request) (store.TaskFilter, bool) {
	q := r.URL.Query()
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 99 {
			return store.TaskFilter{}, false
		}
		limit = n
	}
	var c resourceCursor
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		b, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(b, &c) != nil || c.ID == "" || c.Time.IsZero() {
			return store.TaskFilter{}, false
		}
	}
	return store.TaskFilter{
		UserID:     strings.TrimSpace(q.Get("user")),
		Namespace:  strings.TrimSpace(q.Get("namespace")),
		Limit:      limit + 1,
		BeforeTime: c.Time,
		BeforeID:   c.ID,
	}, true
}

func (s *Server) adminResources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor, ok := PrincipalFromContext(ctx)
	if !ok || actor.Role != roleAdmin {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	filter, ok := adminResourceFilter(r)
	if !ok {
		http.Error(w, "Invalid limit or cursor", http.StatusBadRequest)
		return
	}
	if scope, ok := ctx.Value(auditScopeContextKey{}).(*AuditScope); ok && scope != nil {
		scope.Namespace = filter.Namespace
	}
	if s.taskStore == nil {
		http.Error(w, "Task store unavailable", http.StatusServiceUnavailable)
		return
	}

	q := r.URL.Query()
	search, err := parseSearchQuery(q.Get("q"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	includeTotal, err := parseIncludeTotal(q.Get("includeTotal"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	wantTotal := filter.BeforeID == "" || includeTotal

	switch chi.RouteContext(ctx).RoutePattern() {
	case "/api/v1/admin/tasks":
		status, err := parseTaskStatusFilter(q.Get("status"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		filter.Search = search
		filter.Status = status
		rows, err := s.taskStore.ListTasks(ctx, filter)
		if err != nil {
			http.Error(w, "Could not list tasks", http.StatusInternalServerError)
			return
		}
		out := apiv1.ListTasksResponse{Tasks: make([]apiv1.TaskResponse, 0, len(rows))}
		for i := range rows {
			if i == filter.Limit-1 {
				out.NextCursor = encodeResourceCursor(rows[i-1].CreatedAt, rows[i-1].ID)
				break
			}
			out.Tasks = append(out.Tasks, taskToResponse(&rows[i]))
		}
		if wantTotal {
			if counter, ok := s.taskStore.(interface {
				CountTasks(context.Context, store.TaskFilter) (int, error)
			}); ok {
				total, err := counter.CountTasks(ctx, filter)
				if err != nil {
					http.Error(w, "Could not count tasks", http.StatusInternalServerError)
					return
				}
				out.Total = &total
			}
		}
		writeJSON(w, http.StatusOK, out)
	case "/api/v1/admin/agents":
		enabledFilter, err := parseAgentStatusFilter(q.Get("status"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		agentFilter := store.AgentFilter{
			Namespace:  filter.Namespace,
			UserID:     filter.UserID,
			Enabled:    enabledFilter,
			Search:     search,
			Limit:      filter.Limit,
			BeforeTime: filter.BeforeTime,
			BeforeID:   filter.BeforeID,
		}
		var rows []store.Agent
		if filtered, ok := s.taskStore.(interface {
			ListAgentsFiltered(context.Context, store.AgentFilter) ([]store.Agent, error)
		}); ok {
			rows, err = filtered.ListAgentsFiltered(ctx, agentFilter)
		} else {
			reader, ok := s.taskStore.(interface {
				ListAdminAgents(context.Context, store.TaskFilter) ([]store.Agent, error)
			})
			if !ok {
				http.Error(w, "Agent store unavailable", http.StatusServiceUnavailable)
				return
			}
			filter.Search = search
			rows, err = reader.ListAdminAgents(ctx, filter)
		}
		if err != nil {
			http.Error(w, "Could not list agents", http.StatusInternalServerError)
			return
		}
		out := apiv1.ListAgentsResponse{Agents: make([]apiv1.AgentResponse, 0, len(rows))}
		for i := range rows {
			if i == filter.Limit-1 {
				out.NextCursor = encodeResourceCursor(rows[i-1].CreatedAt, rows[i-1].ID)
				break
			}
			out.Agents = append(out.Agents, agentToResponse(&rows[i]))
		}
		if wantTotal {
			if counter, ok := s.taskStore.(interface {
				CountAgentsFiltered(context.Context, store.AgentFilter) (int, error)
			}); ok {
				total, err := counter.CountAgentsFiltered(ctx, agentFilter)
				if err != nil {
					http.Error(w, "Could not count agents", http.StatusInternalServerError)
					return
				}
				out.Total = &total
			}
		}
		writeJSON(w, http.StatusOK, out)
	default:
		http.NotFound(w, r)
	}
}
