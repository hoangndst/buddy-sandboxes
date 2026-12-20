package gateway

import (
	"context"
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
			if got := resolveOpenAIAPIMode(tc.service, tc.mode, tc.baseURL); got != tc.want {
				t.Fatalf("resolveOpenAIAPIMode(%q, %q, %q) = %q, want %q", tc.service, tc.mode, tc.baseURL, got, tc.want)
			}
		})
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
