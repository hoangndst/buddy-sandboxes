package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
	"github.com/klauspost/compress/zstd"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func withTestProviderContext(req *http.Request, session *credentialSession, key string) *http.Request {
	ctx := context.WithValue(req.Context(), credentialSessionContextKey{}, session)
	ctx = context.WithValue(ctx, providerKeyContextKey{}, key)
	ctx = context.WithValue(ctx, providerRecordContextKey{}, credentials.Record{Key: key})
	return req.WithContext(ctx)
}

func withTestProviderRecordContext(req *http.Request, session *credentialSession, rec credentials.Record) *http.Request {
	ctx := context.WithValue(req.Context(), credentialSessionContextKey{}, session)
	ctx = context.WithValue(ctx, providerKeyContextKey{}, rec.Key)
	ctx = context.WithValue(ctx, providerRecordContextKey{}, rec)
	return req.WithContext(ctx)
}

func TestBuildOpenAIUpstreamURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		path    string
		want    string
	}{
		{name: "default", want: "https://api.openai.com/v1/chat/completions"},
		{name: "host only", baseURL: "https://api.openai.com", want: "https://api.openai.com/v1/chat/completions"},
		{name: "NVIDIA", baseURL: "https://integrate.api.nvidia.com/v1", want: "https://integrate.api.nvidia.com/v1/chat/completions"},
		{name: "Azure", baseURL: "https://get-spektro-rs.services.ai.azure.com/openai/v1", want: "https://get-spektro-rs.services.ai.azure.com/openai/v1/chat/completions"},
		{name: "EdenAI", baseURL: "https://api.edenai.run/v3", want: "https://api.edenai.run/v3/chat/completions"},
		{name: "custom path", baseURL: "https://proxy.example.com/custom/path/", want: "https://proxy.example.com/custom/path/chat/completions"},
		{name: "EdenAI responses", baseURL: "https://api.edenai.run/v3", path: "/responses", want: "https://api.edenai.run/v3/responses"},
		{name: "EdenAI models", baseURL: "https://api.edenai.run/v3", path: "/models", want: "https://api.edenai.run/v3/models"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requestPath := tt.path
			if requestPath == "" {
				requestPath = "/chat/completions"
			}
			got, _, err := buildOpenAIUpstreamURL(tt.baseURL, nil, requestPath)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != tt.want {
				t.Fatalf("buildOpenAIUpstreamURL() = %q, want %q", got.String(), tt.want)
			}
		})
	}
}

func TestOpenAIProxyProviderConnectionProbe(t *testing.T) {
	var paths []string
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte{'x'}, 32),
		Store:        NewCredentialSessionStore(),
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			paths = append(paths, request.Method+" "+request.URL.Path)
			status := http.StatusBadRequest
			if request.URL.Path == "/v3/models" {
				status = http.StatusOK
			}
			if request.URL.Path == "/v3/responses" {
				status = http.StatusForbidden
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	tester := handler.(interface {
		TestProviderConnection(context.Context, credentials.Record) (ProviderConnectionResult, error)
	})
	got, err := tester.TestProviderConnection(context.Background(), credentials.Record{
		Key: "provider-secret", BaseURL: "https://api.edenai.run/v3",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Connection != "reachable" || got.Authentication != "accepted" || got.ChatCompletions != "supported" || got.ResponsesAPI != providerStatusUnknown {
		t.Fatalf("unexpected provider check: %+v", got)
	}
	wantPaths := []string{"GET /v3/models", "POST /v3/chat/completions", "POST /v3/responses"}
	if strings.Join(paths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("probe paths = %v, want %v", paths, wantPaths)
	}
}

type staticSandboxAuthorizer struct{ allowed bool }

func (s staticSandboxAuthorizer) Allows(string, string, string) bool { return s.allowed }
func (s staticSandboxAuthorizer) Ready() bool                        { return s.allowed }

func TestOpenAIProxyRestrictsOriginAndForwardsAllowlistedRequest(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := []byte("0123456789abcdef0123456789abcdef")
	var got *http.Request
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			got = r
			return &http.Response{StatusCode: http.StatusTeapot, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":"controlled"}`))}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"gpt-6.2-sol","input":"review this","max_output_tokens":512}`
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(body))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "codex-test")
	req.Header.Set("Cookie", "secret-cookie")
	req.Header.Set("X-Other", "must-not-forward")
	req = withTestProviderContext(req, session, "sk-provider-secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusTeapot || response.Body.String() != `{"error":"controlled"}` {
		t.Fatalf("response status=%d body=%s", response.Code, response.Body.String())
	}
	if got == nil || got.URL.String() != "https://api.openai.com/v1/responses" || got.Header.Get("Authorization") != "Bearer sk-provider-secret" {
		t.Fatalf("unexpected upstream request: %#v", got)
	}
	if got.Header.Get("Cookie") != "" || got.Header.Get("X-Other") != "" || got.Header.Get("User-Agent") != "codex-test" {
		t.Fatalf("header allowlist failure: %v", got.Header)
	}
	proxyToken, ok := got.Context().Value(egressProxyTokenContextKey{}).(string)
	if !ok || got.Header.Get("Proxy-Authorization") != "" {
		t.Fatalf("proxy credentials were not isolated from origin headers: %v", got.Header)
	}
	proxyURL := egressProxyURL("egress-gateway:8080", proxyToken)
	proxyUser, proxyPassword := proxyURL.User.Username(), ""
	proxyPassword, _ = proxyURL.User.Password()
	claims, err := egressgateway.VerifyToken(proxyPassword, secret)
	if err != nil {
		t.Fatal(err)
	}
	if proxyUser != "buddy-api" {
		t.Fatalf("unexpected proxy user: %q", proxyUser)
	}
	if claims.Sub != "work" || claims.Ns != "default" || len(claims.Domains) != 1 || claims.Domains[0] != "api.openai.com" {
		t.Fatalf("unexpected egress claims: %+v", claims)
	}
}

func TestOpenAIProxyRejectsUpstreamRedirect(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret: []byte("0123456789abcdef0123456789abcdef"), Store: store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://attacker.invalid/"}}, Body: io.NopCloser(strings.NewReader("redirect"))}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(`{"model":"gpt-6.2-sol","input":"ok"}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderContext(req, session, "sk-provider-secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusBadGateway || strings.Contains(response.Header().Get("Location"), "attacker") {
		t.Fatalf("redirect response status=%d headers=%v", response.Code, response.Header())
	}
}

