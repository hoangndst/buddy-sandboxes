package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type fakeConnectorCapabilityStore struct {
	mu                  sync.Mutex
	connectors          []connectors.Connector
	bindings            []connectors.Binding
	issued              []connectors.IssueCapabilityInput
	activated           []fakeActivation
	revokedHashes       []string
	revokedSandboxes    []fakeSandboxRevoke
	revokedWithLiveCtx  bool
	sweepCalls          int
	mcpSweepCalls       int
	lastIssuedRawToken  string
	lastIssuedTokenHash []byte
}

type fakeActivation struct {
	hashHex    string
	sandboxUID string
}

type fakeSandboxRevoke struct {
	namespace   string
	sandboxName string
	creationID  string
	ctxLive     bool
}

func (f *fakeConnectorCapabilityStore) ListConnectors(_ context.Context, namespace string) ([]connectors.Connector, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []connectors.Connector
	for _, c := range f.connectors {
		if c.Namespace == namespace {
			out = append(out, c)
		}
	}
	return out, nil
}

func (f *fakeConnectorCapabilityStore) ListBindings(_ context.Context, namespace, targetType, targetID string) ([]connectors.Binding, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []connectors.Binding
	for _, b := range f.bindings {
		if b.Namespace == namespace && b.TargetType == targetType && b.TargetID == targetID {
			out = append(out, b)
		}
	}
	return out, nil
}

func (f *fakeConnectorCapabilityStore) IssueCapability(_ context.Context, in connectors.IssueCapabilityInput) (string, *connectors.Capability, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw := "conn-tok-test-" + string(rune('a'+len(f.issued)))
	sum := sha256.Sum256([]byte(raw))
	f.issued = append(f.issued, in)
	f.lastIssuedRawToken = raw
	f.lastIssuedTokenHash = append([]byte(nil), sum[:]...)
	return raw, &connectors.Capability{
		ID:           "ccap_test",
		TokenHash:    append([]byte(nil), sum[:]...),
		Namespace:    in.Namespace,
		SandboxName:  in.SandboxName,
		CreationID:   in.CreationID,
		TaskID:       in.TaskID,
		ExecutionID:  in.ExecutionID,
		AgentID:      in.AgentID,
		ThreadID:     in.ThreadID,
		State:        connectors.StatePending,
		ConnectorIDs: append([]string(nil), in.ConnectorIDs...),
		ExpiresAt:    in.ExpiresAt,
	}, nil
}

func (f *fakeConnectorCapabilityStore) ActivateCapability(_ context.Context, tokenHash []byte, sandboxUID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.activated = append(f.activated, fakeActivation{
		hashHex:    string(tokenHash),
		sandboxUID: sandboxUID,
	})
	return nil
}

func (f *fakeConnectorCapabilityStore) RevokeCapability(ctx context.Context, tokenHash []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokedHashes = append(f.revokedHashes, string(tokenHash))
	f.revokedWithLiveCtx = ctx.Err() == nil
	return nil
}

func (f *fakeConnectorCapabilityStore) RevokeSandboxCapabilities(ctx context.Context, namespace, sandboxName, creationID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokedSandboxes = append(f.revokedSandboxes, fakeSandboxRevoke{
		namespace:   namespace,
		sandboxName: sandboxName,
		creationID:  creationID,
		ctxLive:     ctx.Err() == nil,
	})
	return nil
}

func (f *fakeConnectorCapabilityStore) SweepExpiredCapabilities(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweepCalls++
	return 1, nil
}

func (f *fakeConnectorCapabilityStore) SweepExpiredMCPSessions(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mcpSweepCalls++
	return 1, nil
}

func newConnectorTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("add sandboxes scheme: %v", err)
	}
	return scheme
}

func decodePlanProviderEnv(t *testing.T, plan *agents.RunPlan) map[string]string {
	t.Helper()
	var spec agents.TaskSpec
	if err := json.Unmarshal(plan.TaskJSON, &spec); err != nil {
		t.Fatalf("unmarshal plan.TaskJSON: %v", err)
	}
	return spec.ProviderEnv
}

