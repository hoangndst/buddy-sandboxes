package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type memHarnessStore struct {
	mu        sync.Mutex
	harnesses map[string]store.Harness
	snapshots map[string][2]string // execID -> [harnessID, image]
}

func newMemHarnessStore() *memHarnessStore {
	builtins := agents.BuiltinHarnesses()
	m := &memHarnessStore{
		harnesses: make(map[string]store.Harness, len(builtins)),
		snapshots: make(map[string][2]string),
	}
	now := time.Now().UTC()
	for _, b := range builtins {
		m.harnesses[b.ID] = store.Harness{
			ID:                b.ID,
			Image:             b.Image,
			Entrypoint:        b.Entrypoint,
			Provider:          b.Provider,
			RequiresWorkspace: b.RequiresWorkspace,
			ModelAllowlist:    append([]string(nil), b.ModelAllowlist...),
			Builtin:           b.Builtin,
			SpecVersion:       b.SpecVersion,
			Enabled:           true,
			CreatedAt:         now,
			UpdatedAt:         now,
		}
	}
	return m
}

func (m *memHarnessStore) ListHarnesses(_ context.Context) ([]store.Harness, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.Harness, 0, len(m.harnesses))
	for _, h := range m.harnesses {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memHarnessStore) GetHarness(_ context.Context, id string) (*store.Harness, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.harnesses[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	copyH := h
	return &copyH, nil
}

func (m *memHarnessStore) UpdateHarness(_ context.Context, _ string, id string, patch store.HarnessUpdate) (*store.Harness, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.harnesses[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if h.Builtin && (patch.Entrypoint != nil || patch.Provider != nil || patch.RequiresWorkspace != nil || patch.HasModelAllowlist) {
		return nil, store.ErrBuiltinHarnessImmutable
	}
	if patch.Image == nil && patch.Entrypoint == nil && patch.Provider == nil && patch.RequiresWorkspace == nil && !patch.HasModelAllowlist && patch.Enabled == nil {
		return nil, store.ErrInvalidInput
	}
	if patch.Image != nil {
		trimmed := strings.TrimSpace(*patch.Image)
		if trimmed == "" {
			return nil, store.ErrInvalidInput
		}
		h.Image = trimmed
	}
	if patch.Enabled != nil {
		h.Enabled = *patch.Enabled
	}
	h.UpdatedAt = time.Now().UTC()
	m.harnesses[id] = h
	copyH := h
	return &copyH, nil
}

func (m *memHarnessStore) RecordExecutionHarness(_ context.Context, executionID, harnessID, harnessImage string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snapshots[executionID] = [2]string{harnessID, harnessImage}
	return nil
}

type contextPassthroughAuth struct{}

func (contextPassthroughAuth) Authenticate(r *http.Request) (string, error) {
	if p, ok := PrincipalFromContext(r.Context()); ok {
		return p.ID, nil
	}
	return "", http.ErrNoCookie
}

func (contextPassthroughAuth) GetUser(_ context.Context, id string) (identity.User, error) {
	role := identity.RoleUser
	if id == "usr_admin" {
		role = identity.RoleAdmin
	}
	return identity.User{
		Principal: identity.Principal{ID: id, Role: role, Namespace: "default"},
	}, nil
}

func TestAdminHarnessEndpoints(t *testing.T) {
	hs := newMemHarnessStore()
	auth := contextPassthroughAuth{}
	srv := NewServer(Config{
		Auth:         auth,
		UserGetter:   auth,
		TaskStore:    newMemTaskStore(),
		HarnessStore: hs,
	})

	userCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr_1", Role: identity.RoleUser})
	adminCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr_admin", Role: roleAdmin})

	// Non-admin rejected with 403.
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/admin/harnesses"},
		{http.MethodGet, "/api/v1/admin/harnesses/opencode"},
		{http.MethodPatch, "/api/v1/admin/harnesses/opencode"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil).WithContext(userCtx)
		w := httptest.NewRecorder()
		srv.router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s non-admin status = %d, want 403", tc.method, tc.path, w.Code)
		}
	}

	// Admin list returns all 5 builtins.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/harnesses", nil).WithContext(adminCtx)
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/admin/harnesses status = %d: %s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items []store.Harness `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(listResp.Items) != 5 {
		t.Fatalf("expected 5 harnesses, got %d", len(listResp.Items))
	}

	// Admin get single harness.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/admin/harnesses/hermes", nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/admin/harnesses/hermes status = %d: %s", w.Code, w.Body.String())
	}

	// Admin get missing harness -> 404.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/admin/harnesses/missing", nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("GET missing status = %d, want 404", w.Code)
	}

	// Builtin patch rejects entrypoint.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/admin/harnesses/opencode", bytes.NewBufferString(`{"entrypoint":"/bin/sh"}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("PATCH entrypoint on builtin status = %d, want 400", w.Code)
	}

	// Builtin patch allows image + enabled.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/admin/harnesses/opencode", bytes.NewBufferString(`{"image":"ghcr.io/example/opencode:v2","enabled":false}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH image+enabled status = %d: %s", w.Code, w.Body.String())
	}
	var updated store.Harness
	if err := json.Unmarshal(w.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal updated: %v", err)
	}
	if updated.Image != "ghcr.io/example/opencode:v2" || updated.Enabled {
		t.Fatalf("unexpected updated harness: %+v", updated)
	}

	// No create/delete endpoints.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/harnesses", bytes.NewBufferString(`{}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/v1/admin/harnesses status = %d, want 405", w.Code)
	}
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/admin/harnesses/opencode", nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /api/v1/admin/harnesses/opencode status = %d, want 405", w.Code)
	}
}

