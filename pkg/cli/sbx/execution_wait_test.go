package sbx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

const (
	testSSEModeFail = "fail"
	testHelloWorld  = "hello world"
)

type fakeWaitServer struct {
	mu       sync.Mutex
	gotInput client.ExecutionInputRequest
	sseMode  string
	srv      *httptest.Server
}

func newFakeWaitServer(t *testing.T) *fakeWaitServer {
	t.Helper()
	f := &fakeWaitServer{sseMode: decisionApprove}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeWaitServer) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == testTasksAPIPath:
		thrID := "thr-1"
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(apiv1.TaskResponse{ID: "task-1", ThreadID: &thrID, Status: "scheduled"})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tasks/task-1/executions":
		_ = json.NewEncoder(w).Encode(apiv1.ListExecutionsResponse{
			Executions: []apiv1.ExecutionResponse{{ID: "exec-1", TaskID: "task-1", Status: apiv1.ExecutionStateRunning}},
		})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/executions/exec-1":
		resp := testHelloWorld
		st := apiv1.ExecutionStateSucceeded
		if f.sseMode == testSSEModeFail {
			st = apiv1.ExecutionStateFailed
			resp = ""
		}
		_ = json.NewEncoder(w).Encode(apiv1.ExecutionResponse{
			ID:                    "exec-1",
			TaskID:                "task-1",
			Status:                st,
			PendingInputRequestID: "req-pend",
			Response:              &resp,
		})
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/executions/exec-1/input":
		var req client.ExecutionInputRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.gotInput = req
		f.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(client.ExecutionInputResponse{
			ExecutionID: "exec-1",
			RequestID:   req.RequestID,
			Status:      "accepted",
			Mode:        "warm",
		})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/executions/exec-1/events":
		f.serveSSE(w)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeWaitServer) serveSSE(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	switch f.sseMode {
	case decisionApprove:
		_, _ = fmt.Fprint(w, "id: 1\nevent: input_required\ndata: {\"request_id\":\"req-1\",\"prompt\":\"allow?\"}\n\n")
		_, _ = fmt.Fprintf(
			w,
			"id: 2\nevent: message\ndata: {\"content\":{\"type\":\"text\",\"text\":%q}}\n\n",
			testHelloWorld,
		)
		_, _ = fmt.Fprint(w, "id: 3\nevent: status\ndata: {\"phase\":\"finished\"}\n\n")
	case "waiting":
		_, _ = fmt.Fprint(w, "id: 1\nevent: input_required\ndata: {\"request_id\":\"req-2\",\"prompt\":\"allow?\"}\n\n")
	case testSSEModeFail:
		_, _ = fmt.Fprint(w, "id: 1\nevent: status\ndata: {\"phase\":\"failed\",\"error\":\"bad model\"}\n\n")
	}
}

func TestCreateTaskWaitAutoApproveAndSetExecution(t *testing.T) {
	f := newFakeWaitServer(t)
	opts := &RootOptions{Endpoint: f.srv.URL, Token: "tok"}

	var out, errBuf bytes.Buffer
	cmd := newCreateTaskCmd(opts)
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetArgs([]string{"--thread", "thr-1", "-p", "hi", "--wait", "--auto-approve", "-o", "json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected exit 0, got %v", err)
	}
	var sum taskWaitSummary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatalf("decode summary: %v (%s)", err, out.String())
	}
	if sum.Status != waitStatusCompleted || sum.Response != testHelloWorld || sum.EventCounts["input_required"] != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	f.mu.Lock()
	in := f.gotInput
	f.mu.Unlock()
	if in.RequestID != "req-1" || in.Decision != decisionApprove {
		t.Fatalf("unexpected auto-approve input: %+v", in)
	}

	f.sseMode = "waiting"
	out.Reset()
	cmd = newCreateTaskCmd(opts)
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetArgs([]string{"--thread", "thr-1", "-p", "hi", "--wait", "-o", "json"})
	var exitErr ExitCodeError
	if err := cmd.Execute(); !errors.As(err, &exitErr) || exitErr.Code != 2 {
		t.Fatalf("expected ExitCodeError(2) for waiting_for_input, got %v", err)
	}

	f.sseMode = testSSEModeFail
	out.Reset()
	cmd = newCreateTaskCmd(opts)
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetArgs([]string{"--thread", "thr-1", "-p", "hi", "--wait", "-o", "json"})
	if err := cmd.Execute(); !errors.As(err, &exitErr) || exitErr.Code != 1 {
		t.Fatalf("expected ExitCodeError(1) for failed, got %v", err)
	}

	out.Reset()
	setCmd := newSetExecutionCmd(opts)
	setCmd.SetOut(&out)
	setCmd.SetArgs([]string{"exec-1", "--decision", decisionDeny, "--message", "no"})
	if err := setCmd.Execute(); err != nil {
		t.Fatalf("set execution failed: %v", err)
	}
	f.mu.Lock()
	in = f.gotInput
	f.mu.Unlock()
	if in.RequestID != "req-pend" || in.Decision != decisionDeny || in.Message != "no" {
		t.Fatalf("unexpected set execution input: %+v", in)
	}
	if !strings.Contains(out.String(), "mode=warm") {
		t.Fatalf("expected mode=warm in output, got %q", out.String())
	}
}