func TestResolveConnectorBindingsFiltersAndSorts(t *testing.T) {
	cs := &fakeConnectorCapabilityStore{
		connectors: []connectors.Connector{
			{ID: "conn_gh", Namespace: "ns-1", Slug: "github", Enabled: true},
			{ID: "conn_gl", Namespace: "ns-1", Slug: "gitlab", Enabled: true},
			{ID: "conn_lin", Namespace: "ns-1", Slug: "linear", Enabled: true},
			{ID: "conn_off", Namespace: "ns-1", Slug: "disabled-conn", Enabled: false},
		},
		bindings: []connectors.Binding{
			{Namespace: "ns-1", ConnectorID: "conn_lin", TargetType: connectors.TargetAgent, TargetID: "agent-1", Enabled: true},
			{Namespace: "ns-1", ConnectorID: "conn_gh", TargetType: connectors.TargetTask, TargetID: "task-1", Enabled: true},
			{Namespace: "ns-1", ConnectorID: "conn_gh", TargetType: connectors.TargetThread, TargetID: "thread-1", Enabled: true},
			{Namespace: "ns-1", ConnectorID: "conn_gl", TargetType: connectors.TargetSandbox, TargetID: "sbx-1", Enabled: true},
			{Namespace: "ns-1", ConnectorID: "conn_off", TargetType: connectors.TargetAgent, TargetID: "agent-1", Enabled: true},
			{Namespace: "ns-1", ConnectorID: "conn_gl", TargetType: connectors.TargetAgent, TargetID: "agent-other", Enabled: true},
			{Namespace: "ns-1", ConnectorID: "conn_gl", TargetType: connectors.TargetTask, TargetID: "task-1", Enabled: false},
		},
	}
	d := NewTaskDispatcher(newMemTaskStore(), nil, nil, "worker-conn")
	d.SetConnectorStore(cs)

	resolved, err := d.resolveConnectorBindings(context.Background(), "ns-1", "agent-1", "task-1", "thread-1", "sbx-1")
	if err != nil {
		t.Fatalf("resolveConnectorBindings failed: %v", err)
	}
	wantSlugs := []string{"github", "gitlab", "linear"}
	if !slices.Equal(resolved.slugs, wantSlugs) {
		t.Fatalf("got slugs %v, want %v", resolved.slugs, wantSlugs)
	}
	wantIDs := []string{"conn_gh", "conn_gl", "conn_lin"}
	if !slices.Equal(resolved.connectorIDs, wantIDs) {
		t.Fatalf("got connectorIDs %v, want %v", resolved.connectorIDs, wantIDs)
	}
}

