package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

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

// stopStaleHermesGateway stops any detached Hermes gateway daemon left over from
// an earlier turn so the next ACP turn starts one with the rotated env credentials.
func stopStaleHermesGateway(ctx context.Context) {
	pids := findHermesGatewayPIDs(os.Getpid())
	if len(pids) == 0 {
		return
	}
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		default:
		}
		pids = findHermesGatewayPIDs(os.Getpid())
		if len(pids) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, pid := range findHermesGatewayPIDs(os.Getpid()) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func findHermesGatewayPIDs(selfPID int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 || pid == selfPID {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		cmdline := strings.ReplaceAll(string(raw), "\x00", " ")
		if strings.Contains(cmdline, "hermes_cli.main") && strings.Contains(cmdline, "gateway run") {
			pids = append(pids, pid)
		}
	}
	return pids
}
