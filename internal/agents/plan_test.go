package agents

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents/prompts"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func TestPlanPureDeterministic(t *testing.T) {
	task := &store.Task{
		ID:            "task-plan-1",
		Namespace:     "tenant-dev",
		WorkspaceName: "repo-auth",
		Prompt:        "Fix authentication race condition",
	}

	agent := &Agent{
		ID:                         "prof-codex",
		Name:                       "Codex Default",
		HarnessType:                "codex",
		Model:                      "gpt-4o",
		SystemPrompt:               "Follow zero-downtime rules",
		VerificationCommand:        "go test -race ./...",
		MaxSteps:                   25,
		TimeoutSeconds:             1200,
		VerificationTimeoutSeconds: 180,
		Env: map[string]string{
			"GO111MODULE": "on",
		},
	}

	plan, err := Plan(task, agent, nil)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	if plan.Image != DefaultAgentImageCodex {
		t.Fatalf("expected codex image %q, got %q", DefaultAgentImageCodex, plan.Image)
	}
	if !plan.RequiresWorkspace {
		t.Fatal("expected codex to require workspace")
	}
	if plan.TimeoutSeconds != 1200 {
		t.Fatalf("expected 1200s timeout, got %d", plan.TimeoutSeconds)
	}
	if plan.VerificationTimeoutSeconds != 180 {
		t.Fatalf("expected 180s verification timeout, got %d", plan.VerificationTimeoutSeconds)
	}

	// Verify command
	expectedCmdPrefix := "/opt/buddy/bin/buddy-runner agent-run"
	if strings.Join(plan.Command[:2], " ") != expectedCmdPrefix {
		t.Fatalf("expected command prefix %q, got %q", expectedCmdPrefix, strings.Join(plan.Command, " "))
	}

	// Parse generated task.json
	var spec TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
		t.Fatalf("unmarshal taskJSON: %v", err)
	}
	if spec.SpecVersion != SpecVersion {
		t.Fatalf("expected spec version %q, got %q", SpecVersion, spec.SpecVersion)
	}
	if spec.TaskID != "task-plan-1" {
		t.Fatalf("expected task ID %q, got %q", "task-plan-1", spec.TaskID)
	}
	if spec.Prompt != "Fix authentication race condition" {
		t.Fatalf("unexpected prompt: %q", spec.Prompt)
	}
	if spec.PromptFile != DefaultPromptFile {
		t.Fatalf("expected prompt file %q, got %q", DefaultPromptFile, spec.PromptFile)
	}
	if !strings.HasPrefix(spec.SystemPrompt, prompts.PlatformInstructions()) {
		t.Fatalf("expected system prompt to start with default platform instructions, got %q", spec.SystemPrompt)
	}
	if !strings.Contains(spec.SystemPrompt, "## Identity\nName: Codex Default") {
		t.Fatalf("expected identity section in system prompt, got %q", spec.SystemPrompt)
	}
	if !strings.Contains(spec.SystemPrompt, "## Soul\nFollow zero-downtime rules") {
		t.Fatalf("expected soul section in system prompt, got %q", spec.SystemPrompt)
	}
	if spec.SystemPromptFile != DefaultSystemPromptFile {
		t.Fatalf("expected system prompt file %q, got %q", DefaultSystemPromptFile, spec.SystemPromptFile)
	}
	if spec.MaxSteps != 25 {
		t.Fatalf("expected 25 max steps, got %d", spec.MaxSteps)
	}
	if spec.Model != "gpt-4o" {
		t.Fatalf("expected model gpt-4o, got %q", spec.Model)
	}
	if spec.Verify == nil || spec.Verify.Command != "go test -race ./..." || spec.Verify.Timeout != 180 {
		t.Fatalf("unexpected verify spec: %+v", spec.Verify)
	}
	if spec.Env["GO111MODULE"] != "on" {
		t.Fatalf("expected env GO111MODULE=on, got: %v", spec.Env)
	}
}

func TestPlanModelAllowlist(t *testing.T) {
	task := &store.Task{
		ID:            "task-allowlist",
		WorkspaceName: "ws-test",
		Prompt:        "Test model allowlist",
	}

	// Model allowed
	agentAllowed := &Agent{
		HarnessType:    "claude",
		Model:          "claude-3-5-sonnet-20241022",
		ModelAllowlist: []string{"claude-3-5-sonnet-20241022", "claude-3-7-sonnet"},
	}
	if _, err := Plan(task, agentAllowed, nil); err != nil {
		t.Fatalf("expected allowed model to succeed, got: %v", err)
	}

	// Model forbidden
	agentForbidden := &Agent{
		HarnessType:    "claude",
		Model:          "claude-opus-4",
		ModelAllowlist: []string{"claude-3-5-sonnet-20241022", "claude-3-7-sonnet"},
	}
	if _, err := Plan(task, agentForbidden, nil); err == nil {
		t.Fatal("expected error for model not in allowlist")
	}
}

