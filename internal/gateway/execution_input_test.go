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

func TestExecutionInputLifecycleAndOrdering(t *testing.T) {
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

	// 3. Valid request persists event BEFORE forwarding to exec stdin.
	rr = httptest.NewRecorder()
	req = withAuth(httptest.NewRequest(http.MethodPost, "/executions/exec-1/input", strings.NewReader(`{"request_id":"req-1","decision":"approve"}`)), "user-1", "team-a")
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rr.Code, rr.Body.String())
	}

	var resp map[string]any
	if err := json.NewDecoder(bytes.NewReader(rr.Body.Bytes())).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp["delivered"] != true {
		t.Fatalf("expected delivered=true, got %+v", resp)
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

	// 5. Disconnected exec stdin returns 409 without consuming pending_input_request_id.
	unreg()
	fs.mu.Lock()
	fs.waitingExecID = "exec-1"
	fs.pendingReqID = "req-2"
	fs.mu.Unlock()
	rr = httptest.NewRecorder()
	req = withAuth(httptest.NewRequest(http.MethodPost, "/executions/exec-1/input", strings.NewReader(`{"request_id":"req-2","decision":"approve"}`)), "user-1", "team-a")
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("expected 409 when exec stdin is disconnected, got %d", rr.Code)
	}
	fs.mu.Lock()
	stillPending := fs.pendingReqID
	fs.mu.Unlock()
	if stillPending != "req-2" {
		t.Fatalf("expected pending_input_request_id to remain req-2 when disconnected, got %q", stillPending)
	}

	// Ensure stdin writer satisfies io.WriteCloser.
	var _ io.WriteCloser = recorder
}

func TestSandboxActivityTrackerWaitingForInputProtection(t *testing.T) {
	tr := NewSandboxActivityTracker()
	now := time.Now()
	endTurn := tr.BeginTurn("ns", "sbx")
	defer endTurn()
	tr.BeginInputWait("ns", "sbx")

	if tr.IsIdle("ns", "sbx", 5*time.Minute, now.Add(10*time.Minute)) {
		t.Fatal("sandbox waiting for input must not be suspended by 5m short idle sweeper")
	}
	if !tr.IsIdle("ns", "sbx", 5*time.Minute, now.Add(35*time.Minute)) {
		t.Fatal("sandbox waiting for input should suspend after abandoned prompt timeout (30m) even while turn is held")
	}
	tr.EndInputWait("ns", "sbx")
	if tr.IsIdle("ns", "sbx", 5*time.Minute, time.Now().Add(6*time.Minute)) {
		t.Fatal("sandbox with active turn must remain non-idle after input wait ends")
	}
}

type eventCollector struct {
	*memTaskStore
	mu     sync.Mutex
	events []store.ExecutionEvent
}

func (e *eventCollector) ExecutionEventTotals(_ context.Context, _ string) (store.EventTotals, error) {
	return store.EventTotals{}, nil
}

func (e *eventCollector) AppendExecutionEvents(_ context.Context, _ string, evs []store.ExecutionEvent) error {
	e.mu.Lock()
	e.events = append(e.events, evs...)
	e.mu.Unlock()
	return nil
}

func TestRawDriverJSONLEventAndInputRequired(t *testing.T) {
	f := &eventCollector{memTaskStore: newMemTaskStore()}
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
	if len(f.events) == 0 || f.events[0].Type != drivers.EventInputRequired {
		t.Fatalf("expected input_required as first event, got %+v", f.events)
	}
}