func TestOpenAIProxyDecodesZstdAndRejectsUnsupportedPayloads(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{key: credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)}, expiresAt: time.Now().Add(time.Hour)}
	store.byKey[session.key] = session
	var forwarded int
	var forwardedOutputTokens int64
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret: []byte("0123456789abcdef0123456789abcdef"), Store: store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			forwarded++
			var body struct {
				MaxOutputTokens int64 `json:"max_output_tokens"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode forwarded provider request: %v", err)
			}
			forwardedOutputTokens = body.MaxOutputTokens
			if r.Header.Get("Content-Encoding") != "" {
				t.Error("compressed encoding forwarded upstream")
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":10,"output_tokens":20}}`))}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	valid := []byte(`{"model":"gpt-6.2-sol","input":"ok"}`)
	encoder, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	compressed := encoder.EncodeAll(valid, nil)
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, bytes.NewReader(compressed))
	req.Header.Set("Content-Encoding", "zstd")
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderContext(req, session, "sk-key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK || forwarded != 1 {
		t.Fatalf("zstd request status=%d forwarded=%d", response.Code, forwarded)
	}

	largeOutputRequest := httptest.NewRequest(http.MethodPost, providerResponsesPath,
		strings.NewReader(`{"model":"google/gemma-4-31b-it:free","input":"ok","max_output_tokens":131072}`))
	largeOutputRequest.Header.Set("Content-Type", "application/json")
	largeOutputRequest = withTestProviderContext(largeOutputRequest, session, "sk-key")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, largeOutputRequest)
	if response.Code != http.StatusOK || forwarded != 2 || forwardedOutputTokens != 131072 {
		t.Fatalf("large output request status=%d forwarded=%d output_cap=%d", response.Code, forwarded, forwardedOutputTokens)
	}

	for _, body := range []string{
		`{"model":"../evil/model","input":"x"}`,
		`{"model":"/root/model","input":"x"}`,
		`{"model":"","input":"x"}`,
	} {
		req = httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = withTestProviderContext(req, session, "sk-key")
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Errorf("body %s status=%d want 400", body, response.Code)
		}
	}
	if forwarded != 2 {
		t.Fatalf("unsupported bodies reached upstream; total forwarded requests=%d", forwarded)
	}
}

func TestOpenAIProxyRejectsMissingSandboxAuthorization(t *testing.T) {
	_, err := NewOpenAIProxy(OpenAIProxyConfig{Store: NewCredentialSessionStore(), HMACSecret: bytes.Repeat([]byte{'x'}, 32)})
	if err == nil {
		t.Fatal("proxy initialized without Sandbox state authorization")
	}
	if _, ok := parseUsage([]byte(`{"usage":{"input_tokens":4,"output_tokens":5}}`)); !ok {
		t.Fatal("usage parser rejected valid usage")
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(`{"model":"gpt-6.2-sol"}`), &value); err != nil {
		t.Fatal(err)
	}
}

func TestOpenAIProxyInjectsOutputCapAndReconcilesSSEUsage(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	stream := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":7,\"output_tokens\":11}}}\n\n"
	var forwarded *http.Request
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   []byte("0123456789abcdef0123456789abcdef"),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			forwarded = r
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream; charset=utf-8"}},
				Body:       io.NopCloser(strings.NewReader(stream)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	requestBody := `{"model":"gpt-6.2-sol","input":"task","stream":true}`
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(requestBody))
	req.Header.Set("Content-Type", providerJSONContentType)
	req.Header.Set("Accept", "text/event-stream")
	req = withTestProviderContext(req, session, "sk-key")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK || response.Body.String() != stream {
		t.Fatalf("response status=%d body=%q", response.Code, response.Body.String())
	}
	if forwarded == nil {
		t.Fatal("provider request was not forwarded")
	}
	var forwardedBody map[string]json.RawMessage
	if err := json.NewDecoder(forwarded.Body).Decode(&forwardedBody); err != nil {
		t.Fatalf("decode forwarded request: %v", err)
	}
	var outputCap int64
	if err := json.Unmarshal(forwardedBody["max_output_tokens"], &outputCap); err != nil || outputCap != defaultReservedOutputTokens {
		t.Fatalf("forwarded max_output_tokens=%d err=%v, want %d", outputCap, err, defaultReservedOutputTokens)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if session.reservedTokens != 18 || session.inFlight != 0 {
		t.Fatalf("session quota after SSE response: reserved=%d inFlight=%d", session.reservedTokens, session.inFlight)
	}
}

const (
	testAzureHost      = "test-account.openai.azure.com"
	testOpenRouterHost = "openrouter.ai"
)

func TestOpenAIProxyCustomAzureEndpointAndAuthHeader(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "test-ns", sandbox: "sbx-azure", creationID: encodedToken(2)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("a"), 32)
	var got *http.Request
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			got = r
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":10,"completion_tokens":5}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	azureRec := credentials.Record{
		Key:          "azure-secret-key-123",
		BaseURL:      "https://" + testAzureHost + "/openai/v1?api-version=2024-02-15-preview",
		DefaultModel: "gpt-6-luna",
	}

	body := `{"model":"gpt-6-luna","input":"test task"}`
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(body))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, azureRec)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d want 200, body=%s", response.Code, response.Body.String())
	}
	if got == nil {
		t.Fatal("request was not forwarded")
	}
	// Verify URL path normalization and query preservation
	if got.URL.Host != testAzureHost || got.URL.Path != "/openai/v1/responses" {
		t.Fatalf("unexpected URL: %s", got.URL.String())
	}
	if got.URL.Query().Get("api-version") != "2024-02-15-preview" {
		t.Fatalf("missing or corrupted query param: %s", got.URL.RawQuery)
	}
	if got.Host != testAzureHost {
		t.Fatalf("Host header = %q, want %q", got.Host, testAzureHost)
	}
	// Azure requires api-key and NO Authorization header
	if got.Header.Get("api-key") != "azure-secret-key-123" {
		t.Fatalf("api-key header = %q, want %q", got.Header.Get("api-key"), "azure-secret-key-123")
	}
	if got.Header.Get("Authorization") != "" {
		t.Fatalf("Authorization header must be omitted for Azure endpoints, got %q", got.Header.Get("Authorization"))
	}

	// Verify egress token claims
	proxyToken := got.Context().Value(egressProxyTokenContextKey{}).(string)
	claims, err := egressgateway.VerifyToken(proxyToken, secret)
	if err != nil {
		t.Fatalf("verify egress token: %v", err)
	}
	if claims.Sub != "sbx-azure" || claims.Ns != "test-ns" || len(claims.Domains) != 1 || claims.Domains[0] != testAzureHost {
		t.Fatalf("unexpected egress claims: %+v", claims)
	}
}

