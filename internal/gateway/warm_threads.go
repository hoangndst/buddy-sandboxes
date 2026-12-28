package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	statusWaitingForInput         = "waiting_for_input"
	labelThreadID                 = "sandboxes.buddy.io/thread-id"
	labelSandbox                  = "sandboxes.buddy.io/sandbox"
	labelManagedBy                = "sandboxes.buddy.io/managed-by"
	labelReclaimPolicy            = "sandboxes.buddy.io/reclaim-policy"
	labelWorkspace                = "sandboxes.buddy.io/workspace"
	managedByControllerValue      = "buddy-sandbox-controller"
	sandboxRunningPollInterval    = 200 * time.Millisecond
	warmThreadSweepWorkers        = 4
	warmThreadCleanupTimeout      = 15 * time.Second
	defaultWarmThreadRetainPVCTTL = 7 * 24 * time.Hour
)

type warmThreadStore interface {
	GetThread(ctx context.Context, id string) (*store.Thread, error)
	SetThreadRunningTurn(ctx context.Context, threadID, sandboxName string) error
	ClearThreadWarmSandbox(ctx context.Context, threadID string) error
	ClaimExpiredWarmThreads(ctx context.Context, limit int) ([]store.Thread, error)
	CompleteThreadSuspend(ctx context.Context, threadID string, sandboxExists bool) error
	RecoverStuckSuspendingThreads(ctx context.Context, staleAfter time.Duration) ([]store.Thread, error)
	ClaimIdleWarmThreadsOnWorkspace(ctx context.Context, namespace, workspaceName, excludeThreadID string) ([]store.Thread, error)
}

type warmThreadRunner struct {
	namespace                 string
	name                      string
	podName                   string
	brokerCapabilities        credentials.ProviderCapabilityLifecycle
	capabilityHash            []byte
	connectorCapabilities     ConnectorCapabilityLifecycle
	connectorCapabilityHash   []byte
	platformMCPCapabilities   PlatformMCPCapabilityLifecycle
	platformMCPCapabilityHash []byte
}

func (r *warmThreadRunner) PodName() string     { return r.podName }
func (r *warmThreadRunner) SandboxName() string { return r.name }
func (r *warmThreadRunner) Namespace() string   { return r.namespace }

func (r *warmThreadRunner) Release(ctx context.Context, _ int, _ int, _ bool) error {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseOperationTimeout)
	defer cancel()

	if r.brokerCapabilities != nil && len(r.capabilityHash) > 0 {
		if err := r.brokerCapabilities.Revoke(releaseCtx, r.capabilityHash); err != nil {
			slog.Warn("failed to revoke broker capability on warm thread release",
				"namespace", r.namespace,
				"sandbox", r.name,
				"error", err,
			)
		}
	}
	revokeConnectorCapabilityDetached(releaseCtx, r.connectorCapabilities, r.connectorCapabilityHash, r.namespace, r.name)
	revokePlatformMCPCapabilityDetached(releaseCtx, r.platformMCPCapabilities, r.platformMCPCapabilityHash, r.namespace, r.name)
	return nil
}

type poolScratchRunner struct {
	client                    client.Client
	namespace                 string
	name                      string
	leaseName                 string
	podName                   string
	brokerCapabilities        credentials.ProviderCapabilityLifecycle
	capabilityHash            []byte
	connectorCapabilities     ConnectorCapabilityLifecycle
	connectorCapabilityHash   []byte
	platformMCPCapabilities   PlatformMCPCapabilityLifecycle
	platformMCPCapabilityHash []byte
}

func (r *poolScratchRunner) PodName() string     { return r.podName }
func (r *poolScratchRunner) SandboxName() string { return r.name }
func (r *poolScratchRunner) Namespace() string   { return r.namespace }

func (r *poolScratchRunner) Release(ctx context.Context, _ int, _ int, _ bool) error {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseOperationTimeout)
	defer cancel()

	if r.brokerCapabilities != nil && len(r.capabilityHash) > 0 {
		if err := r.brokerCapabilities.Revoke(releaseCtx, r.capabilityHash); err != nil {
			slog.Warn("failed to revoke broker capability on pool scratch release",
				"namespace", r.namespace,
				"sandbox", r.name,
				"lease", r.leaseName,
				"error", err,
			)
		}
	}
	revokeConnectorCapabilityDetached(releaseCtx, r.connectorCapabilities, r.connectorCapabilityHash, r.namespace, r.name)
	revokePlatformMCPCapabilityDetached(releaseCtx, r.platformMCPCapabilities, r.platformMCPCapabilityHash, r.namespace, r.name)
	if r.client == nil || r.leaseName == "" {
		return nil
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		lease := &sandboxesv1alpha1.SandboxLease{}
		if err := r.client.Get(releaseCtx, client.ObjectKey{Namespace: r.namespace, Name: r.leaseName}, lease); err != nil {
			if k8serrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		if lease.Spec.Released {
			return nil
		}
		patch := client.MergeFrom(lease.DeepCopy())
		lease.Spec.Released = true
		if err := r.client.Patch(releaseCtx, lease, patch); err != nil {
			if k8serrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		return nil
	})
}

