/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/record"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/controlplane"
	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
	"github.com/hoangndst/buddy-sandboxes/internal/gitrepo"
)

const (
	labelSandboxKey                   = "sandboxes.buddy.io/sandbox"
	labelManagedByKey                 = "sandboxes.buddy.io/managed-by"
	labelGitBrokerKey                 = "sandboxes.buddy.io/git-credential-redemption"
	labelReclaimPolicyKey             = "sandboxes.buddy.io/reclaim-policy"
	gitCredentialRedemptionAnnotation = "sandboxes.buddy.io/git-credential-redemption"
	profileDomainsAnnotation          = "sandboxes.buddy.io/profile-domains"
	workspaceRetentionFinalizer       = "sandboxes.buddy.io/workspace-retention"
	labelValueTrue                    = "true"
	managedByValue                    = "buddy-sandbox-controller"
	agentContainerName                = "agent"

	defaultWorkingDir      = "/workspace"
	defaultMountPath       = "/workspace"
	defaultHomeDir         = "/home/sandbox"
	defaultGitInitImage    = "alpine/git:latest"
	minimumDeadlineRequeue = time.Second
	minimumPositiveRequeue = time.Millisecond
	reasonErrImagePull     = "ErrImagePull"
	reasonCrashLoopBackOff = "CrashLoopBackOff"

	nonRootUID = int64(1000)
)

// SandboxReconciler reconciles a Sandbox object
type SandboxReconciler struct {
	client.Client
	APIReader         client.Reader
	Scheme            *runtime.Scheme
	HMACSecret        []byte
	Recorder          record.EventRecorder
	ToolsInitImage    string
	SystemNamespace   string
	EgressGatewayAddr string
	APIInternalURL    string
}

func (r *SandboxReconciler) systemNamespace() string {
	return controlplane.ResolveSystemNamespace(r.SystemNamespace)
}

func (r *SandboxReconciler) egressGatewayAddr() string {
	if addr := strings.TrimSpace(r.EgressGatewayAddr); addr != "" {
		return addr
	}
	if addr := strings.TrimSpace(os.Getenv(controlplane.EnvEgressGatewayAddr)); addr != "" {
		return addr
	}
	return controlplane.DefaultEgressGatewayAddr(r.systemNamespace())
}

func (r *SandboxReconciler) apiInternalURL() string {
	if u := strings.TrimRight(strings.TrimSpace(r.APIInternalURL), "/"); u != "" {
		return u
	}
	if u := strings.TrimRight(strings.TrimSpace(os.Getenv(controlplane.EnvAPIInternalURL)), "/"); u != "" {
		return u
	}
	return controlplane.DefaultAPIInternalURL(r.systemNamespace())
}

func (r *SandboxReconciler) getToolsInitImage() string {
	if r.ToolsInitImage != "" {
		return r.ToolsInitImage
	}
	return os.Getenv("BUDDY_TOOLS_INIT_IMAGE")
}

func (r *SandboxReconciler) getHMACSecret() ([]byte, error) {
	if len(r.HMACSecret) > 0 {
		return r.HMACSecret, nil
	}
	if envSecret := os.Getenv("EGRESS_GATEWAY_HMAC_SECRET"); envSecret != "" && !strings.Contains(envSecret, "REPLACE_WITH_HMAC_SECRET") {
		return []byte(envSecret), nil
	}
	return nil, fmt.Errorf("EGRESS_GATEWAY_HMAC_SECRET is required and must be configured with a private signing key")
}

func (r *SandboxReconciler) proxyEnvVars(sandbox *sandboxesv1alpha1.Sandbox) []corev1.EnvVar {
	resolvedNet, err := r.resolveNetwork(context.Background(), sandbox)
	if err != nil || resolvedNet == nil || !resolvedNet.AllowInternetWeb || len(resolvedNet.AllowedDomains) == 0 {
		return nil
	}
	domains := resolvedNet.AllowedDomains

	secret, err := r.getHMACSecret()
	if err != nil {
		return nil
	}

	const maxProxyTokenTTL = 7 * 24 * time.Hour
	ttl := maxProxyTokenTTL
	if sandbox.Spec.MaxDurationSeconds != nil && *sandbox.Spec.MaxDurationSeconds > 0 {
		candidate := time.Duration(*sandbox.Spec.MaxDurationSeconds)*time.Second + time.Hour
		if candidate < ttl {
			ttl = candidate
		}
	}
	exp := time.Now().Add(ttl).Unix()

	claims := egressgateway.Claims{
		Sub:     sandbox.Name,
		Ns:      sandbox.Namespace,
		Domains: domains,
		Exp:     exp,
	}

	token, err := egressgateway.GenerateToken(claims, secret)
	if err != nil {
		return nil
	}

	proxyURL := fmt.Sprintf("http://%s:%s@%s", sandbox.Name, token, r.egressGatewayAddr())
	noProxy := "localhost,127.0.0.1,::1,.cluster.local,.svc"

	return []corev1.EnvVar{
		{Name: "HTTP_PROXY", Value: proxyURL},
		{Name: "HTTPS_PROXY", Value: proxyURL},
		{Name: "http_proxy", Value: proxyURL},
		{Name: "https_proxy", Value: proxyURL},
		{Name: "NO_PROXY", Value: noProxy},
		{Name: "no_proxy", Value: noProxy},
	}
}

// +kubebuilder:rbac:groups=sandboxes.buddy.io,resources=sandboxes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=sandboxes.buddy.io,resources=sandboxes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=sandboxes.buddy.io,resources=sandboxes/finalizers,verbs=update
// +kubebuilder:rbac:groups=sandboxes.buddy.io,resources=workspaces,verbs=get;list;watch;update;patch
// +kubebuilder:rbac:groups=sandboxes.buddy.io,resources=workspaces/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=sandboxes.buddy.io,resources=networkprofiles,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=pods/status,verbs=get
// +kubebuilder:rbac:groups="",resources=serviceaccounts,verbs=get;create
// +kubebuilder:rbac:groups="",resources=persistentvolumeclaims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=networking.k8s.io,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=node.k8s.io,resources=runtimeclasses,verbs=get;list;watch

// Reconcile handles the state transitions for a Sandbox resource.
func (r *SandboxReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	var sandbox sandboxesv1alpha1.Sandbox
	if err := r.Get(ctx, req.NamespacedName, &sandbox); err != nil {
		if errors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		logger.Error(err, "unable to fetch Sandbox")
		return ctrl.Result{}, err
	}
	if !sandbox.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, &sandbox)
	}

	// Ensure workspace retention finalizer is present for retained PVC storage.
	if err := r.ensureWorkspaceRetentionFinalizer(ctx, &sandbox); err != nil {
		return ctrl.Result{}, err
	}

	// If already in terminal phase, no further reconciliation is required.
	if sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseSucceeded ||
		sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
		return r.reconcileTerminal(ctx, &sandbox)
	}

	originalStatus := sandbox.Status.DeepCopy()
	if deadline, ok := absoluteSandboxDeadline(&sandbox); ok && !time.Now().Before(deadline) {
		return r.reconcileExpiredSandbox(ctx, &sandbox, originalStatus, deadline)
	}

	if terminated, err := r.validateAndInitSandbox(ctx, &sandbox); terminated || err != nil {
		return ctrl.Result{}, err
	}

	// 1. Reconcile NetworkPolicy
	if err := r.ensureNetworkPolicy(ctx, &sandbox); err != nil {
		logger.Error(err, "failed to reconcile NetworkPolicy")
		if !statusEqual(originalStatus, &sandbox.Status) {
			if statusErr := r.updateSandboxStatus(ctx, &sandbox); statusErr != nil {
				return ctrl.Result{}, fmt.Errorf("%w; additionally failed to persist Sandbox status: %v", err, statusErr)
			}
		}
		return ctrl.Result{}, err
	}

	// 2. Reconcile Workspace Storage (PVC if persistent, else emptyDir)
	if err := r.reconcileStorage(ctx, &sandbox); err != nil {
		logger.Error(err, "failed to reconcile storage")
		if !statusEqual(originalStatus, &sandbox.Status) {
			if statusErr := r.updateSandboxStatus(ctx, &sandbox); statusErr != nil {
				return ctrl.Result{}, fmt.Errorf("%w; additionally failed to persist Sandbox status: %v", err, statusErr)
			}
		}
		return ctrl.Result{}, err
	}

	// 3. Apply suspension intent before normal Pod creation.
	podName := fmt.Sprintf("%s-sandbox", sandbox.Name)
	deferToReconcilePod, suspensionRequeue, err := r.reconcileSuspension(ctx, &sandbox, podName)
	if err != nil {
		return ctrl.Result{}, err
	}
	if deferToReconcilePod {
		if !statusEqual(originalStatus, &sandbox.Status) {
			if err := r.updateSandboxStatus(ctx, &sandbox); err != nil {
				return ctrl.Result{}, err
			}
		}
		if suspensionRequeue > 0 {
			return ctrl.Result{RequeueAfter: suspensionRequeue}, nil
		}
		return ctrl.Result{}, nil
	}

	// 4. Reconcile Sandbox Pod
	requeueDuration, err := r.reconcilePod(ctx, &sandbox, podName)
	if err != nil {
		logger.Error(err, "failed to reconcile Pod")
		return ctrl.Result{}, err
	}
	sandbox.Status.PodName = podName
	if suspensionRequeue > 0 && (requeueDuration == 0 || suspensionRequeue < requeueDuration) {
		requeueDuration = suspensionRequeue
	}

	// 4. Update status if changes occurred
	if !statusEqual(originalStatus, &sandbox.Status) {
		if err := r.updateSandboxStatus(ctx, &sandbox); err != nil {
			logger.Error(err, "failed to update Sandbox status")
			return ctrl.Result{}, err
		}
		r.cleanupFailedInitPod(ctx, &sandbox, podName)
	}

	if requeueDuration > 0 {
		return ctrl.Result{RequeueAfter: requeueDuration}, nil
	}

	return ctrl.Result{}, nil
}

const (
	workspaceBindingFinalizer = "sandboxes.buddy.io/workspace-binding"
)

func (r *SandboxReconciler) ensureWorkspaceRetentionFinalizer(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) error {
	if sandbox.Spec.WorkspaceRef != nil && sandbox.Spec.WorkspaceRef.Name != "" {
		if !controllerutil.ContainsFinalizer(sandbox, workspaceBindingFinalizer) {
			controllerutil.AddFinalizer(sandbox, workspaceBindingFinalizer)
			return r.Update(ctx, sandbox)
		}
		return nil
	}
	if !workspaceIsEphemeral(sandbox.Spec.Workspace) && sandbox.Spec.Workspace.Size != "" && sandbox.Spec.Workspace.ReclaimPolicy != sandboxesv1alpha1.WorkspaceReclaimDelete {
		if !controllerutil.ContainsFinalizer(sandbox, workspaceRetentionFinalizer) {
			controllerutil.AddFinalizer(sandbox, workspaceRetentionFinalizer)
			return r.Update(ctx, sandbox)
		}
	}
	return nil
}

func (r *SandboxReconciler) ensureNetworkPolicy(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) error {
	gitBrokerNetpolName := fmt.Sprintf("%s-git-broker-netpol", sandbox.Name)
	if sandbox.Spec.NetworkProfileRef != nil && sandbox.Spec.NetworkProfileRef.Name != "" {
		resolved, err := r.resolveNetwork(ctx, sandbox)
		if err != nil {
			meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
				Type:               sandboxesv1alpha1.ConditionNetworkConfigured,
				Status:             metav1.ConditionFalse,
				Reason:             sandboxesv1alpha1.ReasonNetworkProfileNotReady,
				Message:            err.Error(),
				LastTransitionTime: metav1.Now(),
			})
			return err
		}

		sandbox.Status.NetworkPolicyName = resolved.PolicyName
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               sandboxesv1alpha1.ConditionNetworkConfigured,
			Status:             metav1.ConditionTrue,
			Reason:             sandboxesv1alpha1.ReasonNetworkProfileReferenced,
			Message:            fmt.Sprintf("Using shared NetworkProfile %s (policy: %s)", sandbox.Spec.NetworkProfileRef.Name, resolved.PolicyName),
			LastTransitionTime: metav1.Now(),
		})

		if usesGitCredentialBroker(sandbox) && !resolved.AllowAPIBroker {
			if err := r.reconcileGitBrokerNetworkPolicy(ctx, sandbox, gitBrokerNetpolName); err != nil {
				return err
			}
		} else {
			if err := r.deleteNetworkPolicyIfExists(ctx, sandbox.Namespace, gitBrokerNetpolName); err != nil {
				return err
			}
		}

		return nil
	}

	if err := r.deleteNetworkPolicyIfExists(ctx, sandbox.Namespace, gitBrokerNetpolName); err != nil {
		return err
	}

	netpolName := fmt.Sprintf("%s-netpol", sandbox.Name)
	if err := r.reconcileNetworkPolicy(ctx, sandbox, netpolName); err != nil {
		return err
	}
	sandbox.Status.NetworkPolicyName = netpolName
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionNetworkConfigured,
		Status:             metav1.ConditionTrue,
		Reason:             sandboxesv1alpha1.ReasonNetworkPolicyCreated,
		Message:            "Egress filtering network policy is active",
		LastTransitionTime: metav1.Now(),
	})
	return nil
}

func (r *SandboxReconciler) validateAndInitSandbox(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) (bool, error) {
	if sandbox.Status.StartTime == nil {
		now := metav1.Now()
		sandbox.Status.StartTime = &now
		sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhasePending
	}
	if len(sandbox.Spec.Command) > 0 && strings.HasPrefix(sandbox.Spec.Command[0], "/opt/buddy/bin/") && r.getToolsInitImage() == "" {
		now := metav1.Now()
		sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhaseFailed
		sandbox.Status.CompletionTime = &now
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               sandboxesv1alpha1.ConditionReady,
			Status:             metav1.ConditionFalse,
			Reason:             "InvalidToolsConfiguration",
			Message:            "sandbox requires /opt/buddy/bin tools volume but BUDDY_TOOLS_INIT_IMAGE is not configured",
			LastTransitionTime: now,
		})
		if statusErr := r.updateSandboxStatus(ctx, sandbox); statusErr != nil {
			return true, statusErr
		}
		return true, nil
	}
	_, gitSpec, _ := r.resolveWorkspaceDetails(sandbox)
	if err := validateGitWorkspace(gitSpec); err != nil {
		now := metav1.Now()
		sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhaseFailed
		sandbox.Status.CompletionTime = &now
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               sandboxesv1alpha1.ConditionReady,
			Status:             metav1.ConditionFalse,
			Reason:             "InvalidGitConfiguration",
			Message:            err.Error(),
			LastTransitionTime: now,
		})
		if statusErr := r.updateSandboxStatus(ctx, sandbox); statusErr != nil {
			return true, statusErr
		}
		return true, nil
	}
	return false, nil
}