func TestAcquireDedicatedRunnerConnectorOnlySetsBrokerAndMergesEnv(t *testing.T) {
	t.Setenv(connectorGatewayURLEnv, "https://connector-gw.example.com/")
	ctx := context.Background()
	scheme := newConnectorTestScheme(t)
	memStore := newMemTaskStore()

	agentConnID := "agent-conn"
	task := &store.Task{
		ID:            "task-conn-ded",
		Namespace:     "default",
		AgentID:       &agentConnID,
		WorkspaceName: "ws-conn",
	}
	exec := &store.Execution{
		ID:        "exec-conn-ded",
		TaskID:    task.ID,
		Namespace: task.Namespace,
	}
	profile := &store.Agent{
		ID:          "agent-conn",
		HarnessType: "codex",
		ModelName:   "gpt-4o",
	}
	_, _, _ = memStore.CreateTask(ctx, task, exec.ID)

	cs := &fakeConnectorCapabilityStore{
		connectors: []connectors.Connector{
			{ID: "conn_lin", Namespace: "default", Slug: "linear", Enabled: true},
			{ID: "conn_gh", Namespace: "default", Slug: "github", Enabled: true},
		},
		bindings: []connectors.Binding{
			{Namespace: "default", ConnectorID: "conn_lin", TargetType: connectors.TargetAgent, TargetID: "agent-conn", Enabled: true},
			{Namespace: "default", ConnectorID: "conn_gh", TargetType: connectors.TargetTask, TargetID: task.ID, Enabled: true},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&sandboxesv1alpha1.Sandbox{}).Build()
	d := NewTaskDispatcher(memStore, fakeClient, nil, "worker-conn-ded")
	d.SetConnectorStore(cs)

	go func() {
		for i := 0; i < 50; i++ {
			time.Sleep(5 * time.Millisecond)
			var sbx sandboxesv1alpha1.Sandbox
			if err := fakeClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: "sbx-exec-conn-ded"}, &sbx); err == nil {
				sbx.UID = types.UID("uid-ded-123")
				sbx.Status.Phase = sandboxesv1alpha1.SandboxPhaseRunning
				sbx.Status.PodName = "pod-exec-conn-ded"
				_ = fakeClient.Status().Update(ctx, &sbx)
				_ = fakeClient.Update(ctx, &sbx)
				return
			}
		}
	}()

	plan, err := agents.Plan(task, agents.AgentFromStore(profile), nil)
	if err != nil {
		t.Fatalf("agents.Plan failed: %v", err)
	}
	plan.Provider = ""
	if err := plan.SetProviderEnv(map[string]string{"EXISTING_LLM_KEY": "keep-me"}); err != nil {
		t.Fatalf("seed ProviderEnv: %v", err)
	}

	runner, err := d.acquireRunner(ctx, task, exec, profile, &plan)
	if err != nil {
		t.Fatalf("acquireRunner failed: %v", err)
	}

	created := &sandboxesv1alpha1.Sandbox{}
	if err := fakeClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: "sbx-exec-conn-ded"}, created); err != nil {
		t.Fatalf("get created sandbox: %v", err)
	}
	if !created.Spec.Network.AllowAPIBroker {
		t.Fatal("expected AllowAPIBroker=true for connector-only run")
	}
	if created.Annotations[sandboxCreationIDAnnotation] != "exec-conn-ded" {
		t.Fatalf("unexpected creation-id annotation: %q", created.Annotations[sandboxCreationIDAnnotation])
	}

	providerEnv := decodePlanProviderEnv(t, &plan)
	if providerEnv["EXISTING_LLM_KEY"] != "keep-me" {
		t.Fatalf("expected existing LLM env to be preserved, got %v", providerEnv)
	}
	if providerEnv["BUDDY_BROKER_URL"] != "https://connector-gw.example.com" {
		t.Fatalf("unexpected BUDDY_BROKER_URL: %q", providerEnv["BUDDY_BROKER_URL"])
	}
	if providerEnv["BUDDY_BROKER_TOKEN"] != cs.lastIssuedRawToken {
		t.Fatalf("unexpected BUDDY_BROKER_TOKEN: %q", providerEnv["BUDDY_BROKER_TOKEN"])
	}
	if providerEnv["BUDDY_CONNECTOR_SLUGS"] != "github,linear" {
		t.Fatalf("unexpected BUDDY_CONNECTOR_SLUGS: %q", providerEnv["BUDDY_CONNECTOR_SLUGS"])
	}

	if len(cs.issued) != 1 {
		t.Fatalf("expected 1 issued capability, got %d", len(cs.issued))
	}
	maxExpectedTTL := time.Now().Add(24 * time.Hour)
	if !cs.issued[0].ExpiresAt.Before(maxExpectedTTL) {
		t.Fatalf("expected execution-bounded TTL < 24h, got %v", cs.issued[0].ExpiresAt)
	}
	if len(cs.activated) != 1 {
		t.Fatalf("expected 1 activation, got %d", len(cs.activated))
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runner.Release(cancelledCtx, 1, 1, true); err != nil {
		t.Fatalf("runner.Release failed: %v", err)
	}
	if len(cs.revokedHashes) != 1 {
		t.Fatalf("expected 1 revoked capability hash, got %d", len(cs.revokedHashes))
	}
	if !cs.revokedWithLiveCtx {
		t.Fatal("expected Release to revoke capability with a detached live context")
	}
}

