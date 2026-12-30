package prompts

import (
	_ "embed"
	"strings"
)

const (
	MaxPlatformInstructionsBytes = 16384
	MaxAgentIdentityBytes        = 2048
	MaxAgentSoulBytes            = 8192
)

//go:embed platform_instructions.md
var platformInstructions string

//go:embed default_identity.md
var defaultIdentity string

//go:embed default_soul.md
var defaultSoul string

// PlatformInstructions returns the default embedded platform instructions.
func PlatformInstructions() string {
	return strings.TrimSpace(platformInstructions)
}

// DefaultIdentity returns the default embedded agent identity template.
func DefaultIdentity() string {
	return strings.TrimSpace(defaultIdentity)
}

// DefaultSoul returns the default embedded agent soul instructions.
func DefaultSoul() string {
	return strings.TrimSpace(defaultSoul)
}
