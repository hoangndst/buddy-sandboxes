package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAnthropicProxyUsesFixedOriginAndAPIKeyHeader(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{key: credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(1)}, expiresAt: time.Now().Add(time.Hour)}
	store.byKey[session.key] = session
	secret := []byte("0123456789abcdef0123456789abcdef")
	var upstream *http.Request
	handler, err := NewAnthropicProxy(AnthropicProxyConfig{HMACSecret: secret, Store: store, SandboxState: staticSandboxAuthorizer{allowed: true}, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		upstream = r
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"content":[],"usage":{"input_tokens":2,"output_tokens":3}}`))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"claude-sonnet-4-5","max_tokens":512,"messages":[{"role":"user","content":"hello"}]}`
	req := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req = withTestProviderContext(req, session, "capability-value")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if upstream == nil || upstream.URL.String() != "https://api.anthropic.com/v1/messages" {
		t.Fatalf("upstream destination=%v", upstream)
	}
	if upstream.Header.Get("x-api-key") != "capability-value" || upstream.Header.Get("Authorization") != "" || upstream.Header.Get("anthropic-version") != "2023-06-01" {
		t.Fatalf("unexpected provider auth headers: %v", upstream.Header)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if session.reservedTokens != 5 || session.inFlight != 0 {
		t.Fatalf("non-stream usage was not reconciled: reserved=%d inFlight=%d", session.reservedTokens, session.inFlight)
	}
}

func TestAnthropicProxyReconcilesCumulativeStreamingUsage(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{key: credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(1)}, expiresAt: time.Now().Add(time.Hour)}
	store.byKey[session.key] = session
	stream := strings.Join([]string{
		"event: message_start",
		`data: {"type":"message_start","message":{"usage":{"input_tokens":17,"output_tokens":1}}}`,
		"",
		"event: content_block_start",
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"Hello"}}`,
		"",
		"event: message_delta",
		`data: {"type":"message_delta","delta":{"stop_reason":null},"usage":{"output_tokens":4}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":" world"}}`,
		"",
		"event: message_delta",
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":9}}`,
		"",
		"event: message_stop",
		`data: {"type":"message_stop"}`,
		"",
	}, "\n")
	handler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret: []byte("0123456789abcdef0123456789abcdef"), Store: store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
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
	request := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath,
		strings.NewReader(`{"model":"claude-sonnet-4-5","max_tokens":512,"messages":[{"role":"user","content":"hello"}]}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", providerEventStream)
	request = withTestProviderContext(request, session, "capability-value")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != stream {
		t.Fatalf("status=%d body=%q", response.Code, response.Body.String())
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if session.reservedTokens != 26 || session.inFlight != 0 {
		t.Fatalf("stream usage = reserved %d inFlight %d, want 26 tokens and no in-flight request", session.reservedTokens, session.inFlight)
	}
}

func TestAnthropicProxyKeepsReservationForIncompleteUsageStream(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{key: credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(1)}, expiresAt: time.Now().Add(time.Hour)}
	store.byKey[session.key] = session
	stream := strings.Join([]string{
		"event: message_start",
		`data: {"type":"message_start","message":{"usage":{"input_tokens":17,"output_tokens":1}}}`,
		"",
		"event: message_delta",
		`data: {"type":"message_delta","usage":{"output_tokens":3}}`,
		"",
	}, "\n")
	const requestBody = `{"model":"claude-sonnet-4-5","max_tokens":512,"messages":[{"role":"user","content":"hello"}]}`
	handler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret: []byte("0123456789abcdef0123456789abcdef"), Store: store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{providerEventStream}}, Body: io.NopCloser(strings.NewReader(stream))}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(requestBody))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", providerEventStream)
	request = withTestProviderContext(request, session, "capability-value")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	wantReservation := int64(len(requestBody)) + 512
	if session.reservedTokens != wantReservation || session.inFlight != 0 {
		t.Fatalf("incomplete stream reservation = %d inFlight %d, want %d and no in-flight request", session.reservedTokens, session.inFlight, wantReservation)
	}
}

func TestAnthropicProxyRejectsArbitraryPathsAndQueries(t *testing.T) {
	store := NewCredentialSessionStore()
	handler, err := NewAnthropicProxy(AnthropicProxyConfig{HMACSecret: []byte("0123456789abcdef0123456789abcdef"), Store: store, SandboxState: staticSandboxAuthorizer{allowed: true}, Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected upstream request"); return nil, nil })})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{providerAnthropicMessagesPath + "?url=https://example.com", "/api/v1/provider/anthropic/v1/models"} {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{}`))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("%s status=%d, want unauthenticated request denied", target, response.Code)
		}
	}
}

