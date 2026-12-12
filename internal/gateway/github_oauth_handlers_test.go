package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
)

func TestParseUICallbackAllowlist(t *testing.T) {
	matchers, err := ParseUICallbackAllowlist([]string{
		"https://bsbx.hoangndst.com/auth/github/callback",
		"http://localhost:3000/auth/github/callback",
		"https://buddy-sandboxes-*-hoangndsts-projects.vercel.app/auth/github/callback",
	})
	if err != nil {
		t.Fatalf("valid allowlist rejected: %v", err)
	}
	if len(matchers) != 3 {
		t.Fatalf("expected 3 matchers, got %d", len(matchers))
	}

	for _, invalid := range []string{
		"https://*.vercel.app/auth/github/callback",
		"https://a-*.vercel.app/auth/github/callback",
		"http://buddy-sandboxes-*-hoangndsts-projects.vercel.app/auth/github/callback",
		"https://buddy-sandboxes-*.*.vercel.app/auth/github/callback",
		"https://buddy-sandboxes-*-hoangndsts-projects.vercel.app:*/auth/github/callback",
		"https://user@buddy-sandboxes-*-hoangndsts-projects.vercel.app/auth/github/callback",
		"https://buddy-sandboxes-*-hoangndsts-projects.vercel.app/auth/github/callback?next=/",
		"http://example.com/auth/github/callback",
	} {
		if _, err := ParseUICallbackAllowlist([]string{invalid}); err == nil {
			t.Errorf("invalid allowlist entry %q accepted", invalid)
		}
	}
}

func TestResolveUICallbackAndRedirect(t *testing.T) {
	defaultURL, err := url.Parse("https://bsbx.hoangndst.com/auth/github/callback")
	if err != nil {
		t.Fatal(err)
	}
	h := &GitHubOAuthHandlers{uiCallbackURL: defaultURL}
	if err := h.SetUICallbackAllowlist([]string{
		"http://localhost:3000/auth/github/callback",
		"https://buddy-sandboxes-*-hoangndsts-projects.vercel.app/auth/github/callback",
	}); err != nil {
		t.Fatal(err)
	}

	for _, allowed := range []string{
		"",
		"https://bsbx.hoangndst.com/auth/github/callback",
		"http://localhost:3000/auth/github/callback",
		"https://buddy-sandboxes-git-feat-ui-hoangndsts-projects.vercel.app/auth/github/callback",
	} {
		got, err := h.resolveUICallback(allowed)
		if err != nil {
			t.Errorf("expected %q to be allowed, got error: %v", allowed, err)
			continue
		}
		if allowed == "" && got != defaultURL.String() {
			t.Errorf("expected default %q, got %q", defaultURL.String(), got)
		}
	}

	for _, denied := range []string{
		"https://evil-hoangndsts-projects.vercel.app/auth/github/callback",
		"https://buddy-sandboxes-git-feat-ui-hoangndsts-projects.vercel.app/other/path",
		"https://buddy-sandboxes-a.b-hoangndsts-projects.vercel.app/auth/github/callback",
		"http://localhost:3001/auth/github/callback",
	} {
		if _, err := h.resolveUICallback(denied); err == nil {
			t.Errorf("expected %q to be rejected", denied)
		}
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback", nil)
	preview := "https://buddy-sandboxes-git-pr-67-hoangndsts-projects.vercel.app/auth/github/callback"
	h.redirectOAuthResult(rec, req, "", "state_01234567890123456789012345678901", preview, "handoff-123")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect, got %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	parsed, err := url.Parse(location)
	if err != nil || parsed.Host != "buddy-sandboxes-git-pr-67-hoangndsts-projects.vercel.app" || parsed.Query().Get("handoff_code") != "handoff-123" {
		t.Fatalf("unexpected redirect location: %q", location)
	}
}

type stubOAuthTxStore struct {
	tx       provisioning.OAuthTransaction
	consumed bool
}

func (s *stubOAuthTxStore) AllowGitHubOAuthRequest(context.Context, string) (bool, error) {
	return true, nil
}

func (s *stubOAuthTxStore) CreateOAuthTransaction(context.Context, provisioning.OAuthTransaction, string) error {
	return nil
}

func (s *stubOAuthTxStore) ConsumeOAuthTransaction(context.Context, string) (provisioning.OAuthTransaction, error) {
	s.consumed = true
	return s.tx, nil
}

func (s *stubOAuthTxStore) GetExternalIdentity(context.Context, string, string) (provisioning.ExternalIdentity, error) {
	return provisioning.ExternalIdentity{}, nil
}

func (s *stubOAuthTxStore) LinkExternalIdentity(context.Context, string, string, string, string) error {
	return nil
}

func (s *stubOAuthTxStore) Reserve(context.Context, provisioning.ReservationRequest, provisioning.AdmissionConfig) (provisioning.Operation, bool, error) {
	return provisioning.Operation{}, false, nil
}

func (s *stubOAuthTxStore) CreateBrowserHandoff(context.Context, provisioning.BrowserHandoff, string) error {
	return nil
}

func (s *stubOAuthTxStore) ConsumeBrowserHandoff(context.Context, string, string) (provisioning.BrowserHandoff, error) {
	return provisioning.BrowserHandoff{}, nil
}

func (s *stubOAuthTxStore) CreateLoginAttempt(context.Context, string, string, string, time.Time) error {
	return nil
}

func (s *stubOAuthTxStore) GetLoginAttempt(context.Context, string, string) (provisioning.LoginAttempt, error) {
	return provisioning.LoginAttempt{}, nil
}

func (s *stubOAuthTxStore) GetOperation(context.Context, string) (provisioning.Operation, error) {
	return provisioning.Operation{}, nil
}

func TestCallbackDenialPreservesSelectedUICallback(t *testing.T) {
	defaultURL, err := url.Parse("https://bsbx.hoangndst.com/auth/github/callback")
	if err != nil {
		t.Fatal(err)
	}
	selected := "http://localhost:3000/auth/github/callback"
	store := &stubOAuthTxStore{
		tx: provisioning.OAuthTransaction{
			ID:         "oauth_tx123",
			UICallback: selected,
		},
	}
	h := &GitHubOAuthHandlers{
		store:         store,
		uiCallbackURL: defaultURL,
	}
	if err := h.SetUICallbackAllowlist([]string{selected}); err != nil {
		t.Fatal(err)
	}

	state := "state_01234567890123456789012345678901"
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?error=access_denied&state="+state, nil)
	req.RemoteAddr = "192.0.2.10:12345"
	rec := httptest.NewRecorder()
	h.Callback(rec, req)

	if !store.consumed {
		t.Fatal("expected OAuth transaction to be consumed on provider denial")
	}
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect, got %d", rec.Code)
	}
	location := rec.Header().Get("Location")
	parsed, err := url.Parse(location)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != httpScheme || parsed.Host != "localhost:3000" || parsed.Path != "/auth/github/callback" || parsed.Query().Get("error") != "authorization_failed" || parsed.Query().Get("state") != state {
		t.Fatalf("expected redirect to selected callback with error, got %q", location)
	}
}
