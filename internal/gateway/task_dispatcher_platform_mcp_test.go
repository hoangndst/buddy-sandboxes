package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type fakePlatformMCPCapabilityStore struct {
	mu             sync.Mutex
	issued         []store.IssuePlatformMCPCapabilityInput
	activated      []string
	revokedHashes  int
	revokedSandbox []string
	sweptCount     int
	lastRawToken   string
	lastIssuedHash []byte
}

func (f *fakePlatformMCPCapabilityStore) IssuePlatformMCPCapability(_ context.Context, in store.IssuePlatformMCPCapabilityInput) (string, *store.PlatformMCPCapability, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, hash, err := store.GeneratePlatformMCPToken()
	if err != nil {
		return "", nil, err
	}
	f.issued = append(f.issued, in)
	f.lastRawToken = raw
	f.lastIssuedHash = hash
	return raw, &store.PlatformMCPCapability{
		ID:        "pmcp_test",
		TokenHash: hash,
		Namespace: in.Namespace,
		UserID:    in.UserID,
		Scopes:    in.Scopes,
		State:     store.PlatformMCPStatePending,
		ExpiresAt: in.ExpiresAt,
	}, nil
}

func (f *fakePlatformMCPCapabilityStore) ActivatePlatformMCPCapability(_ context.Context, _ []byte, sandboxUID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activated = append(f.activated, sandboxUID)
	return nil
}

func (f *fakePlatformMCPCapabilityStore) RevokePlatformMCPCapability(_ context.Context, _ []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokedHashes++
	return nil
}

func (f *fakePlatformMCPCapabilityStore) RevokeSandboxPlatformMCPCapabilities(_ context.Context, ns, sbx, cid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokedSandbox = append(f.revokedSandbox, ns+"/"+sbx+"/"+cid)
	return nil
}

func (f *fakePlatformMCPCapabilityStore) SweepExpiredPlatformMCPCapabilities(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweptCount++
	return 1, nil
}

