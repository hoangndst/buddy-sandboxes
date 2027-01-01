package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

const providerAnthropic = "anthropic"

// Env holds the runtime environment values used to configure a harness home directory.
// Rotating credentials are never written to disk by any Configurer.
type Env struct {
	Home              string
	XDGConfigHome     string
	BuddyProviderMode string
	OpenAIBaseURL     string
	OpenAIModel       string
	OpenAIAPIMode     string
	AnthropicBaseURL  string
	AnthropicModel    string
	CodexConfigPath   string
	HermesHome        string
	HermesProvider    string
	HermesConfigPath  string
}

// EnvFromOS populates an Env from the current process environment.
func EnvFromOS() Env {
	home := strings.TrimSpace(os.Getenv("HOME"))
	if home == "" {
		home = "/home/sandbox"
	}
	return Env{
		Home:              home,
		XDGConfigHome:     strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")),
		BuddyProviderMode: strings.TrimSpace(os.Getenv("BUDDY_PROVIDER_MODE")),
		OpenAIBaseURL:     strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")),
		OpenAIModel:       strings.TrimSpace(os.Getenv("OPENAI_MODEL")),
		OpenAIAPIMode:     strings.TrimSpace(os.Getenv("BUDDY_OPENAI_API_MODE")),
		AnthropicBaseURL:  strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL")),
		AnthropicModel:    strings.TrimSpace(os.Getenv("ANTHROPIC_MODEL")),
		CodexConfigPath:   strings.TrimSpace(os.Getenv("BUDDY_CODEX_CONFIG_PATH")),
		HermesHome:        strings.TrimSpace(os.Getenv("HERMES_HOME")),
		HermesProvider:    strings.TrimSpace(os.Getenv("HERMES_PROVIDER")),
		HermesConfigPath:  strings.TrimSpace(os.Getenv("BUDDY_HERMES_CONFIG_PATH")),
	}
}

// Configurer prepares a harness home directory before the harness process starts.
type Configurer interface {
	Configure(ctx context.Context, env Env) error
}

// ForHarness returns the Configurer for a harness ID, or nil if no bootstrap is needed.
func ForHarness(harnessID string) Configurer {
	switch strings.ToLower(strings.TrimSpace(harnessID)) {
	case "codex":
		return Codex{}
	case "claude", "claude-code":
		return Claude{}
	case "opencode":
		return OpenCode{}
	case "hermes":
		return Hermes{}
	default:
		return nil
	}
}

// ExtraEnv returns additional environment variables required by a harness at runtime.
// These keep rotating secrets in process memory instead of persisting them to disk.
func ExtraEnv(harnessID string) []string {
	switch strings.ToLower(strings.TrimSpace(harnessID)) {
	case "hermes":
		var extra []string
		if os.Getenv("HERMES_DISABLE_LAZY_INSTALLS") == "" {
			extra = append(extra, "HERMES_DISABLE_LAZY_INSTALLS=1")
		}
		if baseURL := strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")); baseURL != "" {
			if os.Getenv("CUSTOM_BASE_URL") == "" {
				extra = append(extra, "CUSTOM_BASE_URL="+baseURL)
			}
			if apiKey := os.Getenv("OPENAI_API_KEY"); apiKey != "" && os.Getenv("CUSTOM_API_KEY") == "" {
				extra = append(extra, "CUSTOM_API_KEY="+apiKey)
			}
		}
		return extra
	default:
		return nil
	}
}

// writeFileAtomic writes data to path via a temp file in the same directory and renames it.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".buddy-cfg-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// mergeDefaults recursively overlays static platform defaults onto target.
// Dicts are merged deeply, lists append missing items, and scalars are enforced.
func mergeDefaults(target, defaults map[string]any) {
	for k, v := range defaults {
		switch dv := v.(type) {
		case map[string]any:
			cur, ok := target[k].(map[string]any)
			if !ok || cur == nil {
				cur = make(map[string]any, len(dv))
				target[k] = cur
			}
			mergeDefaults(cur, dv)
		case []any:
			cur, ok := target[k].([]any)
			if !ok {
				cp := make([]any, len(dv))
				copy(cp, dv)
				target[k] = cp
				continue
			}
			for _, item := range dv {
				if !sliceContains(cur, item) {
					cur = append(cur, item)
				}
			}
			target[k] = cur
		default:
			target[k] = v
		}
	}
}

func sliceContains(items []any, target any) bool {
	for _, it := range items {
		if it == target {
			return true
		}
	}
	return false
}
