package sbx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func TestSecretSetAndListFlags(t *testing.T) {
	var capturedSetReq apiv1.SetCredentialRequest
	var capturedService string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/credentials/") {
			capturedService = strings.TrimPrefix(r.URL.Path, "/api/v1/credentials/")
			_ = json.NewDecoder(r.Body).Decode(&capturedSetReq)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/credentials" {
			res := map[string]any{
				"items": []apiv1.CredentialMetadata{
					{
						Service:      "openai",
						Scope:        "user",
						BaseURL:      "https://test.openai.azure.com/openai/v1",
						DefaultModel: "gpt-6-luna",
						UpdatedAt:    time.Date(2026, 11, 22, 16, 0, 0, 0, time.UTC),
					},
				},
			}
			_ = json.NewEncoder(w).Encode(res)
			return
		}
		http.NotFound(w, r)
	}))
	defer ts.Close()

	prevEndpoint := flagEndpoint
	prevToken := flagToken
	flagEndpoint = ts.URL
	flagToken = "test-user-token"
	defer func() {
		flagEndpoint = prevEndpoint
		flagToken = prevToken
	}()

	t.Setenv("OPENAI_API_KEY", "sk-env-token-12345")

	// Test create secret with --url, --model, --rpm, --max-concurrent, --tpm
	setCmd := newCreateSecretCmd()
	setCmd.SetArgs([]string{
		"openai",
		"--name", "azure",
		"--url", "https://test.openai.azure.com/openai/v1",
		"--model", "gpt-6-luna",
		"--rpm", "1000",
		"--max-concurrent", "16",
		"--tpm", "5000000",
	})
	setOut := &bytes.Buffer{}
	setCmd.SetOut(setOut)
	setCmd.SetErr(setOut)

	if err := setCmd.Execute(); err != nil {
		t.Fatalf("create secret failed: %v", err)
	}

	if capturedService != "openai" {
		t.Fatalf("service = %q, want openai", capturedService)
	}
	if capturedSetReq.Value != "sk-env-token-12345" {
		t.Fatalf("key value = %q, want sk-env-token-12345", capturedSetReq.Value)
	}
	if capturedSetReq.BaseURL != "https://test.openai.azure.com/openai/v1" {
		t.Fatalf("base URL = %q", capturedSetReq.BaseURL)
	}
	if capturedSetReq.DefaultModel != "gpt-6-luna" {
		t.Fatalf("default model = %q", capturedSetReq.DefaultModel)
	}
	if capturedSetReq.RequestsPerMinute != 1000 {
		t.Fatalf("requests per minute = %d, want 1000", capturedSetReq.RequestsPerMinute)
	}
	if capturedSetReq.MaxConcurrent != 16 {
		t.Fatalf("max concurrent = %d, want 16", capturedSetReq.MaxConcurrent)
	}
	if capturedSetReq.TokensPerMinute != 5000000 {
		t.Fatalf("tokens per minute = %d, want 5000000", capturedSetReq.TokensPerMinute)
	}

	// Test get secrets
	lsCmd := newGetCmd()
	lsCmd.SetArgs([]string{"secrets"})
	lsOut := &bytes.Buffer{}
	lsCmd.SetOut(lsOut)
	lsCmd.SetErr(lsOut)

	if err := lsCmd.Execute(); err != nil {
		t.Fatalf("get secrets failed: %v", err)
	}

	outStr := lsOut.String()
	if !strings.Contains(outStr, "BASE_URL") || !strings.Contains(outStr, "MODEL") {
		t.Fatalf("get secrets missing headers: %s", outStr)
	}
	if !strings.Contains(outStr, "https://test.openai.azure.com/openai/v1") || !strings.Contains(outStr, "gpt-6-luna") {
		t.Fatalf("get secrets output missing record details: %s", outStr)
	}

	// Test get secrets -o wide
	lsWideCmd := newGetCmd()
	lsWideCmd.SetArgs([]string{"secrets", "-o", "wide"})
	lsWideOut := &bytes.Buffer{}
	lsWideCmd.SetOut(lsWideOut)
	lsWideCmd.SetErr(lsWideOut)
	if err := lsWideCmd.Execute(); err != nil {
		t.Fatalf("get secrets -o wide failed: %v", err)
	}
	wideStr := lsWideOut.String()
	if !strings.Contains(wideStr, "RPM") ||
		!strings.Contains(wideStr, "CONCURRENCY") ||
		!strings.Contains(wideStr, "TPM") {
		t.Fatalf("get secrets -o wide missing rate limit headers: %s", wideStr)
	}
}

func TestRunCommandSupportsModelFlag(t *testing.T) {
	cmd := newRunCmd()
	flag := cmd.Flags().Lookup("model")
	if flag == nil {
		t.Fatal("expected --model flag on run command")
	}
	if flag.Shorthand != "m" {
		t.Fatalf("expected -m shorthand on --model flag, got %q", flag.Shorthand)
	}
	if cmd.Flags().Lookup("credential-id") == nil {
		t.Fatal("expected --credential-id flag on run command")
	}
}