func validateGitWorkspace(gitSpec *sandboxesv1alpha1.GitRepositorySpec) error {
	if gitSpec == nil {
		return nil
	}
	if err := gitrepo.ValidateSubpath(gitSpec.Subpath); err != nil {
		return err
	}
	u, err := url.Parse(gitSpec.URL)
	if (err != nil && strings.Contains(gitSpec.URL, "://")) ||
		(err == nil && u.User != nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https") || hasURLPassword(u))) {
		return fmt.Errorf("Git repository URLs must not contain userinfo")
	}
	if gitSpec.SecretRef != nil && gitSpec.SecretRef.Name != "" {
		if err := gitrepo.ValidateCredentialURL(gitSpec.URL); err != nil {
			return err
		}
	}
	return nil
}

func hasURLPassword(u *url.URL) bool {
	if u == nil || u.User == nil {
		return false
	}
	_, hasPassword := u.User.Password()
	return hasPassword
}

func (r *SandboxReconciler) reconcileExpiredSandbox(
	ctx context.Context,
	sandbox *sandboxesv1alpha1.Sandbox,
	originalStatus *sandboxesv1alpha1.SandboxStatus,
	deadline time.Time,
) (ctrl.Result, error) {
	observed, err := r.observeCompletedPodBeforeDeadline(ctx, sandbox, deadline)
	if err != nil {
		return ctrl.Result{}, err
	}
	if observed {
		if err := r.updateSandboxStatus(ctx, sandbox); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, nil
	}
	if err := r.failSandboxDeadline(ctx, sandbox); err != nil {
		return ctrl.Result{}, err
	}
	if !statusEqual(originalStatus, &sandbox.Status) {
		if err := r.updateSandboxStatus(ctx, sandbox); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}

func (r *SandboxReconciler) observeCompletedPodBeforeDeadline(
	ctx context.Context,
	sandbox *sandboxesv1alpha1.Sandbox,
	deadline time.Time,
) (bool, error) {
	name := sandbox.Status.PodName
	if name == "" {
		name = sandbox.Name + "-sandbox"
	}
	var pod corev1.Pod
	if err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: name}, &pod); err != nil {
		if errors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	if !isTerminalPod(&pod) {
		return false, nil
	}
	finishedAt, ok := agentFinishedAt(&pod)
	if !ok || finishedAt.After(deadline) {
		return false, nil
	}
	r.observePodStatus(sandbox, &pod)
	finished := metav1.NewTime(finishedAt)
	sandbox.Status.CompletionTime = &finished
	return sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseSucceeded ||
		sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed, nil
}

func agentFinishedAt(pod *corev1.Pod) (time.Time, bool) {
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == agentContainerName && status.State.Terminated != nil {
			return status.State.Terminated.FinishedAt.Time, !status.State.Terminated.FinishedAt.IsZero()
		}
	}
	return time.Time{}, false
}

func workspaceSupportsSuspension(sandbox *sandboxesv1alpha1.Sandbox) bool {
	if sandbox.Spec.WorkspaceRef != nil && sandbox.Spec.WorkspaceRef.Name != "" {
		return true
	}
	workspace := sandbox.Spec.Workspace
	if pvc := workspace.PersistentVolumeClaim; pvc != nil && pvc.ClaimName != "" {
		return !pvc.ReadOnly
	}
	return !workspaceIsEphemeral(workspace) && workspace.Size != ""
}

func workspaceIsEphemeral(workspace sandboxesv1alpha1.WorkspaceSpec) bool {
	return workspace.Ephemeral == nil || *workspace.Ephemeral
}

func setSuspensionCondition(sandbox *sandboxesv1alpha1.Sandbox, ready bool, reason, message string) {
	conditionStatus := metav1.ConditionFalse
	if ready {
		conditionStatus = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionSuspensionReady,
		Status:             conditionStatus,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	})
}

// reconcileSuspension returns handled=true when normal Pod reconciliation must not run.
func (r *SandboxReconciler) reconcileSuspension(
	ctx context.Context,
	sandbox *sandboxesv1alpha1.Sandbox,
	podName string,
) (handled bool, requeueAfter time.Duration, err error) {
	var pod corev1.Pod
	getErr := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: podName}, &pod)
	if getErr != nil && !errors.IsNotFound(getErr) {
		return false, 0, getErr
	}
	podExists := getErr == nil
	if podExists && pod.DeletionTimestamp == nil && (isTerminalPod(&pod) || hasTerminatedAgent(&pod)) {
		// Let normal Pod observation preserve the execution result before suspension or resume.
		return false, 0, nil
	}

	if sandbox.Spec.Suspend {
		return r.reconcileSuspendIntent(ctx, sandbox, &pod, podExists)
	}
	return r.reconcileResumeIntent(ctx, sandbox, &pod, podExists)
}

func (r *SandboxReconciler) reconcileSuspendIntent(
	ctx context.Context,
	sandbox *sandboxesv1alpha1.Sandbox,
	pod *corev1.Pod,
	podExists bool,
) (bool, time.Duration, error) {
	if !workspaceSupportsSuspension(sandbox) {
		setSuspensionCondition(sandbox, false, "WorkspaceNotPersistent", "Suspension requires a writable PVC-backed workspace")
		return false, 0, nil
	}

	phase := sandbox.Status.SuspensionPhase
	if phase != sandboxesv1alpha1.SuspensionPhaseSuspending && phase != sandboxesv1alpha1.SuspensionPhaseSuspended {
		sandbox.Status.SuspensionPhase = sandboxesv1alpha1.SuspensionPhaseSuspending
		setSuspensionCondition(sandbox, false, "Suspending", "Waiting for the execution Pod to stop")
	}
	if podExists && sandbox.Status.FirstPodStartTime == nil && pod.Status.StartTime != nil {
		firstStart := metav1.NewTime(pod.Status.StartTime.Time)
		sandbox.Status.FirstPodStartTime = &firstStart
		return true, suspensionTransitionRequeueAfter(sandbox, time.Now()), nil
	}
	if phase != sandboxesv1alpha1.SuspensionPhaseSuspending && phase != sandboxesv1alpha1.SuspensionPhaseSuspended {
		// Persist the transition before deleting the Pod; a concurrent resume may conflict here.
		return true, suspensionTransitionRequeueAfter(sandbox, time.Now()), nil
	}
	if !podExists {
		sandbox.Status.PodName = ""
		sandbox.Status.PodUID = ""
		if sandbox.Status.SuspensionPhase != sandboxesv1alpha1.SuspensionPhaseSuspended && r.Recorder != nil {
			r.Recorder.Event(sandbox, corev1.EventTypeNormal, "Suspended", "Sandbox compute suspended")
		}
		sandbox.Status.SuspensionPhase = sandboxesv1alpha1.SuspensionPhaseSuspended
		setSuspensionCondition(sandbox, true, "Suspended", "The execution Pod has stopped and the PVC workspace is retained")
		if sandbox.Spec.WorkspaceRef != nil && sandbox.Spec.WorkspaceRef.Name != "" {
			_ = r.releaseWorkspaceClaim(ctx, sandbox)
		}
		return true, suspendedDeadlineRequeueAfter(sandbox, time.Now()), nil
	}
	if pod.DeletionTimestamp == nil {
		gracePeriod := int64(10)
		if err := r.Delete(ctx, pod, &client.DeleteOptions{GracePeriodSeconds: &gracePeriod}); err != nil && !errors.IsNotFound(err) {
			return false, 0, err
		}
	}
	return true, suspensionTransitionRequeueAfter(sandbox, time.Now()), nil
}

func (r *SandboxReconciler) reconcileResumeIntent(
	ctx context.Context,
	sandbox *sandboxesv1alpha1.Sandbox,
	pod *corev1.Pod,
	podExists bool,
) (bool, time.Duration, error) {
	phase := sandbox.Status.SuspensionPhase
	if phase == sandboxesv1alpha1.SuspensionPhaseSuspending || phase == sandboxesv1alpha1.SuspensionPhaseSuspended || phase == sandboxesv1alpha1.SuspensionPhaseResuming {
		sandbox.Status.SuspensionPhase = sandboxesv1alpha1.SuspensionPhaseResuming
		setSuspensionCondition(sandbox, false, "Resuming", "Waiting for a replacement execution Pod")
		if phase == sandboxesv1alpha1.SuspensionPhaseSuspending && podExists {
			if pod.DeletionTimestamp == nil {
				gracePeriod := int64(10)
				if err := r.Delete(ctx, pod, &client.DeleteOptions{GracePeriodSeconds: &gracePeriod}); err != nil && !errors.IsNotFound(err) {
					return false, 0, err
				}
			}
			return true, suspensionTransitionRequeueAfter(sandbox, time.Now()), nil
		}
		if podExists && pod.DeletionTimestamp != nil {
			return true, suspensionTransitionRequeueAfter(sandbox, time.Now()), nil
		}
		if !podExists {
			sandbox.Status.PodName = ""
			sandbox.Status.PodUID = ""
		}
	}

	if sandbox.Status.SuspensionPhase == "" {
		sandbox.Status.SuspensionPhase = sandboxesv1alpha1.SuspensionPhaseNone
	}
	if sandbox.Status.SuspensionPhase == sandboxesv1alpha1.SuspensionPhaseNone {
		setSuspensionCondition(sandbox, true, "Active", "Sandbox is active")
	}
	return false, 0, nil
}

func suspensionTransitionRequeueAfter(sandbox *sandboxesv1alpha1.Sandbox, now time.Time) time.Duration {
	remaining := suspendedDeadlineRequeueAfter(sandbox, now)
	if remaining <= 0 || remaining > time.Second {
		return time.Second
	}
	return remaining
}

func absoluteSandboxDeadline(sandbox *sandboxesv1alpha1.Sandbox) (time.Time, bool) {
	if sandbox.Spec.MaxDurationSeconds == nil || *sandbox.Spec.MaxDurationSeconds <= 0 || sandbox.Status.FirstPodStartTime == nil {
		return time.Time{}, false
	}
	return sandbox.Status.FirstPodStartTime.Time.Add(time.Duration(*sandbox.Spec.MaxDurationSeconds) * time.Second), true
}

func suspendedDeadlineRequeueAfter(sandbox *sandboxesv1alpha1.Sandbox, now time.Time) time.Duration {
	deadline, ok := absoluteSandboxDeadline(sandbox)
	if !ok {
		return 0
	}
	remaining := deadline.Sub(now)
	if remaining <= 0 {
		return 0
	}
	if remaining < minimumPositiveRequeue {
		return minimumPositiveRequeue
	}
	return remaining
}

func (r *SandboxReconciler) failSandboxDeadline(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) error {
	now := metav1.Now()
	r.markSandboxFailed(sandbox, now, nil, "DeadlineExceeded", "Sandbox execution deadline exceeded")
	name := sandbox.Status.PodName
	if name == "" {
		name = sandbox.Name + "-sandbox"
	}
	var pod corev1.Pod
	if err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: name}, &pod); err != nil {
		if errors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if !isTerminalPod(&pod) && pod.DeletionTimestamp == nil {
		gracePeriod := int64(10)
		if err := r.Delete(ctx, &pod, &client.DeleteOptions{GracePeriodSeconds: &gracePeriod}); err != nil && !errors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

func removeSandboxOwnerReference(obj metav1.Object, sandbox *sandboxesv1alpha1.Sandbox) bool {
	existingRefs := obj.GetOwnerReferences()
	if len(existingRefs) == 0 {
		return false
	}
	newRefs := make([]metav1.OwnerReference, 0, len(existingRefs))
	removed := false
	for _, ref := range existingRefs {
		if (ref.UID != "" && ref.UID == sandbox.UID) || (ref.Kind == "Sandbox" && ref.Name == sandbox.Name) {
			removed = true
			continue
		}
		newRefs = append(newRefs, ref)
	}
	if removed {
		obj.SetOwnerReferences(newRefs)
	}
	return removed
}

func (r *SandboxReconciler) releaseWorkspaceClaim(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) error {
	if sandbox.Spec.WorkspaceRef == nil || sandbox.Spec.WorkspaceRef.Name == "" {
		return nil
	}
	var ws sandboxesv1alpha1.Workspace
	if err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: sandbox.Spec.WorkspaceRef.Name}, &ws); err != nil {
		if errors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if ws.Status.BoundSandboxRef != nil && ws.Status.BoundSandboxRef.Name == sandbox.Name {
		ws.Status.BoundSandboxRef = nil
		if ws.Status.Phase == sandboxesv1alpha1.WorkspacePhaseBound {
			ws.Status.Phase = sandboxesv1alpha1.WorkspacePhaseReady
		}
		return r.Status().Update(ctx, &ws)
	}
	return nil
}

func (r *SandboxReconciler) reconcileDelete(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) (ctrl.Result, error) {
	podName := sandbox.Status.PodName
	if podName == "" {
		podName = fmt.Sprintf("%s-sandbox", sandbox.Name)
	}
	var pod corev1.Pod
	err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: podName}, &pod)
	if err == nil {
		if pod.DeletionTimestamp == nil {
			if deleteErr := r.Delete(ctx, &pod); deleteErr != nil && !errors.IsNotFound(deleteErr) {
				return ctrl.Result{}, deleteErr
			}
		}
		return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
	} else if !errors.IsNotFound(err) {
		return ctrl.Result{}, err
	}

	if err := r.releaseWorkspaceClaim(ctx, sandbox); err != nil {
		return ctrl.Result{}, err
	}
	if controllerutil.ContainsFinalizer(sandbox, workspaceBindingFinalizer) {
		controllerutil.RemoveFinalizer(sandbox, workspaceBindingFinalizer)
		if err := r.Update(ctx, sandbox); err != nil {
			return ctrl.Result{}, err
		}
	}
	if controllerutil.ContainsFinalizer(sandbox, workspaceRetentionFinalizer) {
		pvcName := sandbox.Status.PVCName
		if pvcName == "" && !workspaceIsEphemeral(sandbox.Spec.Workspace) {
			pvcName = fmt.Sprintf("%s-workspace", sandbox.Name)
		}
		if pvcName != "" {
			var pvc corev1.PersistentVolumeClaim
			if err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: pvcName}, &pvc); err == nil {
				if removeSandboxOwnerReference(&pvc, sandbox) {
					if err := r.Update(ctx, &pvc); err != nil && !errors.IsNotFound(err) {
						return ctrl.Result{}, err
					}
				}
			} else if !errors.IsNotFound(err) {
				return ctrl.Result{}, err
			}
			if r.Recorder != nil {
				r.Recorder.Eventf(sandbox, corev1.EventTypeNormal, "StorageRetained", "PersistentVolumeClaim %q preserved under reclaimPolicy Retain", pvcName)
			}
		}
		controllerutil.RemoveFinalizer(sandbox, workspaceRetentionFinalizer)
		if err := r.Update(ctx, sandbox); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}