func TestPlanRejectsEmptyOrDefaultHarness(t *testing.T) {
	task := &store.Task{
		ID:            "task-empty-harness",
		WorkspaceName: "ws-test",
		Prompt:        "Test empty harness",
	}

	// Empty harness
	if _, err := Plan(task, &Agent{HarnessType: ""}, nil); err == nil {
		t.Fatal("expected error for empty harness type")
	}

	// Default harness (must not run prompt as shell command)
	if _, err := Plan(task, &Agent{HarnessType: "default"}, nil); err == nil {
		t.Fatal("expected error for default harness type")
	}
}

func TestGoldenTaskAndResultJSON(t *testing.T) {
	task := &store.Task{
		ID:            "task-golden",
		WorkspaceName: "ws-golden",
		Prompt:        "Fix issue #42",
	}
	exec := &store.Execution{
		ID:            "exec-golden-1",
		AttemptNumber: 1,
	}
	targetBranch := "feature/fix-42"
	task.TargetBranch = &targetBranch

	agent := &Agent{
		ID:                  "prof-golden",
		HarnessType:         "codex",
		Model:               "o3-mini",
		VerificationCommand: "make test",
		Env: map[string]string{
			"CI": "true",
		},
	}

	plan, err := PlanWithExecution(task, exec, agent, nil)
	if err != nil {
		t.Fatalf("PlanWithExecution failed: %v", err)
	}

	var parsedTask TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &parsedTask); err != nil {
		t.Fatalf("unmarshal task JSON: %v", err)
	}
	if parsedTask.ExecutionID != "exec-golden-1" {
		t.Fatalf("expected executionId 'exec-golden-1', got %q", parsedTask.ExecutionID)
	}
	if parsedTask.Attempt != 1 {
		t.Fatalf("expected attempt 1, got %d", parsedTask.Attempt)
	}
	if parsedTask.TargetBranch != "feature/fix-42" {
		t.Fatalf("expected targetBranch 'feature/fix-42', got %q", parsedTask.TargetBranch)
	}

	rawTaskJSON := string(plan.TaskJSON)
	if !strings.Contains(rawTaskJSON, `"execution_id": "exec-golden-1"`) {
		t.Fatalf("expected raw JSON to have snake_case execution_id, got: %s", rawTaskJSON)
	}
	if !strings.Contains(rawTaskJSON, `"target_branch": "feature/fix-42"`) {
		t.Fatalf("expected raw JSON to have snake_case target_branch, got: %s", rawTaskJSON)
	}
	if strings.Contains(rawTaskJSON, `"executionId"`) || strings.Contains(rawTaskJSON, `"targetBranch"`) {
		t.Fatalf("raw JSON contains camelCase keys: %s", rawTaskJSON)
	}

	// Verify ResultSpec format with reserved fields
	passed := true
	res := ResultSpec{
		SpecVersion: SpecVersion,
		Status:      "succeeded",
		ExitCode:    0,
		Summary:     "All tests passed",
		ProposedMemories: []ProposedMemory{
			{Key: "test_key", Content: "test content"},
		},
		Verification: &VerificationData{
			Passed:   passed,
			ExitCode: 0,
			Output:   "PASS\n",
		},
	}
	resJSON, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal result JSON: %v", err)
	}
	var unmarshaledRes ResultSpec
	if err := json.Unmarshal(resJSON, &unmarshaledRes); err != nil {
		t.Fatalf("unmarshal result JSON: %v", err)
	}
	if unmarshaledRes.Summary != "All tests passed" {
		t.Fatalf("unexpected summary: %q", unmarshaledRes.Summary)
	}
	if len(unmarshaledRes.ProposedMemories) != 1 || unmarshaledRes.ProposedMemories[0].Key != "test_key" {
		t.Fatalf("unexpected proposed memories: %+v", unmarshaledRes.ProposedMemories)
	}
}

