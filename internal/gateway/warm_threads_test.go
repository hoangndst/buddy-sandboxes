package gateway

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	testWarmImgV1 = "img:v1"
	testWarmImgV2 = "img:v2"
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

type memWarmThreadStore struct {
	*memTaskStore
	wmu           sync.Mutex
	threads       map[string]*store.Thread
	bindRunnerErr error
}

func newMemWarmThreadStore() *memWarmThreadStore {
	return &memWarmThreadStore{
		memTaskStore: newMemTaskStore(),
		threads:      make(map[string]*store.Thread),
	}
}

func (m *memWarmThreadStore) BindExecutionRunner(ctx context.Context, executionID, leaseName, sandboxName string) error {
	if m.bindRunnerErr != nil {
		return m.bindRunnerErr
	}
	return m.memTaskStore.BindExecutionRunner(ctx, executionID, leaseName, sandboxName)
}

func (m *memWarmThreadStore) GetThread(_ context.Context, id string) (*store.Thread, error) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	th, ok := m.threads[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	cp := *th
	return &cp, nil
}

func (m *memWarmThreadStore) SetThreadRunningTurn(_ context.Context, threadID, sandboxName string) error {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	if th, ok := m.threads[threadID]; ok {
		th.WarmSandboxName = sandboxName
		th.WarmState = store.ThreadWarmStateRunningTurn
		th.IdleExpiresAt = nil
	}
	return nil
}

func (m *memWarmThreadStore) ClearThreadWarmSandbox(_ context.Context, threadID string) error {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	if th, ok := m.threads[threadID]; ok {
		th.WarmSandboxName = ""
		th.WarmState = store.ThreadWarmStateNone
		th.IdleExpiresAt = nil
	}
	return nil
}

func (m *memWarmThreadStore) ClaimExpiredWarmThreads(_ context.Context, limit int) ([]store.Thread, error) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	now := time.Now()
	var out []store.Thread
	for _, th := range m.threads {
		if th.WarmState == store.ThreadWarmStateIdleWarm &&
			th.IdleExpiresAt != nil &&
			!th.IdleExpiresAt.After(now) {
			th.WarmState = store.ThreadWarmStateSuspending
			out = append(out, *th)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (m *memWarmThreadStore) CompleteThreadSuspend(_ context.Context, threadID string, sandboxExists bool) error {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	th, ok := m.threads[threadID]
	if !ok {
		return nil
	}
	if th.WarmState != store.ThreadWarmStateSuspending &&
		th.WarmState != store.ThreadWarmStateIdleWarm &&
		th.WarmState != store.ThreadWarmStateWaking {
		return nil
	}
	if !sandboxExists {
		th.WarmSandboxName = ""
		th.WarmState = store.ThreadWarmStateNone
		th.IdleExpiresAt = nil
		return nil
	}
	th.WarmState = store.ThreadWarmStateSleeping
	th.IdleExpiresAt = nil
	return nil
}

func (m *memWarmThreadStore) RecoverStuckSuspendingThreads(context.Context, time.Duration) ([]store.Thread, error) {
	return nil, nil
}

func (m *memWarmThreadStore) ClaimIdleWarmThreadsOnWorkspace(_ context.Context, namespace, workspaceName, excludeThreadID string) ([]store.Thread, error) {
	m.wmu.Lock()
	defer m.wmu.Unlock()
	var out []store.Thread
	for _, th := range m.threads {
		if th.Namespace == namespace &&
			th.WorkspaceName == workspaceName &&
			th.WarmState == store.ThreadWarmStateIdleWarm &&
			th.ID != excludeThreadID {
			th.WarmState = store.ThreadWarmStateSuspending
			out = append(out, *th)
		}
	}
	return out, nil
}

func TestEnsureThreadSandboxInlineWorkspaceUsesRetain(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	k8sClient := fake.NewClientBuilder().WithScheme(scheme).
		WithStatusSubresource(&sandboxesv1alpha1.Sandbox{}).
		Build()
	ws := newMemWarmThreadStore()
	th := &store.Thread{ID: "thr_inline_1", Namespace: "team-a", WarmState: store.ThreadWarmStateWaking}
	ws.threads[th.ID] = th

	d := NewTaskDispatcher(ws, k8sClient, nil, "worker-test")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	sbxName := fmt.Sprintf("sbx-%s", cleanResourceID(th.ID))
	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cur := &sandboxesv1alpha1.Sandbox{}
				if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: "team-a", Name: sbxName}, cur); err == nil {
					if cur.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning {
						cur.Status.Phase = sandboxesv1alpha1.SandboxPhaseRunning
						cur.Status.PodName = "pod-inline-1"
						_ = k8sClient.Status().Update(ctx, cur)
						return
					}
				}
			}
		}
	}()

	sbx, err := d.ensureThreadSandbox(ctx, ws, th, &store.Task{ID: "t1", Namespace: "team-a"}, "exec-t1", testWarmImgV1)
	if err != nil {
		t.Fatalf("ensureThreadSandbox: %v", err)
	}
	if sbx.Spec.Workspace.ReclaimPolicy != sandboxesv1alpha1.WorkspaceReclaimRetain {
		t.Fatalf("expected inline workspace ReclaimPolicy Retain, got %q", sbx.Spec.Workspace.ReclaimPolicy)
	}
}

