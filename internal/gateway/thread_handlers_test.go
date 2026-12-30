package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const testHarnessCodex = "codex"

type memThreadTaskStore struct {
	*memTaskStore
	tmu     sync.RWMutex
	threads map[string]*store.Thread
}

func newMemThreadTaskStore() *memThreadTaskStore {
	return &memThreadTaskStore{
		memTaskStore: newMemTaskStore(),
		threads:      make(map[string]*store.Thread),
	}
}

func (m *memThreadTaskStore) CreateThread(_ context.Context, th *store.Thread) (*store.Thread, error) {
	m.tmu.Lock()
	defer m.tmu.Unlock()
	now := time.Now().UTC()
	cp := *th
	cp.CreatedAt = now
	cp.UpdatedAt = now
	m.threads[cp.ID] = &cp
	return &cp, nil
}

func (m *memThreadTaskStore) GetThread(_ context.Context, id string) (*store.Thread, error) {
	m.tmu.RLock()
	defer m.tmu.RUnlock()
	th, ok := m.threads[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *th
	return &cp, nil
}

func (m *memThreadTaskStore) ListThreads(_ context.Context, filter store.ThreadFilter) ([]store.Thread, int, error) {
	m.tmu.RLock()
	defer m.tmu.RUnlock()
	out := make([]store.Thread, 0, len(m.threads))
	for _, th := range m.threads {
		if filter.Namespace != "" && th.Namespace != filter.Namespace {
			continue
		}
		if filter.UserID != "" && (th.UserID == nil || *th.UserID != filter.UserID) {
			continue
		}
		if filter.AgentID != "" && (th.AgentID == nil || *th.AgentID != filter.AgentID) {
			continue
		}
		if filter.WorkspaceName != "" && th.WorkspaceName != filter.WorkspaceName {
			continue
		}
		if filter.Status != "" && th.Status != filter.Status {
			continue
		}
		out = append(out, *th)
	}
	return out, len(out), nil
}

func (m *memThreadTaskStore) UpdateThread(_ context.Context, id string, title, status *string) (*store.Thread, error) {
	m.tmu.Lock()
	defer m.tmu.Unlock()
	th, ok := m.threads[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if title != nil {
		th.Title = *title
	}
	if status != nil {
		th.Status = *status
	}
	th.UpdatedAt = time.Now().UTC()
	cp := *th
	return &cp, nil
}

func (m *memThreadTaskStore) DeleteThread(_ context.Context, id string) error {
	m.tmu.Lock()
	defer m.tmu.Unlock()
	if _, ok := m.threads[id]; !ok {
		return store.ErrNotFound
	}
	m.memTaskStore.mu.RLock()
	defer m.memTaskStore.mu.RUnlock()
	for _, t := range m.memTaskStore.tasks {
		if t.ThreadID != nil && *t.ThreadID == id && (t.Status == testStatusPending || t.Status == testStatusRunning) {
			return store.ErrConflict
		}
	}
	delete(m.threads, id)
	return nil
}

func (m *memThreadTaskStore) ListThreadTurns(_ context.Context, threadID string, _ int) ([]store.ThreadTurn, error) {
	m.memTaskStore.mu.RLock()
	defer m.memTaskStore.mu.RUnlock()
	var turns []store.ThreadTurn
	for _, t := range m.memTaskStore.tasks {
		if t.ThreadID != nil && *t.ThreadID == threadID {
			turns = append(turns, store.ThreadTurn{
				TaskID:    t.ID,
				Prompt:    t.Prompt,
				Status:    t.Status,
				CreatedAt: t.CreatedAt,
			})
		}
	}
	return turns, nil
}

func (m *memThreadTaskStore) ListAgentMemoriesForAPI(_ context.Context, agentID, namespace, workspaceName string, globalOnly bool, _ int) ([]store.AgentMemory, error) {
	m.memTaskStore.mu.RLock()
	defer m.memTaskStore.mu.RUnlock()
	out := make([]store.AgentMemory, 0, len(m.memTaskStore.memories))
	for _, mem := range m.memTaskStore.memories {
		if mem.AgentID != agentID || mem.Namespace != namespace {
			continue
		}
		if workspaceName != "" && mem.WorkspaceName != workspaceName {
			continue
		}
		if globalOnly && mem.WorkspaceName != "" {
			continue
		}
		out = append(out, mem)
	}
	return out, nil
}

func (m *memThreadTaskStore) PutAgentMemory(_ context.Context, agentID, namespace, workspaceName, key, content string) (*store.AgentMemory, error) {
	if err := m.memTaskStore.UpsertAgentMemories(context.Background(), agentID, namespace, workspaceName, "", "", []store.AgentMemoryInput{{Key: key, Content: content}}); err != nil {
		return nil, err
	}
	return &store.AgentMemory{
		ID:            "mem-1",
		AgentID:       agentID,
		Namespace:     namespace,
		WorkspaceName: workspaceName,
		Key:           key,
		Content:       content,
	}, nil
}

func (m *memThreadTaskStore) DeleteAgentMemory(_ context.Context, agentID, namespace, workspaceName, key string) error {
	m.memTaskStore.mu.Lock()
	defer m.memTaskStore.mu.Unlock()
	for i, mem := range m.memTaskStore.memories {
		if mem.AgentID == agentID && mem.Namespace == namespace && mem.WorkspaceName == workspaceName && mem.Key == key {
			m.memTaskStore.memories = append(m.memTaskStore.memories[:i], m.memTaskStore.memories[i+1:]...)
			return nil
		}
	}
	return store.ErrNotFound
}

func withGatewayAuth(req *http.Request, p identity.Principal, ns, role string) *http.Request {
	ctx := WithPrincipal(req.Context(), p)
	ctx = WithTenantNamespace(ctx, ns)
	ctx = WithNamespaceRole(ctx, role)
	return req.WithContext(ctx)
}

func TestThreadHandlersLifecycleAndInheritance(t *testing.T) {
	st := newMemThreadTaskStore()
	ns := "team-a"
	harnessCodex := testHarnessCodex
	st.agents["agent-1"] = &store.Agent{
		ID:             "agent-1",
		Name:           "Codex",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}
	st.agents["platform-agent"] = &store.Agent{
		ID:        "platform-agent",
		Name:      "Platform Codex",
		HarnessID: &harnessCodex,
		OwnerKind: "platform",
		Enabled:   true,
	}

	h := NewTaskHandlers(nil, st, nil)
	member := identity.Principal{ID: "user-1", Role: "user"}
	otherMember := identity.Principal{ID: "user-2", Role: "user"}
	nsOwner := identity.Principal{ID: "owner-1", Role: "user"}

	// 1. Create thread as member.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/threads", bytes.NewBufferString(`{"agentId":"agent-1","workspaceName":"repo-a","title":"Fix auth"}`))
	req = withGatewayAuth(req, member, ns, "member")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create thread status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var th apiv1.ThreadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &th); err != nil {
		t.Fatalf("decode thread: %v", err)
	}

	// 2. Other member cannot access thread (403); nsOwner can (200); cross-namespace gets 404.
	getOther := httptest.NewRequest(http.MethodGet, "/api/v1/threads/"+th.ID, nil)
	getOther = withGatewayAuth(getOther, otherMember, ns, "member")
	recOther := httptest.NewRecorder()
	h.ServeHTTP(recOther, getOther)
	if recOther.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for other member, got %d", recOther.Code)
	}

	getCrossNS := httptest.NewRequest(http.MethodGet, "/api/v1/threads/"+th.ID, nil)
	getCrossNS = withGatewayAuth(getCrossNS, nsOwner, "team-b", "owner")
	recCross := httptest.NewRecorder()
	h.ServeHTTP(recCross, getCrossNS)
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-namespace, got %d", recCross.Code)
	}

	// 3. Create task omitting agentId & workspaceName -> inherits from thread.
	taskReq := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"threadId":"`+th.ID+`","prompt":"Inspect auth.go"}`))
	taskReq.Header.Set("Idempotency-Key", "idem-thr-1")
	taskReq = withGatewayAuth(taskReq, member, ns, "member")
	recTask := httptest.NewRecorder()
	h.ServeHTTP(recTask, taskReq)
	if recTask.Code != http.StatusCreated {
		t.Fatalf("create task with thread inheritance = %d, body = %s", recTask.Code, recTask.Body.String())
	}
	var taskResp apiv1.TaskResponse
	_ = json.Unmarshal(recTask.Body.Bytes(), &taskResp)
	if taskResp.AgentID == nil || *taskResp.AgentID != "agent-1" || taskResp.WorkspaceName != "repo-a" {
		t.Fatalf("expected inherited agent-1/repo-a, got %+v", taskResp)
	}

	// 4. Mismatched workspaceName returns 409 Conflict.
	mismatchReq := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"threadId":"`+th.ID+`","workspaceName":"other-repo","prompt":"hi"}`))
	mismatchReq.Header.Set("Idempotency-Key", "idem-thr-2")
	mismatchReq = withGatewayAuth(mismatchReq, member, ns, "member")
	recMismatch := httptest.NewRecorder()
	h.ServeHTTP(recMismatch, mismatchReq)
	if recMismatch.Code != http.StatusConflict {
		t.Fatalf("expected 409 on mismatched workspace, got %d", recMismatch.Code)
	}

	// 5. Agent memories RBAC: member cannot PUT (403), nsOwner can PUT even on platform-owned agent (200).
	putMember := httptest.NewRequest(http.MethodPut, "/api/v1/agents/platform-agent/memories", bytes.NewBufferString(`{"key":"style","content":"concise"}`))
	putMember = withGatewayAuth(putMember, member, ns, "member")
	recMemMember := httptest.NewRecorder()
	h.ServeHTTP(recMemMember, putMember)
	if recMemMember.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member memory PUT, got %d", recMemMember.Code)
	}

	putOwner := httptest.NewRequest(http.MethodPut, "/api/v1/agents/platform-agent/memories", bytes.NewBufferString(`{"key":"style","content":"concise"}`))
	putOwner = withGatewayAuth(putOwner, nsOwner, ns, "owner")
	recMemOwner := httptest.NewRecorder()
	h.ServeHTTP(recMemOwner, putOwner)
	if recMemOwner.Code != http.StatusOK {
		t.Fatalf("expected 200 for ns owner memory PUT on platform agent, got %d (%s)", recMemOwner.Code, recMemOwner.Body.String())
	}
}

