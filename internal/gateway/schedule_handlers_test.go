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
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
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
		{http.MethodGet, "/api/v1/schedules/sched-123/runs"},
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
		{http.MethodPost, "/api/v1/schedules/sched-123/runs"},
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

func (m *memScheduleStore) CountTasks(_ context.Context, filter store.TaskFilter) (int, error) {
	f := filter
	f.BeforeID = ""
	f.BeforeTime = time.Time{}
	f.Limit = 0
	f.Offset = 0
	rows, err := m.ListTasks(context.Background(), f)
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}

func TestListScheduleRunsAndTaskScheduleFilter(t *testing.T) {
	ms := newMemScheduleStore()
	h := NewTaskHandlers(nil, ms, nil)

	schedID := "sched-hist-1"
	otherSchedID := "sched-other"
	ms.schedules[schedID] = &store.Schedule{
		ID:        schedID,
		Namespace: "ns-1",
		Name:      "daily-report",
		CronExpr:  "0 9 * * *",
		Timezone:  "Asia/Ho_Chi_Minh",
		AgentID:   "agent-1",
		Prompt:    "summarize today",
	}

	base := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	seedTask := func(id, ns, status string, sched *string, createdAt time.Time) {
		ms.mu.Lock()
		defer ms.mu.Unlock()
		ms.tasks[id] = &store.Task{
			ID:             id,
			UserID:         "user-1",
			Namespace:      ns,
			ScheduleID:     sched,
			WorkspaceName:  "ws",
			Prompt:         "run",
			IdempotencyKey: "key-" + id,
			Status:         status,
			CreatedAt:      createdAt,
			UpdatedAt:      createdAt,
		}
	}
	seedTask("task-1", "ns-1", testStatusSucceeded, &schedID, base)
	seedTask("task-2", "ns-1", testStatusFailed, &schedID, base.Add(time.Minute))
	seedTask("task-3", "ns-1", testStatusSucceeded, &schedID, base.Add(2*time.Minute))
	seedTask("task-4", "ns-1", testStatusSucceeded, &otherSchedID, base.Add(3*time.Minute))
	seedTask("task-5", "ns-2", testStatusSucceeded, &schedID, base.Add(4*time.Minute))

	reqWithNS := func(method, target, ns string) *http.Request {
		r := httptest.NewRequest(method, target, nil)
		ctx := WithPrincipal(r.Context(), identity.Principal{ID: "user-1", Role: "user"})
		ctx = WithTenantNamespace(ctx, ns)
		return r.WithContext(ctx)
	}

	// Missing schedule in caller namespace returns 404.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reqWithNS(http.MethodGet, "/api/v1/schedules/"+schedID+"/runs", "ns-2"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-namespace schedule runs, got %d: %s", rec.Code, rec.Body.String())
	}

	// First page with limit=2 returns newest two tasks, nextCursor, and total=3.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, reqWithNS(http.MethodGet, "/api/v1/schedules/"+schedID+"/runs?limit=2", "ns-1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var page1 apiv1.ListTasksResponse
	if err := json.NewDecoder(rec.Body).Decode(&page1); err != nil {
		t.Fatalf("decode page1: %v", err)
	}
	if len(page1.Tasks) != 2 || page1.Tasks[0].ID != "task-3" || page1.Tasks[1].ID != "task-2" {
		t.Fatalf("unexpected page1 tasks: %+v", page1.Tasks)
	}
	if page1.Tasks[0].ScheduleID == nil || *page1.Tasks[0].ScheduleID != schedID {
		t.Fatalf("expected scheduleId=%q, got %v", schedID, page1.Tasks[0].ScheduleID)
	}
	if page1.NextCursor == "" {
		t.Fatal("expected nextCursor on page1")
	}
	if page1.Total == nil || *page1.Total != 3 {
		t.Fatalf("expected total=3, got %v", page1.Total)
	}

	// Second page with cursor and includeTotal=true returns oldest task and total=3.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, reqWithNS(http.MethodGet, "/api/v1/schedules/"+schedID+"/runs?limit=2&cursor="+page1.NextCursor+"&includeTotal=true", "ns-1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on page2, got %d: %s", rec.Code, rec.Body.String())
	}
	var page2 apiv1.ListTasksResponse
	if err := json.NewDecoder(rec.Body).Decode(&page2); err != nil {
		t.Fatalf("decode page2: %v", err)
	}
	if len(page2.Tasks) != 1 || page2.Tasks[0].ID != "task-1" || page2.NextCursor != "" {
		t.Fatalf("unexpected page2: %+v", page2)
	}
	if page2.Total == nil || *page2.Total != 3 {
		t.Fatalf("expected total=3 on page2 with includeTotal=true, got %v", page2.Total)
	}

	// Status filter returns only failed runs.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, reqWithNS(http.MethodGet, "/api/v1/schedules/"+schedID+"/runs?status=failed", "ns-1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for status filter, got %d", rec.Code)
	}
	var failedPage apiv1.ListTasksResponse
	if err := json.NewDecoder(rec.Body).Decode(&failedPage); err != nil {
		t.Fatalf("decode failedPage: %v", err)
	}
	if len(failedPage.Tasks) != 1 || failedPage.Tasks[0].ID != "task-2" {
		t.Fatalf("unexpected failedPage: %+v", failedPage.Tasks)
	}

	// GET /api/v1/tasks?scheduleId=<id> filters by scheduleId within caller namespace.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, reqWithNS(http.MethodGet, "/api/v1/tasks?scheduleId="+schedID, "ns-1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for tasks scheduleId filter, got %d", rec.Code)
	}
	var filtered apiv1.ListTasksResponse
	if err := json.NewDecoder(rec.Body).Decode(&filtered); err != nil {
		t.Fatalf("decode filtered: %v", err)
	}
	if len(filtered.Tasks) != 3 {
		t.Fatalf("expected 3 tasks for scheduleId filter, got %d", len(filtered.Tasks))
	}
}

