package connectors

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestBuildAADLengthPrefixed(t *testing.T) {
	a := BuildAAD("ns-a", "b-cred")
	b := BuildAAD("ns-ab", "-cred")
	if bytes.Equal(a, b) {
		t.Fatalf("expected length-prefixed AADs to differ for ambiguous boundary split")
	}
	if !bytes.HasPrefix(a, []byte("v1")) {
		t.Fatalf("expected v1 prefix, got %q", a)
	}
}

func TestValidateSlug(t *testing.T) {
	valid := []string{"github", "slack-prod", "a", "api-v2-0"}
	for _, s := range valid {
		if err := ValidateSlug(s); err != nil {
			t.Errorf("ValidateSlug(%q) unexpected error: %v", s, err)
		}
	}
	invalid := []string{"", "GitHub", "-lead", "trail-", "has_underscore", "has/slash", "a..b"}
	for _, s := range invalid {
		if err := ValidateSlug(s); err == nil {
			t.Errorf("ValidateSlug(%q) expected error", s)
		}
	}
}

func TestValidateUpstreamURL(t *testing.T) {
	valid := []string{
		"https://api.github.com",
		"https://api.github.com:443/v3",
		"https://slack.com/api/",
	}
	for _, raw := range valid {
		if _, err := ValidateUpstreamURL(raw); err != nil {
			t.Errorf("ValidateUpstreamURL(%q) unexpected error: %v", raw, err)
		}
	}
	invalid := []string{
		"",
		"http://api.github.com",
		"https://api.github.com:8443",
		"https://127.0.0.1",
		"https://10.0.0.1",
		"https://localhost",
		"https://internal-service",
		"https://foo.local",
		"https://foo.internal",
		"https://svc.cluster.local",
		"https://api.github.com/v3?a=1",
		"https://api.github.com/v3#frag",
		"https://user:pass@api.github.com",
	}
	for _, raw := range invalid {
		if _, err := ValidateUpstreamURL(raw); err == nil {
			t.Errorf("ValidateUpstreamURL(%q) expected error", raw)
		}
	}
}

func TestValidateHeaderNameDenylist(t *testing.T) {
	if err := ValidateHeaderName("X-Api-Key"); err != nil {
		t.Fatalf("expected X-Api-Key allowed, got %v", err)
	}
	for _, h := range []string{"Host", "Content-Length", "Transfer-Encoding", "Connection", "Cookie", "X-Forwarded-For", "X-Buddy-Connector-Token"} {
		if err := ValidateHeaderName(h); err == nil {
			t.Errorf("expected forbidden header %q to fail", h)
		}
	}
}

func TestParseConnectorRequestPathRejections(t *testing.T) {
	cases := []struct {
		name     string
		req      func() *http.Request
		wantErr  bool
		wantSlug string
		wantPath string
	}{
		{
			name: "valid path",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github/repos/org/name", nil)
				r.RequestURI = "/c/github/repos/org/name?page=2"
				return r
			},
			wantSlug: "github",
			wantPath: "/repos/org/name",
		},
		{
			name: "preserve trailing slash",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github/repos/", nil)
				r.RequestURI = "/c/github/repos/"
				return r
			},
			wantSlug: "github",
			wantPath: "/repos/",
		},
		{
			name: "reject RawPath set",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github/repos/a", nil)
				r.URL.RawPath = "/c/github/repos/%61"
				return r
			},
			wantErr: true,
		},
		{
			name: "reject fragment",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github/repos/a", nil)
				r.URL.Fragment = "sec"
				return r
			},
			wantErr: true,
		},
		{
			name: "reject dot-dot",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github/repos/../admin", nil)
				r.RequestURI = "/c/github/repos/../admin"
				return r
			},
			wantErr: true,
		},
		{
			name: "reject double slash",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github//repos", nil)
				r.RequestURI = "/c/github//repos"
				return r
			},
			wantErr: true,
		},
		{
			name: "reject encoded slash %2f",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github/repos/a", nil)
				r.RequestURI = "/c/github/repos%2fadmin"
				return r
			},
			wantErr: true,
		},
		{
			name: "reject encoded backslash %5c",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github/repos/a", nil)
				r.RequestURI = "/c/github/repos%5Cadmin"
				return r
			},
			wantErr: true,
		},
		{
			name: "reject control character",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/c/github/repos/a", nil)
				r.RequestURI = "/c/github/repos/\x01a"
				return r
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			slug, path, err := ParseConnectorRequestPath(tc.req())
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got slug=%q path=%q", slug, path)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if slug != tc.wantSlug || path != tc.wantPath {
				t.Fatalf("got (%q, %q), want (%q, %q)", slug, path, tc.wantSlug, tc.wantPath)
			}
		})
	}
}