func (d *TaskDispatcher) acquireThreadWarmRunner(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan *agents.RunPlan,
) (RunnerInstance, error) {
	threadID := strings.TrimSpace(*task.ThreadID)
	if strings.TrimSpace(task.WorkspaceName) != "" {
		d.preemptIdleWarmWorkspace(ctx, task.Namespace, task.WorkspaceName, threadID)
	}

	ws, ok := d.store.(warmThreadStore)
	if !ok {
		return d.acquireDedicatedWorkspaceRunnerWithPlan(ctx, task, exec, profile, plan)
	}
	if len(task.TestOracle) > 0 || plan.IsCustomHarness {
		if strings.TrimSpace(task.WorkspaceName) != "" {
			if th, err := ws.GetThread(ctx, threadID); err == nil && th.WarmSandboxName != "" {
				d.suspendAndCompleteThread(ctx, ws, task.Namespace, th.ID, th.WarmSandboxName)
			}
		}
		return d.acquireDedicatedWorkspaceRunnerWithPlan(ctx, task, exec, profile, plan)
	}

	th, err := ws.GetThread(ctx, threadID)
	if err != nil {
		return nil, fmt.Errorf("load thread %s: %w", threadID, err)
	}

	sbx, err := d.ensureThreadSandbox(ctx, ws, th, task, exec.ID, plan.Image)
	if err != nil {
		return nil, err
	}

	if err := ws.SetThreadRunningTurn(ctx, threadID, sbx.Name); err != nil {
		return nil, fmt.Errorf("record thread running turn: %w", err)
	}

	capHash, err := d.bindTurnProviderEnv(ctx, task, exec, profile, plan, sbx)
	if err != nil {
		return nil, err
	}

	creationID := cleanResourceID(sbx.Name)
	if sbx.Annotations != nil && sbx.Annotations[sandboxCreationIDAnnotation] != "" {
		creationID = sbx.Annotations[sandboxCreationIDAnnotation]
	}
	connectorStore, connectorCapHash, platformMCPStore, platformMCPCapHash, err := d.issueAndActivateTurnAuxCapabilities(
		ctx, task, exec, profile, plan, sbx, creationID, "turn",
	)
	if err != nil {
		if len(capHash) > 0 && d.brokerCapabilities != nil {
			_ = d.brokerCapabilities.Revoke(ctx, capHash)
		}
		return nil, err
	}

	if err := d.store.BindExecutionRunner(ctx, exec.ID, "", sbx.Name); err != nil {
		revokeBrokerCapabilityDetached(ctx, d.brokerCapabilities, capHash)
		revokeConnectorCapabilityDetached(ctx, connectorStore, connectorCapHash, sbx.Namespace, sbx.Name)
		revokePlatformMCPCapabilityDetached(ctx, platformMCPStore, platformMCPCapHash, sbx.Namespace, sbx.Name)
		return nil, fmt.Errorf("bind execution runner: %w", err)
	}

	return &warmThreadRunner{
		namespace:                 sbx.Namespace,
		name:                      sbx.Name,
		podName:                   sbx.Status.PodName,
		brokerCapabilities:        d.brokerCapabilities,
		capabilityHash:            capHash,
		connectorCapabilities:     connectorStore,
		connectorCapabilityHash:   connectorCapHash,
		platformMCPCapabilities:   platformMCPStore,
		platformMCPCapabilityHash: platformMCPCapHash,
	}, nil
}