func TestScheduleTimezoneContextInjection(t *testing.T) {
	const testTZ = "Asia/Ho_Chi_Minh"
	loc, err := time.LoadLocation(testTZ)
	if err != nil {
		t.Fatalf("load tz: %v", err)
	}
	now := time.Date(2026, 12, 25, 18, 30, 0, 0, time.UTC)
	orig := &store.Task{
		ID:     "task-tz-1",
		Prompt: "Summarize today's commits",
	}
	got := applyScheduleTimezoneContext(orig, testTZ, loc, now)
	if orig.Prompt != "Summarize today's commits" {
		t.Fatalf("original task prompt mutated: %q", orig.Prompt)
	}
	wantPrefix := `[Schedule context: timezone=Asia/Ho_Chi_Minh, local_date=2026-12-26, local_time=2026-12-26T01:30:00+07:00, utc_time=2026-12-25T18:30:00Z. Resolve "today" and relative dates in this timezone unless stated otherwise.]`
	if got.Prompt != wantPrefix+"\n\nSummarize today's commits" {
		t.Fatalf("unexpected injected prompt: %q", got.Prompt)
	}

	ms := newMemScheduleStore()
	ms.schedules["sched-good"] = &store.Schedule{ID: "sched-good", Namespace: "ns-1", Timezone: testTZ}
	ms.schedules["sched-bad"] = &store.Schedule{ID: "sched-bad", Namespace: "ns-1", Timezone: "Invalid/Zone"}
	d := &TaskDispatcher{store: ms}

	tz, resolvedLoc := d.resolveScheduleTimezone(t.Context(), "ns-1", "sched-good")
	if tz != testTZ || resolvedLoc == nil {
		t.Fatalf("expected valid timezone, got tz=%q loc=%v", tz, resolvedLoc)
	}
	if tz, resolvedLoc := d.resolveScheduleTimezone(t.Context(), "ns-1", "sched-missing"); tz != "" || resolvedLoc != nil {
		t.Fatalf("expected missing schedule to skip prefix, got tz=%q loc=%v", tz, resolvedLoc)
	}
	if tz, resolvedLoc := d.resolveScheduleTimezone(t.Context(), "ns-1", "sched-bad"); tz != "" || resolvedLoc != nil {
		t.Fatalf("expected bad timezone to skip prefix, got tz=%q loc=%v", tz, resolvedLoc)
	}

	// Verify applyScheduleTZEnv updates both plan.Env and plan.TaskJSON.
	plan, err := agents.PlanWithExecution(got, &store.Execution{ID: "exec-tz-1"}, &agents.Agent{
		ID:          "agent-1",
		Name:        "helper",
		HarnessType: "codex",
		Model:       "gpt-5",
	}, nil)
	if err != nil {
		t.Fatalf("plan with execution: %v", err)
	}
	applyScheduleTZEnv(&plan, testTZ)
	if plan.Env["TZ"] != testTZ {
		t.Fatalf("expected plan.Env[TZ]=%s, got %q", testTZ, plan.Env["TZ"])
	}
	var spec agents.TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
		t.Fatalf("unmarshal plan.TaskJSON: %v", err)
	}
	if spec.Env["TZ"] != testTZ {
		t.Fatalf("expected TaskSpec.Env[TZ]=%s in TaskJSON, got %q", testTZ, spec.Env["TZ"])
	}
}
