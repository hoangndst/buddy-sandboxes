package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func withConnectorPrincipal(r *http.Request, userID, nsRole string) *http.Request {
	const ns = "ns-alpha"
	ctx := WithPrincipal(r.Context(), identity.Principal{
		ID:        userID,
		Namespace: ns,
		Role:      identity.RoleUser,
	})
	ctx = WithTenantNamespace(ctx, ns)
	ctx = WithNamespaceRole(ctx, nsRole)
	return r.WithContext(ctx)
}

type memConnectorOAuthStore struct {
	mu             sync.Mutex
	states         map[string]connectors.OAuthStateInput
	launchConsumed map[string]bool
	consumed       map[string]bool
	tokens         map[string]connectors.OAuthConnectedTokenInput
	disconnected   map[string]bool
}

func newMemConnectorOAuthStore() *memConnectorOAuthStore {
	return &memConnectorOAuthStore{
		states:         make(map[string]connectors.OAuthStateInput),
		launchConsumed: make(map[string]bool),
		consumed:       make(map[string]bool),
		tokens:         make(map[string]connectors.OAuthConnectedTokenInput),
		disconnected:   make(map[string]bool),
	}
}

func (m *memConnectorOAuthStore) CreateOAuthState(_ context.Context, in connectors.OAuthStateInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states[string(in.StateHash)] = in
	return nil
}

func (m *memConnectorOAuthStore) ConsumeOAuthLaunchTicket(_ context.Context, ticketHash, bindingCookieHash []byte) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, in := range m.states {
		if string(in.LaunchTicketHash) != string(ticketHash) {
			continue
		}
		if m.launchConsumed[k] || m.consumed[k] || !in.ExpiresAt.After(time.Now()) {
			return "", connectors.ErrOAuthStateInvalid
		}
		m.launchConsumed[k] = true
		in.BindingCookieHash = append([]byte(nil), bindingCookieHash...)
		m.states[k] = in
		return in.AuthorizationURL, nil
	}
	return "", connectors.ErrOAuthStateInvalid
}

func (m *memConnectorOAuthStore) ConsumeOAuthState(_ context.Context, stateHash []byte) (*connectors.OAuthStateRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := string(stateHash)
	in, ok := m.states[key]
	if !ok || m.consumed[key] || !in.ExpiresAt.After(time.Now()) {
		return nil, connectors.ErrOAuthStateInvalid
	}
	m.consumed[key] = true
	var launchConsumedAt *time.Time
	if m.launchConsumed[key] {
		now := time.Now().UTC()
		launchConsumedAt = &now
	}
	return &connectors.OAuthStateRecord{
		StateHash:             in.StateHash,
		Namespace:             in.Namespace,
		UserID:                in.UserID,
		ConnectorID:           in.ConnectorID,
		CredentialID:          in.CredentialID,
		CodeVerifier:          in.CodeVerifier,
		AuthorizationEndpoint: in.AuthorizationEndpoint,
		TokenEndpoint:         in.TokenEndpoint,
		Resource:              in.Resource,
		ClientID:              in.ClientID,
		ClientSecret:          in.ClientSecret,
		RedirectURI:           in.RedirectURI,
		Scope:                 in.Scope,
		ReturnTo:              in.ReturnTo,
		BindingCookieHash:     in.BindingCookieHash,
		LaunchTicketHash:      in.LaunchTicketHash,
		LaunchConsumedAt:      launchConsumedAt,
		ExpiresAt:             in.ExpiresAt,
	}, nil
}

func (m *memConnectorOAuthStore) SaveConnectedOAuthToken(_ context.Context, in connectors.OAuthConnectedTokenInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[in.Namespace+":"+in.CredentialID] = in
	delete(m.disconnected, in.Namespace+":"+in.CredentialID)
	return nil
}

func (m *memConnectorOAuthStore) DisconnectOAuthToken(_ context.Context, namespace, credentialID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := namespace + ":" + credentialID
	delete(m.tokens, key)
	m.disconnected[key] = true
	return nil
}

