package gateway

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	xaiResponsesFixture = `{
  "id": "resp_xai_01",
  "object": "response",
  "created_at": 1741000000,
  "status": "completed",
  "model": "grok-3",
  "output": [
    {
      "type": "message",
      "id": "msg_xai_01",
      "status": "completed",
      "role": "assistant",
      "content": [
        {
          "type": "output_text",
          "text": "pong"
        }
      ]
    }
  ],
  "usage": {
    "input_tokens": 12,
    "output_tokens": 4,
    "total_tokens": 16
  }
}`

	xaiChatCompletionsFixture = `{
  "id": "chatcmpl-xai-01",
  "object": "chat.completion",
  "created": 1741000000,
  "model": "grok-3",
  "choices": [
    {
      "index": 0,
      "message": {
        "role": "assistant",
        "content": "pong"
      },
      "finish_reason": "stop"
    }
  ],
  "usage": {
    "prompt_tokens": 10,
    "completion_tokens": 3,
    "total_tokens": 13
  }
}`

	xaiResponsesSSEFixture = "event: response.completed\n" +
		`data: {"type":"response.completed","response":{"id":"resp_xai_sse","status":"completed","usage":{"input_tokens":8,"output_tokens":5,"total_tokens":13}}}` + "\n\n"
)

type namedCapabilityAuthenticatorStub struct {
	byToken map[string]credentials.Capability
}

func (s *namedCapabilityAuthenticatorStub) Authenticate(_ context.Context, token, _, _ string) (credentials.Capability, error) {
	cap, ok := s.byToken[token]
	if !ok {
		return credentials.Capability{}, http.ErrAbortHandler
	}
	return cap, nil
}

type namedProviderRecordResolverStub struct {
	records map[string]credentials.Record
}

func (s *namedProviderRecordResolverStub) HasForSandbox(_ context.Context, _, service, _, targetKey string) (bool, error) {
	_, ok := s.records[service+"/"+targetKey]
	return ok, nil
}

func (s *namedProviderRecordResolverStub) GetForSandbox(ctx context.Context, userID, service, sandbox, targetKey string) (string, error) {
	rec, err := s.GetRecordForSandbox(ctx, userID, service, sandbox, targetKey)
	if err != nil {
		return "", err
	}
	return rec.Key, nil
}

func (s *namedProviderRecordResolverStub) GetRecordForSandbox(_ context.Context, _, service, _, targetKey string) (credentials.Record, error) {
	rec, ok := s.records[service+"/"+targetKey]
	if !ok {
		return credentials.Record{}, http.ErrAbortHandler
	}
	return rec, nil
}

func (s *namedProviderRecordResolverStub) GetByIDInNamespace(_ context.Context, id, _, _, _ string) (credentials.Metadata, error) {
	switch id {
	case "cred_xai_1":
		return credentials.Metadata{ID: id, Service: credentials.ServiceOpenAI, Name: "xai"}, nil
	case "cred_ant_1":
		return credentials.Metadata{ID: id, Service: credentials.ServiceAnthropic, Name: "primary"}, nil
	default:
		return credentials.Metadata{}, http.ErrAbortHandler
	}
}

type recordingCapabilityLifecycleStub struct {
	issuedCredentialID  string
	issuedCredentialKey string
}

func (s *recordingCapabilityLifecycleStub) IssuePending(_ context.Context, _, _, _, _, _, credentialKey string, _ time.Time, _ []string) (string, []byte, error) {
	s.issuedCredentialKey = credentialKey
	return "cap-token-" + credentialKey, []byte("hash-" + credentialKey), nil
}

func (s *recordingCapabilityLifecycleStub) IssuePendingWithCredentialID(_ context.Context, _, _, _, _, _, credentialID, credentialKey string, _ time.Time, _ []string, _, _ string) (string, []byte, error) {
	s.issuedCredentialID = credentialID
	s.issuedCredentialKey = credentialKey
	return "cap-token-" + credentialID, []byte("hash-" + credentialID), nil
}

func (s *recordingCapabilityLifecycleStub) Activate(context.Context, []byte, string) error {
	return nil
}

func (s *recordingCapabilityLifecycleStub) Revoke(context.Context, []byte) error {
	return nil
}

func (s *recordingCapabilityLifecycleStub) RevokeSandbox(context.Context, string, string, string) error {
	return nil
}

