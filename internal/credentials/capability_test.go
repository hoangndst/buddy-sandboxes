package credentials

import "testing"

func TestContainsRoute(t *testing.T) {
	openAIRoutes := []string{"* /api/v1/provider/openai/v1/*"}
	anthropicRoutes := []string{"POST /api/v1/provider/anthropic/v1/messages"}

	for _, tc := range []struct {
		name   string
		routes []string
		method string
		path   string
		want   bool
	}{
		{"openai post responses", openAIRoutes, "POST", "/api/v1/provider/openai/v1/responses", true},
		{"openai post chat completions", openAIRoutes, "POST", "/api/v1/provider/openai/v1/chat/completions", true},
		{"openai get models", openAIRoutes, "GET", "/api/v1/provider/openai/v1/models", true},
		{"openai delete response", openAIRoutes, "DELETE", "/api/v1/provider/openai/v1/responses/resp_123", true},
		{"openai empty subpath rejected", openAIRoutes, "GET", "/api/v1/provider/openai/v1/", false},
		{"openai prefix without slash rejected", openAIRoutes, "GET", "/api/v1/provider/openai/v1", false},
		{"openai traversal rejected", openAIRoutes, "GET", "/api/v1/provider/openai/v1/../anthropic/v1/messages", false},
		{"openai cannot access anthropic", openAIRoutes, "POST", "/api/v1/provider/anthropic/v1/messages", false},
		{"anthropic exact post allowed", anthropicRoutes, "POST", "/api/v1/provider/anthropic/v1/messages", true},
		{"anthropic get rejected", anthropicRoutes, "GET", "/api/v1/provider/anthropic/v1/messages", false},
		{"anthropic subpath rejected", anthropicRoutes, "POST", "/api/v1/provider/anthropic/v1/messages/extra", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := containsRoute(tc.routes, tc.method, tc.path); got != tc.want {
				t.Fatalf("containsRoute(%v, %q, %q) = %v, want %v", tc.routes, tc.method, tc.path, got, tc.want)
			}
		})
	}
}
