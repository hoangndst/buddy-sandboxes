package gateway

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// RateLimiter manages token-bucket rate limiters per client key.
type RateLimiter struct {
	mu          sync.Mutex
	visitors    map[string]*visitor
	limit       rate.Limit
	burst       int
	ttl         time.Duration
	lastCleanup time.Time
}

type visitor struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// NewRateLimiter creates a new per-client token-bucket rate limiter.
// r: sustained requests per second (e.g. rate.Every(time.Second) or rate.Limit(1.0) for 60 RPM).
// burst: maximum burst token allowance.
func NewRateLimiter(r rate.Limit, burst int) *RateLimiter {
	return &RateLimiter{
		visitors:    make(map[string]*visitor),
		limit:       r,
		burst:       burst,
		ttl:         5 * time.Minute,
		lastCleanup: time.Now(),
	}
}

func (rl *RateLimiter) cleanupLocked(now time.Time) {
	cutoff := now.Add(-rl.ttl)
	for k, v := range rl.visitors {
		if v.lastSeen.Before(cutoff) {
			delete(rl.visitors, k)
		}
	}
	rl.lastCleanup = now
}

// Allow reports whether an event may happen now for key.
func (rl *RateLimiter) Allow(key string) bool {
	allowed, _ := rl.AllowWithRetry(key)
	return allowed
}

// AllowWithRetry reports whether an event may happen now for key, and if not,
// returns the duration until the next token is available without consuming future capacity.
func (rl *RateLimiter) AllowWithRetry(key string) (bool, time.Duration) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	if now.Sub(rl.lastCleanup) >= time.Minute {
		rl.cleanupLocked(now)
	}

	v, exists := rl.visitors[key]
	if !exists {
		v = &visitor{limiter: rate.NewLimiter(rl.limit, rl.burst), lastSeen: now}
		rl.visitors[key] = v
	} else {
		v.lastSeen = now
	}

	res := v.limiter.ReserveN(now, 1)
	if !res.OK() {
		return false, time.Minute
	}
	if delay := res.DelayFrom(now); delay > 0 {
		res.CancelAt(now)
		return false, delay
	}
	return true, 0
}

// Cleanup removes stale visitor records whose last access exceeds ttl.
func (rl *RateLimiter) Cleanup() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.cleanupLocked(time.Now())
}

// RateLimitMiddleware returns an HTTP middleware enforcing per-principal token-bucket limits.
func RateLimitMiddleware(limiter *RateLimiter, next http.Handler) http.Handler {
	return RateLimitMiddlewareWithProxies(limiter, limiter, nil, next)
}

// RateLimitMiddlewareWithProxies enforces separate read and write rate limiters per client key,
// resolving unauthenticated client IPs through trustedProxies when configured.
func RateLimitMiddlewareWithProxies(readLimiter, writeLimiter *RateLimiter, trustedProxies []*net.IPNet, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limiter := writeLimiter
		if isReadMethod(r.Method) {
			limiter = readLimiter
		}
		if limiter == nil {
			next.ServeHTTP(w, r)
			return
		}
		key := resolveClientKey(r, trustedProxies)
		allowed, retryAfter := limiter.AllowWithRetry(key)
		if !allowed {
			retrySeconds := int(math.Ceil(retryAfter.Seconds()))
			if retrySeconds < 1 {
				retrySeconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(retrySeconds))
			http.Error(w, "rate limit exceeded: please slow down your requests", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isReadMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func resolveClientKey(r *http.Request, trustedProxies []*net.IPNet) string {
	if principal, ok := PrincipalFromContext(r.Context()); ok && principal.ID != "" {
		return "user:" + principal.ID
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if len(trustedProxies) > 0 {
		if resolved := deviceRequestSource(host, r.Header.Get("X-Forwarded-For"), trustedProxies); resolved != "" {
			return "ip:" + resolved
		}
	}
	return "ip:" + host
}