func TestBuildProviderBindingThreadsCredentialKey(t *testing.T) {
	creds := &namedProviderRecordResolverStub{
		records: map[string]credentials.Record{
			"openai/xai": {
				Key:          "xai-secret",
				BaseURL:      "https://api.x.ai/v1",
				DefaultModel: "grok-3",
				AuthType:     "bearer",
			},
		},
	}
	caps := &recordingCapabilityLifecycleStub{}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "work", Namespace: "default"},
	}

	hash, err := BuildProviderBinding(t.Context(), creds, caps, ProviderBindingParams{
		UserID:        "usr-1",
		Namespace:     "default",
		SandboxName:   "work",
		CreationID:    "cid-1",
		Provider:      credentials.ServiceOpenAI,
		CredentialKey: "xai",
	}, sbx)
	if err != nil {
		t.Fatalf("BuildProviderBinding: %v", err)
	}
	if string(hash) != "hash-xai" {
		t.Fatalf("hash = %q, want hash-xai", string(hash))
	}
	if caps.issuedCredentialKey != "xai" {
		t.Fatalf("issuedCredentialKey = %q, want xai", caps.issuedCredentialKey)
	}
	var gotModel string
	for _, env := range sbx.Spec.Env {
		if env.Name == "OPENAI_MODEL" {
			gotModel = env.Value
		}
	}
	if gotModel != "grok-3" {
		t.Fatalf("OPENAI_MODEL = %q, want grok-3", gotModel)
	}
}

type idAwareProviderRecordResolverStub struct {
	namedProviderRecordResolverStub
	byID map[string]credentials.Metadata
}

func (s *idAwareProviderRecordResolverStub) GetByIDInNamespace(_ context.Context, id, _, _, _ string) (credentials.Metadata, error) {
	meta, ok := s.byID[id]
	if !ok {
		return credentials.Metadata{}, fmt.Errorf("not found")
	}
	return meta, nil
}

func TestBuildProviderBindingCredentialIDOnlyAndDefaultModel(t *testing.T) {
	creds := &idAwareProviderRecordResolverStub{
		namedProviderRecordResolverStub: namedProviderRecordResolverStub{
			records: map[string]credentials.Record{
				"openai/shared": {
					Key:          "user-secret",
					DefaultModel: "gpt-4o-mini",
				},
			},
		},
		byID: map[string]credentials.Metadata{
			"cred-ns-1": {
				ID:           "cred-ns-1",
				Service:      credentials.ServiceOpenAI,
				Name:         "shared",
				Scope:        credentials.ScopeNamespace,
				Namespace:    "default",
				DefaultModel: "gpt-4.1",
			},
		},
	}
	caps := &recordingCapabilityLifecycleStub{}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "work", Namespace: "default"},
	}

	hash, err := BuildProviderBinding(t.Context(), creds, caps, ProviderBindingParams{
		UserID:       "usr-1",
		Namespace:    "default",
		SandboxName:  "work",
		CreationID:   "cid-1",
		CredentialID: "cred-ns-1",
	}, sbx)
	if err != nil {
		t.Fatalf("BuildProviderBinding with credentialId only: %v", err)
	}
	if len(hash) == 0 || !sbx.Spec.Network.AllowAPIBroker {
		t.Fatalf("expected capability hash and broker network enabled, got hash=%v allowBroker=%v", hash, sbx.Spec.Network.AllowAPIBroker)
	}
	if caps.issuedCredentialID != "cred-ns-1" {
		t.Fatalf("issuedCredentialID = %q, want cred-ns-1", caps.issuedCredentialID)
	}
	var gotModel string
	for _, env := range sbx.Spec.Env {
		if env.Name == "OPENAI_MODEL" {
			gotModel = env.Value
		}
	}
	if gotModel != "gpt-4.1" {
		t.Fatalf("OPENAI_MODEL = %q, want gpt-4.1 from selected credentialId", gotModel)
	}

	if _, err := BuildProviderBinding(t.Context(), creds, caps, ProviderBindingParams{
		UserID:       "usr-1",
		Namespace:    "default",
		SandboxName:  "work",
		CreationID:   "cid-2",
		CredentialID: "missing-id",
	}, &sandboxesv1alpha1.Sandbox{}); err == nil {
		t.Fatal("expected error for unknown credentialId when provider is omitted")
	}
}