func (r *SandboxReconciler) reconcileTerminal(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) (ctrl.Result, error) {
	originalStatus := sandbox.Status.DeepCopy()
	r.clearTerminalSuspensionState(sandbox)
	podName := sandbox.Status.PodName
	if podName == "" {
		podName = fmt.Sprintf("%s-sandbox", sandbox.Name)
	}
	var pod corev1.Pod
	podExists := false
	if err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: podName}, &pod); err != nil {
		if !errors.IsNotFound(err) {
			return ctrl.Result{}, err
		}
	} else {
		podExists = true
		if sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed && sandbox.Status.ExitCode == nil &&
			!shouldRetainFailurePod(sandbox) && !isTerminalPod(&pod) && pod.DeletionTimestamp == nil {
			if err := r.Delete(ctx, &pod); err != nil && !errors.IsNotFound(err) {
				return ctrl.Result{}, err
			}
		}
		if deadlinePoliciesMatch(sandbox, &pod) {
			setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyMatched, true)
		} else {
			setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyMismatch, false)
		}
	}

	if sandbox.Spec.WorkspaceRef != nil && sandbox.Spec.WorkspaceRef.Name != "" {
		if podExists && (!isTerminalPod(&pod) || pod.DeletionTimestamp != nil) {
			return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
		}
		if err := r.releaseWorkspaceClaim(ctx, sandbox); err != nil {
			return ctrl.Result{}, err
		}
	}

	if !statusEqual(originalStatus, &sandbox.Status) {
		if err := r.updateSandboxStatus(ctx, sandbox); err != nil {
			return ctrl.Result{}, err
		}
	}
	return ctrl.Result{}, nil
}

func (r *SandboxReconciler) updateSandboxStatus(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) error {
	desired := *sandbox.Status.DeepCopy()
	key := types.NamespacedName{Name: sandbox.Name, Namespace: sandbox.Namespace}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := r.Status().Update(ctx, sandbox); err != nil {
			if errors.IsConflict(err) {
				if getErr := r.Get(ctx, key, sandbox); getErr != nil {
					return getErr
				}
				sandbox.Status = *desired.DeepCopy()
			}
			return err
		}
		return nil
	})
}

func (r *SandboxReconciler) cleanupFailedInitPod(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, podName string) {
	if sandbox.Status.Phase != sandboxesv1alpha1.SandboxPhaseFailed || sandbox.Status.ExitCode != nil {
		return
	}
	if shouldRetainFailurePod(sandbox) {
		return
	}
	var pod corev1.Pod
	if err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: podName}, &pod); err == nil {
		if !isTerminalPod(&pod) && pod.DeletionTimestamp == nil {
			_ = r.Delete(ctx, &pod)
		}
	}
}

func shouldRetainFailurePod(sandbox *sandboxesv1alpha1.Sandbox) bool {
	ready := meta.FindStatusCondition(sandbox.Status.Conditions, sandboxesv1alpha1.ConditionReady)
	return ready != nil && (ready.Reason == "InitContainerFailed" || ready.Reason == "InvalidGitConfiguration")
}

func runnerControlIngressRules(systemNS string) []networkingv1.NetworkPolicyIngressRule {
	controlPort := intstr.FromInt32(9095)
	controlTCP := corev1.ProtocolTCP
	return []networkingv1.NetworkPolicyIngressRule{
		{
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &controlTCP, Port: &controlPort},
			},
			From: []networkingv1.NetworkPolicyPeer{
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"kubernetes.io/metadata.name": systemNS,
						},
					},
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/name": "buddy-api",
						},
					},
				},
			},
		},
	}
}

func (r *SandboxReconciler) reconcileNetworkPolicy(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, name string) error {
	var netpol networkingv1.NetworkPolicy
	err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: name}, &netpol)
	exists := err == nil
	if err != nil && !errors.IsNotFound(err) {
		return err
	}

	netSpec, err := r.resolveNetwork(ctx, sandbox)
	if err != nil {
		return err
	}

	systemNS := r.systemNamespace()
	egressRules := []networkingv1.NetworkPolicyEgressRule{}

	// DNS rule: allow port 53 (UDP and TCP)
	if netSpec.AllowDNS {
		dnsPortUDP := intstr.FromInt32(53)
		udpProto := corev1.ProtocolUDP
		tcpProto := corev1.ProtocolTCP

		egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &udpProto, Port: &dnsPortUDP},
				{Protocol: &tcpProto, Port: &dnsPortUDP},
			},
			To: []networkingv1.NetworkPolicyPeer{{
				NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
					"kubernetes.io/metadata.name": "kube-system",
				}},
				PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
					"k8s-app": "kube-dns",
				}},
			}},
		})
	}

	// Web egress rule:
	// If AllowedDomains is configured, egress is routed through buddy-egress-gateway (port 8080)
	// and direct internet egress (0.0.0.0/0) is suppressed.
	// Otherwise, if AllowInternetWeb is true, direct internet egress is permitted.
	if len(netSpec.AllowedDomains) > 0 {
		gwPort := intstr.FromInt32(8080)
		tcpProto := corev1.ProtocolTCP
		egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &tcpProto, Port: &gwPort},
			},
			To: []networkingv1.NetworkPolicyPeer{
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"kubernetes.io/metadata.name": systemNS,
						},
					},
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/name": "buddy-egress-gateway",
						},
					},
				},
				{
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"app.kubernetes.io/name": "buddy-egress-gateway",
						},
					},
				},
			},
		})
	} else if netSpec.AllowInternetWeb {
		port80 := intstr.FromInt32(80)
		port443 := intstr.FromInt32(443)
		tcpProto := corev1.ProtocolTCP

		exceptCIDRs := []string{}
		if netSpec.BlockMetadataService {
			exceptCIDRs = append(exceptCIDRs, "169.254.169.254/32")
		}
		if netSpec.BlockClusterInternal {
			exceptCIDRs = append(exceptCIDRs,
				"10.0.0.0/8",
				"172.16.0.0/12",
				"192.168.0.0/16",
				"100.64.0.0/10",
			)
		}

		egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &tcpProto, Port: &port80},
				{Protocol: &tcpProto, Port: &port443},
			},
			To: []networkingv1.NetworkPolicyPeer{
				{
					IPBlock: &networkingv1.IPBlock{
						CIDR:   "0.0.0.0/0",
						Except: exceptCIDRs,
					},
				},
			},
		})
	}
	if netSpec.AllowAPIBroker {
		brokerPort := intstr.FromInt32(8080)
		platformMCPPort := intstr.FromInt32(8082)
		tcpProto := corev1.ProtocolTCP
		egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &tcpProto, Port: &brokerPort},
				{Protocol: &tcpProto, Port: &platformMCPPort},
			},
			To: []networkingv1.NetworkPolicyPeer{
				{
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						"kubernetes.io/metadata.name": systemNS,
					}},
					PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						"app.kubernetes.io/name": "buddy-api",
					}},
				},
			},
		})
		egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{
			Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcpProto, Port: &brokerPort}},
			To: []networkingv1.NetworkPolicyPeer{
				{
					NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						"kubernetes.io/metadata.name": systemNS,
					}},
					PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
						"app.kubernetes.io/name": "buddy-connector-gateway",
					}},
				},
			},
		})
	}
	if usesGitCredentialBroker(sandbox) {
		brokerPort := intstr.FromInt32(8080)
		tcpProto := corev1.ProtocolTCP
		egressRules = append(egressRules, networkingv1.NetworkPolicyEgressRule{
			Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcpProto, Port: &brokerPort}},
			To: []networkingv1.NetworkPolicyPeer{{
				NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": systemNS}},
				PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "buddy-api"}},
			}},
		})
	}

	desiredNetPol := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: sandbox.Namespace,
			Labels: map[string]string{
				labelSandboxKey:   sandbox.Name,
				labelManagedByKey: managedByValue,
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{
				MatchLabels: map[string]string{
					labelSandboxKey: sandbox.Name,
				},
			},
			PolicyTypes: []networkingv1.PolicyType{
				networkingv1.PolicyTypeIngress,
				networkingv1.PolicyTypeEgress,
			},
			Ingress: runnerControlIngressRules(systemNS),
			Egress:  egressRules,
		},
	}

	if err := controllerutil.SetControllerReference(sandbox, desiredNetPol, r.Scheme); err != nil {
		return err
	}
	if !exists {
		return r.Create(ctx, desiredNetPol)
	}
	if apiequality.Semantic.DeepEqual(netpol.Spec, desiredNetPol.Spec) && apiequality.Semantic.DeepEqual(netpol.OwnerReferences, desiredNetPol.OwnerReferences) {
		return nil
	}
	netpol.Spec = desiredNetPol.Spec
	netpol.OwnerReferences = desiredNetPol.OwnerReferences
	return r.Update(ctx, &netpol)
}

func (r *SandboxReconciler) reconcileGitBrokerNetworkPolicy(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, name string) error {
	var netpol networkingv1.NetworkPolicy
	err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: name}, &netpol)
	exists := err == nil
	if err != nil && !errors.IsNotFound(err) {
		return err
	}

	brokerPort := intstr.FromInt32(8080)
	tcpProto := corev1.ProtocolTCP
	systemNS := r.systemNamespace()
	desiredNetPol := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: sandbox.Namespace,
			Labels: map[string]string{
				labelSandboxKey:   sandbox.Name,
				labelManagedByKey: managedByValue,
			},
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{
				MatchLabels: map[string]string{
					labelSandboxKey: sandbox.Name,
				},
			},
			PolicyTypes: []networkingv1.PolicyType{
				networkingv1.PolicyTypeEgress,
			},
			Egress: []networkingv1.NetworkPolicyEgressRule{
				{
					Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcpProto, Port: &brokerPort}},
					To: []networkingv1.NetworkPolicyPeer{{
						NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"kubernetes.io/metadata.name": systemNS}},
						PodSelector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": "buddy-api"}},
					}},
				},
			},
		},
	}

	if err := controllerutil.SetControllerReference(sandbox, desiredNetPol, r.Scheme); err != nil {
		return err
	}
	if !exists {
		return r.Create(ctx, desiredNetPol)
	}
	if apiequality.Semantic.DeepEqual(netpol.Spec, desiredNetPol.Spec) && apiequality.Semantic.DeepEqual(netpol.OwnerReferences, desiredNetPol.OwnerReferences) {
		return nil
	}
	netpol.Spec = desiredNetPol.Spec
	netpol.OwnerReferences = desiredNetPol.OwnerReferences
	return r.Update(ctx, &netpol)
}

func (r *SandboxReconciler) deleteNetworkPolicyIfExists(ctx context.Context, namespace, name string) error {
	var netpol networkingv1.NetworkPolicy
	err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &netpol)
	if err != nil {
		if errors.IsNotFound(err) {
			return nil
		}
		return err
	}
	if err := r.Delete(ctx, &netpol); err != nil && !errors.IsNotFound(err) {
		return err
	}
	return nil
}

func (r *SandboxReconciler) isWorkspaceOccupied(ctx context.Context, namespace, boundSandboxName string) (bool, error) {
	var otherSbx sandboxesv1alpha1.Sandbox
	otherErr := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: boundSandboxName}, &otherSbx)
	if otherErr != nil && !errors.IsNotFound(otherErr) {
		return false, fmt.Errorf("failed to get existing owner sandbox %s: %w", boundSandboxName, otherErr)
	}

	podName := fmt.Sprintf("%s-sandbox", boundSandboxName)
	if otherErr == nil {
		if otherSbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseSucceeded &&
			otherSbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseFailed &&
			otherSbx.Status.SuspensionPhase != sandboxesv1alpha1.SuspensionPhaseSuspended {
			return true, nil
		}
		if otherSbx.Status.PodName != "" {
			podName = otherSbx.Status.PodName
		}
	}

	var otherPod corev1.Pod
	pErr := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: podName}, &otherPod)
	if pErr != nil {
		if errors.IsNotFound(pErr) {
			return false, nil
		}
		return false, fmt.Errorf("failed to get existing owner pod %s: %w", podName, pErr)
	}

	if !isTerminalPod(&otherPod) || otherPod.DeletionTimestamp != nil {
		return true, nil
	}
	return false, nil
}

func (r *SandboxReconciler) reconcileWorkspaceRefStorage(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) error {
	resolved, err := r.resolveWorkspace(ctx, sandbox)
	if err != nil {
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               sandboxesv1alpha1.ConditionStorageConfigured,
			Status:             metav1.ConditionFalse,
			Reason:             "WorkspaceNotReady",
			Message:            err.Error(),
			LastTransitionTime: metav1.Now(),
		})
		return err
	}

	if sandbox.Spec.Suspend && sandbox.Status.SuspensionPhase == sandboxesv1alpha1.SuspensionPhaseSuspended {
		sandbox.Status.PVCName = resolved.PVCName
		return nil
	}

	var ws sandboxesv1alpha1.Workspace
	key := client.ObjectKey{Namespace: sandbox.Namespace, Name: sandbox.Spec.WorkspaceRef.Name}
	if err := r.Get(ctx, key, &ws); err != nil {
		return err
	}
	if ws.Spec.Git != nil {
		if err := validateGitWorkspace(ws.Spec.Git); err != nil {
			meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
				Type:               sandboxesv1alpha1.ConditionReady,
				Status:             metav1.ConditionFalse,
				Reason:             "InvalidGitConfiguration",
				Message:            fmt.Sprintf("Invalid git configuration in referenced workspace %s: %s", ws.Name, err.Error()),
				LastTransitionTime: metav1.Now(),
			})
			return fmt.Errorf("invalid git configuration in referenced workspace %s: %w", ws.Name, err)
		}
	}
	if ws.Status.BoundSandboxRef != nil && ws.Status.BoundSandboxRef.Name != "" && ws.Status.BoundSandboxRef.Name != sandbox.Name {
		occupied, occErr := r.isWorkspaceOccupied(ctx, sandbox.Namespace, ws.Status.BoundSandboxRef.Name)
		if occErr != nil {
			return occErr
		}
		if occupied {
			meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
				Type:               sandboxesv1alpha1.ConditionStorageConfigured,
				Status:             metav1.ConditionFalse,
				Reason:             "WorkspaceAlreadyMounted",
				Message:            fmt.Sprintf("Workspace %s is exclusively mounted by Sandbox %s", ws.Name, ws.Status.BoundSandboxRef.Name),
				LastTransitionTime: metav1.Now(),
			})
			return fmt.Errorf("workspace %s is exclusively mounted by sandbox %s", ws.Name, ws.Status.BoundSandboxRef.Name)
		}
	}

	if ws.Status.BoundSandboxRef == nil || ws.Status.BoundSandboxRef.Name != sandbox.Name || ws.Status.Phase != sandboxesv1alpha1.WorkspacePhaseBound {
		ws.Status.BoundSandboxRef = &corev1.LocalObjectReference{Name: sandbox.Name}
		ws.Status.Phase = sandboxesv1alpha1.WorkspacePhaseBound
		if updateErr := r.Status().Update(ctx, &ws); updateErr != nil {
			return updateErr
		}
	}

	sandbox.Status.PVCName = resolved.PVCName
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionStorageConfigured,
		Status:             metav1.ConditionTrue,
		Reason:             "WorkspaceBound",
		Message:            fmt.Sprintf("Referenced workspace %s mounted using PVC %s", ws.Name, resolved.PVCName),
		LastTransitionTime: metav1.Now(),
	})
	return nil
}

