package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/controlplane"
	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
)

func TestProxiesUseConfiguredSystemNamespaceInHMACToken(t *testing.T) {
	const customNS = "custom-cp"
	secret := []byte("0123456789abcdef0123456789abcdef")

	store := NewCredentialSessionStore()
	openAISession := &credentialSession{
		key:       credentialSessionKey{namespace: "tenant-a", sandbox: "", creationID: encodedToken(1)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[openAISession.key] = openAISession

	var openAIToken string
	openAIHandler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:      secret,
		ProxyAddr:       "   ",
		SystemNamespace: " " + customNS + " ",
		Store:           store,
		SandboxState:    staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			openAIToken, _ = r.Context().Value(egressProxyTokenContextKey{}).(string)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"ok","usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatalf("NewOpenAIProxy: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/provider/openai/v1/responses", strings.NewReader(`{"model":"gpt-5","input":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderContext(req, openAISession, "sk-test")
	rec := httptest.NewRecorder()
	openAIHandler.ServeHTTP(rec, req)
	claims, err := egressgateway.VerifyToken(openAIToken, secret)
	if err != nil {
		t.Fatalf("verify openai egress token (status %d): %v", rec.Code, err)
	}
	if claims.Ns != customNS {
		t.Fatalf("openai claims.Ns = %q, want %q", claims.Ns, customNS)
	}

	anthSession := &credentialSession{
		key:       credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(2)},
		expiresAt: time.Now().Add(time.Hour),
	}
	store.byKey[anthSession.key] = anthSession

	var anthToken string
	anthHandler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret:      secret,
		SystemNamespace: customNS,
		Store:           store,
		SandboxState:    staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			anthToken, _ = r.Context().Value(egressProxyTokenContextKey{}).(string)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"content":[],"usage":{"input_tokens":1,"output_tokens":1}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatalf("NewAnthropicProxy: %v", err)
	}
	anthReq := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(`{"model":"claude-sonnet-4-5","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`))
	anthReq.Header.Set("Content-Type", "application/json")
	anthReq.Header.Set("Accept", "application/json")
	anthReq = withTestProviderContext(anthReq, anthSession, "sk-ant-test")
	anthRec := httptest.NewRecorder()
	anthHandler.ServeHTTP(anthRec, anthReq)
	anthClaims, err := egressgateway.VerifyToken(anthToken, secret)
	if err != nil {
		t.Fatalf("verify anthropic egress token (status %d): %v", anthRec.Code, err)
	}
	if anthClaims.Ns != customNS {
		t.Fatalf("anthropic claims.Ns = %q, want %q", anthClaims.Ns, customNS)
	}
}

func TestConnectorGatewayURLFollowsControlPlaneEnv(t *testing.T) {
	t.Setenv(controlplane.EnvSystemNamespace, "custom-cp")
	t.Setenv(controlplane.EnvConnectorGatewayURL, "")
	if got := connectorGatewayURL(); got != "http://buddy-connector-gateway.custom-cp.svc:8080" {
		t.Fatalf("connectorGatewayURL() = %q", got)
	}
	t.Setenv(controlplane.EnvConnectorGatewayURL, "http://rel-conn.custom-cp.svc:8080/")
	if got := connectorGatewayURL(); got != "http://rel-conn.custom-cp.svc:8080" {
		t.Fatalf("connectorGatewayURL() override = %q", got)
	}
}