func TestOpenAIProxyCustomOpenRouterEndpoint(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "openrouter-ns", sandbox: "sbx-or", creationID: encodedToken(3)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("b"), 32)
	var got *http.Request
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			got = r
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":20,"completion_tokens":10}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	orRec := credentials.Record{
		Key:          "sk-or-test-key",
		BaseURL:      "https://" + testOpenRouterHost + "/api/v1",
		DefaultModel: "deepseek/deepseek-chat",
	}

	body := `{"model":"deepseek/deepseek-chat","input":"code review"}`
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(body))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, orRec)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d want 200, body=%s", response.Code, response.Body.String())
	}
	if got == nil {
		t.Fatal("request was not forwarded")
	}
	if got.URL.Host != testOpenRouterHost || got.URL.Path != "/api/v1/responses" {
		t.Fatalf("unexpected URL: %s", got.URL.String())
	}
	if got.Host != testOpenRouterHost {
		t.Fatalf("Host header = %q, want %q", got.Host, testOpenRouterHost)
	}
	if got.Header.Get("Authorization") != "Bearer sk-or-test-key" {
		t.Fatalf("Authorization header = %q, want Bearer sk-or-test-key", got.Header.Get("Authorization"))
	}
	if got.Header.Get("api-key") != "" {
		t.Fatalf("api-key header must be omitted for non-Azure, got %q", got.Header.Get("api-key"))
	}

	proxyToken := got.Context().Value(egressProxyTokenContextKey{}).(string)
	claims, err := egressgateway.VerifyToken(proxyToken, secret)
	if err != nil {
		t.Fatalf("verify egress token: %v", err)
	}
	if claims.Sub != "sbx-or" || claims.Ns != "openrouter-ns" || len(claims.Domains) != 1 || claims.Domains[0] != testOpenRouterHost {
		t.Fatalf("unexpected egress claims: %+v", claims)
	}
}

func TestOpenAIProxyInjectsDefaultModelWhenOutputCapProvided(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "test-ns", sandbox: "sbx-inject", creationID: encodedToken(4)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("c"), 32)
	var forwarded *http.Request
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			forwarded = r
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":12,"completion_tokens":6}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := credentials.Record{
		Key:          "sk-test-key",
		DefaultModel: "gpt-6-luna",
	}

	body := `{"input":"inspect review comment","max_output_tokens":1024}`
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(body))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d want 200, body=%s", response.Code, response.Body.String())
	}
	if forwarded == nil {
		t.Fatal("request was not forwarded")
	}

	var forwardedBody map[string]json.RawMessage
	if err := json.NewDecoder(forwarded.Body).Decode(&forwardedBody); err != nil {
		t.Fatalf("decode forwarded body: %v", err)
	}
	var gotModel string
	if err := json.Unmarshal(forwardedBody["model"], &gotModel); err != nil {
		t.Fatalf("decode forwarded model: %v", err)
	}
	if gotModel != "gpt-6-luna" {
		t.Fatalf("forwarded model = %q, want gpt-6-luna", gotModel)
	}
	var gotOutputCap int64
	if err := json.Unmarshal(forwardedBody["max_output_tokens"], &gotOutputCap); err != nil {
		t.Fatalf("decode forwarded max_output_tokens: %v", err)
	}
	if gotOutputCap != 1024 {
		t.Fatalf("forwarded max_output_tokens = %d, want 1024", gotOutputCap)
	}
}

func TestOpenAIProxyCustomAzureEndpointBearerAuthOverride(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "test-ns", sandbox: "sbx-azure-bearer", creationID: encodedToken(5)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("d"), 32)
	var got *http.Request
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			got = r
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":10,"completion_tokens":5}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	azureRec := credentials.Record{
		Key:          "azure-bearer-token-456",
		BaseURL:      "https://" + testAzureHost + "/openai/v1?api-version=2024-02-15-preview",
		DefaultModel: "gpt-6-luna",
		AuthType:     "bearer",
	}

	body := `{"model":"gpt-6-luna","input":"test auth type bearer"}`
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(body))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, azureRec)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d want 200, body=%s", response.Code, response.Body.String())
	}
	if got == nil {
		t.Fatal("request was not forwarded")
	}
	if got.Header.Get("Authorization") != "Bearer azure-bearer-token-456" {
		t.Fatalf("Authorization header = %q, want Bearer azure-bearer-token-456", got.Header.Get("Authorization"))
	}
	if got.Header.Get("api-key") != "" {
		t.Fatalf("api-key header must be omitted when auth_type is bearer, got %q", got.Header.Get("api-key"))
	}
}

func TestOpenAIProxyCustomEndpointAPIKeyAuthOverride(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "test-ns", sandbox: "sbx-apikey", creationID: encodedToken(6)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("e"), 32)
	var got *http.Request
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			got = r
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":10,"completion_tokens":5}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := credentials.Record{
		Key:          "custom-api-key-789",
		BaseURL:      "https://" + testOpenRouterHost + "/api/v1",
		DefaultModel: "deepseek/deepseek-chat",
		AuthType:     "api-key",
	}

	body := `{"model":"deepseek/deepseek-chat","input":"test auth type api-key"}`
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(body))
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d want 200, body=%s", response.Code, response.Body.String())
	}
	if got == nil {
		t.Fatal("request was not forwarded")
	}
	if got.Header.Get("api-key") != "custom-api-key-789" {
		t.Fatalf("api-key header = %q, want custom-api-key-789", got.Header.Get("api-key"))
	}
	if got.Header.Get("Authorization") != "" {
		t.Fatalf("Authorization header must be omitted when auth_type is api-key, got %q", got.Header.Get("Authorization"))
	}
}

func TestOpenAIProxyReasoningEffortRetry(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("r"), 32)

	var attempts int
	var gotBodies []string
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts++
			raw, _ := io.ReadAll(r.Body)
			gotBodies = append(gotBodies, string(raw))
			if attempts == 1 {
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Function tools with reasoning_effort are not supported for gpt-6-luna in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'.","type":"invalid_request_error","param":"reasoning_effort","code":null}}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"ok","usage":{"prompt_tokens":5,"completion_tokens":2}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := credentials.Record{
		Key:          "sk-test",
		BaseURL:      "https://" + testOpenRouterHost + "/openai/v1",
		DefaultModel: "gpt-6-luna",
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-6-luna","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"ping"}}]}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)
	rw := httptest.NewRecorder()
	handler.ServeHTTP(rw, req)

	if rw.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rw.Code, rw.Body.String())
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
	if rw.Header().Get("X-Buddy-Compat-Rewrite") != "reasoning_effort=none" {
		t.Fatalf("X-Buddy-Compat-Rewrite = %q", rw.Header().Get("X-Buddy-Compat-Rewrite"))
	}
	if !strings.Contains(gotBodies[1], `"reasoning_effort":"none"`) {
		t.Fatalf("retry body missing reasoning_effort=none: %s", gotBodies[1])
	}
}