func (r *SandboxReconciler) reconcileStorage(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) error {
	if sandbox.Spec.WorkspaceRef != nil && sandbox.Spec.WorkspaceRef.Name != "" {
		return r.reconcileWorkspaceRefStorage(ctx, sandbox)
	}

	if sandbox.Spec.Workspace.PersistentVolumeClaim != nil && sandbox.Spec.Workspace.PersistentVolumeClaim.ClaimName != "" {
		claimName := sandbox.Spec.Workspace.PersistentVolumeClaim.ClaimName
		var pvc corev1.PersistentVolumeClaim
		err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: claimName}, &pvc)
		if err != nil {
			if errors.IsNotFound(err) {
				meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
					Type:               sandboxesv1alpha1.ConditionStorageConfigured,
					Status:             metav1.ConditionFalse,
					Reason:             "PVCNotFound",
					Message:            fmt.Sprintf("PersistentVolumeClaim %q not found in namespace %s", claimName, sandbox.Namespace),
					LastTransitionTime: metav1.Now(),
				})
				return fmt.Errorf("persistentvolumeclaim %q not found: %w", claimName, err)
			}
			return err
		}
		sandbox.Status.PVCName = claimName
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               sandboxesv1alpha1.ConditionStorageConfigured,
			Status:             metav1.ConditionTrue,
			Reason:             "ExternalPVCAttached",
			Message:            fmt.Sprintf("External PersistentVolumeClaim %q attached", claimName),
			LastTransitionTime: metav1.Now(),
		})
		return nil
	}

	if workspaceIsEphemeral(sandbox.Spec.Workspace) || sandbox.Spec.Workspace.Size == "" {
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               sandboxesv1alpha1.ConditionStorageConfigured,
			Status:             metav1.ConditionTrue,
			Reason:             "EphemeralEmptyDir",
			Message:            "Using ephemeral emptyDir storage for workspace",
			LastTransitionTime: metav1.Now(),
		})
		return nil
	}

	pvcName := fmt.Sprintf("%s-workspace", sandbox.Name)
	var pvc corev1.PersistentVolumeClaim
	err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: pvcName}, &pvc)
	if err == nil {
		return r.adoptExistingPVC(ctx, sandbox, &pvc)
	}
	if !errors.IsNotFound(err) {
		return err
	}

	quantity, err := resource.ParseQuantity(sandbox.Spec.Workspace.Size)
	if err != nil {
		return fmt.Errorf("invalid workspace size %q: %w", sandbox.Spec.Workspace.Size, err)
	}

	desiredPVC := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      pvcName,
			Namespace: sandbox.Namespace,
			Labels: map[string]string{
				labelSandboxKey:   sandbox.Name,
				labelManagedByKey: managedByValue,
			},
			Annotations: map[string]string{
				sandboxesv1alpha1.PVCLayoutAnnotation: sandboxesv1alpha1.PVCLayoutV2,
			},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: quantity,
				},
			},
			StorageClassName: sandbox.Spec.Workspace.StorageClassName,
		},
	}
	if sandbox.Spec.Workspace.ReclaimPolicy == sandboxesv1alpha1.WorkspaceReclaimDelete {
		if err := controllerutil.SetControllerReference(sandbox, desiredPVC, r.Scheme); err != nil {
			return err
		}
	} else {
		desiredPVC.Labels[labelReclaimPolicyKey] = string(sandboxesv1alpha1.WorkspaceReclaimRetain)
	}

	if err := r.Create(ctx, desiredPVC); err != nil {
		return err
	}

	sandbox.Status.PVCName = pvcName
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionStorageConfigured,
		Status:             metav1.ConditionTrue,
		Reason:             "PVCCreated",
		Message:            "PersistentVolumeClaim created for workspace",
		LastTransitionTime: metav1.Now(),
	})

	return nil
}

func (r *SandboxReconciler) adoptExistingPVC(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, pvc *corev1.PersistentVolumeClaim) error {
	isManaged := pvc.Labels != nil &&
		pvc.Labels[labelManagedByKey] == managedByValue &&
		pvc.Labels[labelSandboxKey] == sandbox.Name
	if !isManaged {
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               sandboxesv1alpha1.ConditionStorageConfigured,
			Status:             metav1.ConditionFalse,
			Reason:             "StorageCollision",
			Message:            fmt.Sprintf("Existing PersistentVolumeClaim %q is not managed by this Sandbox controller", pvc.Name),
			LastTransitionTime: metav1.Now(),
		})
		return fmt.Errorf("unmanaged PersistentVolumeClaim %q collides with sandbox workspace name", pvc.Name)
	}

	sandbox.Status.PVCName = pvc.Name
	reclaimPolicy := sandbox.Spec.Workspace.ReclaimPolicy
	if reclaimPolicy == "" {
		reclaimPolicy = sandboxesv1alpha1.WorkspaceReclaimRetain
	}
	needsUpdate := false
	if pvc.Labels == nil {
		pvc.Labels = make(map[string]string)
	}
	if reclaimPolicy == sandboxesv1alpha1.WorkspaceReclaimRetain {
		if pvc.Labels[labelReclaimPolicyKey] != string(sandboxesv1alpha1.WorkspaceReclaimRetain) {
			pvc.Labels[labelReclaimPolicyKey] = string(sandboxesv1alpha1.WorkspaceReclaimRetain)
			needsUpdate = true
		}
		if removeSandboxOwnerReference(pvc, sandbox) {
			needsUpdate = true
		}
	} else {
		if pvc.Labels[labelReclaimPolicyKey] != string(sandboxesv1alpha1.WorkspaceReclaimDelete) {
			pvc.Labels[labelReclaimPolicyKey] = string(sandboxesv1alpha1.WorkspaceReclaimDelete)
			needsUpdate = true
		}
		ctrlRef := metav1.GetControllerOf(pvc)
		if ctrlRef == nil || ctrlRef.UID != sandbox.UID {
			if err := controllerutil.SetControllerReference(sandbox, pvc, r.Scheme); err != nil {
				return err
			}
			needsUpdate = true
		}
	}
	if needsUpdate {
		return r.Update(ctx, pvc)
	}
	return nil
}

func hashDomains(domains []string) string {
	sorted := make([]string, len(domains))
	copy(sorted, domains)
	sort.Strings(sorted)
	h := sha256.Sum256([]byte(strings.Join(sorted, ",")))
	return hex.EncodeToString(h[:])
}

func (r *SandboxReconciler) checkPodDomainDrift(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, pod *corev1.Pod) (bool, time.Duration, error) {
	if sandbox.Spec.NetworkProfileRef == nil || sandbox.Spec.NetworkProfileRef.Name == "" {
		return false, 0, nil
	}
	if sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseSucceeded || sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
		return false, 0, nil
	}
	if pod.DeletionTimestamp != nil {
		if meta.IsStatusConditionTrue(sandbox.Status.Conditions, "PodReplacement") {
			return true, 1 * time.Second, nil
		}
		return false, 0, nil
	}
	if isTerminalPod(pod) {
		return false, 0, nil
	}
	resolved, err := r.resolveNetwork(ctx, sandbox)
	if err != nil {
		return false, 0, nil
	}
	expectedHash := hashDomains(resolved.AllowedDomains)
	actualHash := pod.Annotations[profileDomainsAnnotation]
	if actualHash != expectedHash {
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               "PodReplacement",
			Status:             metav1.ConditionTrue,
			Reason:             "NetworkProfileDomainsChanged",
			Message:            "Replacing Pod due to NetworkProfile allowedDomains change",
			LastTransitionTime: metav1.Now(),
		})
		if err := r.Delete(ctx, pod); err != nil && !errors.IsNotFound(err) {
			return false, 0, fmt.Errorf("failed to delete pod for network profile domain change: %w", err)
		}
		if r.Recorder != nil {
			r.Recorder.Event(sandbox, corev1.EventTypeWarning, "NetworkProfileDomainsChanged", "Pod deleted due to NetworkProfile allowedDomains change")
		}
		return true, 1 * time.Second, nil
	}
	return false, 0, nil
}

func (r *SandboxReconciler) syncPodBrokerLabel(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, pod *corev1.Pod) error {
	if pod.DeletionTimestamp != nil || isTerminalPod(pod) {
		return nil
	}
	desiredBroker := sandbox.Spec.Network.AllowAPIBroker
	if sandbox.Spec.NetworkProfileRef != nil && sandbox.Spec.NetworkProfileRef.Name != "" {
		if resolved, err := r.resolveNetwork(ctx, sandbox); err == nil && resolved.AllowAPIBroker {
			desiredBroker = true
		}
	}
	currentBroker := pod.Labels["sandboxes.buddy.io/api-broker"] == labelValueTrue
	if desiredBroker == currentBroker {
		return nil
	}
	if pod.Labels == nil {
		pod.Labels = make(map[string]string)
	}
	if desiredBroker {
		pod.Labels["sandboxes.buddy.io/api-broker"] = labelValueTrue
	} else {
		delete(pod.Labels, "sandboxes.buddy.io/api-broker")
	}
	return r.Update(ctx, pod)
}

func (r *SandboxReconciler) createSandboxPod(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, name string) error {
	// Pre-flight validation of RuntimeClass if specified
	if sandbox.Spec.RuntimeClassName != nil && *sandbox.Spec.RuntimeClassName != "" {
		rcName := *sandbox.Spec.RuntimeClassName
		var rc nodev1.RuntimeClass
		if getErr := r.Get(ctx, client.ObjectKey{Name: rcName}, &rc); getErr != nil {
			if errors.IsNotFound(getErr) {
				sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhasePending
				now := metav1.Now()
				meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
					Type:               sandboxesv1alpha1.ConditionRuntimeClassReady,
					Status:             metav1.ConditionFalse,
					Reason:             sandboxesv1alpha1.ReasonRuntimeClassUnavailable,
					Message:            fmt.Sprintf("RuntimeClass %q not found on cluster", rcName),
					LastTransitionTime: now,
				})
				meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
					Type:               sandboxesv1alpha1.ConditionReady,
					Status:             metav1.ConditionFalse,
					Reason:             sandboxesv1alpha1.ReasonRuntimeClassUnavailable,
					Message:            fmt.Sprintf("RuntimeClass %q not found on cluster", rcName),
					LastTransitionTime: now,
				})
				if r.Recorder != nil {
					r.Recorder.Eventf(sandbox, corev1.EventTypeWarning, "InvalidRuntimeClass", "RuntimeClass %q not found on cluster", rcName)
				}
				return nil
			}
			return getErr
		}
		meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
			Type:               sandboxesv1alpha1.ConditionRuntimeClassReady,
			Status:             metav1.ConditionTrue,
			Reason:             sandboxesv1alpha1.ReasonRuntimeClassValid,
			Message:            fmt.Sprintf("RuntimeClass %q found on cluster", rcName),
			LastTransitionTime: metav1.Now(),
		})
	}

	resolvedNet, netErr := r.resolveNetwork(ctx, sandbox)
	hasAllowedDomains := len(sandbox.Spec.Network.AllowedDomains) > 0
	if netErr == nil && resolvedNet != nil && len(resolvedNet.AllowedDomains) > 0 {
		hasAllowedDomains = true
	}
	if hasAllowedDomains {
		if _, err := r.getHMACSecret(); err != nil {
			return fmt.Errorf("egress gateway configuration error: %w", err)
		}
	}

	isV2Layout, homeSubPath := r.resolveWorkspacePVCLayout(ctx, sandbox)
	desiredPod := r.buildSandboxPodWithLayout(sandbox, name, isV2Layout, homeSubPath)
	deadlineSeconds, hasDeadline, valid := newPodDeadlineSeconds(sandbox, time.Now())
	if !valid {
		r.markSandboxFailed(sandbox, metav1.Now(), nil, "DeadlineExceeded", "Less than one whole second remains in the Sandbox execution deadline")
		return nil
	}
	if hasDeadline {
		desiredPod.Spec.ActiveDeadlineSeconds = &deadlineSeconds
		desiredPod.Annotations[sandboxesv1alpha1.PodDeadlineSecondsAnnotation] = strconv.FormatInt(deadlineSeconds, 10)
	} else {
		desiredPod.Spec.ActiveDeadlineSeconds = nil
	}
	if err := controllerutil.SetControllerReference(sandbox, desiredPod, r.Scheme); err != nil {
		return err
	}
	if err := r.Create(ctx, desiredPod); err != nil {
		return err
	}
	if r.Recorder != nil {
		r.Recorder.Event(sandbox, corev1.EventTypeNormal, "Created", "Sandbox pod created")
	}

	sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhasePending
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionInitialized,
		Status:             metav1.ConditionTrue,
		Reason:             "PodCreated",
		Message:            "Sandbox pod created and pending scheduling",
		LastTransitionTime: metav1.Now(),
	})
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionReady,
		Status:             metav1.ConditionFalse,
		Reason:             "PodPending",
		Message:            "Pod is waiting to run",
		LastTransitionTime: metav1.Now(),
	})
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionDeadlinePolicyReady,
		Status:             metav1.ConditionTrue,
		Reason:             sandboxesv1alpha1.ReasonDeadlinePolicyMatched,
		Message:            "Sandbox deadline matches the created Pod",
		LastTransitionTime: metav1.Now(),
	})
	return nil
}

func (r *SandboxReconciler) reconcilePod(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, name string) (time.Duration, error) {
	if err := r.ensureSandboxServiceAccount(ctx, sandbox.Namespace); err != nil {
		return 0, err
	}
	var pod corev1.Pod
	err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: name}, &pod)
	if err != nil && !errors.IsNotFound(err) {
		return 0, err
	}

	if errors.IsNotFound(err) {
		meta.RemoveStatusCondition(&sandbox.Status.Conditions, "PodReplacement")
		return 0, r.createSandboxPod(ctx, sandbox, name)
	}

	// Existing Pods: check if referenced NetworkProfile's allowed domains changed
	if drifted, requeueAfter, err := r.checkPodDomainDrift(ctx, sandbox, &pod); err != nil || drifted {
		return requeueAfter, err
	}

	if err := r.syncPodBrokerLabel(ctx, sandbox, &pod); err != nil {
		return 0, err
	}

	// Existing Pods are checked against their own generation's expected deadline.
	policyReady, err := r.reconcilePodDeadline(ctx, sandbox, &pod)
	if err != nil {
		return 0, err
	}
	r.observePodStatus(sandbox, &pod)
	requeueAfter := time.Duration(0)
	sandboxTerminal := sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseSucceeded || sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed
	if !isTerminalPod(&pod) && !sandboxTerminal {
		if !policyReady {
			condition := meta.FindStatusCondition(sandbox.Status.Conditions, sandboxesv1alpha1.ConditionDeadlinePolicyReady)
			message := "Pod deadline cannot be relaxed or removed"
			if condition != nil {
				message = condition.Message
			}
			meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
				Type:               sandboxesv1alpha1.ConditionReady,
				Status:             metav1.ConditionFalse,
				Reason:             sandboxesv1alpha1.ReasonDeadlinePolicyMismatch,
				Message:            message,
				LastTransitionTime: metav1.Now(),
			})
		} else if requeueAfter == 0 && (pod.Status.Phase == corev1.PodPending || pod.Status.Phase == corev1.PodRunning) {
			requeueAfter = podDeadlineRequeueAfter(sandbox, &pod, time.Now())
		}
	}
	return requeueAfter, nil
}

