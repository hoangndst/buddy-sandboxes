package gateway

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
)

const (
	defaultSandboxWakeTimeout        = 90 * time.Second
	defaultInputWaitSuspendThreshold = 30 * time.Minute
)

type sandboxActivityEntry struct {
	lastActivity     time.Time
	activeExecs      int
	activeTurns      int
	activeInputWaits int
	inputWaitSince   time.Time
}

// SandboxActivityTracker records sandbox activity and active sessions in memory
// so idle suspension never writes Kubernetes heartbeat annotations.
type SandboxActivityTracker struct {
	mu      sync.Mutex
	entries map[string]*sandboxActivityEntry
}

// NewSandboxActivityTracker constructs an empty activity tracker.
func NewSandboxActivityTracker() *SandboxActivityTracker {
	return &SandboxActivityTracker{
		entries: make(map[string]*sandboxActivityEntry),
	}
}

func sandboxActivityKey(namespace, name string) string {
	return namespace + "/" + name
}

func (t *SandboxActivityTracker) getOrCreateLocked(namespace, name string, now time.Time) *sandboxActivityEntry {
	key := sandboxActivityKey(namespace, name)
	entry, ok := t.entries[key]
	if !ok {
		entry = &sandboxActivityEntry{lastActivity: now}
		t.entries[key] = entry
	}
	return entry
}

// Touch updates the last-activity timestamp for a sandbox.
func (t *SandboxActivityTracker) Touch(namespace, name string) {
	if t == nil || namespace == "" || name == "" {
		return
	}
	now := time.Now()
	t.mu.Lock()
	entry := t.getOrCreateLocked(namespace, name, now)
	entry.lastActivity = now
	t.mu.Unlock()
}

// BeginExec marks an interactive exec or attach session as active until the returned func is called.
func (t *SandboxActivityTracker) BeginExec(namespace, name string) func() {
	if t == nil || namespace == "" || name == "" {
		return func() {}
	}
	now := time.Now()
	t.mu.Lock()
	entry := t.getOrCreateLocked(namespace, name, now)
	entry.activeExecs++
	entry.lastActivity = now
	t.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			done := time.Now()
			t.mu.Lock()
			e := t.getOrCreateLocked(namespace, name, done)
			if e.activeExecs > 0 {
				e.activeExecs--
			}
			e.lastActivity = done
			t.mu.Unlock()
		})
	}
}

// BeginTurn marks a headless execution turn as active until the returned func is called.
func (t *SandboxActivityTracker) BeginTurn(namespace, name string) func() {
	if t == nil || namespace == "" || name == "" {
		return func() {}
	}
	now := time.Now()
	t.mu.Lock()
	entry := t.getOrCreateLocked(namespace, name, now)
	entry.activeTurns++
	entry.lastActivity = now
	t.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			done := time.Now()
			t.mu.Lock()
			e := t.getOrCreateLocked(namespace, name, done)
			if e.activeTurns > 0 {
				e.activeTurns--
			}
			e.lastActivity = done
			t.mu.Unlock()
		})
	}
}

// BeginInputWait marks a sandbox as waiting for user input so the short idle sweeper
// uses the longer abandoned-prompt timeout instead of suspending immediately.
func (t *SandboxActivityTracker) BeginInputWait(namespace, name string) {
	if t == nil || namespace == "" || name == "" {
		return
	}
	now := time.Now()
	t.mu.Lock()
	entry := t.getOrCreateLocked(namespace, name, now)
	if entry.activeInputWaits == 0 {
		entry.inputWaitSince = now
	}
	entry.activeInputWaits++
	entry.lastActivity = now
	t.mu.Unlock()
}

// EndInputWait decrements the pending input wait counter for a sandbox.
func (t *SandboxActivityTracker) EndInputWait(namespace, name string) {
	if t == nil || namespace == "" || name == "" {
		return
	}
	now := time.Now()
	t.mu.Lock()
	entry := t.getOrCreateLocked(namespace, name, now)
	if entry.activeInputWaits > 0 {
		entry.activeInputWaits--
	}
	if entry.activeInputWaits == 0 {
		entry.inputWaitSince = time.Time{}
	}
	entry.lastActivity = now
	t.mu.Unlock()
}

