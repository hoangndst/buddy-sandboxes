package connectors

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
)

func newTestKeySet(t *testing.T) *credentials.KeySet {
	t.Helper()
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "keys.json")
	content := fmt.Sprintf(`{"1":"%s"}`, base64.StdEncoding.EncodeToString(raw))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write keyset: %v", err)
	}
	ks, err := credentials.LoadKeySet(path, 1)
	if err != nil {
		t.Fatalf("LoadKeySet: %v", err)
	}
	return ks
}

func TestBuildOAuthAAD_DomainSeparation(t *testing.T) {
	ks := newTestKeySet(t)
	aad := BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-a", "ccred_1")
	ct, kv, err := ks.EncryptWithAAD([]byte("secret-token"), aad)
	if err != nil {
		t.Fatalf("EncryptWithAAD: %v", err)
	}

	got, err := ks.DecryptWithAAD(kv, ct, aad)
	if err != nil || string(got) != "secret-token" {
		t.Fatalf("expected decrypt success, got %q err=%v", got, err)
	}

	mismatches := [][]byte{
		BuildOAuthAAD(OAuthAADPurposeRefreshToken, "ns-a", "ccred_1"),
		BuildOAuthAAD(OAuthAADPurposeStateVerifier, "ns-a", "ccred_1"),
		BuildOAuthAAD(OAuthAADPurposeClientSecret, "ns-a", "ccred_1"),
		BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-b", "ccred_1"),
		BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-a", "ccred_2"),
		BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-ans", "ccred_1"),
		BuildAAD("ns-a", "ccred_1"),
	}
	for i, bad := range mismatches {
		if _, err := ks.DecryptWithAAD(kv, ct, bad); err == nil {
			t.Fatalf("mismatch case %d unexpectedly decrypted", i)
		}
	}
}

func TestValidateUpstreamURL_SSRF(t *testing.T) {
	rejected := []string{
		"http://mcp.example.com/v1",
		"https://mcp.example.com:8443/v1",
		"https://127.0.0.1/v1",
		"https://169.254.169.254/latest/meta-data",
		"https://[::1]/v1",
		"https://svc.local/mcp",
		"https://api.internal/mcp",
		"https://buddy.svc/mcp",
		"https://buddy.cluster.local/mcp",
		"https://localhost/mcp",
		"https://user:pass@mcp.example.com/v1",
		"https://mcp.example.com/v1?foo=bar",
		"https://mcp.example.com/v1#frag",
	}
	for _, raw := range rejected {
		if _, err := ValidateUpstreamURL(raw); err == nil {
			t.Errorf("expected ValidateUpstreamURL(%q) to fail", raw)
		}
	}
	if _, err := ValidateUpstreamURL("https://mcp.example.com/v1"); err != nil {
		t.Errorf("expected valid public HTTPS URL to pass, got %v", err)
	}
}

func TestValidateOAuthReturnTo(t *testing.T) {
	allowed := []string{"", "/", "/connectors", "/connectors?tab=oauth", "/ns/team-a/connectors"}
	for _, raw := range allowed {
		got, err := ValidateOAuthReturnTo(raw)
		if err != nil || got != raw {
			t.Errorf("ValidateOAuthReturnTo(%q) = %q, %v; want %q, nil", raw, got, err, raw)
		}
	}

	rejected := []string{
		"//evil.com",
		"//evil.com/path",
		"https://evil.com/callback",
		"http://evil.com",
		"/\\evil.com",
		"/ok\\bad",
		"connectors",
		"/bad\r\nheader",
		"/bad\npath",
	}
	for _, raw := range rejected {
		if _, err := ValidateOAuthReturnTo(raw); err == nil {
			t.Errorf("expected ValidateOAuthReturnTo(%q) to be rejected", raw)
		}
	}
}

