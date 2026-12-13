package gateway

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"golang.org/x/time/rate"
)

func TestRateLimiter_AllowAndBlock(t *testing.T) {
	// 2 requests per second with burst of 2
	limiter := NewRateLimiter(rate.Limit(2), 2)

	// First two should succeed immediately
	if !limiter.Allow("user-1") {
		t.Fatal("expected first request to be allowed")
	}
	if !limiter.Allow("user-1") {
		t.Fatal("expected second request to be allowed")
	}

	// Third request immediately should be blocked
	if limiter.Allow("user-1") {
		t.Fatal("expected third request to be blocked")
	}

	// Different user should still be allowed
	if !limiter.Allow("user-2") {
		t.Fatal("expected user-2 request to be allowed independently")
	}
}

func TestRateLimiter_Cleanup(t *testing.T) {
	limiter := NewRateLimiter(rate.Limit(10), 10)
	limiter.ttl = 10 * time.Millisecond

	limiter.Allow("stale-user")
	time.Sleep(20 * time.Millisecond)

	limiter.Cleanup()

	limiter.mu.Lock()
	_, exists := limiter.visitors["stale-user"]
	limiter.mu.Unlock()

	if exists {
		t.Fatal("expected stale-user to be cleaned up after ttl expiration")
	}
}

func TestRateLimitMiddleware(t *testing.T) {
	limiter := NewRateLimiter(rate.Limit(1), 1)

	called := 0
	handler := RateLimitMiddleware(limiter, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	req.RemoteAddr = "192.168.1.1:12345"

	// Request 1: allowed
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec1.Code)
	}

	// Request 2: blocked (429)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusTooManyRequests {
		t.Fatalf("expected status 429, got %d", rec2.Code)
	}
	if rec2.Header().Get("Retry-After") != "1" {
		t.Fatalf("expected Retry-After header 1, got %s", rec2.Header().Get("Retry-After"))
	}
	if ct := rec2.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("expected text/plain Content-Type, got %s", ct)
	}
}

func TestRateLimitMiddleware_PrincipalKeying(t *testing.T) {
	limiter := NewRateLimiter(rate.Limit(1), 1)

	handler := RateLimitMiddleware(limiter, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	ctx1 := context.WithValue(req1.Context(), principalKey, identity.Principal{ID: "user-1", DisplayName: "alice"})
	req1 = req1.WithContext(ctx1)

	// User 1 - first request allowed
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec1.Code)
	}

	// User 1 - second request blocked
	rec1Blocked := httptest.NewRecorder()
	handler.ServeHTTP(rec1Blocked, req1)
	if rec1Blocked.Code != http.StatusTooManyRequests {
		t.Fatalf("expected status 429 for user 1, got %d", rec1Blocked.Code)
	}

	// User 2 - request allowed despite user 1 being blocked
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	ctx2 := context.WithValue(req2.Context(), principalKey, identity.Principal{ID: "user-2", DisplayName: "bob"})
	req2 = req2.WithContext(ctx2)

	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected status 200 for user 2, got %d", rec2.Code)
	}
}

func TestRateLimiter_OpportunisticCleanup(t *testing.T) {
	limiter := NewRateLimiter(rate.Limit(10), 10)
	limiter.ttl = 10 * time.Millisecond

	limiter.Allow("stale-user")
	time.Sleep(20 * time.Millisecond)

	// Simulate 1 minute having passed since last cleanup
	limiter.mu.Lock()
	limiter.lastCleanup = time.Now().Add(-2 * time.Minute)
	limiter.mu.Unlock()

	// Calling Allow for another user triggers opportunistic cleanup of stale-user
	limiter.Allow("active-user")

	limiter.mu.Lock()
	_, existsStale := limiter.visitors["stale-user"]
	_, existsActive := limiter.visitors["active-user"]
	limiter.mu.Unlock()

	if existsStale {
		t.Fatal("expected stale-user to be opportunistically cleaned up on Allow call")
	}
	if !existsActive {
		t.Fatal("expected active-user to be registered")
	}
}

func TestRateLimitMiddleware_SeparateReadWriteAndTrustedProxies(t *testing.T) {
	readLimiter := NewRateLimiter(rate.Limit(1), 2)
	writeLimiter := NewRateLimiter(rate.Limit(1), 1)
	_, trustedNet, err := net.ParseCIDR("10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	handler := RateLimitMiddlewareWithProxies(readLimiter, writeLimiter, []*net.IPNet{trustedNet}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Exhaust write bucket for user-1 without affecting read bucket.
	postReq := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", nil)
	postReq = postReq.WithContext(context.WithValue(postReq.Context(), principalKey, identity.Principal{ID: "user-1"}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, postReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected first POST 200, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, postReq)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected second POST 429, got %d", rec.Code)
	}

	// Reads for user-1 still have full burst 2.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
	getReq = getReq.WithContext(context.WithValue(getReq.Context(), principalKey, identity.Principal{ID: "user-1"}))
	for i := 0; i < 2; i++ {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, getReq)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected GET %d to be 200, got %d", i+1, rec.Code)
		}
	}

	// Trusted proxy resolves client IP from X-Forwarded-For independently.
	proxyReq1 := httptest.NewRequest(http.MethodPost, "/api/v1/invitations/verify", nil)
	proxyReq1.RemoteAddr = "10.1.2.3:4000"
	proxyReq1.Header.Set("X-Forwarded-For", "198.51.100.10")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, proxyReq1)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected first proxied client 200, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, proxyReq1)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected second proxied client 429, got %d", rec.Code)
	}

	proxyReq2 := httptest.NewRequest(http.MethodPost, "/api/v1/invitations/verify", nil)
	proxyReq2.RemoteAddr = "10.1.2.3:4000"
	proxyReq2.Header.Set("X-Forwarded-For", "198.51.100.11")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, proxyReq2)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected distinct proxied client 200, got %d", rec.Code)
	}

	// Untrusted RemoteAddr ignores spoofed X-Forwarded-For.
	untrusted1 := httptest.NewRequest(http.MethodPost, "/api/v1/invitations/verify", nil)
	untrusted1.RemoteAddr = "203.0.113.5:5000"
	untrusted1.Header.Set("X-Forwarded-For", "198.51.100.20")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, untrusted1)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected first untrusted client 200, got %d", rec.Code)
	}
	untrusted2 := httptest.NewRequest(http.MethodPost, "/api/v1/invitations/verify", nil)
	untrusted2.RemoteAddr = "203.0.113.5:5001"
	untrusted2.Header.Set("X-Forwarded-For", "198.51.100.21")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, untrusted2)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected untrusted spoofed header to share RemoteAddr bucket and return 429, got %d", rec.Code)
	}
}
