package sbx

import (
	"os"
	"reflect"
	"testing"
)

func TestPresetResolution(t *testing.T) {
	tests := []struct {
		input         string
		expectedImage string
		expectedCmd   string
	}{
		{"claude", "ghcr.io/hoangndst/buddy-sandboxes-claude-code:2.1.330", "claude"},
		{"codex", "ghcr.io/hoangndst/buddy-sandboxes-codex:0.171.0", "codex"},
		{"aider", "paulgauthier/aider:latest", "aider"},
		{"shell", "ubuntu:24.04", "/bin/bash"},
		{"python:3.12", "python:3.12", ""},
		{"custom/agent:v1", "custom/agent:v1", ""},
	}

	for _, tc := range tests {
		p := ResolvePresetOrImage(tc.input)
		if p.Image != tc.expectedImage {
			t.Errorf("for input %q, expected image %q, got %q", tc.input, tc.expectedImage, p.Image)
		}
		if tc.expectedCmd != "" {
			if len(p.Command) == 0 || p.Command[0] != tc.expectedCmd {
				t.Errorf("for input %q, expected command %q, got %+v", tc.input, tc.expectedCmd, p.Command)
			}
		}
	}
}

func TestClaudePresetUsesPinnedDetachedImage(t *testing.T) {
	preset := ResolvePresetOrImage("claude")
	if !preset.Pinned {
		t.Fatal("Claude preset must use a version-pinned image for detached Sandbox runs")
	}
}

func TestFilterWhitelistedEnvNeverForwardsProviderCredentials(t *testing.T) {
	// Setup test host environment
	_ = os.Setenv("ANTHROPIC_API_KEY", "test-anthropic-secret")
	_ = os.Setenv("OPENAI_API_KEY", "test-openai-secret")
	_ = os.Setenv("SENSITIVE_HOST_KEY", "must-not-leak")
	defer func() {
		_ = os.Unsetenv("ANTHROPIC_API_KEY")
		_ = os.Unsetenv("OPENAI_API_KEY")
		_ = os.Unsetenv("SENSITIVE_HOST_KEY")
	}()

	// Provider keys are stored by Buddy and are not read from the host environment.
	claudePreset := ResolvePresetOrImage("claude")
	envs, _ := FilterWhitelistedEnv(claudePreset, []string{"CUSTOM_USER_VAR=custom_val"})

	var hasAnthropic, hasOpenAI, hasSensitive, hasCustom bool
	for _, e := range envs {
		switch e.Name {
		case "ANTHROPIC_API_KEY":
			hasAnthropic = true
			if e.Value != "test-anthropic-secret" {
				t.Errorf("expected test-anthropic-secret, got %q", e.Value)
			}
		case "OPENAI_API_KEY":
			hasOpenAI = true
		case "SENSITIVE_HOST_KEY":
			hasSensitive = true
		case "CUSTOM_USER_VAR":
			hasCustom = true
			if e.Value != "custom_val" {
				t.Errorf("expected custom_val, got %q", e.Value)
			}
		}
	}

	if hasAnthropic {
		t.Error("ANTHROPIC_API_KEY leaked into sandbox environment")
	}
	if hasOpenAI {
		t.Error("OPENAI_API_KEY should NOT be forwarded for claude preset without explicit user flag")
	}
	if hasSensitive {
		t.Error("SENSITIVE_HOST_KEY leaked to sandbox environment")
	}
	if !hasCustom {
		t.Error("expected CUSTOM_USER_VAR to be present")
	}

	// Explicit provider-key flags are rejected by run validation and never make it through filtering.
	_ = os.Setenv("ANTHROPIC_API_KEY", "host-default-key")
	overrideEnvs, _ := FilterWhitelistedEnv(claudePreset, []string{"ANTHROPIC_API_KEY=explicit-user-key"})
	for _, env := range overrideEnvs {
		if env.Name == "ANTHROPIC_API_KEY" {
			t.Fatal("explicit provider key leaked into sandbox environment")
		}
	}
}

func TestParsePortSpec(t *testing.T) {
	tests := []struct {
		input     string
		wantLocal int
		wantRem   int
		wantErr   bool
	}{
		{"8080", 8080, 8080, false},
		{"3000:3000", 3000, 3000, false},
		{"127.0.0.1:8080", 0, 0, true},
		{"abc:8080", 0, 0, true},
		{"70000:80", 0, 0, true},
		{"-1", 0, 0, true},
	}

	for _, tc := range tests {
		l, r, err := parsePortSpec(tc.input)
		if (err != nil) != tc.wantErr {
			t.Errorf("parsePortSpec(%q) unexpected err %v, wantErr %v", tc.input, err, tc.wantErr)
		}
		if !tc.wantErr {
			if l != tc.wantLocal || r != tc.wantRem {
				t.Errorf("parsePortSpec(%q) = (%d, %d), want (%d, %d)", tc.input, l, r, tc.wantLocal, tc.wantRem)
			}
		}
	}
}

