package identity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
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
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users(id,email,display_name,role) VALUES($1,$2,'Auth Test','admin')", userID, strings.ToLower(userID)+"@example.com"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE id=$1", userID)
		db.Close()
	})
	return NewStore(db.Pool), userID
}

func TestIssueCLITokenRejectsInvalidLifetimeBeforeDatabaseAccess(t *testing.T) {
	store := NewStore(nil)
	for _, lifetime := range []time.Duration{0, -time.Second, 366 * 24 * time.Hour} {
		if _, err := store.IssueCLIToken(context.Background(), "user", "laptop", lifetime); err == nil {
			t.Errorf("IssueCLIToken accepted lifetime %s", lifetime)
		}
	}
}

func TestDeviceUserCodeHasChecksumAndHumanReadableGroups(t *testing.T) {
	code, err := newDeviceUserCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 14 || code[4] != '-' || code[9] != '-' || !validDeviceUserCode(normalizeDeviceCode(code)) {
		t.Fatalf("generated invalid device user code %q", code)
	}
	corrupt := normalizeDeviceCode(code)
	if corrupt[11] == '2' {
		corrupt = corrupt[:11] + "3"
	} else {
		corrupt = corrupt[:11] + "2"
	}
	if validDeviceUserCode(corrupt) {
		t.Fatalf("checksum accepted corrupted device user code %q", corrupt)
	}
}

func TestDeviceAuthorizationIssuesOneCLIThatCanBeConsumedOncePostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	grant, err := s.CreateDeviceAuthorization(t.Context(), "workstation")
	if err != nil {
		t.Fatal(err)
	}
	pending, err := s.PollDeviceAuthorization(t.Context(), grant.DeviceCode)
	if err != nil || pending.Status != "pending" {
		t.Fatalf("initial poll=%+v err=%v", pending, err)
	}
	label, _, _, err := s.InspectDeviceAuthorization(t.Context(), grant.UserCode)
	if err != nil || label != "workstation" {
		t.Fatalf("inspection label=%q err=%v", label, err)
	}
	if err := s.ApproveDeviceAuthorization(t.Context(), grant.UserCode, userID); err != nil {
		t.Fatal(err)
	}
	approved, err := s.PollDeviceAuthorization(t.Context(), grant.DeviceCode)
	if err != nil || approved.Status != "approved" || approved.Token == nil {
		t.Fatalf("approved poll=%+v err=%v", approved, err)
	}
	principal, err := s.Authenticate(t.Context(), approved.Token.Value)
	if err != nil || principal.TokenKind != TokenKindCLI {
		t.Fatalf("authenticate approved CLI credential: principal=%+v err=%v", principal, err)
	}
	replayed, err := s.PollDeviceAuthorization(t.Context(), grant.DeviceCode)
	if err != nil || replayed.Status != "expired" || replayed.Token != nil {
		t.Fatalf("replayed poll=%+v err=%v", replayed, err)
	}
}

