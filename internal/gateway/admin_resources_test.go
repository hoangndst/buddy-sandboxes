package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type adminReadFixture struct {
	TaskStore
	filter store.TaskFilter
}

func (f *adminReadFixture) ListTasks(_ context.Context, filter store.TaskFilter) ([]store.Task, error) {
	f.filter = filter
	return []store.Task{
		{ID: "task-b", Namespace: filter.Namespace, CreatedAt: time.Unix(500, 0)},
		{ID: "task-a", Namespace: filter.Namespace, CreatedAt: time.Unix(400, 0)},
	}, nil
}

func (f *adminReadFixture) ListAdminAgents(_ context.Context, filter store.TaskFilter) ([]store.Agent, error) {
	f.filter = filter
	return []store.Agent{
		{ID: "agent-b", OwnerNamespace: filter.Namespace, CreatedAt: time.Unix(500, 0)},
		{ID: "agent-a", OwnerNamespace: filter.Namespace, CreatedAt: time.Unix(400, 0)},
	}, nil
}

func TestAdminResourcesCrossNamespaceReads(t *testing.T) {
	f := &adminReadFixture{}
	s := &Server{taskStore: f}
	router := chi.NewRouter()
	router.Get("/api/v1/admin/agents", s.adminResources)
	router.Get("/api/v1/admin/tasks", s.adminResources)

	reqWithRole := func(path string, role identity.Role) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		ctx := WithPrincipal(WithTenantNamespace(req.Context(), "home-ns"), identity.Principal{ID: "actor-1", Role: role})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(ctx))
		return w
	}

	for _, kind := range []string{"agents", "tasks"} {
		path := "/api/v1/admin/" + kind
		if !sessionRouteRequiresAdmin(path) || !sessionRouteAllowed(http.MethodGet, path) || sessionRouteAllowed(http.MethodPost, path) {
			t.Fatalf("unexpected session route policy for %s", path)
		}
		if got := reqWithRole(path, identity.RoleUser); got.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for non-admin on %s, got %d", path, got.Code)
		}
		w := reqWithRole(path+"?namespace=team-other&user=u1&limit=1", roleAdmin)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 for admin on %s, got %d: %s", path, w.Code, w.Body.String())
		}
		var page struct {
			NextCursor string                `json:"nextCursor"`
			Tasks      []apiv1.TaskResponse  `json:"tasks"`
			Agents     []apiv1.AgentResponse `json:"agents"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode %s response: %v", path, err)
		}
		if page.NextCursor == "" || len(page.Tasks)+len(page.Agents) != 1 {
			t.Fatalf("unexpected pagination response for %s: %+v", path, page)
		}
		if f.filter.Namespace != "team-other" || f.filter.UserID != "u1" {
			t.Fatalf("expected namespace/user filter propagated, got %+v", f.filter)
		}
		if got := reqWithRole(path+"?limit=1&cursor="+page.NextCursor, roleAdmin); got.Code != http.StatusOK {
			t.Fatalf("expected 200 for cursor page on %s, got %d", path, got.Code)
		}
		if f.filter.BeforeTime.Unix() != 500 || f.filter.BeforeID == "" {
			t.Fatalf("expected cursor filter propagated, got %+v", f.filter)
		}
		if got := reqWithRole(path+"?cursor=invalid", roleAdmin); got.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid cursor on %s, got %d", path, got.Code)
		}
		if got := reqWithRole(path+"?limit=200", roleAdmin); got.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid limit on %s, got %d", path, got.Code)
		}
	}
}