func TestPlanExplicitHarnessImage(t *testing.T) {
	task := &store.Task{
		ID:            "task-plan-2",
		Namespace:     "default",
		WorkspaceName: "ws-custom",
		Prompt:        "Custom agent task",
	}

	agent := &Agent{
		ID:          "prof-custom",
		HarnessType: "shell",
	}

	harness := &HarnessSpec{
		ID:          "shell-v1",
		Image:       "custom-registry.example.com/agents/shell:v1.2.3",
		Entrypoint:  "/custom/entrypoint.sh",
		SpecVersion: SpecVersion,
	}

	plan, err := Plan(task, agent, harness)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}

	if plan.Image != harness.Image {
		t.Fatalf("expected harness image %q, got %q", harness.Image, plan.Image)
	}
	if plan.RequiresWorkspace {
		t.Fatal("expected shell harness to not strictly require workspace")
	}

	cmdStr := strings.Join(plan.Command, " ")
	if !strings.Contains(cmdStr, "--entrypoint /custom/entrypoint.sh") {
		t.Fatalf("expected custom entrypoint flag, got %q", cmdStr)
	}
}

func TestPlanValidation(t *testing.T) {
	agent := &Agent{
		ID:          "prof-valid",
		HarnessType: "codex",
	}

	// Missing task
	if _, err := Plan(nil, agent, nil); err == nil {
		t.Fatal("expected error for nil task")
	}

	// Empty task ID
	task := &store.Task{ID: ""}
	if _, err := Plan(task, agent, nil); err == nil {
		t.Fatal("expected error for empty task ID")
	}

	// Missing agent
	task.ID = "task-valid"
	if _, err := Plan(task, nil, nil); err == nil {
		t.Fatal("expected error for nil agent")
	}

	// Invalid model name (e.g. leading flag injection)
	agentInvalidModel := &Agent{
		ID:          "prof-bad",
		HarnessType: "codex",
		Model:       "-bad-model",
	}
	if _, err := Plan(task, agentInvalidModel, nil); err == nil {
		t.Fatal("expected error for invalid model name starting with '-'")
	}

	// Unknown harness type
	agentUnknown := &Agent{
		ID:          "prof-unknown",
		HarnessType: "non-existent-harness",
	}
	if _, err := Plan(task, agentUnknown, nil); err == nil {
		t.Fatal("expected error for unknown harness type")
	}
}

func TestPlanEnvSanitization(t *testing.T) {
	task := &store.Task{
		ID:     "task-env-san",
		Prompt: "Testing env sanitization",
	}
	agent := &Agent{
		ID:          "prof-env",
		HarnessType: "codex",
		Env: map[string]string{
			"PATH":              "/malicious/bin",
			"HOME":              "/root",
			"USER":              "root",
			"SHELL":             "/bin/bash",
			"BUDDY_API_KEY":     "secret",
			"OPENAI_API_KEY":    "sk-xxx",
			"ANTHROPIC_API_KEY": "ant-xxx",
			"CUSTOM_VAR":        "allowed-value",
		},
	}
	plan, err := Plan(task, agent, nil)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if _, ok := plan.Env["PATH"]; ok {
		t.Fatal("PATH should be stripped")
	}
	if _, ok := plan.Env["HOME"]; ok {
		t.Fatal("HOME should be stripped")
	}
	if _, ok := plan.Env["USER"]; ok {
		t.Fatal("USER should be stripped")
	}
	if _, ok := plan.Env["SHELL"]; ok {
		t.Fatal("SHELL should be stripped")
	}
	if _, ok := plan.Env["BUDDY_API_KEY"]; ok {
		t.Fatal("BUDDY_API_KEY should be stripped")
	}
	if _, ok := plan.Env["OPENAI_API_KEY"]; ok {
		t.Fatal("OPENAI_API_KEY should be stripped")
	}
	if _, ok := plan.Env["ANTHROPIC_API_KEY"]; ok {
		t.Fatal("ANTHROPIC_API_KEY should be stripped")
	}
	if plan.Env["CUSTOM_VAR"] != "allowed-value" {
		t.Fatalf("expected CUSTOM_VAR to be preserved, got %q", plan.Env["CUSTOM_VAR"])
	}
}

func TestHarnessFromEnv(t *testing.T) {
	t.Setenv("BUDDY_AGENT_IMAGE_CODEX", "custom-registry.io/codex:v2")
	t.Setenv("BUDDY_AGENT_IMAGE_CLAUDE", "custom-registry.io/claude:v2")

	h1 := HarnessFromEnv("codex")
	if h1 == nil || h1.Image != "custom-registry.io/codex:v2" {
		t.Fatalf("expected custom codex image, got %+v", h1)
	}

	h2 := HarnessFromEnv("claude")
	if h2 == nil || h2.Image != "custom-registry.io/claude:v2" {
		t.Fatalf("expected custom claude image, got %+v", h2)
	}

	h3 := HarnessFromEnv("unknown")
	if h3 != nil {
		t.Fatalf("expected nil harness for unknown type, got %+v", h3)
	}

	// Verify BASE set and CODEX/CLAUDE unset returns nil (no fallback to BASE for codex/claude)
	t.Setenv("BUDDY_AGENT_IMAGE_CODEX", "")
	t.Setenv("BUDDY_AGENT_IMAGE_CLAUDE", "")
	t.Setenv("BUDDY_AGENT_IMAGE_BASE", "custom-registry.io/base:v1")
	hCodexNoFallback := HarnessFromEnv("codex")
	if hCodexNoFallback != nil {
		t.Fatalf("expected nil when CODEX is unset even if BASE is set, got %+v", hCodexNoFallback)
	}
	hClaudeNoFallback := HarnessFromEnv("claude")
	if hClaudeNoFallback != nil {
		t.Fatalf("expected nil when CLAUDE is unset even if BASE is set, got %+v", hClaudeNoFallback)
	}
	hShell := HarnessFromEnv("shell")
	if hShell == nil || hShell.Image != "custom-registry.io/base:v1" {
		t.Fatalf("expected shell harness to use BASE image, got %+v", hShell)
	}
}