func TestBuildAgentCommand(t *testing.T) {
	claudePreset := ResolvePresetOrImage("claude")
	codexPreset := ResolvePresetOrImage("codex")
	aiderPreset := ResolvePresetOrImage("aider")
	shellPreset := ResolvePresetOrImage("shell")

	tests := []struct {
		name       string
		preset     Preset
		taskArgs   []string
		model      string
		entrypoint string
		want       []string
	}{
		{
			name:   "codex interactive default",
			preset: codexPreset,
			want:   []string{"codex", "--no-daemon", "--dangerously-bypass-approvals-and-sandbox"},
		},
		{
			name:   "codex interactive with model",
			preset: codexPreset,
			model:  "gpt-5",
			want:   []string{"codex", "--no-daemon", "--dangerously-bypass-approvals-and-sandbox", "--model", "gpt-5"},
		},
		{
			name:     "codex headless task mode",
			preset:   codexPreset,
			taskArgs: []string{"Fix", "compiler", "errors"},
			want: []string{
				"codex", "--no-daemon", "--dangerously-bypass-approvals-and-sandbox",
				"exec", "--skip-git-repo-check", "Fix compiler errors",
			},
		},
		{
			name:     "codex headless task mode with model",
			preset:   codexPreset,
			taskArgs: []string{"Refactor", "storage"},
			model:    "o3-mini",
			want: []string{
				"codex", "--no-daemon", "--dangerously-bypass-approvals-and-sandbox",
				"--model", "o3-mini", "exec", "--skip-git-repo-check", "Refactor storage",
			},
		},
		{
			name:     "codex headless explicit exec",
			preset:   codexPreset,
			taskArgs: []string{"exec", "--skip-git-repo-check", "custom command"},
			want: []string{
				"codex", "--no-daemon", "--dangerously-bypass-approvals-and-sandbox",
				"exec", "--skip-git-repo-check", "custom command",
			},
		},
		{
			name:   "claude interactive default",
			preset: claudePreset,
			want:   []string{"claude", "--dangerously-skip-permissions"},
		},
		{
			name:   "claude interactive with model",
			preset: claudePreset,
			model:  "claude-3-7-sonnet",
			want:   []string{"claude", "--dangerously-skip-permissions", "--model", "claude-3-7-sonnet"},
		},
		{
			name:     "claude headless task mode",
			preset:   claudePreset,
			taskArgs: []string{"Implement", "auth", "middleware"},
			want:     []string{"claude", "--dangerously-skip-permissions", "-p", "Implement auth middleware"},
		},
		{
			name:     "claude headless explicit print",
			preset:   claudePreset,
			taskArgs: []string{"-p", "check tests"},
			want:     []string{"claude", "--dangerously-skip-permissions", "-p", "check tests"},
		},
		{
			name:     "aider with model and args",
			preset:   aiderPreset,
			model:    "gpt-4o",
			taskArgs: []string{"--message", "hello"},
			want:     []string{"aider", "--model", "gpt-4o", "--message", "hello"},
		},
		{
			name:     "shell with args",
			preset:   shellPreset,
			taskArgs: []string{"-c", "ls -la"},
			want:     []string{"/bin/bash", "-c", "ls -la"},
		},
		{
			name:       "custom entrypoint overrides preset",
			preset:     codexPreset,
			entrypoint: "/usr/local/bin/my-agent",
			taskArgs:   []string{"--dry-run"},
			want:       []string{"/usr/local/bin/my-agent", "--dry-run"},
		},
		{
			name: "generic provider-backed preset with prompt args",
			preset: Preset{
				Name:                    "opencode",
				Image:                   "ghcr.io/example/opencode:1.0.0",
				Command:                 []string{"opencode", "--auto"},
				Provider:                "openai",
				SupportsModel:           true,
				TaskPromptArgs:          []string{"run"},
				TaskPassthroughPrefixes: []string{"run"},
				Pinned:                  true,
				InitWorkspaceGit:        true,
			},
			model:    "gpt-4o",
			taskArgs: []string{"fix", "tests"},
			want:     []string{"opencode", "--auto", "--model", "gpt-4o", "run", "fix tests"},
		},
		{
			name: "generic provider-backed preset passthrough prefix",
			preset: Preset{
				Name:                    "opencode",
				Image:                   "ghcr.io/example/opencode:1.0.0",
				Command:                 []string{"opencode", "--auto"},
				Provider:                "openai",
				SupportsModel:           true,
				TaskPromptArgs:          []string{"run"},
				TaskPassthroughPrefixes: []string{"run"},
			},
			taskArgs: []string{"run", "--quiet", "fix tests"},
			want:     []string{"opencode", "--auto", "run", "--quiet", "fix tests"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := BuildAgentCommand(tc.preset, tc.taskArgs, tc.model, tc.entrypoint)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("BuildAgentCommand() = %v, want %v", got, tc.want)
			}
		})
	}
}
