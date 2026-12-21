package credentials

import "testing"

func TestResolveAPIModeCompatibility(t *testing.T) {
	tests := []struct {
		name           string
		harnessModes   []string
		harnessPref    string
		credAPIMode    string
		credDiscovered []string
		credBaseURL    string
		wantCompatible bool
		wantStatus     string
		wantMode       string
	}{
		{
			name:           "responses-only harness with chat-only credential is incompatible",
			harnessModes:   []string{APIModeResponses},
			harnessPref:    APIModeResponses,
			credDiscovered: []string{APIModeChatCompletions},
			credBaseURL:    "https://custom.example.com/v1",
			wantCompatible: false,
			wantStatus:     "incompatible",
		},
		{
			name:           "dual-mode harness with dual-mode credential picks responses",
			harnessModes:   []string{APIModeResponses, APIModeChatCompletions},
			harnessPref:    APIModeResponses,
			credDiscovered: []string{APIModeResponses, APIModeChatCompletions},
			credBaseURL:    "https://custom.example.com/v1",
			wantCompatible: true,
			wantStatus:     "compatible",
			wantMode:       APIModeResponses,
		},
		{
			name:           "dual-mode harness falls back to chat_completions when only chat supported",
			harnessModes:   []string{APIModeResponses, APIModeChatCompletions},
			harnessPref:    APIModeResponses,
			credDiscovered: []string{APIModeChatCompletions},
			credBaseURL:    "https://custom.example.com/v1",
			wantCompatible: true,
			wantStatus:     "compatible",
			wantMode:       APIModeChatCompletions,
		},
		{
			name:           "chat-only harness with dual-mode credential picks chat_completions",
			harnessModes:   []string{APIModeChatCompletions},
			harnessPref:    APIModeChatCompletions,
			credDiscovered: []string{APIModeResponses, APIModeChatCompletions},
			credBaseURL:    "https://custom.example.com/v1",
			wantCompatible: true,
			wantStatus:     "compatible",
			wantMode:       APIModeChatCompletions,
		},
		{
			name:           "chat-only harness with responses-only credential is incompatible",
			harnessModes:   []string{APIModeChatCompletions},
			harnessPref:    APIModeChatCompletions,
			credAPIMode:    APIModeResponses,
			credBaseURL:    "https://custom.example.com/v1",
			wantCompatible: false,
			wantStatus:     "incompatible",
		},
		{
			name:           "unprobed custom credential returns unknown and uses harness preference",
			harnessModes:   []string{APIModeResponses, APIModeChatCompletions},
			harnessPref:    APIModeResponses,
			credAPIMode:    APIModeAuto,
			credBaseURL:    "https://custom.example.com/v1",
			wantCompatible: true,
			wantStatus:     "unknown",
			wantMode:       APIModeResponses,
		},
		{
			name:           "legacy harness without declared modes stays compatible",
			harnessModes:   nil,
			credAPIMode:    APIModeResponses,
			credBaseURL:    "https://custom.example.com/v1",
			wantCompatible: true,
			wantStatus:     "compatible",
			wantMode:       APIModeResponses,
		},
		{
			name:           "default api.openai.com host supports both modes when unprobed",
			harnessModes:   []string{APIModeResponses},
			harnessPref:    APIModeResponses,
			credBaseURL:    "https://api.openai.com/v1",
			wantCompatible: true,
			wantStatus:     "compatible",
			wantMode:       APIModeResponses,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveAPIModeCompatibility(tc.harnessModes, tc.harnessPref, tc.credAPIMode, tc.credDiscovered, tc.credBaseURL)
			if got.Compatible != tc.wantCompatible {
				t.Fatalf("Compatible = %v, want %v (reason=%q)", got.Compatible, tc.wantCompatible, got.Reason)
			}
			if got.Status != tc.wantStatus {
				t.Fatalf("Status = %q, want %q", got.Status, tc.wantStatus)
			}
			if got.ResolvedMode != tc.wantMode {
				t.Fatalf("ResolvedMode = %q, want %q", got.ResolvedMode, tc.wantMode)
			}
		})
	}
}