func TestConnectorOAuthHandlers_RBACAndValidation(t *testing.T) {
	ms := newMemConnectorStore()
	os := newMemConnectorOAuthStore()
	h := NewConnectorHandlers(ms)
	h.SetOAuthStore(os)
	h.SetOAuthConfig("https://api.example.com/api/v1/connectors/oauth/callback", "https://ui.example.com")

	cred, err := ms.CreateConnectorCredential(context.Background(), CreateConnectorCredentialInput{
		ID:        "ccred_oauth1",
		Namespace: "ns-alpha",
		Name:      "oauth-cred",
		AuthType:  connectors.AuthOAuth2,
	})
	if err != nil {
		t.Fatalf("CreateConnectorCredential: %v", err)
	}
	_, err = ms.CreateConnector(context.Background(), CreateConnectorInput{
		ID:           "conn_oauth1",
		Namespace:    "ns-alpha",
		Slug:         "mcp-oauth",
		UpstreamURL:  "https://mcp.example.com/v1",
		CredentialID: cred.ID,
		Kind:         connectors.KindMCP,
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("CreateConnector: %v", err)
	}

	// Member cannot start OAuth.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connectors/mcp-oauth/oauth/start", bytes.NewBufferString(`{"clientId":"cid"}`))
	req = withConnectorPrincipal(req, "user-member", "member")
	rec := httptest.NewRecorder()
	h.StartConnectorOAuthHandler(rec, req, "mcp-oauth")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member start expected 403, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", rec.Header().Get("Cache-Control"))
	}

	// Open redirect returnTo rejected.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/connectors/mcp-oauth/oauth/start", bytes.NewBufferString(`{"clientId":"cid","returnTo":"//evil.com"}`))
	req = withConnectorPrincipal(req, "user-admin", "admin")
	rec = httptest.NewRecorder()
	h.StartConnectorOAuthHandler(rec, req, "mcp-oauth")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("open redirect returnTo expected 400, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Member cannot disconnect OAuth.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/connector-credentials/ccred_oauth1/oauth/disconnect", nil)
	req = withConnectorPrincipal(req, "user-member", "member")
	rec = httptest.NewRecorder()
	h.DisconnectConnectorOAuthHandler(rec, req, "ccred_oauth1")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("member disconnect expected 403, got %d", rec.Code)
	}

	// Admin can disconnect OAuth.
	os.tokens["ns-alpha:ccred_oauth1"] = connectors.OAuthConnectedTokenInput{
		Namespace:    "ns-alpha",
		CredentialID: "ccred_oauth1",
		AccessToken:  "super-secret-access",
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/connector-credentials/ccred_oauth1/oauth/disconnect", nil)
	req = withConnectorPrincipal(req, "user-admin", "admin")
	rec = httptest.NewRecorder()
	h.DisconnectConnectorOAuthHandler(rec, req, "ccred_oauth1")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin disconnect expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret-access") {
		t.Fatal("disconnect response leaked secret")
	}
	if !os.disconnected["ns-alpha:ccred_oauth1"] {
		t.Fatal("expected token to be marked disconnected")
	}
	if _, exists := os.tokens["ns-alpha:ccred_oauth1"]; exists {
		t.Fatal("expected token to be wiped on disconnect")
	}
}

func TestConnectorOAuthCallback_StateChecksAndSpoofedQuery(t *testing.T) {
	os := newMemConnectorOAuthStore()
	h := NewConnectorHandlers(newMemConnectorStore())
	h.SetOAuthStore(os)
	h.SetOAuthConfig("https://api.example.com/api/v1/connectors/oauth/callback", "https://ui.example.com")

	// Missing state -> 400 with security headers.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback?code=abc", nil)
	rec := httptest.NewRecorder()
	h.OAuthCallbackHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing state expected 400, got %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing Cache-Control: no-store")
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("missing Referrer-Policy: no-referrer")
	}

	// Expired state -> 400.
	expState, expHash, _ := connectors.GenerateOAuthState()
	_ = os.CreateOAuthState(context.Background(), connectors.OAuthStateInput{
		StateHash:    expHash,
		Namespace:    "ns-alpha",
		CredentialID: "ccred_1",
		ExpiresAt:    time.Now().Add(-time.Minute),
	})
	req = httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback?code=abc&state="+url.QueryEscape(expState), nil)
	rec = httptest.NewRecorder()
	h.OAuthCallbackHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expired state expected 400, got %d", rec.Code)
	}

	// Valid state with provider error consumes state and redirects safely; replay fails with 400.
	rawState, hash, _ := connectors.GenerateOAuthState()
	_ = os.CreateOAuthState(context.Background(), connectors.OAuthStateInput{
		StateHash:    hash,
		Namespace:    "ns-alpha",
		CredentialID: "ccred_1",
		ReturnTo:     "/connectors",
		ExpiresAt:    time.Now().Add(5 * time.Minute),
	})
	req = httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback?error=access_denied&namespace=ns-evil&credential_id=evil&redirect_uri=https://evil.com&state="+url.QueryEscape(rawState), nil)
	rec = httptest.NewRecorder()
	h.OAuthCallbackHandler(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 redirect, got %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "https://ui.example.com/connectors?") {
		t.Fatalf("unexpected redirect location %q", loc)
	}
	if strings.Contains(loc, "evil") {
		t.Fatalf("redirect leaked spoofed query params: %q", loc)
	}

	// Replay same state -> 400.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback?error=access_denied&state="+url.QueryEscape(rawState), nil)
	rec = httptest.NewRecorder()
	h.OAuthCallbackHandler(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("replayed state expected 400, got %d", rec.Code)
	}
}

