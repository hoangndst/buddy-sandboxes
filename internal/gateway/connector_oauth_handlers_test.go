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
	mu           sync.Mutex
	states       map[string]connectors.OAuthStateInput
	consumed     map[string]bool
	tokens       map[string]connectors.OAuthConnectedTokenInput
	disconnected map[string]bool
}

func newMemConnectorOAuthStore() *memConnectorOAuthStore {
	return &memConnectorOAuthStore{
		states:       make(map[string]connectors.OAuthStateInput),
		consumed:     make(map[string]bool),
		tokens:       make(map[string]connectors.OAuthConnectedTokenInput),
		disconnected: make(map[string]bool),
	}
}

func (m *memConnectorOAuthStore) CreateOAuthState(_ context.Context, in connectors.OAuthStateInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.states[string(in.StateHash)] = in
	return nil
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