func TestEnsureThreadSandboxWaitsForDeletionBeforeRecreate(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	thID := "thr_replace_1"
	sbxName := fmt.Sprintf("sbx-%s", cleanResourceID(thID))
	oldSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:       sbxName,
			Namespace:  "team-a",
			Finalizers: []string{"sandboxes.buddy.io/workspace-binding"},
			Labels:     map[string]string{labelThreadID: thID},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image: testWarmImgV1,
		},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
			PodName: "pod-old",
		},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(oldSbx).
		WithStatusSubresource(&sandboxesv1alpha1.Sandbox{}).
		Build()

	ws := newMemWarmThreadStore()
	th := &store.Thread{
		ID:              thID,
		Namespace:       "team-a",
		WarmSandboxName: sbxName,
		WarmState:       store.ThreadWarmStateWaking,
	}
	ws.threads[th.ID] = th

	d := NewTaskDispatcher(ws, k8sClient, nil, "worker-test")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Simulate controller releasing finalizer after DeletionTimestamp is set, then marking replacement Running.
	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		releasedOld := false
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				cur := &sandboxesv1alpha1.Sandbox{}
				err := k8sClient.Get(ctx, client.ObjectKey{Namespace: "team-a", Name: sbxName}, cur)
				if err != nil {
					continue
				}
				if !releasedOld && cur.DeletionTimestamp != nil && len(cur.Finalizers) > 0 {
					// Delay slightly to prove ensureThreadSandbox waits for deletion rather than racing Create.
					time.Sleep(100 * time.Millisecond)
					patch := client.MergeFrom(cur.DeepCopy())
					cur.Finalizers = nil
					_ = k8sClient.Patch(ctx, cur, patch)
					releasedOld = true
					continue
				}
				if releasedOld && cur.DeletionTimestamp == nil && cur.Spec.Image == testWarmImgV2 {
					cur.Status.Phase = sandboxesv1alpha1.SandboxPhaseRunning
					cur.Status.PodName = "pod-new"
					_ = k8sClient.Status().Update(ctx, cur)
					return
				}
			}
		}
	}()

	sbx, err := d.ensureThreadSandbox(ctx, ws, th, &store.Task{ID: "t2", Namespace: "team-a"}, "exec-t2", testWarmImgV2)
	if err != nil {
		t.Fatalf("ensureThreadSandbox replacement: %v", err)
	}
	if sbx.Spec.Image != testWarmImgV2 || sbx.Status.PodName != "pod-new" {
		t.Fatalf("expected replacement sandbox %s / pod-new, got image=%q pod=%q", testWarmImgV2, sbx.Spec.Image, sbx.Status.PodName)
	}
}

