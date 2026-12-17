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
	IdentityDataStore
	filter store.TaskFilter
	audit  identity.NamespaceAuditRecord
}

func (f *adminReadFixture) RecordNamespaceAudit(_ context.Context, rec identity.NamespaceAuditRecord) error {
	f.audit = rec
	return nil
}
func (f *adminReadFixture) ListEnabledNamespaces(context.Context) ([]string, error) {
	return []string{"extra"}, nil
}
func (f *adminReadFixture) ListTasks(_ context.Context, filter store.TaskFilter) ([]store.Task, error) {
	f.filter = filter
	return []store.Task{{ID: "b", CreatedAt: time.Unix(500, 0)}, {ID: "a"}}, nil
}
func (f *adminReadFixture) ListAdminAgents(_ context.Context, filter store.TaskFilter) ([]store.Agent, error) {
	f.filter = filter
	return []store.Agent{{ID: "b", CreatedAt: time.Unix(500, 0)}, {ID: "a"}}, nil
}

func TestAdminResources(t *testing.T) {
	f := &adminReadFixture{}
	s := &Server{taskStore: f, identityStore: f}
	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler { return NamespaceAuditMiddleware(f, next) })
	get := func(path string, role identity.Role) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		ctx := WithPrincipal(WithTenantNamespace(req.Context(), "home"), identity.Principal{Role: role, ID: "reader"})
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(ctx))
		return w
	}
	for _, kind := range []string{"agents", "tasks", "namespaces", "sandboxes"} {
		path := "/api/v1/admin/" + kind
		router.Get(path, s.adminResources)
		if !sessionRouteRequiresAdmin(path) || !sessionRouteAllowed("GET", path) || sessionRouteAllowed("POST", path) {
			t.Fatal(path)
		}
		if got := get(path, "user"); got.Code != 403 {
			t.Fatalf("%s: %d", path, got.Code)
		}
	}
	if got := get("/api/v1/admin/namespaces", roleAdmin); got.Code != 200 || got.Body.String() != "{\"items\":[\"extra\"]}\n" {
		t.Fatal(got)
	}
	if got := get("/api/v1/admin/sandboxes?namespace=unknown", roleAdmin); got.Code != 404 {
		t.Fatal(got)
	}
	for _, kind := range []string{"agents", "tasks"} {
		path := "/api/v1/admin/" + kind + "?namespace=extra&user=u&limit=1"
		w := get(path, roleAdmin)
		var page struct {
			NextCursor string
			Tasks      []apiv1.TaskResponse
			Agents     []apiv1.AgentResponse
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || page.NextCursor == "" || len(page.Tasks)+len(page.Agents) != 1 {
			t.Fatal(w)
		}
		if f.filter.UserID != "u" || f.filter.Namespace != "extra" || f.audit.Namespace != "extra" || f.audit.ActorUserID != "reader" {
			t.Fatal(f)
		}
		if got := get(path+"&cursor="+page.NextCursor, roleAdmin); got.Code != 200 || f.filter.BeforeID != "b" || f.filter.BeforeTime.Unix() != 500 {
			t.Fatal(got)
		}
		if got := get(path+"&cursor=bad", roleAdmin); got.Code != 400 {
			t.Fatal(got)
		}
	}
}
