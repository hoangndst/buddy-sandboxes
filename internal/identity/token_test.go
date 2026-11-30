package identity

import (
	"testing"
	"time"
)

func TestNewTokenUsesConfiguredLifetime(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	issued, hash, err := newToken(now, 36*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if issued.ExpiresAt != now.Add(36*time.Hour) {
		t.Fatalf("expiry=%s", issued.ExpiresAt)
	}
	if len(hash) != 32 || len(issued.Value) == 0 || issued.Value[:4] != "bbt_" {
		t.Fatal("invalid API token material")
	}
}

func TestSessionTokenLifetimeCapsAtAbsoluteExpiry(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	issued, _, err := newPrefixedToken(SessionPrefix, now, SessionIdleTTL)
	if err != nil {
		t.Fatal(err)
	}
	if issued.ExpiresAt != now.Add(SessionIdleTTL) || now.Add(SessionMaxTTL).Sub(now) != 7*24*time.Hour {
		t.Fatal("unexpected session TTL policy")
	}
}