func TestAcquireThreadWarmRunnerActivatesAndRevokesConnectorCapability(t *testing.T) {
	ctx := context.Background()
	scheme := newConnectorTestScheme(t)
	ws := newMemWarmThreadStore()
	threadID := "thread-conn-1"
	const warmAgentID = "agent-warm-1"
	threadAgentID := warmAgentID
	ws.threads[threadID] = &store.Thread{
		ID:              threadID,
		Namespace:       "default",
		AgentID:         &threadAgentID,
		WarmSandboxName: "sbx-thread-conn-1",
	}

	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "sbx-thread-conn-1",
			Namespace:   "default",
			UID:         types.UID("uid-warm-456"),
			Annotations: map[string]string{sandboxCreationIDAnnotation: "thread-conn-1"},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image:   "img:v1",
			Network: sandboxesv1alpha1.NetworkSpec{AllowAPIBroker: true},
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "pod-warm-1",
		},
	}

	agentWarmID := warmAgentID
	task := &store.Task{ID: "task-warm", Namespace: "default", AgentID: &agentWarmID, ThreadID: &threadID}
	exec := &store.Execution{ID: "exec-warm-1", TaskID: task.ID, Namespace: task.Namespace}
	profile := &store.Agent{ID: warmAgentID, HarnessType: "codex"}
	ws.tasks[task.ID] = task
	ws.executions[exec.ID] = exec

	cs := &fakeConnectorCapabilityStore{
		connectors: []connectors.Connector{
			{ID: "conn_gh", Namespace: "default", Slug: "github", Enabled: true},
		},
		bindings: []connectors.Binding{
			{Namespace: "default", ConnectorID: "conn_gh", TargetType: connectors.TargetThread, TargetID: threadID, Enabled: true},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).WithStatusSubresource(sbx).Build()
	d := NewTaskDispatcher(ws, fakeClient, nil, "worker-warm")
	d.SetConnectorStore(cs)

	plan, err := agents.Plan(task, agents.AgentFromStore(profile), nil)
	if err != nil {
		t.Fatalf("agents.Plan failed: %v", err)
	}
	plan.Provider = ""
	plan.Image = "img:v1"

	runner, err := d.acquireThreadWarmRunner(ctx, task, exec, profile, &plan)
	if err != nil {
		t.Fatalf("acquireThreadWarmRunner failed: %v", err)
	}
	if len(cs.activated) != 1 || cs.activated[0].sandboxUID != "uid-warm-456" {
		t.Fatalf("expected activation with uid-warm-456, got %+v", cs.activated)
	}
	providerEnv := decodePlanProviderEnv(t, &plan)
	if providerEnv["BUDDY_BROKER_URL"] != defaultConnectorGatewayURL {
		t.Fatalf("expected default broker URL, got %q", providerEnv["BUDDY_BROKER_URL"])
	}
	if providerEnv["BUDDY_CONNECTOR_SLUGS"] != "github" {
		t.Fatalf("expected github slug, got %q", providerEnv["BUDDY_CONNECTOR_SLUGS"])
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runner.Release(cancelledCtx, 1, 1, true); err != nil {
		t.Fatalf("warm runner Release failed: %v", err)
	}
	if len(cs.revokedHashes) != 1 || !cs.revokedWithLiveCtx {
		t.Fatalf("expected detached revocation, got hashes=%d live=%v", len(cs.revokedHashes), cs.revokedWithLiveCtx)
	}
}

func TestAcquirePoolScratchRunnerActivatesAndRevokesConnectorCapability(t *testing.T) {
	ctx := context.Background()
	scheme := newConnectorTestScheme(t)
	memStore := newMemTaskStore()

	pool := &sandboxesv1alpha1.SandboxPool{
		ObjectMeta: metav1.ObjectMeta{Name: "pool-1", Namespace: "default"},
		Spec: sandboxesv1alpha1.SandboxPoolSpec{
			Template: sandboxesv1alpha1.SandboxTemplateSpec{
				Image:          "img:pool",
				AllowAPIBroker: true,
			},
		},
	}
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-pool-1",
			Namespace: "default",
			UID:       types.UID("uid-pool-789"),
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image:   "img:pool",
			Network: sandboxesv1alpha1.NetworkSpec{AllowAPIBroker: true},
		},
	}
	agentPoolID := "agent-pool"
	task := &store.Task{ID: "task-pool", Namespace: "default", AgentID: &agentPoolID}
	exec := &store.Execution{ID: "exec-pool-1", TaskID: task.ID, Namespace: task.Namespace}
	profile := &store.Agent{ID: "agent-pool", HarnessType: "codex"}
	_, _, _ = memStore.CreateTask(ctx, task, exec.ID)

	cs := &fakeConnectorCapabilityStore{
		connectors: []connectors.Connector{
			{ID: "conn_gl", Namespace: "default", Slug: "gitlab", Enabled: true},
		},
		bindings: []connectors.Binding{
			{Namespace: "default", ConnectorID: "conn_gl", TargetType: connectors.TargetSandbox, TargetID: "sbx-pool-1", Enabled: true},
		},
	}

	fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(pool, sbx).WithStatusSubresource(&sandboxesv1alpha1.SandboxLease{}).Build()
	d := NewTaskDispatcher(memStore, fakeClient, nil, "worker-pool")
	d.SetConnectorStore(cs)

	go func() {
		for i := 0; i < 50; i++ {
			time.Sleep(5 * time.Millisecond)
			lease := &sandboxesv1alpha1.SandboxLease{}
			if err := fakeClient.Get(ctx, client.ObjectKey{Namespace: "default", Name: "lease-exec-pool-1"}, lease); err == nil {
				lease.Status.Phase = sandboxesv1alpha1.SandboxLeasePhaseBound
				lease.Status.BoundSandboxRef = &corev1.LocalObjectReference{Name: "sbx-pool-1"}
				lease.Status.BoundPodName = "pod-pool-1"
				_ = fakeClient.Status().Update(ctx, lease)
				return
			}
		}
	}()

	plan, err := agents.Plan(task, agents.AgentFromStore(profile), nil)
	if err != nil {
		t.Fatalf("agents.Plan failed: %v", err)
	}
	plan.Provider = ""
	plan.Image = "img:pool"

	runner, used, err := d.acquirePoolScratchRunner(ctx, task, exec, profile, &plan)
	if err != nil || !used {
		t.Fatalf("acquirePoolScratchRunner failed: used=%v err=%v", used, err)
	}
	if len(cs.activated) != 1 || cs.activated[0].sandboxUID != "uid-pool-789" {
		t.Fatalf("expected activation with uid-pool-789, got %+v", cs.activated)
	}
	providerEnv := decodePlanProviderEnv(t, &plan)
	if providerEnv["BUDDY_CONNECTOR_SLUGS"] != "gitlab" {
		t.Fatalf("expected gitlab slug, got %q", providerEnv["BUDDY_CONNECTOR_SLUGS"])
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := runner.Release(cancelledCtx, 1, 1, true); err != nil {
		t.Fatalf("pool runner Release failed: %v", err)
	}
	if len(cs.revokedHashes) != 1 || !cs.revokedWithLiveCtx {
		t.Fatalf("expected detached revocation, got hashes=%d live=%v", len(cs.revokedHashes), cs.revokedWithLiveCtx)
	}
}