func TestSessionRoutePolicy_OAuthExactSixSegments(t *testing.T) {
	allowed := [][2]string{
		{http.MethodPost, "/api/v1/connectors/github-mcp/oauth/start"},
		{http.MethodPost, "/api/v1/connector-credentials/ccred_123/oauth/disconnect"},
	}
	for _, tc := range allowed {
		if !sessionRouteAllowed(tc[0], tc[1]) {
			t.Errorf("expected %s %s to be allowed", tc[0], tc[1])
		}
	}

	denied := [][2]string{
		{http.MethodGet, "/api/v1/connectors/github-mcp/oauth/start"},
		{http.MethodPost, "/api/v1/connectors/github-mcp/oauth/start/extra"},
		{http.MethodPost, "/api/v1/connectors/github-mcp/oauth/disconnect"},
		{http.MethodGet, "/api/v1/connector-credentials/ccred_123/oauth/disconnect"},
		{http.MethodPost, "/api/v1/connector-credentials/ccred_123/oauth/start"},
		{http.MethodPost, "/api/v1/connector-credentials/ccred_123/oauth/disconnect/extra"},
	}
	for _, tc := range denied {
		if sessionRouteAllowed(tc[0], tc[1]) {
			t.Errorf("expected %s %s to be denied", tc[0], tc[1])
		}
	}
}

func TestConnectorCredentialUpdate_RejectsOAuth2Switch(t *testing.T) {
	ms := newMemConnectorStore()
	h := NewConnectorHandlers(ms)
	cred, _ := ms.CreateConnectorCredential(context.Background(), CreateConnectorCredentialInput{
		ID:        "ccred_b1",
		Namespace: "ns-alpha",
		Name:      "bearer-cred",
		AuthType:  connectors.AuthBearer,
		Value:     "tok",
	})
	body, _ := json.Marshal(map[string]any{"authType": "oauth2"})
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/connector-credentials/"+cred.ID, bytes.NewReader(body))
	req = withConnectorPrincipal(req, "user-admin", "admin")
	rec := httptest.NewRecorder()
	h.UpdateCredentialHandler(rec, req, cred.ID)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 switching authType to oauth2, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestConnectorOAuthCallback_NoRouteCollision(t *testing.T) {
	srv := NewServer(Config{
		ConnectorStore:      newMemConnectorStore(),
		ConnectorOAuthStore: newMemConnectorOAuthStore(),
		OAuthCallbackURL:    "https://api.example.com/api/v1/connectors/oauth/callback",
		OAuthUIRedirectURL:  "https://ui.example.com",
	})
	// Unauthenticated request to callback must reach OAuthCallbackHandler (400 missing state), NOT 401 auth middleware.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback", nil)
	rec := httptest.NewRecorder()
	srv.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected unauthenticated callback to return 400 missing state, got %d body=%s", rec.Code, rec.Body.String())
	}
}

type memCatalogOAuthClientStore struct {
	*memConnectorOAuthStore
	clientID     string
	clientSecret string
	scope        string
	calls        int
}

func (m *memCatalogOAuthClientStore) SetCatalogOAuthClientSecret(_ context.Context, _, secret string) error {
	m.clientSecret = secret
	return nil
}

