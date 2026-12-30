package prompts

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEmbeddedPrompts(t *testing.T) {
	cases := []struct {
		name     string
		value    string
		maxBytes int
	}{
		{
			name:     "PlatformInstructions",
			value:    PlatformInstructions(),
			maxBytes: MaxPlatformInstructionsBytes,
		},
		{
			name:     "DefaultIdentity",
			value:    DefaultIdentity(),
			maxBytes: MaxAgentIdentityBytes,
		},
		{
			name:     "DefaultSoul",
			value:    DefaultSoul(),
			maxBytes: MaxAgentSoulBytes,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.value == "" {
				t.Fatal("expected non-empty prompt")
			}
			if !utf8.ValidString(tc.value) {
				t.Fatal("expected valid UTF-8")
			}
			if len(tc.value) > tc.maxBytes {
				t.Fatalf("prompt size %d exceeds max %d bytes", len(tc.value), tc.maxBytes)
			}
			if strings.Contains(tc.value, "\u2014") {
				t.Fatal("prompt must not contain em dashes")
			}
			lower := strings.ToLower(tc.value)
			if strings.Contains(lower, "<buddy_platform_instructions") || strings.Contains(lower, "</buddy_platform_instructions") {
				t.Fatal("prompt must not contain buddy_platform_instructions XML tags")
			}
		})
	}
}