func (d *TaskDispatcher) issueAndActivateTurnAuxCapabilities(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan *agents.RunPlan,
	sbx *sandboxesv1alpha1.Sandbox,
	creationID string,
	scopeLabel string,
) (ConnectorCapabilityLifecycle, []byte, PlatformMCPCapabilityLifecycle, []byte, error) {
	connectorCapHash, err := d.issueConnectorCapabilityForSandbox(ctx, task, exec, profile, plan, sbx, creationID)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	connectorStore := d.getConnectorStore()
	if len(connectorCapHash) > 0 && connectorStore != nil {
		if err := connectorStore.ActivateCapability(ctx, connectorCapHash, string(sbx.UID)); err != nil {
			revokeConnectorCapabilityDetached(ctx, connectorStore, connectorCapHash, sbx.Namespace, sbx.Name)
			return nil, nil, nil, nil, fmt.Errorf("activate %s connector capability: %w", scopeLabel, err)
		}
	}
	platformMCPCapHash, err := d.issuePlatformMCPCapabilityForSandbox(ctx, task, exec, profile, plan, sbx, creationID)
	if err != nil {
		revokeConnectorCapabilityDetached(ctx, connectorStore, connectorCapHash, sbx.Namespace, sbx.Name)
		return nil, nil, nil, nil, err
	}
	platformMCPStore := d.getPlatformMCPStore()
	if len(platformMCPCapHash) > 0 && platformMCPStore != nil {
		if err := platformMCPStore.ActivatePlatformMCPCapability(ctx, platformMCPCapHash, string(sbx.UID)); err != nil {
			revokeConnectorCapabilityDetached(ctx, connectorStore, connectorCapHash, sbx.Namespace, sbx.Name)
			revokePlatformMCPCapabilityDetached(ctx, platformMCPStore, platformMCPCapHash, sbx.Namespace, sbx.Name)
			return nil, nil, nil, nil, fmt.Errorf("activate %s platform mcp capability: %w", scopeLabel, err)
		}
	}
	return connectorStore, connectorCapHash, platformMCPStore, platformMCPCapHash, nil
}

func (d *TaskDispatcher) bindTurnProviderEnv(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan *agents.RunPlan,
	sbx *sandboxesv1alpha1.Sandbox,
) ([]byte, error) {
	provider := plan.Provider
	credID := resolveTaskCredentialID(task, profile)
	if provider == "" && credID == "" {
		return nil, nil
	}
	if d.providerCredentials == nil || d.brokerCapabilities == nil {
		return nil, &NonRetryableExecutionError{
			Err: fmt.Errorf("provider credential store is not configured on gateway"),
		}
	}
	model := d.resolveEffectiveTurnModel(ctx, task, profile, credID)
	exp := time.Now().Add(time.Duration(plan.TimeoutSeconds+plan.VerificationTimeoutSeconds+1800) * time.Second)
	creationID := ""
	if sbx.Annotations != nil {
		creationID = sbx.Annotations[sandboxCreationIDAnnotation]
	}
	if creationID == "" {
		creationID = cleanResourceID(sbx.Name)
	}

	env, hash, err := BuildTurnProviderEnv(ctx, d.providerCredentials, d.brokerCapabilities, ProviderBindingParams{
		UserID:                   task.UserID,
		Namespace:                task.Namespace,
		SandboxName:              sbx.Name,
		CreationID:               creationID,
		Provider:                 provider,
		CredentialID:             credID,
		Model:                    model,
		ExpiresAt:                &exp,
		TaskID:                   task.ID,
		ExecutionID:              exec.ID,
		HarnessSupportedAPIModes: plan.SupportedAPIModes,
		HarnessPreferredAPIMode:  plan.PreferredAPIMode,
	})
	if err != nil {
		var pErr *ProviderBindingError
		if errors.As(err, &pErr) && (pErr.StatusCode == http.StatusConflict || pErr.StatusCode == http.StatusBadRequest) {
			return nil, &NonRetryableExecutionError{Err: fmt.Errorf("configure provider credentials: %w", err)}
		}
		return nil, fmt.Errorf("configure provider credentials: %w", err)
	}
	if len(hash) > 0 {
		if err := d.brokerCapabilities.Activate(ctx, hash, string(sbx.UID)); err != nil {
			_ = d.brokerCapabilities.Revoke(ctx, hash)
			return nil, fmt.Errorf("activate turn provider capability: %w", err)
		}
	}
	if err := plan.SetProviderEnv(env); err != nil {
		if len(hash) > 0 {
			_ = d.brokerCapabilities.Revoke(ctx, hash)
		}
		return nil, err
	}
	return hash, nil
}

func (d *TaskDispatcher) resolveEffectiveTurnModel(ctx context.Context, task *store.Task, profile *store.Agent, credID string) string {
	var model string
	if task != nil && credID != "" {
		if credMeta, err := d.resolveTaskCredentialMeta(ctx, task, credID); err == nil {
			model = resolveTaskModel(task, profile, credMeta)
		}
	}
	if model == "" && task != nil && task.ModelName != nil && strings.TrimSpace(*task.ModelName) != "" {
		model = strings.TrimSpace(*task.ModelName)
	}
	if model == "" && profile != nil {
		model = profile.ModelName
	}
	return model
}

