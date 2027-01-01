package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

type memHarnessStore struct {
	mu        sync.Mutex
	harnesses map[string]store.Harness
	snapshots map[string][2]string // execID -> [harnessID, image]
	inUse     map[string]bool
}

func newMemHarnessStore() *memHarnessStore {
	builtins := agents.BuiltinHarnesses()
	m := &memHarnessStore{
		harnesses: make(map[string]store.Harness, len(builtins)),
		snapshots: make(map[string][2]string),
		inUse:     make(map[string]bool),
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
	if h.Builtin && (patch.Entrypoint != nil || patch.Provider != nil || patch.RequiresWorkspace != nil || patch.HasModelAllowlist || patch.HasAllowedNamespaces) {
		return nil, store.ErrBuiltinHarnessImmutable
	}
	if !h.Builtin && (patch.Image != nil || patch.Entrypoint != nil || patch.Provider != nil) {
		return nil, store.ErrCustomHarnessImmutable
	}
	if patch.Image == nil && patch.Entrypoint == nil && patch.Provider == nil && patch.RequiresWorkspace == nil && !patch.HasModelAllowlist && !patch.HasAllowedNamespaces && patch.Enabled == nil {
		return nil, store.ErrInvalidInput
	}
	if patch.Image != nil {
		trimmed := strings.TrimSpace(*patch.Image)
		if trimmed == "" {
			return nil, store.ErrInvalidInput
		}
		h.Image = trimmed
	}
	if patch.RequiresWorkspace != nil {
		h.RequiresWorkspace = *patch.RequiresWorkspace
	}
	if patch.HasModelAllowlist {
		h.ModelAllowlist = append([]string(nil), patch.ModelAllowlist...)
	}
	if patch.HasAllowedNamespaces {
		h.AllowedNamespaces = append([]string(nil), patch.AllowedNamespaces...)
	}
	if patch.Enabled != nil {
		h.Enabled = *patch.Enabled
	}
	h.UpdatedAt = time.Now().UTC()
	m.harnesses[id] = h
	copyH := h
	return &copyH, nil
}

func (m *memHarnessStore) CreateHarness(_ context.Context, _ string, harness store.Harness) (*store.Harness, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if harness.Builtin {
		return nil, store.ErrInvalidInput
	}
	if _, exists := m.harnesses[harness.ID]; exists {
		return nil, store.ErrConflict
	}
	now := time.Now().UTC()
	harness.CreatedAt = now
	harness.UpdatedAt = now
	m.harnesses[harness.ID] = harness
	copyH := harness
	return &copyH, nil
}

func (m *memHarnessStore) DeleteHarness(_ context.Context, _ string, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.harnesses[id]
	if !ok {
		return store.ErrNotFound
	}
	if h.Builtin {
		return store.ErrBuiltinHarnessDeleteForbidden
	}
	if m.inUse[id] {
		return store.ErrHarnessInUse
	}
	delete(m.harnesses, id)
	return nil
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
	ns := defaultTenantNamespace
	if id == "usr_teama" {
		ns = "team-a"
	}
	return identity.User{
		Principal: identity.Principal{ID: id, Role: role, Namespace: ns},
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

	// POST is forbidden when BUDDY_CUSTOM_HARNESSES is disabled; DELETE builtin is forbidden.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/harnesses", bytes.NewBufferString(`{}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("POST /api/v1/admin/harnesses status = %d, want 403", w.Code)
	}
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/admin/harnesses/opencode", nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("DELETE /api/v1/admin/harnesses/opencode status = %d, want 403", w.Code)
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
	codexProf := &store.Agent{ID: "prof-codex", HarnessType: "codex", ModelName: "gpt-4o"}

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
	openCodeProf := &store.Agent{ID: "prof-opencode", HarnessType: "opencode", ModelName: "claude-sonnet-4-5"}
	_, _ = dispatcher.executeHarness(ctx, task2, exec2, openCodeProf)

	snap, ok := hs.snapshots["exec-h-2"]
	if !ok {
		t.Fatal("expected execution harness snapshot to be recorded before acquireRunner")
	}
	if snap[0] != "opencode" || snap[1] != customImg {
		t.Fatalf("unexpected snapshot: %+v, want [opencode %s]", snap, customImg)
	}
}

func TestAdminCustomHarnessLifecycle(t *testing.T) {
	hs := newMemHarnessStore()
	auth := contextPassthroughAuth{}
	adminCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr_admin", Role: roleAdmin})
	validImg := "ghcr.io/buddy-org/agent@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	// Fail closed when enabled=true but runtime class / allowlist are missing.
	srvMissingCfg := NewServer(Config{
		Auth:            auth,
		UserGetter:      auth,
		TaskStore:       newMemTaskStore(),
		HarnessStore:    hs,
		CustomHarnesses: CustomHarnessConfig{Enabled: true},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/harnesses", bytes.NewBufferString(`{"name":"my-agent","image":"`+validImg+`"}`)).WithContext(adminCtx)
	w := httptest.NewRecorder()
	srvMissingCfg.router.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST without allowlist/runtimeclass status = %d, want 503", w.Code)
	}

	// Properly configured custom harnesses.
	srv := NewServer(Config{
		Auth:         auth,
		UserGetter:   auth,
		TaskStore:    newMemTaskStore(),
		HarnessStore: hs,
		CustomHarnesses: CustomHarnessConfig{
			Enabled:           true,
			RegistryAllowlist: []string{"ghcr.io/buddy-org"},
			RuntimeClassName:  "kata",
		},
	})

	// Reject unknown fields (closed schema, e.g. client-supplied id).
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/harnesses", bytes.NewBufferString(`{"id":"custom-id","name":"my-agent","image":"`+validImg+`"}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST with unknown field status = %d, want 400", w.Code)
	}

	// Reject unpinned or unlisted image.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/harnesses", bytes.NewBufferString(`{"name":"my-agent","image":"ghcr.io/buddy-org/agent:latest"}`)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("POST unpinned image status = %d, want 400", w.Code)
	}

	// Valid create returns 201 with server-generated ID.
	payload := `{"name":"my-agent","image":"` + validImg + `","entrypoint":"/usr/local/bin/agent","provider":"openai","allowedNamespaces":["team-a"]}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/harnesses", bytes.NewBufferString(payload)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST valid custom harness status = %d: %s", w.Code, w.Body.String())
	}
	var created store.Harness
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created: %v", err)
	}
	if !strings.HasPrefix(created.ID, "harness-") || created.Builtin || created.Name != "my-agent" {
		t.Fatalf("unexpected created harness: %+v", created)
	}

	// Admin can create an agent referencing the registered custom harnessId.
	profPayload := `{"name":"custom-prof","harnessId":"` + created.ID + `","ownerKind":"platform","modelName":"gpt-5"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/agents", bytes.NewBufferString(profPayload)).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/agents with harnessId status = %d: %s", w.Code, w.Body.String())
	}
	var profResp struct {
		HarnessID string `json:"harnessId"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &profResp); err != nil {
		t.Fatalf("unmarshal agent response: %v", err)
	}
	if profResp.HarnessID != created.ID {
		t.Fatalf("unexpected agent harnessId: %+v", profResp)
	}

	// In-use custom harness returns 409 Conflict on DELETE.
	hs.mu.Lock()
	hs.inUse[created.ID] = true
	hs.mu.Unlock()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/admin/harnesses/"+created.ID, nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("DELETE in-use harness status = %d, want 409", w.Code)
	}

	// Unused custom harness returns 204 No Content on DELETE.
	hs.mu.Lock()
	delete(hs.inUse, created.ID)
	hs.mu.Unlock()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/admin/harnesses/"+created.ID, nil).WithContext(adminCtx)
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("DELETE unused custom harness status = %d, want 204", w.Code)
	}
}

func TestTaskSubmissionNamespaceGating(t *testing.T) {
	ts := newMemTaskStore()
	hs := newMemHarnessStore()
	auth := contextPassthroughAuth{}
	customCfg := CustomHarnessConfig{
		Enabled:           true,
		RegistryAllowlist: []string{"ghcr.io/buddy-org"},
		RuntimeClassName:  "kata",
	}

	_, err := hs.CreateHarness(context.Background(), "usr_admin", store.Harness{
		ID:                "harness-ns-gated",
		Name:              "ns-gated",
		Image:             "ghcr.io/buddy-org/agent@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Entrypoint:        "/etc/buddy/agent/run.sh",
		Provider:          "openai",
		RequiresWorkspace: true,
		AllowedNamespaces: []string{"team-a"},
		Enabled:           true,
	})
	if err != nil {
		t.Fatalf("CreateHarness: %v", err)
	}
	hID := "harness-ns-gated"
	if err := ts.CreateAgent(context.Background(), &store.Agent{
		ID:          "prof-custom-ns",
		Name:        "custom-ns",
		HarnessType: "custom",
		HarnessID:   &hID,
		OwnerKind:   "platform",
		Enabled:     true,
		ModelName:   "gpt-5",
	}); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}

	srv := NewServer(Config{
		Auth:            auth,
		UserGetter:      auth,
		TaskStore:       ts,
		HarnessStore:    hs,
		CustomHarnesses: customCfg,
	})

	// Disallowed namespace ("default") -> 403 Forbidden.
	userDefaultCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr_1", Role: identity.RoleUser, Namespace: "default"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"workspaceName":"ws-1","prompt":"hi","agentId":"prof-custom-ns"}`)).WithContext(userDefaultCtx)
	req.Header.Set("Idempotency-Key", "idem-ns-1")
	w := httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("POST /api/v1/tasks in disallowed namespace status = %d, want 403: %s", w.Code, w.Body.String())
	}

	// Allowed namespace ("team-a") -> 201 Created.
	adminTeamACtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr_admin", Role: roleAdmin})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"workspaceName":"ws-1","namespace":"team-a","prompt":"hi","agentId":"prof-custom-ns"}`)).WithContext(adminTeamACtx)
	req.Header.Set("Idempotency-Key", "idem-ns-2")
	w = httptest.NewRecorder()
	srv.router.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/tasks in allowed namespace status = %d, want 201: %s", w.Code, w.Body.String())
	}
}