func TestDispatcherResolvesHarnessAndRecordsSnapshot(t *testing.T) {
	scheme := setupTestScheme(t)
	memStore := newMemTaskStore()
	hs := newMemHarnessStore()
	ctx := context.Background()

	// Disable codex to verify disabled harness is rejected.
	disabled := false
	if _, err := hs.UpdateHarness(ctx, "usr_admin", "codex", store.HarnessUpdate{Enabled: &disabled}); err != nil {
		t.Fatalf("disable codex: %v", err)
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	dispatcher := NewTaskDispatcher(memStore, fakeClient, &mockStreamExecutor{}, "worker-harness")
	dispatcher.SetCredentials(&mockProviderPolicy{hasResult: true}, &mockCapabilityLifecycle{})
	dispatcher.SetHarnesses(hs)

	task := &store.Task{ID: "task-h-1", UserID: "usr_1", Namespace: "default", WorkspaceName: "ws-1", Prompt: "hi"}
	exec := &store.Execution{ID: "exec-h-1", TaskID: "task-h-1"}
	codexProf := &store.AgentProfile{ID: "prof-codex", HarnessType: "codex", ModelName: "gpt-4o"}

	res, err := dispatcher.executeHarness(ctx, task, exec, codexProf)
	if err == nil || res.Status != statusFailed {
		t.Fatalf("expected disabled harness to fail, got res=%+v err=%v", res, err)
	}

	// Update opencode image in store and verify snapshot is recorded before acquireRunner.
	customImg := "ghcr.io/example/opencode:v9"
	if _, err := hs.UpdateHarness(ctx, "usr_admin", "opencode", store.HarnessUpdate{Image: &customImg}); err != nil {
		t.Fatalf("update opencode: %v", err)
	}

	// Pre-fail sandbox startup so acquireRunner returns quickly after snapshot is recorded.
	go func() {
		for i := 0; i < 50; i++ {
			time.Sleep(5 * time.Millisecond)
			var sbx sandboxesv1alpha1.Sandbox
			if err := fakeClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: "sbx-exec-h-2"}, &sbx); err == nil {
				sbx.Status.Phase = sandboxesv1alpha1.SandboxPhaseFailed
				_ = fakeClient.Status().Update(ctx, &sbx)
				return
			}
		}
	}()

	task2 := &store.Task{ID: "task-h-2", UserID: "usr_1", Namespace: "default", WorkspaceName: "ws-2", Prompt: "hi"}
	exec2 := &store.Execution{ID: "exec-h-2", TaskID: "task-h-2"}
	openCodeProf := &store.AgentProfile{ID: "prof-opencode", HarnessType: "opencode", ModelName: "claude-sonnet-4-5"}
	_, _ = dispatcher.executeHarness(ctx, task2, exec2, openCodeProf)

	snap, ok := hs.snapshots["exec-h-2"]
	if !ok {
		t.Fatal("expected execution harness snapshot to be recorded before acquireRunner")
	}
	if snap[0] != "opencode" || snap[1] != customImg {
		t.Fatalf("unexpected snapshot: %+v, want [opencode %s]", snap, customImg)
	}
}