func emitWakeStatusEvent(ctx context.Context, db TaskStore, execID, message string) {
	sink, ok := db.(eventWriter)
	if !ok || execID == "" {
		return
	}
	raw, err := json.Marshal(map[string]string{
		"phase":   "waking",
		"message": message,
	})
	if err != nil {
		return
	}
	_ = sink.AppendExecutionEvents(ctx, execID, []store.ExecutionEvent{{
		Type: eventTypeStatus,
		Data: raw,
		TS:   time.Now().UTC(),
	}})
}

func (d *TaskDispatcher) ensureThreadSandbox(
	ctx context.Context,
	ws warmThreadStore,
	th *store.Thread,
	task *store.Task,
	execID string,
	image string,
) (*sandboxesv1alpha1.Sandbox, error) {
	if th.WarmSandboxName != "" {
		sbx := &sandboxesv1alpha1.Sandbox{}
		err := d.client.Get(ctx, client.ObjectKey{Namespace: task.Namespace, Name: th.WarmSandboxName}, sbx)
		if err == nil {
			if sbx.Spec.Image == image && sbx.DeletionTimestamp == nil && sbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseFailed {
				needsWake := sbx.Spec.Suspend || sbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning
				if sbx.Spec.Suspend {
					patch := client.MergeFrom(sbx.DeepCopy())
					sbx.Spec.Suspend = false
					if err := d.client.Patch(ctx, sbx, patch); err != nil {
						return nil, fmt.Errorf("wake thread sandbox %s: %w", sbx.Name, err)
					}
				}
				if needsWake {
					emitWakeStatusEvent(ctx, d.store, execID, "Waking sandbox...")
				}
				running, waitErr := d.waitForSandboxRunning(ctx, task.Namespace, sbx.Name)
				if waitErr != nil {
					d.cleanupFailedThreadSandbox(ws, th.ID, sbx)
					return nil, waitErr
				}
				return running, nil
			}
			if err := d.client.Delete(ctx, sbx); err != nil && !k8serrors.IsNotFound(err) {
				return nil, fmt.Errorf("delete thread sandbox %s: %w", sbx.Name, err)
			}
			if err := d.waitForSandboxDeleted(ctx, task.Namespace, sbx.Name); err != nil {
				return nil, err
			}
		} else if !k8serrors.IsNotFound(err) {
			return nil, fmt.Errorf("get thread sandbox %s: %w", th.WarmSandboxName, err)
		}
		_ = ws.ClearThreadWarmSandbox(ctx, th.ID)
	}

	sbxName := fmt.Sprintf("sbx-%s", cleanResourceID(th.ID))
	creationID := cleanResourceID(th.ID)
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      sbxName,
			Namespace: task.Namespace,
			Labels: map[string]string{
				labelThreadID: th.ID,
			},
			Annotations: map[string]string{
				sandboxCreationIDAnnotation: creationID,
			},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image: image,
			Args:  []string{"sleep", "infinity"},
			Network: sandboxesv1alpha1.NetworkSpec{
				AllowAPIBroker: true,
			},
		},
	}
	if wsName := strings.TrimSpace(task.WorkspaceName); wsName != "" {
		sbx.Spec.WorkspaceRef = &corev1.LocalObjectReference{Name: wsName}
	} else {
		boolFalse := false
		sbx.Spec.Workspace = sandboxesv1alpha1.WorkspaceSpec{
			Ephemeral:     &boolFalse,
			Size:          "5Gi",
			ReclaimPolicy: sandboxesv1alpha1.WorkspaceReclaimRetain,
		}
	}

	if err := d.createOrReuseThreadSandbox(ctx, task.Namespace, th.ID, image, sbx); err != nil {
		return nil, err
	}
	emitWakeStatusEvent(ctx, d.store, execID, "Starting sandbox...")
	running, err := d.waitForSandboxRunning(ctx, task.Namespace, sbxName)
	if err != nil {
		d.cleanupFailedThreadSandbox(ws, th.ID, sbx)
		return nil, err
	}
	return running, nil
}

func (d *TaskDispatcher) cleanupFailedThreadSandbox(ws warmThreadStore, threadID string, sbx *sandboxesv1alpha1.Sandbox) {
	if sbx == nil || d.client == nil {
		return
	}
	delCtx, cancel := context.WithTimeout(context.Background(), warmThreadCleanupTimeout)
	defer cancel()
	_ = d.client.Delete(delCtx, sbx)
	if ws != nil {
		_ = ws.ClearThreadWarmSandbox(delCtx, threadID)
	}
}

