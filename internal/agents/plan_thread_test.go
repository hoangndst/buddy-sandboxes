package agents

import (
	"encoding/json"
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
	if !strings.Contains(sys, "## Identity\nName: Coder") {
		t.Fatalf("expected identity section in system prompt, got %q", sys)
	}
	if !strings.Contains(sys, "## Soul\nBe concise.") {
		t.Fatalf("expected soul section in system prompt, got %q", sys)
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

func TestPlanSessionAliases(t *testing.T) {
	thread := "thread"
	task := &store.Task{ID: "task", Prompt: "hello", ThreadID: &thread}
	agent := &Agent{ID: "agent", HarnessType: "codex"}
	initial, err := Plan(task, agent, nil)
	if err != nil {
		t.Fatal(err)
	}
	agent.SessionFingerprint = initial.SessionFingerprint
	agent.HarnessSessionID = "session-123"
	for _, match := range []bool{true, false} {
		if !match {
			agent.SessionFingerprint = "changed"
		}
		plan, err := Plan(task, agent, nil)
		if err != nil {
			t.Fatal(err)
		}
		var spec TaskSpec
		if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
			t.Fatal(err)
		}
		expected := ""
		if match {
			expected = "session-123"
		}
		if spec.SessionID != expected || spec.HarnessSessionID != expected {
			t.Fatalf("aliases: %+v", spec)
		}
	}
}
