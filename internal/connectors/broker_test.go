package connectors

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type fakeAuth struct {
	cap Capability
	err error
}

func (f fakeAuth) AuthenticateToken(context.Context, string) (Capability, error) {
	return f.cap, f.err
}

type fakeResolver struct {
	conn    Connector
	binding Binding
	err     error
}

func (f fakeResolver) ResolveConnectorAndBinding(context.Context, string, string, Capability) (Connector, Binding, error) {
	return f.conn, f.binding, f.err
}

type fakeSecrets struct {
	secret CredentialSecret
	err    error
}

func (f fakeSecrets) ResolveSecret(context.Context, string, string) (CredentialSecret, error) {
	return f.secret, f.err
}

type fakeAudit struct {
	mu     sync.Mutex
	events []AuditEvent
	err    error
}

func (f *fakeAudit) WriteAuditEvent(_ context.Context, ev AuditEvent) error {
	if f.err != nil {
		return f.err
	}
	f.mu.Lock()
	f.events = append(f.events, ev)
	f.mu.Unlock()
	return nil
}

func (f *fakeAudit) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.events)
}

func TestKeySetAADCrossTenantFailure(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(keyFile, []byte(`{"1":"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY="}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ks, err := credentials.LoadKeySet(keyFile, 1)
	if err != nil {
		t.Fatal(err)
	}
	ct, ver, err := ks.EncryptWithAAD([]byte("super-secret"), BuildAAD("ns-a", "cred-1"))
	if err != nil {
		t.Fatal(err)
	}
	pt, err := ks.DecryptWithAAD(ver, ct, BuildAAD("ns-a", "cred-1"))
	if err != nil || string(pt) != "super-secret" {
		t.Fatalf("expected decrypt success, got %q err=%v", pt, err)
	}
	if _, err := ks.DecryptWithAAD(ver, ct, BuildAAD("ns-b", "cred-1")); err == nil {
		t.Fatalf("expected cross-namespace AAD decrypt failure")
	}
	if _, err := ks.DecryptWithAAD(ver, ct, BuildAAD("ns-a", "cred-2")); err == nil {
		t.Fatalf("expected cross-credential AAD decrypt failure")
	}
}

func TestBrokerHeaderAllowlistHostAndRedirectBlocking(t *testing.T) {
	var seenReq *http.Request
	audit := &fakeAudit{}
	broker := NewBroker(BrokerConfig{
		Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1", ExecutionID: "exec1"}},
		Resolver: fakeResolver{
			conn: Connector{
				ID:           "c1",
				Namespace:    "ns1",
				Slug:         "github",
				UpstreamURL:  "https://api.github.com/v3",
				CredentialID: "cred1",
				Enabled:      true,
				Rules:        []Rule{{Methods: []string{"GET"}, PathPattern: "/repos/**", Effect: EffectAllow}},
			},
			binding: Binding{
				ID:          "b1",
				Namespace:   "ns1",
				ConnectorID: "c1",
				Enabled:     true,
				Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/repos/**", Effect: EffectAllow}},
			},
		},
		Secrets: fakeSecrets{secret: CredentialSecret{AuthType: AuthBearer, Value: "ghp_secret_123"}},
		Audit:   audit,
		TransportFactory: func(string) http.RoundTripper {
			return roundTripFunc(func(r *http.Request) (*http.Response, error) {
				seenReq = r
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://evil.example.com"}},
					Body:       io.NopCloser(strings.NewReader("redirect")),
				}, nil
			})
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/c/github/repos/org/r?raw=1&keep=2", nil)
	req.RequestURI = "/c/github/repos/org/r?raw=1&keep=2"
	req.Header.Set("Authorization", "Bearer cap-token")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Request-Id", "req-9")
	req.Header.Set("X-Evil-Header", "drop-me")
	req.Header.Set("Cookie", "session=drop-me")
	req.Host = "internal.broker.local"

	rec := httptest.NewRecorder()
	broker.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect returned unfollowed, got %d body=%s", rec.Code, rec.Body.String())
	}
	if seenReq == nil {
		t.Fatal("upstream request was not invoked")
	}
	if seenReq.Host != "api.github.com" {
		t.Fatalf("expected req.Host api.github.com, got %q", seenReq.Host)
	}
	if seenReq.URL.String() != "https://api.github.com/v3/repos/org/r?raw=1&keep=2" {
		t.Fatalf("unexpected upstream URL: %s", seenReq.URL.String())
	}
	if seenReq.Header.Get("Authorization") != "Bearer ghp_secret_123" {
		t.Fatalf("expected injected bearer token")
	}
	if seenReq.Header.Get("Accept") != "application/json" || seenReq.Header.Get("X-Request-Id") != "req-9" {
		t.Fatalf("expected allowlisted headers preserved")
	}
	if seenReq.Header.Get("X-Evil-Header") != "" || seenReq.Header.Get("Cookie") != "" {
		t.Fatalf("expected non-allowlisted headers stripped")
	}
	if audit.count() != 1 {
		t.Fatalf("expected 1 audit event, got %d", audit.count())
	}
}

func TestBrokerStatusSemantics(t *testing.T) {
	t.Run("duplicate Content-Length returns 400", func(t *testing.T) {
		broker := NewBroker(BrokerConfig{Audit: &fakeAudit{}})
		req := httptest.NewRequest(http.MethodPost, "/c/github/repos/a", nil)
		req.Header.Add("Content-Length", "1")
		req.Header.Add("Content-Length", "2")
		rec := httptest.NewRecorder()
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("got %d, want 400", rec.Code)
		}
	})

	t.Run("401 does not write DB audit row", func(t *testing.T) {
		audit := &fakeAudit{}
		broker := NewBroker(BrokerConfig{
			Authenticator: fakeAuth{err: ErrUnauthorized},
			Audit:         audit,
		})
		req := httptest.NewRequest(http.MethodGet, "/c/github/repos/a", nil)
		req.RequestURI = "/c/github/repos/a"
		rec := httptest.NewRecorder()
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("got %d, want 401", rec.Code)
		}
		if audit.count() != 0 {
			t.Fatalf("expected 0 audit events on 401, got %d", audit.count())
		}
	})

	t.Run("403 uniform body on denied policy", func(t *testing.T) {
		audit := &fakeAudit{}
		broker := NewBroker(BrokerConfig{
			Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
			Resolver: fakeResolver{
				conn:    Connector{ID: "c1", Enabled: true, Rules: []Rule{}},
				binding: Binding{ID: "b1", Enabled: true, Rules: []Rule{}},
			},
			Audit: audit,
		})
		req := httptest.NewRequest(http.MethodGet, "/c/github/repos/a", nil)
		req.RequestURI = "/c/github/repos/a"
		rec := httptest.NewRecorder()
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("got %d, want 403", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `"connector access denied"`) {
			t.Fatalf("unexpected 403 body: %s", rec.Body.String())
		}
		if audit.count() != 1 {
			t.Fatalf("expected 1 audit event on 403, got %d", audit.count())
		}
	})

	t.Run("429 on rate limit exceeded", func(t *testing.T) {
		audit := &fakeAudit{}
		broker := NewBroker(BrokerConfig{
			Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1", ExecutionID: "exec1"}},
			Resolver: fakeResolver{
				conn: Connector{
					ID:           "c1",
					Enabled:      true,
					UpstreamURL:  "https://api.github.com",
					RateLimitRPS: 1,
					Rules:        []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
				},
				binding: Binding{
					ID:      "b1",
					Enabled: true,
					Rules:   []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
				},
			},
			Audit: audit,
			TransportFactory: func(string) http.RoundTripper {
				return roundTripFunc(func(*http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader("ok")),
					}, nil
				})
			},
		})
		const pingPath = "/c/github/ping"
		req1 := httptest.NewRequest(http.MethodGet, pingPath, nil)
		req1.RequestURI = pingPath
		rec1 := httptest.NewRecorder()
		broker.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusOK {
			t.Fatalf("first request got %d, want 200", rec1.Code)
		}

		req2 := httptest.NewRequest(http.MethodGet, pingPath, nil)
		req2.RequestURI = pingPath
		rec2 := httptest.NewRecorder()
		broker.ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusTooManyRequests {
			t.Fatalf("second request got %d, want 429", rec2.Code)
		}
	})

	t.Run("503 fail-closed when audit write fails", func(t *testing.T) {
		const pingPath = "/c/github/ping"
		broker := NewBroker(BrokerConfig{
			Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
			Resolver: fakeResolver{
				conn: Connector{
					ID:          "c1",
					Enabled:     true,
					UpstreamURL: "https://api.github.com",
					Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
				},
				binding: Binding{
					ID:      "b1",
					Enabled: true,
					Rules:   []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
				},
			},
			Audit: &fakeAudit{err: errors.New("db down")},
			TransportFactory: func(string) http.RoundTripper {
				return roundTripFunc(func(*http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader("secret-data")),
					}, nil
				})
			},
		})
		req := httptest.NewRequest(http.MethodGet, pingPath, nil)
		req.RequestURI = pingPath
		rec := httptest.NewRecorder()
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d, want 503", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "secret-data") {
			t.Fatalf("response body leaked despite audit failure")
		}
	})
}

func TestBrokerStreamingResponseCap(t *testing.T) {
	largeBody := bytes.Repeat([]byte("a"), MaxResponseBodyBytes+1024)
	broker := NewBroker(BrokerConfig{
		Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
		Resolver: fakeResolver{
			conn: Connector{
				ID:          "c1",
				Enabled:     true,
				UpstreamURL: "https://api.github.com",
				Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
			},
			binding: Binding{
				ID:      "b1",
				Enabled: true,
				Rules:   []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
			},
		},
		Audit: &fakeAudit{},
		TransportFactory: func(string) http.RoundTripper {
			return roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(bytes.NewReader(largeBody)),
				}, nil
			})
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/c/github/blob", nil)
	req.RequestURI = "/c/github/blob"
	rec := httptest.NewRecorder()
	broker.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200", rec.Code)
	}
	if int64(rec.Body.Len()) != MaxResponseBodyBytes {
		t.Fatalf("got %d bytes, want %d bytes cap", rec.Body.Len(), MaxResponseBodyBytes)
	}
}

func TestScrubSecrets(t *testing.T) {
	got := ScrubSecrets("upstream failed with token tok_abc123 and tok_xyz", []string{"tok_abc123", "", "tok_xyz"})
	if strings.Contains(got, "tok_abc123") || strings.Contains(got, "tok_xyz") {
		t.Fatalf("secret leaked in %q", got)
	}
	if !strings.Contains(got, scrubbedMarker) {
		t.Fatalf("expected redaction marker in %q", got)
	}
}

type capturingResolver struct {
	gotCap  Capability
	conn    Connector
	binding Binding
}

func (c *capturingResolver) ResolveConnectorAndBinding(_ context.Context, _, _ string, capRow Capability) (Connector, Binding, error) {
	c.gotCap = capRow
	return c.conn, c.binding, nil
}

func TestBrokerForwardsFullCapabilityToAuthorizerAndResolver(t *testing.T) {
	wantCap := Capability{
		ID:           "cap_full",
		Namespace:    "ns1",
		SandboxName:  "sb-1",
		SandboxUID:   "uid-123",
		CreationID:   "creat-456",
		TaskID:       "task-1",
		ExecutionID:  "exec-1",
		AgentID:      "agent-1",
		ThreadID:     "thread-1",
		State:        StateActive,
		ConnectorIDs: []string{"conn_1", "conn_2"},
	}
	var allowedCap Capability
	resolver := &capturingResolver{
		conn: Connector{
			ID:          "conn_1",
			Namespace:   "ns1",
			Slug:        "github",
			UpstreamURL: "https://api.github.com",
			Enabled:     true,
			Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
		},
		binding: Binding{
			ID:          "bind_1",
			Namespace:   "ns1",
			ConnectorID: "conn_1",
			Enabled:     true,
			Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
		},
	}

	broker := NewBroker(BrokerConfig{
		Authenticator: fakeAuth{cap: wantCap},
		AllowsSandbox: func(_ context.Context, capRow Capability) bool {
			allowedCap = capRow
			return true
		},
		Resolver: resolver,
		Audit:    &fakeAudit{},
		TransportFactory: func(string) http.RoundTripper {
			return roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("ok")),
				}, nil
			})
		},
	})

	req := httptest.NewRequest(http.MethodGet, "/c/github/repos/org/r", nil)
	req.RequestURI = "/c/github/repos/org/r"
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	broker.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 body=%s", rec.Code, rec.Body.String())
	}

	for _, tc := range []struct {
		name string
		got  Capability
	}{
		{"AllowsSandbox", allowedCap},
		{"Resolver", resolver.gotCap},
	} {
		if len(tc.got.ConnectorIDs) != 2 || tc.got.ConnectorIDs[0] != "conn_1" || tc.got.ConnectorIDs[1] != "conn_2" {
			t.Errorf("%s ConnectorIDs = %v, want %v", tc.name, tc.got.ConnectorIDs, wantCap.ConnectorIDs)
		}
		if tc.got.AgentID != wantCap.AgentID || tc.got.ThreadID != wantCap.ThreadID {
			t.Errorf("%s AgentID/ThreadID = (%q, %q), want (%q, %q)", tc.name, tc.got.AgentID, tc.got.ThreadID, wantCap.AgentID, wantCap.ThreadID)
		}
		if tc.got.SandboxUID != wantCap.SandboxUID || tc.got.CreationID != wantCap.CreationID || tc.got.State != wantCap.State {
			t.Errorf("%s SandboxUID/CreationID/State = (%q, %q, %q), want (%q, %q, %q)", tc.name, tc.got.SandboxUID, tc.got.CreationID, tc.got.State, wantCap.SandboxUID, wantCap.CreationID, wantCap.State)
		}
	}
}

func TestBrokerLimiterPrunesIdleAndCapsEntries(t *testing.T) {
	b := NewBroker(BrokerConfig{})
	base := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	if !b.allowRate("exec-old", 10, base) {
		t.Fatal("expected initial request to pass")
	}
	if !b.allowRate("exec-new", 10, base.Add(defaultLimiterIdleTTL+time.Second)) {
		t.Fatal("expected new key request to pass")
	}
	b.limiterMu.Lock()
	if _, exists := b.limiters["exec-old"]; exists {
		b.limiterMu.Unlock()
		t.Fatal("expected idle limiter exec-old to be pruned")
	}
	b.limiterMu.Unlock()

	now := base.Add(defaultLimiterIdleTTL + 2*time.Second)
	for i := range maxLimiterEntries + 25 {
		_ = b.allowRate("k-"+string(rune(i/100))+"-"+time.Duration(i).String(), 10, now.Add(time.Duration(i)*time.Millisecond))
	}
	b.limiterMu.Lock()
	gotLen := len(b.limiters)
	b.limiterMu.Unlock()
	if gotLen > maxLimiterEntries {
		t.Fatalf("limiters len=%d exceeds maxLimiterEntries=%d", gotLen, maxLimiterEntries)
	}
}

func TestAppendQueryParamStripsCallerSuppliedSecret(t *testing.T) {
	got := appendQueryParam("https://api.example.com/v1/items?api_key=evil&foo=bar&api%5Fkey=evil2", "api_key", "real-secret")
	want := "https://api.example.com/v1/items?foo=bar&api_key=real-secret"
	if got != want {
		t.Fatalf("appendQueryParam = %q, want %q", got, want)
	}

	gotNoQuery := appendQueryParam("https://api.example.com/v1/items", "api_key", "real-secret")
	if gotNoQuery != "https://api.example.com/v1/items?api_key=real-secret" {
		t.Fatalf("appendQueryParam(no query) = %q", gotNoQuery)
	}
}

func TestBrokerPathTokenForwardingAndScrubbing(t *testing.T) {
	const (
		rawSecret         = "123456:ABC-DEF_ghi/jkl"
		tgSendMessagePath = "/c/telegram/sendMessage"
	)
	escapedSecret := url.PathEscape(rawSecret)

	t.Run("forwards escaped token and keeps AuditEvent.Path clean", func(t *testing.T) {
		var seenURL string
		audit := &fakeAudit{}
		broker := NewBroker(BrokerConfig{
			Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1", ExecutionID: "exec1"}},
			Resolver: fakeResolver{
				conn: Connector{
					ID:           "c_tg",
					Namespace:    "ns1",
					Slug:         "telegram",
					UpstreamURL:  "https://api.telegram.org/bot{token}",
					CredentialID: "cred_tg",
					Enabled:      true,
					Rules:        []Rule{{Methods: []string{"POST"}, PathPattern: "/sendMessage", Effect: EffectAllow}},
				},
				binding: Binding{
					ID:          "b_tg",
					Namespace:   "ns1",
					ConnectorID: "c_tg",
					Enabled:     true,
					Rules:       []Rule{{Methods: []string{"POST"}, PathPattern: "/sendMessage", Effect: EffectAllow}},
				},
			},
			Secrets: fakeSecrets{secret: CredentialSecret{AuthType: AuthPathToken, Value: rawSecret}},
			Audit:   audit,
			TransportFactory: func(string) http.RoundTripper {
				return roundTripFunc(func(r *http.Request) (*http.Response, error) {
					seenURL = r.URL.String()
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"ok":true}`)),
					}, nil
				})
			},
		})

		req := httptest.NewRequest(http.MethodPost, tgSendMessagePath, strings.NewReader(`{"chat_id":"1","text":"hi"}`))
		req.RequestURI = tgSendMessagePath
		req.Header.Set("Authorization", "Bearer cap-token")
		rec := httptest.NewRecorder()
		broker.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d body=%s", rec.Code, rec.Body.String())
		}
		wantURL := "https://api.telegram.org/bot" + escapedSecret + "/sendMessage"
		if seenURL != wantURL {
			t.Fatalf("outbound URL = %q, want %q", seenURL, wantURL)
		}
		if audit.count() != 1 {
			t.Fatalf("expected 1 audit event, got %d", audit.count())
		}
		ev := audit.events[0]
		if ev.Path != "/sendMessage" || strings.Contains(ev.Path, rawSecret) || strings.Contains(ev.Path, escapedSecret) || strings.Contains(ev.Path, PathTokenPlaceholder) {
			t.Fatalf("audit event path leaked or mutated: %q", ev.Path)
		}
	})

	t.Run("scrubs raw and escaped token from *url.Error and logs", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		audit := &fakeAudit{}
		broker := NewBroker(BrokerConfig{
			Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
			Resolver: fakeResolver{
				conn: Connector{
					ID:           "c_tg",
					Namespace:    "ns1",
					Slug:         "telegram",
					UpstreamURL:  "https://api.telegram.org/bot{token}",
					CredentialID: "cred_tg",
					Enabled:      true,
					Rules:        []Rule{{Methods: []string{"POST"}, PathPattern: "/sendMessage", Effect: EffectAllow}},
				},
				binding: Binding{
					ID:          "b_tg",
					Namespace:   "ns1",
					ConnectorID: "c_tg",
					Enabled:     true,
					Rules:       []Rule{{Methods: []string{"POST"}, PathPattern: "/sendMessage", Effect: EffectAllow}},
				},
			},
			Secrets: fakeSecrets{secret: CredentialSecret{AuthType: AuthPathToken, Value: rawSecret}},
			Audit:   audit,
			Logger:  logger,
			TransportFactory: func(string) http.RoundTripper {
				return roundTripFunc(func(r *http.Request) (*http.Response, error) {
					return nil, &url.Error{
						Op:  "Post",
						URL: r.URL.String(),
						Err: errors.New("dial failed for raw=" + rawSecret + " esc=" + escapedSecret),
					}
				})
			},
		})

		req := httptest.NewRequest(http.MethodPost, tgSendMessagePath, nil)
		req.RequestURI = tgSendMessagePath
		rec := httptest.NewRecorder()
		broker.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadGateway {
			t.Fatalf("got %d, want 502", rec.Code)
		}
		if strings.Contains(rec.Body.String(), rawSecret) || strings.Contains(rec.Body.String(), escapedSecret) {
			t.Fatalf("response leaked secret: %s", rec.Body.String())
		}
		logs := logBuf.String()
		if strings.Contains(logs, rawSecret) || strings.Contains(logs, escapedSecret) {
			t.Fatalf("logs leaked secret: %s", logs)
		}
		if !strings.Contains(logs, scrubbedMarker) {
			t.Fatalf("expected redaction marker in logs: %s", logs)
		}
	})

	t.Run("scrubs raw and escaped token from upstream 4xx/5xx bodies", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			authType   string
			upURL      string
			queryParam string
			status     int
		}{
			{"path_token 404", AuthPathToken, "https://api.telegram.org/bot{token}", "", http.StatusNotFound},
			{"path_token 500", AuthPathToken, "https://api.telegram.org/bot{token}", "", http.StatusInternalServerError},
			{"query 401", AuthQuery, "https://api.example.com", "api_key", http.StatusUnauthorized},
		} {
			t.Run(tc.name, func(t *testing.T) {
				broker := NewBroker(BrokerConfig{
					Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
					Resolver: fakeResolver{
						conn: Connector{
							ID:           "c1",
							Namespace:    "ns1",
							Slug:         "svc",
							UpstreamURL:  tc.upURL,
							CredentialID: "cred1",
							Enabled:      true,
							Rules:        []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
						},
						binding: Binding{
							ID:          "b1",
							Namespace:   "ns1",
							ConnectorID: "c1",
							Enabled:     true,
							Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
						},
					},
					Secrets: fakeSecrets{secret: CredentialSecret{AuthType: tc.authType, QueryParam: tc.queryParam, Value: rawSecret}},
					Audit:   &fakeAudit{},
					TransportFactory: func(string) http.RoundTripper {
						return roundTripFunc(func(*http.Request) (*http.Response, error) {
							body := `{"error":"bad url raw=` + rawSecret + ` path=` + escapedSecret + ` query=` + url.QueryEscape(rawSecret) + `"}`
							return &http.Response{
								StatusCode: tc.status,
								Header:     http.Header{"Content-Type": []string{"application/json"}, "Content-Length": []string{"999"}},
								Body:       io.NopCloser(strings.NewReader(body)),
							}, nil
						})
					},
				})

				req := httptest.NewRequest(http.MethodGet, "/c/svc/check", nil)
				req.RequestURI = "/c/svc/check"
				rec := httptest.NewRecorder()
				broker.ServeHTTP(rec, req)

				if rec.Code != tc.status {
					t.Fatalf("got %d, want %d", rec.Code, tc.status)
				}
				respBody := rec.Body.String()
				if strings.Contains(respBody, rawSecret) || strings.Contains(respBody, escapedSecret) || strings.Contains(respBody, url.QueryEscape(rawSecret)) {
					t.Fatalf("error body leaked secret: %s", respBody)
				}
				if !strings.Contains(respBody, scrubbedMarker) {
					t.Fatalf("expected redaction marker in error body: %s", respBody)
				}
			})
		}
	})

	t.Run("rejects caller path containing secret value", func(t *testing.T) {
		audit := &fakeAudit{}
		broker := NewBroker(BrokerConfig{
			Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
			Resolver: fakeResolver{
				conn: Connector{
					ID:           "c_tg",
					Namespace:    "ns1",
					Slug:         "telegram",
					UpstreamURL:  "https://api.telegram.org/bot{token}",
					CredentialID: "cred_tg",
					Enabled:      true,
					Rules:        []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
				},
				binding: Binding{
					ID:          "b_tg",
					Namespace:   "ns1",
					ConnectorID: "c_tg",
					Enabled:     true,
					Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
				},
			},
			Secrets: fakeSecrets{secret: CredentialSecret{AuthType: AuthPathToken, Value: "simple-secret"}},
			Audit:   audit,
			TransportFactory: func(string) http.RoundTripper {
				return roundTripFunc(func(*http.Request) (*http.Response, error) {
					t.Fatal("upstream must not be called when caller path contains secret")
					return nil, nil
				})
			},
		})

		req := httptest.NewRequest(http.MethodGet, "/c/telegram/echo/simple-secret", nil)
		req.RequestURI = "/c/telegram/echo/simple-secret"
		rec := httptest.NewRecorder()
		broker.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("got %d, want 400 body=%s", rec.Code, rec.Body.String())
		}
		if audit.count() != 1 || strings.Contains(audit.events[0].Path, "simple-secret") {
			t.Fatalf("expected scrubbed audit path, got %+v", audit.events)
		}
	})

	t.Run("rejects path_token connector missing placeholder at runtime", func(t *testing.T) {
		broker := NewBroker(BrokerConfig{
			Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
			Resolver: fakeResolver{
				conn: Connector{
					ID:           "c_tg",
					Namespace:    "ns1",
					Slug:         "telegram",
					UpstreamURL:  "https://api.telegram.org/bot",
					CredentialID: "cred_tg",
					Enabled:      true,
					Rules:        []Rule{{Methods: []string{"POST"}, PathPattern: "/**", Effect: EffectAllow}},
				},
				binding: Binding{
					ID:          "b_tg",
					Namespace:   "ns1",
					ConnectorID: "c_tg",
					Enabled:     true,
					Rules:       []Rule{{Methods: []string{"POST"}, PathPattern: "/**", Effect: EffectAllow}},
				},
			},
			Secrets: fakeSecrets{secret: CredentialSecret{AuthType: AuthPathToken, Value: rawSecret}},
			Audit:   &fakeAudit{},
		})

		req := httptest.NewRequest(http.MethodPost, tgSendMessagePath, nil)
		req.RequestURI = tgSendMessagePath
		rec := httptest.NewRecorder()
		broker.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadGateway {
			t.Fatalf("got %d, want 502", rec.Code)
		}
	})
}