func revokeBrokerCapabilityDetached(ctx context.Context, caps credentials.ProviderCapabilityLifecycle, hash []byte) {
	if caps == nil || len(hash) == 0 {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), warmThreadCleanupTimeout)
	defer cancel()
	_ = caps.Revoke(cleanupCtx, hash)
}

func (d *TaskDispatcher) releasePoolLeaseDetached(ctx context.Context, lease *sandboxesv1alpha1.SandboxLease) {
	if d.client == nil || lease == nil {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), warmThreadCleanupTimeout)
	defer cancel()
	patch := client.MergeFrom(lease.DeepCopy())
	lease.Spec.Released = true
	_ = d.client.Patch(cleanupCtx, lease, patch)
}

func (d *TaskDispatcher) createOrReuseThreadSandbox(
	ctx context.Context,
	namespace string,
	threadID string,
	image string,
	sbx *sandboxesv1alpha1.Sandbox,
) error {
	err := d.client.Create(ctx, sbx)
	if err == nil {
		return nil
	}
	if !k8serrors.IsAlreadyExists(err) {
		return fmt.Errorf("create thread sandbox: %w", err)
	}

	existing := &sandboxesv1alpha1.Sandbox{}
	getErr := d.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: sbx.Name}, existing)
	if k8serrors.IsNotFound(getErr) {
		if createErr := d.client.Create(ctx, sbx); createErr != nil {
			return fmt.Errorf("create thread sandbox: %w", createErr)
		}
		return nil
	}
	if getErr != nil {
		return fmt.Errorf("get existing thread sandbox %s: %w", sbx.Name, getErr)
	}
	if existing.DeletionTimestamp != nil {
		if waitErr := d.waitForSandboxDeleted(ctx, namespace, sbx.Name); waitErr != nil {
			return waitErr
		}
		if createErr := d.client.Create(ctx, sbx); createErr != nil {
			return fmt.Errorf("create thread sandbox: %w", createErr)
		}
		return nil
	}
	if existing.Labels != nil && existing.Labels[labelThreadID] == threadID {
		if existing.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
			if delErr := d.client.Delete(ctx, existing); delErr != nil && !k8serrors.IsNotFound(delErr) {
				return fmt.Errorf("delete failed thread sandbox %s: %w", existing.Name, delErr)
			}
			if waitErr := d.waitForSandboxDeleted(ctx, namespace, sbx.Name); waitErr != nil {
				return waitErr
			}
			if createErr := d.client.Create(ctx, sbx); createErr != nil {
				return fmt.Errorf("create thread sandbox: %w", createErr)
			}
			return nil
		}
		if existing.Spec.Image == image {
			if existing.Spec.Suspend {
				patch := client.MergeFrom(existing.DeepCopy())
				existing.Spec.Suspend = false
				if patchErr := d.client.Patch(ctx, existing, patch); patchErr != nil {
					return fmt.Errorf("wake thread sandbox %s: %w", existing.Name, patchErr)
				}
			}
			return nil
		}
	}
	return fmt.Errorf("create thread sandbox %s: %w", sbx.Name, err)
}

func (d *TaskDispatcher) waitForSandboxDeleted(ctx context.Context, namespace, name string) error {
	existing := &sandboxesv1alpha1.Sandbox{}
	if err := d.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, existing); k8serrors.IsNotFound(err) {
		return nil
	}

	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("timed out waiting for sandbox %s deletion", name)
		case <-ticker.C:
			cur := &sandboxesv1alpha1.Sandbox{}
			if err := d.client.Get(waitCtx, client.ObjectKey{Namespace: namespace, Name: name}, cur); k8serrors.IsNotFound(err) {
				return nil
			}
		}
	}
}

func (d *TaskDispatcher) waitForSandboxRunning(ctx context.Context, namespace, name string) (*sandboxesv1alpha1.Sandbox, error) {
	waitCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	ticker := time.NewTicker(sandboxRunningPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("timed out waiting for sandbox %s to become ready", name)
		case <-ticker.C:
			sbx := &sandboxesv1alpha1.Sandbox{}
			if err := d.client.Get(waitCtx, client.ObjectKey{Namespace: namespace, Name: name}, sbx); err != nil {
				continue
			}
			if sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
				return nil, fmt.Errorf("sandbox %s entered Failed phase", name)
			}
			if sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseRunning && sbx.Status.PodName != "" && !sbx.Spec.Suspend {
				return sbx, nil
			}
		}
	}
}

