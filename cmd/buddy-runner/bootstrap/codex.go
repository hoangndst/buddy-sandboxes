package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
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
		trimmed := strings.TrimSpace(line)
		if env.OpenAIModel != "" && strings.HasPrefix(trimmed, "model = ") {
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			lines[i] = indent + "model = " + strconv.Quote(env.OpenAIModel)
		} else if env.OpenAIBaseURL != "" && strings.HasPrefix(trimmed, "base_url = ") {
			indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			lines[i] = indent + "base_url = " + strconv.Quote(env.OpenAIBaseURL)
		}
	}
	dst := filepath.Join(codexDir, "config.toml")
	return writeFileAtomic(dst, []byte(strings.Join(lines, "\n")), 0o644)
}
