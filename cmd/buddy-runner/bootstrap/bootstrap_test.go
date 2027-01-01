package bootstrap

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestHermesConfigureMergesDefaultsAndStripsAPIKey(t *testing.T) {
	dir := t.TempDir()
	defaultsPath := filepath.Join(dir, "defaults.yaml")
	defaults := `approvals:
  mode: smart
agent:
  disabled_toolsets:
    - connections
tools:
  tool_search:
    enabled: "off"
  connectors:
    enabled: false
`
	if err := os.WriteFile(defaultsPath, []byte(defaults), 0o644); err != nil {
		t.Fatal(err)
	}

	hermesHome := filepath.Join(dir, ".hermes")
	if err := os.MkdirAll(hermesHome, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `user_pref: keep-me
agent:
  disabled_toolsets:
    - custom_toolset
model:
  api_key: stale-key-should-be-removed
  provider: custom
  base_url: http://old:8080
`
	cfgPath := filepath.Join(hermesHome, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	err := (Hermes{}).Configure(context.Background(), Env{
		Home:             dir,
		HermesHome:       hermesHome,
		HermesConfigPath: defaultsPath,
		OpenAIBaseURL:    "http://new:8080/v1",
		OpenAIModel:      "nvidia/nemotron",
	})
	if err != nil {
		t.Fatalf("Configure failed: %v", err)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := yaml.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["user_pref"] != "keep-me" {
		t.Fatalf("expected user_pref preserved, got %v", got["user_pref"])
	}
	model := got["model"].(map[string]any)
	if _, hasKey := model["api_key"]; hasKey {
		t.Fatalf("expected model.api_key removed, got %v", model)
	}
	if model["base_url"] != "http://new:8080/v1" ||
		model["default"] != "nvidia/nemotron" ||
		model["provider"] != "custom" {
		t.Fatalf("unexpected model section: %v", model)
	}
	tools := got["tools"].(map[string]any)
	if tools["tool_search"].(map[string]any)["enabled"] != "off" {
		t.Fatalf("expected tool_search disabled, got %v", tools["tool_search"])
	}
	if tools["connectors"].(map[string]any)["enabled"] != false {
		t.Fatalf("expected connectors disabled, got %v", tools["connectors"])
	}
	disabled := got["agent"].(map[string]any)["disabled_toolsets"].([]any)
	if len(disabled) != 2 {
		t.Fatalf("expected both custom_toolset and connections, got %v", disabled)
	}
}

func TestHermesConfigureHandlesEmptyAndMalformedYAML(t *testing.T) {
	dir := t.TempDir()
	defaultsPath := filepath.Join(dir, "defaults.yaml")
	if err := os.WriteFile(defaultsPath, []byte("tools:\n  tool_search:\n    enabled: \"off\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hermesHome := filepath.Join(dir, ".hermes")
	if err := os.MkdirAll(hermesHome, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(hermesHome, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte(":::not-yaml::: ["), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := (Hermes{}).Configure(context.Background(), Env{
		Home:             dir,
		HermesHome:       hermesHome,
		HermesConfigPath: defaultsPath,
	}); err != nil {
		t.Fatalf("expected malformed file to be replaced cleanly, got error: %v", err)
	}
	raw, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(raw), "tool_search") {
		t.Fatalf("expected defaults written, got %q", string(raw))
	}
}

func TestCodexConfigureBrokerMode(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.toml")
	content := "model = \"old-model\"\nbase_url = \"http://old\"\n"
	if err := os.WriteFile(src, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := (Codex{}).Configure(context.Background(), Env{
		Home:              dir,
		BuddyProviderMode: "broker",
		CodexConfigPath:   src,
		OpenAIModel:       "gpt-5",
		OpenAIBaseURL:     "http://broker:8080/v1",
	}); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dir, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	if !strings.Contains(s, `model = "gpt-5"`) || !strings.Contains(s, `base_url = "http://broker:8080/v1"`) {
		t.Fatalf("unexpected codex config: %s", s)
	}
}

func TestClaudeConfigurePreservesState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".claude.json")
	if err := os.WriteFile(path, []byte(`{"theme":"dark"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (Claude{}).Configure(context.Background(), Env{Home: dir}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["theme"] != "dark" || got["hasCompletedOnboarding"] != true {
		t.Fatalf("unexpected claude state: %v", got)
	}
}

func TestOpenCodeConfigureUsesEnvAPIKey(t *testing.T) {
	dir := t.TempDir()
	if err := (OpenCode{}).Configure(context.Background(), Env{
		Home:          dir,
		OpenAIBaseURL: "http://broker:8080/v1",
		OpenAIModel:   "openai/my-model",
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".config", "opencode", "opencode.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["model"] != "buddy-openai/my-model" {
		t.Fatalf("unexpected model: %v", got["model"])
	}
	opts := got["provider"].(map[string]any)["buddy-openai"].(map[string]any)["options"].(map[string]any)
	if opts["apiKey"] != "{env:OPENAI_API_KEY}" {
		t.Fatalf("expected env apiKey ref, got %v", opts["apiKey"])
	}
}
