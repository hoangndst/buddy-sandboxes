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

const testTasksAPIPath = "/api/v1/tasks"

func TestTasksCLIKubectlCommands(t *testing.T) {
	activeExec := "exec_01"
	mockTask := apiv1.TaskResponse{
		ID:                "task_01",
		UserID:            "usr_alice",
		Namespace:         "default",
		WorkspaceName:     "repo-auth",
		Prompt:            "Fix race condition in auth.go",
		Status:            apiv1.TaskStatePending,
		MaxAttempts:       1,
		ActiveExecutionID: &activeExec,
		CreatedAt:         time.Now().UTC(),
	}

	mockDiff := "--- a/auth.go\n+++ b/auth.go\n@@ -1 +1 @@\n-old\n+new\n"
	mockExec := apiv1.ExecutionResponse{
		ID:            "exec_01",
		TaskID:        "task_01",
		Namespace:     "default",
		WorkspaceName: "repo-auth",
		AttemptNumber: 1,
		Status:        apiv1.ExecutionStateRunning,
		Diff:          &mockDiff,
		CreatedAt:     time.Now().UTC(),
	}

	mockAgent := apiv1.AgentResponse{
		ID:                  "agent_01",
		Name:                "Golang Harness",
		HarnessID:           "codex",
		OwnerKind:           "user",
		OwnerNamespace:      "default",
		Enabled:             true,
		ModelName:           "gpt-4o",
		VerificationCommand: "go test ./...",
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case path == testTasksAPIPath && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(apiv1.ListTasksResponse{
				Tasks: []apiv1.TaskResponse{mockTask},
			})
		case path == "/api/v1/tasks/task_01" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mockTask)
		case path == testTasksAPIPath && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(mockTask)
		case path == "/api/v1/tasks/task_01/cancel" && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "cancelled"})
		case path == "/api/v1/tasks/task_01/executions" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(apiv1.ListExecutionsResponse{
				Executions: []apiv1.ExecutionResponse{mockExec},
			})
		case path == "/api/v1/executions/exec_01" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mockExec)
		case path == "/api/v1/executions/exec_01/logs" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("=== Step 1: Running unit tests ===\nPASS\n"))
		case path == "/api/v1/agents" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(apiv1.ListAgentsResponse{
				Agents: []apiv1.AgentResponse{mockAgent},
			})
		case path == "/api/v1/agents" && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(mockAgent)
		case path == "/api/v1/agents/agent_01" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mockAgent)
		case path == "/api/v1/agents/agent_01" && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	opts := &RootOptions{
		Endpoint: server.URL,
		Token:    "test-token",
	}

	tests := []struct {
		name       string
		args       []string
		wantSubstr string
	}{
		{
			name:       "get tasks tabular",
			args:       []string{"get", "tasks"},
			wantSubstr: "task_01",
		},
		{
			name:       "get task single",
			args:       []string{"get", "task", "task_01"},
			wantSubstr: "repo-auth",
		},
		{
			name:       "get executions for task",
			args:       []string{"get", "executions", "--task", "task_01"},
			wantSubstr: "exec_01",
		},
		{
			name:       "get execution single",
			args:       []string{"get", "execution", "exec_01"},
			wantSubstr: "exec_01",
		},
		{
			name:       "create agent",
			args:       []string{"create", "agent", "Golang Harness", "--harness", "codex", "--model", "gpt-4o"},
			wantSubstr: "Created agent agent_01",
		},
		{
			name:       "get agents",
			args:       []string{"get", "agents"},
			wantSubstr: "agent_01",
		},
		{
			name:       "get agent single",
			args:       []string{"get", "agent", "agent_01"},
			wantSubstr: "agent_01",
		},
		{
			name:       "delete agent",
			args:       []string{"delete", "agent", "agent_01"},
			wantSubstr: "agent \"agent_01\" deleted",
		},
		{
			name: "run task",
			args: []string{
				"run", "task", "--workspace", "repo-auth", "--agent", "agent_01",
				"--prompt", "Fix race condition in auth.go",
			},
			wantSubstr: "Task task_01 submitted",
		},
		{
			name: "create task",
			args: []string{
				"create", "task", "--workspace", "repo-auth", "--agent", "agent_01",
				"--prompt", "Fix bug in auth",
			},
			wantSubstr: "Created task task_01",
		},
		{
			name:       "get task diff",
			args:       []string{"get", "task", "task_01", "--diff"},
			wantSubstr: "+new",
		},
		{
			name:       "logs task args",
			args:       []string{"logs", "task", "task_01"},
			wantSubstr: "Step 1: Running unit tests",
		},
		{
			name:       "logs execution args",
			args:       []string{"logs", "execution", "exec_01"},
			wantSubstr: "Step 1: Running unit tests",
		},
		{
			name:       "logs execution",
			args:       []string{"logs", "execution/exec_01"},
			wantSubstr: "Step 1: Running unit tests",
		},
		{
			name:       "delete task",
			args:       []string{"delete", "task", "task_01"},
			wantSubstr: "task \"task_01\" cancelled",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rootCmd := NewRootCmdWithOptions(opts)
			buf := new(bytes.Buffer)
			rootCmd.SetOut(buf)
			rootCmd.SetErr(buf)
			rootCmd.SetArgs(tc.args)

			if err := rootCmd.Execute(); err != nil {
				t.Fatalf("unexpected error executing %v: %v", tc.args, err)
			}
			out := buf.String()
			if !strings.Contains(out, tc.wantSubstr) {
				t.Fatalf("expected output to contain %q, got: %s", tc.wantSubstr, out)
			}
		})
	}
}