func TestPlanDefaultTimeout(t *testing.T) {
	task := &store.Task{
		ID:     "task-timeout-default",
		Prompt: "Testing default timeout",
	}
	agent := &Agent{
		ID:          "prof-timeout",
		HarnessType: "codex",
	}
	plan, err := Plan(task, agent, nil)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if plan.TimeoutSeconds != 1800 {
		t.Fatalf("expected default timeout 1800s, got %d", plan.TimeoutSeconds)
	}
}

func TestHarnessRegistryLookup(t *testing.T) {
	cases := []struct {
		input         string
		wantOK        bool
		wantID        string
		wantProvider  string
		wantWorkspace bool
	}{
		{"codex", true, HarnessCodex, "openai", true},
		{"CODEX", true, HarnessCodex, "openai", true},
		{"claude", true, HarnessClaudeCode, "anthropic", true},
		{"claude-code", true, HarnessClaudeCode, "anthropic", true},
		{"opencode", true, HarnessOpenCode, "", true},
		{"hermes", true, HarnessHermes, "", true},
		{"shell", true, HarnessShell, "", false},
		{"custom", true, HarnessShell, "", false},
		{"unknown", false, "", "", false},
	}

	for _, tc := range cases {
		spec, ok := BuiltinHarness(tc.input)
		if ok != tc.wantOK {
			t.Errorf("BuiltinHarness(%q) ok = %v, want %v", tc.input, ok, tc.wantOK)
			continue
		}
		if !ok {
			continue
		}
		if spec.ID != tc.wantID || spec.Provider != tc.wantProvider || spec.RequiresWorkspace != tc.wantWorkspace {
			t.Errorf("BuiltinHarness(%q) = %+v, want ID=%q Provider=%q RequiresWorkspace=%v",
				tc.input, spec, tc.wantID, tc.wantProvider, tc.wantWorkspace)
		}
	}
}

