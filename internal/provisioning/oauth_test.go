package provisioning

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

func TestGitHubOAuthStateHandoffAndLoginAttemptAreSingleUsePostgres(t *testing.T) {
	s, actorID := provisioningTestStore(t)
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = s.pool.Exec(ctx, `DELETE FROM login_attempts WHERE id='attempt_test_single_use'`)
		_, _ = s.pool.Exec(ctx, `DELETE FROM browser_handoffs WHERE id='handoff_test_single_use'`)
		_, _ = s.pool.Exec(ctx, `DELETE FROM github_oauth_transactions WHERE id='oauth_test_single_use'`)
	})
	now := time.Now().UTC()
	s.SetClock(func() time.Time { return now })
	state := "state_abcdefghijklmnopqrstuvwxyz0123456789"
	code := "handoff_abcdefghijklmnopqrstuvwxyz0123456789"
	verifier := "verifier_abcdefghijklmnopqrstuvwxyz0123456789"
	challengeHash := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeHash[:])
	if err := s.CreateOAuthTransaction(t.Context(), OAuthTransaction{
		ID: "oauth_test_single_use", PKCEVerifierCiphertext: []byte("ciphertext"), PKCEKeyVersion: 1,
		HandoffChallenge: challenge, Intent: "login", UICallback: "https://ui.example.test/auth/callback", ExpiresAt: now.Add(time.Minute),
	}, state); err != nil {
		t.Fatal(err)
	}
	consumed, err := s.ConsumeOAuthTransaction(t.Context(), state)
	if err != nil || consumed.ID != "oauth_test_single_use" {
		t.Fatalf("ConsumeOAuthTransaction() = %+v, %v", consumed, err)
	}
	if _, err := s.ConsumeOAuthTransaction(t.Context(), state); !errors.Is(err, ErrOAuthTransaction) {
		t.Fatalf("second OAuth state consume error=%v, want ErrOAuthTransaction", err)
	}

	op, _, err := s.Reserve(t.Context(), ReservationRequest{
		ActorUserID: actorID, Source: "admin", Action: "create_user", Email: "oauth-test@example.com", DisplayName: "OAuth Test User", IdempotencyKey: actorID + "-oauth-attempt",
	}, AdmissionConfig{Enabled: true, TenantLimit: 1, ConcurrentLimit: 1, PolicyVersion: "test-v1", Policy: testTenantPolicy()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateBrowserHandoff(t.Context(), BrowserHandoff{
		ID: "handoff_test_single_use", VerifierProof: challenge, OperationID: op.ID, Intent: "login", ExpiresAt: now.Add(time.Minute),
	}, code); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConsumeBrowserHandoff(t.Context(), code, "wrong-verifier"); !errors.Is(err, ErrBrowserHandoff) {
		t.Fatalf("wrong verifier error=%v, want ErrBrowserHandoff", err)
	}
	if _, err := s.ConsumeBrowserHandoff(t.Context(), code, verifier); err != nil {
		t.Fatalf("valid verifier failed after rejected attempt: %v", err)
	}
	if _, err := s.ConsumeBrowserHandoff(t.Context(), code, verifier); !errors.Is(err, ErrBrowserHandoff) {
		t.Fatalf("second handoff consume error=%v, want ErrBrowserHandoff", err)
	}

	attemptID, capability := "attempt_test_single_use", "capability_test_single_use"
	if err := s.CreateLoginAttempt(t.Context(), attemptID, capability, op.ID, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	attempt, err := s.GetLoginAttempt(t.Context(), attemptID, capability)
	if err != nil || attempt.Status != "pending" {
		t.Fatalf("GetLoginAttempt() = %+v, %v", attempt, err)
	}
	claim, err := s.Claim(t.Context(), "oauth-test-worker")
	if err != nil || claim == nil {
		t.Fatalf("Claim() = %+v, %v", claim, err)
	}
	expiry := time.Now().Add(time.Minute)
	claim.TenantUID = "tenant-uid"
	claim.NamespaceUID = testNamespaceUID
	claim.VerifiedUntil = &expiry
	if _, err := s.pool.Exec(t.Context(), "UPDATE personal_tenant_operations SET tenant_uid=$1 WHERE id=$2", claim.TenantUID, claim.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Complete(t.Context(), *claim); err != nil {
		t.Fatal(err)
	}
	attempt, err = s.GetLoginAttempt(t.Context(), attemptID, capability)
	if err != nil || attempt.Status != "ready" || attempt.UserID != op.UserID {
		t.Fatalf("ready GetLoginAttempt() = %+v, %v", attempt, err)
	}
}

func TestGitHubOAuthRateLimitIsSharedAcrossSourcesAndWindowsPostgres(t *testing.T) {
	s, actorID := provisioningTestStore(t)
	now := time.Now().UTC()
	s.SetClock(func() time.Time { return now })
	source := actorID + "-oauth-source"
	for request := 1; request <= GitHubOAuthSourceLimit; request++ {
		allowed, err := s.AllowGitHubOAuthRequest(t.Context(), source)
		if err != nil || !allowed {
			t.Fatalf("request %d allowed=%v err=%v", request, allowed, err)
		}
	}
	if allowed, err := s.AllowGitHubOAuthRequest(t.Context(), source); err != nil || allowed {
		t.Fatalf("over-limit request allowed=%v err=%v", allowed, err)
	}
	if allowed, err := s.AllowGitHubOAuthRequest(t.Context(), source+"-other"); err != nil || !allowed {
		t.Fatalf("source limit consumed global bucket: allowed=%v err=%v", allowed, err)
	}
	now = now.Add(time.Minute + time.Second)
	if allowed, err := s.AllowGitHubOAuthRequest(t.Context(), source); err != nil || !allowed {
		t.Fatalf("new rate window allowed=%v err=%v", allowed, err)
	}
}
