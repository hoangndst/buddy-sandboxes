package credentials

import "testing"

func TestValidateAPIMode(t *testing.T) {
	for _, valid := range []string{"", "auto", "AUTO", "responses", "chat_completions", " responses "} {
		if err := ValidateAPIMode(valid); err != nil {
			t.Fatalf("ValidateAPIMode(%q) returned unexpected error: %v", valid, err)
		}
	}
	for _, invalid := range []string{"legacy", "chat", "completions", "v1/responses"} {
		if err := ValidateAPIMode(invalid); err == nil {
			t.Fatalf("ValidateAPIMode(%q) expected error, got nil", invalid)
		}
	}
}
