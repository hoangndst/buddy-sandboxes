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

	switch chi.RouteContext(ctx).RoutePattern() {
	case "/api/v1/admin/tasks":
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
		writeJSON(w, http.StatusOK, out)
	case "/api/v1/admin/agents":
		reader, ok := s.taskStore.(interface {
			ListAdminAgents(context.Context, store.TaskFilter) ([]store.Agent, error)
		})
		if !ok {
			http.Error(w, "Agent store unavailable", http.StatusServiceUnavailable)
			return
		}
		rows, err := reader.ListAdminAgents(ctx, filter)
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
		writeJSON(w, http.StatusOK, out)
	default:
		http.NotFound(w, r)
	}
}