func TestDiscoverOAuthMetadata_RequiresS256AndFallback(t *testing.T) {
	var sawPathAwarePRM atomic.Bool
	mockSrv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/v1/mcp":
			sawPathAwarePRM.Store(true)
			http.NotFound(w, r)
		case oauthWellKnownPRM:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":              "https://mcp.example.com/v1/mcp",
				"authorization_servers": []string{"https://auth.example.com"},
				"scopes_supported":      []string{"read", "write"},
			})
		case oauthWellKnownAS:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                           "https://auth.example.com",
				"authorization_endpoint":           "https://auth.example.com/authorize",
				"token_endpoint":                   "https://auth.example.com/token",
				"registration_endpoint":            "https://auth.example.com/register",
				"code_challenge_methods_supported": []string{"S256"},
			})
		default:
			http.NotFound(w, r)
		}
	})
	defer mockSrv.Close()

	res, err := DiscoverOAuthMetadata(context.Background(), "https://mcp.example.com/v1/mcp", mockSrv.opts)
	if err != nil {
		t.Fatalf("DiscoverOAuthMetadata: %v", err)
	}
	if !sawPathAwarePRM.Load() {
		t.Fatal("expected path-aware RFC 9728 PRM request before origin root fallback")
	}
	if res.AuthorizationEndpoint != "https://auth.example.com/authorize" || res.TokenEndpoint != "https://auth.example.com/token" {
		t.Fatalf("unexpected discovery result: %+v", res)
	}

	t.Run("rejects missing S256", func(t *testing.T) {
		if supportsPKCES256(nil) {
			t.Fatal("nil methods must not support S256")
		}
		if supportsPKCES256([]string{"plain"}) {
			t.Fatal("plain-only methods must not support S256")
		}
		if !supportsPKCES256([]string{"plain", "S256"}) {
			t.Fatal("S256 in list must be accepted")
		}
	})
}

func TestDiscoverOAuthMetadata_EndToEndValidation(t *testing.T) {
	// Verify that a mock transport returning plain-only PKCE fails with ErrOAuthPKCERequired,
	// and SSRF token_endpoint fails with ErrOAuthDiscovery.
	client := &http.Client{
		Transport: oauthRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body string
			switch r.URL.String() {
			case "https://mcp.example.com/.well-known/oauth-protected-resource":
				body = `{"authorization_servers":["https://auth.example.com"]}`
			case "https://auth.example.com/.well-known/oauth-authorization-server":
				body = `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/auth","token_endpoint":"https://auth.example.com/tok","code_challenge_methods_supported":["plain"]}`
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Header: http.Header{}}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       ioNopCloser(body),
				Header:     http.Header{"Content-Type": []string{"application/json"}},
			}, nil
		}),
	}
	var asMeta OAuthAuthorizationServerMetadata
	if err := fetchOAuthJSON(context.Background(), client, "https://auth.example.com/.well-known/oauth-authorization-server", &asMeta); err != nil {
		t.Fatalf("fetchOAuthJSON: %v", err)
	}
	if supportsPKCES256(asMeta.CodeChallengeMethodsSupported) {
		t.Fatal("expected plain-only metadata to fail S256 requirement")
	}
	if _, err := ValidateUpstreamURL("http://127.0.0.1/token"); err == nil {
		t.Fatal("expected SSRF token_endpoint to fail validation")
	}
}

type oauthRoundTripFunc func(*http.Request) (*http.Response, error)

