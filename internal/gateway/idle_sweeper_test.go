package gateway

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
)

func TestSandboxActivityTrackerIdleGating(t *testing.T) {
	tr := NewSandboxActivityTracker()
	now := time.Now()

	// Unknown sandbox is seeded to now so restarts grant a full grace window.
	if tr.IsIdle("ns", "sbx", 5*time.Minute, now) {
		t.Fatal("unknown sandbox must not be immediately idle on first observation")
	}
	if tr.IsIdle("ns", "sbx", 5*time.Minute, now.Add(4*time.Minute)) {
		t.Fatal("sandbox should not be idle before threshold elapses")
	}
	if !tr.IsIdle("ns", "sbx", 5*time.Minute, now.Add(6*time.Minute)) {
		t.Fatal("expected sandbox to be idle after threshold with no active sessions")
	}

	endExec := tr.BeginExec("ns", "sbx")
	if tr.IsIdle("ns", "sbx", 5*time.Minute, now.Add(1*time.Hour)) {
		t.Fatal("sandbox must not be idle while exec session is active")
	}
	endExec()

	endTurn := tr.BeginTurn("ns", "sbx")
	if tr.IsIdle("ns", "sbx", 5*time.Minute, now.Add(1*time.Hour)) {
		t.Fatal("sandbox must not be idle while turn is active")
	}
	endTurn()

	if tr.IsIdle("ns", "sbx", 5*time.Minute, time.Now()) {
		t.Fatal("sandbox should not be idle immediately after turn completes")
	}
}

func TestSweepIdleSandboxes(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	oldTime := metav1.NewTime(time.Now().Add(-2 * time.Hour))
	idleSec := int32(300)
	disabledSec := int32(0)

	unknownSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "unknown-sbx", Namespace: "ns-1", CreationTimestamp: oldTime},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine", IdleSuspendSeconds: &idleSec},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning, StartTime: &oldTime},
	}
	idleSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "idle-sbx", Namespace: "ns-1", CreationTimestamp: oldTime},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine", IdleSuspendSeconds: &idleSec},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning, StartTime: &oldTime},
	}
	activeSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "active-sbx", Namespace: "ns-1", CreationTimestamp: oldTime},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine", IdleSuspendSeconds: &idleSec},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning, StartTime: &oldTime},
	}
	disabledSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "disabled-sbx", Namespace: "ns-1", CreationTimestamp: oldTime},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine", IdleSuspendSeconds: &disabledSec},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning, StartTime: &oldTime},
	}

	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(unknownSbx, idleSbx, activeSbx, disabledSbx).Build()
	d := NewTaskDispatcher(newMemTaskStore(), c, nil, "worker-idle")
	d.activity = NewSandboxActivityTracker()
	d.activity.entries[sandboxActivityKey("ns-1", "idle-sbx")] = &sandboxActivityEntry{
		lastActivity: time.Now().Add(-15 * time.Minute),
	}
	endExec := d.activity.BeginExec("ns-1", "active-sbx")
	defer endExec()

	d.sweepIdleSandboxes(context.Background())

	var gotUnknown, gotIdle, gotActive, gotDisabled sandboxesv1alpha1.Sandbox
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "ns-1", Name: "unknown-sbx"}, &gotUnknown); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "ns-1", Name: "idle-sbx"}, &gotIdle); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "ns-1", Name: "active-sbx"}, &gotActive); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "ns-1", Name: "disabled-sbx"}, &gotDisabled); err != nil {
		t.Fatal(err)
	}
	if gotUnknown.Spec.Suspend {
		t.Fatal("unknown-sbx must not be suspended on first sweep after restart")
	}
	if !gotIdle.Spec.Suspend {
		t.Fatal("expected idle-sbx to be suspended")
	}
	if gotActive.Spec.Suspend {
		t.Fatal("expected active-sbx to remain running")
	}
	if gotDisabled.Spec.Suspend {
		t.Fatal("expected disabled-sbx to remain running")
	}
}

func TestPreWakeSandboxClearsSuspend(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sleepy", Namespace: "ns-1"},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "alpine", Suspend: true},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
	if err := preWakeSandbox(context.Background(), c, "ns-1", "sleepy"); err != nil {
		t.Fatalf("preWakeSandbox: %v", err)
	}
	var got sandboxesv1alpha1.Sandbox
	if err := c.Get(context.Background(), client.ObjectKey{Namespace: "ns-1", Name: "sleepy"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.Suspend {
		t.Fatal("expected Suspend=false after preWakeSandbox")
	}
}
