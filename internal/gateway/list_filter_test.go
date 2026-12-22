package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type listFilterMockTaskStore struct {
	TaskStore
	tasks           []store.Task
	agents          []store.Agent
	lastTaskFilter  store.TaskFilter
	lastAgentFilter store.AgentFilter
}

func (m *listFilterMockTaskStore) ListTasks(_ context.Context, filter store.TaskFilter) ([]store.Task, error) {
	m.lastTaskFilter = filter
	return m.tasks, nil
}
func (m *listFilterMockTaskStore) CountTasks(_ context.Context, filter store.TaskFilter) (int, error) {
	m.lastTaskFilter = filter
	return len(m.tasks), nil
}
func (m *listFilterMockTaskStore) ListAgents(_ context.Context) ([]store.Agent, error) {
	return m.agents, nil
}

const testOwnerKindNamespace = "namespace"

func (m *listFilterMockTaskStore) ListAgentsFiltered(_ context.Context, filter store.AgentFilter) ([]store.Agent, error) {
	m.lastAgentFilter = filter
	out := make([]store.Agent, 0, len(m.agents))
	for _, a := range m.agents {
		if filter.IncludePlatformGlobal {
			ownerOK := (a.OwnerKind == "platform" && (a.OwnerNamespace == "" || (filter.OwnerNamespace != "" && a.OwnerNamespace == filter.OwnerNamespace))) ||
				(a.OwnerKind == testOwnerKindNamespace && filter.OwnerNamespace != "" && a.OwnerNamespace == filter.OwnerNamespace)
			if !ownerOK {
				continue
			}
		} else if filter.Namespace != "" && a.OwnerNamespace != filter.Namespace {
			continue
		}
		if filter.Enabled != nil && a.Enabled != *filter.Enabled {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}
func (m *listFilterMockTaskStore) CountAgentsFiltered(ctx context.Context, filter store.AgentFilter) (int, error) {
	rows, err := m.ListAgentsFiltered(ctx, filter)
	return len(rows), err
}

func withPrincipalAndNS(r *http.Request, p identity.Principal) *http.Request {
	ctx := WithPrincipal(r.Context(), p)
	ctx = WithTenantNamespace(ctx, "ns-a")
	return r.WithContext(ctx)
}

func TestListTasksHandler_ValidationAndTotalZero(t *testing.T) {
	ms := &listFilterMockTaskStore{tasks: nil}
	h := NewTaskHandlers(nil, ms, nil)
	p := identity.Principal{ID: "u1", Role: identity.RoleUser, Namespace: "ns-a"}

	// q > 128 returns 400.
	longQ := strings.Repeat("a", 129)
	req := withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/tasks?q="+longQ, nil), p)
	rec := httptest.NewRecorder()
	h.ListTasksHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("q>128 status = %d, want 400", rec.Code)
	}

	// Malformed limit returns 400.
	req = withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/tasks?limit=abc", nil), p)
	rec = httptest.NewRecorder()
	h.ListTasksHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad limit status = %d, want 400", rec.Code)
	}

	// Invalid status returns 400.
	req = withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/tasks?status=bogus", nil), p)
	rec = httptest.NewRecorder()
	h.ListTasksHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad status status = %d, want 400", rec.Code)
	}

	// Empty result explicitly includes "total":0.
	req = withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/tasks?q=none&status=running", nil), p)
	rec = httptest.NewRecorder()
	h.ListTasksHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"total":0`) {
		t.Fatalf("expected explicit total:0 in JSON, got %s", rec.Body.String())
	}
}

func TestListAgentsHandler_StatusFilterAndRBACParity(t *testing.T) {
	now := time.Now()
	hid := "codex"
	ms := &listFilterMockTaskStore{
		agents: []store.Agent{
			{ID: "a-plat", Name: "Platform", HarnessID: &hid, OwnerKind: "platform", OwnerNamespace: "", Enabled: true, CreatedAt: now},
			{ID: "a-own-on", Name: "Own On", HarnessID: &hid, OwnerKind: testOwnerKindNamespace, OwnerNamespace: "ns-a", Enabled: true, CreatedAt: now},
			{ID: "a-own-off", Name: "Own Off", HarnessID: &hid, OwnerKind: testOwnerKindNamespace, OwnerNamespace: "ns-a", Enabled: false, CreatedAt: now},
			{ID: "a-foreign", Name: "Foreign", HarnessID: &hid, OwnerKind: testOwnerKindNamespace, OwnerNamespace: "ns-b", Enabled: true, CreatedAt: now},
		},
	}
	h := NewTaskHandlers(nil, ms, nil)
	p := identity.Principal{ID: "u1", Role: identity.RoleUser, Namespace: "ns-a"}

	// Invalid status returns 400.
	req := withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/agents?status=running", nil), p)
	rec := httptest.NewRecorder()
	h.ListAgentsHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=running got %d, want 400", rec.Code)
	}

	// q > 128 returns 400.
	req = withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/agents?q="+strings.Repeat("x", 129), nil), p)
	rec = httptest.NewRecorder()
	h.ListAgentsHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("q>128 got %d, want 400", rec.Code)
	}

	// Non-admin sees platform + own ns only (3 total, foreign excluded).
	req = withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/agents", nil), p)
	rec = httptest.NewRecorder()
	h.ListAgentsHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var resp apiv1.ListAgentsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Total == nil || *resp.Total != 3 || len(resp.Agents) != 3 {
		t.Fatalf("got len=%d total=%v, want 3", len(resp.Agents), resp.Total)
	}

	// status=disabled returns only a-own-off.
	req = withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/agents?status=disabled", nil), p)
	rec = httptest.NewRecorder()
	h.ListAgentsHandler(rec, req)
	resp = apiv1.ListAgentsResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if resp.Total == nil || *resp.Total != 1 || len(resp.Agents) != 1 || resp.Agents[0].ID != "a-own-off" {
		t.Fatalf("status=disabled got %+v", resp)
	}
}

type mockAuditListerStore struct {
	NamespaceMembershipStore
	lastFilter identity.NamespaceAuditFilter
	page       identity.NamespaceAuditPage
}

func (m *mockAuditListerStore) ListNamespaceAuditEvents(_ context.Context, filter identity.NamespaceAuditFilter) (identity.NamespaceAuditPage, error) {
	m.lastFilter = filter
	return m.page, nil
}

func TestListAuditEvents_SearchAndIncludeTotal(t *testing.T) {
	ms := &mockAuditListerStore{
		page: identity.NamespaceAuditPage{Items: nil, Total: nil},
	}
	h := NewNamespaceHandlers(ms)
	admin := identity.Principal{ID: "admin", Role: identity.RoleAdmin}

	// q > 128 returns 400.
	r := chi.NewRouter()
	r.Get("/api/v1/namespaces/{namespace}/audit", h.ListAuditEvents)

	req := withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/namespaces/ns-a/audit?q="+strings.Repeat("z", 129), nil), admin)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("audit q>128 got %d, want 400", rec.Code)
	}

	// Valid search + includeTotal=true forwarded to store; nil total omitted in JSON.
	req = withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/namespaces/ns-a/audit?q=login&cursor=abc&includeTotal=true", nil), admin)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit got %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if ms.lastFilter.Search != "login" || !ms.lastFilter.IncludeTotal {
		t.Fatalf("unexpected filter forwarded: %+v", ms.lastFilter)
	}
	if strings.Contains(rec.Body.String(), `"total"`) {
		t.Fatalf("expected nil total to be omitted, got %s", rec.Body.String())
	}

	// Explicit zero total is serialized.
	zero := 0
	ms.page.Total = &zero
	req = withPrincipalAndNS(httptest.NewRequest(http.MethodGet, "/api/v1/namespaces/ns-a/audit", nil), admin)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"total":0`) {
		t.Fatalf("expected explicit total:0, got %s", rec.Body.String())
	}
}
