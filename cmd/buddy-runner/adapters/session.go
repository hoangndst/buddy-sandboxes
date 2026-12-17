package adapters

import (
	"os"
	"path/filepath"
)

// SessionExists checks native session storage before selecting a resume command.
func SessionExists(harness, id string) bool {
	if !validID.MatchString(id) {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	dir := func(key, def string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return filepath.Join(home, def)
	}
	var pattern string
	switch harness {
	case "codex":
		pattern = filepath.Join(dir("CODEX_HOME", ".codex"), "sessions", "*", "*", "*", "rollout-*-"+id+".jsonl")
	case "claude-code", "claude":
		pattern = filepath.Join(dir("CLAUDE_CONFIG_DIR", ".claude"), "projects", "*", id+".jsonl")
	case "opencode":
		pattern = filepath.Join(dir("XDG_DATA_HOME", ".local/share"), "opencode", "opencode.db")
	case "hermes":
		pattern = filepath.Join(dir("HERMES_HOME", ".hermes"), "state.db")
	default:
		return false
	}
	files, _ := filepath.Glob(pattern)
	for _, file := range files {
		if info, e := os.Lstat(file); e == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return true
		}
	}
	return false
}
