package agents

import (
	"os"
	"slices"
	"strings"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
)

const (
	HarnessCodex       = "codex"
	HarnessClaude      = "claude"
	HarnessClaudeCode  = "claude-code"
	HarnessOpenCode    = "opencode"
	HarnessHermes      = "hermes"
	HarnessAntigravity = "antigravity"
	HarnessAgy         = "agy"
	HarnessShell       = "shell"
	HarnessCustom      = "custom"

	DefaultAgentImageBase        = "buddy-sandboxes-base:local"
	DefaultAgentImageCodex       = "buddy-sandboxes-codex:local"
	DefaultAgentImageClaude      = "buddy-sandboxes-claude-code:local"
	DefaultAgentImageOpenCode    = "buddy-sandboxes-opencode:local"
	DefaultAgentImageHermes      = "buddy-sandboxes-hermes:local"
	DefaultAgentImageAntigravity = "buddy-sandboxes-antigravity:local"
)

// HarnessSpec describes harness image and execution metadata.
type HarnessSpec struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name,omitempty"`
	Image                string   `json:"image"`
	Entrypoint           string   `json:"entrypoint,omitempty"`
	Provider             string   `json:"provider,omitempty"`
	RequiresWorkspace    bool     `json:"requires_workspace,omitempty"`
	ModelAllowlist       []string `json:"model_allowlist,omitempty"`
	AllowedNamespaces    []string `json:"allowed_namespaces,omitempty"`
	SupportedAPIModes    []string `json:"supported_api_modes,omitempty"`
	PreferredAPIMode     string   `json:"preferred_api_mode,omitempty"`
	Builtin              bool     `json:"builtin,omitempty"`
	SpecVersion          string   `json:"spec_version"`
	RequirePinnedDigests bool     `json:"-"`
}

type builtinHarnessEntry struct {
	spec             HarnessSpec
	aliases          []string
	imageEnvVar      string
	flexibleProvider bool
}

var builtinHarnesses = []builtinHarnessEntry{
	{
		spec: HarnessSpec{
			ID:                HarnessCodex,
			Image:             DefaultAgentImageCodex,
			Entrypoint:        DefaultEntrypoint,
			Provider:          credentials.ServiceOpenAI,
			RequiresWorkspace: true,
			Builtin:           true,
			SpecVersion:       SpecVersion,
		},
		imageEnvVar: "BUDDY_AGENT_IMAGE_CODEX",
	},
	{
		spec: HarnessSpec{
			ID:                HarnessClaudeCode,
			Image:             DefaultAgentImageClaude,
			Entrypoint:        DefaultEntrypoint,
			Provider:          credentials.ServiceAnthropic,
			RequiresWorkspace: true,
			Builtin:           true,
			SpecVersion:       SpecVersion,
		},
		aliases:     []string{HarnessClaude},
		imageEnvVar: "BUDDY_AGENT_IMAGE_CLAUDE",
	},
	{
		spec: HarnessSpec{
			ID:                HarnessOpenCode,
			Image:             DefaultAgentImageOpenCode,
			Entrypoint:        DefaultEntrypoint,
			Provider:          "",
			RequiresWorkspace: true,
			Builtin:           true,
			SpecVersion:       SpecVersion,
		},
		imageEnvVar:      "BUDDY_AGENT_IMAGE_OPENCODE",
		flexibleProvider: true,
	},
	{
		spec: HarnessSpec{
			ID:                HarnessHermes,
			Image:             DefaultAgentImageHermes,
			Entrypoint:        DefaultEntrypoint,
			Provider:          "",
			RequiresWorkspace: true,
			Builtin:           true,
			SpecVersion:       SpecVersion,
		},
		imageEnvVar:      "BUDDY_AGENT_IMAGE_HERMES",
		flexibleProvider: true,
	},
	{
		spec: HarnessSpec{
			ID:                HarnessAntigravity,
			Image:             DefaultAgentImageAntigravity,
			Entrypoint:        DefaultEntrypoint,
			Provider:          "",
			RequiresWorkspace: true,
			Builtin:           true,
			SpecVersion:       SpecVersion,
		},
		aliases:          []string{HarnessAgy},
		imageEnvVar:      "BUDDY_AGENT_IMAGE_ANTIGRAVITY",
		flexibleProvider: true,
	},
	{
		spec: HarnessSpec{
			ID:                HarnessShell,
			Image:             DefaultAgentImageBase,
			Entrypoint:        DefaultEntrypoint,
			Provider:          "",
			RequiresWorkspace: false,
			Builtin:           true,
			SpecVersion:       SpecVersion,
		},
		aliases:     []string{HarnessCustom},
		imageEnvVar: "BUDDY_AGENT_IMAGE_BASE",
	},
}

