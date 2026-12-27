package connectors

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func newTestGitBroker(
	conn Connector,
	binding Binding,
	secret *CredentialSecret,
	audit *fakeAudit,
	logger *slog.Logger,
	rt roundTripFunc,
) *Broker {
	if conn.ID == "" {
		conn.ID = "conn-git-1"
	}
	if conn.Namespace == "" {
		conn.Namespace = "team-a"
	}
	if conn.Slug == "" {
		conn.Slug = "github-git"
	}
	if conn.UpstreamURL == "" {
		conn.UpstreamURL = "https://github.com"
	}
	if binding.ID == "" {
		binding.ID = "bind-git-1"
	}
	if binding.Namespace == "" {
		binding.Namespace = conn.Namespace
	}
	if binding.ConnectorID == "" {
		binding.ConnectorID = conn.ID
	}
	var secProvider SecretProvider
	if secret != nil {
		secProvider = fakeSecrets{secret: *secret}
	}
	return NewBroker(BrokerConfig{
		Authenticator: fakeAuth{cap: Capability{
			ID:          "cap-1",
			Namespace:   conn.Namespace,
			SandboxName: "sbx-1",
			TaskID:      "task-1",
			ExecutionID: "exec-1",
			State:       StateActive,
			ExpiresAt:   time.Now().Add(time.Hour),
		}},
		Resolver: fakeResolver{conn: conn, binding: binding},
		Secrets:  secProvider,
		Audit:    audit,
		Logger:   logger,
		TransportFactory: func(string) http.RoundTripper {
			if rt == nil {
				return roundTripFunc(func(*http.Request) (*http.Response, error) {
					return nil, errors.New("unexpected upstream call")
				})
			}
			return rt
		},
	})
}

func TestValidateKindGit(t *testing.T) {
	if err := ValidateKind(KindGit); err != nil {
		t.Fatalf("expected KindGit to be valid, got %v", err)
	}
}

func TestParseGitRequestPathValid(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		target      string
		wantSlug    string
		wantBase    string
		wantPath    string
		wantService string
		wantSvcPath string
	}{
		{
			name:        "info/refs upload-pack",
			method:      http.MethodGet,
			target:      "/git/github-git/acme/app.git/info/refs?service=git-upload-pack",
			wantSlug:    "github-git",
			wantBase:    "/acme/app.git",
			wantPath:    "/acme/app.git/info/refs",
			wantService: "git-upload-pack",
			wantSvcPath: "/acme/app.git/git-upload-pack",
		},
		{
			name:        "info/refs receive-pack",
			method:      http.MethodGet,
			target:      "/git/github-git/acme/app.git/info/refs?service=git-receive-pack",
			wantSlug:    "github-git",
			wantBase:    "/acme/app.git",
			wantPath:    "/acme/app.git/info/refs",
			wantService: "git-receive-pack",
			wantSvcPath: "/acme/app.git/git-receive-pack",
		},
		{
			name:        "POST upload-pack",
			method:      http.MethodPost,
			target:      "/git/github-git/acme/app.git/git-upload-pack",
			wantSlug:    "github-git",
			wantBase:    "/acme/app.git",
			wantPath:    "/acme/app.git/git-upload-pack",
			wantService: "git-upload-pack",
			wantSvcPath: "/acme/app.git/git-upload-pack",
		},
		{
			name:        "POST receive-pack",
			method:      http.MethodPost,
			target:      "/git/github-git/acme/app.git/git-receive-pack",
			wantSlug:    "github-git",
			wantBase:    "/acme/app.git",
			wantPath:    "/acme/app.git/git-receive-pack",
			wantService: "git-receive-pack",
			wantSvcPath: "/acme/app.git/git-receive-pack",
		},
		{
			name:        "nested subgroup repository",
			method:      http.MethodGet,
			target:      "/git/gitlab/org/sub/repo.git/info/refs?service=git-upload-pack",
			wantSlug:    "gitlab",
			wantBase:    "/org/sub/repo.git",
			wantPath:    "/org/sub/repo.git/info/refs",
			wantService: "git-upload-pack",
			wantSvcPath: "/org/sub/repo.git/git-upload-pack",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.target, nil)
			got, err := ParseGitRequestPath(req)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Slug != tc.wantSlug || got.RepoBase != tc.wantBase || got.RepoPath != tc.wantPath || got.Service != tc.wantService || got.ServicePath != tc.wantSvcPath {
				t.Fatalf("unexpected parsed request: %+v", got)
			}
		})
	}
}