func TestCreateTaskBudgetFlags(t *testing.T) {
	var capturedReq apiv1.CreateTaskRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == testTasksAPIPath && r.Method == http.MethodPost {
			if err := json.NewDecoder(r.Body).Decode(&capturedReq); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(apiv1.TaskResponse{
				ID:            "task_budget_01",
				WorkspaceName: capturedReq.WorkspaceName,
				Status:        apiv1.TaskStatePending,
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	opts := &RootOptions{
		Endpoint: server.URL,
		Token:    "test-token",
	}

	t.Run("valid budget flags", func(t *testing.T) {
		capturedReq = apiv1.CreateTaskRequest{}
		rootCmd := NewRootCmdWithOptions(opts)
		buf := new(bytes.Buffer)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{
			"create", "task",
			"--workspace", "repo-auth",
			"--agent", "agent_01",
			"--prompt", "Fix bug",
			"--max-tokens", "100000",
			"--max-cost", "500",
			"--max-turns", "25",
		})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if capturedReq.MaxTotalTokens == nil || *capturedReq.MaxTotalTokens != 100000 {
			t.Fatalf("expected MaxTotalTokens=100000, got %v", capturedReq.MaxTotalTokens)
		}
		if capturedReq.MaxCostCents == nil || *capturedReq.MaxCostCents != 500 {
			t.Fatalf("expected MaxCostCents=500, got %v", capturedReq.MaxCostCents)
		}
		if capturedReq.MaxTurns == nil || *capturedReq.MaxTurns != 25 {
			t.Fatalf("expected MaxTurns=25, got %v", capturedReq.MaxTurns)
		}
	})

	t.Run("omitted budget flags remain nil", func(t *testing.T) {
		capturedReq = apiv1.CreateTaskRequest{}
		rootCmd := NewRootCmdWithOptions(opts)
		buf := new(bytes.Buffer)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{
			"create", "task",
			"--workspace", "repo-auth",
			"--agent", "agent_01",
			"--prompt", "Fix bug",
		})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if capturedReq.MaxTotalTokens != nil || capturedReq.MaxCostCents != nil || capturedReq.MaxTurns != nil {
			t.Fatalf("expected nil budget fields when omitted, got tokens=%v cost=%v turns=%v",
				capturedReq.MaxTotalTokens, capturedReq.MaxCostCents, capturedReq.MaxTurns)
		}
	})

	invalidCases := []struct {
		name    string
		flag    string
		value   string
		wantErr string
	}{
		{name: "zero max-tokens", flag: "--max-tokens", value: "0", wantErr: "--max-tokens must be greater than 0"},
		{name: "negative max-tokens", flag: "--max-tokens", value: "-10", wantErr: "--max-tokens must be greater than 0"},
		{name: "zero max-cost", flag: "--max-cost", value: "0", wantErr: "--max-cost must be greater than 0"},
		{name: "negative max-cost", flag: "--max-cost", value: "-5", wantErr: "--max-cost must be greater than 0"},
		{name: "zero max-turns", flag: "--max-turns", value: "0", wantErr: "--max-turns must be greater than 0"},
		{name: "negative max-turns", flag: "--max-turns", value: "-1", wantErr: "--max-turns must be greater than 0"},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			rootCmd := NewRootCmdWithOptions(opts)
			buf := new(bytes.Buffer)
			rootCmd.SetOut(buf)
			rootCmd.SetErr(buf)
			rootCmd.SetArgs([]string{
				"create", "task",
				"--workspace", "repo-auth",
				"--agent", "agent_01",
				"--prompt", "Fix bug",
				tc.flag, tc.value,
			})
			err := rootCmd.Execute()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}

func TestTaskBudgetExceededGetAndDescribe(t *testing.T) {
	maxTokens := int64(50000)
	maxCost := int64(250)
	maxTurns := 10
	agentID := "agent_01"

	mockTask := apiv1.TaskResponse{
		ID:               "task_budget_exceeded",
		UserID:           "usr_alice",
		Namespace:        "default",
		AgentID:          &agentID,
		WorkspaceName:    "repo-auth",
		Prompt:           "Refactor auth",
		Status:           apiv1.TaskStateBudgetExceeded,
		MaxAttempts:      1,
		MaxTotalTokens:   &maxTokens,
		MaxCostCents:     &maxCost,
		MaxTurns:         &maxTurns,
		UsedInputTokens:  40000,
		UsedOutputTokens: 12000,
		UsedCachedTokens: 5000,
		UsedTurns:        10,
		UsedCostCents:    260.5,
		CreatedAt:        time.Now().UTC(),
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == testTasksAPIPath && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(apiv1.ListTasksResponse{Tasks: []apiv1.TaskResponse{mockTask}})
		case r.URL.Path == "/api/v1/tasks/task_budget_exceeded" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mockTask)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	opts := &RootOptions{
		Endpoint: server.URL,
		Token:    "test-token",
	}

	t.Run("get tasks -o wide shows BudgetExceeded and usage", func(t *testing.T) {
		rootCmd := NewRootCmdWithOptions(opts)
		buf := new(bytes.Buffer)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{"get", "tasks", "-o", "wide"})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := buf.String()
		for _, want := range []string{"BudgetExceeded", "57000/50000", "$2.60/$2.50", "10/10"} {
			if !strings.Contains(out, want) {
				t.Fatalf("expected output to contain %q, got:\n%s", want, out)
			}
		}
	})

	t.Run("describe task shows BudgetExceeded, budget, and usage", func(t *testing.T) {
		rootCmd := NewRootCmdWithOptions(opts)
		buf := new(bytes.Buffer)
		rootCmd.SetOut(buf)
		rootCmd.SetErr(buf)
		rootCmd.SetArgs([]string{"describe", "task", "task_budget_exceeded"})
		if err := rootCmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		out := buf.String()
		for _, want := range []string{
			"Status:           BudgetExceeded",
			"Max Tokens:     50000",
			"Max Cost:       $2.50 (250 cents)",
			"Max Turns:      10",
			"57000 total (40000 input, 12000 output, 5000 cached)",
			"$2.6050 (260.50 cents)",
			"Turns:          10",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("expected output to contain %q, got:\n%s", want, out)
			}
		}
	})
}