func (d *TaskDispatcher) preemptIdleWarmWorkspace(ctx context.Context, namespace, workspaceName, excludeThreadID string) {
	ws, ok := d.store.(warmThreadStore)
	if !ok || d.client == nil {
		return
	}
	threads, err := ws.ClaimIdleWarmThreadsOnWorkspace(ctx, namespace, workspaceName, excludeThreadID)
	if err != nil {
		return
	}
	for _, th := range threads {
		d.suspendAndCompleteThread(ctx, ws, namespace, th.ID, th.WarmSandboxName)
	}
}

func (d *TaskDispatcher) suspendAndCompleteThread(ctx context.Context, ws warmThreadStore, namespace, threadID, sbxName string) {
	exists, err := d.suspendThreadSandboxAndWait(ctx, namespace, sbxName)
	if err != nil {
		slog.Warn("failed to suspend warm thread sandbox", "thread_id", threadID, "sandbox", sbxName, "error", err)
		return
	}
	_ = ws.CompleteThreadSuspend(ctx, threadID, exists)
}

func (d *TaskDispatcher) suspendThreadSandboxAndWait(ctx context.Context, namespace, sbxName string) (bool, error) {
	if sbxName == "" || d.client == nil {
		return false, nil
	}
	sbx := &sandboxesv1alpha1.Sandbox{}
	if err := d.client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: sbxName}, sbx); err != nil {
		if k8serrors.IsNotFound(err) {
			return false, nil
		}
		return true, fmt.Errorf("get thread sandbox %s for suspend: %w", sbxName, err)
	}
	if !sbx.Spec.Suspend {
		patchCtx, cancel := context.WithTimeout(ctx, warmThreadCleanupTimeout)
		patch := client.MergeFrom(sbx.DeepCopy())
		sbx.Spec.Suspend = true
		err := d.client.Patch(patchCtx, sbx, patch)
		cancel()
		if err != nil {
			return true, fmt.Errorf("patch thread sandbox %s suspend: %w", sbxName, err)
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return true, fmt.Errorf("timed out waiting for sandbox %s suspension: %w", sbxName, waitCtx.Err())
		case <-ticker.C:
			cur := &sandboxesv1alpha1.Sandbox{}
			if err := d.client.Get(waitCtx, client.ObjectKey{Namespace: namespace, Name: sbxName}, cur); err != nil {
				if k8serrors.IsNotFound(err) {
					return false, nil
				}
				return true, fmt.Errorf("poll thread sandbox %s suspension: %w", sbxName, err)
			}
			if cur.Status.SuspensionPhase == sandboxesv1alpha1.SuspensionPhaseSuspended {
				return true, nil
			}
		}
	}
}

type connectorCapabilityPruner interface {
	PruneExpiredCapabilities(ctx context.Context) (int64, error)
}

func (d *TaskDispatcher) sweepWarmThreads(ctx context.Context) {
	ws, ok := d.store.(warmThreadStore)
	if !ok || d.client == nil {
		return
	}
	var targets []store.Thread
	if expired, err := ws.ClaimExpiredWarmThreads(ctx, 20); err == nil {
		targets = append(targets, expired...)
	}
	if stuck, err := ws.RecoverStuckSuspendingThreads(ctx, 30*time.Second); err == nil {
		targets = append(targets, stuck...)
	}
	if len(targets) > 0 {
		sem := make(chan struct{}, warmThreadSweepWorkers)
		var wg sync.WaitGroup
		for _, th := range targets {
			if ctx.Err() != nil {
				break
			}
			sem <- struct{}{}
			wg.Add(1)
			go func(thread store.Thread) {
				defer func() {
					<-sem
					wg.Done()
				}()
				d.suspendAndCompleteThread(ctx, ws, thread.Namespace, thread.ID, thread.WarmSandboxName)
			}(th)
		}
		wg.Wait()
	}
	d.sweepOrphanedThreadRetainPVCs(ctx, time.Now().UTC(), defaultWarmThreadRetainPVCTTL)
	d.pruneConnectorCapabilitiesIfSupported(ctx)
}

