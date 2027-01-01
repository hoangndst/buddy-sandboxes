package bootstrap

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
)

// Claude marks onboarding complete in $HOME/.claude.json while preserving existing state.
type Claude struct{}

func (Claude) Configure(_ context.Context, env Env) error {
	path := filepath.Join(env.Home, ".claude.json")
	state := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &state)
		if state == nil {
			state = map[string]any{}
		}
	}
	state["hasCompletedOnboarding"] = true
	out, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(out, '\n'), 0o600)
}
