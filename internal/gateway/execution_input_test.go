package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type fakeInputStore struct {
	*memTaskStore
	mu             sync.Mutex
	waitingExecID  string
	pendingReqID   string
	order          []string
	appendedEvents []store.ExecutionEvent
}

func (f *fakeInputStore) SetExecutionWaitingForInput(_ context.Context, id, requestID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.waitingExecID = id
	f.pendingReqID = requestID
	if ex, ok := f.executions[id]; ok {
		ex.Status = "waiting_for_input"
	}
	return nil
}

func (f *fakeInputStore) ConsumeExecutionInput(_ context.Context, id, requestID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.waitingExecID != id || f.pendingReqID != requestID || requestID == "" {
		return store.ErrInputNotWaiting
	}
	f.waitingExecID = ""
	f.pendingReqID = ""
	if ex, ok := f.executions[id]; ok {
		ex.Status = "running"
	}
	f.order = append(f.order, "consume")
	return nil
}

func (f *fakeInputStore) AppendExecutionEvent(_ context.Context, _ string, event store.ExecutionEvent) (store.ExecutionEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	event.Seq = len(f.appendedEvents) + 1
	f.appendedEvents = append(f.appendedEvents, event)
	f.order = append(f.order, "persist_event")
	return event, nil
}

func (f *fakeInputStore) ExecutionEventTotals(_ context.Context, _ string) (store.EventTotals, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return store.EventTotals{Last: len(f.appendedEvents), Count: len(f.appendedEvents)}, nil
}

func (f *fakeInputStore) AppendExecutionEvents(_ context.Context, _ string, evs []store.ExecutionEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.appendedEvents = append(f.appendedEvents, evs...)
	return nil
}

func (f *fakeInputStore) ExecutionEvents(_ context.Context, _ string, after int) ([]store.ExecutionEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.ExecutionEvent
	for _, ev := range f.appendedEvents {
		if ev.Seq > after {
			out = append(out, ev)
		}
	}
	return out, nil
}

type recordingWriteCloser struct {
	onWrite func()
	buf     bytes.Buffer
}

func (r *recordingWriteCloser) Write(p []byte) (int, error) {
	if r.onWrite != nil {
		r.onWrite()
	}
	return r.buf.Write(p)
}
func (r *recordingWriteCloser) Close() error { return nil }

func TestExecutionInputWarmPathAndOrdering(t *testing.T) {
	mem := newMemTaskStore()
	sbxName := "sbx-1"
	mem.tasks["task-1"] = &store.Task{ID: "task-1", Namespace: "team-a", UserID: "user-1"}
	mem.executions["exec-1"] = &store.Execution{ID: "exec-1", TaskID: "task-1", Namespace: "team-a", SandboxName: &sbxName, Status: "waiting_for_input"}

	fs := &fakeInputStore{
		memTaskStore:  mem,
		waitingExecID: "exec-1",
		pendingReqID:  "req-1",
	}
	router := &execInputRouter{}
	recorder := &recordingWriteCloser{
		onWrite: func() {
			fs.mu.Lock()
			fs.order = append(fs.order, "forward_stdin")
			fs.mu.Unlock()
		},
	}
	unreg := router.register("exec-1", recorder)
	defer unreg()

	activity := NewSandboxActivityTracker()
	activity.BeginInputWait("team-a", "sbx-1")

	h := NewTaskHandlers(&Server{}, fs, nil)
	h.inputs = router
	h.activity = activity

	mux := chi.NewRouter()
	mux.Mount("/executions", h.ExecutionRouter())

	withAuth := func(req *http.Request, user, ns string) *http.Request {
		ctx := WithPrincipal(req.Context(), identity.Principal{ID: user, Role: identity.RoleUser})
		ctx = WithTenantNamespace(ctx, ns)
		return req.WithContext(ctx)
	}

	// 1. Unauthorized user gets 404.
	rr := httptest.NewRecorder()
	req := withAuth(httptest.NewRequest(http.MethodPost, "/executions/exec-1/input", strings.NewReader(`{"request_id":"req-1","decision":"approve"}`)), "other-user", "team-a")
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unauthorized caller, got %d", rr.Code)
	}

	// 2. Mismatched request_id gets 409.
	rr = httptest.NewRecorder()
	req = withAuth(httptest.NewRequest(http.MethodPost, "/executions/exec-1/input", strings.NewReader(`{"request_id":"wrong","decision":"approve"}`)), "user-1", "team-a")
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 for mismatched request_id, got %d", rr.Code)
	}

	// 3. Warm fast path persists event BEFORE forwarding and returns 202 (mode: "warm").
	rr = httptest.NewRecorder()
	req = withAuth(httptest.NewRequest(http.MethodPost, "/executions/exec-1/input", strings.NewReader(`{"request_id":"req-1","decision":"approve"}`)), "user-1", "team-a")
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp map[string]any
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp["mode"] != "warm" || resp["status"] != providerStatusAccepted {
		t.Fatalf("expected status=accepted mode=warm, got %+v", resp)
	}
	wantOrder := "consume,persist_event,forward_stdin"
	if gotOrder := strings.Join(fs.order, ","); gotOrder != wantOrder {
		t.Fatalf("expected order %s, got %s", wantOrder, gotOrder)
	}
	if len(fs.appendedEvents) != 1 || fs.appendedEvents[0].Type != drivers.EventInputResponse {
		t.Fatalf("expected 1 input_response event, got %+v", fs.appendedEvents)
	}
	if !strings.Contains(recorder.buf.String(), `"type":"input_response"`) {
		t.Fatalf("expected input_response control frame on stdin, got %s", recorder.buf.String())
	}

	// 4. Duplicate answer gets 409.
	rr = httptest.NewRecorder()
	req = withAuth(httptest.NewRequest(http.MethodPost, "/executions/exec-1/input", strings.NewReader(`{"request_id":"req-1","decision":"approve"}`)), "user-1", "team-a")
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 for already answered request, got %d", rr.Code)
	}

	var _ io.WriteCloser = recorder
}