func TestOpenAIProxyChainedTokenAndReasoningEffortRetry(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("c"), 32)

	var attempts int
	var gotBodies []string
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts++
			raw, _ := io.ReadAll(r.Body)
			gotBodies = append(gotBodies, string(raw))
			switch attempts {
			case 1:
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead.","param":"max_tokens","code":"unsupported_parameter"}}`)),
				}, nil
			case 2:
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Function tools with reasoning_effort are not supported for gpt-6-luna in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'.","param":"reasoning_effort"}}`)),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"id":"ok","usage":{"prompt_tokens":5,"completion_tokens":2}}`)),
				}, nil
			}
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := credentials.Record{
		Key:          "sk-test",
		BaseURL:      "https://" + testOpenRouterHost + "/openai/v1",
		DefaultModel: "gpt-6-luna",
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-6-luna","max_tokens":100,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"ping"}}]}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)
	rw := httptest.NewRecorder()
	handler.ServeHTTP(rw, req)

	if rw.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rw.Code, rw.Body.String())
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
	if !strings.Contains(gotBodies[2], `"max_completion_tokens"`) || !strings.Contains(gotBodies[2], `"reasoning_effort":"none"`) {
		t.Fatalf("final retry body missing both rewrites: %s", gotBodies[2])
	}
}

func TestOpenAIProxyChatCompletionsAndEmbeddings(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("f"), 32)

	var gotReq *http.Request
	var gotBody map[string]any
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotReq = r
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			gotBody = nil
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &gotBody); err != nil {
					return nil, err
				}
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":12,"completion_tokens":8}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	rec := credentials.Record{
		Key:          "sk-chat",
		BaseURL:      "https://" + testOpenRouterHost + "/api/v1",
		DefaultModel: "openai/gpt-4o-mini",
	}

	// 1. chat/completions with max_completion_tokens up to maxProviderOutputTokens -> forwarded untouched
	req := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"openai/gpt-4o","messages":[{"role":"user","content":"hi"}],"max_completion_tokens":128000}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK || gotReq.URL.Path != "/api/v1/chat/completions" {
		t.Fatalf("chat completions status=%d path=%q", res.Code, gotReq.URL.Path)
	}
	if gotBody["max_completion_tokens"] != float64(128000) {
		t.Fatalf("max_completion_tokens=%v, want 128000", gotBody["max_completion_tokens"])
	}
	if _, hasOutputTokens := gotBody["max_output_tokens"]; hasOutputTokens {
		t.Fatal("unexpected max_output_tokens injected into chat/completions")
	}

	// 2. chat/completions with max_tokens within maxProviderOutputTokens -> preserved
	req = httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"openai/gpt-4o","messages":[{"role":"user","content":"hi"}],"max_tokens":32768}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK || gotBody["max_tokens"] != float64(32768) {
		t.Fatalf("chat completions max_tokens status=%d val=%v", res.Code, gotBody["max_tokens"])
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"openai/gpt-4o","messages":[{"role":"user","content":"hi"}],"max_tokens":128000}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK || gotBody["max_tokens"] != float64(128000) {
		t.Fatalf("chat completions max_tokens status=%d val=%v", res.Code, gotBody["max_tokens"])
	}

	// 3. chat/completions with neither -> no token field injected
	req = httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("chat completions without cap status=%d", res.Code)
	}
	if gotBody["model"] != "openai/gpt-4o-mini" {
		t.Fatalf("default model=%v, want openai/gpt-4o-mini", gotBody["model"])
	}
	if _, ok := gotBody["max_tokens"]; ok {
		t.Fatal("unexpected max_tokens injected")
	}
	if _, ok := gotBody["max_completion_tokens"]; ok {
		t.Fatal("unexpected max_completion_tokens injected")
	}
	if _, ok := gotBody["max_output_tokens"]; ok {
		t.Fatal("unexpected max_output_tokens injected")
	}

	// 4. embeddings -> DefaultModel injected, no output token field injected
	req = httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/embeddings",
		strings.NewReader(`{"input":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, rec)
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK || gotReq.URL.Path != "/api/v1/embeddings" {
		t.Fatalf("embeddings status=%d path=%q", res.Code, gotReq.URL.Path)
	}
	if _, ok := gotBody["max_output_tokens"]; ok {
		t.Fatal("unexpected max_output_tokens injected into embeddings")
	}
}

func TestOpenAIProxyBodylessEndpointsQueryMergingAndTraversal(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("g"), 32)

	var gotReq *http.Request
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotReq = r
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":[]}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	azureRec := credentials.Record{
		Key:     "azure-key",
		BaseURL: "https://" + testAzureHost + "/openai/v1?api-version=2025-01-01-preview",
	}

	// GET /v1/models?limit=5&api-version=evil -> Azure api-version takes precedence, no Content-Type
	req := httptest.NewRequest(http.MethodGet, "/api/v1/provider/openai/v1/models?limit=5&api-version=evil", nil)
	req = withTestProviderRecordContext(req, session, azureRec)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("GET models status=%d, body=%s", res.Code, res.Body.String())
	}
	if gotReq.Method != http.MethodGet || gotReq.URL.Path != "/openai/v1/models" {
		t.Fatalf("upstream method=%s path=%q", gotReq.Method, gotReq.URL.Path)
	}
	if gotReq.URL.Query().Get("api-version") != "2025-01-01-preview" || gotReq.URL.Query().Get("limit") != "5" {
		t.Fatalf("unexpected merged query: %q", gotReq.URL.RawQuery)
	}
	if gotReq.Header.Get("Content-Type") != "" {
		t.Fatalf("GET request must not set Content-Type, got %q", gotReq.Header.Get("Content-Type"))
	}

	// DELETE /v1/responses/resp_123
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/provider/openai/v1/responses/resp_123", nil)
	req = withTestProviderRecordContext(req, session, credentials.Record{Key: "sk-openai"})
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK || gotReq.Method != http.MethodDelete || gotReq.URL.String() != "https://api.openai.com/v1/responses/resp_123" {
		t.Fatalf("DELETE response status=%d url=%s", res.Code, gotReq.URL.String())
	}

	// Path traversal and invalid paths rejected
	for _, badPath := range []string{
		"/api/v1/provider/openai/v1/../anthropic/v1/messages",
		"/api/v1/provider/openai/v1//models",
		"/api/v1/provider/openai/v1/",
	} {
		badReq := httptest.NewRequest(http.MethodGet, badPath, nil)
		badReq = withTestProviderRecordContext(badReq, session, credentials.Record{Key: "sk-openai"})
		badRes := httptest.NewRecorder()
		handler.ServeHTTP(badRes, badReq)
		if badRes.Code != http.StatusNotFound {
			t.Errorf("bad path %q status=%d, want 404", badPath, badRes.Code)
		}
	}
}

func TestOpenAIProxyModerationsPreservesOptionalModel(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("h"), 32)

	var upstreamCalls int
	var gotReq *http.Request
	var gotBody map[string]any
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			gotReq = r
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			gotBody = nil
			if err := json.Unmarshal(raw, &gotBody); err != nil {
				return nil, err
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"modr-1","results":[{"flagged":false}]}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Succeeds when DefaultModel is empty without injecting model.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/moderations",
		strings.NewReader(`{"input":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, credentials.Record{
		Key:          "sk-openai",
		DefaultModel: "",
	})
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("moderations without DefaultModel status=%d, body=%s", res.Code, res.Body.String())
	}
	if gotReq.URL.Path != "/v1/moderations" {
		t.Fatalf("upstream path=%q, want /v1/moderations", gotReq.URL.Path)
	}
	if _, hasModel := gotBody["model"]; hasModel {
		t.Fatalf("unexpected model injected into moderations request: %v", gotBody["model"])
	}
	if gotBody["input"] != "hello" {
		t.Fatalf("input=%v, want hello", gotBody["input"])
	}

	// 2. Succeeds when DefaultModel is configured without injecting it into the body.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/moderations",
		strings.NewReader(`{"input":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, credentials.Record{
		Key:          "sk-openai",
		DefaultModel: "openai/gpt-4o-mini",
	})
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("moderations with DefaultModel status=%d, body=%s", res.Code, res.Body.String())
	}
	if _, hasModel := gotBody["model"]; hasModel {
		t.Fatalf("unexpected DefaultModel injected into moderations request: %v", gotBody["model"])
	}

	// 3. Rejects invalid explicit model with HTTP 400.
	callsBeforeInvalid := upstreamCalls
	req = httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/moderations",
		strings.NewReader(`{"input":"hello","model":"../evil/model"}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, credentials.Record{
		Key:          "sk-openai",
		DefaultModel: "openai/gpt-4o-mini",
	})
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("moderations with invalid model status=%d, want 400", res.Code)
	}
	if upstreamCalls != callsBeforeInvalid {
		t.Fatalf("invalid model request reached upstream %d times", upstreamCalls-callsBeforeInvalid)
	}
}

