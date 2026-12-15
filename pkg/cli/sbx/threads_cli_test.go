package sbx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func TestThreadsAndAgentMemoriesCLI(t *testing.T) {
	agentID := "agent-1"
	now := time.Now().UTC()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/threads":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(apiv1.ThreadResponse{
				ID:            "thr_1",
				Namespace:     "default",
				AgentID:       &agentID,
				WorkspaceName: "repo-a",
				Title:         "Auth debug",
				Status:        "active",
				CreatedAt:     now,
				UpdatedAt:     now,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/threads":
			_ = json.NewEncoder(w).Encode(apiv1.ListThreadsResponse{
				Threads: []apiv1.ThreadResponse{{
					ID:            "thr_1",
					Namespace:     "default",
					AgentID:       &agentID,
					WorkspaceName: "repo-a",
					Title:         "Auth debug",
					Status:        "active",
					UpdatedAt:     now,
				}},
				Total: 1,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/threads/thr_1":
			_ = json.NewEncoder(w).Encode(apiv1.GetThreadResponse{
				Thread: apiv1.ThreadResponse{
					ID:        "thr_1",
					Namespace: "default",
					AgentID:   &agentID,
					Status:    "active",
					CreatedAt: now,
					UpdatedAt: now,
				},
				Turns: []apiv1.ThreadTurnResponse{{
					TaskID:   "task_1",
					Prompt:   "Hello",
					Response: "World",
					Status:   "succeeded",
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/tasks":
			var req apiv1.CreateTaskRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.ThreadID != "thr_1" {
				t.Fatalf("expected threadId thr_1, got %q", req.ThreadID)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(apiv1.TaskResponse{
				ID:        "task_2",
				Namespace: "default",
				ThreadID:  &req.ThreadID,
				Status:    apiv1.TaskStatePending,
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/agents/agent-1/memories":
			_ = json.NewEncoder(w).Encode(apiv1.AgentMemoryResponse{
				ID:      "mem-1",
				AgentID: "agent-1",
				Key:     "style",
				Content: "concise",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	runCLI := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		cmd := NewRootCmd()
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--endpoint", srv.URL, "--token", "tok"}, args...))
		if err := cmd.Execute(); err != nil {
			t.Fatalf("buddy-sbx %v failed: %v\noutput: %s", args, err, out.String())
		}
		return out.String()
	}

	out := runCLI("create", "thread", "agent-1", "--workspace", "repo-a", "--title", "Auth debug")
	if !strings.Contains(out, "Created thread thr_1") {
		t.Fatalf("unexpected create thread output: %s", out)
	}
	if out := runCLI("get", "threads"); !strings.Contains(out, "thr_1") {
		t.Fatalf("unexpected get threads output: %s", out)
	}
	if out := runCLI("describe", "thread", "thr_1"); !strings.Contains(out, "Response: World") {
		t.Fatalf("unexpected describe thread output: %s", out)
	}
	out = runCLI("create", "task", "--thread", "thr_1", "--prompt", "Follow up")
	if !strings.Contains(out, "Created task task_2") {
		t.Fatalf("unexpected create task --thread output: %s", out)
	}
	out = runCLI("set", "agent-memory", "agent-1", "style", "--content", "concise")
	if !strings.Contains(out, `Saved memory "style"`) {
		t.Fatalf("unexpected set agent-memory output: %s", out)
	}
}