func TestAnthropicProxyAllowsMediaBlocksAndToolSchemas(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{key: credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(1)}, expiresAt: time.Now().Add(time.Hour)}
	store.byKey[session.key] = session
	var upstreamCalls int
	handler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret:   []byte("0123456789abcdef0123456789abcdef"),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			// Return a response without usage (simulating an incomplete stream) so the conservative reservation is retained.
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"content":[]}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		body string
	}{
		{
			name: "image_content_block",
			body: `{"model":"claude-sonnet-4-5","max_tokens":512,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.invalid/a.png"}}]}]}`,
		},
		{
			name: "tool_schema_with_image_url_and_file",
			body: `{"model":"claude-sonnet-4-5","max_tokens":512,"messages":[{"role":"user","content":"inspect"}],"tools":[{"name":"inspect_asset","input_schema":{"type":"object","properties":{"image_url":{"type":"string"},"file":{"type":"string"}}}}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req = withTestProviderContext(req, session, "capability-value")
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

func TestAnthropicProxyValidationErrorsAndBounds(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{key: credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(1)}, expiresAt: time.Now().Add(time.Hour)}
	store.byKey[session.key] = session
	var upstreamCalls int
	handler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret:   []byte("0123456789abcdef0123456789abcdef"),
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

	oversizeBody := `{"model":"claude-sonnet-4-5","max_tokens":512,"messages":[{"role":"user","content":"` + strings.Repeat("a", anthropicRequestLimit) + `"}]}`
	cases := []struct {
		name     string
		body     string
		wantCode int
		wantMsg  string
	}{
		{
			name:     "duplicate_keys",
			body:     `{"model":"claude-sonnet-4-5","model":"claude-sonnet-4-5","max_tokens":512,"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Duplicate JSON keys are not allowed",
		},
		{
			name:     "missing_model",
			body:     `{"model":"","max_tokens":512,"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid or missing model name",
		},
		{
			name:     "invalid_model",
			body:     `{"model":"../evil/model","max_tokens":512,"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid or missing model name",
		},
		{
			name:     "zero_max_tokens",
			body:     `{"model":"claude-sonnet-4-5","max_tokens":0,"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid max_tokens value",
		},
		{
			name:     "excessive_max_tokens",
			body:     `{"model":"claude-sonnet-4-5","max_tokens":1000001,"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid max_tokens value",
		},
		{
			name:     "oversize_body",
			body:     oversizeBody,
			wantCode: http.StatusBadRequest,
			wantMsg:  "Invalid or oversized provider request body",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req = withTestProviderContext(req, session, "capability-value")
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

func TestAnthropicProxyLargeMediaAnd64KOutputTokens(t *testing.T) {
	store := NewCredentialSessionStore()
	session := &credentialSession{key: credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(1)}, expiresAt: time.Now().Add(time.Hour)}
	store.byKey[session.key] = session
	var upstreamCalls int
	handler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret:   []byte("0123456789abcdef0123456789abcdef"),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			// Return a response without usage (simulating an incomplete stream) so the conservative reservation is retained.
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"content":[]}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	largePDF := `{"model":"claude-sonnet-4-5","max_tokens":65536,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"` + strings.Repeat("A", 8<<20) + `"}}]}]}`
	req := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(largePDF))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderContext(req, session, "capability-value")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("8 MiB PDF with 65536 max_tokens status=%d, want 200, body=%s", res.Code, res.Body.String())
	}
	if upstreamCalls != 1 {
		t.Fatalf("upstreamCalls=%d, want 1", upstreamCalls)
	}
}

func TestAnthropicProxyMediaReferenceReservation(t *testing.T) {
	store := NewCredentialSessionStore(CredentialSessionLimits{
		MaxInFlight:         8,
		MaxRequestsPerMin:   60,
		MaxTokensPerSession: 100_000,
		MaxTokensPerMin:     20_000,
	})
	session := &credentialSession{key: credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(1)}, expiresAt: time.Now().Add(time.Hour)}
	store.byKey[session.key] = session
	var upstreamCalls int
	handler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret:   []byte("0123456789abcdef0123456789abcdef"),
		Store:        store,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			// Return a response without usage (simulating an incomplete stream) so the conservative reservation is retained.
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"content":[]}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Small body with remote document file_id exceeds 20k TPM (reserves 65,536).
	docReq := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath,
		strings.NewReader(`{"model":"claude-sonnet-4-5","max_tokens":128,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"file","file_id":"file_123"}}]}]}`))
	docReq.Header.Set("Content-Type", "application/json")
	docReq = withTestProviderContext(docReq, session, "capability-value")
	docRes := httptest.NewRecorder()
	handler.ServeHTTP(docRes, docReq)
	if docRes.Code != http.StatusTooManyRequests {
		t.Fatalf("document file_id status=%d, want 429, body=%s", docRes.Code, docRes.Body.String())
	}

	// Single image URL (reserves 16,384 + len(body) + 128 < 20,000) succeeds; second one exceeds 20k TPM.
	imgBody := `{"model":"claude-sonnet-4-5","max_tokens":128,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.invalid/a.png"}}]}]}`
	imgReq1 := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(imgBody))
	imgReq1.Header.Set("Content-Type", "application/json")
	imgReq1 = withTestProviderContext(imgReq1, session, "capability-value")
	imgRes1 := httptest.NewRecorder()
	handler.ServeHTTP(imgRes1, imgReq1)
	if imgRes1.Code != http.StatusOK {
		t.Fatalf("first image url status=%d, want 200, body=%s", imgRes1.Code, imgRes1.Body.String())
	}

	imgReq2 := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(imgBody))
	imgReq2.Header.Set("Content-Type", "application/json")
	imgReq2 = withTestProviderContext(imgReq2, session, "capability-value")
	imgRes2 := httptest.NewRecorder()
	handler.ServeHTTP(imgRes2, imgReq2)
	if imgRes2.Code != http.StatusTooManyRequests {
		t.Fatalf("second image url status=%d, want 429, body=%s", imgRes2.Code, imgRes2.Body.String())
	}
	if upstreamCalls != 1 {
		t.Fatalf("upstreamCalls=%d, want 1", upstreamCalls)
	}
}