func TestOpenAIProxyRejectsUnsupportedChoiceCount(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session
	secret := bytes.Repeat([]byte("g"), 32)

	upstreamCalls := 0
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   secret,
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":10,"completion_tokens":5}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		path     string
		body     string
		wantCode int
	}{
		{
			name:     "chat_omitted_n",
			path:     "/api/v1/provider/openai/v1/chat/completions",
			body:     `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusOK,
		},
		{
			name:     "chat_n_1",
			path:     "/api/v1/provider/openai/v1/chat/completions",
			body:     `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"n":1}`,
			wantCode: http.StatusOK,
		},
		{
			name:     "chat_n_2",
			path:     "/api/v1/provider/openai/v1/chat/completions",
			body:     `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"n":2}`,
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "chat_n_0",
			path:     "/api/v1/provider/openai/v1/chat/completions",
			body:     `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"n":0}`,
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "completions_omitted_n",
			path:     "/api/v1/provider/openai/v1/completions",
			body:     `{"model":"gpt-3.5-turbo-instruct","prompt":"hi"}`,
			wantCode: http.StatusOK,
		},
		{
			name:     "completions_n_1",
			path:     "/api/v1/provider/openai/v1/completions",
			body:     `{"model":"gpt-3.5-turbo-instruct","prompt":"hi","n":1}`,
			wantCode: http.StatusOK,
		},
		{
			name:     "completions_n_2",
			path:     "/api/v1/provider/openai/v1/completions",
			body:     `{"model":"gpt-3.5-turbo-instruct","prompt":"hi","n":2}`,
			wantCode: http.StatusBadRequest,
		},
		{
			name:     "completions_n_0",
			path:     "/api/v1/provider/openai/v1/completions",
			body:     `{"model":"gpt-3.5-turbo-instruct","prompt":"hi","n":0}`,
			wantCode: http.StatusBadRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			callsBefore := upstreamCalls
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req = withTestProviderRecordContext(req, session, credentials.Record{Key: "sk-openai"})
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.wantCode {
				t.Fatalf("status=%d, want %d, body=%s", res.Code, tc.wantCode, res.Body.String())
			}
			if tc.wantCode != http.StatusOK && upstreamCalls != callsBefore {
				t.Fatalf("rejected request reached upstream %d times", upstreamCalls-callsBefore)
			}
		})
	}
}

func TestOpenAIProxyAllowsMediaBlocksAndToolSchemas(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session

	var upstreamCalls int
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte("m"), 32),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":10,"output_tokens":5}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
		body string
	}{
		{
			name: "responses_input_image",
			path: providerResponsesPath,
			body: `{"model":"gpt-4o","input":[{"role":"user","content":[{"type":"input_image","image_url":"https://example.invalid/a.png"}]}]}`,
		},
		{
			name: "chat_tool_schema_with_image_url_and_file",
			path: "/api/v1/provider/openai/v1/chat/completions",
			body: `{"model":"gpt-4o","messages":[{"role":"user","content":"inspect"}],"tools":[{"type":"function","function":{"name":"inspect_asset","parameters":{"type":"object","properties":{"image_url":{"type":"string"},"file":{"type":"string"}}}}}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req = withTestProviderRecordContext(req, session, credentials.Record{Key: "sk-openai"})
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != http.StatusOK {
				t.Fatalf("status=%d, want 200, body=%s", res.Code, res.Body.String())
			}
		})
	}
	if upstreamCalls != len(cases) {
		t.Fatalf("upstreamCalls=%d, want %d", upstreamCalls, len(cases))
	}
}

func TestOpenAIProxyValidationErrorsAndBounds(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session

	var upstreamCalls int
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte("v"), 32),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`))}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	oversizeBody := `{"model":"gpt-4o","input":"` + strings.Repeat("a", maxProviderBody) + `"}`
	cases := []struct {
		name     string
		path     string
		body     string
		wantCode int
		wantMsg  string
	}{
		{
			name:     "duplicate_keys",
			path:     providerResponsesPath,
			body:     `{"model":"gpt-4o","model":"gpt-4o","input":"hi"}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Duplicate JSON keys are not allowed",
		},
		{
			name:     "null_body",
			path:     providerResponsesPath,
			body:     `null`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid provider request JSON object",
		},
		{
			name:     "invalid_model",
			path:     providerResponsesPath,
			body:     `{"model":"../evil/model","input":"hi"}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid or missing model name",
		},
		{
			name:     "invalid_n",
			path:     "/api/v1/provider/openai/v1/chat/completions",
			body:     `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"n":2}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Unsupported choice count: n must be 1",
		},
		{
			name:     "invalid_max_tokens",
			path:     "/api/v1/provider/openai/v1/chat/completions",
			body:     `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"max_tokens":0}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid output token limit",
		},
		{
			name:     "excessive_max_output_tokens",
			path:     providerResponsesPath,
			body:     `{"model":"gpt-4o","input":"hi","max_output_tokens":1000001}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid output token limit",
		},
		{
			name:     "oversize_body",
			path:     providerResponsesPath,
			body:     oversizeBody,
			wantCode: http.StatusBadRequest,
			wantMsg:  errInvalidProviderRequest,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req = withTestProviderRecordContext(req, session, credentials.Record{Key: "sk-openai"})
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.wantCode {
				t.Fatalf("status=%d, want %d, body=%s", res.Code, tc.wantCode, res.Body.String())
			}
			if !strings.Contains(res.Body.String(), tc.wantMsg) {
				t.Fatalf("body=%q, want substring %q", res.Body.String(), tc.wantMsg)
			}
		})
	}
	if upstreamCalls != 0 {
		t.Fatalf("rejected requests reached upstream %d times", upstreamCalls)
	}
}

