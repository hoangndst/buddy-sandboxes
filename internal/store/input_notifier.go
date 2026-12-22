package store

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	defaultNotifyBackoffMin = 250 * time.Millisecond
	defaultNotifyBackoffMax = 30 * time.Second
	defaultNotifyKeepalive  = 30 * time.Second
)

// InputNotifierConfig configures a dedicated PostgreSQL LISTEN/NOTIFY listener.
type InputNotifierConfig struct {
	DSN         string
	Channel     string
	OnNotify    func(InputNotification)
	OnReconnect func()
	MinBackoff  time.Duration
	MaxBackoff  time.Duration
	Keepalive   time.Duration
}

// InputNotifier listens on a dedicated pgx.Conn (separate from Postgres.Pool)
// for pointer-only execution input notifications.
type InputNotifier struct {
	dsn         string
	channel     string
	onNotify    func(InputNotification)
	onReconnect func()
	minBackoff  time.Duration
	maxBackoff  time.Duration
	keepalive   time.Duration

	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewInputNotifier creates a new InputNotifier with sensible defaults.
func NewInputNotifier(cfg InputNotifierConfig) *InputNotifier {
	ch := strings.TrimSpace(cfg.Channel)
	if ch == "" {
		ch = InputNotifyChannel
	}
	minB := cfg.MinBackoff
	if minB <= 0 {
		minB = defaultNotifyBackoffMin
	}
	maxB := cfg.MaxBackoff
	if maxB <= 0 {
		maxB = defaultNotifyBackoffMax
	}
	if maxB < minB {
		maxB = minB
	}
	ka := cfg.Keepalive
	if ka <= 0 {
		ka = defaultNotifyKeepalive
	}
	return &InputNotifier{
		dsn:         strings.TrimSpace(cfg.DSN),
		channel:     ch,
		onNotify:    cfg.OnNotify,
		onReconnect: cfg.OnReconnect,
		minBackoff:  minB,
		maxBackoff:  maxB,
		keepalive:   ka,
	}
}

// Start begins the background listener loop. It is a no-op if DSN is empty or already running.
func (n *InputNotifier) Start(ctx context.Context) {
	if n == nil || n.dsn == "" {
		return
	}
	n.mu.Lock()
	if n.running {
		n.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	n.running = true
	n.cancel = cancel
	n.wg.Add(1)
	n.mu.Unlock()

	go func() {
		defer n.wg.Done()
		n.run(runCtx)
	}()
}

// Stop cancels the listener loop and waits for it to exit or ctx to expire.
func (n *InputNotifier) Stop(ctx context.Context) error {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	if !n.running {
		n.mu.Unlock()
		return nil
	}
	cancel := n.cancel
	n.running = false
	n.cancel = nil
	n.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	done := make(chan struct{})
	go func() {
		n.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (n *InputNotifier) run(ctx context.Context) {
	connCfg, err := pgx.ParseConfig(n.dsn)
	if err != nil {
		slog.Error("input notifier invalid database URL", "channel", n.channel, "err", err)
		return
	}
	listenSQL := "LISTEN " + pgx.Identifier{n.channel}.Sanitize()

	attempt := 0
	for {
		if ctx.Err() != nil {
			return
		}
		if attempt > 0 {
			wait := notifyBackoffWithJitter(attempt-1, n.minBackoff, n.maxBackoff)
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}

		conn, err := pgx.ConnectConfig(ctx, connCfg)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("input notifier connect failed; retrying", "channel", n.channel, "attempt", attempt+1, "err", err)
			attempt++
			continue
		}

		if _, err := conn.Exec(ctx, listenSQL); err != nil {
			_ = conn.Close(context.Background())
			if ctx.Err() != nil {
				return
			}
			slog.Warn("input notifier LISTEN failed; retrying", "channel", n.channel, "attempt", attempt+1, "err", err)
			attempt++
			continue
		}

		attempt = 0
		if n.onReconnect != nil {
			n.onReconnect()
		}

		n.waitLoop(ctx, conn)
		_ = conn.Close(context.Background())
		if ctx.Err() != nil {
			return
		}
		attempt = 1
	}
}

func (n *InputNotifier) waitLoop(ctx context.Context, conn *pgx.Conn) {
	for {
		waitCtx, cancel := context.WithTimeout(ctx, n.keepalive)
		notif, err := conn.WaitForNotification(waitCtx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, context.DeadlineExceeded) {
				pingCtx, pingCancel := context.WithTimeout(ctx, 5*time.Second)
				pingErr := conn.Ping(pingCtx)
				pingCancel()
				if pingErr == nil {
					continue
				}
				err = pingErr
			}
			slog.Warn("input notifier disconnected; reconnecting", "channel", n.channel, "err", err)
			return
		}

		var msg InputNotification
		if err := json.Unmarshal([]byte(notif.Payload), &msg); err != nil {
			slog.Warn("input notifier ignoring malformed payload", "channel", n.channel, "err", err)
			continue
		}
		if msg.ExecID == "" {
			continue
		}
		if n.onNotify != nil {
			n.onNotify(msg)
		}
	}
}

// notifyBackoffWithJitter returns exponential backoff capped at maxB with [0.5, 1.0) jitter.
func notifyBackoffWithJitter(attempt int, minB, maxB time.Duration) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	delay := minB
	for i := 0; i < attempt && delay < maxB; i++ {
		if delay > maxB/2 {
			delay = maxB
			break
		}
		delay *= 2
	}
	if delay > maxB {
		delay = maxB
	}
	jitter := 0.5 + rand.Float64()*0.5
	return time.Duration(float64(delay) * jitter)
}
