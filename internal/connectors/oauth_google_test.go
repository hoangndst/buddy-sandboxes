package connectors

import (
	"net/url"
	"testing"
)

func TestBuildOAuthAuthorizationURLGoogleOfflineParams(t *testing.T) {
	googleURL, err := BuildOAuthAuthorizationURL(
		"https://accounts.google.com/o/oauth2/v2/auth",
		"client-id",
		"https://api.example.com/callback",
		"state123",
		"challenge123",
		"https://www.googleapis.com/auth/gmail.modify",
		"",
	)
	if err != nil {
		t.Fatalf("google BuildOAuthAuthorizationURL: %v", err)
	}
	parsed, err := url.Parse(googleURL)
	if err != nil {
		t.Fatalf("parse google URL: %v", err)
	}
	if got := parsed.Query().Get("access_type"); got != "offline" {
		t.Fatalf("access_type = %q, want offline", got)
	}
	if got := parsed.Query().Get("prompt"); got != "consent" {
		t.Fatalf("prompt = %q, want consent", got)
	}

	otherURL, err := BuildOAuthAuthorizationURL(
		"https://github.com/login/oauth/authorize",
		"client-id",
		"https://api.example.com/callback",
		"state123",
		"challenge123",
		"repo",
		"",
	)
	if err != nil {
		t.Fatalf("non-google BuildOAuthAuthorizationURL: %v", err)
	}
	otherParsed, err := url.Parse(otherURL)
	if err != nil {
		t.Fatalf("parse non-google URL: %v", err)
	}
	if otherParsed.Query().Get("access_type") != "" || otherParsed.Query().Get("prompt") != "" {
		t.Fatalf("unexpected google-only params on non-google URL: %s", otherURL)
	}
}
