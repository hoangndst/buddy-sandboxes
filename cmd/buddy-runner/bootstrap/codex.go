package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

const defaultCodexConfigPath = "/etc/buddy/codex/config.toml"

// Codex prepares $HOME/.codex/config.toml when running in broker mode.
type Codex struct{}

func (Codex) Configure(_ context.Context, env Env) error {
	codexDir := filepath.Join(env.Home, ".codex")
	if err := os.MkdirAll(codexDir, 0o755); err != nil {
		return err
	}
	if env.BuddyProviderMode != "broker" {
		return nil
	}
	srcPath := env.CodexConfigPath
	if srcPath == "" {
		srcPath = defaultCodexConfigPath
	}
	raw, err := os.ReadFile(srcPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	lines := strings.Split(string(raw), "\n")
	for i, line := range lines {
		if env.OpenAIModel != "" && strings.HasPrefix(line, "model = ") {
			lines[i] = `model = "` + escapeTOMLBasicString(env.OpenAIModel) + `"`
		} else if env.OpenAIBaseURL != "" && strings.HasPrefix(line, "base_url = ") {
			lines[i] = `base_url = "` + escapeTOMLBasicString(env.OpenAIBaseURL) + `"`
		}
	}
	dst := filepath.Join(codexDir, "config.toml")
	return writeFileAtomic(dst, []byte(strings.Join(lines, "\n")), 0o644)
}

func escapeTOMLBasicString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return r.Replace(s)
}