func (d *TaskDispatcher) sweepOrphanedThreadRetainPVCs(ctx context.Context, now time.Time, retentionTTL time.Duration) {
	if d.client == nil || retentionTTL <= 0 {
		return
	}
	listCtx, cancel := context.WithTimeout(ctx, warmThreadCleanupTimeout)
	defer cancel()

	pvcs := &corev1.PersistentVolumeClaimList{}
	if err := d.client.List(listCtx, pvcs, client.MatchingLabels{
		labelManagedBy:     managedByControllerValue,
		labelReclaimPolicy: string(sandboxesv1alpha1.WorkspaceReclaimRetain),
	}); err != nil {
		slog.Warn("failed to list retain pvcs for retention cleanup", "error", err)
		return
	}

	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]
		if pvc.DeletionTimestamp != nil || pvc.Labels == nil {
			continue
		}
		if strings.TrimSpace(pvc.Labels[labelWorkspace]) != "" {
			continue
		}
		sbxName := strings.TrimSpace(pvc.Labels[labelSandbox])
		if sbxName == "" {
			continue
		}
		if pvc.CreationTimestamp.IsZero() || now.Sub(pvc.CreationTimestamp.Time) < retentionTTL {
			continue
		}

		sbx := &sandboxesv1alpha1.Sandbox{}
		getCtx, getCancel := context.WithTimeout(ctx, warmThreadCleanupTimeout)
		err := d.client.Get(getCtx, client.ObjectKey{Namespace: pvc.Namespace, Name: sbxName}, sbx)
		getCancel()
		if err != nil {
			if !k8serrors.IsNotFound(err) {
				continue
			}
			// On NotFound, only prune if the PVC itself carries the thread-id label
			// so regular non-thread Retain sandboxes are never deleted.
			if strings.TrimSpace(pvc.Labels[labelThreadID]) == "" {
				continue
			}
		} else {
			if sbx.Labels == nil || strings.TrimSpace(sbx.Labels[labelThreadID]) == "" {
				continue
			}
			if sbx.Spec.WorkspaceRef != nil && strings.TrimSpace(sbx.Spec.WorkspaceRef.Name) != "" {
				continue
			}
			if !sbx.Spec.Suspend || sbx.Status.SuspensionPhase != sandboxesv1alpha1.SuspensionPhaseSuspended {
				continue
			}
			// Prefer suspension transition time over PVC creation time when available
			// so a recently suspended long-lived thread is not pruned immediately.
			if cond := meta.FindStatusCondition(sbx.Status.Conditions, sandboxesv1alpha1.ConditionSuspensionReady); cond != nil &&
				cond.Status == metav1.ConditionTrue &&
				!cond.LastTransitionTime.IsZero() &&
				now.Sub(cond.LastTransitionTime.Time) < retentionTTL {
				continue
			}
		}

		delCtx, delCancel := context.WithTimeout(ctx, warmThreadCleanupTimeout)
		delErr := d.client.Delete(delCtx, pvc)
		delCancel()
		if delErr != nil && !k8serrors.IsNotFound(delErr) {
			slog.Warn("failed to delete expired orphaned thread retain pvc",
				"namespace", pvc.Namespace,
				"pvc", pvc.Name,
				"sandbox", sbxName,
				"error", delErr,
			)
			continue
		}
		slog.Info("deleted expired orphaned thread retain pvc",
			"namespace", pvc.Namespace,
			"pvc", pvc.Name,
			"sandbox", sbxName,
		)
	}
}

func (d *TaskDispatcher) pruneConnectorCapabilitiesIfSupported(ctx context.Context) {
	cs := d.getConnectorStore()
	if cs == nil {
		return
	}
	pruner, ok := cs.(connectorCapabilityPruner)
	if !ok {
		return
	}
	pruneCtx, cancel := context.WithTimeout(ctx, warmThreadCleanupTimeout)
	defer cancel()
	if pruned, err := pruner.PruneExpiredCapabilities(pruneCtx); err != nil {
		slog.Warn("failed to prune expired connector capabilities", "error", err)
	} else if pruned > 0 {
		slog.Info("pruned expired connector capabilities", "count", pruned)
	}
}

