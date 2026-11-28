package identity

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func identityTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN is required for PostgreSQL integration tests")
	}
	ctx := t.Context()
	db, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err != nil {
		db.Close()
		t.Fatal(err)
	}
	userID := fmt.Sprintf("usr_auth_%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users(id,display_name,role) VALUES($1,'Auth Test','admin')", userID); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE id=$1", userID)
		db.Close()
	})
	return NewStore(db.Pool), userID
}

func TestSessionIdleExpiryAndTouchThrottlePostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	issued, absolute, err := s.IssueSession(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if !absolute.Equal(now.Add(SessionMaxTTL)) {
		t.Fatalf("absolute expiry=%s", absolute)
	}
	p, err := s.Authenticate(t.Context(), issued.Value)
	if err != nil || p.TokenKind != "session" {
		t.Fatalf("authenticate session: %+v %v", p, err)
	}
	var used time.Time
	if err := s.pool.QueryRow(t.Context(), "SELECT last_used_at FROM auth_tokens WHERE id=$1", issued.ID).Scan(&used); err != nil {
		t.Fatal(err)
	}
	now = now.Add(30 * time.Second)
	if _, err := s.Authenticate(t.Context(), issued.Value); err != nil {
		t.Fatal(err)
	}
	var usedAgain time.Time
	if err := s.pool.QueryRow(t.Context(), "SELECT last_used_at FROM auth_tokens WHERE id=$1", issued.ID).Scan(&usedAgain); err != nil {
		t.Fatal(err)
	}
	if !usedAgain.Equal(used) {
		t.Fatal("session touch was not throttled")
	}
	now = now.Add(12 * time.Hour)
	if _, err := s.Authenticate(t.Context(), issued.Value); err == nil {
		t.Fatal("idle session remained valid past its expiry")
	}
}

func TestSessionAbsoluteExpiryPostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	start := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	now := start
	s.SetClock(func() time.Time { return now })
	issued, absolute, err := s.IssueSession(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	for elapsed := 11 * time.Hour; elapsed <= 8*24*time.Hour; elapsed += 11 * time.Hour {
		now = start.Add(elapsed)
		_, err := s.Authenticate(t.Context(), issued.Value)
		if !now.Before(absolute) {
			if err == nil {
				t.Fatalf("session remained valid at absolute expiry %s", absolute)
			}
			return
		}
		if err != nil {
			t.Fatalf("session expired before absolute cap at %s: %v", now, err)
		}
	}
	t.Fatal("test did not cross the absolute expiry")
}

func TestConfiguredAPITokenLifetimePostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	s.SetTokenLifetime(240 * time.Hour)
	issued, err := s.IssueToken(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if !issued.ExpiresAt.Equal(now.Add(240 * time.Hour)) {
		t.Fatalf("expiry=%s", issued.ExpiresAt)
	}
}

func TestLegacyTokenInsertDefaultsToAPIKindPostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	value := "bbt_legacy_old_binary_token"
	id := "legacy-token-id"
	_, err := s.pool.Exec(t.Context(), `INSERT INTO auth_tokens(id,user_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, id, userID, hashToken(value), now.Add(90*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Authenticate(t.Context(), value)
	if err != nil {
		t.Fatal(err)
	}
	if p.TokenKind != TokenKindAPI || p.TokenID != id {
		t.Fatalf("legacy token principal=%+v", p)
	}
}

func TestWSTicketSingleUseAndParentRevocationPostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	session, _, err := s.IssueSession(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := s.IssueWSTicket(t.Context(), userID, session.ID, "pty", "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.RedeemWSTicket(t.Context(), ticket.Value, "pty", "sandbox"); err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if success != 1 {
		t.Fatalf("successful redemptions=%d, want 1", success)
	}
	second, err := s.IssueWSTicket(t.Context(), userID, session.ID, "pty", "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeToken(t.Context(), userID, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RedeemWSTicket(t.Context(), second.Value, "pty", "sandbox"); err == nil {
		t.Fatal("redeemed ticket after parent session revocation")
	}
}

func TestIssueWSTicketPrunesTicketsOlderThanOneHourPostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	session, _, err := s.IssueSession(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	for id, expiry := range map[string]time.Time{
		"old-ticket":    now.Add(-time.Hour - time.Second),
		"recent-ticket": now.Add(-time.Hour + time.Second),
	} {
		_, err := s.pool.Exec(t.Context(), `INSERT INTO ws_tickets(id,ticket_hash,user_id,token_id,purpose,target_id,expires_at,created_at)
			VALUES($1,$2,$3,$4,'pty','sandbox',$5,$6)`, id, []byte(id), userID, session.ID, expiry, now.Add(-2*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.IssueWSTicket(t.Context(), userID, session.ID, "pty", "sandbox"); err != nil {
		t.Fatalf("IssueWSTicket: %v", err)
	}
	var oldExists, recentExists bool
	if err := s.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM ws_tickets WHERE id='old-ticket'), EXISTS(SELECT 1 FROM ws_tickets WHERE id='recent-ticket')`).Scan(&oldExists, &recentExists); err != nil {
		t.Fatal(err)
	}
	if oldExists || !recentExists {
		t.Fatalf("pruned old=%v, preserved recent=%v", !oldExists, recentExists)
	}
}
