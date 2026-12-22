package gateway

import (
	"bytes"
	"context"
	"encoding/json"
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

type routingFakeStore struct {
	*fakeInputStore
	mu            sync.Mutex
	ownerID       string
	deliveredSeq  int
	notifications []store.InputNotification
}

func (f *routingFakeStore) ConsumeAndNotifyExecutionInput(_ context.Context, id, requestID string, event store.ExecutionEvent) (store.ConsumeInputResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.waitingExecID != id || f.pendingReqID != requestID || requestID == "" {
		return store.ConsumeInputResult{}, store.ErrInputNotWaiting
	}
	f.waitingExecID = ""
	f.pendingReqID = ""
	if ex, ok := f.executions[id]; ok {
		ex.Status = "running"
		ex.PendingInputRequestID = ""
	}
	event.Seq = len(f.appendedEvents) + 1
	f.appendedEvents = append(f.appendedEvents, event)
	f.order = append(f.order, "consume_and_notify")
	f.notifications = append(f.notifications, store.InputNotification{
		ExecID:   id,
		ReqID:    requestID,
		EventSeq: event.Seq,
		NS:       "tenant-a",
	})
	return store.ConsumeInputResult{
		Event:        event,
		InputOwnerID: f.ownerID,
		Namespace:    "tenant-a",
	}, nil
}

func (f *routingFakeStore) SetExecutionInputOwner(_ context.Context, _, ownerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ownerID = ownerID
	return nil
}

func (f *routingFakeStore) ClearExecutionInputOwner(_ context.Context, _, ownerID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ownerID == ownerID {
		f.ownerID = ""
	}
	return nil
}

func (f *routingFakeStore) MarkExecutionInputDelivered(_ context.Context, _ string, seq int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if seq > f.deliveredSeq {
		f.deliveredSeq = seq
	}
	return nil
}

func (f *routingFakeStore) GetExecutionInputStatus(_ context.Context, _ string) (string, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ownerID, f.deliveredSeq, nil
}

func (f *routingFakeStore) GetExecutionEventBySeq(_ context.Context, _ string, seq int) (store.ExecutionEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ev := range f.appendedEvents {
		if ev.Seq == seq {
			return ev, nil
		}
	}
	return store.ExecutionEvent{}, store.ErrNotFound
}

func (f *routingFakeStore) FindInputResponseEvent(_ context.Context, _ string, requestID string) (store.ExecutionEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.appendedEvents) - 1; i >= 0; i-- {
		ev := f.appendedEvents[i]
		if ev.Type != drivers.EventInputResponse {
			continue
		}
		var data map[string]any
		if json.Unmarshal(ev.Data, &data) == nil && data["request_id"] == requestID {
			return ev, nil
		}
	}
	return store.ExecutionEvent{}, store.ErrNotFound
}

func newRoutingTestHandler(t *testing.T, ownerID string) (*TaskHandlers, *routingFakeStore, *int) {
	t.Helper()
	mem := newMemTaskStore()
	mem.tasks["task-r1"] = &store.Task{ID: "task-r1", UserID: "user-a", Namespace: "tenant-a", Status: "running"}
	mem.executions["exec-r1"] = &store.Execution{
		ID:                    "exec-r1",
		TaskID:                "task-r1",
		Namespace:             "tenant-a",
		Status:                statusWaitingForInput,
		PendingInputRequestID: "req-r1",
	}
	fs := &routingFakeStore{
		fakeInputStore: &fakeInputStore{
			memTaskStore:  mem,
			waitingExecID: "exec-r1",
			pendingReqID:  "req-r1",
		},
		ownerID: ownerID,
	}
	coldCalls := 0
	h := NewTaskHandlers(nil, fs, nil)
	h.inputs = &execInputRouter{}
	h.coldResume = func(_ context.Context, _ *store.Execution, _ *store.Task, _, _ string) error {
		coldCalls++
		return nil
	}
	return h, fs, &coldCalls
}

func postExecutionInput(h *TaskHandlers, execID, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/executions/"+execID+"/input", strings.NewReader(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", execID)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = WithPrincipal(ctx, identity.Principal{ID: "user-a", Role: identity.RoleUser})
	ctx = WithTenantNamespace(ctx, "tenant-a")
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	h.executionInput(rec, req)
	return rec
}

func TestExecutionInputRejectsTrailingJSON(t *testing.T) {
	h, _, _ := newRoutingTestHandler(t, "")
	for _, body := range []string{
		`{"request_id":"req-r1","decision":"approve"}{"extra":true}`,
		`{"request_id":"req-r1","decision":"approve"} trailing`,
	} {
		rec := postExecutionInput(h, "exec-r1", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %q: expected 400, got %d (%s)", body, rec.Code, rec.Body.String())
		}
	}
}