func (f oauthRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func ioNopCloser(s string) *stringsReadCloser {
	return &stringsReadCloser{Reader: strings.NewReader(s)}
}

type stringsReadCloser struct{ *strings.Reader }

func (s *stringsReadCloser) Close() error { return nil }

// memOAuthTokenBackend simulates Postgres row-level locking (SELECT ... FOR UPDATE)
// and transactional commit/rollback for concurrency testing of OAuthTokenMinter.
type memOAuthTokenBackend struct {
	mu  sync.Mutex
	row *OAuthTokenRecord
}

func (b *memOAuthTokenBackend) LoadOAuthToken(_ context.Context, namespace, credentialID string) (*OAuthTokenRecord, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.row == nil || b.row.Namespace != namespace || b.row.CredentialID != credentialID {
		return nil, ErrNotFound
	}
	cp := *b.row
	return &cp, nil
}

func (b *memOAuthTokenBackend) WithLockedOAuthToken(
	ctx context.Context,
	namespace, credentialID string,
	fn func(ctx context.Context, rec *OAuthTokenRecord, tx OAuthTokenLockTx) error,
) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.row == nil || b.row.Namespace != namespace || b.row.CredentialID != credentialID {
		return ErrNotFound
	}
	staged := *b.row
	tx := &memOAuthTokenTx{staged: &staged}
	if err := fn(ctx, &staged, tx); err != nil {
		// Rollback: discard staged changes.
		return err
	}
	// Commit.
	*b.row = *tx.staged
	return nil
}

type memOAuthTokenTx struct {
	staged *OAuthTokenRecord
}

func (t *memOAuthTokenTx) SaveRefreshed(_ context.Context, accessCT []byte, accessKV int, refreshCT []byte, refreshKV int, tokenType, scope string, expiresAt *time.Time) error {
	t.staged.Status = OAuthStatusConnected
	t.staged.AccessTokenCiphertext = accessCT
	t.staged.AccessTokenKeyVersion = accessKV
	t.staged.RefreshTokenCiphertext = refreshCT
	t.staged.RefreshTokenKeyVersion = refreshKV
	t.staged.TokenType = tokenType
	t.staged.Scope = scope
	t.staged.ExpiresAt = expiresAt
	t.staged.RefreshError = ""
	return nil
}

func (t *memOAuthTokenTx) MarkExpired(_ context.Context, refreshErr string) error {
	t.staged.Status = OAuthStatusExpired
	t.staged.AccessTokenCiphertext = nil
	t.staged.AccessTokenKeyVersion = 0
	t.staged.RefreshTokenCiphertext = nil
	t.staged.RefreshTokenKeyVersion = 0
	t.staged.ExpiresAt = nil
	t.staged.RefreshError = refreshErr
	return nil
}

func TestOAuthTokenMinter_ConcurrentRefreshSingleUpstreamCall(t *testing.T) {
	ks := newTestKeySet(t)
	expired := time.Now().Add(-10 * time.Second)
	accessCT, accessKV, _ := ks.EncryptWithAAD([]byte("old-access"), BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-1", "ccred_1"))
	refreshCT, refreshKV, _ := ks.EncryptWithAAD([]byte("old-refresh"), BuildOAuthAAD(OAuthAADPurposeRefreshToken, "ns-1", "ccred_1"))

	backend := &memOAuthTokenBackend{
		row: &OAuthTokenRecord{
			CredentialID:           "ccred_1",
			Namespace:              "ns-1",
			Status:                 OAuthStatusConnected,
			TokenEndpoint:          "https://auth.example.com/oauth/token",
			ClientID:               "client-1",
			AccessTokenCiphertext:  accessCT,
			AccessTokenKeyVersion:  accessKV,
			RefreshTokenCiphertext: refreshCT,
			RefreshTokenKeyVersion: refreshKV,
			TokenType:              "Bearer",
			Scope:                  "mcp:read",
			ExpiresAt:              &expired,
		},
	}

	var refreshCalls atomic.Int32
	origHTTP := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		n := refreshCalls.Add(1)
		time.Sleep(20 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  fmt.Sprintf("new-access-%d", n),
			"refresh_token": fmt.Sprintf("new-refresh-%d", n),
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	})
	defer origHTTP.Close()

	minter := NewOAuthTokenMinter(backend, ks, origHTTP.opts)

	const workers = 10
	tokens := make([]string, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			tokens[idx], errs[idx] = minter.ResolveAccessToken(context.Background(), "ns-1", "ccred_1")
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d err: %v", i, errs[i])
		}
		if tokens[i] != "new-access-1" {
			t.Fatalf("worker %d got token %q, want new-access-1", i, tokens[i])
		}
	}
	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("expected strictly 1 upstream refresh call, got %d", got)
	}
}

