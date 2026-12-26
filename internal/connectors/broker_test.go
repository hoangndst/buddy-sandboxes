package connectors

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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