func TestGlobMatchingAndPolicyAND(t *testing.T) {
	eval := DefaultPolicyEvaluator{}
	connRules := []Rule{
		{Methods: []string{"GET"}, PathPattern: "/repos/*/issues/**", Effect: EffectAllow},
		{Methods: []string{"GET"}, PathPattern: "/repos/secret/**", Effect: EffectDeny},
	}
	bindRules := []Rule{
		{Methods: []string{"GET"}, PathPattern: "/repos/acme/**", Effect: EffectAllow},
	}

	if !eval.Evaluate(connRules, bindRules, "GET", "/repos/acme/issues/1/comments") {
		t.Fatalf("expected allowed path")
	}
	if eval.Evaluate(connRules, bindRules, "GET", "/repos/acme/Issues/1") {
		t.Fatalf("expected case-sensitive mismatch to deny")
	}
	if eval.Evaluate(connRules, bindRules, "GET", "/repos/other/issues/1") {
		t.Fatalf("expected binding rules AND check to deny")
	}
	if eval.Evaluate(connRules, bindRules, "GET", "/repos/secret/issues/1") {
		t.Fatalf("expected explicit deny to win")
	}
	if eval.Evaluate(connRules, bindRules, "POST", "/repos/acme/issues/1") {
		t.Fatalf("expected wrong method to deny")
	}
}

func TestJoinUpstreamURL(t *testing.T) {
	base, err := url.Parse("https://api.example.com/v1/")
	if err != nil {
		t.Fatal(err)
	}
	got := JoinUpstreamURL(base, "/items/42/", "a=1&b=two%20words")
	want := "https://api.example.com/v1/items/42/?a=1&b=two%20words"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestValidateUpstreamURLPathToken(t *testing.T) {
	valid := []string{
		"https://api.telegram.org/bot{token}",
		"https://api.telegram.org:443/bot{token}/",
		"https://api.example.com/v1/{token}/messages",
	}
	for _, raw := range valid {
		if _, err := ValidateUpstreamURLForAuth(raw, AuthPathToken); err != nil {
			t.Errorf("ValidateUpstreamURLForAuth(%q, path_token) unexpected error: %v", raw, err)
		}
	}

	invalidForPathToken := []string{
		"https://api.telegram.org",
		"https://api.telegram.org/bot",
		"https://api.telegram.org/bot{token}/extra/{token}",
		"https://{token}.api.telegram.org/bot",
		"https://api.telegram.org/bot?k={token}",
		"https://api.telegram.org/bot#{token}",
		"https://api.telegram.org/bot%7Btoken%7D",
		"http://api.telegram.org/bot{token}",
		"https://api.telegram.org:8443/bot{token}",
		"https://127.0.0.1/bot{token}",
		"https://api.local/bot{token}",
	}
	for _, raw := range invalidForPathToken {
		if _, err := ValidateUpstreamURLForAuth(raw, AuthPathToken); err == nil {
			t.Errorf("ValidateUpstreamURLForAuth(%q, path_token) expected error", raw)
		}
	}

	if _, err := ValidateUpstreamURLForAuth("https://api.telegram.org/bot{token}", AuthBearer); err == nil {
		t.Errorf("expected {token} placeholder to be rejected for bearer auth")
	}
	if _, err := ValidateUpstreamURL("https://api.telegram.org/bot{token}/dup/{token}"); err == nil {
		t.Errorf("expected duplicate {token} placeholder to be rejected")
	}
	if _, err := ValidateUpstreamURL("https://{token}.example.com/v1"); err == nil {
		t.Errorf("expected {token} in host to be rejected")
	}
}

func TestParseConnectorRequestPathRejectsTokenPlaceholder(t *testing.T) {
	for _, uri := range []string{
		"/c/telegram/bot{token}/sendMessage",
		"/c/telegram/bot%7Btoken%7D/sendMessage",
		"/c/telegram/bot%7btoken%7d/sendMessage",
	} {
		req := httptest.NewRequest(http.MethodPost, "/c/telegram/sendMessage", nil)
		req.RequestURI = uri
		if _, _, err := ParseConnectorRequestPath(req); err == nil {
			t.Errorf("expected ParseConnectorRequestPath to reject %q", uri)
		}
	}
}

func TestJoinUpstreamURLWithPathTokenEscapesWithoutDoubleEscape(t *testing.T) {
	base, err := url.Parse("https://api.telegram.org/bot{token}")
	if err != nil {
		t.Fatal(err)
	}
	got := JoinUpstreamURLWithPathToken(base, "/sendMessage", "parse_mode=HTML", "123456:ABC-DEF_ghi/jkl")
	want := "https://api.telegram.org/bot" + url.PathEscape("123456:ABC-DEF_ghi/jkl") + "/sendMessage?parse_mode=HTML"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