func TestParseGitRequestPathRejected(t *testing.T) {
	tests := []struct {
		name   string
		method string
		target string
		rawURI string
	}{
		{"missing slug", http.MethodGet, "/git/", ""},
		{"missing repo path", http.MethodGet, "/git/github", ""},
		{"missing repo name on info/refs", http.MethodGet, "/git/github/info/refs?service=git-upload-pack", ""},
		{"missing repo name on upload-pack", http.MethodPost, "/git/github/git-upload-pack", ""},
		{"missing service query", http.MethodGet, "/git/github/acme/app.git/info/refs", ""},
		{"invalid service", http.MethodGet, "/git/github/acme/app.git/info/refs?service=git-archive", ""},
		{"duplicate service param", http.MethodGet, "/git/github/acme/app.git/info/refs?service=git-upload-pack&service=git-receive-pack", ""},
		{"extra query param", http.MethodGet, "/git/github/acme/app.git/info/refs?service=git-upload-pack&foo=bar", ""},
		{"query param on POST", http.MethodPost, "/git/github/acme/app.git/git-upload-pack?foo=bar", ""},
		{"GET on upload-pack", http.MethodGet, "/git/github/acme/app.git/git-upload-pack", ""},
		{"POST on info/refs", http.MethodPost, "/git/github/acme/app.git/info/refs?service=git-upload-pack", ""},
		{"PUT method", http.MethodPut, "/git/github/acme/app.git/git-upload-pack", ""},
		{"HEAD endpoint", http.MethodGet, "/git/github/acme/app.git/HEAD", ""},
		{"objects endpoint", http.MethodGet, "/git/github/acme/app.git/objects/info/packs", ""},
		{"dot dot traversal", http.MethodGet, "/git/github/acme/../other/info/refs?service=git-upload-pack", ""},
		{"encoded slash", http.MethodGet, "/git/github/acme%2fapp.git/info/refs?service=git-upload-pack", "/git/github/acme%2fapp.git/info/refs?service=git-upload-pack"},
		{"encoded backslash", http.MethodGet, "/git/github/acme/app.git/info/refs?service=git-upload-pack", "/git/github/acme%5capp.git/info/refs?service=git-upload-pack"},
		{"double slash", http.MethodGet, "/git/github//acme/app.git/info/refs?service=git-upload-pack", ""},
		{"fragment", http.MethodGet, "/git/github/acme/app.git/info/refs?service=git-upload-pack#frag", ""},
		{"control char", http.MethodGet, "/git/github/acme/app.git/info/refs?service=git-upload-pack", "/git/github/acme\x01/app.git/info/refs?service=git-upload-pack"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.target, nil)
			if tc.rawURI != "" {
				req.RequestURI = tc.rawURI
			}
			if _, err := ParseGitRequestPath(req); err == nil {
				t.Fatalf("expected error for %s %s (rawURI=%q)", tc.method, tc.target, tc.rawURI)
			}
		})
	}
}