func (r *SandboxReconciler) ensureSandboxServiceAccount(ctx context.Context, namespace string) error {
	sa := &corev1.ServiceAccount{}
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: "buddy-sandbox"}, sa)
	if err == nil {
		return nil
	}
	if !errors.IsNotFound(err) {
		return err
	}
	return r.Create(ctx, &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "buddy-sandbox", Namespace: namespace}})
}

func isTerminalPod(pod *corev1.Pod) bool {
	return pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
}

func hasTerminatedAgent(pod *corev1.Pod) bool {
	for _, status := range pod.Status.ContainerStatuses {
		if status.Name == "agent" && status.State.Terminated != nil {
			return true
		}
	}
	return false
}

func setDeadlinePolicyCondition(sandbox *sandboxesv1alpha1.Sandbox, reason string, matched bool) {
	status := metav1.ConditionFalse
	message := "Sandbox and Pod deadline policies differ and the Pod deadline cannot be relaxed or removed"
	if matched {
		status = metav1.ConditionTrue
		message = "Sandbox deadline matches the Pod deadline"
	}
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionDeadlinePolicyReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		LastTransitionTime: metav1.Now(),
	})
}

func deadlinePoliciesMatch(sandbox *sandboxesv1alpha1.Sandbox, pod *corev1.Pod) bool {
	actual := pod.Spec.ActiveDeadlineSeconds
	if actual != nil && *actual <= 0 {
		return false
	}
	if raw, ok := pod.Annotations[sandboxesv1alpha1.PodDeadlineSecondsAnnotation]; ok {
		expected, err := strconv.ParseInt(raw, 10, 64)
		return err == nil && expected > 0 && actual != nil && *actual == expected
	}
	if sandbox.Spec.MaxDurationSeconds == nil {
		return actual == nil
	}
	return actual != nil && *actual == *sandbox.Spec.MaxDurationSeconds
}

func (r *SandboxReconciler) reconcilePodDeadline(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox, pod *corev1.Pod) (bool, error) {
	actual := pod.Spec.ActiveDeadlineSeconds
	if actual != nil && *actual <= 0 {
		setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyMismatch, false)
		return false, nil
	}

	expected, hasAnnotation := podGenerationExpectedDeadline(pod)
	if !hasAnnotation {
		if sandbox.Spec.MaxDurationSeconds == nil && actual == nil {
			setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyMatched, true)
			return true, nil
		}
		if sandbox.Spec.MaxDurationSeconds == nil {
			setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyMismatch, false)
			return false, nil
		}
		expected = *sandbox.Spec.MaxDurationSeconds
	}
	if expected <= 0 {
		setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyMismatch, false)
		return false, nil
	}

	target := expected
	if deadline, ok := absoluteSandboxDeadline(sandbox); ok {
		basis := time.Now()
		if pod.Status.StartTime != nil {
			basis = pod.Status.StartTime.Time
		} else if !pod.CreationTimestamp.IsZero() {
			basis = pod.CreationTimestamp.Time
		}
		remaining := int64(deadline.Sub(basis) / time.Second)
		if remaining < 1 {
			remaining = 1
		}
		if remaining < target {
			target = remaining
		}
	}
	if sandbox.Spec.MaxDurationSeconds != nil && sandbox.Status.FirstPodStartTime == nil && *sandbox.Spec.MaxDurationSeconds < target {
		target = *sandbox.Spec.MaxDurationSeconds
	}
	if actual != nil && target == *actual {
		if pod.Annotations == nil {
			pod.Annotations = map[string]string{}
		}
		if pod.Annotations[sandboxesv1alpha1.PodDeadlineSecondsAnnotation] != strconv.FormatInt(target, 10) {
			base := pod.DeepCopy()
			pod.Annotations[sandboxesv1alpha1.PodDeadlineSecondsAnnotation] = strconv.FormatInt(target, 10)
			if err := r.Patch(ctx, pod, client.MergeFrom(base)); err != nil {
				return false, err
			}
		}
		setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyMatched, true)
		return true, nil
	}
	if (actual != nil && target > *actual) || isTerminalPod(pod) {
		setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyMismatch, false)
		return false, nil
	}

	base := pod.DeepCopy()
	value := target
	pod.Spec.ActiveDeadlineSeconds = &value
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	pod.Annotations[sandboxesv1alpha1.PodDeadlineSecondsAnnotation] = strconv.FormatInt(target, 10)
	if err := r.Patch(ctx, pod, client.MergeFrom(base)); err != nil {
		return false, err
	}
	setDeadlinePolicyCondition(sandbox, sandboxesv1alpha1.ReasonDeadlinePolicyPatched, true)
	return true, nil
}

func podGenerationExpectedDeadline(pod *corev1.Pod) (int64, bool) {
	if raw, ok := pod.Annotations[sandboxesv1alpha1.PodDeadlineSecondsAnnotation]; ok {
		value, err := strconv.ParseInt(raw, 10, 64)
		return value, err == nil && value > 0
	}
	return 0, false
}

func newPodDeadlineSeconds(sandbox *sandboxesv1alpha1.Sandbox, now time.Time) (int64, bool, bool) {
	if sandbox.Spec.MaxDurationSeconds == nil {
		return 0, false, true
	}
	if sandbox.Status.FirstPodStartTime == nil {
		return *sandbox.Spec.MaxDurationSeconds, true, true
	}
	deadline, ok := absoluteSandboxDeadline(sandbox)
	if !ok {
		return 0, false, true
	}
	remaining := int64(deadline.Sub(now) / time.Second)
	if remaining < 1 {
		return 0, true, false
	}
	return remaining, true, true
}

func deadlineRequeueAfter(pod *corev1.Pod) time.Duration {
	if pod.Status.StartTime == nil || pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds <= 0 {
		return 0
	}
	const maxDurationSeconds = (1<<63 - 1) / 1_000_000_000
	if *pod.Spec.ActiveDeadlineSeconds > maxDurationSeconds {
		return 0
	}
	expiresAt := pod.Status.StartTime.Time.Add(time.Duration(*pod.Spec.ActiveDeadlineSeconds) * time.Second)
	remaining := time.Until(expiresAt)
	if remaining <= 0 {
		return minimumDeadlineRequeue
	}
	return remaining
}

func podDeadlineRequeueAfter(sandbox *sandboxesv1alpha1.Sandbox, pod *corev1.Pod, now time.Time) time.Duration {
	podLocal := deadlineRequeueAfter(pod)
	absolute, hasAbsolute := absoluteSandboxDeadline(sandbox)
	if !hasAbsolute {
		return podLocal
	}
	remaining := absolute.Sub(now)
	if remaining <= 0 {
		return minimumPositiveRequeue
	}
	absRequeue := maxDuration(remaining, minimumPositiveRequeue)
	if podLocal <= 0 || absRequeue < podLocal {
		return absRequeue
	}
	return podLocal
}

func maxDuration(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

func (r *SandboxReconciler) resolveWorkspaceDetails(sandbox *sandboxesv1alpha1.Sandbox) (string, *sandboxesv1alpha1.GitRepositorySpec, bool) {
	mountPath := sandbox.Spec.Workspace.MountPath
	var gitSpec *sandboxesv1alpha1.GitRepositorySpec
	workspaceReadOnly := false
	if sandbox.Spec.WorkspaceRef != nil && sandbox.Spec.WorkspaceRef.Name != "" && r.Client != nil {
		var ws sandboxesv1alpha1.Workspace
		if err := r.Get(context.Background(), client.ObjectKey{Namespace: sandbox.Namespace, Name: sandbox.Spec.WorkspaceRef.Name}, &ws); err == nil {
			if ws.Spec.MountPath != "" {
				mountPath = ws.Spec.MountPath
			}
			gitSpec = ws.Spec.Git
			if ws.Spec.PersistentVolumeClaim != nil && ws.Spec.PersistentVolumeClaim.ReadOnly {
				workspaceReadOnly = true
			}
		}
	} else {
		gitSpec = sandbox.Spec.Workspace.Git
		if sandbox.Spec.Workspace.PersistentVolumeClaim != nil && sandbox.Spec.Workspace.PersistentVolumeClaim.ReadOnly {
			workspaceReadOnly = true
		}
	}
	if mountPath == "" {
		mountPath = defaultMountPath
	}
	return mountPath, gitSpec, workspaceReadOnly
}

func (r *SandboxReconciler) buildPodWorkspaceVolumes(sandbox *sandboxesv1alpha1.Sandbox, gitSpec *sandboxesv1alpha1.GitRepositorySpec, workspaceReadOnly, isV2Layout bool) []corev1.Volume {
	volumes := []corev1.Volume{
		{
			Name: "tmp-volume",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		},
		{
			Name: "home-volume",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		},
		{
			Name: "buddy-scratch",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{
					Medium: corev1.StorageMediumMemory,
					SizeLimit: func() *resource.Quantity {
						q := resource.MustParse("64Mi")
						return &q
					}(),
				},
			},
		},
	}
	if toolsImage := r.getToolsInitImage(); toolsImage != "" {
		volumes = append(volumes, corev1.Volume{
			Name: "buddy-tools",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		})
	}
	if gitSpec != nil && gitSpec.SecretRef != nil && gitSpec.SecretRef.Name != "" {
		mode := int32(0440)
		volumes = append(volumes, corev1.Volume{
			Name: "git-credentials",
			VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
				SecretName:  gitSpec.SecretRef.Name,
				DefaultMode: &mode,
			}},
		})
	}
	if usesGitCredentialBroker(sandbox) {
		mode := int32(0440)
		expiration := int64(600)
		volumes = append(volumes,
			corev1.Volume{Name: "git-broker-token", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{
				DefaultMode: &mode,
				Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{
					Audience: "buddy-git-credential-broker", ExpirationSeconds: &expiration, Path: "token",
				}}},
			}}},
			corev1.Volume{Name: "git-runtime-credentials", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{Medium: corev1.StorageMediumMemory}}},
		)
	}

	if sandbox.Spec.WorkspaceRef != nil && sandbox.Spec.WorkspaceRef.Name != "" {
		pvcName := sandbox.Status.PVCName
		if pvcName == "" {
			pvcName = fmt.Sprintf("ws-%s-pvc", sandbox.Spec.WorkspaceRef.Name)
		}
		volumes = append(volumes, corev1.Volume{
			Name: "workspace-volume",
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: pvcName,
					ReadOnly:  workspaceReadOnly && !isV2Layout,
				},
			},
		})
	} else if sandbox.Spec.Workspace.PersistentVolumeClaim != nil && sandbox.Spec.Workspace.PersistentVolumeClaim.ClaimName != "" {
		volumes = append(volumes, corev1.Volume{
			Name: "workspace-volume",
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: sandbox.Spec.Workspace.PersistentVolumeClaim.ClaimName,
					ReadOnly:  sandbox.Spec.Workspace.PersistentVolumeClaim.ReadOnly && !isV2Layout,
				},
			},
		})
	} else if workspaceIsEphemeral(sandbox.Spec.Workspace) || sandbox.Spec.Workspace.Size == "" {
		volumes = append(volumes, corev1.Volume{
			Name: "workspace-volume",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		})
	} else {
		volumes = append(volumes, corev1.Volume{
			Name: "workspace-volume",
			VolumeSource: corev1.VolumeSource{
				PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
					ClaimName: fmt.Sprintf("%s-workspace", sandbox.Name),
				},
			},
		})
	}

	if len(sandbox.Spec.TestOracle) > 0 {
		pristineLimit := resource.MustParse("256Mi")
		volumes = append(volumes, corev1.Volume{
			Name: "pristine-tests",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{
					SizeLimit: &pristineLimit,
				},
			},
		})
	}

	if len(sandbox.Spec.MCPServers) > 0 {
		for _, server := range sandbox.Spec.MCPServers {
			volumes = append(volumes, corev1.Volume{
				Name: mcpScratchVolumeName(server.Name),
				VolumeSource: corev1.VolumeSource{
					EmptyDir: &corev1.EmptyDirVolumeSource{},
				},
			})
		}
	}
	return volumes
}

func (r *SandboxReconciler) buildPodEnvVars(sandbox *sandboxesv1alpha1.Sandbox) []corev1.EnvVar {
	envVars := []corev1.EnvVar{
		{Name: "HOME", Value: defaultHomeDir},
		{Name: "BUDDY_RUNNER_CONTROL_ADDR", Value: ":9095"},
	}
	envVars = append(envVars, sandbox.Spec.Env...)
	envVars = append(envVars, downwardAPIEnvVars()...)
	if len(sandbox.Spec.MCPServers) > 0 {
		envVars = append(envVars, mcpDiscoveryEnvVars(sandbox.Spec.MCPServers)...)
	}
	if proxyEnvs := r.proxyEnvVars(sandbox); len(proxyEnvs) > 0 {
		envVars = append(envVars, proxyEnvs...)
	}
	return envVars
}

func sanitizeSubPathSegment(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), ".")
	if s == "" || s == "." || s == ".." || strings.Contains(s, "..") {
		return "default"
	}
	return s
}

func (r *SandboxReconciler) resolveWorkspacePVCLayout(ctx context.Context, sandbox *sandboxesv1alpha1.Sandbox) (bool, string) {
	if r.Client == nil {
		return false, ""
	}
	var pvcName string
	switch {
	case sandbox.Spec.WorkspaceRef != nil && sandbox.Spec.WorkspaceRef.Name != "":
		pvcName = sandbox.Status.PVCName
		if pvcName == "" {
			pvcName = fmt.Sprintf("ws-%s-pvc", sandbox.Spec.WorkspaceRef.Name)
		}
	case sandbox.Spec.Workspace.PersistentVolumeClaim != nil && sandbox.Spec.Workspace.PersistentVolumeClaim.ClaimName != "":
		pvcName = sandbox.Spec.Workspace.PersistentVolumeClaim.ClaimName
	case !workspaceIsEphemeral(sandbox.Spec.Workspace) && sandbox.Spec.Workspace.Size != "":
		pvcName = fmt.Sprintf("%s-workspace", sandbox.Name)
	default:
		return false, ""
	}

	var pvc corev1.PersistentVolumeClaim
	if err := r.Get(ctx, client.ObjectKey{Namespace: sandbox.Namespace, Name: pvcName}, &pvc); err != nil {
		return false, ""
	}
	if pvc.Annotations == nil || pvc.Annotations[sandboxesv1alpha1.PVCLayoutAnnotation] != sandboxesv1alpha1.PVCLayoutV2 {
		return false, ""
	}

	scope := sandbox.Name
	if sandbox.Labels != nil && strings.TrimSpace(sandbox.Labels["sandboxes.buddy.io/thread-id"]) != "" {
		scope = strings.TrimSpace(sandbox.Labels["sandboxes.buddy.io/thread-id"])
	}
	return true, "home/" + sanitizeSubPathSegment(scope)
}

