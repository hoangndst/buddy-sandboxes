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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type memScheduleStore struct {
	*memTaskStore
	schedMu   sync.Mutex
	schedules map[string]*store.Schedule
	preWakes  []store.PreWakeCandidate
	triggers  []store.ScheduleTriggerResult
	forbidErr bool
}

func newMemScheduleStore() *memScheduleStore {
	return &memScheduleStore{
		memTaskStore: newMemTaskStore(),
		schedules:    make(map[string]*store.Schedule),
	}
}

func (m *memScheduleStore) CreateSchedule(_ context.Context, s store.Schedule) (*store.Schedule, error) {
	m.schedMu.Lock()
	defer m.schedMu.Unlock()
	for _, existing := range m.schedules {
		if existing.Namespace == s.Namespace && existing.Name == s.Name {
			return nil, store.ErrConflict
		}
	}
	if s.NextRunAt.IsZero() {
		next, err := store.NextCronRun(s.CronExpr, s.Timezone, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		s.NextRunAt = next
	}
	now := time.Now().UTC()
	s.CreatedAt = now
	s.UpdatedAt = now
	cp := s
	m.schedules[s.ID] = &cp
	return &cp, nil
}

func (m *memScheduleStore) GetSchedule(_ context.Context, namespace, id string) (*store.Schedule, error) {
	m.schedMu.Lock()
	defer m.schedMu.Unlock()
	s, ok := m.schedules[id]
	if !ok || s.Namespace != namespace {
		return nil, store.ErrNotFound
	}
	cp := *s
	return &cp, nil
}

func (m *memScheduleStore) ListSchedules(_ context.Context, namespace string) ([]store.Schedule, error) {
	m.schedMu.Lock()
	defer m.schedMu.Unlock()
	var out []store.Schedule
	for _, s := range m.schedules {
		if s.Namespace == namespace {
			out = append(out, *s)
		}
	}
	return out, nil
}

func (m *memScheduleStore) UpdateSchedule(_ context.Context, namespace, id string, patch store.SchedulePatch) (*store.Schedule, error) {
	m.schedMu.Lock()
	defer m.schedMu.Unlock()
	s, ok := m.schedules[id]
	if !ok || s.Namespace != namespace {
		return nil, store.ErrNotFound
	}
	if patch.Name != nil {
		s.Name = *patch.Name
	}
	if patch.CronExpr != nil {
		s.CronExpr = *patch.CronExpr
	}
	if patch.Timezone != nil {
		s.Timezone = *patch.Timezone
	}
	if patch.Prompt != nil {
		s.Prompt = *patch.Prompt
	}
	if patch.ConcurrencyPolicy != nil {
		s.ConcurrencyPolicy = *patch.ConcurrencyPolicy
	}
	if patch.PreWakeSeconds != nil {
		s.PreWakeSeconds = *patch.PreWakeSeconds
	}
	if patch.Suspended != nil {
		s.Suspended = *patch.Suspended
	}
	if err := store.ValidateScheduleFields(s.CronExpr, s.Timezone, s.ConcurrencyPolicy, s.StartingDeadlineSeconds, s.PreWakeSeconds); err != nil {
		return nil, err
	}
	s.UpdatedAt = time.Now().UTC()
	cp := *s
	return &cp, nil
}

func (m *memScheduleStore) DeleteSchedule(_ context.Context, namespace, id string) error {
	m.schedMu.Lock()
	defer m.schedMu.Unlock()
	s, ok := m.schedules[id]
	if !ok || s.Namespace != namespace {
		return store.ErrNotFound
	}
	delete(m.schedules, id)
	return nil
}

func (m *memScheduleStore) TriggerScheduleNow(ctx context.Context, namespace, id, actorUserID string) (*store.ScheduleTriggerResult, error) {
	m.schedMu.Lock()
	s, ok := m.schedules[id]
	if !ok || s.Namespace != namespace {
		m.schedMu.Unlock()
		return nil, store.ErrNotFound
	}
	if m.forbidErr && s.ConcurrencyPolicy == store.ConcurrencyForbid {
		m.schedMu.Unlock()
		return nil, store.ErrConflict
	}
	m.schedMu.Unlock()

	taskID := "task-sched-manual-1"
	execID := "exec-" + taskID
	_, _, err := m.CreateTask(ctx, &store.Task{
		ID:             taskID,
		UserID:         actorUserID,
		Namespace:      namespace,
		AgentID:        &s.AgentID,
		WorkspaceName:  s.WorkspaceName,
		Prompt:         s.Prompt,
		IdempotencyKey: "sched-manual:" + s.ID,
	}, execID)
	if err != nil {
		return nil, err
	}
	return &store.ScheduleTriggerResult{
		ScheduleID:  s.ID,
		Namespace:   namespace,
		TaskID:      taskID,
		ExecutionID: execID,
	}, nil
}

func (m *memScheduleStore) ClaimDuePreWakeSchedules(_ context.Context, _ time.Time, _ int) ([]store.PreWakeCandidate, error) {
	m.schedMu.Lock()
	defer m.schedMu.Unlock()
	out := m.preWakes
	m.preWakes = nil
	return out, nil
}

func (m *memScheduleStore) ClaimDueTriggerSchedules(_ context.Context, _ time.Time, _ int) ([]store.ScheduleTriggerResult, error) {
	m.schedMu.Lock()
	defer m.schedMu.Unlock()
	out := m.triggers
	m.triggers = nil
	return out, nil
}

func newScheduleTestHandlers(t *testing.T) (*TaskHandlers, *memScheduleStore) {
	t.Helper()
	ms := newMemScheduleStore()
	harnessID := "shell"
	ms.agents["agent-1"] = &store.Agent{
		ID:             "agent-1",
		Name:           "test-agent",
		HarnessType:    "shell",
		HarnessID:      &harnessID,
		OwnerKind:      "namespace",
		OwnerNamespace: "ns-1",
		Enabled:        true,
	}
	h := NewTaskHandlers(nil, ms, nil)
	return h, ms
}

func scheduleReq(method, path string, body any) *http.Request {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	ctx := WithPrincipal(req.Context(), identity.Principal{ID: "user-1", Role: "member"})
	ctx = WithTenantNamespace(ctx, "ns-1")
	return req.WithContext(ctx)
}

func TestScheduleHandlersCRUDAndTrigger(t *testing.T) {
	h, ms := newScheduleTestHandlers(t)
	router := h.ScheduleRouter()

	// Invalid cron returns 400.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, scheduleReq(http.MethodPost, "/", apiv1.CreateScheduleRequest{
		Name:     "bad-cron",
		CronExpr: "invalid",
		AgentID:  "agent-1",
		Prompt:   "hi",
	}))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid cron, got %d: %s", rec.Code, rec.Body.String())
	}

	// Create valid schedule returns 201.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, scheduleReq(http.MethodPost, "/", apiv1.CreateScheduleRequest{
		Name:     "daily-check",
		CronExpr: "0 9 * * *",
		Timezone: "America/New_York",
		AgentID:  "agent-1",
		Prompt:   "check repo",
	}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created apiv1.ScheduleResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ConcurrencyPolicy != store.ConcurrencyForbid || created.PreWakeSeconds != store.DefaultPreWakeSeconds {
		t.Fatalf("unexpected defaults: policy=%q preWake=%d", created.ConcurrencyPolicy, created.PreWakeSeconds)
	}

	// Duplicate name returns 409.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, scheduleReq(http.MethodPost, "/", apiv1.CreateScheduleRequest{
		Name:     "daily-check",
		CronExpr: "0 9 * * *",
		AgentID:  "agent-1",
		Prompt:   "check repo",
	}))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate name, got %d", rec.Code)
	}

	// List returns 1 item.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, scheduleReq(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var list apiv1.ListSchedulesResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Schedules) != 1 {
		t.Fatalf("expected 1 schedule, got %d", len(list.Schedules))
	}

	// Update suspended=true.
	suspended := true
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, scheduleReq(http.MethodPatch, "/"+created.ID, apiv1.UpdateScheduleRequest{
		Suspended: &suspended,
	}))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on patch, got %d: %s", rec.Code, rec.Body.String())
	}

	// Trigger returns 201 TaskResponse.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, scheduleReq(http.MethodPost, "/"+created.ID+"/trigger", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on trigger, got %d: %s", rec.Code, rec.Body.String())
	}

	// Forbid conflict on trigger returns 409.
	ms.forbidErr = true
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, scheduleReq(http.MethodPost, "/"+created.ID+"/trigger", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on forbid trigger conflict, got %d", rec.Code)
	}

	// Delete returns 204.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, scheduleReq(http.MethodDelete, "/"+created.ID, nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 on delete, got %d", rec.Code)
	}
}