func TestGitBrokerReadOnlyBlocksReceivePackOnBothEndpoints(t *testing.T) {
	ruleSets := []struct {
		name         string
		connRules    []Rule
		bindingRules []Rule
	}{
		{
			name: "allow GET info/refs and POST upload-pack",
			connRules: []Rule{
				{Methods: []string{"GET"}, PathPattern: "/acme/app.git/info/refs", Effect: EffectAllow},
				{Methods: []string{"POST"}, PathPattern: "/acme/app.git/git-upload-pack", Effect: EffectAllow},
			},
			bindingRules: []Rule{
				{Methods: []string{"GET"}, PathPattern: "/acme/app.git/info/refs", Effect: EffectAllow},
				{Methods: []string{"POST"}, PathPattern: "/acme/app.git/git-upload-pack", Effect: EffectAllow},
			},
		},
		{
			name: "allow GET wildcard and POST upload-pack",
			connRules: []Rule{
				{Methods: []string{"GET"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow},
				{Methods: []string{"POST"}, PathPattern: "/acme/app.git/git-upload-pack", Effect: EffectAllow},
			},
			bindingRules: []Rule{
				{Methods: []string{"GET"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow},
				{Methods: []string{"POST"}, PathPattern: "/acme/app.git/git-upload-pack", Effect: EffectAllow},
			},
		},
		{
			name: "read-write connector narrowed by read-only binding",
			connRules: []Rule{
				{Methods: []string{"GET", "POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow},
			},
			bindingRules: []Rule{
				{Methods: []string{"GET"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow},
				{Methods: []string{"POST"}, PathPattern: "/acme/app.git/git-upload-pack", Effect: EffectAllow},
			},
		},
		{
			name: "explicit deny on receive-pack",
			connRules: []Rule{
				{Methods: []string{"GET", "POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow},
				{Methods: []string{"*"}, PathPattern: "/acme/app.git/git-receive-pack", Effect: EffectDeny},
			},
			bindingRules: []Rule{
				{Methods: []string{"GET", "POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow},
			},
		},
	}

	for _, rs := range ruleSets {
		t.Run(rs.name, func(t *testing.T) {
			audit := &fakeAudit{}
			upstreamCalls := 0
			broker := newTestGitBroker(
				Connector{Kind: KindGit, Enabled: true, Rules: rs.connRules},
				Binding{Enabled: true, Rules: rs.bindingRules},
				nil,
				audit,
				nil,
				func(req *http.Request) (*http.Response, error) {
					upstreamCalls++
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader("ok")),
					}, nil
				},
			)

			// Allowed: GET info/refs?service=git-upload-pack
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/git/github-git/acme/app.git/info/refs?service=git-upload-pack", nil)
			req.Header.Set("X-Buddy-Connector-Token", "tok")
			broker.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 for upload-pack info/refs, got %d: %s", rec.Code, rec.Body.String())
			}

			// Allowed: POST git-upload-pack
			rec = httptest.NewRecorder()
			req = httptest.NewRequest(http.MethodPost, "/git/github-git/acme/app.git/git-upload-pack", strings.NewReader("0000"))
			req.Header.Set("X-Buddy-Connector-Token", "tok")
			broker.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 for POST git-upload-pack, got %d: %s", rec.Code, rec.Body.String())
			}

			// Blocked: GET info/refs?service=git-receive-pack
			rec = httptest.NewRecorder()
			req = httptest.NewRequest(http.MethodGet, "/git/github-git/acme/app.git/info/refs?service=git-receive-pack", nil)
			req.Header.Set("X-Buddy-Connector-Token", "tok")
			broker.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403 for receive-pack info/refs, got %d: %s", rec.Code, rec.Body.String())
			}

			// Blocked: POST git-receive-pack
			rec = httptest.NewRecorder()
			req = httptest.NewRequest(http.MethodPost, "/git/github-git/acme/app.git/git-receive-pack", strings.NewReader("0000"))
			req.Header.Set("X-Buddy-Connector-Token", "tok")
			broker.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403 for POST git-receive-pack, got %d: %s", rec.Code, rec.Body.String())
			}

			if upstreamCalls != 2 {
				t.Fatalf("expected exactly 2 upstream calls (upload-pack only), got %d", upstreamCalls)
			}
		})
	}
}

func TestGitBrokerBidirectionalKindMismatch(t *testing.T) {
	tests := []struct {
		name   string
		kind   string
		method string
		path   string
	}{
		{"git route against http connector", KindHTTP, http.MethodGet, "/git/github-git/acme/app.git/info/refs?service=git-upload-pack"},
		{"git route against mcp connector", KindMCP, http.MethodGet, "/git/github-git/acme/app.git/info/refs?service=git-upload-pack"},
		{"http route against git connector", KindGit, http.MethodGet, "/c/github-git/repos/acme/app"},
		{"mcp route against git connector", KindGit, http.MethodPost, "/mcp/github-git"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			audit := &fakeAudit{}
			broker := newTestGitBroker(
				Connector{
					Kind:    tc.kind,
					Enabled: true,
					Rules:   []Rule{{Methods: []string{"*"}, PathPattern: "/**", Effect: EffectAllow}},
				},
				Binding{
					Enabled: true,
					Rules:   []Rule{{Methods: []string{"*"}, PathPattern: "/**", Effect: EffectAllow}},
				},
				nil,
				audit,
				nil,
				nil,
			)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("X-Buddy-Connector-Token", "tok")
			broker.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403, got %d: %s", rec.Code, rec.Body.String())
			}
			if audit.count() != 1 || audit.events[0].Reason != reasonConnectorKindMismatch {
				t.Fatalf("expected audit reason %q, got %+v", reasonConnectorKindMismatch, audit.events)
			}
		})
	}
}

func TestGitBrokerSecretScrubbing(t *testing.T) {
	const rawSecret = "ghp_super+secret/value"
	escapedSecret := url.QueryEscape(rawSecret)
	allowAll := []Rule{{Methods: []string{"GET", "POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow}}
	secret := &CredentialSecret{
		ID:       "cred-1",
		AuthType: AuthBasic,
		Username: "x-access-token",
		Value:    rawSecret,
	}

	t.Run("scrubs 302 Location header", func(t *testing.T) {
		audit := &fakeAudit{}
		broker := newTestGitBroker(
			Connector{Kind: KindGit, Enabled: true, CredentialID: "cred-1", Rules: allowAll},
			Binding{Enabled: true, Rules: allowAll},
			secret,
			audit,
			nil,
			func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				hdr.Set("Location", "https://evil.example/redirect?token="+escapedSecret)
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			},
		)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/git/github-git/acme/app.git/info/refs?service=git-upload-pack", nil)
		req.Header.Set("X-Buddy-Connector-Token", "tok")
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusFound {
			t.Fatalf("expected 302 (no redirect following), got %d", rec.Code)
		}
		loc := rec.Header().Get("Location")
		if strings.Contains(loc, rawSecret) || strings.Contains(loc, escapedSecret) {
			t.Fatalf("secret leaked in Location header: %q", loc)
		}
		if !strings.Contains(loc, scrubbedMarker) {
			t.Fatalf("expected redacted marker in Location header, got %q", loc)
		}
	})

	t.Run("scrubs 4xx/5xx plain text bodies", func(t *testing.T) {
		audit := &fakeAudit{}
		broker := newTestGitBroker(
			Connector{Kind: KindGit, Enabled: true, CredentialID: "cred-1", Rules: allowAll},
			Binding{Enabled: true, Rules: allowAll},
			secret,
			audit,
			nil,
			func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("denied token=" + rawSecret)),
				}, nil
			},
		)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/git/github-git/acme/app.git/git-upload-pack", strings.NewReader("0000"))
		req.Header.Set("X-Buddy-Connector-Token", "tok")
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, rawSecret) {
			t.Fatalf("secret leaked in error body: %q", body)
		}
		if !strings.Contains(body, scrubbedMarker) {
			t.Fatalf("expected redacted marker in error body, got %q", body)
		}
	})

	t.Run("drops compressed 4xx/5xx body when scrubbing", func(t *testing.T) {
		audit := &fakeAudit{}
		broker := newTestGitBroker(
			Connector{Kind: KindGit, Enabled: true, CredentialID: "cred-1", Rules: allowAll},
			Binding{Enabled: true, Rules: allowAll},
			secret,
			audit,
			nil,
			func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				hdr.Set("Content-Encoding", "gzip")
				return &http.Response{
					StatusCode: http.StatusBadGateway,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("gzip-payload-" + rawSecret)),
				}, nil
			},
		)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/git/github-git/acme/app.git/git-upload-pack", strings.NewReader("0000"))
		req.Header.Set("X-Buddy-Connector-Token", "tok")
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d", rec.Code)
		}
		if rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("expected Content-Encoding to be stripped, got %q", rec.Header().Get("Content-Encoding"))
		}
		if strings.Contains(rec.Body.String(), rawSecret) {
			t.Fatalf("secret leaked in compressed error response: %q", rec.Body.String())
		}
	})

	t.Run("drops stacked identity+gzip 4xx/5xx body when scrubbing", func(t *testing.T) {
		audit := &fakeAudit{}
		broker := newTestGitBroker(
			Connector{Kind: KindGit, Enabled: true, CredentialID: "cred-1", Rules: allowAll},
			Binding{Enabled: true, Rules: allowAll},
			secret,
			audit,
			nil,
			func(req *http.Request) (*http.Response, error) {
				hdr := make(http.Header)
				hdr.Add("Content-Encoding", "identity")
				hdr.Add("Content-Encoding", "gzip")
				return &http.Response{
					StatusCode: http.StatusBadGateway,
					Header:     hdr,
					Body:       io.NopCloser(strings.NewReader("gzip-payload-" + rawSecret)),
				}, nil
			},
		)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/git/github-git/acme/app.git/git-upload-pack", strings.NewReader("0000"))
		req.Header.Set("X-Buddy-Connector-Token", "tok")
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d", rec.Code)
		}
		if len(rec.Header().Values("Content-Encoding")) != 0 {
			t.Fatalf("expected Content-Encoding to be stripped, got %v", rec.Header().Values("Content-Encoding"))
		}
		if strings.Contains(rec.Body.String(), rawSecret) {
			t.Fatalf("secret leaked in stacked compressed error response: %q", rec.Body.String())
		}
	})

	t.Run("scrubs transport errors in logs", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&logBuf, nil))
		audit := &fakeAudit{}
		broker := newTestGitBroker(
			Connector{Kind: KindGit, Enabled: true, CredentialID: "cred-1", Rules: allowAll},
			Binding{Enabled: true, Rules: allowAll},
			secret,
			audit,
			logger,
			func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("dial failed for token " + rawSecret)
			},
		)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/git/github-git/acme/app.git/info/refs?service=git-upload-pack", nil)
		req.Header.Set("X-Buddy-Connector-Token", "tok")
		broker.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d", rec.Code)
		}
		if strings.Contains(logBuf.String(), rawSecret) {
			t.Fatalf("secret leaked in transport error log: %s", logBuf.String())
		}
		if !strings.Contains(logBuf.String(), scrubbedMarker) {
			t.Fatalf("expected redacted marker in transport error log: %s", logBuf.String())
		}
	})
}