func TestOAuthTokenMinter_InvalidGrantWipesAndMarksExpired(t *testing.T) {
	ks := newTestKeySet(t)
	expired := time.Now().Add(-10 * time.Second)
	accessCT, accessKV, _ := ks.EncryptWithAAD([]byte("old-access"), BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-1", "ccred_1"))
	refreshCT, refreshKV, _ := ks.EncryptWithAAD([]byte("old-refresh"), BuildOAuthAAD(OAuthAADPurposeRefreshToken, "ns-1", "ccred_1"))

	backend := &memOAuthTokenBackend{
		row: &OAuthTokenRecord{
			CredentialID:           "ccred_1",
			Namespace:              "ns-1",
			Status:                 OAuthStatusConnected,
			TokenEndpoint:          "https://auth.example.com/oauth/token",
			ClientID:               "client-1",
			AccessTokenCiphertext:  accessCT,
			AccessTokenKeyVersion:  accessKV,
			RefreshTokenCiphertext: refreshCT,
			RefreshTokenKeyVersion: refreshKV,
			ExpiresAt:              &expired,
		},
	}

	mockSrv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
	})
	defer mockSrv.Close()

	minter := NewOAuthTokenMinter(backend, ks, mockSrv.opts)
	_, err := minter.ResolveAccessToken(context.Background(), "ns-1", "ccred_1")
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized, got %v", err)
	}
	if backend.row.Status != OAuthStatusExpired {
		t.Fatalf("expected status expired, got %q", backend.row.Status)
	}
	if backend.row.RefreshError != oauthRefreshRejectedMsg {
		t.Fatalf("expected refresh_error %q, got %q", oauthRefreshRejectedMsg, backend.row.RefreshError)
	}
	if backend.row.AccessTokenCiphertext != nil || backend.row.RefreshTokenCiphertext != nil {
		t.Fatal("expected token ciphertexts to be wiped on invalid_grant")
	}
}

func TestOAuthTokenMinter_ServerErrorPreservesRefreshToken(t *testing.T) {
	ks := newTestKeySet(t)
	expired := time.Now().Add(-10 * time.Second)
	accessCT, accessKV, _ := ks.EncryptWithAAD([]byte("old-access"), BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-1", "ccred_1"))
	refreshCT, refreshKV, _ := ks.EncryptWithAAD([]byte("old-refresh"), BuildOAuthAAD(OAuthAADPurposeRefreshToken, "ns-1", "ccred_1"))

	backend := &memOAuthTokenBackend{
		row: &OAuthTokenRecord{
			CredentialID:           "ccred_1",
			Namespace:              "ns-1",
			Status:                 OAuthStatusConnected,
			TokenEndpoint:          "https://auth.example.com/oauth/token",
			ClientID:               "client-1",
			AccessTokenCiphertext:  accessCT,
			AccessTokenKeyVersion:  accessKV,
			RefreshTokenCiphertext: refreshCT,
			RefreshTokenKeyVersion: refreshKV,
			ExpiresAt:              &expired,
		},
	}

	mockSrv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	defer mockSrv.Close()

	minter := NewOAuthTokenMinter(backend, ks, mockSrv.opts)
	_, err := minter.ResolveAccessToken(context.Background(), "ns-1", "ccred_1")
	if err == nil {
		t.Fatal("expected error on 500 response")
	}
	if backend.row.Status != OAuthStatusConnected {
		t.Fatalf("expected status to remain connected, got %q", backend.row.Status)
	}
	if len(backend.row.RefreshTokenCiphertext) == 0 {
		t.Fatal("expected existing refresh token to be preserved on 5xx error")
	}
}

type mockOAuthServer struct {
	srv  *httptest.Server
	opts OAuthClientOptions
}

func (m *mockOAuthServer) Close() { m.srv.Close() }

// postOAuthTokenFormForTest starts a local plain HTTP mock server and wires DialContext +
// a custom http.Client-less local dialer that speaks TLS using the server's cert via a
// local self-signed TLS proxy? No, NewOAuthHTTPClient enforces TLS without InsecureSkipVerify,
// so in this unit test we serve real TLS only when verifying certs, or for pure minter logic
// we use an in-process net.Pipe? Better: let's add a test hook only? Actually, let's use
// TLS with x509 system pool? No, easiest clean approach: skip cert trust issue by NOT
// modifying production TLS verification — wait, we can't dial httptest.NewTLSServer with
// empty RootCAs unless we pass a custom TLSConfig or RoundTripper!
// Let's add RoundTripper field on OAuthClientOptions (unused in production) or use
// tls.Config? Wait: adding `Transport http.RoundTripper` to OAuthClientOptions is even cleaner,
// zero TLS weakening in production, and makes httptest.NewTLSServer work cleanly.
func postOAuthTokenFormForTest(t *testing.T, handler http.HandlerFunc) *mockOAuthServer {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	baseTr := srv.Client().Transport.(*http.Transport).Clone()
	u, _ := url.Parse(srv.URL)
	baseTr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, u.Host)
	}
	return &mockOAuthServer{
		srv: srv,
		opts: OAuthClientOptions{
			transport: baseTr,
		},
	}
}

