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
	"testing"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

const testSSEModeFail = "fail"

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
		resp := "hello world"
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
		_, _ = fmt.Fprint(w, "id: 2\nevent: message\ndata: {\"content\":{\"type\":\"text\",\"text\":\"hello world\"}}\n\n")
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
	if sum.Status != waitStatusCompleted || sum.Response != "hello world" || sum.EventCounts["input_required"] != 1 {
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