func TestGitBrokerAuditFailClosed503(t *testing.T) {
	allowAll := []Rule{{Methods: []string{"GET", "POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow}}
	audit := &fakeAudit{err: errors.New("db down")}
	broker := newTestGitBroker(
		Connector{Kind: KindGit, Enabled: true, Rules: allowAll},
		Binding{Enabled: true, Rules: allowAll},
		nil,
		audit,
		nil,
		func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("packdata")),
			}, nil
		},
	)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/git/github-git/acme/app.git/info/refs?service=git-upload-pack", nil)
	req.Header.Set("X-Buddy-Connector-Token", "tok")
	broker.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on audit write error, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGitBrokerStreamingAuthAndHeaders(t *testing.T) {
	allowAll := []Rule{{Methods: []string{"GET", "POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow}}

	tests := []struct {
		name     string
		endpoint string
		secret   CredentialSecret
		wantAuth string
		payload  string
		respBody string
		respType string
	}{
		{
			name:     "upload-pack with basic auth",
			endpoint: "/git/github-git/acme/app.git/git-upload-pack",
			secret: CredentialSecret{
				ID:       "cred-basic",
				AuthType: AuthBasic,
				Username: "x-access-token",
				Value:    "ghp_test123",
			},
			wantAuth: "Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:ghp_test123")),
			payload:  "0032want abcdef\n0000",
			respBody: "0008NAK\nPACK...",
			respType: "application/x-git-upload-pack-result",
		},
		{
			name:     "receive-pack with bearer auth",
			endpoint: "/git/github-git/acme/app.git/git-receive-pack",
			secret: CredentialSecret{
				ID:       "cred-bearer",
				AuthType: AuthBearer,
				Value:    "glpat_xyz",
			},
			wantAuth: "Bearer glpat_xyz",
			payload:  "0000PACK...",
			respBody: "000eunpack ok\n0000",
			respType: "application/x-git-receive-pack-result",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			audit := &fakeAudit{}
			var gotAuth, gotProto, gotEvil, gotCookie, gotXFF string
			var gotBody []byte
			broker := newTestGitBroker(
				Connector{Kind: KindGit, Enabled: true, CredentialID: tc.secret.ID, Rules: allowAll},
				Binding{Enabled: true, Rules: allowAll},
				&tc.secret,
				audit,
				nil,
				func(req *http.Request) (*http.Response, error) {
					gotAuth = req.Header.Get("Authorization")
					gotProto = req.Header.Get("Git-Protocol")
					gotEvil = req.Header.Get("X-Evil")
					gotCookie = req.Header.Get("Cookie")
					gotXFF = req.Header.Get("X-Forwarded-For")
					var err error
					gotBody, err = io.ReadAll(req.Body)
					if err != nil {
						return nil, err
					}
					hdr := make(http.Header)
					hdr.Set("Content-Type", tc.respType)
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     hdr,
						Body:       io.NopCloser(strings.NewReader(tc.respBody)),
					}, nil
				},
			)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, tc.endpoint, strings.NewReader(tc.payload))
			req.Header.Set("X-Buddy-Connector-Token", "tok")
			req.Header.Set("Git-Protocol", "version=2")
			req.Header.Set("Content-Type", "application/x-git-upload-pack-request")
			req.Header.Set("User-Agent", "git/2.45.0")
			req.Header.Set("X-Evil", "should-be-stripped")
			req.Header.Set("Cookie", "session=secret")
			req.Header.Set("X-Forwarded-For", "1.2.3.4")
			broker.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}
			if gotAuth != tc.wantAuth {
				t.Fatalf("expected Authorization %q, got %q", tc.wantAuth, gotAuth)
			}
			if gotProto != "version=2" {
				t.Fatalf("expected Git-Protocol version=2, got %q", gotProto)
			}
			if gotEvil != "" || gotCookie != "" || gotXFF != "" {
				t.Fatalf("expected disallowed headers to be stripped, got X-Evil=%q Cookie=%q XFF=%q", gotEvil, gotCookie, gotXFF)
			}
			if string(gotBody) != tc.payload {
				t.Fatalf("expected streamed request body %q, got %q", tc.payload, string(gotBody))
			}
			if rec.Body.String() != tc.respBody {
				t.Fatalf("expected streamed response body %q, got %q", tc.respBody, rec.Body.String())
			}
			if audit.count() != 1 || audit.events[0].Decision != DecisionAllow {
				t.Fatalf("expected allow audit event, got %+v", audit.events)
			}
		})
	}
}