func TestNamedSecretSetGetDeleteFlags(t *testing.T) {
	const (
		credListPath   = "/api/v1/credentials"
		credOpenAIPath = "/api/v1/credentials/openai"
	)
	var capturedSetReq apiv1.SetCredentialRequest
	var capturedDeleteQuery string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == credOpenAIPath:
			_ = json.NewDecoder(r.Body).Decode(&capturedSetReq)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == credListPath:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []apiv1.CredentialMetadata{
					{
						Service:      "openai",
						Scope:        "user",
						BaseURL:      "https://api.openai.com/v1",
						DefaultModel: "gpt-4o",
						UpdatedAt:    time.Date(2026, 11, 22, 16, 0, 0, 0, time.UTC),
					},
					{
						Service:      "openai",
						Name:         "xai",
						Scope:        "user",
						BaseURL:      "https://api.x.ai/v1",
						DefaultModel: "grok-3",
						UpdatedAt:    time.Date(2026, 11, 22, 16, 5, 0, 0, time.UTC),
					},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == credOpenAIPath:
			capturedDeleteQuery = r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	prevEndpoint := flagEndpoint
	prevToken := flagToken
	flagEndpoint = ts.URL
	flagToken = "test-user-token"
	defer func() {
		flagEndpoint = prevEndpoint
		flagToken = prevToken
	}()

	t.Setenv("OPENAI_API_KEY", "xai-key-123")

	setCmd := newCreateSecretCmd()
	setCmd.SetArgs([]string{
		"openai",
		"--name", "xai",
		"--url", "https://api.x.ai/v1",
		"--model", "grok-3",
	})
	setOut := &bytes.Buffer{}
	setCmd.SetOut(setOut)
	setCmd.SetErr(setOut)
	if err := setCmd.Execute(); err != nil {
		t.Fatalf("create named secret failed: %v", err)
	}
	if capturedSetReq.Name != "xai" {
		t.Fatalf("capturedSetReq.Name = %q, want xai", capturedSetReq.Name)
	}
	if !strings.Contains(setOut.String(), "openai (xai)") {
		t.Fatalf("unexpected create output: %s", setOut.String())
	}

	// get secrets by named key and qualified key
	for _, filter := range []string{"xai", "openai/xai"} {
		lsCmd := newGetCmd()
		lsCmd.SetArgs([]string{"secrets", filter})
		lsOut := &bytes.Buffer{}
		lsCmd.SetOut(lsOut)
		lsCmd.SetErr(lsOut)
		if err := lsCmd.Execute(); err != nil {
			t.Fatalf("get secrets %s failed: %v", filter, err)
		}
		out := lsOut.String()
		if !strings.Contains(out, "NAME") ||
			!strings.Contains(out, "xai") ||
			!strings.Contains(out, "grok-3") {
			t.Fatalf("get secrets %s output = %s", filter, out)
		}
	}

	// delete named secret
	delCmd := newDeleteCmd()
	delCmd.SetArgs([]string{"secret", "openai", "--name", "xai"})
	delOut := &bytes.Buffer{}
	delCmd.SetOut(delOut)
	delCmd.SetErr(delOut)
	if err := delCmd.Execute(); err != nil {
		t.Fatalf("delete named secret failed: %v", err)
	}
	if capturedDeleteQuery != "name=xai" {
		t.Fatalf("capturedDeleteQuery = %q, want name=xai", capturedDeleteQuery)
	}

	// --name rejected for github
	gitCmd := newCreateSecretCmd()
	gitCmd.SetArgs([]string{"github", "--repo", "https://github.com/org/repo", "--name", "bad"})
	if err := gitCmd.Execute(); err == nil || !strings.Contains(err.Error(), "--name is not valid") {
		t.Fatalf("expected --name error for github, got %v", err)
	}

	// missing --name rejected locally for provider credentials before prompting
	unnamedCmd := newCreateSecretCmd()
	unnamedCmd.SetArgs([]string{"openai"})
	if err := unnamedCmd.Execute(); err == nil {
		t.Fatal("expected error for provider credential without --name")
	}
}

func TestSetSecretCommand(t *testing.T) {
	const testCredentialsPath = "/api/v1/credentials"
	var gotID string
	var gotPatch apiv1.UpdateCredentialRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != testCredentialsPath {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		gotID = r.URL.Query().Get("id")
		if err := json.NewDecoder(r.Body).Decode(&gotPatch); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apiv1.CredentialMetadata{
			ID:           gotID,
			Service:      "openai",
			Name:         "prod",
			DefaultModel: "gpt-5",
		})
	}))
	defer server.Close()

	prevEndpoint := flagEndpoint
	prevToken := flagToken
	flagEndpoint = server.URL
	flagToken = "test-token"
	defer func() {
		flagEndpoint = prevEndpoint
		flagToken = prevToken
	}()

	cmd := newSetSecretCmd()
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	cmd.SetArgs([]string{"--credential-id", "cred-123", "--name", "prod", "--model", "gpt-5", "--url", ""})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("set secret failed: %v", err)
	}
	if gotID != "cred-123" {
		t.Fatalf("gotID = %q, want cred-123", gotID)
	}
	if gotPatch.Name == nil || *gotPatch.Name != "prod" ||
		gotPatch.DefaultModel == nil || *gotPatch.DefaultModel != "gpt-5" ||
		gotPatch.BaseURL == nil || *gotPatch.BaseURL != "" {
		t.Fatalf("unexpected patch payload: %+v", gotPatch)
	}
	if !strings.Contains(out.String(), "cred-123") || !strings.Contains(out.String(), "openai/prod") {
		t.Fatalf("unexpected output: %q", out.String())
	}
}