func TestExecutionInputColdResumePath(t *testing.T) {
	mem := newMemTaskStore()
	sbxName := "sbx-cold"
	thrID := "thr-cold"
	mem.tasks["task-cold"] = &store.Task{ID: "task-cold", Namespace: "team-a", UserID: "user-1", ThreadID: &thrID}
	mem.executions["exec-cold"] = &store.Execution{
		ID:          "exec-cold",
		TaskID:      "task-cold",
		Namespace:   "team-a",
		ThreadID:    &thrID,
		SandboxName: &sbxName,
		Status:      "waiting_for_input",
	}
	fs := &fakeInputStore{
		memTaskStore:  mem,
		waitingExecID: "exec-cold",
		pendingReqID:  "req-cold",
		appendedEvents: []store.ExecutionEvent{{
			Seq:  1,
			Type: drivers.EventInputRequired,
			Data: json.RawMessage(`{"request_id":"req-cold","tool":"Bash","prompt":"allow deploy?"}`),
			TS:   time.Now().UTC(),
		}},
	}

	var resumedPrompt string
	h := NewTaskHandlers(&Server{}, fs, nil)
	h.inputs = &execInputRouter{} // No live pipe attached.
	h.activity = NewSandboxActivityTracker()
	h.coldResume = func(_ context.Context, _ *store.Execution, _ *store.Task, _, prompt string) error {
		resumedPrompt = prompt
		return nil
	}

	mux := chi.NewRouter()
	mux.Mount("/executions", h.ExecutionRouter())
	withAuth := func(req *http.Request) *http.Request {
		ctx := WithPrincipal(req.Context(), identity.Principal{ID: "user-1", Role: identity.RoleUser})
		ctx = WithTenantNamespace(ctx, "team-a")
		return req.WithContext(ctx)
	}

	rr := httptest.NewRecorder()
	req := withAuth(httptest.NewRequest(http.MethodPost, "/executions/exec-cold/input", strings.NewReader(`{"request_id":"req-cold","decision":"approve","message":"go ahead"}`)))
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for cold resume, got %d: %s", rr.Code, rr.Body.String())
	}
	var resp map[string]any
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp["mode"] != "cold_resume" || resp["status"] != providerStatusAccepted {
		t.Fatalf("expected mode=cold_resume status=accepted, got %+v", resp)
	}
	for _, want := range []string{"req-cold", "Bash", "allow deploy?", "approve", "go ahead"} {
		if !strings.Contains(resumedPrompt, want) {
			t.Fatalf("expected %q in continuation prompt, got %q", want, resumedPrompt)
		}
	}

	// Second POST returns 409 Conflict.
	rr = httptest.NewRecorder()
	req = withAuth(httptest.NewRequest(http.MethodPost, "/executions/exec-cold/input", strings.NewReader(`{"request_id":"req-cold","decision":"approve"}`)))
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate cold resume, got %d", rr.Code)
	}
}

type detachMockExecutor struct{}

func (detachMockExecutor) StreamExec(
	ctx context.Context,
	_, _ string,
	_ []string,
	_ bool,
	_ io.Reader,
	stdout, _ io.Writer,
	_ <-chan apiv1.ResizeMessage,
) (int, error) {
	_, _ = io.WriteString(stdout, `{"type":"input_required","data":{"request_id":"req-det","prompt":"approve?"}}`+"\n")
	<-ctx.Done()
	return 0, ctx.Err()
}