func TestCreateOrReuseThreadSandboxWaitsIfAlreadyExistsTerminating(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	thID := "thr_term_race"
	sbxName := fmt.Sprintf("sbx-%s", cleanResourceID(thID))
	now := metav1.Now()
	terminatingSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:              sbxName,
			Namespace:         "team-a",
			DeletionTimestamp: &now,
			Finalizers:        []string{"sandboxes.buddy.io/workspace-binding"},
			Labels:            map[string]string{labelThreadID: thID},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{Image: testWarmImgV1},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(terminatingSbx).Build()
	d := NewTaskDispatcher(newMemWarmThreadStore(), k8sClient, nil, "worker-test")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	go func() {
		time.Sleep(100 * time.Millisecond)
		cur := &sandboxesv1alpha1.Sandbox{}
		if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: "team-a", Name: sbxName}, cur); err == nil {
			patch := client.MergeFrom(cur.DeepCopy())
			cur.Finalizers = nil
			_ = k8sClient.Patch(ctx, cur, patch)
		}
	}()

	newSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      sbxName,
			Namespace: "team-a",
			Labels:    map[string]string{labelThreadID: thID},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{Image: testWarmImgV2},
	}
	if err := d.createOrReuseThreadSandbox(ctx, "team-a", thID, testWarmImgV2, newSbx); err != nil {
		t.Fatalf("createOrReuseThreadSandbox: %v", err)
	}
	got := &sandboxesv1alpha1.Sandbox{}
	if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: "team-a", Name: sbxName}, got); err != nil {
		t.Fatalf("get created sandbox: %v", err)
	}
	if got.Spec.Image != testWarmImgV2 || got.DeletionTimestamp != nil {
		t.Fatalf("expected active replacement %s, got image=%q deletion=%v", testWarmImgV2, got.Spec.Image, got.DeletionTimestamp)
	}
}

func TestAcquireThreadWarmRunnerSuspendsWarmHoldersBeforeDedicatedFallback(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	ownSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sbx-own", Namespace: "team-a"},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "img:v1", WorkspaceRef: &corev1.LocalObjectReference{Name: "ws-shared"}},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning, PodName: "pod-own"},
	}
	otherSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sbx-other", Namespace: "team-a"},
		Spec:       sandboxesv1alpha1.SandboxSpec{Image: "img:v1", WorkspaceRef: &corev1.LocalObjectReference{Name: "ws-shared"}},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning, PodName: "pod-other"},
	}
	wsObj := &sandboxesv1alpha1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: "ws-shared", Namespace: "team-a"},
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(wsObj, ownSbx, otherSbx).
		WithStatusSubresource(&sandboxesv1alpha1.Sandbox{}).
		Build()

	st := newMemWarmThreadStore()
	thID := "thr-1"
	execID := "exec-ded-1"
	st.executions[execID] = &store.Execution{ID: execID, TaskID: "task-1"}
	st.threads[thID] = &store.Thread{
		ID:              thID,
		Namespace:       "team-a",
		WorkspaceName:   "ws-shared",
		WarmSandboxName: "sbx-own",
		WarmState:       store.ThreadWarmStateWaking,
	}
	st.threads["thr-2"] = &store.Thread{
		ID:              "thr-2",
		Namespace:       "team-a",
		WorkspaceName:   "ws-shared",
		WarmSandboxName: "sbx-other",
		WarmState:       store.ThreadWarmStateIdleWarm,
	}

	d := NewTaskDispatcher(st, k8sClient, nil, "worker-test")
	dedSbxName := fmt.Sprintf("sbx-%s", cleanResourceID(execID))

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var dedicatedCreatedBeforeSuspend bool
	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for _, name := range []string{"sbx-own", "sbx-other"} {
					cur := &sandboxesv1alpha1.Sandbox{}
					if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: "team-a", Name: name}, cur); err == nil {
						if cur.Spec.Suspend && cur.Status.SuspensionPhase != sandboxesv1alpha1.SuspensionPhaseSuspended {
							cur.Status.SuspensionPhase = sandboxesv1alpha1.SuspensionPhaseSuspended
							_ = k8sClient.Status().Update(ctx, cur)
						}
					}
				}
				ded := &sandboxesv1alpha1.Sandbox{}
				if err := k8sClient.Get(ctx, client.ObjectKey{Namespace: "team-a", Name: dedSbxName}, ded); err == nil {
					ownCur := &sandboxesv1alpha1.Sandbox{}
					otherCur := &sandboxesv1alpha1.Sandbox{}
					_ = k8sClient.Get(ctx, client.ObjectKey{Namespace: "team-a", Name: "sbx-own"}, ownCur)
					_ = k8sClient.Get(ctx, client.ObjectKey{Namespace: "team-a", Name: "sbx-other"}, otherCur)
					if ownCur.Status.SuspensionPhase != sandboxesv1alpha1.SuspensionPhaseSuspended ||
						otherCur.Status.SuspensionPhase != sandboxesv1alpha1.SuspensionPhaseSuspended {
						dedicatedCreatedBeforeSuspend = true
					}
					if ded.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning {
						ded.Status.Phase = sandboxesv1alpha1.SandboxPhaseRunning
						ded.Status.PodName = "pod-ded-1"
						_ = k8sClient.Status().Update(ctx, ded)
						return
					}
				}
			}
		}
	}()

	task := &store.Task{
		ID:            "task-1",
		Namespace:     "team-a",
		WorkspaceName: "ws-shared",
		ThreadID:      &thID,
		TestOracle:    []string{"tests/"},
	}
	exec := &store.Execution{ID: execID, TaskID: task.ID}
	profile := &store.Agent{ID: "agent-1", HarnessType: "codex"}
	plan := &agents.RunPlan{Image: "img:v1", TimeoutSeconds: 60}

	runner, err := d.acquireThreadWarmRunner(ctx, task, exec, profile, plan)
	if err != nil {
		t.Fatalf("acquireThreadWarmRunner: %v", err)
	}
	if runner.SandboxName() != dedSbxName {
		t.Fatalf("expected dedicated sandbox %q, got %q", dedSbxName, runner.SandboxName())
	}
	if dedicatedCreatedBeforeSuspend {
		t.Fatalf("dedicated sandbox was created before warm holders finished suspending")
	}
	if got := st.threads[thID].WarmState; got != store.ThreadWarmStateSleeping {
		t.Fatalf("expected own thread warm_state sleeping, got %q", got)
	}
	if got := st.threads["thr-2"].WarmState; got != store.ThreadWarmStateSleeping {
		t.Fatalf("expected other thread warm_state sleeping, got %q", got)
	}
}