func (m *memCatalogOAuthClientStore) GetCatalogOAuthClient(_ context.Context, _ string) (string, string, string, error) {
	m.calls++
	return m.clientID, m.clientSecret, m.scope, nil
}

func TestResolveOAuthClientCredentials_BlocksSpoofedUpstreamURL(t *testing.T) {
	catStore := newMemCatalogStore()
	_, err := catStore.CreateConnectorCatalog(context.Background(), store.ConnectorCatalogEntry{
		ID:                 "cat_vercel",
		Slug:               "vercel",
		DisplayName:        "Vercel",
		Kind:               connectors.KindMCP,
		DefaultUpstreamURL: "https://mcp.vercel.com",
		DefaultAuthType:    connectors.AuthOAuth2,
		Enabled:            true,
	})
	if err != nil {
		t.Fatalf("CreateConnectorCatalog: %v", err)
	}
	oauthStore := &memCatalogOAuthClientStore{
		memConnectorOAuthStore: newMemConnectorOAuthStore(),
		clientID:               "cl_platform",
		clientSecret:           "sec_platform",
		scope:                  "openid",
	}
	h := NewConnectorHandlers(newMemConnectorStore())
	h.SetCatalogStore(catStore)
	h.SetOAuthStore(oauthStore)
	disc := &connectors.OAuthDiscoveryResult{}

	// Spoofed upstream URL MUST NOT receive platform default client credentials.
	_, _, _, code, _ := h.resolveOAuthClientCredentials(context.Background(), StartConnectorOAuthRequest{}, "vercel", "https://attacker.example/mcp", disc)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 when spoofed upstreamUrl cannot use catalog defaults and DCR absent, got %d", code)
	}
	if oauthStore.calls != 0 {
		t.Fatalf("expected catalog secret store never to be called for spoofed upstreamUrl, got %d calls", oauthStore.calls)
	}

	// Matching upstream URL receives catalog default client credentials.
	cid, sec, sc, code, _ := h.resolveOAuthClientCredentials(context.Background(), StartConnectorOAuthRequest{}, "vercel", "https://mcp.vercel.com/", disc)
	if code != 0 || cid != "cl_platform" || sec != "sec_platform" || sc != "openid" {
		t.Fatalf("expected matching upstreamUrl to use catalog defaults, got cid=%q sec=%q sc=%q code=%d", cid, sec, sc, code)
	}
}