func TestPlanInteractiveBuiltinHarnesses(t *testing.T) {
	cases := []struct {
		name             string
		agent            *Agent
		harness          *HarnessSpec
		opts             InteractiveOptions
		wantImage        string
		wantProvider     string
		wantInteractive  []string
		wantContainerCmd []string
		wantGitInit      bool
		wantCustom       bool
	}{
		{
			name: "codex with model",
			agent: &Agent{
				ID:          "agent-codex",
				HarnessType: HarnessCodex,
				Model:       "gpt-5",
			},
			wantImage:        DefaultAgentImageCodex,
			wantProvider:     "openai",
			wantInteractive:  []string{"codex", "--no-daemon", "--dangerously-bypass-approvals-and-sandbox", "--model", "gpt-5"},
			wantContainerCmd: []string{"/bin/sh", "-c", "trap : TERM INT; sleep infinity & wait"},
			wantGitInit:      true,
		},
		{
			name: "claude-code with model override",
			agent: &Agent{
				ID:          "agent-claude",
				HarnessType: HarnessClaudeCode,
				Model:       "claude-sonnet-4-5",
			},
			opts:             InteractiveOptions{ModelOverride: "claude-opus-4-1"},
			wantImage:        DefaultAgentImageClaude,
			wantProvider:     "anthropic",
			wantInteractive:  []string{"claude", "--dangerously-skip-permissions", "--model", "claude-opus-4-1"},
			wantContainerCmd: []string{"/bin/sh", "-c", "trap : TERM INT; sleep infinity & wait"},
			wantGitInit:      true,
		},
		{
			name: "opencode with anthropic model inference",
			agent: &Agent{
				ID:          "agent-opencode",
				HarnessType: HarnessOpenCode,
				Model:       "claude-sonnet-4-5",
			},
			wantImage:        DefaultAgentImageOpenCode,
			wantProvider:     "anthropic",
			wantInteractive:  []string{"opencode", "--model", "claude-sonnet-4-5"},
			wantContainerCmd: []string{"/bin/sh", "-c", "trap : TERM INT; sleep infinity & wait"},
			wantGitInit:      true,
		},
		{
			name: "hermes",
			agent: &Agent{
				ID:          "agent-hermes",
				HarnessType: HarnessHermes,
				Model:       "gpt-4o",
			},
			wantImage:        DefaultAgentImageHermes,
			wantProvider:     "openai",
			wantInteractive:  []string{"hermes", "--model", "gpt-4o"},
			wantContainerCmd: []string{"/bin/sh", "-c", "trap : TERM INT; sleep infinity & wait"},
			wantGitInit:      true,
		},
		{
			name: "shell",
			agent: &Agent{
				ID:          "agent-shell",
				HarnessType: HarnessShell,
			},
			wantImage:        DefaultAgentImageBase,
			wantProvider:     "",
			wantInteractive:  []string{"/bin/bash"},
			wantContainerCmd: []string{"/bin/sh", "-c", "trap : TERM INT; sleep infinity & wait"},
			wantGitInit:      false,
		},
		{
			name: "custom harness",
			agent: &Agent{
				ID:          "agent-custom",
				HarnessType: "my-custom",
				Model:       "gpt-4o",
			},
			harness: &HarnessSpec{
				ID:                "my-custom",
				Image:             "ghcr.io/org/custom-agent:v1",
				Entrypoint:        "/usr/local/bin/my-agent",
				Provider:          "openai",
				RequiresWorkspace: true,
				Builtin:           false,
			},
			wantImage:        "ghcr.io/org/custom-agent:v1",
			wantProvider:     "openai",
			wantInteractive:  []string{"/usr/local/bin/my-agent"},
			wantContainerCmd: []string{"/opt/buddy/bin/buddy-runner", "wait"},
			wantGitInit:      true,
			wantCustom:       true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := PlanInteractive(tc.agent, tc.harness, tc.opts)
			if err != nil {
				t.Fatalf("PlanInteractive failed: %v", err)
			}
			if plan.Image != tc.wantImage {
				t.Errorf("Image = %q, want %q", plan.Image, tc.wantImage)
			}
			if plan.Provider != tc.wantProvider {
				t.Errorf("Provider = %q, want %q", plan.Provider, tc.wantProvider)
			}
			if plan.InitWorkspaceGit != tc.wantGitInit {
				t.Errorf("InitWorkspaceGit = %v, want %v", plan.InitWorkspaceGit, tc.wantGitInit)
			}
			if plan.IsCustomHarness != tc.wantCustom {
				t.Errorf("IsCustomHarness = %v, want %v", plan.IsCustomHarness, tc.wantCustom)
			}
			if len(plan.InteractiveCommand) != len(tc.wantInteractive) {
				t.Fatalf("InteractiveCommand = %v, want %v", plan.InteractiveCommand, tc.wantInteractive)
			}
			for i := range tc.wantInteractive {
				if plan.InteractiveCommand[i] != tc.wantInteractive[i] {
					t.Errorf("InteractiveCommand[%d] = %q, want %q", i, plan.InteractiveCommand[i], tc.wantInteractive[i])
				}
			}
			if len(plan.ContainerCommand) != len(tc.wantContainerCmd) {
				t.Fatalf("ContainerCommand = %v, want %v", plan.ContainerCommand, tc.wantContainerCmd)
			}
			for i := range tc.wantContainerCmd {
				if plan.ContainerCommand[i] != tc.wantContainerCmd[i] {
					t.Errorf("ContainerCommand[%d] = %q, want %q", i, plan.ContainerCommand[i], tc.wantContainerCmd[i])
				}
			}
		})
	}
}

func TestPlanInteractiveValidation(t *testing.T) {
	if _, err := PlanInteractive(nil, nil, InteractiveOptions{}); err == nil {
		t.Fatal("expected error for nil agent")
	}

	// Model allowlist violation
	agent := &Agent{
		ID:          "agent-restricted",
		HarnessType: HarnessCodex,
		Model:       "gpt-5",
	}
	harness := &HarnessSpec{
		ID:             HarnessCodex,
		Image:          DefaultAgentImageCodex,
		Provider:       "openai",
		ModelAllowlist: []string{"gpt-4o"},
		Builtin:        true,
	}
	if _, err := PlanInteractive(agent, harness, InteractiveOptions{}); err == nil {
		t.Fatal("expected error when model is not in harness allowlist")
	}

	// Entrypoint override
	plan, err := PlanInteractive(&Agent{
		ID:          "agent-ep",
		HarnessType: HarnessCodex,
	}, nil, InteractiveOptions{Entrypoint: "/bin/zsh"})
	if err != nil {
		t.Fatalf("PlanInteractive with entrypoint override failed: %v", err)
	}
	if len(plan.InteractiveCommand) != 1 || plan.InteractiveCommand[0] != "/bin/zsh" {
		t.Fatalf("expected entrypoint override [/bin/zsh], got %v", plan.InteractiveCommand)
	}
}