func TestBrokerCompressedErrorBodyFailClosed(t *testing.T) {
	const (
		rawSecret         = "123456:ABC-DEF_ghi/jkl"
		compressedPayload = "fake-gzip-bytes-with-secret-marker"
	)
	for _, tc := range []struct {
		name       string
		authType   string
		upURL      string
		queryParam string
	}{
		{"path_token", AuthPathToken, "https://api.telegram.org/bot{token}", ""},
		{"query", AuthQuery, "https://api.example.com", "api_key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seenAcceptEncoding string
			broker := NewBroker(BrokerConfig{
				Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
				Resolver: fakeResolver{
					conn: Connector{
						ID:           "c1",
						Namespace:    "ns1",
						Slug:         "svc",
						UpstreamURL:  tc.upURL,
						CredentialID: "cred1",
						Enabled:      true,
						Rules:        []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
					},
					binding: Binding{
						ID:          "b1",
						Namespace:   "ns1",
						ConnectorID: "c1",
						Enabled:     true,
						Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
					},
				},
				Secrets: fakeSecrets{secret: CredentialSecret{AuthType: tc.authType, QueryParam: tc.queryParam, Value: rawSecret}},
				Audit:   &fakeAudit{},
				TransportFactory: func(string) http.RoundTripper {
					return roundTripFunc(func(r *http.Request) (*http.Response, error) {
						seenAcceptEncoding = r.Header.Get("Accept-Encoding")
						return &http.Response{
							StatusCode: http.StatusBadRequest,
							Header: http.Header{
								"Content-Type":     []string{"application/json"},
								"Content-Encoding": []string{"gzip"},
								"Content-Length":   []string{"999"},
							},
							Body: io.NopCloser(strings.NewReader(compressedPayload)),
						}, nil
					})
				},
			})

			req := httptest.NewRequest(http.MethodGet, "/c/svc/redirect", nil)
			req.RequestURI = "/c/svc/redirect"
			req.Header.Set("Accept-Encoding", "gzip, br")
			rec := httptest.NewRecorder()
			broker.ServeHTTP(rec, req)

			if seenAcceptEncoding != "identity" {
				t.Fatalf("outbound Accept-Encoding = %q, want identity", seenAcceptEncoding)
			}
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("got status %d, want 400", rec.Code)
			}
			if rec.Header().Get("Content-Encoding") != "" {
				t.Fatalf("expected Content-Encoding stripped, got %q", rec.Header().Get("Content-Encoding"))
			}
			if rec.Header().Get("Content-Length") != "" {
				t.Fatalf("expected Content-Length stripped, got %q", rec.Header().Get("Content-Length"))
			}
			body := rec.Body.String()
			if strings.Contains(body, compressedPayload) {
				t.Fatalf("compressed body leaked: %s", body)
			}
			if !strings.Contains(body, `"upstream error"`) {
				t.Fatalf("expected safe upstream error body, got %s", body)
			}
		})
	}
}