func TestResolveTaskThreadPlatformAdminCrossNamespace(t *testing.T) {
	st := newMemThreadTaskStore()
	harnessCodex := testHarnessCodex
	st.agents["agent-b"] = &store.Agent{
		ID:             "agent-b",
		Name:           "Codex B",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: "team-b",
		Enabled:        true,
	}

	h := NewTaskHandlers(nil, st, nil)
	admin := identity.Principal{ID: "admin-1", Role: roleAdmin}
	userB := "user-b"
	thB, err := st.CreateThread(context.Background(), &store.Thread{
		ID:        "thr-team-b",
		Namespace: "team-b",
		UserID:    &userB,
		AgentID:   &st.agents["agent-b"].ID,
		Status:    store.ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	// Admin operating in team-a referencing a thread in team-b without namespace override gets 404.
	req404 := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"threadId":"`+thB.ID+`","prompt":"Inspect"}`))
	req404.Header.Set("Idempotency-Key", "idem-admin-cross-1")
	req404 = withGatewayAuth(req404, admin, "team-a", "owner")
	rec404 := httptest.NewRecorder()
	h.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for platform admin in team-a referencing team-b thread, got %d (%s)", rec404.Code, rec404.Body.String())
	}

	// Admin specifying namespace: "team-b" succeeds (201).
	req201 := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewBufferString(`{"threadId":"`+thB.ID+`","namespace":"team-b","prompt":"Inspect"}`))
	req201.Header.Set("Idempotency-Key", "idem-admin-cross-2")
	req201 = withGatewayAuth(req201, admin, "team-a", "owner")
	rec201 := httptest.NewRecorder()
	h.ServeHTTP(rec201, req201)
	if rec201.Code != http.StatusCreated {
		t.Fatalf("expected 201 for platform admin specifying namespace team-b, got %d (%s)", rec201.Code, rec201.Body.String())
	}
}

func TestSessionRoutePolicyThreadsAndMemories(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodGet, "/api/v1/threads", true},
		{http.MethodPost, "/api/v1/threads", true},
		{http.MethodGet, "/api/v1/threads/thr_123", true},
		{http.MethodPatch, "/api/v1/threads/thr_123", true},
		{http.MethodDelete, "/api/v1/threads/thr_123", true},
		{http.MethodGet, "/api/v1/agents/agent_1/memories", true},
		{http.MethodPut, "/api/v1/agents/agent_1/memories", true},
		{http.MethodDelete, "/api/v1/agents/agent_1/memories/style", true},
		{http.MethodPost, "/api/v1/agents/agent_1/memories", false},
	}
	for _, tc := range cases {
		if got := sessionRouteAllowed(tc.method, tc.path); got != tc.want {
			t.Errorf("sessionRouteAllowed(%s, %s) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestDeleteThreadHandlerCleansUpRetainedPVC(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	thID := "thr_del_pvc_1"
	detSbx := "sbx-" + cleanResourceID(thID)
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      detSbx + "-workspace",
			Namespace: "team-a",
			Labels: map[string]string{
				"sandboxes.buddy.io/sandbox": detSbx,
			},
		},
	}
	unrelatedPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "ws-named-pvc",
			Namespace: "team-a",
			Labels: map[string]string{
				"sandboxes.buddy.io/workspace": "ws-named",
			},
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pvc, unrelatedPVC).Build()

	st := newMemThreadTaskStore()
	owner := "user-a"
	_, err := st.CreateThread(context.Background(), &store.Thread{
		ID:        thID,
		Namespace: "team-a",
		UserID:    &owner,
		Status:    store.ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	disp := NewTaskDispatcher(st, k8sClient, nil, "worker-test")
	h := NewTaskHandlers(nil, st, disp)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/threads/"+thID, nil)
	req = withGatewayAuth(req, identity.Principal{ID: "user-a", Role: "user"}, "team-a", "member")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 No Content, got %d (%s)", rec.Code, rec.Body.String())
	}
	err = k8sClient.Get(context.Background(), client.ObjectKey{Namespace: "team-a", Name: pvc.Name}, &corev1.PersistentVolumeClaim{})
	if !k8serrors.IsNotFound(err) {
		t.Fatalf("expected retained thread PVC %q to be deleted, got err=%v", pvc.Name, err)
	}
	if err := k8sClient.Get(context.Background(), client.ObjectKey{Namespace: "team-a", Name: unrelatedPVC.Name}, &corev1.PersistentVolumeClaim{}); err != nil {
		t.Fatalf("expected unrelated named workspace PVC to remain, got err=%v", err)
	}
}

func (m *memThreadTaskStore) PutAgentMemoryWithKindAndActor(_ context.Context, agentID, namespace, workspaceName, key, content, summary, sourceTaskID, sourceExecID, kind, updatedBy string, pinned bool) (*store.AgentMemory, error) {
	return &store.AgentMemory{
		ID:            "mem-kind-1",
		AgentID:       agentID,
		Namespace:     namespace,
		WorkspaceName: workspaceName,
		Key:           key,
		Content:       content,
		Summary:       summary,
		Kind:          kind,
		UpdatedBy:     updatedBy,
		Pinned:        pinned,
	}, nil
}

func TestPutAgentMemoryHandlerTopicDefaultPinned(t *testing.T) {
	st := newMemThreadTaskStore()
	ns := "ns-topic-mem"
	harnessCodex := testHarnessCodex
	st.agents["agent-1"] = &store.Agent{
		ID:             "agent-1",
		Name:           "Codex",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}

	h := NewTaskHandlers(nil, st, nil)
	nsOwner := identity.Principal{ID: "owner-1", Role: "user"}

	// Omitting pinned with kind: "topic" defaults pinned to false and succeeds.
	reqDefault := httptest.NewRequest(http.MethodPut, "/api/v1/agents/agent-1/memories", bytes.NewBufferString(`{"key":"notes","content":"topic body","kind":"topic"}`))
	reqDefault = withGatewayAuth(reqDefault, nsOwner, ns, "owner")
	recDefault := httptest.NewRecorder()
	h.ServeHTTP(recDefault, reqDefault)
	if recDefault.Code != http.StatusOK {
		t.Fatalf("expected 200 for kind=topic with omitted pinned, got %d (%s)", recDefault.Code, recDefault.Body.String())
	}
	var resp apiv1.AgentMemoryResponse
	if err := json.Unmarshal(recDefault.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Kind != store.AgentMemoryKindTopic || resp.Pinned {
		t.Fatalf("expected kind=%q pinned=false, got kind=%q pinned=%v", store.AgentMemoryKindTopic, resp.Kind, resp.Pinned)
	}

	// Explicit pinned: true with kind: "topic" is rejected with 400.
	reqPinned := httptest.NewRequest(http.MethodPut, "/api/v1/agents/agent-1/memories", bytes.NewBufferString(`{"key":"notes","content":"topic body","kind":"topic","pinned":true}`))
	reqPinned = withGatewayAuth(reqPinned, nsOwner, ns, "owner")
	recPinned := httptest.NewRecorder()
	h.ServeHTTP(recPinned, reqPinned)
	if recPinned.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for kind=topic with pinned=true, got %d (%s)", recPinned.Code, recPinned.Body.String())
	}
}