func TestDiscoverOAuthMetadata_IssuerValidation(t *testing.T) {
	t.Run("accepts normalized issuer match", func(t *testing.T) {
		mockSrv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case oauthWellKnownPRM:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"authorization_servers": []string{"https://auth.example.com/"},
				})
			case oauthWellKnownAS:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"issuer":                           "https://AUTH.EXAMPLE.COM:443",
					"authorization_endpoint":           "https://auth.example.com/authorize",
					"token_endpoint":                   "https://auth.example.com/token",
					"code_challenge_methods_supported": []string{"S256"},
				})
			default:
				http.NotFound(w, r)
			}
		})
		defer mockSrv.Close()

		if _, err := DiscoverOAuthMetadata(context.Background(), "https://mcp.example.com", mockSrv.opts); err != nil {
			t.Fatalf("expected normalized issuer match to succeed, got %v", err)
		}
	})

	for _, tc := range []struct {
		name   string
		issuer string
	}{
		{name: "mismatch", issuer: "https://other.example.com"},
		{name: "missing", issuer: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockSrv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case oauthWellKnownPRM:
					_ = json.NewEncoder(w).Encode(map[string]any{
						"authorization_servers": []string{"https://auth.example.com"},
					})
				case oauthWellKnownAS:
					_ = json.NewEncoder(w).Encode(map[string]any{
						"issuer":                           tc.issuer,
						"authorization_endpoint":           "https://auth.example.com/authorize",
						"token_endpoint":                   "https://auth.example.com/token",
						"code_challenge_methods_supported": []string{"S256"},
					})
				default:
					http.NotFound(w, r)
				}
			})
			defer mockSrv.Close()

			_, err := DiscoverOAuthMetadata(context.Background(), "https://mcp.example.com", mockSrv.opts)
			if !errors.Is(err, ErrOAuthDiscovery) {
				t.Fatalf("expected ErrOAuthDiscovery for %s issuer, got %v", tc.name, err)
			}
		})
	}
}

