package sbx

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// Preset represents an agent or runtime execution preset.
type Preset struct {
	Name                    string
	Image                   string
	Command                 []string
	RequiredEnv             []string
	Provider                string
	SupportsModel           bool
	TaskPromptArgs          []string
	TaskPassthroughPrefixes []string
	Pinned                  bool
	InitWorkspaceGit        bool
}

var presetCatalog = map[string]Preset{
	"claude": {
		Name:                    "claude",
		Image:                   "ghcr.io/hoangndst/buddy-sandboxes-claude-code:2.1.330",
		Command:                 []string{"claude", "--dangerously-skip-permissions"},
		Provider:                credentials.ServiceAnthropic,
		SupportsModel:           true,
		TaskPromptArgs:          []string{"-p"},
		TaskPassthroughPrefixes: []string{"-p", "--print"},
		Pinned:                  true,
		InitWorkspaceGit:        true,
	},
	"codex": {
		Name:                    "codex",
		Image:                   "ghcr.io/hoangndst/buddy-sandboxes-codex:0.171.0",
		Command:                 []string{"codex", "--no-daemon", "--dangerously-bypass-approvals-and-sandbox"},
		Provider:                credentials.ServiceOpenAI,
		SupportsModel:           true,
		TaskPromptArgs:          []string{"exec", "--skip-git-repo-check"},
		TaskPassthroughPrefixes: []string{"exec"},
		Pinned:                  true,
		InitWorkspaceGit:        true,
	},
	"aider": {
		Name:             "aider",
		Image:            "paulgauthier/aider:latest",
		Command:          []string{"aider"},
		SupportsModel:    true,
		InitWorkspaceGit: true,
	},
	"shell": {
		Name:             "shell",
		Image:            "ubuntu:24.04",
		Command:          []string{"/bin/bash"},
		RequiredEnv:      nil,
		Pinned:           true,
		InitWorkspaceGit: false,
	},
}

// BuildAgentCommand constructs the executable command slice for an agent preset or custom image.
// It injects model overrides and task prompt subcommands according to preset metadata.
func BuildAgentCommand(preset Preset, taskArgs []string, model string, entrypoint string) []string {
	if entrypoint != "" {
		cmd := []string{entrypoint}
		return append(cmd, taskArgs...)
	}

	var cmd []string
	if len(preset.Command) > 0 {
		cmd = append([]string(nil), preset.Command...)
	}
	if model != "" && preset.SupportsModel {
		cmd = append(cmd, "--model", model)
	}
	if len(taskArgs) > 0 {
		if len(preset.TaskPromptArgs) > 0 && !slices.Contains(preset.TaskPassthroughPrefixes, taskArgs[0]) {
			cmd = append(cmd, preset.TaskPromptArgs...)
			cmd = append(cmd, strings.Join(taskArgs, " "))
		} else {
			cmd = append(cmd, taskArgs...)
		}
	}
	return cmd
}

// ResolvePresetOrImage resolves an alias to a catalog Preset or generates a generic image preset.
func ResolvePresetOrImage(target string) Preset {
	if p, ok := presetCatalog[strings.ToLower(target)]; ok {
		return p
	}
	return Preset{
		Name:        target,
		Image:       target,
		Command:     nil,
		RequiredEnv: nil,
	}
}

// FilterWhitelistedEnv applies the strict environment whitelist. Provider keys are never forwarded.
func FilterWhitelistedEnv(preset Preset, userEnvs []string) ([]apiv1.EnvVar, []string) {
	var envs []apiv1.EnvVar
	var warnings []string
	userExplicitMap := make(map[string]string)
	userExplicitKeys := make(map[string]bool)

	// 1. Parse user-specified -e flags (KEY=VAL or KEY)
	for _, entry := range userEnvs {
		if strings.Contains(entry, "=") {
			parts := strings.SplitN(entry, "=", 2)
			userExplicitMap[parts[0]] = parts[1]
			userExplicitKeys[parts[0]] = true
		} else {
			if val, exists := os.LookupEnv(entry); exists {
				userExplicitMap[entry] = val
			}
			userExplicitKeys[entry] = true
		}
		if partsName := strings.SplitN(entry, "=", 2)[0]; credentials.IsManagedProviderEnv(partsName) {
			warnings = append(warnings, fmt.Sprintf("%s is managed by Buddy and cannot be passed with --env", partsName))
			delete(userExplicitMap, partsName)
			userExplicitKeys[partsName] = true
		}
	}

	// 2. Forward whitelisted preset credentials from host environment if not explicitly overridden
	for _, key := range preset.RequiredEnv {
		if credentials.IsManagedProviderEnv(key) {
			continue
		}
		if userExplicitKeys[key] {
			continue
		}
		val, exists := os.LookupEnv(key)
		if exists && val != "" {
			envs = append(envs, apiv1.EnvVar{Name: key, Value: val})
		} else {
			msg := fmt.Sprintf("Preset %q expects environment variable %s, but it is not set on host.",
				preset.Name, key)
			warnings = append(warnings, msg)
		}
	}

	// 3. Append user explicit environment variables (preserving user order)
	seen := make(map[string]bool)
	for _, entry := range userEnvs {
		k := entry
		if strings.Contains(entry, "=") {
			k = strings.SplitN(entry, "=", 2)[0]
		}
		if !seen[k] {
			seen[k] = true
			if val, ok := userExplicitMap[k]; ok {
				envs = append(envs, apiv1.EnvVar{Name: k, Value: val})
			}
		}
	}

	return envs, warnings
}