func TestXAICompatibilityWithRecordedFixtures(t *testing.T) {
	sessionStore := NewCredentialSessionStore()
	caps := &namedCapabilityAuthenticatorStub{
		byToken: map[string]credentials.Capability{
			"cap-default": {
				UserID: "usr-1", Namespace: "default", SandboxName: "work", CreationID: "cid-1",
				Service: credentials.ServiceOpenAI, CredentialKey: "", ExpiresAt: time.Now().Add(time.Hour),
			},
			"cap-xai": {
				UserID: "usr-1", Namespace: "default", SandboxName: "work", CreationID: "cid-1",
				Service: credentials.ServiceOpenAI, CredentialKey: "xai", ExpiresAt: time.Now().Add(time.Hour),
			},
		},
	}
	records := &namedProviderRecordResolverStub{
		records: map[string]credentials.Record{
			"openai/": {
				Key:          "sk-openai-default",
				DefaultModel: "gpt-4o",
			},
			"openai/xai": {
				Key:          "xai-test-key",
				BaseURL:      "https://api.x.ai/v1",
				DefaultModel: "grok-3",
				AuthType:     "bearer",
			},
		},
	}

	var captured []struct {
		url  string
		auth string
		body string
	}
	proxy, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte("x"), 32),
		Store:        sessionStore,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rawBody, _ := io.ReadAll(r.Body)
			captured = append(captured, struct {
				url  string
				auth string
				body string
			}{
				url:  r.URL.String(),
				auth: r.Header.Get("Authorization"),
				body: string(rawBody),
			})
			switch r.URL.Path {
			case "/v1/responses":
				if r.Header.Get("Accept") == providerEventStream {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{providerEventStream}},
						Body:       io.NopCloser(strings.NewReader(xaiResponsesSSEFixture)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(xaiResponsesFixture)),
				}, nil
			case "/v1/chat/completions":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(xaiChatCompletionsFixture)),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(`{"error":"not found"}`)),
				}, nil
			}
		}),
	})
	if err != nil {
		t.Fatalf("NewOpenAIProxy: %v", err)
	}

	handler := sessionStore.authenticateCapability(proxy, caps, records, staticSandboxAuthorizer{allowed: true})

	// 1. xAI /v1/responses with omitted model -> injects grok-3 and routes to https://api.x.ai/v1/responses
	req1 := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(`{"input":"ping"}`))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("Authorization", "Bearer cap-xai")
	res1 := httptest.NewRecorder()
	handler.ServeHTTP(res1, req1)
	if res1.Code != http.StatusOK {
		t.Fatalf("xAI responses status=%d body=%s", res1.Code, res1.Body.String())
	}

	// 2. xAI /v1/chat/completions -> routes to https://api.x.ai/v1/chat/completions
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/chat/completions", strings.NewReader(`{"model":"grok-3","messages":[{"role":"user","content":"ping"}]}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Authorization", "Bearer cap-xai")
	res2 := httptest.NewRecorder()
	handler.ServeHTTP(res2, req2)
	if res2.Code != http.StatusOK {
		t.Fatalf("xAI chat/completions status=%d body=%s", res2.Code, res2.Body.String())
	}

	// 3. xAI /v1/responses SSE stream
	req3 := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(`{"model":"grok-3","input":"ping","stream":true}`))
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set("Accept", providerEventStream)
	req3.Header.Set("Authorization", "Bearer cap-xai")
	res3 := httptest.NewRecorder()
	handler.ServeHTTP(res3, req3)
	if res3.Code != http.StatusOK || !strings.Contains(res3.Body.String(), "resp_xai_sse") {
		t.Fatalf("xAI SSE status=%d body=%s", res3.Code, res3.Body.String())
	}

	// 4. Default OpenAI capability routes to api.openai.com with default key
	req4 := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(`{"input":"ping"}`))
	req4.Header.Set("Content-Type", "application/json")
	req4.Header.Set("Authorization", "Bearer cap-default")
	res4 := httptest.NewRecorder()
	handler.ServeHTTP(res4, req4)
	if res4.Code != http.StatusOK {
		t.Fatalf("default openai status=%d body=%s", res4.Code, res4.Body.String())
	}

	if len(captured) != 4 {
		t.Fatalf("captured %d upstream calls, want 4", len(captured))
	}
	const wantXAIAuth = "Bearer xai-test-key"
	if captured[0].url != "https://api.x.ai/v1/responses" || captured[0].auth != wantXAIAuth || !strings.Contains(captured[0].body, `"grok-3"`) {
		t.Fatalf("call 0 = %+v", captured[0])
	}
	if captured[1].url != "https://api.x.ai/v1/chat/completions" || captured[1].auth != wantXAIAuth {
		t.Fatalf("call 1 = %+v", captured[1])
	}
	if captured[2].url != "https://api.x.ai/v1/responses" || captured[2].auth != wantXAIAuth {
		t.Fatalf("call 2 = %+v", captured[2])
	}
	if captured[3].url != "https://api.openai.com/v1/responses" || captured[3].auth != "Bearer sk-openai-default" || !strings.Contains(captured[3].body, `"gpt-4o"`) {
		t.Fatalf("call 3 = %+v", captured[3])
	}
}