func TestOpenAIProxyLargeUncompressedMediaAndZstdCap(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session

	var upstreamCalls int
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte("w"), 32),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":10,"output_tokens":5}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	// > 512 KiB and > 4 MiB (8 MiB) uncompressed base64 media payload should succeed.
	largeMediaBody := `{"model":"gpt-4o","input":[{"role":"user","content":[{"type":"input_file","filename":"doc.pdf","file_data":"` + strings.Repeat("A", 8<<20) + `"}]}]}`
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(largeMediaBody))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, credentials.Record{Key: "sk-openai"})
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("8 MiB uncompressed media status=%d, want 200, body=%s", res.Code, res.Body.String())
	}

	// Compressed zstd payload exceeding maxCompressedProviderBody must still be rejected.
	zstdReq := httptest.NewRequest(http.MethodPost, providerResponsesPath, bytes.NewReader(bytes.Repeat([]byte("z"), maxCompressedProviderBody+1)))
	zstdReq.Header.Set("Content-Type", "application/json")
	zstdReq.Header.Set("Content-Encoding", "zstd")
	zstdReq = withTestProviderRecordContext(zstdReq, session, credentials.Record{Key: "sk-openai"})
	zstdRes := httptest.NewRecorder()
	handler.ServeHTTP(zstdRes, zstdReq)
	if zstdRes.Code != http.StatusBadRequest {
		t.Fatalf("oversized zstd status=%d, want 400", zstdRes.Code)
	}
	if upstreamCalls != 1 {
		t.Fatalf("upstreamCalls=%d, want 1", upstreamCalls)
	}
}