func TestSessionRoutePolicySchedules(t *testing.T) {
	allowed := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/schedules"},
		{http.MethodPost, "/api/v1/schedules"},
		{http.MethodGet, "/api/v1/schedules/sched-123"},
		{http.MethodPatch, "/api/v1/schedules/sched-123"},
		{http.MethodDelete, "/api/v1/schedules/sched-123"},
		{http.MethodPost, "/api/v1/schedules/sched-123/trigger"},
	}
	for _, tc := range allowed {
		if !sessionRouteAllowed(tc.method, tc.path) {
			t.Errorf("expected sessionRouteAllowed(%s, %s) = true", tc.method, tc.path)
		}
		if !sessionRouteIsClassified(tc.method, tc.path) {
			t.Errorf("expected sessionRouteIsClassified(%s, %s) = true", tc.method, tc.path)
		}
	}

	denied := []struct {
		method string
		path   string
	}{
		{http.MethodDelete, "/api/v1/schedules"},
		{http.MethodPost, "/api/v1/schedules/sched-123/unknown"},
		{http.MethodGet, "/api/v1/schedules/sched-123/trigger"},
	}
	for _, tc := range denied {
		if sessionRouteAllowed(tc.method, tc.path) {
			t.Errorf("expected sessionRouteAllowed(%s, %s) = false", tc.method, tc.path)
		}
		if !sessionRouteIsClassified(tc.method, tc.path) {
			t.Errorf("expected sessionRouteIsClassified(%s, %s) = true", tc.method, tc.path)
		}
	}
}

func TestSweepSchedulesPreWake(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "warm-sbx-1", Namespace: "ns-1"},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine", Suspend: true},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()

	ms := newMemScheduleStore()
	ms.preWakes = []store.PreWakeCandidate{
		{
			ScheduleID:      "sched-1",
			Namespace:       "ns-1",
			WarmSandboxName: "warm-sbx-1",
			NextRunAt:       time.Now().UTC().Add(30 * time.Second),
		},
	}
	d := &TaskDispatcher{
		store:  ms,
		client: k8sClient,
	}
	d.sweepSchedules(t.Context())

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var cur sandboxesv1alpha1.Sandbox
		if err := k8sClient.Get(t.Context(), client.ObjectKey{Namespace: "ns-1", Name: "warm-sbx-1"}, &cur); err == nil && !cur.Spec.Suspend {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected sweepSchedules to clear Spec.Suspend via preWakeSandbox")
}