func TestExecutionInputRemoteOwnerAckWarm(t *testing.T) {
	origTimeout, origPoll := defaultRemoteAckTimeout, defaultRemoteAckPollInterval
	defaultRemoteAckTimeout = 200 * time.Millisecond
	defaultRemoteAckPollInterval = 10 * time.Millisecond
	t.Cleanup(func() {
		defaultRemoteAckTimeout = origTimeout
		defaultRemoteAckPollInterval = origPoll
	})

	h, fs, coldCalls := newRoutingTestHandler(t, "replica-a")
	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = fs.MarkExecutionInputDelivered(context.Background(), "exec-r1", 1)
	}()

	rec := postExecutionInput(h, "exec-r1", `{"request_id":"req-r1","decision":"approve"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["mode"] != "warm" {
		t.Fatalf("expected mode=warm, got %v", resp["mode"])
	}
	if *coldCalls != 0 {
		t.Fatalf("expected no cold_resume when remote owner acked, got %d", *coldCalls)
	}
}

func TestExecutionInputRemoteOwnerTimeoutQueued(t *testing.T) {
	origTimeout, origPoll := defaultRemoteAckTimeout, defaultRemoteAckPollInterval
	defaultRemoteAckTimeout = 60 * time.Millisecond
	defaultRemoteAckPollInterval = 10 * time.Millisecond
	t.Cleanup(func() {
		defaultRemoteAckTimeout = origTimeout
		defaultRemoteAckPollInterval = origPoll
	})

	h, _, coldCalls := newRoutingTestHandler(t, "replica-a")
	rec := postExecutionInput(h, "exec-r1", `{"request_id":"req-r1","decision":"approve"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["mode"] != "queued" {
		t.Fatalf("expected mode=queued, got %v", resp["mode"])
	}
	if *coldCalls != 0 {
		t.Fatalf("expected no cold_resume while remote owner is still set, got %d", *coldCalls)
	}
}

func TestExecutionInputDetachedColdResumeImmediate(t *testing.T) {
	origTimeout := defaultRemoteAckTimeout
	defaultRemoteAckTimeout = 2 * time.Second
	t.Cleanup(func() { defaultRemoteAckTimeout = origTimeout })

	h, _, coldCalls := newRoutingTestHandler(t, "")
	start := time.Now()
	rec := postExecutionInput(h, "exec-r1", `{"request_id":"req-r1","decision":"approve"}`)
	elapsed := time.Since(start)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d (%s)", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["mode"] != "cold_resume" {
		t.Fatalf("expected mode=cold_resume, got %v", resp["mode"])
	}
	if *coldCalls != 1 {
		t.Fatalf("expected 1 cold_resume call, got %d", *coldCalls)
	}
	if elapsed > 250*time.Millisecond {
		t.Fatalf("expected immediate cold_resume with zero ack wait, took %v", elapsed)
	}
}

func TestExecutionInputSingleDeliveryDedup(t *testing.T) {
	_, fs, _ := newRoutingTestHandler(t, "worker-owner")
	d := NewTaskDispatcher(fs, nil, nil, "worker-owner")
	d.inputs = &execInputRouter{}

	var writeCount int
	var mu sync.Mutex
	w := &recordingWriteCloser{
		onWrite: func() {
			mu.Lock()
			writeCount++
			mu.Unlock()
		},
	}
	unreg := d.inputs.registerWithHook("exec-r1", w, func(frame drivers.ControlFrame) {
		d.inputs.clearWaiting("exec-r1", frame.RequestID)
	})
	defer unreg()
	d.inputs.setWaiting("exec-r1", "req-r1")

	largeMsg := strings.Repeat("a", 16*1024)
	payload, _ := json.Marshal(executionInputRequest{
		RequestID: "req-r1",
		Decision:  "approve",
		Message:   largeMsg,
	})
	res, err := fs.ConsumeAndNotifyExecutionInput(context.Background(), "exec-r1", "req-r1", store.ExecutionEvent{
		Type: drivers.EventInputResponse,
		Data: payload,
	})
	if err != nil {
		t.Fatalf("consume and notify: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			d.HandleInputNotification(store.InputNotification{
				ExecID:   "exec-r1",
				ReqID:    "req-r1",
				EventSeq: res.Event.Seq,
			})
		}()
		go func() {
			defer wg.Done()
			d.ReconcileWaitingInputs()
		}()
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if writeCount != 1 {
		t.Fatalf("expected exactly 1 write to stdinW under concurrent NOTIFY+poll, got %d", writeCount)
	}
	if got := bytes.Count(w.buf.Bytes(), []byte("\n")); got != 1 {
		t.Fatalf("expected exactly 1 NDJSON frame written, got %d", got)
	}
	_, deliveredSeq, _ := fs.GetExecutionInputStatus(context.Background(), "exec-r1")
	if deliveredSeq != res.Event.Seq {
		t.Fatalf("expected delivered_seq=%d, got %d", res.Event.Seq, deliveredSeq)
	}
}

func TestExecutionInputStaleRequestIDConflict(t *testing.T) {
	h, _, coldCalls := newRoutingTestHandler(t, "replica-a")
	rec := postExecutionInput(h, "exec-r1", `{"request_id":"stale-req","decision":"approve"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict, got %d (%s)", rec.Code, rec.Body.String())
	}
	if *coldCalls != 0 {
		t.Fatalf("expected no cold_resume on 409, got %d", *coldCalls)
	}
}
