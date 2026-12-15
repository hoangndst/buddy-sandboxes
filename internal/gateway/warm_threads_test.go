package gateway

import (
	"context"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type fakeProviderPolicy struct{}

func (fakeProviderPolicy) HasForSandbox(context.Context, string, string, string, string) (bool, error) {
	return true, nil
}
func (fakeProviderPolicy) HasForSandboxInNamespace(context.Context, string, string, string, string, string) (bool, error) {
	return true, nil
}
func (fakeProviderPolicy) GetRecordForSandbox(context.Context, string, string, string, string) (credentials.Record, error) {
	return credentials.Record{}, nil
}
func (fakeProviderPolicy) GetRecordForSandboxInNamespace(context.Context, string, string, string, string, string) (credentials.Record, error) {
	return credentials.Record{}, nil
}

type fakeCapLifecycle struct {
	nextToken int
	active    map[string]string
	revoked   map[string]bool
}

func newFakeCapLifecycle() *fakeCapLifecycle {
	return &fakeCapLifecycle{
		active:  make(map[string]string),
		revoked: make(map[string]bool),
	}
}

func (f *fakeCapLifecycle) IssuePending(_ context.Context, _, _, _, _, _, _ string, _ time.Time, _ []string) (string, []byte, error) {
	f.nextToken++
	tok := "cap-tok-" + string(rune('0'+f.nextToken))
	return tok, []byte(tok), nil
}

func (f *fakeCapLifecycle) Activate(_ context.Context, hash []byte, sandboxUID string) error {
	f.active[string(hash)] = sandboxUID
	return nil
}

func (f *fakeCapLifecycle) Revoke(_ context.Context, hash []byte) error {
	delete(f.active, string(hash))
	f.revoked[string(hash)] = true
	return nil
}

func (f *fakeCapLifecycle) RevokeSandbox(context.Context, string, string, string) error {
	return nil
}

func TestWarmThreadCredentialsAcrossTurnsAndRevocation(t *testing.T) {
	caps := newFakeCapLifecycle()
	d := NewTaskDispatcher(newMemTaskStore(), nil, nil, "worker-test")
	d.SetCredentials(fakeProviderPolicy{}, caps)

	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "sbx-thr-1",
			Namespace:   "team-a",
			UID:         types.UID("sbx-uid-stable"),
			Annotations: map[string]string{sandboxCreationIDAnnotation: "thr-1"},
		},
	}
	profile := &store.Agent{ID: "agent-1", HarnessType: "codex", ModelName: "gpt-5"}

	// Turn 1
	plan1 := agents.RunPlan{Provider: "openai", TimeoutSeconds: 60, TaskJSON: []byte(`{"spec_version":"buddy.agent/v1","task_id":"t1","prompt":"hi"}`)}
	hash1, err := d.bindTurnProviderEnv(context.Background(), &store.Task{ID: "t1", UserID: "u1", Namespace: "team-a"}, &store.Execution{ID: "e1"}, profile, &plan1, sbx)
	if err != nil {
		t.Fatalf("Turn 1 bindTurnProviderEnv: %v", err)
	}
	if caps.active[string(hash1)] != "sbx-uid-stable" {
		t.Fatalf("expected active cap bound to sbx-uid-stable, got %q", caps.active[string(hash1)])
	}

	runner1 := &warmThreadRunner{
		namespace:          "team-a",
		name:               sbx.Name,
		podName:            "pod-1",
		brokerCapabilities: caps,
		capabilityHash:     hash1,
	}
	if err := runner1.Release(context.Background(), 1, 1, true); err != nil {
		t.Fatalf("Release turn 1: %v", err)
	}
	if !caps.revoked[string(hash1)] {
		t.Fatalf("expected turn 1 capability to be revoked on Release")
	}

	// Turn 2 (after Suspend -> Resume with new Pod, same Sandbox UID)
	plan2 := agents.RunPlan{Provider: "openai", TimeoutSeconds: 60, TaskJSON: []byte(`{"spec_version":"buddy.agent/v1","task_id":"t2","prompt":"follow up"}`)}
	hash2, err := d.bindTurnProviderEnv(context.Background(), &store.Task{ID: "t2", UserID: "u1", Namespace: "team-a"}, &store.Execution{ID: "e2"}, profile, &plan2, sbx)
	if err != nil {
		t.Fatalf("Turn 2 bindTurnProviderEnv: %v", err)
	}
	if caps.active[string(hash2)] != "sbx-uid-stable" {
		t.Fatalf("expected turn 2 active cap bound to sbx-uid-stable, got %q", caps.active[string(hash2)])
	}
}

func TestSandboxPoolScratchDispatchEligibility(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	pool := &sandboxesv1alpha1.SandboxPool{
		ObjectMeta: metav1.ObjectMeta{Name: "codex-pool", Namespace: "team-a"},
		Spec: sandboxesv1alpha1.SandboxPoolSpec{
			MinWarm: 1,
			MaxWarm: 2,
			Template: sandboxesv1alpha1.SandboxTemplateSpec{
				Image:          "ghcr.io/buddy/codex:latest",
				AllowAPIBroker: true,
			},
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pool).Build()
	d := NewTaskDispatcher(newMemTaskStore(), k8sClient, nil, "worker-test")

	// Task with TestOracle must NOT use pool.
	_, used, err := d.acquirePoolScratchRunner(context.Background(), &store.Task{
		ID:         "t1",
		Namespace:  "team-a",
		TestOracle: []string{"tests/"},
	}, &store.Execution{ID: "e1"}, &store.Agent{}, &agents.RunPlan{Image: "ghcr.io/buddy/codex:latest"})
	if err != nil || used {
		t.Fatalf("expected TestOracle task to bypass pool, got used=%v err=%v", used, err)
	}

	// Custom harness must NOT use pool.
	_, used, err = d.acquirePoolScratchRunner(context.Background(), &store.Task{
		ID:        "t2",
		Namespace: "team-a",
	}, &store.Execution{ID: "e2"}, &store.Agent{}, &agents.RunPlan{Image: "ghcr.io/buddy/codex:latest", IsCustomHarness: true})
	if err != nil || used {
		t.Fatalf("expected custom harness task to bypass pool, got used=%v err=%v", used, err)
	}
}