func TestConnectorOAuthRedirectAllowlist(t *testing.T) {
	allowlist := []string{
		"https://bsbx.hoangndst.com",
		"http://localhost:3000",
		"https://buddy-sandboxes-*-hoangndsts-projects.vercel.app",
		"https://*--buddy-sandboxes.amplify.app",
	}

	h := NewConnectorHandlers(newMemConnectorStore())
	h.SetOAuthConfig("https://buddy-sbx.hoangndst.com/api/v1/connectors/oauth/callback", "https://bsbx.hoangndst.com")
	h.SetOAuthUIRedirectAllowlist(allowlist)

	cases := []struct {
		name     string
		origin   string
		returnTo string
		wantLoc  string
	}{
		{
			name:     "exact localhost origin",
			origin:   "http://localhost:3000",
			returnTo: "/connectors/vercel",
			wantLoc:  "http://localhost:3000/connectors/vercel?oauth=connected",
		},
		{
			name:     "vercel preview wildcard",
			origin:   "https://buddy-sandboxes-abc123-hoangndsts-projects.vercel.app",
			returnTo: "/connectors/cloudflare",
			wantLoc:  "https://buddy-sandboxes-abc123-hoangndsts-projects.vercel.app/connectors/cloudflare?oauth=connected",
		},
		{
			name:     "amplify preview wildcard",
			origin:   "https://pr-42--buddy-sandboxes.amplify.app",
			returnTo: "/connectors",
			wantLoc:  "https://pr-42--buddy-sandboxes.amplify.app/connectors?oauth=connected",
		},
		{
			name:     "disallowed origin falls back to default",
			origin:   "https://evil.com",
			returnTo: "/connectors/vercel",
			wantLoc:  "https://bsbx.hoangndst.com/connectors/vercel?oauth=connected",
		},
		{
			name:     "disallowed stored absolute url falls back to default",
			origin:   "",
			returnTo: "https://evil.com/steal",
			wantLoc:  "https://bsbx.hoangndst.com?oauth=connected",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stored := tc.returnTo
			if tc.origin != "" && isAllowedOAuthUIOrigin(tc.origin, allowlist) {
				stored = tc.origin + tc.returnTo
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback", nil)
			h.redirectOAuthResult(rec, req, stored, "connected", "")
			if rec.Code != http.StatusFound {
				t.Fatalf("status = %d, want 302", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != tc.wantLoc {
				t.Fatalf("Location = %q, want %q", got, tc.wantLoc)
			}
		})
	}
}

func TestConnectorOAuthLaunchTicketAndBindingCookie(t *testing.T) {
	seedState := func(t *testing.T, launchConsumed bool) (*ConnectorHandlers, string, string, *http.Cookie) {
		t.Helper()
		ms := newMemConnectorOAuthStore()
		h := NewConnectorHandlers(newMemConnectorStore())
		h.SetOAuthStore(ms)
		h.SetOAuthConfig("https://buddy-sbx.hoangndst.com/api/v1/connectors/oauth/callback", "https://bsbx.hoangndst.com")

		rawState, stateHash, err := connectors.GenerateOAuthState()
		if err != nil {
			t.Fatalf("GenerateOAuthState: %v", err)
		}
		rawTicket, ticketHash, err := connectors.GenerateOAuthState()
		if err != nil {
			t.Fatalf("GenerateOAuthState ticket: %v", err)
		}
		authURL := "https://auth.example.com/authorize?state=" + rawState
		if err := ms.CreateOAuthState(context.Background(), connectors.OAuthStateInput{
			StateHash:             stateHash,
			Namespace:             "ns-alpha",
			UserID:                "user-1",
			ConnectorID:           "conn-1",
			CredentialID:          "cred-1",
			CodeVerifier:          "verifier",
			AuthorizationEndpoint: "https://auth.example.com/authorize",
			TokenEndpoint:         "https://auth.example.com/token",
			ClientID:              "client-1",
			RedirectURI:           "https://buddy-sbx.hoangndst.com/api/v1/connectors/oauth/callback",
			ReturnTo:              "https://bsbx.hoangndst.com/connectors/vercel",
			LaunchTicketHash:      ticketHash,
			AuthorizationURL:      authURL,
			ExpiresAt:             time.Now().UTC().Add(5 * time.Minute),
		}); err != nil {
			t.Fatalf("CreateOAuthState: %v", err)
		}

		var cookie *http.Cookie
		if launchConsumed {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/launch?ticket="+rawTicket, nil)
			h.OAuthLaunchHandler(rec, req)
			if rec.Code != http.StatusFound {
				t.Fatalf("launch status = %d, want 302 (body=%s)", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Location"); got != authURL {
				t.Fatalf("launch Location = %q, want %q", got, authURL)
			}
			for _, c := range rec.Result().Cookies() {
				if c.Name == oauthBindingCookie {
					cookie = c
				}
			}
			if cookie == nil || cookie.Value == "" || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
				t.Fatalf("unexpected binding cookie: %+v", cookie)
			}
		}
		return h, rawState, rawTicket, cookie
	}

	t.Run("launch ticket is single-use", func(t *testing.T) {
		h, _, rawTicket, _ := seedState(t, true)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/launch?ticket="+rawTicket, nil)
		h.OAuthLaunchHandler(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("replay launch status = %d, want 400", rec.Code)
		}
	})

	t.Run("callback rejects state that skipped launch", func(t *testing.T) {
		h, rawState, _, _ := seedState(t, false)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback?state="+rawState+"&error=access_denied", nil)
		h.OAuthCallbackHandler(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("callback rejects missing binding cookie", func(t *testing.T) {
		h, rawState, _, _ := seedState(t, true)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback?state="+rawState+"&error=access_denied", nil)
		h.OAuthCallbackHandler(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("callback rejects mismatched binding cookie", func(t *testing.T) {
		h, rawState, _, _ := seedState(t, true)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback?state="+rawState+"&error=access_denied", nil)
		req.AddCookie(&http.Cookie{Name: oauthBindingCookie, Value: "wrong-value"})
		h.OAuthCallbackHandler(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("callback accepts valid binding cookie and clears it", func(t *testing.T) {
		h, rawState, _, cookie := seedState(t, true)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/connectors/oauth/callback?state="+rawState+"&error=access_denied", nil)
		req.AddCookie(cookie)
		h.OAuthCallbackHandler(rec, req)
		if rec.Code != http.StatusFound {
			t.Fatalf("status = %d, want 302 (body=%s)", rec.Code, rec.Body.String())
		}
		var cleared bool
		for _, c := range rec.Result().Cookies() {
			if c.Name == oauthBindingCookie && c.MaxAge == -1 {
				cleared = true
			}
		}
		if !cleared {
			t.Fatalf("expected binding cookie to be cleared on callback")
		}
	})
}

func TestOAuthClientMetadataDocumentAndFallback(t *testing.T) {
	const cbURL = "https://buddy-sbx.example.com/api/v1/connectors/oauth/callback"
	const wantClientID = "https://buddy-sbx.example.com/.well-known/oauth-client-metadata.json"

	t.Run("serves CIMD JSON derived from callback URL", func(t *testing.T) {
		h := &ConnectorHandlers{oauthCallbackURL: cbURL}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, connectors.OAuthWellKnownClientMetadata, nil)
		h.OAuthClientMetadataHandler(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		var got connectors.OAuthClientMetadata
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode CIMD JSON: %v", err)
		}
		if got.ClientID != wantClientID {
			t.Fatalf("client_id = %q, want %q", got.ClientID, wantClientID)
		}
		if len(got.RedirectURIs) != 1 || got.RedirectURIs[0] != cbURL {
			t.Fatalf("redirect_uris = %v, want [%s]", got.RedirectURIs, cbURL)
		}
		if got.TokenEndpointAuthMethod != "none" {
			t.Fatalf("token_endpoint_auth_method = %q, want none", got.TokenEndpointAuthMethod)
		}
	})

	t.Run("returns 404 when callback URL is non-HTTPS or empty", func(t *testing.T) {
		for _, bad := range []string{"", "http://localhost:8080/api/v1/connectors/oauth/callback"} {
			h := &ConnectorHandlers{oauthCallbackURL: bad}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, connectors.OAuthWellKnownClientMetadata, nil)
			h.OAuthClientMetadataHandler(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("callbackURL=%q: status = %d, want 404", bad, rec.Code)
			}
		}
	})

	t.Run("prefers CIMD over DCR when supported", func(t *testing.T) {
		h := &ConnectorHandlers{oauthCallbackURL: cbURL}
		disc := &connectors.OAuthDiscoveryResult{
			AuthorizationEndpoint:             "https://auth.example.com/authorize",
			TokenEndpoint:                     "https://auth.example.com/token",
			RegistrationEndpoint:              "https://auth.example.com/register",
			ClientIDMetadataDocumentSupported: true,
			ScopesSupported:                   []string{"openid"},
		}
		cid, csec, scope, status, errMsg := h.resolveOAuthClientCredentials(context.Background(), StartConnectorOAuthRequest{}, "", "https://mcp.example.com", disc)
		if status != 0 || errMsg != "" {
			t.Fatalf("unexpected error: status=%d msg=%q", status, errMsg)
		}
		if cid != wantClientID || csec != "" || scope != "openid" {
			t.Fatalf("got (%q, %q, %q), want (%q, \"\", \"openid\")", cid, csec, scope, wantClientID)
		}
	})

	t.Run("manual clientId overrides CIMD", func(t *testing.T) {
		h := &ConnectorHandlers{oauthCallbackURL: cbURL}
		disc := &connectors.OAuthDiscoveryResult{
			ClientIDMetadataDocumentSupported: true,
			ScopesSupported:                   []string{"openid"},
		}
		cid, csec, _, status, errMsg := h.resolveOAuthClientCredentials(context.Background(), StartConnectorOAuthRequest{
			ClientID:     "manual-id",
			ClientSecret: "manual-secret",
		}, "", "https://mcp.example.com", disc)
		if status != 0 || errMsg != "" {
			t.Fatalf("unexpected error: status=%d msg=%q", status, errMsg)
		}
		if cid != "manual-id" || csec != "manual-secret" {
			t.Fatalf("got (%q, %q), want (manual-id, manual-secret)", cid, csec)
		}
	})
}