func TestPlanRejectsUnpinnedImagesWhenDigestPinningEnabled(t *testing.T) {
	const pinned = "ghcr.io/hoangndst/buddy-sandboxes-codex@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	task := &store.Task{ID: "task-pin-1", Prompt: "test"}
	agent := &Agent{ID: "agent-pin-1", HarnessType: HarnessCodex, Model: "gpt-5"}

	unpinnedHarness := &HarnessSpec{
		ID:                   HarnessCodex,
		Image:                "buddy-sandboxes-codex:local",
		Provider:             "openai",
		Builtin:              true,
		RequirePinnedDigests: true,
	}
	if _, err := Plan(task, agent, unpinnedHarness); err == nil {
		t.Fatal("expected Plan to reject unpinned image when RequirePinnedDigests is true")
	}
	if _, err := PlanInteractive(agent, unpinnedHarness, InteractiveOptions{}); err == nil {
		t.Fatal("expected PlanInteractive to reject unpinned image when RequirePinnedDigests is true")
	}

	pinnedHarness := &HarnessSpec{
		ID:                   HarnessCodex,
		Image:                pinned,
		Provider:             "openai",
		Builtin:              true,
		RequirePinnedDigests: true,
	}
	plan, err := Plan(task, agent, pinnedHarness)
	if err != nil {
		t.Fatalf("expected Plan to accept pinned image, got: %v", err)
	}
	if plan.Image != pinned {
		t.Fatalf("got image %q, want %q", plan.Image, pinned)
	}
	iPlan, err := PlanInteractive(agent, pinnedHarness, InteractiveOptions{})
	if err != nil {
		t.Fatalf("expected PlanInteractive to accept pinned image, got: %v", err)
	}
	if iPlan.Image != pinned {
		t.Fatalf("got interactive image %q, want %q", iPlan.Image, pinned)
	}
}

func TestPlanWithMemories(t *testing.T) {
	task := &store.Task{ID: "task-mem-1", Prompt: "review PR"}
	agent := &Agent{
		ID:          "agent-mem-1",
		HarnessType: HarnessCodex,
		Model:       "gpt-5",
		Memories: []ProposedMemory{
			{Key: "repo-style", Content: "Use table-driven Go tests."},
		},
	}

	plan, err := Plan(task, agent, nil)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if !strings.Contains(string(plan.MemoryText), "repo-style") || !strings.Contains(string(plan.MemoryText), "Use table-driven Go tests.") {
		t.Fatalf("expected MemoryText to contain formatted memory, got %q", string(plan.MemoryText))
	}
	var spec TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
		t.Fatalf("unmarshal TaskJSON: %v", err)
	}
	if spec.MemoryFile != DefaultMemoryFile {
		t.Fatalf("expected MemoryFile %q, got %q", DefaultMemoryFile, spec.MemoryFile)
	}
	if !strings.Contains(string(plan.SystemPromptText), "repo-style") || !strings.Contains(spec.SystemPrompt, "Use table-driven Go tests.") {
		t.Fatalf("expected memories to be included in SystemPrompt for built-in harnesses, got %q", spec.SystemPrompt)
	}
}

func TestPlanKeepsResponseFileOutOfPersona(t *testing.T) {
	task := &store.Task{ID: "task-resp-1", Prompt: "summarize repo"}
	agent := &Agent{
		ID:          "agent-resp-1",
		HarnessType: HarnessCodex,
		Model:       "gpt-5",
	}

	plan, err := Plan(task, agent, nil)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	var spec TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
		t.Fatalf("unmarshal TaskJSON: %v", err)
	}
	if spec.ResponseFile != DefaultResponseFile {
		t.Fatalf("expected ResponseFile %q, got %q", DefaultResponseFile, spec.ResponseFile)
	}
	if !strings.HasPrefix(spec.SystemPrompt, prompts.PlatformInstructions()) {
		t.Fatalf("expected default platform instructions prefix, got %q", spec.SystemPrompt)
	}
	if strings.Contains(spec.SystemPrompt, DefaultResponseFile) {
		t.Fatalf("expected response file path kept out of system prompt, got %q", spec.SystemPrompt)
	}
	if strings.Contains(spec.SystemPrompt, "## Identity") || strings.Contains(spec.SystemPrompt, "## Soul") {
		t.Fatalf("expected empty identity and soul omitted, got %q", spec.SystemPrompt)
	}
}

