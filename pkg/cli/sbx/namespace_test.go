package sbx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func TestCreateTaskPropagatesNamespaceHeaderAndBody(t *testing.T) {
	var gotHeader string
	var gotBody apiv1.CreateTaskRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/tasks" && r.Method == http.MethodPost {
			gotHeader = r.Header.Get("X-Buddy-Namespace")
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(apiv1.TaskResponse{ID: "task_1", Status: "queued"})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	cmd := NewRootCmdWithOptions(&RootOptions{
		Endpoint: srv.URL,
		Token:    "tok_1",
	})
	cmd.SetArgs([]string{"create", "task", "--namespace", "buddy-shared", "--agent", "codex", "--prompt", "hello"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("create task failed: %v", err)
	}
	if gotHeader != "buddy-shared" {
		t.Fatalf("X-Buddy-Namespace = %q, want %q", gotHeader, "buddy-shared")
	}
	if gotBody.Namespace != "buddy-shared" {
		t.Fatalf("CreateTaskRequest.Namespace = %q, want %q", gotBody.Namespace, "buddy-shared")
	}
}