func TestOpenAIProxyMediaReferenceReservation(t *testing.T) {
	store := NewCredentialSessionStore(CredentialSessionLimits{
		MaxInFlight:         8,
		MaxRequestsPerMin:   60,
		MaxTokensPerSession: 100_000,
		MaxTokensPerMin:     20_000,
	})
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session

	var upstreamCalls int
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte("r"), 32),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":50,"output_tokens":10}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Small body with external file_id exceeds 20k TPM because file ref adds 65,536 reservation.
	fileRefReq := httptest.NewRequest(http.MethodPost, providerResponsesPath,
		strings.NewReader(`{"model":"gpt-4o","max_output_tokens":128,"input":[{"role":"user","content":[{"type":"input_file","file_id":"file-123"}]}]}`))
	fileRefReq.Header.Set("Content-Type", "application/json")
	fileRefReq = withTestProviderRecordContext(fileRefReq, session, credentials.Record{Key: "sk-openai"})
	fileRefRes := httptest.NewRecorder()
	handler.ServeHTTP(fileRefRes, fileRefReq)
	if fileRefRes.Code != http.StatusTooManyRequests {
		t.Fatalf("file_id ref status=%d, want 429, body=%s", fileRefRes.Code, fileRefRes.Body.String())
	}

	// Tool schema mentioning image_url/file must NOT incur media reservation.
	toolSchemaReq := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-4o","max_tokens":128,"messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"inspect","parameters":{"type":"object","properties":{"image_url":{"type":"string"},"file":{"type":"string"}}}}}]}`))
	toolSchemaReq.Header.Set("Content-Type", "application/json")
	toolSchemaReq = withTestProviderRecordContext(toolSchemaReq, session, credentials.Record{Key: "sk-openai"})
	toolSchemaRes := httptest.NewRecorder()
	handler.ServeHTTP(toolSchemaRes, toolSchemaReq)
	if toolSchemaRes.Code != http.StatusOK {
		t.Fatalf("tool schema status=%d, want 200, body=%s", toolSchemaRes.Code, toolSchemaRes.Body.String())
	}
	// Request omitting max_output_tokens reserves defaultReservedOutputTokens (8192), so it fits in 20k TPM.
	omittedOutputReq := httptest.NewRequest(http.MethodPost, providerResponsesPath,
		strings.NewReader(`{"model":"gpt-4o","input":"hello"}`))
	omittedOutputReq.Header.Set("Content-Type", "application/json")
	omittedOutputReq = withTestProviderRecordContext(omittedOutputReq, session, credentials.Record{Key: "sk-openai"})
	omittedOutputRes := httptest.NewRecorder()
	handler.ServeHTTP(omittedOutputRes, omittedOutputReq)
	if omittedOutputRes.Code != http.StatusOK {
		t.Fatalf("omitted max_output_tokens status=%d, want 200, body=%s", omittedOutputRes.Code, omittedOutputRes.Body.String())
	}
	if upstreamCalls != 2 {
		t.Fatalf("upstreamCalls=%d, want 2", upstreamCalls)
	}
}

type trackingReadCloser struct {
	io.Reader
	closed bool
}

func (t *trackingReadCloser) Close() error {
	t.closed = true
	return nil
}

func TestOpenAIProxyChatTokenParamRetryJSONAndSSEAndCacheHit(t *testing.T) {
	for _, tc := range []struct {
		name        string
		accept      string
		contentType string
		okBody      string
		wantTokens  int64
	}{
		{
			name:        "json",
			accept:      "application/json",
			contentType: "application/json",
			okBody:      `{"id":"chatcmpl-1","usage":{"prompt_tokens":12,"completion_tokens":8}}`,
			wantTokens:  20,
		},
		{
			name:        "sse",
			accept:      "text/event-stream",
			contentType: "text/event-stream; charset=utf-8",
			okBody:      "data: {\"id\":\"chatcmpl-2\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: {\"usage\":{\"prompt_tokens\":15,\"completion_tokens\":5}}\n\ndata: [DONE]\n\n",
			wantTokens:  20,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := NewCredentialSessionStore()
			session := &credentialSession{
				key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
				expiresAt: time.Now().Add(time.Hour),
			}
			store.byKey[session.key] = session

			var upstreamBodies []map[string]any
			var proxyTokens []string
			var firstRespBody *trackingReadCloser
			handler, err := NewOpenAIProxy(OpenAIProxyConfig{
				HMACSecret:   bytes.Repeat([]byte("a"), 32),
				Store:        store,
				SandboxState: staticSandboxAuthorizer{allowed: true},
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					token, _ := r.Context().Value(egressProxyTokenContextKey{}).(string)
					proxyTokens = append(proxyTokens, token)
					var payload map[string]any
					if decErr := json.NewDecoder(r.Body).Decode(&payload); decErr != nil {
						t.Fatalf("decode upstream body: %v", decErr)
					}
					upstreamBodies = append(upstreamBodies, payload)
					if _, hasMaxTokens := payload["max_tokens"]; hasMaxTokens {
						firstRespBody = &trackingReadCloser{
							Reader: strings.NewReader(`{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead.","type":"invalid_request_error","param":"max_tokens","code":"unsupported_parameter"}}`),
						}
						return &http.Response{
							StatusCode: http.StatusBadRequest,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       firstRespBody,
						}, nil
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{tc.contentType}},
						Body:       io.NopCloser(strings.NewReader(tc.okBody)),
					}, nil
				}),
			})
			if err != nil {
				t.Fatal(err)
			}

			// First request: sends max_tokens -> 400 -> retries with max_completion_tokens -> 200.
			req1 := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
				strings.NewReader(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}],"max_tokens":256}`))
			req1.Header.Set("Content-Type", "application/json")
			req1.Header.Set("Accept", tc.accept)
			req1 = withTestProviderRecordContext(req1, session, credentials.Record{Key: "sk-openai"})
			res1 := httptest.NewRecorder()
			handler.ServeHTTP(res1, req1)

			if res1.Code != http.StatusOK || res1.Body.String() != tc.okBody {
				t.Fatalf("req1 status=%d body=%q, want 200 %q", res1.Code, res1.Body.String(), tc.okBody)
			}
			if firstRespBody == nil || !firstRespBody.closed {
				t.Fatal("first 400 response body was not closed before retry")
			}
			if len(upstreamBodies) != 2 {
				t.Fatalf("upstream calls after first request = %d, want 2", len(upstreamBodies))
			}
			if _, ok := upstreamBodies[0]["max_tokens"]; !ok {
				t.Fatalf("first upstream attempt missing max_tokens: %v", upstreamBodies[0])
			}
			if gotVal, ok := upstreamBodies[1]["max_completion_tokens"]; !ok || gotVal != float64(256) {
				t.Fatalf("retry upstream attempt max_completion_tokens=%v ok=%v, want 256", gotVal, ok)
			}
			if _, ok := upstreamBodies[1]["max_tokens"]; ok {
				t.Fatalf("retry upstream attempt still has max_tokens: %v", upstreamBodies[1])
			}
			if len(proxyTokens) != 2 || proxyTokens[0] == "" || proxyTokens[1] == "" {
				t.Fatalf("missing egress proxy token on retry: %v", proxyTokens)
			}

			// Second request: capability cache hit rewrites pre-flight without 400 round-trip.
			req2 := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
				strings.NewReader(`{"model":"gpt-5","messages":[{"role":"user","content":"again"}],"max_tokens":512}`))
			req2.Header.Set("Content-Type", "application/json")
			req2.Header.Set("Accept", tc.accept)
			req2 = withTestProviderRecordContext(req2, session, credentials.Record{Key: "sk-openai"})
			res2 := httptest.NewRecorder()
			handler.ServeHTTP(res2, req2)

			if res2.Code != http.StatusOK || res2.Body.String() != tc.okBody {
				t.Fatalf("req2 status=%d body=%q, want 200 %q", res2.Code, res2.Body.String(), tc.okBody)
			}
			if len(upstreamBodies) != 3 {
				t.Fatalf("upstream calls after second request = %d, want 3 (cache hit should skip 400)", len(upstreamBodies))
			}
			if gotVal, ok := upstreamBodies[2]["max_completion_tokens"]; !ok || gotVal != float64(512) {
				t.Fatalf("cached upstream attempt max_completion_tokens=%v ok=%v, want 512", gotVal, ok)
			}

			store.mu.Lock()
			defer store.mu.Unlock()
			if session.reservedTokens != tc.wantTokens*2 || session.inFlight != 0 {
				t.Fatalf("session reserved=%d inFlight=%d, want reserved=%d inFlight=0", session.reservedTokens, session.inFlight, tc.wantTokens*2)
			}
		})
	}
}

func TestOpenAIProxyChatTokenParamReverseAndCacheInvalidation(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session

	var upstreamBodies []map[string]any
	phase := 1
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte("b"), 32),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var payload map[string]any
			if decErr := json.NewDecoder(r.Body).Decode(&payload); decErr != nil {
				t.Fatalf("decode upstream body: %v", decErr)
			}
			upstreamBodies = append(upstreamBodies, payload)
			if phase == 1 {
				// Phase 1: upstream prefers max_tokens and rejects max_completion_tokens.
				if _, hasCompletion := payload["max_completion_tokens"]; hasCompletion {
					return &http.Response{
						StatusCode: http.StatusBadRequest,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"Unsupported parameter: 'max_completion_tokens' is not supported with this model. Use 'max_tokens' instead.","param":"max_completion_tokens","code":"unsupported_parameter"}}`)),
					}, nil
				}
			} else {
				// Phase 2: upstream switched behavior and now rejects max_tokens in favor of max_completion_tokens.
				if _, hasMaxTokens := payload["max_tokens"]; hasMaxTokens {
					return &http.Response{
						StatusCode: http.StatusBadRequest,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"error":{"message":"'max_tokens' is not supported, use 'max_completion_tokens'"}}`)),
					}, nil
				}
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":5,"completion_tokens":5}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Client sends max_completion_tokens -> 400 -> retries with max_tokens -> 200 (caches max_tokens).
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"legacy-model","messages":[{"role":"user","content":"hi"}],"max_completion_tokens":128}`))
	req1.Header.Set("Content-Type", "application/json")
	req1 = withTestProviderRecordContext(req1, session, credentials.Record{Key: "sk-openai", BaseURL: "https://custom.example.com/v1"})
	res1 := httptest.NewRecorder()
	handler.ServeHTTP(res1, req1)
	if res1.Code != http.StatusOK || len(upstreamBodies) != 2 {
		t.Fatalf("req1 status=%d upstreamCalls=%d", res1.Code, len(upstreamBodies))
	}
	if _, ok := upstreamBodies[1]["max_tokens"]; !ok {
		t.Fatalf("req1 retry missing max_tokens: %v", upstreamBodies[1])
	}

	// 2. Flip upstream to phase 2: cached max_tokens is used pre-flight, gets 400, invalidates/updates cache to max_completion_tokens, retries -> 200.
	phase = 2
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"legacy-model","messages":[{"role":"user","content":"hi"}],"max_completion_tokens":256}`))
	req2.Header.Set("Content-Type", "application/json")
	req2 = withTestProviderRecordContext(req2, session, credentials.Record{Key: "sk-openai", BaseURL: "https://custom.example.com/v1"})
	res2 := httptest.NewRecorder()
	handler.ServeHTTP(res2, req2)
	if res2.Code != http.StatusOK || len(upstreamBodies) != 4 {
		t.Fatalf("req2 status=%d upstreamCalls=%d", res2.Code, len(upstreamBodies))
	}
	if _, ok := upstreamBodies[2]["max_tokens"]; !ok {
		t.Fatalf("req2 first attempt should have used cached max_tokens: %v", upstreamBodies[2])
	}
	if _, ok := upstreamBodies[3]["max_completion_tokens"]; !ok {
		t.Fatalf("req2 retry should have switched to max_completion_tokens: %v", upstreamBodies[3])
	}

	// 3. Subsequent request uses updated cache (max_completion_tokens) with no 400 round-trip.
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"legacy-model","messages":[{"role":"user","content":"hi"}],"max_tokens":64}`))
	req3.Header.Set("Content-Type", "application/json")
	req3 = withTestProviderRecordContext(req3, session, credentials.Record{Key: "sk-openai", BaseURL: "https://custom.example.com/v1"})
	res3 := httptest.NewRecorder()
	handler.ServeHTTP(res3, req3)
	if res3.Code != http.StatusOK || len(upstreamBodies) != 5 {
		t.Fatalf("req3 status=%d upstreamCalls=%d", res3.Code, len(upstreamBodies))
	}
	if _, ok := upstreamBodies[4]["max_completion_tokens"]; !ok {
		t.Fatalf("req3 should have rewritten max_tokens -> max_completion_tokens from updated cache: %v", upstreamBodies[4])
	}
}

