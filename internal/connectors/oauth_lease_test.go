package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
)

type fakeLeaseOAuthBackend struct {
	mu          sync.Mutex
	rec         *OAuthTokenRecord
	leaseOwner  string
	leaseUntil  time.Time
	saveCount   int
	expireCount int
	releaseCnt  int
	saveErr     error
	saveCtxErr  error
}

func (f *fakeLeaseOAuthBackend) LoadOAuthToken(_ context.Context, _, _ string) (*OAuthTokenRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rec == nil {
		return nil, ErrNotFound
	}
	cp := *f.rec
	return &cp, nil
}

func (f *fakeLeaseOAuthBackend) WithLockedOAuthToken(_ context.Context, _, _ string, _ func(context.Context, *OAuthTokenRecord, OAuthTokenLockTx) error) error {
	return errors.New("unexpected WithLockedOAuthToken call when lease backend is implemented")
}

func (f *fakeLeaseOAuthBackend) ClaimRefreshLease(_ context.Context, _, _, owner string, ttl time.Duration) (*OAuthTokenRecord, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rec == nil {
		return nil, false, ErrUnauthorized
	}
	now := time.Now().UTC()
	if f.leaseOwner != "" && f.leaseUntil.After(now) {
		return nil, false, nil
	}
	f.leaseOwner = owner
	f.leaseUntil = now.Add(ttl)
	cp := *f.rec
	return &cp, true, nil
}

func (f *fakeLeaseOAuthBackend) SaveRefreshedWithLease(
	ctx context.Context,
	_, _, owner string,
	accessCT []byte, accessKV int,
	refreshCT []byte, refreshKV int,
	tokenType, scope string,
	expiresAt *time.Time,
) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saveCtxErr = ctx.Err()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if f.saveErr != nil {
		return f.saveErr
	}
	if f.leaseOwner != owner || f.rec.Status != OAuthStatusConnected {
		return ErrUnauthorized
	}
	f.saveCount++
	f.rec.AccessTokenCiphertext = accessCT
	f.rec.AccessTokenKeyVersion = accessKV
	f.rec.RefreshTokenCiphertext = refreshCT
	f.rec.RefreshTokenKeyVersion = refreshKV
	f.rec.TokenType = tokenType
	f.rec.Scope = scope
	f.rec.ExpiresAt = expiresAt
	f.leaseOwner = ""
	f.leaseUntil = time.Time{}
	return nil
}

func (f *fakeLeaseOAuthBackend) MarkExpiredWithLease(ctx context.Context, _, _, owner, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if f.leaseOwner != owner || f.rec.Status != OAuthStatusConnected {
		return ErrUnauthorized
	}
	f.expireCount++
	f.rec.Status = OAuthStatusExpired
	f.rec.RefreshError = reason
	f.leaseOwner = ""
	f.leaseUntil = time.Time{}
	return nil
}

func (f *fakeLeaseOAuthBackend) ReleaseRefreshLease(_ context.Context, _, _, owner string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.leaseOwner == owner {
		f.releaseCnt++
		f.leaseOwner = ""
		f.leaseUntil = time.Time{}
	}
	return nil
}

func newExpiredLeaseRecord(t *testing.T, ks *credentials.KeySet) *OAuthTokenRecord {
	t.Helper()
	expired := time.Now().UTC().Add(-1 * time.Minute)
	accessCT, accessKV, _ := ks.EncryptWithAAD([]byte("old-access"), BuildOAuthAAD(OAuthAADPurposeAccessToken, "ns-1", "ccred_1"))
	refreshCT, refreshKV, _ := ks.EncryptWithAAD([]byte("old-refresh"), BuildOAuthAAD(OAuthAADPurposeRefreshToken, "ns-1", "ccred_1"))
	return &OAuthTokenRecord{
		CredentialID:           "ccred_1",
		Namespace:              "ns-1",
		Status:                 OAuthStatusConnected,
		TokenEndpoint:          "https://auth.example.com/token",
		ClientID:               "client-1",
		AccessTokenCiphertext:  accessCT,
		AccessTokenKeyVersion:  accessKV,
		RefreshTokenCiphertext: refreshCT,
		RefreshTokenKeyVersion: refreshKV,
		TokenType:              "Bearer",
		ExpiresAt:              &expired,
	}
}