func TestDeviceAuthorizationRateLimitIsSharedBySourcePostgres(t *testing.T) {
	s, _ := identityTestStore(t)
	if _, err := s.pool.Exec(t.Context(), `DELETE FROM cli_device_rate_limits WHERE bucket_key='global'`); err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf("test-source-%d", time.Now().UnixNano())
	for i := 0; i < DeviceAuthorizationSourceLimit; i++ {
		allowed, err := s.AllowDeviceAuthorizationRequest(t.Context(), source)
		if err != nil || !allowed {
			t.Fatalf("request %d allowed=%v err=%v, want allowed", i+1, allowed, err)
		}
	}
	allowed, err := s.AllowDeviceAuthorizationRequest(t.Context(), source)
	if err != nil || allowed {
		t.Fatalf("request %d allowed=%v err=%v, want rate limited", DeviceAuthorizationSourceLimit+1, allowed, err)
	}
	allowed, err = s.AllowDeviceAuthorizationRequest(t.Context(), source+"-second")
	if err != nil || !allowed {
		t.Fatalf("different source allowed=%v err=%v, want allowed", allowed, err)
	}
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

func TestRevokedAndDisabledSessionsAreUnauthorizedPostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	revoked, _, err := s.IssueSession(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), revoked.Value); err != nil {
		t.Fatalf("new session did not authenticate: %v", err)
	}
	if err := s.RevokeToken(t.Context(), userID, revoked.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), revoked.Value); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked session error=%v, want unauthorized", err)
	}
	namespace := fmt.Sprintf("disabled-test-%d", time.Now().UnixNano())
	if err := s.EnableNamespace(t.Context(), namespace); err != nil {
		t.Fatal(err)
	}
	disabledUser, err := s.CreateUser(t.Context(), "disabled@example.com", "Disabled Test", namespace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, disabledUser.ID)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM namespace_registry WHERE name=$1`, namespace)
	})
	disabled, _, err := s.IssueSession(t.Context(), disabledUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetDisabled(t.Context(), disabledUser.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), disabled.Value); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("disabled user session error=%v, want unauthorized", err)
	}
}

func TestTokenActiveTracksRevocationExpiryAndDisabledUsersPostgres(t *testing.T) {
	// Keep an independent administrator active while disabling the token owner.
	identityTestStore(t)
	s, userID := identityTestStore(t)
	issued, err := s.IssueCLIToken(t.Context(), userID, "test-client", CLITokenLifetime)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.IssueCLIToken(t.Context(), userID, "second-client", CLITokenLifetime)
	if err != nil {
		t.Fatal(err)
	}
	active, err := s.TokenActive(t.Context(), issued.ID)
	if err != nil || !active {
		t.Fatalf("new CLI credential active=%v err=%v", active, err)
	}
	if err := s.RevokeToken(t.Context(), userID, issued.ID); err != nil {
		t.Fatal(err)
	}
	active, err = s.TokenActive(t.Context(), issued.ID)
	if err != nil || active {
		t.Fatalf("revoked CLI credential active=%v err=%v", active, err)
	}
	states, err := s.TokenStates(t.Context(), []string{issued.ID, second.ID, "missing-token"})
	if err != nil || states[issued.ID] || !states[second.ID] || states["missing-token"] {
		t.Fatalf("batched token states=%v err=%v", states, err)
	}

	if err := s.SetDisabled(t.Context(), userID, true); err != nil {
		t.Fatal(err)
	}
	states, err = s.TokenStates(t.Context(), []string{issued.ID, second.ID})
	if err != nil || states[issued.ID] || states[second.ID] {
		t.Fatalf("credentials for disabled user states=%v err=%v", states, err)
	}
}

func TestUnreadyNamespaceAllowsAuthWhileBlockingMembershipPostgres(t *testing.T) {
	s, _ := identityTestStore(t)
	namespace := fmt.Sprintf("unready-test-%d", time.Now().UnixNano())
	if err := s.EnableNamespace(t.Context(), namespace); err != nil {
		t.Fatal(err)
	}
	user, err := s.CreateUser(t.Context(), "unready@example.com", "Unready Test", namespace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, user.ID)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM namespace_registry WHERE name=$1`, namespace)
	})
	issued, err := s.IssueToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE namespace_registry SET ready=false WHERE name=$1`, namespace); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), issued.Value); err != nil {
		t.Fatalf("expected auth to succeed with unready default namespace: %v", err)
	}
	states, err := s.TokenStates(t.Context(), []string{issued.ID})
	if err != nil || !states[issued.ID] {
		t.Fatalf("unready namespace token states=%v err=%v", states, err)
	}
	if _, _, err := s.IssueSession(t.Context(), user.ID); err != nil {
		t.Fatalf("expected session issuance to succeed: %v", err)
	}
	if _, err := s.IssueCLIToken(t.Context(), user.ID, "test-client", CLITokenLifetime); err != nil {
		t.Fatalf("expected CLI issuance to succeed: %v", err)
	}
	if _, err := s.ResolveActiveNamespaceMembership(t.Context(), namespace, user.ID); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("expected ErrMembershipNotFound for unready namespace, got %v", err)
	}
}

func TestCompleteGitHubLoginAttemptConsumesCapabilityAndIssuesSessionAtomicallyPostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	namespace := fmt.Sprintf("oauth-ready-%d", time.Now().UnixNano())
	attemptID := fmt.Sprintf("attempt_auth_%d", time.Now().UnixNano())
	capability := "github-attempt-capability-for-test"
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO namespace_registry(name,ready) VALUES($1,true)`, namespace); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET role='user',namespace=$2 WHERE id=$1`, userID, namespace); err != nil {
		t.Fatal(err)
	}
	operationID := fmt.Sprintf("op_auth_%d", time.Now().UnixNano())
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO personal_tenant_operations(id,user_id,email,namespace,display_name,source,action,idempotency_key_hash,payload_hash,policy_version,status)
		VALUES($1,$2,$3,$4,'GitHub Test','admin','create_user',decode(repeat('00',32),'hex'),decode(repeat('01',32),'hex'),'v1','ready')`, operationID, userID, strings.ToLower(userID)+"@example.com", namespace); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO login_attempts(id,capability_hash,operation_id,expires_at)
		VALUES($1,$2,$3,$4)`, attemptID, hashToken(capability), operationID, time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = s.pool.Exec(ctx, `DELETE FROM login_attempts WHERE id=$1`, attemptID)
		_, _ = s.pool.Exec(ctx, `DELETE FROM personal_tenant_slots WHERE operation_id=$1`, operationID)
		_, _ = s.pool.Exec(ctx, `DELETE FROM personal_tenant_operations WHERE id=$1`, operationID)
		_, _ = s.pool.Exec(ctx, `DELETE FROM namespace_registry WHERE name=$1`, namespace)
	})
	issued, _, err := s.CompleteGitHubLoginAttempt(t.Context(), attemptID, capability)
	if err != nil {
		t.Fatalf("CompleteGitHubLoginAttempt() error=%v", err)
	}
	principal, err := s.Authenticate(t.Context(), issued.Value)
	if err != nil || principal.ID != userID || principal.TokenKind != TokenKindSession {
		t.Fatalf("issued session principal=%+v err=%v", principal, err)
	}
	if _, _, err := s.CompleteGitHubLoginAttempt(t.Context(), attemptID, capability); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("replayed login completion error=%v, want ErrUnauthorized", err)
	}
	var sessionCount int
	if err := s.pool.QueryRow(t.Context(), `SELECT count(*) FROM auth_tokens WHERE user_id=$1 AND kind='session' AND revoked_at IS NULL`, userID).Scan(&sessionCount); err != nil || sessionCount != 1 {
		t.Fatalf("active sessions=%d err=%v, want one", sessionCount, err)
	}
}

func TestSessionCapRevokesOldestSessionsPostgres(t *testing.T) {
	s, userID := identityTestStore(t)
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	issued := make([]IssuedToken, MaxSessionsPerUser+2)
	for i := range issued {
		now = now.Add(time.Second)
		token, _, err := s.IssueSession(t.Context(), userID)
		if err != nil {
			t.Fatalf("issue session %d: %v", i, err)
		}
		if _, err := s.pool.Exec(t.Context(), `UPDATE auth_tokens SET created_at=$2 WHERE id=$1`, token.ID, now); err != nil {
			t.Fatal(err)
		}
		issued[i] = token
	}
	for i, token := range issued {
		_, err := s.Authenticate(t.Context(), token.Value)
		if i < 2 && err == nil {
			t.Fatalf("old session %d remained valid after cap enforcement", i)
		}
		if i >= 2 && err != nil {
			t.Fatalf("newer session %d was revoked: %v", i, err)
		}
	}
	var active int
	if err := s.pool.QueryRow(t.Context(), `SELECT count(*) FROM auth_tokens
		WHERE user_id=$1 AND kind='session' AND revoked_at IS NULL`, userID).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != MaxSessionsPerUser {
		t.Fatalf("active sessions=%d, want %d", active, MaxSessionsPerUser)
	}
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

//nolint:gocyclo // This integration test covers token ownership and revocation boundaries together.
func TestOwnedTokenListAndRevocationScopePostgres(t *testing.T) {
	s, userA := identityTestStore(t)
	_, userB := identityTestStore(t)
	apiA, err := s.IssueToken(t.Context(), userA)
	if err != nil {
		t.Fatal(err)
	}
	otherA, err := s.IssueToken(t.Context(), userA)
	if err != nil {
		t.Fatal(err)
	}
	sessionA, _, err := s.IssueSession(t.Context(), userA)
	if err != nil {
		t.Fatal(err)
	}
	cliA, err := s.IssueCLIToken(t.Context(), userA, "test workstation", CLITokenLifetime)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(t.Context(), cliA.Value); err != nil {
		t.Fatalf("authenticate CLI credential: %v", err)
	}
	var lastUsed *time.Time
	if err := s.pool.QueryRow(t.Context(), `SELECT last_used_at FROM auth_tokens WHERE id=$1`, cliA.ID).Scan(&lastUsed); err != nil {
		t.Fatal(err)
	}
	if lastUsed == nil {
		t.Fatal("CLI authentication did not record last use")
	}
	apiB, err := s.IssueToken(t.Context(), userB)
	if err != nil {
		t.Fatal(err)
	}
	listed, err := s.ListTokens(t.Context(), userA, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 4 {
		t.Fatalf("user A token count=%d, want 4", len(listed))
	}
	foundLabel := false
	for _, token := range listed {
		if token.ID == apiB.ID {
			t.Fatal("user A token list included user B's token")
		}
		if token.ID == cliA.ID && token.Kind == TokenKindCLI && token.ClientLabel == "test workstation" {
			foundLabel = true
		}
	}
	if !foundLabel {
		t.Fatal("CLI credential listing omitted its client label")
	}
	if revoked, err := s.RevokeOwnedToken(t.Context(), userA, apiB.ID, ""); err != nil || revoked {
		t.Fatalf("user A revoking user B token returned revoked=%v err=%v", revoked, err)
	}
	if revoked, err := s.RevokeOwnedToken(t.Context(), userA, apiA.ID, TokenKindSession); err != nil || revoked {
		t.Fatalf("session-kind revoke of API token returned revoked=%v err=%v", revoked, err)
	}
	if _, err := s.Authenticate(t.Context(), apiA.Value); err != nil {
		t.Fatalf("API token stopped working after rejected session-kind revoke: %v", err)
	}
	if revoked, err := s.RevokeOwnedToken(t.Context(), userA, sessionA.ID, TokenKindSession); err != nil || !revoked {
		t.Fatalf("session revoke returned revoked=%v err=%v", revoked, err)
	}
	if revoked, err := s.RevokeOwnedToken(t.Context(), userA, cliA.ID, "session-owner"); err != nil || !revoked {
		t.Fatalf("session CLI revoke returned revoked=%v err=%v", revoked, err)
	}
	if _, err := s.Authenticate(t.Context(), cliA.Value); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked CLI credential error=%v, want unauthorized", err)
	}
	if _, err := s.Authenticate(t.Context(), sessionA.Value); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked session error=%v, want unauthorized", err)
	}
	if revoked, err := s.RevokeOwnedToken(t.Context(), userA, apiA.ID, ""); err != nil || revoked {
		t.Fatalf("owner API token revoke returned revoked=%v err=%v", revoked, err)
	}
	if _, err := s.Authenticate(t.Context(), apiA.Value); err != nil {
		t.Fatalf("API token stopped working after rejected owner revoke: %v", err)
	}
	if _, err := s.Authenticate(t.Context(), otherA.Value); err != nil {
		t.Fatalf("other API token was affected by own token revoke: %v", err)
	}
	if _, err := s.Authenticate(t.Context(), apiB.Value); err != nil {
		t.Fatalf("user B token was affected by user A operations: %v", err)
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
	edgeTicket, err := s.IssueWSTicket(t.Context(), userID, session.ID, WSPurposeSessionStream, "sandbox/session-1|lease=0|mode=rw|follow=1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RedeemWSTicket(t.Context(), edgeTicket.Value, WSPurposePTY, "sandbox"); err == nil {
		t.Fatal("redeemed ticket with the wrong purpose")
	}
	if _, err := s.RedeemWSTicket(t.Context(), edgeTicket.Value, WSPurposeSessionStream, "sandbox/other|lease=0|mode=rw|follow=1"); err == nil {
		t.Fatal("redeemed ticket with the wrong target")
	}
	if _, err := s.RedeemWSTicket(t.Context(), edgeTicket.Value, WSPurposeSessionStream, "sandbox/session-1|lease=0|mode=rw|follow=1"); err != nil {
		t.Fatalf("correct redemption after rejected attempts: %v", err)
	}
	if _, err := s.RedeemWSTicket(t.Context(), edgeTicket.Value, WSPurposeSessionStream, "sandbox/session-1|lease=0|mode=rw|follow=1"); err == nil {
		t.Fatal("redeemed ticket more than once")
	}
	expiredTicket, err := s.IssueWSTicket(t.Context(), userID, session.ID, WSPurposePTY, "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(31 * time.Second)
	if _, err := s.RedeemWSTicket(t.Context(), expiredTicket.Value, WSPurposePTY, "sandbox"); err == nil {
		t.Fatal("redeemed an expired ticket")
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