func TestPlatformMCPCapabilityIssueActivateRevokeParity(t *testing.T) {
	ps := &fakePlatformMCPCapabilityStore{}
	d := &TaskDispatcher{
		platformMCPStore: ps,
		platformMCPURL:   "http://buddy-api.buddy-sandboxes-system.svc:8082/mcp",
	}

	schedID := "sched-parent"
	task := &store.Task{
		ID:         "task-1",
		Namespace:  "tenant-a",
		UserID:     "user-a",
		ScheduleID: &schedID,
	}
	exec := &store.Execution{ID: "exec-1"}
	profile := &store.Agent{ID: "agent-1"}
	planVal, err := agents.PlanWithExecution(task, exec, &agents.Agent{ID: "agent-1", Name: "helper", HarnessType: "claude"}, nil)
	if err != nil {
		t.Fatalf("PlanWithExecution: %v", err)
	}
	plan := &planVal
	plan.TimeoutSeconds = 600
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-1",
			Namespace: "tenant-a",
			UID:       types.UID("uid-123"),
		},
	}

	// Existing sandbox without AllowAPIBroker must be skipped (mutating in memory does not patch K8s).
	skippedHash, err := d.issuePlatformMCPCapabilityForSandbox(context.Background(), task, exec, profile, plan, sbx, "exec1")
	if err != nil {
		t.Fatalf("issuePlatformMCPCapabilityForSandbox (existing without broker): %v", err)
	}
	if len(skippedHash) != 0 {
		t.Fatalf("expected nil hash for existing sandbox without AllowAPIBroker, got %x", skippedHash)
	}
	if sbx.Spec.Network.AllowAPIBroker {
		t.Fatal("expected AllowAPIBroker to remain false on existing sandbox")
	}
	if len(ps.issued) != 0 {
		t.Fatalf("expected 0 issued capabilities when skipped, got %d", len(ps.issued))
	}

	// Existing sandbox with AllowAPIBroker already enabled receives capability normally.
	sbx.Spec.Network.AllowAPIBroker = true
	hash, err := d.issuePlatformMCPCapabilityForSandbox(context.Background(), task, exec, profile, plan, sbx, "exec1")
	if err != nil {
		t.Fatalf("issuePlatformMCPCapabilityForSandbox: %v", err)
	}
	if len(hash) == 0 {
		t.Fatal("expected non-empty capability hash")
	}
	if !sbx.Spec.Network.AllowAPIBroker {
		t.Fatal("expected AllowAPIBroker=true")
	}
	var spec agents.TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
		t.Fatalf("unmarshal TaskJSON: %v", err)
	}
	if !strings.HasPrefix(spec.ProviderEnv["BUDDY_PLATFORM_MCP_TOKEN"], store.PlatformMCPTokenPrefix) {
		t.Fatalf("expected bmcp_ token in env, got %q", spec.ProviderEnv["BUDDY_PLATFORM_MCP_TOKEN"])
	}
	if spec.ProviderEnv["BUDDY_PLATFORM_MCP_URL"] != "http://buddy-api.buddy-sandboxes-system.svc:8082/mcp" {
		t.Fatalf("unexpected BUDDY_PLATFORM_MCP_URL: %q", spec.ProviderEnv["BUDDY_PLATFORM_MCP_URL"])
	}
	if len(ps.issued) != 1 || ps.issued[0].ParentScheduleID != "sched-parent" {
		t.Fatalf("expected parent_schedule_id to be recorded, got %+v", ps.issued)
	}
	for _, sc := range ps.issued[0].Scopes {
		if sc == store.PlatformMCPScopeSchedulesWrite {
			t.Fatal("v1 must never grant schedules:write")
		}
	}

	// Verify cleanup & sweeper paths revoke/sweep with detached context.
	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	d.client = fake.NewClientBuilder().WithScheme(scheme).WithObjects(&sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-leaked",
			Namespace: "tenant-a",
			Labels: map[string]string{
				"sandboxes.buddy.io/task-id":      "task-1",
				"sandboxes.buddy.io/execution-id": "exec-leaked",
			},
		},
	}).Build()

	d.cleanupBudgetExceededRunner(cancelledCtx, task, &store.Execution{
		ID:        "exec-budget",
		Namespace: "tenant-a",
	})
	orphanSbx := "sbx-orphan"
	d.cleanupOrphanSandbox(cancelledCtx, store.Execution{
		ID:          "exec-orphan",
		Namespace:   "tenant-a",
		SandboxName: &orphanSbx,
	})
	completedAt := time.Now().UTC().Add(-10 * time.Minute)
	d.store = &leakedExecFakeStore{exec: &store.Execution{
		ID:          "exec-leaked",
		Namespace:   "tenant-a",
		Status:      statusSucceeded,
		CompletedAt: &completedAt,
	}}
	d.sweepExecutionSandboxes(context.Background())
	d.sweepPlatformMCPCapabilities(context.Background())

	if len(ps.revokedSandbox) != 3 {
		t.Fatalf("expected 3 sandbox revocations (budget, orphan, sweep), got %v", ps.revokedSandbox)
	}
	if ps.sweptCount != 1 {
		t.Fatalf("expected 1 sweep call, got %d", ps.sweptCount)
	}

	// Verify all three runners call RevokePlatformMCPCapability on Release.
	for _, tc := range []struct {
		name   string
		runner RunnerInstance
	}{
		{
			name: "dedicatedSandboxRunner",
			runner: &dedicatedSandboxRunner{
				namespace:                 "tenant-a",
				name:                      "sbx-ded",
				platformMCPCapabilities:   ps,
				platformMCPCapabilityHash: hash,
			},
		},
		{
			name: "warmThreadRunner",
			runner: &warmThreadRunner{
				namespace:                 "tenant-a",
				name:                      "sbx-warm",
				platformMCPCapabilities:   ps,
				platformMCPCapabilityHash: hash,
			},
		},
		{
			name: "poolScratchRunner",
			runner: &poolScratchRunner{
				namespace:                 "tenant-a",
				name:                      "sbx-pool",
				platformMCPCapabilities:   ps,
				platformMCPCapabilityHash: hash,
			},
		},
	} {
		before := ps.revokedHashes
		if err := tc.runner.Release(cancelledCtx, 1, 1, true); err != nil {
			t.Fatalf("%s.Release: %v", tc.name, err)
		}
		if ps.revokedHashes != before+1 {
			t.Fatalf("%s.Release did not revoke platform mcp capability", tc.name)
		}
	}
}

type leakedExecFakeStore struct {
	TaskStore
	exec *store.Execution
}

func (l *leakedExecFakeStore) GetExecution(_ context.Context, _ string) (*store.Execution, error) {
	return l.exec, nil
}