func TestOpenAIProxyChatUnrelated400PassesThroughWithoutRetry(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "default", sandbox: "work", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[session.key] = session

	largeUnrelatedErr := `{"error":{"message":"context length exceeded: ` + strings.Repeat("x", maxChatErrorProbeBytes+1024) + `","code":"context_length_exceeded"}}`
	var upstreamCalls int
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte("c"), 32),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			hdr := make(http.Header)
			hdr.Set("Content-Type", "application/json")
			hdr.Set("X-Request-ID", "req-err-400")
			return &http.Response{
				StatusCode: http.StatusBadRequest,
				Header:     hdr,
				Body:       io.NopCloser(strings.NewReader(largeUnrelatedErr)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions",
		strings.NewReader(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}],"max_tokens":128}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderRecordContext(req, session, credentials.Record{Key: "sk-openai"})
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)

	if res.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", res.Code)
	}
	if res.Header().Get("X-Request-ID") != "req-err-400" {
		t.Fatalf("X-Request-ID=%q, want req-err-400", res.Header().Get("X-Request-ID"))
	}
	if res.Body.String() != largeUnrelatedErr {
		t.Fatalf("body len=%d, want %d (verbatim pass-through)", res.Body.Len(), len(largeUnrelatedErr))
	}
	if upstreamCalls != 1 {
		t.Fatalf("upstreamCalls=%d, want 1", upstreamCalls)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if session.reservedTokens != 0 || session.inFlight != 0 {
		t.Fatalf("reservedTokens=%d inFlight=%d, want 0, 0", session.reservedTokens, session.inFlight)
	}
}

func TestChatTokenParamCacheBoundsAndTTL(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cache := newChatTokenParamCache(15*time.Minute, 2)
	cache.now = func() time.Time { return now }

	cache.set("api.openai.com", "m1", chatTokenParamMaxCompletionTokens)
	cache.set("api.openai.com", "m2", chatTokenParamMaxTokens)
	// Touch m1 so m2 becomes LRU.
	if got := cache.get("API.OPENAI.COM", "m1"); got != chatTokenParamMaxCompletionTokens {
		t.Fatalf("get(m1)=%v, want max_completion_tokens", got)
	}
	// Adding m3 evicts m2.
	cache.set("api.openai.com", "m3", chatTokenParamMaxCompletionTokens)
	if got := cache.get("api.openai.com", "m2"); got != chatTokenParamUnknown {
		t.Fatalf("get(m2)=%v, want unknown after LRU eviction", got)
	}
	if got := cache.get("api.openai.com", "m1"); got != chatTokenParamMaxCompletionTokens {
		t.Fatalf("get(m1)=%v, want max_completion_tokens", got)
	}
	// Advance past TTL.
	now = now.Add(16 * time.Minute)
	if got := cache.get("api.openai.com", "m1"); got != chatTokenParamUnknown {
		t.Fatalf("get(m1) after TTL=%v, want unknown", got)
	}
}

func TestReadProbeWithIdleTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Normal read below limit returns full body and nil error.
	data, err := readProbeWithIdleTimeout(strings.NewReader("hello world"), 64, cancel)
	if err != nil || string(data) != "hello world" {
		t.Fatalf("data=%q err=%v, want 'hello world', nil", string(data), err)
	}
	if ctx.Err() != nil {
		t.Fatalf("context canceled unexpectedly: %v", ctx.Err())
	}

	// Read capped at limit stops at limit without error.
	data, err = readProbeWithIdleTimeout(strings.NewReader("abcdefghij"), 4, cancel)
	if err != nil || string(data) != "abcd" {
		t.Fatalf("capped data=%q err=%v, want 'abcd', nil", string(data), err)
	}
}

func TestParseProviderAcceptHeader(t *testing.T) {
	tests := []struct {
		name    string
		headers []string
		want    string
		wantErr bool
	}{
		{name: "missing", want: "application/json"},
		{name: "empty", headers: []string{""}, want: "application/json"},
		{name: "json", headers: []string{"application/json"}, want: "application/json"},
		{name: "sse", headers: []string{"text/event-stream"}, want: "text/event-stream"},
		{name: "wildcard", headers: []string{"*/*"}, want: "*/*"},
		{name: "multi-value json first", headers: []string{"application/json, text/event-stream;q=0.9, */*;q=0.8"}, want: "application/json"},
		{name: "multi-value sse first", headers: []string{"text/event-stream, application/json;q=0.8, */*;q=0.1"}, want: "text/event-stream"},
		{name: "multiple headers", headers: []string{"application/json", "*/*"}, want: "application/json"},
		{name: "unsupported html", headers: []string{"text/html"}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions", nil)
			for _, h := range tc.headers {
				req.Header.Add("Accept", h)
			}
			got, err := parseProviderAcceptHeader(req)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for Accept=%v, got %q", tc.headers, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for Accept=%v: %v", tc.headers, err)
			}
			if got != tc.want {
				t.Fatalf("parseProviderAcceptHeader(%v) = %q, want %q", tc.headers, got, tc.want)
			}
		})
	}
}