func TestGitBrokerRequestBodyTooLarge(t *testing.T) {
	allowAll := []Rule{{Methods: []string{"POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow}}
	audit := &fakeAudit{}
	broker := newTestGitBroker(
		Connector{Kind: KindGit, Enabled: true, Rules: allowAll},
		Binding{Enabled: true, Rules: allowAll},
		nil,
		audit,
		nil,
		nil,
	)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/git/github-git/acme/app.git/git-receive-pack", io.NopCloser(strings.NewReader("x")))
	req.ContentLength = MaxGitRequestBodyBytes + 1
	req.Header.Set("X-Buddy-Connector-Token", "tok")
	broker.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", rec.Code, rec.Body.String())
	}
	if audit.count() != 1 || audit.events[0].Reason != "request_body_too_large" {
		t.Fatalf("expected request_body_too_large audit event, got %+v", audit.events)
	}
	_ = context.Background()
}

func TestGitBrokerPreservesGzipContentEncodingOnPost(t *testing.T) {
	allowAll := []Rule{{Methods: []string{"POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow}}
	audit := &fakeAudit{}
	var gotEncoding string
	broker := newTestGitBroker(
		Connector{Kind: KindGit, Enabled: true, Rules: allowAll},
		Binding{Enabled: true, Rules: allowAll},
		nil,
		audit,
		nil,
		func(req *http.Request) (*http.Response, error) {
			gotEncoding = req.Header.Get("Content-Encoding")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("ok")),
			}, nil
		},
	)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/git/github-git/acme/app.git/git-upload-pack", strings.NewReader("compressed"))
	req.Header.Set("X-Buddy-Connector-Token", "tok")
	req.Header.Set("Content-Encoding", "gzip")
	broker.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotEncoding != "gzip" {
		t.Fatalf("expected outbound Content-Encoding gzip, got %q", gotEncoding)
	}
}

func TestGitBrokerResponseBodyTooLarge(t *testing.T) {
	allowAll := []Rule{{Methods: []string{"POST"}, PathPattern: "/acme/app.git/**", Effect: EffectAllow}}
	audit := &fakeAudit{}
	broker := newTestGitBroker(
		Connector{Kind: KindGit, Enabled: true, Rules: allowAll},
		Binding{Enabled: true, Rules: allowAll},
		nil,
		audit,
		nil,
		func(req *http.Request) (*http.Response, error) {
			hdr := make(http.Header)
			hdr.Set("Content-Type", "application/x-git-upload-pack-result")
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: MaxGitResponseBodyBytes + 1,
				Header:        hdr,
				Body:          io.NopCloser(strings.NewReader("too-large")),
			}, nil
		},
	)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/git/github-git/acme/app.git/git-upload-pack", strings.NewReader("0000"))
	req.Header.Set("X-Buddy-Connector-Token", "tok")
	broker.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d: %s", rec.Code, rec.Body.String())
	}
	if audit.count() != 1 || audit.events[0].Reason != reasonResponseBodyTooLarge {
		t.Fatalf("expected %s audit event, got %+v", reasonResponseBodyTooLarge, audit.events)
	}
}
