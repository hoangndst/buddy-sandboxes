package gateway

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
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
