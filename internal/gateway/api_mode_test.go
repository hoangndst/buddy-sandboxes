package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
)

func TestResolveOpenAIAPIMode(t *testing.T) {
	cases := []struct {
		name    string
		service string
		mode    string
		baseURL string
		want    string
	}{
		{name: "non-openai omitted", service: credentials.ServiceAnthropic, mode: "responses", want: ""},
		{name: "explicit responses", service: credentials.ServiceOpenAI, mode: "responses", baseURL: "https://proxy.example.com/v1", want: "responses"},
		{name: "explicit chat_completions", service: credentials.ServiceOpenAI, mode: "chat_completions", baseURL: "https://api.openai.com/v1", want: "chat_completions"},
		{name: "auto empty baseURL defaults responses", service: credentials.ServiceOpenAI, mode: "", baseURL: "", want: "responses"},
		{name: "auto api.openai.com defaults responses", service: credentials.ServiceOpenAI, mode: "auto", baseURL: "https://api.openai.com/v1", want: "responses"},
		{name: "auto uppercase api.openai.com defaults responses", service: credentials.ServiceOpenAI, mode: "auto", baseURL: "https://API.OPENAI.COM/v1", want: "responses"},
		{name: "auto custom baseURL omitted", service: credentials.ServiceOpenAI, mode: "auto", baseURL: "https://proxy.example.com/v1", want: ""},
		{name: "spoofed path ignored", service: credentials.ServiceOpenAI, mode: "auto", baseURL: "https://evil.example.com/api.openai.com/v1", want: ""},
		{name: "spoofed subdomain ignored", service: credentials.ServiceOpenAI, mode: "auto", baseURL: "https://api.openai.com.evil.example.com/v1", want: ""},
		{name: "spoofed query ignored", service: credentials.ServiceOpenAI, mode: "auto", baseURL: "https://evil.example.com/v1?ref=api.openai.com", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveOpenAIAPIMode(tc.service, tc.mode, tc.baseURL, nil); got != tc.want {
				t.Fatalf("resolveOpenAIAPIMode(%q, %q, %q) = %q, want %q", tc.service, tc.mode, tc.baseURL, got, tc.want)
			}
		})
	}
}

func TestReasoningEffortToolsRewrite(t *testing.T) {
	azureErr := []byte(`{"error":{"message":"Function tools with reasoning_effort are not supported for gpt-6-luna in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'."}}`)
	reqWithTools := []byte(`{"model":"gpt-6-luna","reasoning_effort":"high","tools":[{"type":"function"}]}`)
	if !detectReasoningEffortToolsMismatch(azureErr, reqWithTools) {
		t.Fatal("expected mismatch detection for azure tools + reasoning_effort error")
	}
	rewritten, ok := rewriteReasoningEffortNone(reqWithTools)
	if !ok || !strings.Contains(string(rewritten), `"reasoning_effort":"none"`) {
		t.Fatalf("unexpected rewritten body: ok=%v body=%s", ok, string(rewritten))
	}
	if detectReasoningEffortToolsMismatch(azureErr, rewritten) {
		t.Fatal("must not re-trigger when reasoning_effort is already none")
	}
	reqOmittedEffort := []byte(`{"model":"gpt-6-luna","tools":[{"type":"function"}]}`)
	if !detectReasoningEffortToolsMismatch(azureErr, reqOmittedEffort) {
		t.Fatal("expected mismatch detection when reasoning_effort is omitted and provider defaults it on")
	}
	rewrittenOmitted, ok := rewriteReasoningEffortNone(reqOmittedEffort)
	if !ok || !strings.Contains(string(rewrittenOmitted), `"reasoning_effort":"none"`) {
		t.Fatalf("unexpected rewritten body for omitted effort: ok=%v body=%s", ok, string(rewrittenOmitted))
	}
	reqNoTools := []byte(`{"model":"gpt-6-luna","reasoning_effort":"high"}`)
	if detectReasoningEffortToolsMismatch(azureErr, reqNoTools) {
		t.Fatal("must not trigger when request has no tools")
	}
}

func TestOpenAIProxyRewritesReasoningEffortOn400(t *testing.T) {
	azureErr := `{"error":{"message":"Function tools with reasoning_effort are not supported for gpt-6-luna in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'.","type":"invalid_request_error","param":"reasoning_effort","code":null}}`
	hermesReq := `{"model":"gpt-6-luna","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"ping"}}]}`
	if !detectReasoningEffortToolsMismatch([]byte(azureErr), []byte(hermesReq)) {
		t.Fatal("expected detectReasoningEffortToolsMismatch to match Hermes request")
	}
	retry, ok := rewriteReasoningEffortNone([]byte(hermesReq))
	if !ok {
		t.Fatal("expected rewriteReasoningEffortNone to succeed")
	}
	if !strings.Contains(string(retry), `"reasoning_effort":"none"`) {
		t.Fatalf("missing reasoning_effort=none in %s", string(retry))
	}
}

type apiModeTestCreds struct {
	meta credentials.Metadata
}

func (a apiModeTestCreds) HasForSandbox(context.Context, string, string, string, string) (bool, error) {
	return true, nil
}
func (a apiModeTestCreds) GetByIDInNamespace(context.Context, string, string, string, string) (credentials.Metadata, error) {
	return a.meta, nil
}
func (a apiModeTestCreds) GetRecordForSandbox(context.Context, string, string, string, string) (credentials.Record, error) {
	return credentials.Record{}, nil
}

type apiModeTestCaps struct{}