var builtinHarnessLookup map[string]builtinHarnessEntry

func init() {
	builtinHarnessLookup = make(map[string]builtinHarnessEntry, len(builtinHarnesses)+2)
	for _, entry := range builtinHarnesses {
		if entry.spec.ID == "" || entry.spec.Image == "" {
			panic("invalid builtin harness descriptor: " + entry.spec.ID)
		}
		if entry.spec.Provider != "" && !credentials.IsProviderService(entry.spec.Provider) {
			panic("builtin harness references unknown provider: " + entry.spec.Provider)
		}
		builtinHarnessLookup[entry.spec.ID] = entry
		for _, alias := range entry.aliases {
			builtinHarnessLookup[alias] = entry
		}
	}
}

func lookupBuiltinEntry(harnessType string) (builtinHarnessEntry, bool) {
	entry, ok := builtinHarnessLookup[strings.ToLower(strings.TrimSpace(harnessType))]
	return entry, ok
}

// CanonicalHarnessID normalizes a harness type or alias to its canonical harness ID.
func CanonicalHarnessID(harnessType string) string {
	norm := strings.ToLower(strings.TrimSpace(harnessType))
	if entry, ok := builtinHarnessLookup[norm]; ok {
		return entry.spec.ID
	}
	return norm
}

// IsSupportedAgentHarness reports whether harnessType is one of the curated interactive agent harnesses.
func IsSupportedAgentHarness(harnessType string) bool {
	switch CanonicalHarnessID(harnessType) {
	case HarnessCodex, HarnessClaudeCode, HarnessOpenCode, HarnessHermes, HarnessAntigravity:
		return true
	default:
		return false
	}
}

var builtinHarnessDisplayNames = map[string]string{
	HarnessCodex:       "Codex",
	HarnessClaudeCode:  "Claude Code",
	HarnessOpenCode:    "OpenCode",
	HarnessHermes:      "Hermes",
	HarnessAntigravity: "Antigravity",
	HarnessShell:       "Shell",
}

// HarnessDisplayName returns storedName when non-empty, otherwise a canonical display name for known built-ins, falling back to id.
func HarnessDisplayName(id, storedName string) string {
	if trimmed := strings.TrimSpace(storedName); trimmed != "" {
		return trimmed
	}
	canonical := CanonicalHarnessID(id)
	if display, ok := builtinHarnessDisplayNames[canonical]; ok {
		return display
	}
	return strings.TrimSpace(id)
}

// BuiltinHarness returns a copy of the built-in HarnessSpec for the given ID or alias.
func BuiltinHarness(harnessType string) (*HarnessSpec, bool) {
	entry, ok := lookupBuiltinEntry(harnessType)
	if !ok {
		return nil, false
	}
	spec := cloneHarnessSpec(entry.spec)
	return &spec, true
}

// BuiltinHarnesses returns all built-in harnesses in canonical order.
func BuiltinHarnesses() []HarnessSpec {
	out := make([]HarnessSpec, 0, len(builtinHarnesses))
	for _, entry := range builtinHarnesses {
		out = append(out, cloneHarnessSpec(entry.spec))
	}
	return out
}

// ResolveHarness applies environment image overrides for built-in harnesses only.
func ResolveHarness(spec *HarnessSpec) *HarnessSpec {
	if spec == nil {
		return nil
	}
	resolved := cloneHarnessSpec(*spec)
	if !resolved.Builtin {
		return &resolved
	}
	entry, ok := lookupBuiltinEntry(resolved.ID)
	if !ok || entry.imageEnvVar == "" {
		return &resolved
	}
	if envImg := strings.TrimSpace(os.Getenv(entry.imageEnvVar)); envImg != "" {
		resolved.Image = envImg
	}
	return &resolved
}

// HarnessFromEnv resolves a built-in HarnessSpec only when its environment image override is set.
func HarnessFromEnv(harnessType string) *HarnessSpec {
	entry, ok := lookupBuiltinEntry(harnessType)
	if !ok || entry.imageEnvVar == "" {
		return nil
	}
	envImg := strings.TrimSpace(os.Getenv(entry.imageEnvVar))
	if envImg == "" {
		return nil
	}
	spec := cloneHarnessSpec(entry.spec)
	spec.Image = envImg
	return &spec
}

func cloneHarnessSpec(spec HarnessSpec) HarnessSpec {
	spec.ModelAllowlist = slices.Clone(spec.ModelAllowlist)
	spec.AllowedNamespaces = slices.Clone(spec.AllowedNamespaces)
	spec.SupportedAPIModes = slices.Clone(spec.SupportedAPIModes)
	return spec
}