func TestWaitForSandboxDeletedReturnsNotFoundImmediately(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	d := NewTaskDispatcher(newMemTaskStore(), k8sClient, nil, "worker-test")
	if err := d.waitForSandboxDeleted(context.Background(), "team-a", "missing-sbx"); err != nil {
		t.Fatalf("expected nil for missing sandbox, got %v", err)
	}
	_ = k8serrors.IsNotFound(nil)
}

func TestCreateOrReuseThreadSandboxDeletesAndRecreatesFailedSandbox(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)

	thID := "thr-failed-recreate"
	sbxName := fmt.Sprintf("sbx-%s", cleanResourceID(thID))
	failedSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      sbxName,
			Namespace: "team-a",
			Labels:    map[string]string{labelThreadID: thID},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{Image: testWarmImgV1},
		Status: sandboxesv1alpha1.SandboxStatus{
			Phase: sandboxesv1alpha1.SandboxPhaseFailed,
		},
	}

	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(failedSbx).Build()
	d := NewTaskDispatcher(newMemWarmThreadStore(), k8sClient, nil, "worker-test")

	freshSbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      sbxName,
			Namespace: "team-a",
			Labels:    map[string]string{labelThreadID: thID},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{Image: testWarmImgV1},
	}
	if err := d.createOrReuseThreadSandbox(context.Background(), "team-a", thID, testWarmImgV1, freshSbx); err != nil {
		t.Fatalf("createOrReuseThreadSandbox: %v", err)
	}

	got := &sandboxesv1alpha1.Sandbox{}
	if err := k8sClient.Get(context.Background(), client.ObjectKey{Namespace: "team-a", Name: sbxName}, got); err != nil {
		t.Fatalf("Get recreated sandbox: %v", err)
	}
	if got.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
		t.Fatalf("expected failed sandbox to be deleted and recreated, still got phase %q", got.Status.Phase)
	}
}

