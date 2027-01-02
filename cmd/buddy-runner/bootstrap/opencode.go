package bootstrap

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// OpenCode merges Buddy provider config into $XDG_CONFIG_HOME/opencode/opencode.json.
// API keys remain referenced via {env:OPENAI_API_KEY} and are never written to disk.
type OpenCode struct{}

func (OpenCode) Configure(_ context.Context, env Env) error {
	provider, modelID := resolveOpenCodeModel(env)
	anthropicURL := strings.TrimRight(env.AnthropicBaseURL, "/")
	if anthropicURL != "" && !strings.HasSuffix(anthropicURL, "/v1") {
		anthropicURL += "/v1"
	}
	if env.OpenAIBaseURL == "" && anthropicURL == "" && (provider == "" || modelID == "") {
		return nil
	}

	cfgBase := env.XDGConfigHome
	if cfgBase == "" {
		cfgBase = filepath.Join(env.Home, ".config")
	}
	cfgPath := filepath.Join(cfgBase, "opencode", "opencode.json")

	doc := map[string]any{}
	if raw, err := os.ReadFile(cfgPath); err == nil {
		_ = json.Unmarshal(raw, &doc)
		if doc == nil {
			doc = map[string]any{}
		}
	}

	providers := ensureMap(doc, "provider")
	if env.OpenAIBaseURL != "" {
		npmPkg := "@ai-sdk/openai-compatible"
		if env.OpenAIAPIMode == "responses" {
			npmPkg = "@ai-sdk/openai"
		}
		buddyOpenAI := ensureMap(providers, "buddy-openai")
		buddyOpenAI["npm"] = npmPkg
		buddyOpenAI["name"] = "Buddy OpenAI"
		opts := ensureMap(buddyOpenAI, "options")
		opts["baseURL"] = env.OpenAIBaseURL
		opts["apiKey"] = "{env:OPENAI_API_KEY}"
		delete(providers, "openai")
	}
	if anthropicURL != "" {
		anth := ensureMap(providers, "anthropic")
		opts := ensureMap(anth, "options")
		opts["baseURL"] = anthropicURL
	}
	if provider != "" && modelID != "" {
		p := ensureMap(providers, provider)
		models := ensureMap(p, "models")
		if _, exists := models[modelID]; !exists {
			models[modelID] = map[string]any{
				"name":      modelID,
				"tool_call": true,
			}
		}
		doc["model"] = provider + "/" + modelID
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(cfgPath, append(out, '\n'), 0o600)
}

func resolveOpenCodeModel(env Env) (provider, modelID string) {
	if env.OpenAIBaseURL != "" && env.OpenAIModel != "" {
		m := env.OpenAIModel
		m = strings.TrimPrefix(m, "openai/")
		m = strings.TrimPrefix(m, "buddy-openai/")
		return "buddy-openai", m
	}
	if env.AnthropicBaseURL != "" && env.AnthropicModel != "" {
		m := strings.TrimPrefix(env.AnthropicModel, providerAnthropic+"/")
		return providerAnthropic, m
	}
	return "", ""
}

func ensureMap(parent map[string]any, key string) map[string]any {
	if cur, ok := parent[key].(map[string]any); ok && cur != nil {
		return cur
	}
	m := map[string]any{}
	parent[key] = m
	return m
}