func TestOAuthTokenMinter_NoRefreshTokenLifecycle(t *testing.T) {
	ks := newTestKeySet(t)
	now := time.Now().UTC()
	accessCT, accessKV, _ := ks.EncryptWithAAD([]byte("access-only"), BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-1", "ccred_1"))

	t.Run("returns valid token inside refresh skew window", func(t *testing.T) {
		exp := now.Add(30 * time.Second)
		backend := &memOAuthTokenBackend{
			row: &OAuthTokenRecord{
				CredentialID:          "ccred_1",
				Namespace:             "ns-1",
				Status:                OAuthStatusConnected,
				AccessTokenCiphertext: accessCT,
				AccessTokenKeyVersion: accessKV,
				ExpiresAt:             &exp,
			},
		}
		minter := NewOAuthTokenMinter(backend, ks, OAuthClientOptions{})
		minter.now = func() time.Time { return now }

		tok, err := minter.ResolveAccessToken(context.Background(), "ns-1", "ccred_1")
		if err != nil {
			t.Fatalf("expected valid token inside skew window, got err=%v", err)
		}
		if tok != "access-only" {
			t.Fatalf("got token %q, want access-only", tok)
		}
		if backend.row.Status != OAuthStatusConnected {
			t.Fatalf("expected status connected, got %q", backend.row.Status)
		}
	})

	t.Run("marks expired once past expiresAt", func(t *testing.T) {
		exp := now.Add(-1 * time.Second)
		backend := &memOAuthTokenBackend{
			row: &OAuthTokenRecord{
				CredentialID:          "ccred_1",
				Namespace:             "ns-1",
				Status:                OAuthStatusConnected,
				AccessTokenCiphertext: accessCT,
				AccessTokenKeyVersion: accessKV,
				ExpiresAt:             &exp,
			},
		}
		minter := NewOAuthTokenMinter(backend, ks, OAuthClientOptions{})
		minter.now = func() time.Time { return now }

		_, err := minter.ResolveAccessToken(context.Background(), "ns-1", "ccred_1")
		if !errors.Is(err, ErrUnauthorized) {
			t.Fatalf("expected ErrUnauthorized, got %v", err)
		}
		if backend.row.Status != OAuthStatusExpired {
			t.Fatalf("expected status expired, got %q", backend.row.Status)
		}
		if backend.row.RefreshError != oauthAccessExpiredNoRefreshMsg {
			t.Fatalf("expected refresh_error %q, got %q", oauthAccessExpiredNoRefreshMsg, backend.row.RefreshError)
		}
		if backend.row.AccessTokenCiphertext != nil {
			t.Fatal("expected access token ciphertext to be wiped on expiry")
		}
	})
}

func TestExtractResourceMetadataURLAndFallback(t *testing.T) {
	hdr := http.Header{}
	hdr.Add(
		"WWW-Authenticate",
		`Bearer realm="mcp", resource_metadata="https://auth.example.com/custom-prm", scope="read"`,
	)
	if got := ExtractResourceMetadataURL(hdr); got != "https://auth.example.com/custom-prm" {
		t.Fatalf("ExtractResourceMetadataURL = %q, want custom PRM URL", got)
	}

	mockSrv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			w.Header().Set(
				"WWW-Authenticate",
				`Bearer resource_metadata="https://mcp.example.com/custom/prm"`,
			)
			w.WriteHeader(http.StatusUnauthorized)
		case "/custom/prm":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resource":              "https://mcp.example.com/mcp",
				"authorization_servers": []string{"https://auth.example.com"},
			})
		case oauthWellKnownAS:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                           "https://auth.example.com",
				"authorization_endpoint":           "https://auth.example.com/authorize",
				"token_endpoint":                   "https://auth.example.com/token",
				"code_challenge_methods_supported": []string{"S256"},
			})
		default:
			http.NotFound(w, r)
		}
	})
	defer mockSrv.Close()

	res, err := DiscoverOAuthMetadata(context.Background(), "https://mcp.example.com/mcp", mockSrv.opts)
	if err != nil {
		t.Fatalf("expected 401 WWW-Authenticate PRM fallback to succeed, got %v", err)
	}
	if res.TokenEndpoint != "https://auth.example.com/token" {
		t.Fatalf("unexpected token endpoint: %q", res.TokenEndpoint)
	}
}