func TestXAILiveIntegrationProbe(t *testing.T) {
	apiKey := os.Getenv("BUDDY_TEST_XAI_KEY")
	if apiKey == "" {
		t.Skip("BUDDY_TEST_XAI_KEY is not set")
	}
	sessionStore := NewCredentialSessionStore()
	caps := &namedCapabilityAuthenticatorStub{
		byToken: map[string]credentials.Capability{
			"cap-xai-live": {
				UserID: "usr-live", Namespace: "default", SandboxName: "work", CreationID: "cid-live",
				Service: credentials.ServiceOpenAI, CredentialKey: "xai", ExpiresAt: time.Now().Add(time.Hour),
			},
		},
	}
	records := &namedProviderRecordResolverStub{
		records: map[string]credentials.Record{
			"openai/xai": {
				Key:          apiKey,
				BaseURL:      "https://api.x.ai/v1",
				DefaultModel: "grok-3-mini",
				AuthType:     "bearer",
			},
		},
	}
	proxy, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   bytes.Repeat([]byte("l"), 32),
		Store:        sessionStore,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport:    http.DefaultTransport,
	})
	if err != nil {
		t.Fatalf("NewOpenAIProxy: %v", err)
	}
	handler := sessionStore.authenticateCapability(proxy, caps, records, staticSandboxAuthorizer{allowed: true})
	req := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(`{"model":"grok-3-mini","input":"Reply with ok"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer cap-xai-live")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("live xAI responses probe failed: status=%d body=%s", res.Code, res.Body.String())
	}
}

func TestCreateSandboxHandlerThreadsCredentialKey(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	creds := &namedProviderRecordResolverStub{
		records: map[string]credentials.Record{
			"openai/xai": {
				Key:          "xai-secret",
				BaseURL:      "https://api.x.ai/v1",
				DefaultModel: "grok-3",
				AuthType:     "bearer",
			},
		},
	}
	caps := &recordingCapabilityLifecycleStub{}
	h := NewHandlers(k8sClient, nil, nil)
	h.SetProviderServices(creds, caps)

	body := `{"name":"xai-box","creationID":"MDEyMzQ1Njc4OWFiY2RlZg","provider":"openai","credentialId":"cred_xai_1","image":"alpine:latest"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(WithTenantNamespace(WithPrincipal(req.Context(), identity.Principal{
		ID: "usr-1", Namespace: "default", Role: identity.RoleUser,
	}), "default"))
	res := httptest.NewRecorder()
	h.CreateSandboxHandler(res, req)
	if res.Code != http.StatusCreated {
		t.Fatalf("CreateSandboxHandler status=%d body=%s", res.Code, res.Body.String())
	}
	if caps.issuedCredentialKey != "xai" {
		t.Fatalf("issuedCredentialKey = %q, want xai", caps.issuedCredentialKey)
	}

	// Reject provider without credentialId
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes", strings.NewReader(`{"name":"bad-box","provider":"openai","image":"alpine:latest"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badReq = badReq.WithContext(WithTenantNamespace(WithPrincipal(badReq.Context(), identity.Principal{
		ID: "usr-1", Namespace: "default", Role: identity.RoleUser,
	}), "default"))
	badRes := httptest.NewRecorder()
	h.CreateSandboxHandler(badRes, badReq)
	if badRes.Code != http.StatusBadRequest {
		t.Fatalf("bad CreateSandboxHandler status=%d, want 400", badRes.Code)
	}
}