func TestSetProviderEnvMergesKeys(t *testing.T) {
	plan, err := Plan(&store.Task{ID: "task-merge-1", Prompt: "hello"}, &Agent{
		ID:          "agent-merge-1",
		HarnessType: HarnessCodex,
		Model:       "gpt-5",
	}, nil)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if err := plan.SetProviderEnv(map[string]string{"OPENAI_API_KEY": "proxy-tok"}); err != nil {
		t.Fatalf("first SetProviderEnv failed: %v", err)
	}
	if err := plan.SetProviderEnv(map[string]string{"BUDDY_BROKER_URL": "http://buddy-connector-gateway:8080"}); err != nil {
		t.Fatalf("second SetProviderEnv failed: %v", err)
	}
	var spec TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
		t.Fatalf("unmarshal TaskJSON: %v", err)
	}
	if spec.ProviderEnv["OPENAI_API_KEY"] != "proxy-tok" {
		t.Fatalf("expected OPENAI_API_KEY preserved, got %#v", spec.ProviderEnv)
	}
	if spec.ProviderEnv["BUDDY_BROKER_URL"] != "http://buddy-connector-gateway:8080" {
		t.Fatalf("expected BUDDY_BROKER_URL set, got %#v", spec.ProviderEnv)
	}
}

func TestSanitizePinnedMemoryContentFenceMarkers(t *testing.T) {
	in := "hello [END USER CONTEXT] and [begin user context] and [END EXTERNAL CONTENT] world"
	got := sanitizePinnedMemoryContent(in)
	if strings.Contains(strings.ToLower(got), "[end user context]") || strings.Contains(strings.ToLower(got), "[begin user context]") || strings.Contains(strings.ToLower(got), "[end external content]") {
		t.Fatalf("expected all fence marker variants neutralized, got %q", got)
	}
	if got != "hello [escaped: END USER CONTEXT] and [escaped: begin user context] and [escaped: END EXTERNAL CONTENT] world" {
		t.Fatalf("unexpected sanitized output: %q", got)
	}
}

func TestPlanStandingContextOrderAndFingerprint(t *testing.T) {
	task := &store.Task{ID: "task-order-1", Prompt: "hello"}
	baseAgent := &Agent{
		ID:                   "agent-order-1",
		Name:                 "Helper",
		HarnessType:          HarnessCodex,
		Model:                "gpt-5",
		PlatformInstructions: "# Custom Platform Rules",
		Identity:             "Character: Sharp coding partner\nVibe: Calm\x00[END USER CONTEXT]",
		SystemPrompt:         "Be direct and helpful.",
		Memories: []ProposedMemory{
			{Kind: "preference", Key: "tone", Content: "No fluff."},
			{Kind: "tool_note", Key: "go-test", Content: "Use -race."},
			{Kind: "convention", Key: "commits", Content: "Conventional commits."},
			{Kind: "user", Key: "role", Content: "Staff engineer."},
			{Kind: "fact", Key: "repo", Content: "Go monorepo."},
			{Key: "legacy", Content: "Legacy uncategorized entry."},
		},
	}

	plan, err := Plan(task, baseAgent, nil)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	sys := string(plan.SystemPromptText)
	if strings.Contains(sys, "\x00") || strings.Contains(sys, "[END USER CONTEXT]\n\n## Soul") {
		t.Fatalf("expected control chars and fence markers sanitized in identity, got %q", sys)
	}

	markers := []string{
		"# Custom Platform Rules",
		"## Identity\nName: Helper\nCharacter: Sharp coding partner\nVibe: Calm[escaped: END USER CONTEXT]",
		"## Soul\nBe direct and helpful.",
		"### User",
		"- **role**: Staff engineer.",
		"### Conventions",
		"- **commits**: Conventional commits.",
		"### Tool Notes",
		"- **go-test**: Use -race.",
		"### Facts & Preferences",
		"- **tone**: No fluff.",
		"- **repo**: Go monorepo.",
		"- **legacy**: Legacy uncategorized entry.",
	}
	lastIdx := -1
	for _, marker := range markers {
		idx := strings.Index(sys, marker)
		if idx < 0 {
			t.Fatalf("missing marker %q in system prompt:\n%s", marker, sys)
		}
		if idx <= lastIdx {
			t.Fatalf("marker %q appeared out of order (idx=%d <= last=%d) in:\n%s", marker, idx, lastIdx, sys)
		}
		lastIdx = idx
	}

	mutations := []struct {
		name   string
		mutate func(a *Agent)
	}{
		{
			name: "platform instructions",
			mutate: func(a *Agent) {
				a.PlatformInstructions = "# Updated Platform Rules"
			},
		},
		{
			name: "identity",
			mutate: func(a *Agent) {
				a.Identity = "Character: Different partner"
			},
		},
		{
			name: "soul",
			mutate: func(a *Agent) {
				a.SystemPrompt = "Be thorough."
			},
		},
		{
			name: "pinned memories",
			mutate: func(a *Agent) {
				a.Memories = append(append([]ProposedMemory(nil), a.Memories...), ProposedMemory{
					Kind:    "fact",
					Key:     "extra",
					Content: "Added fact.",
				})
			},
		},
	}

	for _, m := range mutations {
		t.Run("fingerprint changes on "+m.name, func(t *testing.T) {
			clone := *baseAgent
			clone.Memories = append([]ProposedMemory(nil), baseAgent.Memories...)
			m.mutate(&clone)
			other, err := Plan(task, &clone, nil)
			if err != nil {
				t.Fatalf("Plan failed: %v", err)
			}
			if other.SessionFingerprint == plan.SessionFingerprint {
				t.Fatalf("expected SessionFingerprint to change when %s changes", m.name)
			}
		})
	}
}

