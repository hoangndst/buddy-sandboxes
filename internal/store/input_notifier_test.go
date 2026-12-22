package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestResolveListenDatabaseURL(t *testing.T) {
	t.Setenv("BUDDY_DATABASE_LISTEN_URL", "postgres://direct:5432/buddy")
	t.Setenv("BUDDY_DATABASE_URL", "postgres://pooled:6432/buddy")
	if got := ResolveListenDatabaseURL("postgres://arg:5432/buddy"); got != "postgres://direct:5432/buddy" {
		t.Fatalf("expected BUDDY_DATABASE_LISTEN_URL to win, got %q", got)
	}

	t.Setenv("BUDDY_DATABASE_LISTEN_URL", "")
	if got := ResolveListenDatabaseURL("postgres://arg:5432/buddy"); got != "postgres://arg:5432/buddy" {
		t.Fatalf("expected fallback argument to win, got %q", got)
	}

	if got := ResolveListenDatabaseURL(""); got != "postgres://pooled:6432/buddy" {
		t.Fatalf("expected BUDDY_DATABASE_URL fallback, got %q", got)
	}
}

func TestNotifyBackoffWithJitter(t *testing.T) {
	minB := 250 * time.Millisecond
	maxB := 30 * time.Second

	for attempt := 0; attempt < 10; attempt++ {
		d := notifyBackoffWithJitter(attempt, minB, maxB)
		expected := minB << attempt
		if expected > maxB || expected <= 0 {
			expected = maxB
		}
		lo := time.Duration(float64(expected) * 0.5)
		if d < lo || d > expected {
			t.Fatalf("attempt %d: delay %v outside [%v, %v]", attempt, d, lo, expected)
		}
	}

	// Ensure very large attempt stays capped at maxB.
	if d := notifyBackoffWithJitter(100, minB, maxB); d > maxB || d < maxB/2 {
		t.Fatalf("high attempt delay %v outside [%v, %v]", d, maxB/2, maxB)
	}
}

func TestInputNotificationPointerPayloadSize(t *testing.T) {
	msg := InputNotification{
		ExecID:   strings.Repeat("e", 64),
		ReqID:    strings.Repeat("r", 64),
		EventSeq: 999999,
		NS:       strings.Repeat("n", 63),
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if len(raw) >= 8000 {
		t.Fatalf("pointer notification exceeded PostgreSQL 8KB limit: %d bytes", len(raw))
	}
}

func TestInputNotifierStartStopEmptyDSN(t *testing.T) {
	n := NewInputNotifier(InputNotifierConfig{})
	n.Start(context.Background())
	if err := n.Stop(context.Background()); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
}