func TestScrubSecretsEncodedVariants(t *testing.T) {
	raw := "123456:ABC/DEF+ghi jkl"
	in := "raw=" + raw + " path=" + url.PathEscape(raw) + " query=" + url.QueryEscape(raw) + " lower=" + strings.ToLower(url.PathEscape(raw))
	got := ScrubSecrets(in, []string{raw})
	for _, needle := range []string{raw, url.PathEscape(raw), url.QueryEscape(raw), strings.ToLower(url.PathEscape(raw))} {
		if strings.Contains(got, needle) {
			t.Fatalf("secret form %q leaked in %q", needle, got)
		}
	}
}

func TestBrokerResponseHeaderSecretScrubbing(t *testing.T) {
	const rawSecret = "123456:ABC/redirect-secret"
	escapedPath := url.PathEscape(rawSecret)
	escapedQuery := url.QueryEscape(rawSecret)

	for _, tc := range []struct {
		name       string
		authType   string
		upURL      string
		queryParam string
		statusCode int
		headers    http.Header
	}{
		{
			name:       "path_token_302_location",
			authType:   AuthPathToken,
			upURL:      "https://api.telegram.org/bot{token}",
			statusCode: http.StatusFound,
			headers: http.Header{
				"Location":         []string{"https://api.telegram.org/bot" + rawSecret + "/getMe/", "https://api.telegram.org/bot" + escapedPath + "/getMe/"},
				"Content-Location": []string{"/bot" + escapedPath + "/getMe/"},
				"X-Upstream-Echo":  []string{"token=" + rawSecret},
			},
		},
		{
			name:       "query_302_location",
			authType:   AuthQuery,
			upURL:      "https://api.example.com",
			queryParam: "api_key",
			statusCode: http.StatusFound,
			headers: http.Header{
				"Location": []string{"https://api.example.com/v1/items/?api_key=" + escapedQuery},
				"Link":     []string{"<https://api.example.com/v1/next?api_key=" + rawSecret + ">; rel=\"next\""},
			},
		},
		{
			name:       "path_token_400_header",
			authType:   AuthPathToken,
			upURL:      "https://api.telegram.org/bot{token}",
			statusCode: http.StatusBadRequest,
			headers: http.Header{
				"Content-Location": []string{"https://api.telegram.org/bot" + escapedPath + "/bad"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broker := NewBroker(BrokerConfig{
				Authenticator: fakeAuth{cap: Capability{ID: "cap1", Namespace: "ns1"}},
				Resolver: fakeResolver{
					conn: Connector{
						ID:           "c1",
						Namespace:    "ns1",
						Slug:         "svc",
						UpstreamURL:  tc.upURL,
						CredentialID: "cred1",
						Enabled:      true,
						Rules:        []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
					},
					binding: Binding{
						ID:          "b1",
						Namespace:   "ns1",
						ConnectorID: "c1",
						Enabled:     true,
						Rules:       []Rule{{Methods: []string{"GET"}, PathPattern: "/**", Effect: EffectAllow}},
					},
				},
				Secrets: fakeSecrets{secret: CredentialSecret{AuthType: tc.authType, QueryParam: tc.queryParam, Value: rawSecret}},
				Audit:   &fakeAudit{},
				TransportFactory: func(string) http.RoundTripper {
					return roundTripFunc(func(_ *http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode: tc.statusCode,
							Header:     tc.headers.Clone(),
							Body:       io.NopCloser(strings.NewReader("ok")),
						}, nil
					})
				},
			})

			req := httptest.NewRequest(http.MethodGet, "/c/svc/redirect", nil)
			req.RequestURI = "/c/svc/redirect"
			rec := httptest.NewRecorder()
			broker.ServeHTTP(rec, req)

			if rec.Code != tc.statusCode {
				t.Fatalf("got status %d, want %d", rec.Code, tc.statusCode)
			}
			for headerName, vals := range rec.Header() {
				for _, val := range vals {
					for _, needle := range []string{rawSecret, escapedPath, escapedQuery} {
						if strings.Contains(val, needle) {
							t.Fatalf("header %s leaked secret form %q: %q", headerName, needle, val)
						}
					}
					if !strings.Contains(val, scrubbedMarker) {
						t.Fatalf("header %s missing redaction marker: %q", headerName, val)
					}
				}
			}
		})
	}
}
