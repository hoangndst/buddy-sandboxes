package gateway

import (
	"context"
	"errors"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type conflictOncePatchClient struct {
	client.Client
	conflictsLeft int
	patchCalls    int
}

func (c *conflictOncePatchClient) Patch(ctx context.Context, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
	c.patchCalls++
	if c.conflictsLeft > 0 {
		c.conflictsLeft--
		return k8serrors.NewConflict(schema.GroupResource{Group: "sandboxes.buddy.io", Resource: "sandboxes"}, obj.GetName(), errors.New("object modified"))
	}
	return c.Client.Patch(ctx, obj, patch, opts...)
}

type stubRevokeCapability struct {
	revoked        bool
	ctxErrAtCall   error
	revokeErr      error
	revokedSandbox []string
}

func (s *stubRevokeCapability) IssuePending(context.Context, string, string, string, string, string, string, time.Time, []string) (string, []byte, error) {
	return "", nil, nil
}
func (s *stubRevokeCapability) Activate(context.Context, []byte, string) error { return nil }
func (s *stubRevokeCapability) Revoke(ctx context.Context, _ []byte) error {
	s.revoked = true
	s.ctxErrAtCall = ctx.Err()
	return s.revokeErr
}
func (s *stubRevokeCapability) RevokeSandbox(_ context.Context, _, sbxName, _ string) error {
	s.revokedSandbox = append(s.revokedSandbox, sbxName)
	return nil
}

type stubSweepExecutionStore struct {
	TaskStore
	executions map[string]*store.Execution
}

func (s *stubSweepExecutionStore) GetExecution(_ context.Context, id string) (*store.Execution, error) {
	return s.executions[id], nil
}

func newReleaseTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add sandbox scheme: %v", err)
	}
	return scheme
}

func TestDedicatedSandboxRunnerReleaseRetriesConflictAndIgnoresCancelledCtx(t *testing.T) {
	scheme := newReleaseTestScheme(t)
	ephemeral := false
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "ns-a",
			Name:      "sbx-exec-1",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Workspace: sandboxesv1alpha1.WorkspaceSpec{
				Ephemeral: &ephemeral,
				Size:      "5Gi",
			},
		},
	}
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
	wrapped := &conflictOncePatchClient{Client: base, conflictsLeft: 1}
	capSvc := &stubRevokeCapability{revokeErr: errors.New("transient revoke error")}

	runner := &dedicatedSandboxRunner{
		client:             wrapped,
		namespace:          "ns-a",
		name:               "sbx-exec-1",
		brokerCapabilities: capSvc,
		capabilityHash:     []byte("hash-1"),
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := runner.Release(cancelledCtx, 1, 1, false); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	if !capSvc.revoked {
		t.Fatal("expected broker capability Revoke to be called")
	}
	if capSvc.ctxErrAtCall != nil {
		t.Fatalf("expected uncancelled context during Revoke, got %v", capSvc.ctxErrAtCall)
	}
	if wrapped.patchCalls != 2 {
		t.Fatalf("expected 2 patch attempts (1 conflict + 1 retry), got %d", wrapped.patchCalls)
	}

	got := &sandboxesv1alpha1.Sandbox{}
	if err := base.Get(context.Background(), client.ObjectKey{Namespace: "ns-a", Name: "sbx-exec-1"}, got); err != nil {
		t.Fatalf("get updated sandbox: %v", err)
	}
	if !got.Spec.Suspend {
		t.Fatal("expected sandbox to be suspended")
	}
	if got.Annotations[retainedForDebugAnnotation] != queryTrue {
		t.Fatalf("expected %s=true, got %q", retainedForDebugAnnotation, got.Annotations[retainedForDebugAnnotation])
	}
	if _, err := time.Parse(time.RFC3339, got.Annotations[retainedUntilAnnotation]); err != nil {
		t.Fatalf("expected valid RFC3339 %s, got %q (%v)", retainedUntilAnnotation, got.Annotations[retainedUntilAnnotation], err)
	}
}