func TestTaskDispatcherCustomHarnessHardening(t *testing.T) {
	scheme := setupTestScheme(t)
	memStore := newMemTaskStore()
	hs := newMemHarnessStore()
	ctx := context.Background()

	customImg := "ghcr.io/buddy-org/agent@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	hID := "harness-hardened"
	if _, err := hs.CreateHarness(ctx, "usr_admin", store.Harness{
		ID:                hID,
		Name:              "hardened",
		Image:             customImg,
		Entrypoint:        "/usr/local/bin/run",
		Provider:          "openai",
		RequiresWorkspace: true,
		AllowedNamespaces: []string{"team-a"},
		Enabled:           true,
	}); err != nil {
		t.Fatalf("CreateHarness: %v", err)
	}

	var capturedSbx *sandboxesv1alpha1.Sandbox
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).
		WithStatusSubresource(&sandboxesv1alpha1.Sandbox{}).
		WithInterceptorFuncs(interceptor.Funcs{
			Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				if err := c.Create(ctx, obj, opts...); err != nil {
					return err
				}
				if sbx, ok := obj.(*sandboxesv1alpha1.Sandbox); ok {
					capturedSbx = sbx.DeepCopy()
					failed := sbx.DeepCopy()
					failed.Status.Phase = sandboxesv1alpha1.SandboxPhaseFailed
					return c.Status().Update(ctx, failed)
				}
				return nil
			},
		}).Build()
	dispatcher := NewTaskDispatcher(memStore, fakeClient, &mockStreamExecutor{}, "worker-hardened")
	dispatcher.SetCredentials(&mockProviderPolicy{hasResult: true}, &mockCapabilityLifecycle{})
	dispatcher.SetHarnesses(hs)
	dispatcher.SetCustomHarnesses(CustomHarnessConfig{
		Enabled:           true,
		RegistryAllowlist: []string{"ghcr.io/buddy-org"},
		RuntimeClassName:  "kata",
	})

	task := &store.Task{ID: "task-custom-1", UserID: "usr_1", Namespace: "team-a", WorkspaceName: "ws-1", Prompt: "hi", IdempotencyKey: "idem-custom-1", MaxAttempts: 1}
	if _, _, err := memStore.CreateTask(ctx, task, "exec-custom-1"); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	exec := &store.Execution{ID: "exec-custom-1", TaskID: "task-custom-1"}
	prof := &store.Agent{ID: "prof-custom", HarnessType: "custom", HarnessID: &hID, ModelName: "gpt-5"}
	res, runErr := dispatcher.executeHarness(ctx, task, exec, prof)

	if capturedSbx == nil {
		t.Fatalf("expected sandbox to be created (res=%+v, err=%v)", res, runErr)
	}
	sbx := *capturedSbx
	if len(sbx.Spec.Command) != 2 || sbx.Spec.Command[0] != "/opt/buddy/bin/buddy-runner" || sbx.Spec.Command[1] != "wait" {
		t.Fatalf("expected PID 1 override command, got %v", sbx.Spec.Command)
	}
	if len(sbx.Spec.Args) != 0 {
		t.Fatalf("expected nil Args on custom harness sandbox, got %v", sbx.Spec.Args)
	}
	if sbx.Spec.RuntimeClassName == nil || *sbx.Spec.RuntimeClassName != "kata" {
		t.Fatalf("expected RuntimeClassName kata, got %v", sbx.Spec.RuntimeClassName)
	}
	if sbx.Spec.Network.AllowInternetWeb == nil || *sbx.Spec.Network.AllowInternetWeb {
		t.Fatalf("expected AllowInternetWeb=false, got %v", sbx.Spec.Network.AllowInternetWeb)
	}
	if !sbx.Spec.Network.AllowAPIBroker {
		t.Fatal("expected AllowAPIBroker=true")
	}
	if sbx.Spec.Network.AllowDNS == nil || !*sbx.Spec.Network.AllowDNS {
		t.Fatalf("expected AllowDNS=true, got %v", sbx.Spec.Network.AllowDNS)
	}
}

