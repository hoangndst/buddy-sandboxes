package agents

import (
	"strings"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func TestPlanWithExecutionInjectsBoundedThreadHistory(t *testing.T) {
	threadID := "thr_123"
	task := &store.Task{
		ID:            "task_2",
		WorkspaceName: "repo-a",
		Prompt:        "Now add tests",
		ThreadID:      &threadID,
	}
	agent := &Agent{
		ID:           "agent_1",
		Name:         "Coder",
		HarnessType:  "codex",
		SystemPrompt: "Be concise.",
		ThreadTurns: []ThreadTurn{
			{Prompt: "First turn", Response: "First answer", Status: "succeeded"},
			{Prompt: strings.Repeat("a", 20000), Response: strings.Repeat("b", 20000), Status: "succeeded"},
			{Prompt: "Recent turn", Response: "Recent answer", Status: "succeeded"},
		},
	}

	plan, err := PlanWithExecution(task, &store.Execution{ID: "exec_2", AttemptNumber: 1}, agent, &HarnessSpec{
		ID:       "codex",
		Image:    "ghcr.io/buddy/codex:latest",
		Provider: "openai",
	})
	if err != nil {
		t.Fatalf("PlanWithExecution: %v", err)
	}

	sys := string(plan.SystemPromptText)
	if !strings.Contains(sys, "Be concise.") {
		t.Fatalf("expected base system prompt")
	}
	if !strings.HasPrefix(sys, "Be concise.") || !strings.Contains(sys, "write your final user-facing response") {
		t.Fatalf("unexpected persona %q", sys)
	}
	sys = string(plan.HistoryPrompt)
	if !strings.Contains(sys, "# Prior Thread Conversation") {
		t.Fatalf("expected prior thread conversation header")
	}
	if !strings.Contains(sys, "Recent turn") || !strings.Contains(sys, "Recent answer") {
		t.Fatalf("expected most recent turn to be preserved")
	}
	if strings.Contains(sys, "First turn") {
		t.Fatalf("expected oldest turn to be dropped when exceeding 32 KiB cap")
	}
	if !strings.Contains(string(plan.TaskJSON), `"thread_id": "thr_123"`) {
		t.Fatalf("expected thread_id in TaskJSON, got %s", string(plan.TaskJSON))
	}
}