// IsIdle reports whether the sandbox has no active sessions/turns and has been idle
// for at least threshold. Unknown running sandboxes are seeded to now so a gateway
// restart grants a full idle grace window before suspending them.
func (t *SandboxActivityTracker) IsIdle(namespace, name string, threshold time.Duration, now time.Time) bool {
	if t == nil || threshold <= 0 {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	key := sandboxActivityKey(namespace, name)
	entry, ok := t.entries[key]
	if !ok {
		entry = &sandboxActivityEntry{lastActivity: now}
		t.entries[key] = entry
		return false
	}
	if entry.activeExecs > 0 {
		return false
	}
	if entry.activeInputWaits > 0 {
		waitThreshold := defaultInputWaitSuspendThreshold
		if threshold > waitThreshold {
			waitThreshold = threshold
		}
		return now.Sub(entry.inputWaitSince) >= waitThreshold
	}
	if entry.activeTurns > 0 {
		return false
	}
	return now.Sub(entry.lastActivity) >= threshold
}

// Forget removes tracking state for a deleted sandbox.
func (t *SandboxActivityTracker) Forget(namespace, name string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	delete(t.entries, sandboxActivityKey(namespace, name))
	t.mu.Unlock()
}

// wakeSandboxAndWait clears Spec.Suspend if set and waits until the Sandbox is Running.
func wakeSandboxAndWait(
	ctx context.Context,
	c client.Client,
	namespace, name string,
	timeout time.Duration,
) (*sandboxesv1alpha1.Sandbox, error) {
	if c == nil {
		return nil, fmt.Errorf("kubernetes client is not configured")
	}
	if timeout <= 0 {
		timeout = defaultSandboxWakeTimeout
	}

	sbx := &sandboxesv1alpha1.Sandbox{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, sbx); err != nil {
		return nil, err
	}
	if sbx.DeletionTimestamp != nil {
		return nil, fmt.Errorf("sandbox %s is deleting", name)
	}
	if sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed || sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseSucceeded {
		return nil, fmt.Errorf("sandbox %s entered terminal phase %s", name, sbx.Status.Phase)
	}
	if sbx.Spec.Suspend {
		patch := client.MergeFrom(sbx.DeepCopy())
		sbx.Spec.Suspend = false
		if err := c.Patch(ctx, sbx, patch); err != nil {
			return nil, fmt.Errorf("wake sandbox %s: %w", name, err)
		}
	}
	if sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseRunning &&
		sbx.Status.PodName != "" &&
		!sbx.Spec.Suspend &&
		(sbx.Status.SuspensionPhase == "" || sbx.Status.SuspensionPhase == sandboxesv1alpha1.SuspensionPhaseNone) {
		return sbx, nil
	}

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("timed out waiting for sandbox %s to wake: %w", name, waitCtx.Err())
		case <-ticker.C:
			cur := &sandboxesv1alpha1.Sandbox{}
			if err := c.Get(waitCtx, client.ObjectKey{Namespace: namespace, Name: name}, cur); err != nil {
				if k8serrors.IsNotFound(err) {
					return nil, err
				}
				continue
			}
			if cur.DeletionTimestamp != nil {
				return nil, fmt.Errorf("sandbox %s is deleting", name)
			}
			if cur.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed || cur.Status.Phase == sandboxesv1alpha1.SandboxPhaseSucceeded {
				return nil, fmt.Errorf("sandbox %s entered terminal phase %s", name, cur.Status.Phase)
			}
			if cur.Status.Phase == sandboxesv1alpha1.SandboxPhaseRunning &&
				cur.Status.PodName != "" &&
				!cur.Spec.Suspend &&
				(cur.Status.SuspensionPhase == "" || cur.Status.SuspensionPhase == sandboxesv1alpha1.SuspensionPhaseNone) {
				return cur, nil
			}
		}
	}
}

// preWakeSandbox clears Spec.Suspend without blocking so scheduled runs can wake compute ahead of time.
func preWakeSandbox(ctx context.Context, c client.Client, namespace, name string) error {
	if c == nil {
		return nil
	}
	sbx := &sandboxesv1alpha1.Sandbox{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, sbx); err != nil {
		return err
	}
	if sbx.DeletionTimestamp != nil || !sbx.Spec.Suspend {
		return nil
	}
	patch := client.MergeFrom(sbx.DeepCopy())
	sbx.Spec.Suspend = false
	return c.Patch(ctx, sbx, patch)
}

func (d *TaskDispatcher) sweepIdleSandboxes(ctx context.Context) {
	if d.client == nil || d.activity == nil {
		return
	}
	var list sandboxesv1alpha1.SandboxList
	if err := d.client.List(ctx, &list); err != nil {
		slog.Warn("idle sweeper failed to list sandboxes", "error", err)
		return
	}
	now := time.Now()
	for i := range list.Items {
		sbx := &list.Items[i]
		if sbx.DeletionTimestamp != nil || sbx.Spec.Suspend {
			continue
		}
		// Warm-thread sandboxes are owned by sweepWarmThreads so Postgres thread state transitions stay in sync.
		if sbx.Labels != nil && strings.TrimSpace(sbx.Labels[labelThreadID]) != "" {
			continue
		}
		if sbx.Spec.IdleSuspendSeconds == nil || *sbx.Spec.IdleSuspendSeconds <= 0 {
			continue
		}
		if sbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning {
			continue
		}
		if sbx.Status.SuspensionPhase != "" && sbx.Status.SuspensionPhase != sandboxesv1alpha1.SuspensionPhaseNone {
			continue
		}
		threshold := time.Duration(*sbx.Spec.IdleSuspendSeconds) * time.Second
		if !d.activity.IsIdle(sbx.Namespace, sbx.Name, threshold, now) {
			continue
		}
		patch := client.MergeFrom(sbx.DeepCopy())
		sbx.Spec.Suspend = true
		if err := d.client.Patch(ctx, sbx, patch); err != nil {
			slog.Warn("idle sweeper failed to suspend sandbox", "namespace", sbx.Namespace, "sandbox", sbx.Name, "error", err)
			continue
		}
		slog.Info("idle sweeper suspended sandbox", "namespace", sbx.Namespace, "sandbox", sbx.Name, "idle_seconds", *sbx.Spec.IdleSuspendSeconds)
	}
}