func TestConnectorCleanupBudgetExceededOrphanAndSweeper(t *testing.T) {
	cs := &fakeConnectorCapabilityStore{}
	d := NewTaskDispatcher(newMemTaskStore(), fake.NewClientBuilder().WithScheme(newConnectorTestScheme(t)).Build(), nil, "worker-clean")
	d.SetConnectorStore(cs)

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	sbxName := "sbx-budget-1"
	d.cleanupBudgetExceededRunner(cancelledCtx, &store.Task{ID: "t1", Namespace: "default"}, &store.Execution{
		ID:          "exec_budget_1",
		Namespace:   "default",
		SandboxName: &sbxName,
	})
	if len(cs.revokedSandboxes) != 1 || !cs.revokedSandboxes[0].ctxLive || cs.revokedSandboxes[0].creationID != "exec-budget-1" {
		t.Fatalf("unexpected budget exceeded revoke: %+v", cs.revokedSandboxes)
	}

	orphanSbx := "sbx-orphan-1"
	d.cleanupOrphanSandbox(cancelledCtx, store.Execution{
		ID:          "exec_orphan_1",
		Namespace:   "default",
		SandboxName: &orphanSbx,
	})
	if len(cs.revokedSandboxes) != 2 || !cs.revokedSandboxes[1].ctxLive || cs.revokedSandboxes[1].sandboxName != orphanSbx {
		t.Fatalf("unexpected orphan revoke: %+v", cs.revokedSandboxes)
	}

	d.sweepConnectorCapabilities(context.Background())
	if cs.sweepCalls != 1 {
		t.Fatalf("expected 1 SweepExpiredCapabilities call, got %d", cs.sweepCalls)
	}
	if cs.mcpSweepCalls != 1 {
		t.Fatalf("expected 1 SweepExpiredMCPSessions call, got %d", cs.mcpSweepCalls)
	}
}