func (d *TaskDispatcher) acquirePoolScratchRunner(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan *agents.RunPlan,
) (RunnerInstance, bool, error) {
	if (task.ThreadID != nil && *task.ThreadID != "") ||
		strings.TrimSpace(task.WorkspaceName) != "" ||
		len(task.TestOracle) > 0 ||
		plan.IsCustomHarness {
		return nil, false, nil
	}
	pools := &sandboxesv1alpha1.SandboxPoolList{}
	if err := d.client.List(ctx, pools, client.InNamespace(task.Namespace)); err != nil {
		return nil, false, nil
	}
	var matchedPool *sandboxesv1alpha1.SandboxPool
	for i := range pools.Items {
		p := &pools.Items[i]
		if p.DeletionTimestamp == nil && p.Spec.Template.Image == plan.Image && p.Spec.Template.AllowAPIBroker {
			matchedPool = p
			break
		}
	}
	if matchedPool == nil {
		return nil, false, nil
	}

	leaseName := fmt.Sprintf("lease-%s", cleanResourceID(exec.ID))
	timeoutSec := int32(plan.TimeoutSeconds + plan.VerificationTimeoutSeconds + 300)
	lease := &sandboxesv1alpha1.SandboxLease{
		ObjectMeta: metav1.ObjectMeta{
			Name:      leaseName,
			Namespace: task.Namespace,
		},
		Spec: sandboxesv1alpha1.SandboxLeaseSpec{
			PoolRef:             corev1.LocalObjectReference{Name: matchedPool.Name},
			ExecutionId:         exec.ID,
			TimeoutSeconds:      timeoutSec,
			QueueTimeoutSeconds: 15,
		},
	}
	if err := d.client.Create(ctx, lease); err != nil {
		return nil, false, nil
	}

	boundLease, err := d.waitForBoundLease(ctx, task.Namespace, leaseName)
	if err != nil {
		d.releasePoolLeaseDetached(ctx, lease)
		return nil, false, nil
	}

	sbx := &sandboxesv1alpha1.Sandbox{}
	if err := d.client.Get(ctx, client.ObjectKey{Namespace: task.Namespace, Name: boundLease.Status.BoundSandboxRef.Name}, sbx); err != nil {
		d.releasePoolLeaseDetached(ctx, boundLease)
		return nil, false, nil
	}

	creationID := cleanResourceID(exec.ID)
	patch := client.MergeFrom(sbx.DeepCopy())
	if sbx.Annotations == nil {
		sbx.Annotations = make(map[string]string)
	}
	sbx.Annotations[sandboxCreationIDAnnotation] = creationID
	if err := d.client.Patch(ctx, sbx, patch); err != nil {
		d.releasePoolLeaseDetached(ctx, boundLease)
		return nil, true, fmt.Errorf("annotate pooled sandbox: %w", err)
	}

	capHash, err := d.bindTurnProviderEnv(ctx, task, exec, profile, plan, sbx)
	if err != nil {
		d.releasePoolLeaseDetached(ctx, boundLease)
		return nil, true, err
	}

	connectorStore, connectorCapHash, platformMCPStore, platformMCPCapHash, err := d.issueAndActivateTurnAuxCapabilities(
		ctx, task, exec, profile, plan, sbx, creationID, "pooled",
	)
	if err != nil {
		revokeBrokerCapabilityDetached(ctx, d.brokerCapabilities, capHash)
		d.releasePoolLeaseDetached(ctx, boundLease)
		return nil, true, err
	}

	if err := d.store.BindExecutionRunner(ctx, exec.ID, boundLease.Name, sbx.Name); err != nil {
		revokeBrokerCapabilityDetached(ctx, d.brokerCapabilities, capHash)
		revokeConnectorCapabilityDetached(ctx, connectorStore, connectorCapHash, sbx.Namespace, sbx.Name)
		revokePlatformMCPCapabilityDetached(ctx, platformMCPStore, platformMCPCapHash, sbx.Namespace, sbx.Name)
		d.releasePoolLeaseDetached(ctx, boundLease)
		return nil, true, fmt.Errorf("bind pooled execution runner: %w", err)
	}

	return &poolScratchRunner{
		client:                    d.client,
		namespace:                 task.Namespace,
		name:                      sbx.Name,
		leaseName:                 boundLease.Name,
		podName:                   boundLease.Status.BoundPodName,
		brokerCapabilities:        d.brokerCapabilities,
		capabilityHash:            capHash,
		connectorCapabilities:     connectorStore,
		connectorCapabilityHash:   connectorCapHash,
		platformMCPCapabilities:   platformMCPStore,
		platformMCPCapabilityHash: platformMCPCapHash,
	}, true, nil
}

func (d *TaskDispatcher) waitForBoundLease(ctx context.Context, namespace, name string) (*sandboxesv1alpha1.SandboxLease, error) {
	waitCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			return nil, fmt.Errorf("timed out waiting for lease %s", name)
		case <-ticker.C:
			lease := &sandboxesv1alpha1.SandboxLease{}
			if err := d.client.Get(waitCtx, client.ObjectKey{Namespace: namespace, Name: name}, lease); err != nil {
				continue
			}
			if lease.Status.Phase == sandboxesv1alpha1.SandboxLeasePhaseBound &&
				lease.Status.BoundSandboxRef != nil &&
				lease.Status.BoundPodName != "" {
				return lease, nil
			}
			if lease.Status.Phase == sandboxesv1alpha1.SandboxLeasePhaseFailed || lease.Status.Phase == sandboxesv1alpha1.SandboxLeasePhaseExpired {
				return nil, fmt.Errorf("lease %s entered %s", name, lease.Status.Phase)
			}
		}
	}
}