func TestSweepExecutionSandboxesCleansExpiredAndLeaked(t *testing.T) {
	scheme := newReleaseTestScheme(t)
	now := time.Now().UTC()
	past := now.Add(-10 * time.Minute)
	recent := now.Add(-30 * time.Second)
	future := now.Add(30 * time.Minute)

	mkSbx := func(name, execID string, suspend bool, retainUntil string) *sandboxesv1alpha1.Sandbox {
		ann := map[string]string{}
		if retainUntil != "" {
			ann[retainedUntilAnnotation] = retainUntil
		}
		ephemeral := false
		return &sandboxesv1alpha1.Sandbox{
			ObjectMeta: metav1.ObjectMeta{
				Namespace: "ns-a",
				Name:      name,
				Labels: map[string]string{
					"sandboxes.buddy.io/task-id":      "task-1",
					"sandboxes.buddy.io/execution-id": execID,
				},
				Annotations: ann,
			},
			Spec: sandboxesv1alpha1.SandboxSpec{
				Suspend: suspend,
				Workspace: sandboxesv1alpha1.WorkspaceSpec{
					Ephemeral: &ephemeral,
					Size:      "5Gi",
				},
			},
		}
	}

	expired := mkSbx("sbx-expired", "exec-expired", true, past.Format(time.RFC3339))
	unexpired := mkSbx("sbx-unexpired", "exec-unexpired", true, future.Format(time.RFC3339))
	leakedSucceeded := mkSbx("sbx-leaked-ok", "exec-ok", false, "")
	leakedBudget := mkSbx("sbx-leaked-budget", "exec-budget", false, "")
	leakedFailed := mkSbx("sbx-leaked-fail", "exec-fail", false, "")
	recentFailed := mkSbx("sbx-recent-fail", "exec-recent", false, "")
	stillRunning := mkSbx("sbx-running", "exec-running", false, "")

	c := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(expired, unexpired, leakedSucceeded, leakedBudget, leakedFailed, recentFailed, stillRunning).
		Build()

	st := &stubSweepExecutionStore{
		executions: map[string]*store.Execution{
			"exec-ok":      {ID: "exec-ok", Status: statusSucceeded, CompletedAt: &past},
			"exec-budget":  {ID: "exec-budget", Status: statusBudgetExceeded, CompletedAt: &past},
			"exec-fail":    {ID: "exec-fail", Status: statusFailed, CompletedAt: &past},
			"exec-recent":  {ID: "exec-recent", Status: statusFailed, CompletedAt: &recent},
			"exec-running": {ID: "exec-running", Status: "running"},
		},
	}

	capSvc := &stubRevokeCapability{}
	d := &TaskDispatcher{client: c, store: st, brokerCapabilities: capSvc}
	d.sweepExecutionSandboxes(context.Background())

	exists := func(name string) (*sandboxesv1alpha1.Sandbox, bool) {
		sbx := &sandboxesv1alpha1.Sandbox{}
		err := c.Get(context.Background(), client.ObjectKey{Namespace: "ns-a", Name: name}, sbx)
		if k8serrors.IsNotFound(err) {
			return nil, false
		}
		if err != nil {
			t.Fatalf("unexpected get error for %s: %v", name, err)
		}
		return sbx, true
	}

	if _, ok := exists("sbx-expired"); ok {
		t.Fatal("expected expired retained sandbox to be deleted")
	}
	if _, ok := exists("sbx-unexpired"); !ok {
		t.Fatal("expected unexpired retained sandbox to remain")
	}
	if _, ok := exists("sbx-leaked-ok"); ok {
		t.Fatal("expected leaked succeeded sandbox to be deleted")
	}
	if _, ok := exists("sbx-leaked-budget"); ok {
		t.Fatal("expected leaked budget-exceeded sandbox to be deleted")
	}
	if len(capSvc.revokedSandbox) != 3 {
		t.Fatalf("expected RevokeSandbox called for 3 leaked terminal sandboxes, got %v", capSvc.revokedSandbox)
	}
	gotFail, ok := exists("sbx-leaked-fail")
	if !ok || !gotFail.Spec.Suspend || gotFail.Annotations[retainedForDebugAnnotation] != queryTrue {
		t.Fatalf("expected leaked failed sandbox to be suspended with retained-for-debug, got ok=%v sbx=%+v", ok, gotFail)
	}
	gotRecent, ok := exists("sbx-recent-fail")
	if !ok || gotRecent.Spec.Suspend {
		t.Fatalf("expected recently failed sandbox inside grace window to remain untouched, got ok=%v suspend=%v", ok, gotRecent != nil && gotRecent.Spec.Suspend)
	}
	gotRun, ok := exists("sbx-running")
	if !ok || gotRun.Spec.Suspend {
		t.Fatalf("expected active running sandbox to remain untouched, got ok=%v suspend=%v", ok, gotRun != nil && gotRun.Spec.Suspend)
	}
}

func TestWarmAndPoolRunnerReleaseIgnoreCancelledCtx(t *testing.T) {
	scheme := newReleaseTestScheme(t)
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	warmCap := &stubRevokeCapability{revokeErr: errors.New("transient")}
	warm := &warmThreadRunner{
		namespace:          "ns-a",
		name:               "sbx-warm-1",
		brokerCapabilities: warmCap,
		capabilityHash:     []byte("warm-hash"),
	}
	if err := warm.Release(cancelledCtx, 1, 1, true); err != nil {
		t.Fatalf("warmThreadRunner.Release failed: %v", err)
	}
	if !warmCap.revoked || warmCap.ctxErrAtCall != nil {
		t.Fatalf("expected warm revoke with uncancelled ctx, got revoked=%v ctxErr=%v", warmCap.revoked, warmCap.ctxErrAtCall)
	}

	lease := &sandboxesv1alpha1.SandboxLease{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "ns-a",
			Name:      "lease-1",
		},
	}
	base := fake.NewClientBuilder().WithScheme(scheme).WithObjects(lease).Build()
	wrapped := &conflictOncePatchClient{Client: base, conflictsLeft: 1}
	poolCap := &stubRevokeCapability{}
	pool := &poolScratchRunner{
		client:             wrapped,
		namespace:          "ns-a",
		name:               "sbx-pool-1",
		leaseName:          "lease-1",
		brokerCapabilities: poolCap,
		capabilityHash:     []byte("pool-hash"),
	}
	if err := pool.Release(cancelledCtx, 1, 1, true); err != nil {
		t.Fatalf("poolScratchRunner.Release failed: %v", err)
	}
	if !poolCap.revoked || poolCap.ctxErrAtCall != nil {
		t.Fatalf("expected pool revoke with uncancelled ctx, got revoked=%v ctxErr=%v", poolCap.revoked, poolCap.ctxErrAtCall)
	}
	if wrapped.patchCalls != 2 {
		t.Fatalf("expected 2 lease patch attempts (1 conflict + 1 retry), got %d", wrapped.patchCalls)
	}
	gotLease := &sandboxesv1alpha1.SandboxLease{}
	if err := base.Get(context.Background(), client.ObjectKey{Namespace: "ns-a", Name: "lease-1"}, gotLease); err != nil {
		t.Fatalf("get updated lease: %v", err)
	}
	if !gotLease.Spec.Released {
		t.Fatal("expected SandboxLease.Spec.Released=true")
	}
}