type stubRunner struct{ ns, name, pod string }

func (s stubRunner) PodName() string                               { return s.pod }
func (s stubRunner) SandboxName() string                           { return s.name }
func (s stubRunner) Namespace() string                             { return s.ns }
func (s stubRunner) Release(context.Context, int, int, bool) error { return nil }

func TestWarmToColdDetachOnInputWaitTimeout(t *testing.T) {
	mem := newMemTaskStore()
	mem.executions["exec-det"] = &store.Execution{ID: "exec-det", Status: "running"}
	fs := &fakeInputStore{memTaskStore: mem}

	d := NewTaskDispatcher(fs, nil, detachMockExecutor{}, "worker-det")
	d.inputs = &execInputRouter{}
	d.activity = NewSandboxActivityTracker()
	d.inputWaitWarmTimeout = 80 * time.Millisecond

	c := startCapture(context.Background(), fs, "exec-det")
	var logs bytes.Buffer
	stdout := &lineCapture{}
	stderr := &lineCapture{sink: c, logs: &logs, stream: "stderr"}
	lw := newLiveLogWriter(context.Background(), fs, "exec-det")
	runner := stubRunner{ns: "team-a", name: "sbx-det", pod: "pod-det"}

	_, err, detached := d.streamHarnessExec(context.Background(), context.Background(), "exec-det", runner, []string{"runner"}, c, lw, stdout, stderr, "")
	c.finish()
	_ = lw.Close()

	if err != nil || !detached {
		t.Fatalf("expected detached=true err=nil, got detached=%v err=%v", detached, err)
	}
	if fs.executions["exec-det"].Status != "waiting_for_input" {
		t.Fatalf("expected status waiting_for_input, got %q", fs.executions["exec-det"].Status)
	}
	if d.inputs.has("exec-det") {
		t.Fatal("expected exec-det to be unregistered from execInputRouter after detach")
	}
	if !d.activity.IsIdle("team-a", "sbx-det", 5*time.Minute, time.Now().Add(6*time.Minute)) {
		t.Fatal("expected sandbox to be eligible for suspend after detach")
	}
	var sawDetached bool
	for _, ev := range fs.appendedEvents {
		if ev.Type == eventTypeStatus && strings.Contains(string(ev.Data), "waiting_for_input_detached") {
			sawDetached = true
		}
	}
	if !sawDetached {
		t.Fatalf("expected waiting_for_input_detached status event, got %+v", fs.appendedEvents)
	}
}

func TestSandboxActivityTrackerWaitingForInputProtection(t *testing.T) {
	tr := NewSandboxActivityTracker()
	now := time.Now()
	endTurn := tr.BeginTurn("ns", "sbx")
	defer endTurn()
	tr.BeginInputWait("ns", "sbx")

	if tr.IsIdle("ns", "sbx", 5*time.Minute, now.Add(2*time.Minute)) {
		t.Fatal("sandbox waiting for input must not be suspended before 3m warm hold")
	}
	if !tr.IsIdle("ns", "sbx", 1*time.Minute, now.Add(4*time.Minute)) {
		t.Fatal("sandbox waiting for input should suspend after 3m warm hold even while turn is held")
	}
	tr.EndInputWait("ns", "sbx")
	if tr.IsIdle("ns", "sbx", 5*time.Minute, time.Now().Add(6*time.Minute)) {
		t.Fatal("sandbox with active turn must remain non-idle after input wait ends")
	}
}

func TestRawDriverJSONLEventAndInputRequired(t *testing.T) {
	f := &fakeInputStore{memTaskStore: newMemTaskStore()}
	c := startCapture(context.Background(), f, "exec-raw")
	if c == nil {
		t.Fatal("startCapture returned nil")
	}

	var gotReqID string
	var logs bytes.Buffer
	lc := &lineCapture{
		sink:   c,
		logs:   &logs,
		stream: "stdout",
		prefix: enableEvents(nil, "claude-code"),
		onInputRequired: func(requestID string) {
			gotReqID = requestID
		},
	}
	line := `{"type":"input_required","data":{"request_id":"req-99","kind":"permission","prompt":"allow?"}}` + "\n"
	if _, err := lc.Write([]byte(line)); err != nil {
		t.Fatal(err)
	}
	c.finish()

	if gotReqID != "req-99" {
		t.Fatalf("expected onInputRequired(req-99), got %q", gotReqID)
	}
	if len(f.appendedEvents) == 0 || f.appendedEvents[0].Type != drivers.EventInputRequired {
		t.Fatalf("expected input_required as first event, got %+v", f.appendedEvents)
	}
}