type fakeImageDigestResolver struct {
	digests map[string]string
	onCall  func(string)
}

func (f fakeImageDigestResolver) ResolveDigest(_ context.Context, imageRef string) (string, error) {
	if f.onCall != nil {
		f.onCall(imageRef)
	}
	if d, ok := f.digests[imageRef]; ok {
		return d, nil
	}
	return "", fmt.Errorf("image %q not found", imageRef)
}

func TestHarnessHandlersResolveAndPinTagsOnSave(t *testing.T) {
	const digest = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	ms := newMemHarnessStore()
	h := NewHarnessHandlers(ms)
	h.SetCustomConfig(CustomHarnessConfig{
		Enabled:              true,
		RegistryAllowlist:    []string{"ghcr.io/hoangndst"},
		RuntimeClassName:     "kata",
		RequirePinnedDigests: true,
	})
	h.SetImageResolver(fakeImageDigestResolver{
		digests: map[string]string{
			"ghcr.io/hoangndst/custom-bot:v1.2.3": digest,
			"ghcr.io/hoangndst/custom-bot:v1.2.4": digest,
		},
	})

	createBody := `{"name":"pinned-bot","image":"ghcr.io/hoangndst/custom-bot:v1.2.3"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/harnesses", strings.NewReader(createBody))
	rec := httptest.NewRecorder()
	h.CreateHarness(rec, req, "admin_1")
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", rec.Code, rec.Body.String())
	}
	var created store.Harness
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode created harness: %v", err)
	}
	wantImg := "ghcr.io/hoangndst/custom-bot@" + digest
	if created.Image != wantImg {
		t.Fatalf("expected resolved image %q, got %q", wantImg, created.Image)
	}

	// Patching a harness with :local must fail when RequirePinnedDigests is true.
	patchLocalReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/harnesses/codex", strings.NewReader(`{"image":"buddy-sandboxes-codex:local"}`))
	patchLocalRec := httptest.NewRecorder()
	h.UpdateHarness(patchLocalRec, patchLocalReq, "admin_1", "codex")
	if patchLocalRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for :local when pinning required, got %d: %s", patchLocalRec.Code, patchLocalRec.Body.String())
	}

	// Patching builtin codex with a tag resolves and pins it to @sha256.
	patchTagReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/harnesses/codex", strings.NewReader(`{"image":"ghcr.io/hoangndst/custom-bot:v1.2.4"}`))
	patchTagRec := httptest.NewRecorder()
	h.UpdateHarness(patchTagRec, patchTagReq, "admin_1", "codex")
	if patchTagRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for tagged image resolution, got %d: %s", patchTagRec.Code, patchTagRec.Body.String())
	}
	var updated store.Harness
	if err := json.NewDecoder(patchTagRec.Body).Decode(&updated); err != nil {
		t.Fatalf("decode updated harness: %v", err)
	}
	if updated.Image != wantImg {
		t.Fatalf("expected updated image %q, got %q", wantImg, updated.Image)
	}

	// Disallowed registry must be rejected before any outbound digest lookup occurs.
	lookupCalled := false
	h.SetImageResolver(fakeImageDigestResolver{
		onCall: func(string) {
			lookupCalled = true
		},
	})
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/harnesses", strings.NewReader(`{"name":"ssrf-bot","image":"evil.internal/agent:v1"}`))
	badRec := httptest.NewRecorder()
	h.CreateHarness(badRec, badReq, "admin_1")
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for disallowed registry, got %d: %s", badRec.Code, badRec.Body.String())
	}
	if lookupCalled {
		t.Fatal("expected registry allowlist check to reject before calling image digest resolver")
	}
}
