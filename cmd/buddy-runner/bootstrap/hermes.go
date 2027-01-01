package bootstrap

import (
	"context"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const defaultHermesConfigPath = "/etc/buddy/hermes/config.yaml"

// Hermes merges /etc/buddy/hermes/config.yaml defaults and runtime provider overrides
// into $HERMES_HOME/config.yaml, keeping rotating API keys off disk.
type Hermes struct{}

func (Hermes) Configure(ctx context.Context, env Env) error {
	hermesDir := env.HermesHome
	if hermesDir == "" {
		hermesDir = filepath.Join(env.Home, ".hermes")
	}
	defaultsPath := env.HermesConfigPath
	if defaultsPath == "" {
		defaultsPath = defaultHermesConfigPath
	}

	provider, baseURL, modelName := resolveHermesProvider(env)
	defaults := loadYAMLDict(defaultsPath)
	if len(defaults) == 0 && baseURL == "" {
		return nil
	}

	cfgPath := filepath.Join(hermesDir, "config.yaml")
	data := loadYAMLDict(cfgPath)
	if len(defaults) > 0 {
		mergeDefaults(data, defaults)
	}
	if baseURL != "" {
		model := ensureMap(data, "model")
		if provider != "" {
			model["provider"] = provider
		}
		model["base_url"] = baseURL
		// Rotating per-execution keys stay in CUSTOM_API_KEY env var; Hermes 1.1.2
		// refuses session/load when model.api_key changes on disk.
		delete(model, "api_key")
		if modelName != "" {
			model["default"] = modelName
		}
	}

	out, err := yaml.Marshal(data)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(cfgPath, out, 0o600); err != nil {
		return err
	}
	if baseURL != "" {
		stopStaleHermesGateway(ctx)
	}
	return nil
}

func resolveHermesProvider(env Env) (provider, baseURL, modelName string) {
	p := env.HermesProvider
	if p == providerAnthropic || (p == "" && env.AnthropicBaseURL != "" && env.OpenAIBaseURL == "") {
		return providerAnthropic, env.AnthropicBaseURL, env.AnthropicModel
	}
	if env.OpenAIBaseURL != "" {
		if p == "" || p == "openai" {
			p = "custom"
		}
		return p, env.OpenAIBaseURL, env.OpenAIModel
	}
	return "", "", ""
}

func loadYAMLDict(path string) map[string]any {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return map[string]any{}
	}
	var loaded map[string]any
	if err := yaml.Unmarshal(raw, &loaded); err != nil || loaded == nil {
		return map[string]any{}
	}
	return loaded
}