func TestCreateTaskWaitReconnectAndAsyncApproveDelay(t *testing.T) {
	var (
		inputCalls atomic.Int32
		streamHits atomic.Int32
		mu         sync.Mutex
		lastIDs    []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == testTasksAPIPath:
			thrID := "thr-1"
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(apiv1.TaskResponse{ID: "task-2", ThreadID: &thrID, Status: "scheduled"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tasks/task-2/executions":
			_ = json.NewEncoder(w).Encode(apiv1.ListExecutionsResponse{
				Executions: []apiv1.ExecutionResponse{{ID: "exec-2", TaskID: "task-2", Status: apiv1.ExecutionStateRunning}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/executions/exec-2":
			st := apiv1.ExecutionState("waiting_for_input")
			if inputCalls.Load() > 0 {
				st = apiv1.ExecutionStateSucceeded
			}
			_ = json.NewEncoder(w).Encode(apiv1.ExecutionResponse{
				ID:     "exec-2",
				TaskID: "task-2",
				Status: st,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/executions/exec-2/input":
			inputCalls.Add(1)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(client.ExecutionInputResponse{
				ExecutionID: "exec-2",
				RequestID:   "req-cold",
				Status:      "accepted",
				Mode:        "cold_resume",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/executions/exec-2/events":
			mu.Lock()
			lastIDs = append(lastIDs, r.Header.Get("Last-Event-ID"))
			mu.Unlock()
			hit := streamHits.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			if hit == 1 {
				_, _ = fmt.Fprint(w, "id: 1\nevent: input_required\ndata: {\"request_id\":\"req-cold\",\"prompt\":\"ok?\"}\n\n")
				_, _ = fmt.Fprint(w, "id: 2\nevent: status\ndata: {\"phase\":\"waiting_for_input_detached\"}\n\n")
				return
			}
			if inputCalls.Load() == 0 {
				return
			}
			_, _ = fmt.Fprint(w, "id: 3\nevent: message\ndata: {\"text\":\"resumed \",\"delta\":true}\n\n")
			_, _ = fmt.Fprint(w, "id: 4\nevent: message\ndata: {\"text\":\"ok\",\"delta\":true}\n\n")
			_, _ = fmt.Fprint(w, "id: 5\nevent: message\ndata: {\"text\":\"resumed ok\",\"final\":true}\n\n")
			_, _ = fmt.Fprint(w, "id: 6\nevent: status\ndata: {\"phase\":\"finished\"}\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	opts := &RootOptions{Endpoint: srv.URL, Token: "tok"}
	var out, errBuf bytes.Buffer
	cmd := newCreateTaskCmd(opts)
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetArgs([]string{
		"--thread", "thr-1",
		"-p", "run",
		"--wait",
		"--auto-approve",
		"--approve-delay", (100 * time.Millisecond).String(),
		"--timeout", (5 * time.Second).String(),
		"-o", "json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected exit 0, got %v (stderr=%s)", err, errBuf.String())
	}
	var sum taskWaitSummary
	if err := json.Unmarshal(out.Bytes(), &sum); err != nil {
		t.Fatalf("decode summary: %v (%s)", err, out.String())
	}
	if sum.Status != waitStatusCompleted || sum.Response != "resumed ok" {
		t.Fatalf("unexpected summary: %+v", sum)
	}
	if got := inputCalls.Load(); got != 1 {
		t.Fatalf("expected 1 input submit, got %d", got)
	}
	mu.Lock()
	ids := append([]string(nil), lastIDs...)
	mu.Unlock()
	if len(ids) < 2 || ids[1] != "2" {
		t.Fatalf("expected reconnect with Last-Event-ID=2, got %v", ids)
	}
}

func TestWaitTrackerDeduplicatesFinalMessage(t *testing.T) {
	var out, errBuf bytes.Buffer
	wt := &waitTracker{
		out:    &out,
		errOut: &errBuf,
		summary: taskWaitSummary{
			EventCounts: make(map[string]int),
		},
	}
	wt.handleMessage(json.RawMessage(`{"text":"hello ","delta":true}`))
	wt.handleMessage(json.RawMessage(`{"text":"world","delta":true}`))
	wt.handleMessage(json.RawMessage(`{"text":"` + testHelloWorld + `","final":true}`))
	if got := out.String(); got != testHelloWorld {
		t.Fatalf("expected deduplicated stdout %q, got %q", testHelloWorld, got)
	}
	if got := wt.finalText; got != testHelloWorld {
		t.Fatalf("expected finalText %q, got %q", testHelloWorld, got)
	}

	out.Reset()
	wt2 := &waitTracker{
		out:    &out,
		errOut: &errBuf,
		summary: taskWaitSummary{
			EventCounts: make(map[string]int),
		},
	}
	wt2.handleMessage(json.RawMessage(`{"text":"only final","final":true}`))
	if got := out.String(); got != "only final" {
		t.Fatalf("expected standalone final stdout %q, got %q", "only final", got)
	}
}