func workspaceVolumeMount(mountPath string, readOnly, isV2 bool) corev1.VolumeMount {
	m := corev1.VolumeMount{
		Name:      "workspace-volume",
		MountPath: mountPath,
		ReadOnly:  readOnly,
	}
	if isV2 {
		m.SubPath = "workspace"
	}
	return m
}

func homeVolumeMount(isV2 bool, homeSubPath string) corev1.VolumeMount {
	if isV2 && homeSubPath != "" {
		return corev1.VolumeMount{
			Name:      "workspace-volume",
			MountPath: defaultHomeDir,
			SubPath:   homeSubPath,
			ReadOnly:  false,
		}
	}
	return corev1.VolumeMount{
		Name:      "home-volume",
		MountPath: defaultHomeDir,
	}
}

func (r *SandboxReconciler) buildSandboxPod(sandbox *sandboxesv1alpha1.Sandbox, name string) *corev1.Pod {
	return r.buildSandboxPodWithLayout(sandbox, name, false, "")
}

func (r *SandboxReconciler) buildSandboxPodWithLayout(sandbox *sandboxesv1alpha1.Sandbox, name string, isV2Layout bool, homeSubPath string) *corev1.Pod {
	mountPath, gitSpec, workspaceReadOnly := r.resolveWorkspaceDetails(sandbox)
	workingDir := sandbox.Spec.WorkingDir
	if workingDir == "" {
		workingDir = defaultWorkingDir
	}

	volumes := r.buildPodWorkspaceVolumes(sandbox, gitSpec, workspaceReadOnly, isV2Layout)
	volumeMounts := []corev1.VolumeMount{
		workspaceVolumeMount(mountPath, workspaceReadOnly, isV2Layout),
		{Name: "tmp-volume", MountPath: "/tmp"},
		homeVolumeMount(isV2Layout, homeSubPath),
		{Name: "buddy-scratch", MountPath: "/run/buddy"},
	}
	toolsImage := r.getToolsInitImage()
	if toolsImage != "" {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "buddy-tools",
			MountPath: "/opt/buddy/bin",
			ReadOnly:  true,
		})
	}
	if len(sandbox.Spec.TestOracle) > 0 {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "pristine-tests",
			MountPath: agents.DefaultPristineTestsMountPath,
			ReadOnly:  true,
		})
	}

	envVars := r.buildPodEnvVars(sandbox)

	boolFalse := false
	boolTrue := true
	shareProcessNamespace := sandbox.Spec.ShareProcessNamespace != nil && *sandbox.Spec.ShareProcessNamespace
	uid := nonRootUID
	onRootMismatch := corev1.FSGroupChangeOnRootMismatch

	container := corev1.Container{
		Name:            agentContainerName,
		Image:           sandbox.Spec.Image,
		Command:         sandbox.Spec.Command,
		Args:            sandbox.Spec.Args,
		WorkingDir:      workingDir,
		Resources:       sandbox.Spec.Resources,
		Env:             envVars,
		EnvFrom:         sandbox.Spec.EnvFrom,
		VolumeMounts:    volumeMounts,
		ImagePullPolicy: corev1.PullIfNotPresent,
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &boolFalse,
			ReadOnlyRootFilesystem:   &boolTrue,
			RunAsNonRoot:             &boolTrue,
			RunAsUser:                &uid,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
			SeccompProfile: &corev1.SeccompProfile{
				Type: corev1.SeccompProfileTypeRuntimeDefault,
			},
		},
	}

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: sandbox.Namespace,
			Annotations: map[string]string{
				sandboxesv1alpha1.InitialMaxDurationAnnotation: initialMaxDurationSeconds(sandbox.Spec.MaxDurationSeconds),
			},
			Labels: map[string]string{
				labelSandboxKey:   sandbox.Name,
				labelManagedByKey: managedByValue,
			},
		},
		Spec: corev1.PodSpec{
			ServiceAccountName:           "buddy-sandbox",
			AutomountServiceAccountToken: &boolFalse,
			ShareProcessNamespace:        &shareProcessNamespace,
			RestartPolicy:                corev1.RestartPolicyNever,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot:        &boolTrue,
				RunAsUser:           &uid,
				FSGroup:             &uid,
				FSGroupChangePolicy: &onRootMismatch,
				SeccompProfile: &corev1.SeccompProfile{
					Type: corev1.SeccompProfileTypeRuntimeDefault,
				},
			},
			Containers:       []corev1.Container{container},
			Volumes:          volumes,
			RuntimeClassName: sandbox.Spec.RuntimeClassName,
		},
	}

	var initContainers []corev1.Container
	if toolsImage != "" {
		initContainers = append(initContainers, r.buildToolsInitContainer(toolsImage))
	}
	if gitSpec != nil && gitSpec.URL != "" {
		initContainers = append(initContainers, r.buildGitInitContainer(sandbox, mountPath, gitSpec, isV2Layout, homeSubPath))
	}
	if len(sandbox.Spec.TestOracle) > 0 {
		initContainers = append(initContainers, r.buildTestOracleInitContainer(sandbox, toolsImage, mountPath, isV2Layout))
	}
	if len(sandbox.Spec.MCPServers) > 0 {
		for _, server := range sandbox.Spec.MCPServers {
			initContainers = append(initContainers, r.buildMCPSidecarContainer(server, mountPath, workspaceReadOnly, isV2Layout))
		}
	}
	if len(initContainers) > 0 {
		pod.Spec.InitContainers = initContainers
	}
	allowAPIBroker := sandbox.Spec.Network.AllowAPIBroker
	if sandbox.Spec.NetworkProfileRef != nil && sandbox.Spec.NetworkProfileRef.Name != "" {
		pod.Labels[networkProfileLabelKey] = sandbox.Spec.NetworkProfileRef.Name
		if r.Client != nil {
			if resolved, err := r.resolveNetwork(context.Background(), sandbox); err == nil {
				allowAPIBroker = resolved.AllowAPIBroker
				pod.Annotations[profileDomainsAnnotation] = hashDomains(resolved.AllowedDomains)
			}
		}
	}
	if allowAPIBroker {
		pod.Labels["sandboxes.buddy.io/api-broker"] = labelValueTrue
	}
	if usesGitCredentialBroker(sandbox) {
		pod.Labels[labelGitBrokerKey] = labelValueTrue
	}

	if sandbox.Spec.MaxDurationSeconds != nil {
		pod.Spec.ActiveDeadlineSeconds = sandbox.Spec.MaxDurationSeconds
	}

	return pod
}

func usesGitCredentialBroker(sandbox *sandboxesv1alpha1.Sandbox) bool {
	if sandbox == nil || sandbox.Annotations[gitCredentialRedemptionAnnotation] != "true" || sandbox.Spec.Workspace.Git == nil || sandbox.Spec.Workspace.Git.SecretRef != nil || sandbox.Spec.Workspace.Git.URL == "" {
		return false
	}
	if gitrepo.ValidateCredentialURL(sandbox.Spec.Workspace.Git.URL) != nil {
		return false
	}
	repositoryURL, err := url.Parse(sandbox.Spec.Workspace.Git.URL)
	return err == nil && repositoryURL.Host == "github.com"
}

func mcpScratchVolumeName(serverName string) string {
	prefix := "tmp-mcp-"
	if len(prefix)+len(serverName) <= 63 {
		return prefix + serverName
	}
	hash := sha256.Sum256([]byte(serverName))
	hashHex := hex.EncodeToString(hash[:])[:8]
	maxLen := 63 - len(prefix) - 1 - len(hashHex)
	return fmt.Sprintf("%s%s-%s", prefix, serverName[:maxLen], hashHex)
}

func (r *SandboxReconciler) buildMCPSidecarContainer(
	server sandboxesv1alpha1.MCPServerSpec,
	mountPath string,
	workspaceReadOnly bool,
	isV2Layout bool,
) corev1.Container {
	boolFalse := false
	boolTrue := true
	uid := nonRootUID
	restartPolicyAlways := corev1.ContainerRestartPolicyAlways

	tmpVolumeName := mcpScratchVolumeName(server.Name)
	sidecarMounts := []corev1.VolumeMount{
		{Name: tmpVolumeName, MountPath: "/tmp"},
	}

	if server.MountWorkspace {
		sidecarReadOnly := server.MountWorkspaceReadOnly || workspaceReadOnly
		sidecarMounts = append(sidecarMounts, workspaceVolumeMount(mountPath, sidecarReadOnly, isV2Layout))
	}

	sidecarEnv := []corev1.EnvVar{
		{Name: "HOME", Value: "/tmp"},
	}
	sidecarEnv = append(sidecarEnv, server.Env...)

	startupProbe := &corev1.Probe{
		ProbeHandler: corev1.ProbeHandler{
			TCPSocket: &corev1.TCPSocketAction{
				Port: intstr.FromInt32(server.Port),
			},
		},
		InitialDelaySeconds: 0,
		PeriodSeconds:       1,
		TimeoutSeconds:      1,
		SuccessThreshold:    1,
		FailureThreshold:    30,
	}

	return corev1.Container{
		Name:            server.Name,
		Image:           server.Image,
		Command:         server.Command,
		Args:            server.Args,
		Env:             sidecarEnv,
		Resources:       server.Resources,
		VolumeMounts:    sidecarMounts,
		ImagePullPolicy: corev1.PullIfNotPresent,
		RestartPolicy:   &restartPolicyAlways,
		StartupProbe:    startupProbe,
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &boolFalse,
			ReadOnlyRootFilesystem:   &boolTrue,
			RunAsNonRoot:             &boolTrue,
			RunAsUser:                &uid,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
			SeccompProfile: &corev1.SeccompProfile{
				Type: corev1.SeccompProfileTypeRuntimeDefault,
			},
		},
	}
}

func mcpDiscoveryEnvVars(mcpServers []sandboxesv1alpha1.MCPServerSpec) []corev1.EnvVar {
	if len(mcpServers) == 0 {
		return nil
	}
	envs := make([]corev1.EnvVar, 0, len(mcpServers)*2+1)
	names := make([]string, 0, len(mcpServers))
	for _, s := range mcpServers {
		names = append(names, s.Name)
		normalized := strings.ToUpper(strings.ReplaceAll(s.Name, "-", "_"))
		envs = append(envs,
			corev1.EnvVar{
				Name:  fmt.Sprintf("BUDDY_MCP_%s_URL", normalized),
				Value: fmt.Sprintf("http://127.0.0.1:%d", s.Port),
			},
			corev1.EnvVar{
				Name:  fmt.Sprintf("BUDDY_MCP_%s_PORT", normalized),
				Value: strconv.FormatInt(int64(s.Port), 10),
			},
		)
	}
	envs = append(envs, corev1.EnvVar{
		Name:  "BUDDY_MCP_SERVERS",
		Value: strings.Join(names, ","),
	})
	return envs
}

func initialMaxDurationSeconds(duration *int64) string {
	if duration == nil {
		return "0"
	}
	return strconv.FormatInt(*duration, 10)
}

func downwardAPIEnvVars() []corev1.EnvVar {
	fieldEnv := func(name, fieldPath string) corev1.EnvVar {
		return corev1.EnvVar{
			Name: name,
			ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{
				APIVersion: "v1",
				FieldPath:  fieldPath,
			}},
		}
	}
	resourceEnv := func(name, resourceName, divisor string) corev1.EnvVar {
		return corev1.EnvVar{
			Name: name,
			ValueFrom: &corev1.EnvVarSource{ResourceFieldRef: &corev1.ResourceFieldSelector{
				ContainerName: agentContainerName,
				Resource:      resourceName,
				Divisor:       resource.MustParse(divisor),
			}},
		}
	}
	return []corev1.EnvVar{
		fieldEnv(sandboxesv1alpha1.AgentEnvSandboxName, "metadata.labels['"+labelSandboxKey+"']"),
		fieldEnv(sandboxesv1alpha1.AgentEnvPodName, "metadata.name"),
		fieldEnv(sandboxesv1alpha1.AgentEnvPodNamespace, "metadata.namespace"),
		fieldEnv(sandboxesv1alpha1.AgentEnvPodUID, "metadata.uid"),
		resourceEnv(sandboxesv1alpha1.AgentEnvCPURequestMillicores, "requests.cpu", "1m"),
		resourceEnv(sandboxesv1alpha1.AgentEnvCPULimitMillicores, "limits.cpu", "1m"),
		resourceEnv(sandboxesv1alpha1.AgentEnvMemoryRequestBytes, "requests.memory", "1"),
		resourceEnv(sandboxesv1alpha1.AgentEnvMemoryLimitBytes, "limits.memory", "1"),
		fieldEnv(sandboxesv1alpha1.AgentEnvInitialMaxDurationSeconds, "metadata.annotations['"+sandboxesv1alpha1.InitialMaxDurationAnnotation+"']"),
	}
}

