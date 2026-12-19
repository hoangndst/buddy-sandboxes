package gateway

import (
	"testing"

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
		{name: "auto custom baseURL omitted", service: credentials.ServiceOpenAI, mode: "auto", baseURL: "https://proxy.example.com/v1", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveOpenAIAPIMode(tc.service, tc.mode, tc.baseURL); got != tc.want {
				t.Fatalf("resolveOpenAIAPIMode(%q, %q, %q) = %q, want %q", tc.service, tc.mode, tc.baseURL, got, tc.want)
			}
		})
	}
}
