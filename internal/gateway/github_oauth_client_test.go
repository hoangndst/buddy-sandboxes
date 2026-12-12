package gateway

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
)

type githubOAuthRoundTripFunc func(*http.Request) (*http.Response, error)

func (f githubOAuthRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestNewGitHubOAuthProviderRequiresCredentialsAndSigningKey(t *testing.T) {
	for _, tc := range []struct {
		name, clientID, secret string
		key                    []byte
	}{
		{name: "missing client ID", secret: "secret", key: []byte(strings.Repeat("k", 32))},
		{name: "missing client secret", clientID: "client", key: []byte(strings.Repeat("k", 32))},
		{name: "short signing key", clientID: "client", secret: "secret", key: []byte("short")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewGitHubOAuthProvider(tc.clientID, tc.secret, tc.key); err == nil {
				t.Fatal("NewGitHubOAuthProvider() accepted incomplete configuration")
			}
		})
	}
}

func TestGitHubOAuthEndpointAllowlist(t *testing.T) {
	p, err := NewGitHubOAuthProvider("client", "secret", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{
		"http://github.com/login/oauth/access_token",
		"https://github.com.attacker.invalid/login/oauth/access_token",
		"https://attacker.invalid/",
		"https://user@github.com/login/oauth/access_token",
		"https://github.com/login/oauth/access_token?redirect=https://attacker.invalid",
	} {
		t.Run(endpoint, func(t *testing.T) {
			err := p.doGitHubRequest(t.Context(), "GET", endpoint, nil, "", "application/json", &map[string]any{})
			if err == nil {
				t.Fatalf("doGitHubRequest(%q) accepted unapproved endpoint", endpoint)
			}
		})
	}
}

func TestGitHubOAuthRejectsPreviouslyGrantedPermissions(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{name: "no scopes", body: `{"access_token":"gho_test","scope":""}`, want: "gho_test"},
		{name: "repository scope", body: `{"access_token":"gho_test","scope":"repo"}`},
		{name: "multiple scopes", body: `{"access_token":"gho_test","scope":"read:user,repo"}`},
		{name: "provider error", body: `{"error":"bad_verification_code"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseGitHubAccessToken([]byte(tc.body))
			if tc.want == "" && err == nil {
				t.Fatalf("parseGitHubAccessToken() = %q, accepted unsafe response", got)
			}
			if tc.want != "" && (err != nil || got != tc.want) {
				t.Fatalf("parseGitHubAccessToken() = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestGitHubOAuthCallbacksRequireFixedSafeOrigin(t *testing.T) {
	for _, tc := range []struct {
		url   string
		valid bool
	}{
		{url: "https://api.buddy.example/auth/github/callback", valid: true},
		{url: "http://localhost:8080/auth/github/callback", valid: true},
		{url: "http://127.0.0.1:8080/auth/github/callback", valid: true},
		{url: "http://api.buddy.example/auth/github/callback"},
		{url: "https://user@api.buddy.example/auth/github/callback"},
		{url: "https://api.buddy.example/auth/github/callback?next=https://attacker.invalid"},
		{url: "https://api.buddy.example/auth/github/callback#fragment"},
	} {
		t.Run(tc.url, func(t *testing.T) {
			_, err := validOAuthCallback(tc.url)
			if (err == nil) != tc.valid {
				t.Fatalf("validOAuthCallback(%q) error=%v, valid=%v", tc.url, err, tc.valid)
			}
		})
	}
}

//nolint:gocyclo // Verifies token exchange, /user, and /user/emails across mocked round trips.
func TestGitHubOAuthExchangeUsesBoundedEgressAndDiscardsProviderToken(t *testing.T) {
	secret := []byte(strings.Repeat("h", 32))
	provider, err := NewGitHubOAuthProvider("client-id", "client-secret", secret)
	if err != nil {
		t.Fatal(err)
	}
	provider.proxyAddress = "egress.test:8080"
	provider.now = func() time.Time { return time.Unix(1_900_000_000, 0) }
	requestCount := 0
	provider.proxyTransportFactory = func(proxy *url.URL, _ http.RoundTripper) http.RoundTripper {
		if proxy.Host != "egress.test:8080" || proxy.User.Username() != buddyAPISubject {
			t.Fatalf("unexpected egress proxy URL: %s", proxy.Redacted())
		}
		token, ok := proxy.User.Password()
		if !ok {
			t.Fatal("egress proxy token is missing")
		}
		return githubOAuthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			requestCount++
			claims, err := egressgateway.VerifyToken(token, secret)
			if err != nil {
				return nil, err
			}
			if claims.Sub != buddyAPISubject || claims.Ns != defaultPrePullNamespace || len(claims.Domains) != 1 || claims.Domains[0] != req.URL.Host || claims.Exp != provider.now().Add(2*time.Minute).Unix() {
				t.Fatalf("unexpected egress claims: %+v for %s", claims, req.URL.Host)
			}
			var payload string
			switch requestCount {
			case 1:
				if req.URL.String() != "https://github.com/login/oauth/access_token" || req.Method != http.MethodPost {
					t.Fatalf("unexpected code exchange request: %s %s", req.Method, req.URL)
				}
				body, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				form, err := url.ParseQuery(string(body))
				if err != nil {
					return nil, err
				}
				for key, want := range map[string]string{"client_id": "client-id", "client_secret": "client-secret", "code": "one-time-code", "redirect_uri": "https://api.buddy.example/callback", "code_verifier": "pkce-verifier"} {
					if form.Get(key) != want {
						t.Fatalf("token exchange field %s=%q want %q", key, form.Get(key), want)
					}
				}
				if req.Header.Get("Authorization") != "" {
					t.Fatal("client secret or code was sent as bearer authentication")
				}
				payload = `{"access_token":"gho_short_lived","scope":"user:email"}`
			case 2:
				if req.URL.String() != "https://api.github.com/user" || req.Method != http.MethodGet {
					t.Fatalf("unexpected user lookup request: %s %s", req.Method, req.URL)
				}
				if req.Header.Get("Authorization") != "Bearer gho_short_lived" {
					t.Fatalf("unexpected user lookup credential header")
				}
				payload = `{"id":123456,"login":"octocat"}`
			case 3:
				if req.URL.String() != "https://api.github.com/user/emails" || req.Method != http.MethodGet {
					t.Fatalf("unexpected emails lookup request: %s %s", req.Method, req.URL)
				}
				if req.Header.Get("Authorization") != "Bearer gho_short_lived" {
					t.Fatalf("unexpected emails lookup credential header")
				}
				payload = `[{"email":"unverified@example.com","primary":false,"verified":false},{"email":"OctoCat@Example.com","primary":true,"verified":true}]`
			default:
				t.Fatalf("unexpected GitHub request %d", requestCount)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(payload)), Request: req}, nil
		})
	}
	account, err := provider.ExchangeCode(t.Context(), "one-time-code", "https://api.buddy.example/callback", "pkce-verifier")
	if err != nil || account.Subject != "123456" || account.Login != "octocat" || account.Email != "octocat@example.com" || !account.EmailVerified || requestCount != 3 {
		t.Fatalf("ExchangeCode() = (%+v), requests=%d, err=%v", account, requestCount, err)
	}
}

func TestGitHubOAuthProviderSendsProxyAuthorizationOnConnect(t *testing.T) {
	hmacSecret := []byte("0123456789abcdef0123456789abcdef")
	var gotProxyAuth string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotProxyAuth = r.Header.Get("Proxy-Authorization")
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()

	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewGitHubOAuthProvider("client-id", "client-secret", hmacSecret)
	if err != nil {
		t.Fatal(err)
	}
	provider.SetProxyConfig(proxyURL.Host, defaultPrePullNamespace)

	_, _ = provider.ExchangeCode(t.Context(), "one-time-code", "https://api.buddy.example/callback", "pkce-verifier")

	if !strings.HasPrefix(gotProxyAuth, "Basic ") {
		t.Fatalf("expected Basic Proxy-Authorization header on CONNECT, got %q", gotProxyAuth)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(gotProxyAuth, "Basic "))
	if err != nil {
		t.Fatal(err)
	}
	user, token, ok := strings.Cut(string(decoded), ":")
	if !ok || user == "" || token == "" {
		t.Fatalf("expected non-empty user:token in Proxy-Authorization, got %q", string(decoded))
	}
	claims, err := egressgateway.VerifyTokenWithSecrets(token, hmacSecret)
	if err != nil {
		t.Fatalf("expected valid egress token, got error: %v", err)
	}
	if claims.Ns != defaultPrePullNamespace || claims.Sub != buddyAPISubject {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}