const gitCloneScript = `set -e
if [ -n "$GIT_SECRET_REF" ]; then
  case "$GIT_URL" in
    https://*) ;;
    *) echo "Credentialed Git repository URL must use HTTPS" >&2; exit 1 ;;
  esac
  URL_AUTHORITY=${GIT_URL#https://}
  URL_AUTHORITY=${URL_AUTHORITY%%/*}
  case "$URL_AUTHORITY" in
    *@*|*:*|*.*.) echo "Git repository URL has a non-canonical authority" >&2; exit 1 ;;
  esac
  case "$GIT_URL" in
    *\?*|*\#*|*%*) echo "Git repository URL must not contain query, fragment, or encoded path components" >&2; exit 1 ;;
  esac
fi
TARGET="$WORKSPACE_MOUNT"
if [ -n "$GIT_SUBPATH" ]; then
  TARGET="$WORKSPACE_MOUNT/$GIT_SUBPATH"
fi
mkdir -p "$TARGET"
cd "$TARGET"

# The shared emptyDir workspace root may be owned by root with group write access.
# Trust only this configured repository path for the non-root agent container.
git config --global --add safe.directory "$TARGET"

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  echo "Git repository already exists in $TARGET"
  exit 0
fi

if [ -n "$(find . -mindepth 1 -maxdepth 1 -print -quit)" ]; then
  echo "Refusing to clone into nonempty directory $TARGET because it is not a valid Git working tree" >&2
  exit 1
fi

echo "Cloning remote repository into $TARGET..."
BROKER_TOKEN_FILE="/var/run/secrets/buddy-git-broker/token"
RUNTIME_CREDENTIAL_DIR="/var/run/buddy-git-runtime"
GIT_AUTH_ARGS=""
if [ -n "$GIT_BROKER_URL" ]; then
  umask 077
  mkdir -p "$RUNTIME_CREDENTIAL_DIR"
  BROKER_CONFIG="$RUNTIME_CREDENTIAL_DIR/broker.curlrc"
  BROKER_RESPONSE="$RUNTIME_CREDENTIAL_DIR/broker-response"
  broker_request() {
    token=$(cat "$BROKER_TOKEN_FILE")
    case "$token" in
      ''|*[!A-Za-z0-9._-]* )
      unset token
      return 1
      ;;
    esac
    printf 'header = "Authorization: Bearer %s"\n' "$token" > "$BROKER_CONFIG"
    unset token
    chmod 0600 "$BROKER_CONFIG"
    endpoint="$1"
    request_body="$2"
    status=$(curl --silent --show-error --connect-timeout 3 --max-time 10 --max-redirs 0 \
      --config "$BROKER_CONFIG" --header 'Content-Type: application/json' \
      --data "$request_body" --output "$BROKER_RESPONSE" --write-out '%{http_code}' \
      "$GIT_BROKER_URL$endpoint") || status=""
    rm -f "$BROKER_CONFIG"
    [ -n "$status" ] || return 1
    printf '%s' "$status"
  }
  git_auth_complete() {
    outcome="$1"
    completion_status=$(broker_request "/internal/v1/git-clone-credentials/complete" "{\"repository\":\"$GIT_URL\",\"outcome\":\"$outcome\"}") || completion_status=""
    rm -f "$RUNTIME_CREDENTIAL_DIR/GIT_TOKEN" "$RUNTIME_CREDENTIAL_DIR/broker-response" "$RUNTIME_CREDENTIAL_DIR/broker.curlrc"
    [ "$completion_status" = 204 ] || true
  }
  git_auth_finish() {
    clone_exit_status=$?
    trap - EXIT
    if [ "$clone_exit_status" -eq 0 ]; then git_auth_complete succeeded; else git_auth_complete failed; fi
    exit "$clone_exit_status"
  }
  redeemed=false
  attempt=1
  while [ "$attempt" -le 3 ]; do
    response_status=$(broker_request "/internal/v1/git-clone-credentials/redeem" "{\"repository\":\"$GIT_URL\"}") || response_status=""
    if [ "$response_status" = 200 ] || [ "$response_status" = 204 ]; then
      redeemed=true
      break
    fi
    attempt=$((attempt + 1))
    sleep 2
  done
  if [ "$redeemed" != true ]; then
    echo "Git credential broker request failed" >&2
    exit 1
  fi
  if [ "$response_status" = 200 ] && [ -s "$BROKER_RESPONSE" ]; then
    trap git_auth_finish EXIT
    mv "$BROKER_RESPONSE" "$RUNTIME_CREDENTIAL_DIR/GIT_TOKEN"
    URL_AUTHORITY=${GIT_URL#https://}
    GIT_CREDENTIAL_HOST=${URL_AUTHORITY%%/*}
    GIT_CREDENTIAL_PATH=${URL_AUTHORITY#*/}
    printf '%s' "$GIT_CREDENTIAL_HOST" > "$RUNTIME_CREDENTIAL_DIR/GIT_CREDENTIAL_HOST"
    printf '%s' "$GIT_CREDENTIAL_PATH" > "$RUNTIME_CREDENTIAL_DIR/GIT_CREDENTIAL_PATH"
    printf '%s' "x-access-token" > "$RUNTIME_CREDENTIAL_DIR/GIT_USERNAME"
    chmod 0600 "$RUNTIME_CREDENTIAL_DIR/GIT_TOKEN" "$RUNTIME_CREDENTIAL_DIR/GIT_CREDENTIAL_HOST" "$RUNTIME_CREDENTIAL_DIR/GIT_CREDENTIAL_PATH" "$RUNTIME_CREDENTIAL_DIR/GIT_USERNAME"
    export BUDDY_GIT_CREDENTIAL_DIR="$RUNTIME_CREDENTIAL_DIR"
    GIT_AUTH_ARGS="-c credential.helper=/tmp/git-credential-helper -c credential.useHttpPath=true -c http.followRedirects=false"
    cat > /tmp/git-credential-helper <<'HELPER'
` + gitCredentialHelperScript + `
HELPER
    chmod 0700 /tmp/git-credential-helper
  fi
fi
if [ -n "$GIT_SECRET_REF" ]; then
  CREDENTIAL_DIR=/var/run/buddy-git-credentials
  export BUDDY_GIT_CREDENTIAL_DIR="$CREDENTIAL_DIR"
  for key in GIT_CREDENTIAL_HOST GIT_CREDENTIAL_PATH GIT_USERNAME GIT_TOKEN; do
    if [ ! -r "$CREDENTIAL_DIR/$key" ]; then
      echo "Git credential Secret is missing a required key" >&2
      exit 1
    fi
  done
  cat > /tmp/git-credential-helper <<'HELPER'
` + gitCredentialHelperScript + `
HELPER
  chmod 0700 /tmp/git-credential-helper
  GIT_AUTH_ARGS="-c credential.helper=/tmp/git-credential-helper -c credential.useHttpPath=true -c http.followRedirects=false"
fi

CLONE_ARGS=""
if [ -n "$GIT_DEPTH" ] && [ "$GIT_DEPTH" -gt 0 ]; then
  CLONE_ARGS="$CLONE_ARGS --depth $GIT_DEPTH"
fi

if [ -n "$GIT_REVISION" ]; then
  if git $GIT_AUTH_ARGS clone $CLONE_ARGS --branch "$GIT_REVISION" "$GIT_URL" . 2>/dev/null; then
    echo "Cloned branch/tag $GIT_REVISION successfully"
    exit 0
  fi
  git init
  git remote add origin "$GIT_URL"
  git $GIT_AUTH_ARGS fetch $CLONE_ARGS origin "$GIT_REVISION"
  git checkout FETCH_HEAD
else
  git $GIT_AUTH_ARGS clone $CLONE_ARGS "$GIT_URL" .
fi
`

const gitCredentialHelperScript = `#!/bin/sh
set -eu
[ "${1:-}" = get ] || exit 0
protocol= host= path=
while IFS='=' read -r key value; do
  case "$key" in
    protocol) protocol=$value ;;
    host) host=$value ;;
    path) path=$value ;;
  esac
done
[ "$protocol" = https ] || exit 0
[ "$host" = "$(cat "${BUDDY_GIT_CREDENTIAL_DIR:-/var/run/buddy-git-credentials}/GIT_CREDENTIAL_HOST")" ] || exit 0
[ "$path" = "$(cat "${BUDDY_GIT_CREDENTIAL_DIR:-/var/run/buddy-git-credentials}/GIT_CREDENTIAL_PATH")" ] || exit 0
printf 'username=%s\npassword=%s\n\n' \
  "$(cat "${BUDDY_GIT_CREDENTIAL_DIR:-/var/run/buddy-git-credentials}/GIT_USERNAME")" \
  "$(cat "${BUDDY_GIT_CREDENTIAL_DIR:-/var/run/buddy-git-credentials}/GIT_TOKEN")"
`

func (r *SandboxReconciler) buildToolsInitContainer(image string) corev1.Container {
	boolFalse := false
	boolTrue := true
	uid := nonRootUID

	pullPolicy := corev1.PullIfNotPresent
	if strings.HasSuffix(image, ":latest") {
		pullPolicy = corev1.PullAlways
	}

	return corev1.Container{
		Name:            "buddy-tools-init",
		Image:           image,
		Command:         []string{"/buddy-runner", "install", "/opt/buddy/bin"},
		ImagePullPolicy: pullPolicy,
		VolumeMounts: []corev1.VolumeMount{
			{
				Name:      "buddy-tools",
				MountPath: "/opt/buddy/bin",
			},
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &boolFalse,
			ReadOnlyRootFilesystem:   &boolTrue,
			RunAsNonRoot:             &boolTrue,
			RunAsUser:                &uid,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
			SeccompProfile: &corev1.SeccompProfile{
				Type: corev1.SeccompProfileTypeRuntimeDefault,
			},
		},
	}
}

func (r *SandboxReconciler) buildTestOracleInitContainer(sandbox *sandboxesv1alpha1.Sandbox, toolsImage, mountPath string, isV2Layout bool) corev1.Container {
	boolFalse := false
	boolTrue := true
	uid := nonRootUID

	img := toolsImage
	cmd := []string{"/buddy-runner", "snapshot-oracle", "--workdir", mountPath, "--out", "/pristine-tests"}
	if img == "" {
		img = sandbox.Spec.Image
		cmd = []string{"/opt/buddy/bin/buddy-runner", "snapshot-oracle", "--workdir", mountPath, "--out", "/pristine-tests"}
	}
	rawPatterns, _ := json.Marshal(sandbox.Spec.TestOracle)

	return corev1.Container{
		Name:            "test-oracle-init",
		Image:           img,
		Command:         cmd,
		ImagePullPolicy: corev1.PullIfNotPresent,
		Env: []corev1.EnvVar{
			{Name: "BUDDY_TEST_ORACLE_JSON", Value: string(rawPatterns)},
		},
		VolumeMounts: []corev1.VolumeMount{
			workspaceVolumeMount(mountPath, true, isV2Layout),
			{Name: "pristine-tests", MountPath: "/pristine-tests", ReadOnly: false},
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &boolFalse,
			ReadOnlyRootFilesystem:   &boolTrue,
			RunAsNonRoot:             &boolTrue,
			RunAsUser:                &uid,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
			SeccompProfile: &corev1.SeccompProfile{
				Type: corev1.SeccompProfileTypeRuntimeDefault,
			},
		},
	}
}

func (r *SandboxReconciler) buildGitInitContainer(sandbox *sandboxesv1alpha1.Sandbox, mountPath string, gitSpec *sandboxesv1alpha1.GitRepositorySpec, isV2Layout bool, homeSubPath string) corev1.Container {
	boolFalse := false
	boolTrue := true
	uid := nonRootUID

	if gitSpec == nil {
		gitSpec = sandbox.Spec.Workspace.Git
	}
	gitInitImage := defaultGitInitImage
	if usesGitCredentialBroker(sandbox) && os.Getenv("BUDDY_GIT_INIT_IMAGE") != "" {
		gitInitImage = os.Getenv("BUDDY_GIT_INIT_IMAGE")
	}
	envVars := []corev1.EnvVar{
		{Name: "HOME", Value: defaultHomeDir},
		{Name: "WORKSPACE_MOUNT", Value: mountPath},
		{Name: "GIT_URL", Value: gitSpec.URL},
		{Name: "GIT_REVISION", Value: gitSpec.Revision},
		{Name: "GIT_SUBPATH", Value: gitSpec.Subpath},
		{Name: "GIT_SECRET_REF", Value: ""},
	}
	if usesGitCredentialBroker(sandbox) {
		envVars = append(envVars, corev1.EnvVar{Name: "GIT_BROKER_URL", Value: r.apiInternalURL()})
	}
	if gitSpec.Depth > 0 {
		envVars = append(envVars, corev1.EnvVar{
			Name:  "GIT_DEPTH",
			Value: fmt.Sprintf("%d", gitSpec.Depth),
		})
	}
	if proxyEnvs := r.proxyEnvVars(sandbox); len(proxyEnvs) > 0 {
		envVars = append(envVars, proxyEnvs...)
	}

	container := corev1.Container{
		Name:            "git-init",
		Image:           gitInitImage,
		Command:         []string{"/bin/sh", "-c"},
		Args:            []string{gitCloneScript},
		Env:             envVars,
		ImagePullPolicy: corev1.PullIfNotPresent,
		VolumeMounts: []corev1.VolumeMount{
			workspaceVolumeMount(mountPath, false, isV2Layout),
			{Name: "tmp-volume", MountPath: "/tmp"},
			homeVolumeMount(isV2Layout, homeSubPath),
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &boolFalse,
			ReadOnlyRootFilesystem:   &boolFalse,
			RunAsNonRoot:             &boolTrue,
			RunAsUser:                &uid,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
			SeccompProfile: &corev1.SeccompProfile{
				Type: corev1.SeccompProfileTypeRuntimeDefault,
			},
		},
	}
	if usesGitCredentialBroker(sandbox) {
		container.VolumeMounts = append(container.VolumeMounts,
			corev1.VolumeMount{Name: "git-broker-token", MountPath: "/var/run/secrets/buddy-git-broker", ReadOnly: true},
			corev1.VolumeMount{Name: "git-runtime-credentials", MountPath: "/var/run/buddy-git-runtime"},
		)
	}

	if gitSpec.SecretRef != nil && gitSpec.SecretRef.Name != "" {
		for i := range envVars {
			if envVars[i].Name == "GIT_SECRET_REF" {
				envVars[i].Value = gitSpec.SecretRef.Name
				break
			}
		}
		container.VolumeMounts = append(container.VolumeMounts, corev1.VolumeMount{
			Name: "git-credentials", MountPath: "/var/run/buddy-git-credentials", ReadOnly: true,
		})
	}

	return container
}