func TestOAuthTokenMinter_LeaseSingleWinnerAndWaiter(t *testing.T) {
	ks := newTestKeySet(t)
	var calls atomic.Int32
	srv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(250 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "new-access",
			"refresh_token": "new-refresh",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	})
	defer srv.Close()

	backend := &fakeLeaseOAuthBackend{rec: newExpiredLeaseRecord(t, ks)}
	minter := NewOAuthTokenMinter(backend, ks, srv.opts)

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	tokens := make(chan string, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, err := minter.ResolveAccessToken(context.Background(), "ns-1", "ccred_1")
			if err != nil {
				errs <- err
				return
			}
			tokens <- tok
		}()
	}
	wg.Wait()
	close(errs)
	close(tokens)

	for err := range errs {
		t.Fatalf("unexpected error: %v", err)
	}
	for tok := range tokens {
		if tok != "new-access" {
			t.Fatalf("got token %q, want new-access", tok)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream refresh calls = %d, want 1", calls.Load())
	}
	if backend.saveCount != 1 {
		t.Fatalf("saveCount = %d, want 1", backend.saveCount)
	}
}

func TestOAuthTokenMinter_LeasePermanentErrorMarksExpired(t *testing.T) {
	ks := newTestKeySet(t)
	srv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant"})
	})
	defer srv.Close()

	backend := &fakeLeaseOAuthBackend{rec: newExpiredLeaseRecord(t, ks)}
	minter := NewOAuthTokenMinter(backend, ks, srv.opts)

	if _, err := minter.ResolveAccessToken(context.Background(), "ns-1", "ccred_1"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("got err=%v, want ErrUnauthorized", err)
	}
	if backend.expireCount != 1 || backend.rec.Status != OAuthStatusExpired {
		t.Fatalf("expected token to be marked expired once (expireCount=%d, status=%s)", backend.expireCount, backend.rec.Status)
	}
}

func TestOAuthTokenMinter_LeaseTransientErrorReleasesLease(t *testing.T) {
	ks := newTestKeySet(t)
	srv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	defer srv.Close()

	backend := &fakeLeaseOAuthBackend{rec: newExpiredLeaseRecord(t, ks)}
	minter := NewOAuthTokenMinter(backend, ks, srv.opts)

	if _, err := minter.ResolveAccessToken(context.Background(), "ns-1", "ccred_1"); err == nil {
		t.Fatalf("expected error on 502")
	}
	if backend.releaseCnt != 1 || backend.leaseOwner != "" {
		t.Fatalf("expected lease to be released (releaseCnt=%d, owner=%q)", backend.releaseCnt, backend.leaseOwner)
	}
	if backend.expireCount != 0 || backend.rec.Status != OAuthStatusConnected {
		t.Fatalf("transient failure must not expire token (expireCount=%d, status=%s)", backend.expireCount, backend.rec.Status)
	}
}

type cancelAfterRoundTrip struct {
	base   http.RoundTripper
	cancel context.CancelFunc
}

func (c cancelAfterRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.base.RoundTrip(req)
	if err == nil && c.cancel != nil {
		c.cancel()
	}
	return resp, err
}

func TestOAuthTokenMinter_LeaseSaveDetachedFromCallerCancel(t *testing.T) {
	ks := newTestKeySet(t)
	ctx, cancel := context.WithCancel(context.Background())
	srv := postOAuthTokenFormForTest(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "rotated-access",
			"refresh_token": "rotated-refresh",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	})
	defer srv.Close()

	opts := srv.opts
	opts.transport = cancelAfterRoundTrip{base: opts.transport, cancel: cancel}

	backend := &fakeLeaseOAuthBackend{rec: newExpiredLeaseRecord(t, ks)}
	minter := NewOAuthTokenMinter(backend, ks, opts)

	tok, err := minter.ResolveAccessToken(ctx, "ns-1", "ccred_1")
	if err != nil {
		t.Fatalf("expected rotated refresh save to succeed despite caller cancel, got %v", err)
	}
	if tok != "rotated-access" {
		t.Fatalf("got token %q, want rotated-access", tok)
	}
	if backend.saveCount != 1 || backend.saveCtxErr != nil {
		t.Fatalf("expected detached save context (saveCount=%d, saveCtxErr=%v)", backend.saveCount, backend.saveCtxErr)
	}
}