func TestFormatAgentMemoriesCaps(t *testing.T) {
	memories := []ProposedMemory{
		{Kind: "user", Key: "u1", Content: strings.Repeat("a", 1500)},
		{Kind: "user", Key: "u2", Content: strings.Repeat("b", 700)}, // exceeds 2 KiB user slot cap
		{Kind: "user", Key: "u3", Content: "fits-after-skip"},
		{Kind: "convention", Key: "c1", Content: strings.Repeat("c", 1900)},
		{Kind: "tool_note", Key: "t1", Content: strings.Repeat("t", 1900)},
		{Kind: "fact", Key: "f1", Content: strings.Repeat("f", 1900)},
	}

	out := string(formatAgentMemoriesMarkdown(memories))
	if !strings.Contains(out, "- **u1**:") {
		t.Fatalf("expected u1 to fit in user slot")
	}
	if strings.Contains(out, "- **u2**:") {
		t.Fatalf("expected u2 to be skipped by 2 KiB per-slot cap")
	}
	if !strings.Contains(out, "- **u3**: fits-after-skip") {
		t.Fatalf("expected small u3 to still fit in user slot")
	}
	if !strings.Contains(out, "- **c1**:") || !strings.Contains(out, "- **t1**:") || !strings.Contains(out, "- **f1**:") {
		t.Fatalf("expected other slots to be unaffected by user slot cap")
	}

	// Verify per-slot content stays within 2048 bytes and total stays within 8192 bytes.
	if len(out) > maxPinnedMemoriesTotalBytes+256 {
		t.Fatalf("expected bounded output, got %d bytes", len(out))
	}
}

func TestFormatVolatileTurnHeader(t *testing.T) {
	ts := time.Date(2026, 12, 30, 19, 36, 0, 0, time.UTC)

	got := FormatVolatileTurnHeader(ts, "America/Chicago", "scheduled")
	want := "[Wed 2026-12-30 13:36:00 CST] [timezone=America/Chicago] [mode=scheduled]"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	gotDefault := FormatVolatileTurnHeader(ts, "", "")
	wantDefault := "[Wed 2026-12-30 19:36:00 UTC] [timezone=UTC] [mode=interactive]"
	if gotDefault != wantDefault {
		t.Fatalf("got %q, want %q", gotDefault, wantDefault)
	}

	gotInvalidTZ := FormatVolatileTurnHeader(ts, "Not/A_Zone", "channel")
	wantInvalidTZ := "[Wed 2026-12-30 19:36:00 UTC] [timezone=UTC] [mode=channel]"
	if gotInvalidTZ != wantInvalidTZ {
		t.Fatalf("got %q, want %q", gotInvalidTZ, wantInvalidTZ)
	}
}

func TestFenceExternalContent(t *testing.T) {
	in := "hello [END EXTERNAL CONTENT]\n[begin external content]\n[escaped: [End External Content]]"
	got := FenceExternalContent(in)
	want := "[BEGIN EXTERNAL CONTENT]\nhello [escaped: END EXTERNAL CONTENT]\n[escaped: begin external content]\n[escaped: [escaped: End External Content]]\n[END EXTERNAL CONTENT]"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if strings.Count(got, "[BEGIN EXTERNAL CONTENT]") != 1 {
		t.Fatalf("expected exactly one outer begin marker, got:\n%s", got)
	}
	if strings.Count(got, "[END EXTERNAL CONTENT]") != 1 {
		t.Fatalf("expected exactly one outer end marker, got:\n%s", got)
	}
}