func checkPendingPodErrors(sandbox *sandboxesv1alpha1.Sandbox, pod *corev1.Pod, now metav1.Time, status *sandboxesv1alpha1.SandboxStatus) bool {
	mcpSidecars := make(map[string]struct{}, len(sandbox.Spec.MCPServers))
	for _, s := range sandbox.Spec.MCPServers {
		mcpSidecars[s.Name] = struct{}{}
	}

	// Check for init container waiting errors or failures
	for _, ics := range pod.Status.InitContainerStatuses {
		_, isNativeSidecar := mcpSidecars[ics.Name]

		if ics.State.Waiting != nil {
			reason := ics.State.Waiting.Reason
			if reason == "ImagePullBackOff" || reason == reasonErrImagePull || reason == reasonCrashLoopBackOff {
				status.Phase = sandboxesv1alpha1.SandboxPhaseFailed
				status.CompletionTime = &now
				failReason := reason
				if isNativeSidecar && reason == reasonCrashLoopBackOff {
					failReason = "SidecarStartupFailed"
				}
				meta.SetStatusCondition(&status.Conditions, metav1.Condition{
					Type:               sandboxesv1alpha1.ConditionReady,
					Status:             metav1.ConditionFalse,
					Reason:             failReason,
					Message:            fmt.Sprintf("Init container %s waiting: %s", ics.Name, ics.State.Waiting.Message),
					LastTransitionTime: now,
				})
				return true
			}
		}
		// Standard init containers fail on non-zero exit; native sidecars are restarted by kubelet.
		if !isNativeSidecar && ics.State.Terminated != nil && ics.State.Terminated.ExitCode != 0 {
			status.Phase = sandboxesv1alpha1.SandboxPhaseFailed
			status.CompletionTime = &now
			meta.SetStatusCondition(&status.Conditions, metav1.Condition{
				Type:               sandboxesv1alpha1.ConditionReady,
				Status:             metav1.ConditionFalse,
				Reason:             "InitContainerFailed",
				Message:            fmt.Sprintf("Init container %s terminated with exit code %d", ics.Name, ics.State.Terminated.ExitCode),
				LastTransitionTime: now,
			})
			return true
		}
	}

	// Check for container waiting errors (e.g. ImagePullBackOff, ErrImagePull)
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil {
			reason := cs.State.Waiting.Reason
			if reason == "ImagePullBackOff" || reason == reasonErrImagePull || reason == reasonCrashLoopBackOff {
				status.Phase = sandboxesv1alpha1.SandboxPhaseFailed
				status.CompletionTime = &now
				meta.SetStatusCondition(&status.Conditions, metav1.Condition{
					Type:               sandboxesv1alpha1.ConditionReady,
					Status:             metav1.ConditionFalse,
					Reason:             reason,
					Message:            cs.State.Waiting.Message,
					LastTransitionTime: now,
				})
				return true
			}
		}
	}

	// Check for scheduler conditions (e.g. Unschedulable)
	for _, cond := range pod.Status.Conditions {
		if cond.Type == corev1.PodScheduled && cond.Status == corev1.ConditionFalse && cond.Reason == "Unschedulable" {
			status.Phase = sandboxesv1alpha1.SandboxPhasePending
			if !hasDeadlinePolicyMismatch(status) {
				meta.SetStatusCondition(&status.Conditions, metav1.Condition{
					Type:               sandboxesv1alpha1.ConditionReady,
					Status:             metav1.ConditionFalse,
					Reason:             cond.Reason,
					Message:            cond.Message,
					LastTransitionTime: now,
				})
			}
			return true
		}
	}

	return false
}

func extractAgentExitCode(pod *corev1.Pod) *int32 {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == agentContainerName && cs.State.Terminated != nil {
			return &cs.State.Terminated.ExitCode
		}
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Terminated != nil {
			return &cs.State.Terminated.ExitCode
		}
	}
	return nil
}

func checkSidecarDegradation(sandbox *sandboxesv1alpha1.Sandbox, pod *corev1.Pod) (string, string) {
	if len(sandbox.Spec.MCPServers) == 0 {
		return "", ""
	}
	mcpSidecars := make(map[string]struct{}, len(sandbox.Spec.MCPServers))
	for _, s := range sandbox.Spec.MCPServers {
		mcpSidecars[s.Name] = struct{}{}
	}

	for _, ics := range pod.Status.InitContainerStatuses {
		if _, ok := mcpSidecars[ics.Name]; !ok {
			continue
		}
		if ics.State.Waiting != nil && (ics.State.Waiting.Reason == reasonCrashLoopBackOff || ics.State.Waiting.Reason == reasonErrImagePull) {
			return ics.Name, fmt.Sprintf("MCP sidecar '%s' is crashing (%s: %s)", ics.Name, ics.State.Waiting.Reason, ics.State.Waiting.Message)
		}
		if !ics.Ready && ics.State.Running == nil && ics.RestartCount > 0 {
			return ics.Name, fmt.Sprintf("MCP sidecar '%s' is not ready (restarts: %d)", ics.Name, ics.RestartCount)
		}
	}
	return "", ""
}

func (r *SandboxReconciler) markSandboxSucceeded(sandbox *sandboxesv1alpha1.Sandbox, now metav1.Time) {
	if sandbox.Status.Phase != sandboxesv1alpha1.SandboxPhaseSucceeded && r.Recorder != nil {
		r.Recorder.Event(sandbox, corev1.EventTypeNormal, "Completed", "Agent container completed successfully")
	}
	sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhaseSucceeded
	zero := int32(0)
	sandbox.Status.ExitCode = &zero
	if sandbox.Status.CompletionTime == nil {
		sandbox.Status.CompletionTime = &now
	}
	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionReady,
		Status:             metav1.ConditionFalse,
		Reason:             "PodCompleted",
		Message:            "Sandbox process finished successfully with exit code 0",
		LastTransitionTime: now,
	})
	r.clearTerminalSuspensionState(sandbox)
}

func (r *SandboxReconciler) markSandboxFailed(sandbox *sandboxesv1alpha1.Sandbox, now metav1.Time, exitCode *int32, reason, message string) {
	condReason := reason
	if condReason == "" {
		condReason = "PodFailed"
	}
	condMessage := message
	if condMessage == "" {
		if exitCode != nil {
			condMessage = fmt.Sprintf("Sandbox container failed with exit code %d", *exitCode)
		} else {
			condMessage = "Sandbox pod failed"
		}
	}

	if sandbox.Status.Phase != sandboxesv1alpha1.SandboxPhaseFailed && r.Recorder != nil {
		eventReason := condReason
		if eventReason == "PodFailed" {
			eventReason = "CrashLoop"
		}
		r.Recorder.Event(sandbox, corev1.EventTypeWarning, eventReason, condMessage)
	}

	sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhaseFailed
	if sandbox.Status.CompletionTime == nil {
		sandbox.Status.CompletionTime = &now
	}
	sandbox.Status.ExitCode = exitCode

	meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
		Type:               sandboxesv1alpha1.ConditionReady,
		Status:             metav1.ConditionFalse,
		Reason:             condReason,
		Message:            condMessage,
		LastTransitionTime: now,
	})
	r.clearTerminalSuspensionState(sandbox)
}

func (r *SandboxReconciler) clearTerminalSuspensionState(sandbox *sandboxesv1alpha1.Sandbox) {
	if !sandbox.Spec.Suspend && (sandbox.Status.SuspensionPhase == "" || sandbox.Status.SuspensionPhase == sandboxesv1alpha1.SuspensionPhaseNone) {
		return
	}
	sandbox.Status.SuspensionPhase = sandboxesv1alpha1.SuspensionPhaseNone
	setSuspensionCondition(sandbox, false, "TerminalExecution", "Terminal Sandbox execution takes precedence over suspension state")
}

func (r *SandboxReconciler) observePodStatus(sandbox *sandboxesv1alpha1.Sandbox, pod *corev1.Pod) {
	now := metav1.Now()
	sandbox.Status.PodName = pod.Name
	sandbox.Status.PodUID = string(pod.UID)
	if sandbox.Status.FirstPodStartTime == nil && pod.Status.StartTime != nil {
		firstStart := metav1.NewTime(pod.Status.StartTime.Time)
		sandbox.Status.FirstPodStartTime = &firstStart
	}
	deadlineMismatch := hasDeadlinePolicyMismatch(&sandbox.Status)
	agentExitCode := extractAgentExitCode(pod)

	switch pod.Status.Phase {
	case corev1.PodPending:
		wasFailed := sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed
		if checkPendingPodErrors(sandbox, pod, now, &sandbox.Status) {
			if !wasFailed && r.Recorder != nil && sandbox.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
				cond := meta.FindStatusCondition(sandbox.Status.Conditions, sandboxesv1alpha1.ConditionReady)
				if cond != nil {
					reason := cond.Reason
					if reason == "InitContainerFailed" {
						r.Recorder.Event(sandbox, corev1.EventTypeWarning, "InitFailed", cond.Message)
					} else {
						r.Recorder.Event(sandbox, corev1.EventTypeWarning, reason, cond.Message)
					}
				}
			}
			return
		}

		sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhasePending
		if !deadlineMismatch {
			meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
				Type:               sandboxesv1alpha1.ConditionReady,
				Status:             metav1.ConditionFalse,
				Reason:             "PodPending",
				Message:            "Sandbox container is initializing or waiting for image pull",
				LastTransitionTime: now,
			})
		}
		return

	case corev1.PodRunning:
		if agentExitCode != nil {
			if *agentExitCode == 0 {
				r.markSandboxSucceeded(sandbox, now)
				return
			}
			r.markSandboxFailed(sandbox, now, agentExitCode, pod.Status.Reason, pod.Status.Message)
			return
		}

		sandbox.Status.Phase = sandboxesv1alpha1.SandboxPhaseRunning
		if sandbox.Status.SuspensionPhase == sandboxesv1alpha1.SuspensionPhaseResuming {
			if r.Recorder != nil {
				r.Recorder.Event(sandbox, corev1.EventTypeNormal, "Resumed", "Sandbox compute resumed")
			}
			sandbox.Status.SuspensionPhase = sandboxesv1alpha1.SuspensionPhaseNone
			setSuspensionCondition(sandbox, true, "Active", "Sandbox resumed and is running")
		}
		if !deadlineMismatch {
			if degradedSidecar, msg := checkSidecarDegradation(sandbox, pod); degradedSidecar != "" {
				meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
					Type:               sandboxesv1alpha1.ConditionReady,
					Status:             metav1.ConditionFalse,
					Reason:             "SidecarDegraded",
					Message:            msg,
					LastTransitionTime: now,
				})
			} else {
				meta.SetStatusCondition(&sandbox.Status.Conditions, metav1.Condition{
					Type:               sandboxesv1alpha1.ConditionReady,
					Status:             metav1.ConditionTrue,
					Reason:             "PodRunning",
					Message:            "Sandbox pod is active and running",
					LastTransitionTime: now,
				})
			}
		}
		return

	case corev1.PodSucceeded:
		r.markSandboxSucceeded(sandbox, now)
		return

	case corev1.PodFailed:
		// Agent exit code takes precedence over sidecar shutdown signals.
		if agentExitCode != nil && *agentExitCode == 0 {
			r.markSandboxSucceeded(sandbox, now)
			return
		}

		r.markSandboxFailed(sandbox, now, agentExitCode, pod.Status.Reason, pod.Status.Message)
		return
	}
}

func hasDeadlinePolicyMismatch(status *sandboxesv1alpha1.SandboxStatus) bool {
	condition := meta.FindStatusCondition(status.Conditions, sandboxesv1alpha1.ConditionDeadlinePolicyReady)
	return condition != nil && condition.Status == metav1.ConditionFalse && condition.Reason == sandboxesv1alpha1.ReasonDeadlinePolicyMismatch
}

func statusEqual(a, b *sandboxesv1alpha1.SandboxStatus) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Phase != b.Phase ||
		a.PodName != b.PodName ||
		a.PodUID != b.PodUID ||
		a.SuspensionPhase != b.SuspensionPhase ||
		a.NetworkPolicyName != b.NetworkPolicyName ||
		a.PVCName != b.PVCName {
		return false
	}
	if (a.FirstPodStartTime == nil) != (b.FirstPodStartTime == nil) {
		return false
	}
	if a.FirstPodStartTime != nil && !a.FirstPodStartTime.Time.Equal(b.FirstPodStartTime.Time) {
		return false
	}
	if (a.ExitCode == nil) != (b.ExitCode == nil) {
		return false
	}
	if a.ExitCode != nil && *a.ExitCode != *b.ExitCode {
		return false
	}
	if len(a.Conditions) != len(b.Conditions) {
		return false
	}
	for i := range a.Conditions {
		if a.Conditions[i].Type != b.Conditions[i].Type ||
			a.Conditions[i].Status != b.Conditions[i].Status ||
			a.Conditions[i].Reason != b.Conditions[i].Reason ||
			a.Conditions[i].Message != b.Conditions[i].Message {
			return false
		}
	}
	return true
}

func (r *SandboxReconciler) findSandboxesForRuntimeClass(ctx context.Context, obj client.Object) []ctrl.Request {
	rc, ok := obj.(*nodev1.RuntimeClass)
	if !ok {
		return nil
	}
	var sandboxes sandboxesv1alpha1.SandboxList
	if err := r.List(ctx, &sandboxes); err != nil {
		return nil
	}
	var reqs []ctrl.Request
	for _, sbx := range sandboxes.Items {
		if sbx.Spec.RuntimeClassName != nil && *sbx.Spec.RuntimeClassName == rc.Name {
			reqs = append(reqs, ctrl.Request{
				NamespacedName: types.NamespacedName{
					Namespace: sbx.Namespace,
					Name:      sbx.Name,
				},
			})
		}
	}
	return reqs
}

func (r *SandboxReconciler) findSandboxesForWorkspace(ctx context.Context, obj client.Object) []ctrl.Request {
	ws, ok := obj.(*sandboxesv1alpha1.Workspace)
	if !ok {
		return nil
	}
	var sandboxes sandboxesv1alpha1.SandboxList
	if err := r.List(ctx, &sandboxes, client.InNamespace(ws.Namespace)); err != nil {
		return nil
	}
	var reqs []ctrl.Request
	for _, sbx := range sandboxes.Items {
		if sbx.Spec.WorkspaceRef != nil && sbx.Spec.WorkspaceRef.Name == ws.Name {
			reqs = append(reqs, ctrl.Request{
				NamespacedName: types.NamespacedName{
					Namespace: sbx.Namespace,
					Name:      sbx.Name,
				},
			})
		}
	}
	return reqs
}

func (r *SandboxReconciler) findSandboxesForNetworkProfile(ctx context.Context, obj client.Object) []ctrl.Request {
	np, ok := obj.(*sandboxesv1alpha1.NetworkProfile)
	if !ok {
		return nil
	}
	var sandboxes sandboxesv1alpha1.SandboxList
	if err := r.List(ctx, &sandboxes, client.InNamespace(np.Namespace)); err != nil {
		return nil
	}
	var reqs []ctrl.Request
	for _, sbx := range sandboxes.Items {
		if sbx.Spec.NetworkProfileRef != nil && sbx.Spec.NetworkProfileRef.Name == np.Name {
			reqs = append(reqs, ctrl.Request{
				NamespacedName: types.NamespacedName{
					Namespace: sbx.Namespace,
					Name:      sbx.Name,
				},
			})
		}
	}
	return reqs
}

// SetupWithManager sets up the controller with the Manager.
func (r *SandboxReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&sandboxesv1alpha1.Sandbox{}).
		Owns(&corev1.Pod{}).
		Owns(&networkingv1.NetworkPolicy{}).
		Owns(&corev1.PersistentVolumeClaim{}).
		Watches(&sandboxesv1alpha1.Workspace{}, handler.EnqueueRequestsFromMapFunc(r.findSandboxesForWorkspace)).
		Watches(&sandboxesv1alpha1.NetworkProfile{}, handler.EnqueueRequestsFromMapFunc(r.findSandboxesForNetworkProfile)).
		Watches(&nodev1.RuntimeClass{}, handler.EnqueueRequestsFromMapFunc(r.findSandboxesForRuntimeClass)).
		Named("sandbox").
		Complete(r)
}
