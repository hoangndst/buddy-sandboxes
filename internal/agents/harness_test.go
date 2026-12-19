package agents

import (
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func TestBuiltinHarnesses(t *testing.T) {
	builtins := BuiltinHarnesses()
	if len(builtins) != 6 {
		t.Fatalf("expected 6 builtin harnesses, got %d", len(builtins))
	}
	if got := CanonicalHarnessID("agy"); got != HarnessAntigravity {
		t.Fatalf("expected agy alias to resolve to %s, got %s", HarnessAntigravity, got)
	}
	want := map[string]struct {
		image             string
		provider          string
		requiresWorkspace bool
	}{
		HarnessCodex:       {DefaultAgentImageCodex, "openai", true},
		HarnessClaudeCode:  {DefaultAgentImageClaude, "anthropic", true},
		HarnessOpenCode:    {DefaultAgentImageOpenCode, "", true},
		HarnessHermes:      {DefaultAgentImageHermes, "", true},
		HarnessAntigravity: {DefaultAgentImageAntigravity, "", true},
		HarnessShell:       {DefaultAgentImageBase, "", false},
	}
	for _, h := range builtins {
		if !h.Builtin {
			t.Errorf("builtin harness %q must have Builtin=true", h.ID)
		}
		if h.Entrypoint != DefaultEntrypoint {
			t.Errorf("builtin harness %q entrypoint = %q, want %q", h.ID, h.Entrypoint, DefaultEntrypoint)
		}
		w, ok := want[h.ID]
		if !ok {
			t.Errorf("unexpected builtin harness %q", h.ID)
			continue
		}
		if h.Image != w.image || h.Provider != w.provider || h.RequiresWorkspace != w.requiresWorkspace {
			t.Errorf("builtin %q = %+v, want image=%q provider=%q requiresWorkspace=%v",
				h.ID, h, w.image, w.provider, w.requiresWorkspace)
		}
	}
}

func TestResolveHarnessEnvOverridesBuiltinOnly(t *testing.T) {
	t.Setenv("BUDDY_AGENT_IMAGE_OPENCODE", "registry.example.com/opencode:v1")
	t.Setenv("BUDDY_AGENT_IMAGE_HERMES", "registry.example.com/hermes:v1")
	t.Setenv("BUDDY_AGENT_IMAGE_CODEX", "registry.example.com/codex:v1")

	openCode, ok := BuiltinHarness(HarnessOpenCode)
	if !ok {
		t.Fatal("expected opencode builtin")
	}
	resolvedOpenCode := ResolveHarness(openCode)
	if resolvedOpenCode.Image != "registry.example.com/opencode:v1" {
		t.Fatalf("expected opencode env override, got %q", resolvedOpenCode.Image)
	}
	if openCode.Image != DefaultAgentImageOpenCode {
		t.Fatalf("ResolveHarness mutated input spec image to %q", openCode.Image)
	}

	hermes, ok := BuiltinHarness(HarnessHermes)
	if !ok {
		t.Fatal("expected hermes builtin")
	}
	resolvedHermes := ResolveHarness(hermes)
	if resolvedHermes.Image != "registry.example.com/hermes:v1" {
		t.Fatalf("expected hermes env override, got %q", resolvedHermes.Image)
	}

	custom := &HarnessSpec{
		ID:          "codex",
		Image:       "registry.example.com/custom-codex:pinned",
		Builtin:     false,
		SpecVersion: SpecVersion,
	}
	resolvedCustom := ResolveHarness(custom)
	if resolvedCustom.Image != "registry.example.com/custom-codex:pinned" {
		t.Fatalf("non-builtin harness must not be overridden by env, got %q", resolvedCustom.Image)
	}
}

func TestPlanFlexibleProvidersAndChecks(t *testing.T) {
	task := &store.Task{
		ID:            "task-flex-1",
		WorkspaceName: "ws-1",
		Prompt:        "Fix bug",
	}

	cases := []struct {
		name         string
		agent        *Agent
		harness      *HarnessSpec
		wantProvider string
		wantErr      bool
	}{
		{
			name:         "opencode infers anthropic from claude model",
			agent:        &Agent{ID: "a1", HarnessType: HarnessOpenCode, Model: "claude-3-5-sonnet"},
			wantProvider: "anthropic",
		},
		{
			name:         "opencode infers anthropic from anthropic/ prefix",
			agent:        &Agent{ID: "a2", HarnessType: HarnessOpenCode, Model: "anthropic/claude-sonnet-4-5"},
			wantProvider: "anthropic",
		},
		{
			name:         "opencode infers openai from gpt model",
			agent:        &Agent{ID: "a3", HarnessType: HarnessOpenCode, Model: "gpt-4o"},
			wantProvider: "openai",
		},
		{
			name:         "hermes infers openai from openai-compatible model",
			agent:        &Agent{ID: "a4", HarnessType: HarnessHermes, Model: "grok-3"},
			wantProvider: "openai",
		},
		{
			name:         "hermes respects explicit anthropic provider",
			agent:        &Agent{ID: "a5", HarnessType: HarnessHermes, Provider: "anthropic", Model: "custom-model"},
			wantProvider: "anthropic",
		},
		{
			name:    "codex rejects anthropic provider",
			agent:   &Agent{ID: "a6", HarnessType: HarnessCodex, Provider: "anthropic", Model: "gpt-4o"},
			wantErr: true,
		},
		{
			name:    "claude-code rejects openai provider",
			agent:   &Agent{ID: "a7", HarnessType: HarnessClaudeCode, Provider: "openai", Model: "claude-3-5-sonnet"},
			wantErr: true,
		},
		{
			name:    "shell rejects explicit provider",
			agent:   &Agent{ID: "a8", HarnessType: HarnessShell, Provider: "openai"},
			wantErr: true,
		},
		{
			name:    "harness model allowlist enforced",
			agent:   &Agent{ID: "a9", HarnessType: HarnessOpenCode, Model: "gpt-4o"},
			harness: &HarnessSpec{ID: HarnessOpenCode, Image: DefaultAgentImageOpenCode, RequiresWorkspace: true, Builtin: true, ModelAllowlist: []string{"claude-sonnet-4-5"}},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := Plan(task, tc.agent, tc.harness)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (plan=%+v)", plan)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if plan.Provider != tc.wantProvider {
				t.Fatalf("plan.Provider = %q, want %q", plan.Provider, tc.wantProvider)
			}
		})
	}
}

func TestPlanPreservesExplicitHarnessAuthority(t *testing.T) {
	task := &store.Task{
		ID:     "task-auth-1",
		Prompt: "run shell",
	}
	agent := &Agent{
		ID:          "prof-codex",
		HarnessType: HarnessCodex,
	}
	shellSpec, ok := BuiltinHarness(HarnessShell)
	if !ok {
		t.Fatal("expected shell builtin")
	}
	plan, err := Plan(task, agent, shellSpec)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if plan.Provider != "" {
		t.Fatalf("expected empty provider from explicit shell harness, got %q", plan.Provider)
	}
	if plan.RequiresWorkspace {
		t.Fatal("expected RequiresWorkspace=false from explicit shell harness")
	}
}