func (apiModeTestCaps) IssuePending(context.Context, string, string, string, string, string, string, time.Time, []string) (string, []byte, error) {
	return "api-mode-test-token", []byte{1}, nil
}
func (apiModeTestCaps) IssuePendingWithCredentialID(context.Context, string, string, string, string, string, string, string, time.Time, []string, string, string) (string, []byte, error) {
	return "api-mode-test-token", []byte{1}, nil
}
func (apiModeTestCaps) Activate(context.Context, []byte, string) error              { return nil }
func (apiModeTestCaps) Revoke(context.Context, []byte) error                        { return nil }
func (apiModeTestCaps) RevokeSandbox(context.Context, string, string, string) error { return nil }

func TestBuildTurnProviderEnvClearsStaleOpenAIAPIMode(t *testing.T) {
	creds := apiModeTestCreds{
		meta: credentials.Metadata{
			ID:      "cred-1",
			Service: credentials.ServiceOpenAI,
			BaseURL: "https://custom.example.com/v1",
			APIMode: credentials.APIModeAuto,
		},
	}
	env, _, err := BuildTurnProviderEnv(context.Background(), creds, apiModeTestCaps{}, ProviderBindingParams{
		UserID:       "user-1",
		Namespace:    "default",
		SandboxName:  "sbx-1",
		Provider:     credentials.ServiceOpenAI,
		CredentialID: "cred-1",
	})
	if err != nil {
		t.Fatalf("BuildTurnProviderEnv returned error: %v", err)
	}
	val, present := env[openAIAPIModeEnv]
	if !present || val != "" {
		t.Fatalf("expected %s explicitly cleared on custom auto endpoint, got present=%v val=%q", openAIAPIModeEnv, present, val)
	}
}

func TestBuildTurnProviderEnvRejectsIncompatibleHarnessAPIMode(t *testing.T) {
	creds := apiModeTestCreds{
		meta: credentials.Metadata{
			ID:      "cred-chat-only",
			Service: credentials.ServiceOpenAI,
			BaseURL: "https://chat-only.example.com/v1",
			APIMode: credentials.APIModeAuto,
			DiscoveredCapabilities: &credentials.DiscoveredCapabilities{
				ChatCompletions:    "supported",
				ResponsesAPI:       "unsupported",
				SupportedAPIModes:  []string{credentials.APIModeChatCompletions},
				RecommendedAPIMode: credentials.APIModeChatCompletions,
			},
		},
	}
	_, _, err := BuildTurnProviderEnv(context.Background(), creds, apiModeTestCaps{}, ProviderBindingParams{
		UserID:                   "user-1",
		Namespace:                "default",
		SandboxName:              "sbx-1",
		Provider:                 credentials.ServiceOpenAI,
		CredentialID:             "cred-chat-only",
		HarnessSupportedAPIModes: []string{credentials.APIModeResponses},
		HarnessPreferredAPIMode:  credentials.APIModeResponses,
	})
	if err == nil {
		t.Fatal("expected 409 conflict for incompatible harness/credential API modes")
	}
	var pErr *ProviderBindingError
	if !errors.As(err, &pErr) || pErr.StatusCode != http.StatusConflict {
		t.Fatalf("expected ProviderBindingError(409), got %T: %v", err, err)
	}

	env, _, err := BuildTurnProviderEnv(context.Background(), creds, apiModeTestCaps{}, ProviderBindingParams{
		UserID:                   "user-1",
		Namespace:                "default",
		SandboxName:              "sbx-1",
		Provider:                 credentials.ServiceOpenAI,
		CredentialID:             "cred-chat-only",
		HarnessSupportedAPIModes: []string{credentials.APIModeResponses, credentials.APIModeChatCompletions},
		HarnessPreferredAPIMode:  credentials.APIModeResponses,
	})
	if err != nil {
		t.Fatalf("expected compatible pair to succeed, got %v", err)
	}
	if got := env[openAIAPIModeEnv]; got != credentials.APIModeChatCompletions {
		t.Fatalf("expected resolved mode %q, got %q", credentials.APIModeChatCompletions, got)
	}
}

func TestCredentialMetadataToAPIIncludesDiscoveredCapabilities(t *testing.T) {
	probedAt := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	got := credentialMetadataToAPI(credentials.Metadata{
		ID:      "cred-1",
		Service: credentials.ServiceOpenAI,
		DiscoveredCapabilities: &credentials.DiscoveredCapabilities{
			ChatCompletions:    "supported",
			ResponsesAPI:       "unsupported",
			SupportedAPIModes:  []string{credentials.APIModeChatCompletions},
			RecommendedAPIMode: credentials.APIModeChatCompletions,
			ProbedAt:           probedAt,
		},
	})
	if got.DiscoveredCapabilities == nil {
		t.Fatal("expected discoveredCapabilities to be populated")
	}
	if got.DiscoveredCapabilities.ResponsesAPI != "unsupported" {
		t.Fatalf("responsesApi = %q, want unsupported", got.DiscoveredCapabilities.ResponsesAPI)
	}
	if got.DiscoveredCapabilities.RecommendedAPIMode != credentials.APIModeChatCompletions {
		t.Fatalf("recommendedApiMode = %q, want %q", got.DiscoveredCapabilities.RecommendedAPIMode, credentials.APIModeChatCompletions)
	}
	if !got.DiscoveredCapabilities.ProbedAt.Equal(probedAt) {
		t.Fatalf("probedAt = %v, want %v", got.DiscoveredCapabilities.ProbedAt, probedAt)
	}
}