func TestSweepWarmThreadsLeavesThreadSuspendingOnPatchFailure(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)

	thID := "thr-suspend-fail"
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sbx-suspend-fail",
			Namespace: "team-a",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image:   testWarmImgV1,
			Suspend: false,
		},
	}

	k8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(sbx).
		WithInterceptorFuncs(interceptor.Funcs{
			Patch: func(ctx context.Context, cl client.WithWatch, obj client.Object, patch client.Patch, opts ...client.PatchOption) error {
				return fmt.Errorf("apiserver transient patch error")
			},
		}).
		Build()

	st := newMemWarmThreadStore()
	past := time.Now().Add(-1 * time.Minute)
	st.threads[thID] = &store.Thread{
		ID:              thID,
		Namespace:       "team-a",
		WarmSandboxName: sbx.Name,
		WarmState:       store.ThreadWarmStateIdleWarm,
		IdleExpiresAt:   &past,
	}

	d := NewTaskDispatcher(st, k8sClient, nil, "worker-test")
	d.sweepWarmThreads(context.Background())

	if got := st.threads[thID].WarmState; got != store.ThreadWarmStateSuspending {
		t.Fatalf("expected thread to remain in suspending for recovery after patch failure, got %q", got)
	}
}

func TestAcquireThreadWarmRunnerRecordsSandboxBeforeBindFailures(t *testing.T) {
	scheme := runtime.NewScheme()
	_ = sandboxesv1alpha1.AddToScheme(scheme)
	_ = corev1.AddToScheme(scheme)

	for _, tc := range []struct {
		name          string
		provider      string
		bindRunnerErr error
	}{
		{
			name:     "bindTurnProviderEnv failure",
			provider: "openai",
		},
		{
			name:          "BindExecutionRunner failure",
			bindRunnerErr: fmt.Errorf("db bind failure"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thID := "thr-bind-fail"
			sbxName := fmt.Sprintf("sbx-%s", cleanResourceID(thID))
			sbx := &sandboxesv1alpha1.Sandbox{
				ObjectMeta: metav1.ObjectMeta{
					Name:      sbxName,
					Namespace: "team-a",
					Labels:    map[string]string{labelThreadID: thID},
				},
				Spec: sandboxesv1alpha1.SandboxSpec{Image: testWarmImgV1},
				Status: sandboxesv1alpha1.SandboxStatus{
					Phase:   sandboxesv1alpha1.SandboxPhaseRunning,
					PodName: "pod-1",
				},
			}
			k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()

			st := newMemWarmThreadStore()
			st.bindRunnerErr = tc.bindRunnerErr
			st.threads[thID] = &store.Thread{
				ID:        thID,
				Namespace: "team-a",
				WarmState: store.ThreadWarmStateWaking,
			}
			execID := "exec-bind-fail"
			st.executions[execID] = &store.Execution{ID: execID, TaskID: "task-bind-fail"}

			d := NewTaskDispatcher(st, k8sClient, nil, "worker-test")
			task := &store.Task{
				ID:        "task-bind-fail",
				Namespace: "team-a",
				ThreadID:  &thID,
			}
			exec := &store.Execution{ID: execID, TaskID: task.ID}
			profile := &store.Agent{ID: "agent-1", HarnessType: "codex"}
			plan := &agents.RunPlan{Image: testWarmImgV1, Provider: tc.provider, TimeoutSeconds: 60}

			if _, err := d.acquireThreadWarmRunner(context.Background(), task, exec, profile, plan); err == nil {
				t.Fatalf("expected acquireThreadWarmRunner to fail")
			}

			got := st.threads[thID]
			if got.WarmSandboxName != sbxName {
				t.Fatalf("expected warm_sandbox_name %q recorded before failure, got %q", sbxName, got.WarmSandboxName)
			}
			if got.WarmState != store.ThreadWarmStateRunningTurn {
				t.Fatalf("expected warm_state %q recorded before failure, got %q", store.ThreadWarmStateRunningTurn, got.WarmState)
			}
		})
	}
}
