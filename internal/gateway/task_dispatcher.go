package gateway

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/agents/prompts"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/controlplane"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/plugins"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// TaskRunnerFunc defines a pluggable runner function for task execution (e.g. for testing).
type TaskRunnerFunc func(ctx context.Context, exec *store.Execution, profile *store.Agent) (store.ExecutionResult, error)

// NonRetryableExecutionError indicates an unrecoverable configuration error that prevents
// task execution and must not be retried.
type NonRetryableExecutionError struct {
	Err error
}

func (e *NonRetryableExecutionError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return "non-retryable execution error"
}

func (e *NonRetryableExecutionError) Unwrap() error {
	return e.Err
}

func cleanResourceID(id string) string {
	return strings.ReplaceAll(id, "_", "-")
}

// RunnerInstance represents a running container environment executing an agent task.
type RunnerInstance interface {
	PodName() string
	SandboxName() string
	Namespace() string
	Release(ctx context.Context, attemptNumber int, maxAttempts int, success bool) error
}

type dedicatedSandboxRunner struct {
	client                    client.Client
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

func (r *dedicatedSandboxRunner) PodName() string     { return r.podName }
func (r *dedicatedSandboxRunner) SandboxName() string { return r.name }
func (r *dedicatedSandboxRunner) Namespace() string   { return r.namespace }

const (
	retainedForDebugAnnotation  = "sandboxes.buddy.io/retained-for-debug"
	retainedUntilAnnotation     = "sandboxes.buddy.io/retained-until"
	retainedForDebugDuration    = 1 * time.Hour
	executionSandboxGracePeriod = 2 * time.Minute
	releaseOperationTimeout     = 15 * time.Second
)

func (r *dedicatedSandboxRunner) Release(ctx context.Context, attemptNumber int, maxAttempts int, success bool) error {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseOperationTimeout)
	defer cancel()

	if r.brokerCapabilities != nil && len(r.capabilityHash) > 0 {
		if err := r.brokerCapabilities.Revoke(releaseCtx, r.capabilityHash); err != nil {
			slog.Warn("failed to revoke broker capability on sandbox release",
				"namespace", r.namespace,
				"sandbox", r.name,
				"error", err,
			)
		}
	}
	revokeConnectorCapabilityDetached(releaseCtx, r.connectorCapabilities, r.connectorCapabilityHash, r.namespace, r.name)
	revokePlatformMCPCapabilityDetached(releaseCtx, r.platformMCPCapabilities, r.platformMCPCapabilityHash, r.namespace, r.name)
	if r.client == nil {
		return nil
	}

	if success || attemptNumber < maxAttempts {
		sbx := &sandboxesv1alpha1.Sandbox{}
		if err := r.client.Get(releaseCtx, client.ObjectKey{Namespace: r.namespace, Name: r.name}, sbx); err != nil {
			if k8serrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		if err := r.client.Delete(releaseCtx, sbx); err != nil && !k8serrors.IsNotFound(err) {
			return err
		}
		if r.podName != "" {
			waitCtx, waitCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer waitCancel()
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			pod := &corev1.Pod{}
			for {
				select {
				case <-waitCtx.Done():
					return nil
				case <-ticker.C:
					if err := r.client.Get(waitCtx, client.ObjectKey{Namespace: r.namespace, Name: r.podName}, pod); k8serrors.IsNotFound(err) {
						return nil
					}
				}
			}
		}
		return nil
	}

	return suspendSandboxForDebug(releaseCtx, r.client, r.namespace, r.name, time.Now().UTC().Add(retainedForDebugDuration))
}

func sandboxSupportsSuspend(sbx *sandboxesv1alpha1.Sandbox) bool {
	if sbx == nil {
		return false
	}
	if sbx.Spec.WorkspaceRef != nil {
		return true
	}
	ws := sbx.Spec.Workspace
	if ws.PersistentVolumeClaim != nil && !ws.PersistentVolumeClaim.ReadOnly {
		return true
	}
	if ws.Ephemeral != nil && !*ws.Ephemeral && strings.TrimSpace(ws.Size) != "" {
		return true
	}
	return false
}

func streamExecErrorInfo(ctx context.Context, c client.Client, namespace, podName string, execErr error) (msg, reason string, exitCode *int) {
	base := fmt.Sprintf("stream exec: %v", execErr)
	if c == nil || podName == "" || (!errors.Is(execErr, io.ErrUnexpectedEOF) && !strings.Contains(execErr.Error(), "unexpected EOF")) {
		return base, "", nil
	}
	lookupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	pod := &corev1.Pod{}
	if err := c.Get(lookupCtx, client.ObjectKey{Namespace: namespace, Name: podName}, pod); err != nil {
		return base, "", nil
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name != agentLogContainer {
			continue
		}
		term := cs.State.Terminated
		if term == nil {
			term = cs.LastTerminationState.Terminated
		}
		if term == nil {
			continue
		}
		telemetry.RecordSandboxTermination(term.Reason, term.ExitCode)
		code := int(term.ExitCode)
		return fmt.Sprintf("%s (agent terminated: reason=%s exitCode=%d)", base, term.Reason, term.ExitCode), term.Reason, &code
	}
	return base, "", nil
}

func streamExecErrorMessage(ctx context.Context, c client.Client, namespace, podName string, execErr error) string {
	msg, _, _ := streamExecErrorInfo(ctx, c, namespace, podName, execErr)
	return msg
}

func suspendSandboxForDebug(ctx context.Context, c client.Client, namespace, name string, retainUntil time.Time) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		sbx := &sandboxesv1alpha1.Sandbox{}
		if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, sbx); err != nil {
			if k8serrors.IsNotFound(err) {
				return nil
			}
			return err
		}
		if !sandboxSupportsSuspend(sbx) {
			if err := c.Delete(ctx, sbx); err != nil && !k8serrors.IsNotFound(err) {
				telemetry.RecordReaperAction("delete_ephemeral", "error")
				return err
			}
			telemetry.RecordReaperAction("delete_ephemeral", "ok")
			return nil
		}
		patch := client.MergeFrom(sbx.DeepCopy())
		sbx.Spec.Suspend = true
		if sbx.Annotations == nil {
			sbx.Annotations = make(map[string]string)
		}
		sbx.Annotations[retainedForDebugAnnotation] = queryTrue
		sbx.Annotations[retainedUntilAnnotation] = retainUntil.UTC().Format(time.RFC3339)
		if err := c.Patch(ctx, sbx, patch); err != nil {
			if k8serrors.IsNotFound(err) {
				return nil
			}
			telemetry.RecordReaperAction("suspend", "error")
			return err
		}
		telemetry.RecordReaperAction("suspend", "ok")
		return nil
	})
}

// HarnessReader provides read and snapshot operations for harnesses during task dispatch.
type HarnessReader interface {
	GetHarness(ctx context.Context, id string) (*store.Harness, error)
	RecordExecutionHarness(ctx context.Context, executionID, harnessID, harnessImage string) error
}

const (
	statusTestTamperingDetected = "TestTamperingDetected"
	statusBudgetExceeded        = "BudgetExceeded"
)

// AgentMemoryStore persists and retrieves agent-scoped memories within a tenant namespace.
type AgentMemoryStore interface {
	ListAgentMemories(ctx context.Context, agentID, namespace, workspaceName string, limit int) ([]store.AgentMemory, error)
	UpsertAgentMemories(ctx context.Context, agentID, namespace, workspaceName, taskID, execID string, memories []store.AgentMemoryInput) error
}

// ThreadHistoryStore loads recent completed turns for multi-turn thread continuity.
type ThreadHistoryStore interface {
	ListRecentCompletedThreadTurns(ctx context.Context, threadID, excludeTaskID string, limit int) ([]store.ThreadTurn, error)
}

// ConnectorCapabilityLifecycle manages connector gateway capability tokens and static binding lookups.
type ConnectorCapabilityLifecycle interface {
	ListConnectors(ctx context.Context, namespace string) ([]connectors.Connector, error)
	ListBindings(ctx context.Context, namespace, targetType, targetID string) ([]connectors.Binding, error)
	IssueCapability(ctx context.Context, in connectors.IssueCapabilityInput) (string, *connectors.Capability, error)
	ActivateCapability(ctx context.Context, tokenHash []byte, sandboxUID string) error
	RevokeCapability(ctx context.Context, tokenHash []byte) error
	RevokeSandboxCapabilities(ctx context.Context, namespace, sandboxName, creationID string) error
	SweepExpiredCapabilities(ctx context.Context) (int64, error)
	SweepExpiredMCPSessions(ctx context.Context) (int64, error)
}

const (
	defaultConnectorGatewayURL = "http://buddy-connector-gateway.buddy-sandboxes-system.svc:8080"
	connectorGatewayURLEnv     = controlplane.EnvConnectorGatewayURL
)

func connectorGatewayURL() string {
	return controlplane.LoadFromEnv().ConnectorGatewayURL
}

func executionConnectorExpiry(plan agents.RunPlan) time.Time {
	timeoutSec := plan.TimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = 600
	}
	verifySec := plan.VerificationTimeoutSeconds
	if verifySec < 0 {
		verifySec = 0
	}
	return time.Now().Add(time.Duration(timeoutSec+verifySec+1800) * time.Second)
}

func revokeConnectorCapabilityDetached(
	ctx context.Context,
	cs ConnectorCapabilityLifecycle,
	tokenHash []byte,
	namespace, sandboxName string,
) {
	if cs == nil || len(tokenHash) == 0 {
		return
	}
	revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseOperationTimeout)
	defer cancel()
	if err := cs.RevokeCapability(revokeCtx, tokenHash); err != nil {
		slog.Warn("failed to revoke connector capability",
			"namespace", namespace,
			"sandbox", sandboxName,
			"error", err,
		)
	}
}

func revokeSandboxConnectorCapabilitiesDetached(
	ctx context.Context,
	cs ConnectorCapabilityLifecycle,
	namespace, sandboxName, creationID string,
) {
	if cs == nil || namespace == "" || sandboxName == "" {
		return
	}
	revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseOperationTimeout)
	defer cancel()
	if err := cs.RevokeSandboxCapabilities(revokeCtx, namespace, sandboxName, creationID); err != nil {
		slog.Warn("failed to revoke sandbox connector capabilities",
			"namespace", namespace,
			"sandbox", sandboxName,
			"creationID", creationID,
			"error", err,
		)
	}
}

func revokePlatformMCPCapabilityDetached(
	ctx context.Context,
	ps PlatformMCPCapabilityLifecycle,
	tokenHash []byte,
	namespace, sandboxName string,
) {
	if ps == nil || len(tokenHash) == 0 {
		return
	}
	revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseOperationTimeout)
	defer cancel()
	if err := ps.RevokePlatformMCPCapability(revokeCtx, tokenHash); err != nil {
		slog.Warn("failed to revoke platform mcp capability",
			"namespace", namespace,
			"sandbox", sandboxName,
			"error", err,
		)
	}
}

func revokeSandboxPlatformMCPCapabilitiesDetached(
	ctx context.Context,
	ps PlatformMCPCapabilityLifecycle,
	namespace, sandboxName, creationID string,
) {
	if ps == nil || namespace == "" || sandboxName == "" {
		return
	}
	revokeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseOperationTimeout)
	defer cancel()
	if err := ps.RevokeSandboxPlatformMCPCapabilities(revokeCtx, namespace, sandboxName, creationID); err != nil {
		slog.Warn("failed to revoke sandbox platform mcp capabilities",
			"namespace", namespace,
			"sandbox", sandboxName,
			"creationID", creationID,
			"error", err,
		)
	}
}

type resolvedConnectorBindings struct {
	connectorIDs []string
	slugs        []string
	catalogSlugs []string
	entries      []ConnectorIndexEntry
	digest       string
}

func computeAutoLazyMCP(conns []connectors.Connector, boundConnIDs map[string]struct{}) bool {
	total := 0
	for _, c := range conns {
		if !c.Enabled || c.Kind != connectors.KindMCP {
			continue
		}
		if _, ok := boundConnIDs[c.ID]; !ok {
			continue
		}
		mode := c.ToolLoadingMode
		if mode == "" {
			mode = connectors.ToolLoadingModeAuto
		}
		if mode != connectors.ToolLoadingModeAuto {
			continue
		}
		if c.ToolsDiscoveredAt == nil {
			return true
		}
		total += c.ToolsCount
	}
	return total > connectors.DefaultLazyMCPToolThreshold
}

func resolveMCPLazyMode(kind, toolLoadingMode string, autoUseLazy bool) (bool, string) {
	if kind != connectors.KindMCP {
		return false, ""
	}
	mode := toolLoadingMode
	if mode == "" {
		mode = connectors.ToolLoadingModeAuto
	}
	var isLazy bool
	switch mode {
	case connectors.ToolLoadingModeLazy:
		isLazy = true
	case connectors.ToolLoadingModeDirect:
		isLazy = false
	default:
		isLazy = autoUseLazy
	}
	if isLazy {
		return true, "|lazy"
	}
	return false, "|direct"
}

func computeConnectorsDigest(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	sorted := make([]string, len(parts))
	copy(sorted, parts)
	slices.Sort(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, "\n")))
	return hex.EncodeToString(sum[:])
}

type connectorBindingsCacheKey struct{}

type connectorBindingsCacheEntry struct {
	resolved resolvedConnectorBindings
}

type connectorBindingsCache struct {
	mu      sync.Mutex
	entries map[string]connectorBindingsCacheEntry
}

func withConnectorBindingsCache(ctx context.Context) context.Context {
	if _, ok := ctx.Value(connectorBindingsCacheKey{}).(*connectorBindingsCache); ok {
		return ctx
	}
	return context.WithValue(ctx, connectorBindingsCacheKey{}, &connectorBindingsCache{
		entries: make(map[string]connectorBindingsCacheEntry),
	})
}

func connectorBindingsCacheLookupKey(namespace, agentID, taskID, threadID, sandboxName string) string {
	return strings.TrimSpace(namespace) + "\x00" +
		strings.TrimSpace(agentID) + "\x00" +
		strings.TrimSpace(taskID) + "\x00" +
		strings.TrimSpace(threadID) + "\x00" +
		strings.TrimSpace(sandboxName)
}

func (d *TaskDispatcher) resolveConnectorBindings(
	ctx context.Context,
	namespace, agentID, taskID, threadID, sandboxName string,
) (resolvedConnectorBindings, error) {
	d.mu.Lock()
	cs := d.connectorStore
	d.mu.Unlock()
	if cs == nil || strings.TrimSpace(namespace) == "" {
		return resolvedConnectorBindings{}, nil
	}

	var cache *connectorBindingsCache
	var cacheKey string
	if c, ok := ctx.Value(connectorBindingsCacheKey{}).(*connectorBindingsCache); ok && c != nil {
		cache = c
		cacheKey = connectorBindingsCacheLookupKey(namespace, agentID, taskID, threadID, sandboxName)
		cache.mu.Lock()
		if entry, hit := cache.entries[cacheKey]; hit {
			cache.mu.Unlock()
			return entry.resolved, nil
		}
		cache.mu.Unlock()
	}

	targets := []struct {
		targetType string
		targetID   string
	}{
		{connectors.TargetTask, strings.TrimSpace(taskID)},
		{connectors.TargetSandbox, strings.TrimSpace(sandboxName)},
		{connectors.TargetThread, strings.TrimSpace(threadID)},
		{connectors.TargetAgent, strings.TrimSpace(agentID)},
	}
	boundConnIDs := make(map[string]struct{})
	for _, t := range targets {
		if t.targetID == "" {
			continue
		}
		bindings, err := cs.ListBindings(ctx, namespace, t.targetType, t.targetID)
		if err != nil {
			return resolvedConnectorBindings{}, fmt.Errorf("list connector bindings for %s %s: %w", t.targetType, t.targetID, err)
		}
		for _, b := range bindings {
			if b.Enabled && b.ConnectorID != "" {
				boundConnIDs[b.ConnectorID] = struct{}{}
			}
		}
	}
	if len(boundConnIDs) == 0 {
		if cache != nil {
			cache.mu.Lock()
			cache.entries[cacheKey] = connectorBindingsCacheEntry{}
			cache.mu.Unlock()
		}
		return resolvedConnectorBindings{}, nil
	}

	conns, err := cs.ListConnectors(ctx, namespace)
	if err != nil {
		return resolvedConnectorBindings{}, fmt.Errorf("list connectors for namespace %s: %w", namespace, err)
	}
	credsByID := make(map[string]connectors.Credential)
	if cl, ok := cs.(interface {
		ListCredentials(ctx context.Context, namespace string) ([]connectors.Credential, error)
	}); ok {
		if creds, cErr := cl.ListCredentials(ctx, namespace); cErr == nil {
			for _, cr := range creds {
				credsByID[cr.ID] = cr
			}
		} else {
			slog.Warn("failed to list connector credentials for bindings digest",
				"namespace", namespace,
				"err", cErr,
			)
		}
	}
	autoUseLazy := computeAutoLazyMCP(conns, boundConnIDs)

	var ids []string
	var slugs []string
	var catalogSlugs []string
	var digestParts []string
	seenCatalog := make(map[string]struct{})
	var entries []ConnectorIndexEntry
	baseURL := connectorGatewayURL()
	for _, c := range conns {
		if !c.Enabled {
			continue
		}
		if _, ok := boundConnIDs[c.ID]; ok {
			ids = append(ids, c.ID)
			slugs = append(slugs, c.Slug)
			authType := ""
			oauthStatus := ""
			if cr, ok := credsByID[c.CredentialID]; ok {
				authType = cr.AuthType
				oauthStatus = cr.OAuthStatus
			}
			kind := c.Kind
			if kind == "" {
				kind = connectors.KindHTTP
			}
			isLazy, loadingPart := resolveMCPLazyMode(kind, c.ToolLoadingMode, autoUseLazy)
			digestParts = append(digestParts, c.Slug+"|"+c.Kind+"|"+authType+"|"+oauthStatus+loadingPart)
			if catSlug := strings.TrimSpace(c.CatalogSlug); catSlug != "" {
				if _, exists := seenCatalog[catSlug]; !exists {
					seenCatalog[catSlug] = struct{}{}
					catalogSlugs = append(catalogSlugs, catSlug)
				}
			}
			proxyURL := baseURL + "/c/" + c.Slug
			switch kind {
			case connectors.KindMCP:
				proxyURL = baseURL + "/mcp/" + c.Slug
			case connectors.KindGit:
				proxyURL = baseURL + "/git/" + c.Slug
			}
			entries = append(entries, ConnectorIndexEntry{
				Slug:        c.Slug,
				DisplayName: c.DisplayName,
				Description: c.Description,
				Kind:        kind,
				ProxyURL:    proxyURL,
				Lazy:        isLazy,
			})
		}
	}
	slices.Sort(ids)
	slices.Sort(slugs)
	slices.Sort(catalogSlugs)
	slices.SortFunc(entries, func(a, b ConnectorIndexEntry) int {
		return strings.Compare(a.Slug, b.Slug)
	})
	result := resolvedConnectorBindings{
		connectorIDs: ids,
		slugs:        slugs,
		catalogSlugs: catalogSlugs,
		entries:      entries,
		digest:       computeConnectorsDigest(digestParts),
	}
	if cache != nil {
		cache.mu.Lock()
		cache.entries[cacheKey] = connectorBindingsCacheEntry{resolved: result}
		cache.mu.Unlock()
	}
	return result, nil
}

func (d *TaskDispatcher) issueConnectorCapabilityForSandbox(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan *agents.RunPlan,
	sbx *sandboxesv1alpha1.Sandbox,
	creationID string,
) ([]byte, error) {
	d.mu.Lock()
	cs := d.connectorStore
	d.mu.Unlock()
	if cs == nil || task == nil || exec == nil || sbx == nil {
		return nil, nil
	}
	agentID := ""
	if task.AgentID != nil {
		agentID = strings.TrimSpace(*task.AgentID)
	}
	if agentID == "" && profile != nil {
		agentID = profile.ID
	}
	if plan != nil {
		plan.AgentID = agentID
		plan.BoundConnectorSlugs = nil
	}
	threadID := ""
	if task.ThreadID != nil {
		threadID = strings.TrimSpace(*task.ThreadID)
	}
	resolved, err := d.resolveConnectorBindings(ctx, task.Namespace, agentID, task.ID, threadID, sbx.Name)
	if err != nil {
		return nil, fmt.Errorf("resolve connector bindings: %w", err)
	}
	if plan != nil && len(resolved.slugs) > 0 {
		plan.BoundConnectorSlugs = slices.Clone(resolved.slugs)
	}
	if len(resolved.connectorIDs) == 0 {
		return nil, nil
	}

	if sbx.Annotations == nil {
		sbx.Annotations = make(map[string]string)
	}
	sbx.Annotations[sandboxCreationIDAnnotation] = creationID
	sbx.Spec.Network.AllowAPIBroker = true

	rawToken, capRow, err := cs.IssueCapability(ctx, connectors.IssueCapabilityInput{
		Namespace:    task.Namespace,
		SandboxName:  sbx.Name,
		CreationID:   creationID,
		TaskID:       task.ID,
		ExecutionID:  exec.ID,
		AgentID:      agentID,
		ThreadID:     threadID,
		ConnectorIDs: resolved.connectorIDs,
		ExpiresAt:    executionConnectorExpiry(*plan),
	})
	if err != nil {
		return nil, fmt.Errorf("issue connector capability: %w", err)
	}
	env := map[string]string{
		"BUDDY_BROKER_URL":      connectorGatewayURL(),
		"BUDDY_BROKER_TOKEN":    rawToken,
		"BUDDY_CONNECTOR_SLUGS": strings.Join(resolved.slugs, ","),
	}
	if err := plan.SetProviderEnv(env); err != nil {
		revokeConnectorCapabilityDetached(ctx, cs, capRow.TokenHash, task.Namespace, sbx.Name)
		return nil, fmt.Errorf("set connector env: %w", err)
	}
	return capRow.TokenHash, nil
}

func (d *TaskDispatcher) issuePlatformMCPCapabilityForSandbox(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan *agents.RunPlan,
	sbx *sandboxesv1alpha1.Sandbox,
	creationID string,
) ([]byte, error) {
	ps := d.getPlatformMCPStore()
	mcpURL := d.getPlatformMCPURL()
	if ps == nil || mcpURL == "" || task == nil || exec == nil || sbx == nil || plan == nil {
		return nil, nil
	}
	userID := strings.TrimSpace(task.UserID)
	if userID == "" {
		return nil, nil
	}
	agentID := ""
	if task.AgentID != nil {
		agentID = strings.TrimSpace(*task.AgentID)
	}
	if agentID == "" && profile != nil {
		agentID = strings.TrimSpace(profile.ID)
	}
	threadID := ""
	if task.ThreadID != nil {
		threadID = strings.TrimSpace(*task.ThreadID)
	}
	parentScheduleID := ""
	if task.ScheduleID != nil {
		parentScheduleID = strings.TrimSpace(*task.ScheduleID)
	}

	if sbx.UID != "" {
		if !sbx.Spec.Network.AllowAPIBroker {
			slog.Warn("skipping platform mcp capability for existing sandbox without AllowAPIBroker",
				"namespace", sbx.Namespace,
				"sandbox", sbx.Name,
				"taskID", task.ID,
				"executionID", exec.ID,
			)
			return nil, nil
		}
	} else {
		sbx.Spec.Network.AllowAPIBroker = true
	}

	if sbx.Annotations == nil {
		sbx.Annotations = make(map[string]string)
	}
	sbx.Annotations[sandboxCreationIDAnnotation] = creationID

	scopes := []string{
		store.PlatformMCPScopeConnectorsRead,
		store.PlatformMCPScopeSchedulesRead,
	}
	if strings.TrimSpace(agentID) != "" {
		scopes = append(scopes, store.PlatformMCPScopeMemoriesRead)
	}
	maxMutations := 0
	maxMemoryMutations := 0
	// Grant schedule and memory write tools only to interactive agent-scoped runs (never to
	// schedule-triggered runs, to prevent recursive self-scheduling or unattended memory rewrites).
	if parentScheduleID == "" && strings.TrimSpace(agentID) != "" {
		scopes = append(scopes, store.PlatformMCPScopeSchedulesWrite, store.PlatformMCPScopeMemoriesWrite)
		maxMutations = 10
		maxMemoryMutations = 25
	}

	rawToken, capRow, err := ps.IssuePlatformMCPCapability(ctx, store.IssuePlatformMCPCapabilityInput{
		Namespace:          task.Namespace,
		UserID:             userID,
		ExecutionID:        exec.ID,
		TaskID:             task.ID,
		AgentID:            agentID,
		ThreadID:           threadID,
		WorkspaceName:      task.WorkspaceName,
		ParentScheduleID:   parentScheduleID,
		SandboxName:        sbx.Name,
		CreationID:         creationID,
		Scopes:             scopes,
		MaxMutations:       maxMutations,
		MaxMemoryMutations: maxMemoryMutations,
		ExpiresAt:          executionConnectorExpiry(*plan),
	})
	if err != nil {
		return nil, fmt.Errorf("issue platform mcp capability: %w", err)
	}
	env := map[string]string{
		"BUDDY_PLATFORM_MCP_URL":   mcpURL,
		"BUDDY_PLATFORM_MCP_TOKEN": rawToken,
	}
	if err := plan.SetProviderEnv(env); err != nil {
		revokePlatformMCPCapabilityDetached(ctx, ps, capRow.TokenHash, task.Namespace, sbx.Name)
		return nil, fmt.Errorf("set platform mcp env: %w", err)
	}
	return capRow.TokenHash, nil
}

// TaskDispatcher manages worker claiming, heartbeat updates, execution dispatching,
// and orphan sweeping.
type TaskDispatcher struct {
	store                     TaskStore
	harnesses                 HarnessReader
	customHarnesses           CustomHarnessConfig
	client                    client.Client
	kubeClient                kubernetes.Interface
	executor                  RemoteStreamExecutor
	runnerCAInitOnce          sync.Once
	runnerCA                  *RunnerCA
	runnerCAErr               error
	controlCache              runnerControlCache
	workerID                  string
	runnerFunc                TaskRunnerFunc
	providerCredentials       credentials.ProviderCredentialPolicy
	brokerCapabilities        credentials.ProviderCapabilityLifecycle
	connectorStore            ConnectorCapabilityLifecycle
	platformMCPStore          PlatformMCPCapabilityLifecycle
	platformMCPURL            string
	platformInstructionsStore platformInstructionsStore
	pluginCache               plugins.ArchiveCache
	catalogStore              ConnectorCatalogStore
	pollInterval              time.Duration
	sweepInterval             time.Duration
	orphanTimeout             time.Duration
	budgetCleanupTimeout      time.Duration
	stopCh                    chan struct{}
	wg                        sync.WaitGroup
	mu                        sync.Mutex
	running                   bool
	workerSem                 chan struct{}
	activeCancels             map[string]activeCancelEntry
	detachDone                map[string]chan struct{}
	nextCancelToken           uint64
	activity                  *SandboxActivityTracker
	inputs                    *execInputRouter
	inputNotifier             *store.InputNotifier
	inputPollInterval         time.Duration
	inputWaitWarmTimeout      time.Duration
	baseCtx                   context.Context
	parsedSkillsMu            sync.Mutex
	parsedSkillsCache         map[string]cachedParsedSkills
	parsedSkillsOrder         []string
}

const maxParsedSkillsCacheEntries = 64

type cachedParsedSkills struct {
	skillsMeta   []plugins.SkillMetadata
	filesBySkill map[string][]plugins.SkillFile
}

func (d *TaskDispatcher) getParsedCatalogSkills(key string) (cachedParsedSkills, bool) {
	if key == "" {
		return cachedParsedSkills{}, false
	}
	d.parsedSkillsMu.Lock()
	defer d.parsedSkillsMu.Unlock()
	if d.parsedSkillsCache == nil {
		return cachedParsedSkills{}, false
	}
	val, ok := d.parsedSkillsCache[key]
	return val, ok
}

func (d *TaskDispatcher) putParsedCatalogSkills(key string, val cachedParsedSkills) {
	if key == "" {
		return
	}
	d.parsedSkillsMu.Lock()
	defer d.parsedSkillsMu.Unlock()
	if d.parsedSkillsCache == nil {
		d.parsedSkillsCache = make(map[string]cachedParsedSkills, maxParsedSkillsCacheEntries)
	}
	if _, exists := d.parsedSkillsCache[key]; exists {
		d.parsedSkillsCache[key] = val
		return
	}
	if len(d.parsedSkillsOrder) >= maxParsedSkillsCacheEntries {
		oldest := d.parsedSkillsOrder[0]
		d.parsedSkillsOrder = d.parsedSkillsOrder[1:]
		delete(d.parsedSkillsCache, oldest)
	}
	d.parsedSkillsCache[key] = val
	d.parsedSkillsOrder = append(d.parsedSkillsOrder, key)
}

type activeCancelEntry struct {
	cancel context.CancelCauseFunc
	token  uint64
}

type resumeSpec struct {
	sessionID string
	prompt    string
}

var (
	errTaskCancelled  = errors.New("task was cancelled")
	errBudgetExceeded = errors.New("task budget exceeded")
)

type budgetExceededError struct {
	reason string
}

func (e *budgetExceededError) Error() string {
	if e.reason != "" {
		return e.reason
	}
	return errBudgetExceeded.Error()
}

func (e *budgetExceededError) Unwrap() error {
	return errBudgetExceeded
}

// NewTaskDispatcher creates a new TaskDispatcher instance.
func NewTaskDispatcher(taskStore TaskStore, k8sClient client.Client, executor RemoteStreamExecutor, workerID string) *TaskDispatcher {
	if workerID == "" {
		workerID = generateID("worker")
	}
	return &TaskDispatcher{
		store:         taskStore,
		client:        k8sClient,
		executor:      executor,
		workerID:      workerID,
		pollInterval:  1 * time.Second,
		sweepInterval: 15 * time.Second,
		orphanTimeout: 30 * time.Second,
		stopCh:        make(chan struct{}),
		workerSem:     make(chan struct{}, 10),
		activeCancels: make(map[string]activeCancelEntry),
		detachDone:    make(map[string]chan struct{}),
	}
}

// CancelTaskExecution cancels any active execution context for the specified task.
func (d *TaskDispatcher) CancelTaskExecution(taskID string) {
	d.mu.Lock()
	entry, ok := d.activeCancels[taskID]
	d.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel(errTaskCancelled)
	}
}

// BudgetExceedTaskExecution cancels any active execution context for the specified task due to budget exhaustion.
func (d *TaskDispatcher) BudgetExceedTaskExecution(taskID, reason string) {
	d.mu.Lock()
	entry, ok := d.activeCancels[taskID]
	d.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel(&budgetExceededError{reason: reason})
	}
}

// SetRunnerFunc sets a custom task execution function (used in unit tests).
func (d *TaskDispatcher) SetRunnerFunc(fn TaskRunnerFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.runnerFunc = fn
}

// SetCredentials sets the credential policy and capability lifecycle services.
func (d *TaskDispatcher) SetCredentials(creds credentials.ProviderCredentialPolicy, caps credentials.ProviderCapabilityLifecycle) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.providerCredentials = creds
	d.brokerCapabilities = caps
}

// SetConnectorStore sets the connector store used for binding resolution and capability lifecycle.
func (d *TaskDispatcher) SetConnectorStore(cs ConnectorCapabilityLifecycle) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.connectorStore = cs
}

func (d *TaskDispatcher) getConnectorStore() ConnectorCapabilityLifecycle {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.connectorStore
}

// SetPlatformMCPStore sets the Platform MCP capability store used for capability lifecycle management.
func (d *TaskDispatcher) SetPlatformMCPStore(ps PlatformMCPCapabilityLifecycle) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.platformMCPStore = ps
}

func (d *TaskDispatcher) getPlatformMCPStore() PlatformMCPCapabilityLifecycle {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.platformMCPStore
}

// SetPlatformMCPURL sets the internal Platform MCP endpoint URL injected into sandbox runners.
func (d *TaskDispatcher) SetPlatformMCPURL(u string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.platformMCPURL = strings.TrimSpace(u)
}

func (d *TaskDispatcher) getPlatformMCPURL() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.platformMCPURL
}

// SetPlatformInstructionsStore sets the store used to load admin-managed platform instructions.
func (d *TaskDispatcher) SetPlatformInstructionsStore(pis platformInstructionsStore) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.platformInstructionsStore = pis
}

func (d *TaskDispatcher) loadPlatformInstructions(ctx context.Context) string {
	d.mu.Lock()
	pis := d.platformInstructionsStore
	d.mu.Unlock()
	if pis == nil {
		return prompts.PlatformInstructions()
	}
	rec, err := pis.GetPlatformInstructions(ctx)
	if err != nil {
		slog.Warn("failed to load platform instructions override; using embedded default", "error", err)
		return prompts.PlatformInstructions()
	}
	if !rec.HasOverride || strings.TrimSpace(rec.Content) == "" {
		return prompts.PlatformInstructions()
	}
	return rec.Content
}

// SetHarnesses sets the harness reader used to resolve harnesses and record execution snapshots.
func (d *TaskDispatcher) SetHarnesses(harnesses HarnessReader) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.harnesses = harnesses
}

// SetCustomHarnesses configures custom harness enforcement and sandbox hardening settings.
func (d *TaskDispatcher) SetCustomHarnesses(cfg CustomHarnessConfig) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.customHarnesses = cfg
}

// SetInputNotifier attaches a dedicated LISTEN/NOTIFY listener managed by Start/Stop.
func (d *TaskDispatcher) SetInputNotifier(n *store.InputNotifier) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.inputNotifier = n
}

// HandleInputNotification delivers a committed input_response event to a locally owned stream.
func (d *TaskDispatcher) HandleInputNotification(msg store.InputNotification) {
	if d.inputs == nil || msg.ExecID == "" || !d.inputs.has(msg.ExecID) {
		return
	}
	expectedReqID := d.inputs.waitingReqID(msg.ExecID)
	if expectedReqID == "" {
		return
	}
	if msg.ReqID != "" && msg.ReqID != expectedReqID {
		return
	}
	lookup, ok := d.store.(executionInputEventLookup)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		ev  store.ExecutionEvent
		err error
	)
	if msg.EventSeq > 0 {
		ev, err = lookup.GetExecutionEventBySeq(ctx, msg.ExecID, msg.EventSeq)
	} else {
		ev, err = lookup.FindInputResponseEvent(ctx, msg.ExecID, expectedReqID)
	}
	if err != nil {
		return
	}
	d.deliverInputEvent(ctx, msg.ExecID, expectedReqID, ev)
}

// ReconcileWaitingInputs sweeps all locally owned waiting executions on listener reconnect.
func (d *TaskDispatcher) ReconcileWaitingInputs() {
	snapshot := d.inputs.waitingSnapshot()
	if len(snapshot) == 0 {
		return
	}
	for execID, reqID := range snapshot {
		d.reconcileWaitingInput(execID, reqID)
	}
}

func (d *TaskDispatcher) reconcileWaitingInput(execID, expectedReqID string) {
	if d.inputs == nil || execID == "" || expectedReqID == "" || !d.inputs.has(execID) {
		return
	}
	if d.inputs.waitingReqID(execID) != expectedReqID {
		return
	}
	lookup, ok := d.store.(executionInputEventLookup)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ev, err := lookup.FindInputResponseEvent(ctx, execID, expectedReqID)
	if err != nil {
		return
	}
	d.deliverInputEvent(ctx, execID, expectedReqID, ev)
}

func (d *TaskDispatcher) deliverInputEvent(ctx context.Context, execID, expectedReqID string, ev store.ExecutionEvent) {
	if ev.Type != drivers.EventInputResponse {
		return
	}
	var req executionInputRequest
	if err := json.Unmarshal(ev.Data, &req); err != nil {
		slog.Warn("failed to decode input_response event", "execution_id", execID, "seq", ev.Seq, "err", err)
		return
	}
	reqID := strings.TrimSpace(req.RequestID)
	if reqID == "" || reqID != expectedReqID {
		return
	}
	if d.inputs.waitingReqID(execID) != expectedReqID {
		return
	}
	frame := drivers.ControlFrame{
		Type:      drivers.ControlInputResponse,
		RequestID: reqID,
		Decision:  strings.TrimSpace(req.Decision),
		OptionID:  strings.TrimSpace(req.OptionID),
		Answers:   req.Answers,
		Message:   req.Message,
	}
	written, _ := d.inputs.sendOnce(execID, frame)
	if !written {
		return
	}
	if ownerStore, ok := d.store.(executionInputOwnerStore); ok && ev.Seq > 0 {
		if err := ownerStore.MarkExecutionInputDelivered(ctx, execID, ev.Seq); err != nil {
			slog.Warn("failed to mark input delivered", "execution_id", execID, "seq", ev.Seq, "err", err)
		}
	}
}

// Start begins the dispatcher worker and sweeper loops.
func (d *TaskDispatcher) Start(ctx context.Context) {
	d.mu.Lock()
	if d.running {
		d.mu.Unlock()
		return
	}
	d.running = true
	d.baseCtx = ctx
	notifier := d.inputNotifier
	d.mu.Unlock()

	if notifier != nil {
		notifier.Start(ctx)
	}
	d.wg.Add(2)
	go d.claimLoop(ctx)
	go d.sweeperLoop(ctx)
}

// Stop gracefully terminates the dispatcher loops.
func (d *TaskDispatcher) Stop(ctx context.Context) error {
	d.mu.Lock()
	if !d.running {
		d.mu.Unlock()
		return nil
	}
	d.running = false
	close(d.stopCh)
	notifier := d.inputNotifier
	d.mu.Unlock()

	var notifyErr error
	if notifier != nil {
		notifyErr = notifier.Stop(ctx)
	}

	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return notifyErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *TaskDispatcher) claimLoop(ctx context.Context) {
	defer d.wg.Done()
	ticker := time.NewTicker(d.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-d.stopCh:
			return
		case <-ticker.C:
			d.pollAndDispatch(ctx)
		}
	}
}

func (d *TaskDispatcher) pollAndDispatch(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.stopCh:
			return
		case d.workerSem <- struct{}{}:
		}

		exec, err := d.store.ClaimNextExecution(ctx, d.workerID)
		if err != nil || exec == nil {
			<-d.workerSem
			return
		}

		d.wg.Add(1)
		go func(e *store.Execution) {
			defer func() {
				<-d.workerSem
				d.wg.Done()
			}()
			d.runExecution(ctx, e)
		}(exec)
	}
}

type executionEventPruner interface {
	PruneExecutionEvents(ctx context.Context, retention time.Duration, batchLimit int) (int64, error)
}

const (
	executionEventRetention   = 14 * 24 * time.Hour
	executionEventPruneBatch  = 10000
	executionEventPrunePeriod = time.Hour
)

func (d *TaskDispatcher) sweeperLoop(ctx context.Context) {
	defer d.wg.Done()
	ticker := time.NewTicker(d.sweepInterval)
	defer ticker.Stop()

	var lastEventPrune time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.stopCh:
			return
		case <-ticker.C:
			orphans, _ := d.store.ReapOrphanExecutions(ctx, d.orphanTimeout)
			for _, orphan := range orphans {
				d.cleanupOrphanSandbox(ctx, orphan)
			}
			d.sweepIdleSandboxes(ctx)
			d.sweepExecutionSandboxes(ctx)
			d.sweepWarmThreads(ctx)
			d.sweepSchedules(ctx)
			d.sweepConnectorCapabilities(ctx)
			d.sweepPlatformMCPCapabilities(ctx)
			if lastEventPrune.IsZero() || time.Since(lastEventPrune) >= executionEventPrunePeriod {
				d.sweepExecutionEvents(ctx)
				lastEventPrune = time.Now()
			}
		}
	}
}

func (d *TaskDispatcher) sweepExecutionEvents(ctx context.Context) {
	pruner, ok := d.store.(executionEventPruner)
	if !ok {
		return
	}
	pruned, err := pruner.PruneExecutionEvents(ctx, executionEventRetention, executionEventPruneBatch)
	if err != nil {
		slog.Warn("failed to prune execution events", "error", err)
		return
	}
	if pruned > 0 {
		slog.Info("pruned expired execution events", "deleted", pruned)
	}
}

func (d *TaskDispatcher) sweepPlatformMCPCapabilities(ctx context.Context) {
	ps := d.getPlatformMCPStore()
	if ps == nil {
		return
	}
	if _, err := ps.SweepExpiredPlatformMCPCapabilities(ctx); err != nil {
		slog.Warn("failed to sweep expired platform mcp capabilities", "error", err)
	}
}

func (d *TaskDispatcher) sweepConnectorCapabilities(ctx context.Context) {
	d.mu.Lock()
	cs := d.connectorStore
	d.mu.Unlock()
	if cs == nil {
		return
	}
	if _, err := cs.SweepExpiredCapabilities(ctx); err != nil {
		slog.Warn("failed to sweep expired connector capabilities", "error", err)
	}
	if _, err := cs.SweepExpiredMCPSessions(ctx); err != nil {
		slog.Warn("failed to sweep expired mcp sessions", "error", err)
	}
	if sweeper, ok := cs.(interface {
		SweepExpiredOAuthStates(context.Context) (int64, error)
	}); ok {
		if _, err := sweeper.SweepExpiredOAuthStates(ctx); err != nil {
			slog.Warn("failed to sweep expired oauth states", "error", err)
		}
	}
}

func isTerminalExecutionStatus(status string) bool {
	switch status {
	case statusSucceeded, statusFailed, statusCancelled, statusTestTamperingDetected, statusBudgetExceeded:
		return true
	default:
		return false
	}
}

// sweepExecutionSandboxes deletes execution sandboxes whose retained-until debug window
// has expired and reconciles any still-running sbx-exec-* sandboxes whose execution row
// is already terminal past a short grace window.
func (d *TaskDispatcher) sweepExecutionSandboxes(ctx context.Context) {
	if d.client == nil {
		return
	}
	var list sandboxesv1alpha1.SandboxList
	if err := d.client.List(ctx, &list, client.HasLabels{"sandboxes.buddy.io/task-id"}); err != nil {
		slog.Warn("execution sandbox sweep list failed", "error", err)
		return
	}
	now := time.Now().UTC()
	for i := range list.Items {
		sbx := &list.Items[i]
		if raw := strings.TrimSpace(sbx.Annotations[retainedUntilAnnotation]); raw != "" {
			if retainUntil, err := time.Parse(time.RFC3339, raw); err == nil && !retainUntil.After(now) {
				if err := d.client.Delete(ctx, sbx); err != nil && !k8serrors.IsNotFound(err) {
					slog.Warn("failed to delete expired retained execution sandbox",
						"namespace", sbx.Namespace,
						"sandbox", sbx.Name,
						"error", err,
					)
				}
				continue
			}
		}
		if sbx.Spec.Suspend || d.store == nil {
			continue
		}
		execID := strings.TrimSpace(sbx.Labels["sandboxes.buddy.io/execution-id"])
		if execID == "" {
			continue
		}
		exec, err := d.store.GetExecution(ctx, execID)
		if err != nil || exec == nil {
			continue
		}
		if !isTerminalExecutionStatus(exec.Status) || exec.CompletedAt == nil {
			continue
		}
		if now.Sub(*exec.CompletedAt) < executionSandboxGracePeriod {
			continue
		}
		if d.brokerCapabilities != nil {
			if revokeErr := d.brokerCapabilities.RevokeSandbox(ctx, sbx.Namespace, sbx.Name, cleanResourceID(execID)); revokeErr != nil {
				slog.Warn("failed to revoke broker capability for leaked execution sandbox",
					"executionId", execID,
					"namespace", sbx.Namespace,
					"sandbox", sbx.Name,
					"error", revokeErr,
				)
			}
		}
		revokeSandboxConnectorCapabilitiesDetached(ctx, d.getConnectorStore(), sbx.Namespace, sbx.Name, cleanResourceID(execID))
		revokeSandboxPlatformMCPCapabilitiesDetached(ctx, d.getPlatformMCPStore(), sbx.Namespace, sbx.Name, cleanResourceID(execID))
		if exec.Status == statusSucceeded || exec.Status == statusBudgetExceeded {
			if err := d.client.Delete(ctx, sbx); err != nil && !k8serrors.IsNotFound(err) {
				telemetry.RecordReaperAction("delete", "error")
				slog.Warn("failed to delete leaked terminal execution sandbox",
					"executionId", execID,
					"status", exec.Status,
					"namespace", sbx.Namespace,
					"sandbox", sbx.Name,
					"error", err,
				)
			} else {
				telemetry.RecordReaperAction("delete", "ok")
			}
			continue
		}
		if err := suspendSandboxForDebug(ctx, d.client, sbx.Namespace, sbx.Name, now.Add(retainedForDebugDuration)); err != nil {
			slog.Warn("failed to suspend leaked terminal execution sandbox",
				"executionId", execID,
				"namespace", sbx.Namespace,
				"sandbox", sbx.Name,
				"error", err,
			)
		}
	}
}

type scheduleDispatcherStore interface {
	ClaimDuePreWakeSchedules(ctx context.Context, now time.Time, limit int) ([]store.PreWakeCandidate, error)
	ClaimDueTriggerSchedules(ctx context.Context, now time.Time, limit int) ([]store.ScheduleTriggerResult, error)
}

func (d *TaskDispatcher) sweepSchedules(ctx context.Context) {
	ss, ok := d.store.(scheduleDispatcherStore)
	if !ok {
		return
	}
	now := time.Now().UTC()
	candidates, err := ss.ClaimDuePreWakeSchedules(ctx, now, 50)
	if err != nil {
		slog.Warn("schedule pre-wake pass failed", "error", err)
	} else {
		for _, c := range candidates {
			if c.WarmSandboxName == "" || d.client == nil {
				continue
			}
			go func(ns, sbxName, schedID string) {
				wakeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				if wakeErr := preWakeSandbox(wakeCtx, d.client, ns, sbxName); wakeErr != nil {
					slog.Warn("schedule pre-wake sandbox failed", "scheduleId", schedID, "namespace", ns, "sandbox", sbxName, "error", wakeErr)
				}
			}(c.Namespace, c.WarmSandboxName, c.ScheduleID)
		}
	}

	results, err := ss.ClaimDueTriggerSchedules(ctx, now, 50)
	if err != nil {
		slog.Warn("schedule trigger pass failed", "error", err)
		return
	}
	for _, res := range results {
		for _, tid := range res.CancelledTaskIDs {
			d.CancelTaskExecution(tid)
		}
	}
}

func (d *TaskDispatcher) cleanupOrphanSandbox(ctx context.Context, orphan store.Execution) {
	sbxName := ""
	if orphan.SandboxName != nil {
		sbxName = *orphan.SandboxName
	}
	if sbxName == "" && orphan.ThreadID != nil && *orphan.ThreadID != "" {
		if ws, ok := d.store.(warmThreadStore); ok {
			if th, err := ws.GetThread(ctx, *orphan.ThreadID); err == nil && th != nil {
				sbxName = th.WarmSandboxName
			}
		}
	}

	sandboxDeleted := true
	if d.client != nil {
		if sbxName != "" {
			_ = d.client.Delete(ctx, &sandboxesv1alpha1.Sandbox{
				ObjectMeta: metav1.ObjectMeta{
					Namespace: orphan.Namespace,
					Name:      sbxName,
				},
			})
			if d.brokerCapabilities != nil {
				_ = d.brokerCapabilities.RevokeSandbox(ctx, orphan.Namespace, sbxName, cleanResourceID(orphan.ID))
			}
			revokeSandboxConnectorCapabilitiesDetached(ctx, d.getConnectorStore(), orphan.Namespace, sbxName, cleanResourceID(orphan.ID))
			revokeSandboxPlatformMCPCapabilitiesDetached(ctx, d.getPlatformMCPStore(), orphan.Namespace, sbxName, cleanResourceID(orphan.ID))
			if err := d.waitForSandboxDeleted(ctx, orphan.Namespace, sbxName); err != nil {
				sandboxDeleted = false
			}
		}
		if orphan.LeaseName != nil && *orphan.LeaseName != "" {
			lease := &sandboxesv1alpha1.SandboxLease{}
			if err := d.client.Get(ctx, client.ObjectKey{Namespace: orphan.Namespace, Name: *orphan.LeaseName}, lease); err == nil {
				patch := client.MergeFrom(lease.DeepCopy())
				lease.Spec.Released = true
				_ = d.client.Patch(ctx, lease, patch)
			}
		}
	}

	if sandboxDeleted && orphan.ThreadID != nil && *orphan.ThreadID != "" {
		if ws, ok := d.store.(warmThreadStore); ok {
			_ = ws.CompleteThreadSuspend(ctx, *orphan.ThreadID, false)
		}
	}
}

// ResumeDetachedExecution wakes a parked execution's sandbox (when needed) and dispatches a
// continuation turn using the persisted session ID and user-input continuation prompt.
func (d *TaskDispatcher) ResumeDetachedExecution(
	_ context.Context,
	exec *store.Execution,
	task *store.Task,
	sessionID, prompt string,
) error {
	if exec == nil || task == nil {
		return errors.New("execution and task are required for cold resume")
	}
	if d.store == nil {
		return errors.New("task store is not configured")
	}
	d.mu.Lock()
	baseCtx := d.baseCtx
	d.mu.Unlock()
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	execCopy := *exec
	spec := &resumeSpec{sessionID: sessionID, prompt: prompt}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		// Wait for any unwinding detached goroutine for this execution to release its runner first.
		d.mu.Lock()
		waitCh := d.detachDone[execCopy.ID]
		d.mu.Unlock()
		if waitCh != nil {
			select {
			case <-waitCh:
			case <-baseCtx.Done():
			}
		}
		if is, ok := d.store.(executionInputStore); ok {
			raw, _ := json.Marshal(map[string]string{"phase": "waking", "message": "Waking sandbox..."})
			_, _ = is.AppendExecutionEvent(context.Background(), execCopy.ID, store.ExecutionEvent{
				Type: eventTypeStatus,
				Data: raw,
				TS:   time.Now().UTC(),
			})
		}
		select {
		case d.workerSem <- struct{}{}:
			defer func() { <-d.workerSem }()
		case <-baseCtx.Done():
			exitCode := 1
			saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer saveCancel()
			_, _ = d.store.CompleteExecution(saveCtx, execCopy.ID, store.ExecutionResult{
				Status:       statusFailed,
				ExitCode:     &exitCode,
				ErrorMessage: "dispatcher shutting down before resume could start",
			}, "")
			return
		}
		if d.client != nil && execCopy.SandboxName != nil && *execCopy.SandboxName != "" {
			if _, err := wakeSandboxAndWait(baseCtx, d.client, task.Namespace, *execCopy.SandboxName, defaultSandboxWakeTimeout); err != nil {
				exitCode := 1
				_, _ = d.store.CompleteExecution(baseCtx, execCopy.ID, store.ExecutionResult{
					Status:       statusFailed,
					ExitCode:     &exitCode,
					ErrorMessage: fmt.Sprintf("wake sandbox for resume: %v", err),
				}, "")
				return
			}
		}
		d.runExecutionWithResume(baseCtx, &execCopy, spec)
	}()
	return nil
}

func (d *TaskDispatcher) runExecution(ctx context.Context, exec *store.Execution) {
	d.runExecutionWithResume(ctx, exec, nil)
}

func (d *TaskDispatcher) runExecutionWithResume(ctx context.Context, exec *store.Execution, resume *resumeSpec) {
	execCtx, cancelExec := context.WithCancelCause(ctx)
	defer cancelExec(nil)

	detachCh := make(chan struct{})
	d.mu.Lock()
	d.nextCancelToken++
	myToken := d.nextCancelToken
	if d.activeCancels == nil {
		d.activeCancels = make(map[string]activeCancelEntry)
	}
	if d.detachDone == nil {
		d.detachDone = make(map[string]chan struct{})
	}
	d.activeCancels[exec.TaskID] = activeCancelEntry{cancel: cancelExec, token: myToken}
	d.detachDone[exec.ID] = detachCh
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		if cur, ok := d.activeCancels[exec.TaskID]; ok && cur.token == myToken {
			delete(d.activeCancels, exec.TaskID)
		}
		if d.detachDone[exec.ID] == detachCh {
			delete(d.detachDone, exec.ID)
		}
		d.mu.Unlock()
		close(detachCh)
	}()

	heartbeatStop := make(chan struct{})
	defer close(heartbeatStop)

	go func() {
		hbTicker := time.NewTicker(2 * time.Second)
		defer hbTicker.Stop()
		for {
			select {
			case <-heartbeatStop:
				return
			case <-hbTicker.C:
				_ = d.store.UpdateExecutionHeartbeat(ctx, exec.ID)
				t, err := d.store.GetTask(ctx, exec.TaskID)
				if err == nil {
					if t.Status == statusCancelled {
						cancelExec(errTaskCancelled)
						return
					}
					if t.Status == statusBudgetExceeded {
						cancelExec(errBudgetExceeded)
						return
					}
				}
			}
		}
	}()

	task, err := d.store.GetTask(execCtx, exec.TaskID)
	if err != nil {
		nextExecID := fmt.Sprintf("%s-att%d", exec.TaskID, exec.AttemptNumber+1)
		if errors.Is(err, store.ErrNotFound) {
			nextExecID = ""
		}
		_, _ = d.store.CompleteExecution(ctx, exec.ID, store.ExecutionResult{
			Status:       statusFailed,
			ErrorMessage: fmt.Sprintf("fetch task: %v", err),
		}, nextExecID)
		return
	}

	var profile *store.Agent
	if task.AgentID != nil && *task.AgentID != "" {
		var profErr error
		profile, profErr = d.store.GetAgent(execCtx, *task.AgentID)
		if profErr != nil {
			exitCode := 1
			nextExecID := fmt.Sprintf("%s-att%d", exec.TaskID, exec.AttemptNumber+1)
			if errors.Is(profErr, store.ErrNotFound) {
				nextExecID = ""
			}
			_, _ = d.store.CompleteExecution(ctx, exec.ID, store.ExecutionResult{
				Status:       statusFailed,
				ExitCode:     &exitCode,
				ErrorMessage: fmt.Sprintf("fetch agent %q: %v", *task.AgentID, profErr),
			}, nextExecID)
			return
		}
	}

	d.mu.Lock()
	customRunner := d.runnerFunc
	d.mu.Unlock()

	var result store.ExecutionResult
	var runErr error
	if customRunner != nil {
		result, runErr = customRunner(execCtx, exec, profile)
	} else {
		result, runErr = d.executeHarnessWithResume(execCtx, task, exec, profile, resume)
	}

	if errors.Is(context.Cause(execCtx), errTaskCancelled) {
		result.Status = statusCancelled
		saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer saveCancel()
		_, _ = d.store.CompleteExecution(saveCtx, exec.ID, result, "")
		return
	}
	if errors.Is(context.Cause(execCtx), errBudgetExceeded) {
		result.Status = statusBudgetExceeded
		if result.ErrorMessage == "" {
			if cause := context.Cause(execCtx); cause != nil {
				result.ErrorMessage = cause.Error()
			} else {
				result.ErrorMessage = errBudgetExceeded.Error()
			}
		}
		d.finishBudgetExceededExecution(ctx, task, exec, result)
		return
	}
	if result.Status == statusWaitingForInput {
		// Detached while parked for user input: leave executions.status='waiting_for_input'
		// intact without calling CompleteExecution so retry/task completion logic does not fire.
		return
	}
	d.finalizeExecution(ctx, execCtx, task, exec, result, runErr)
}

func (d *TaskDispatcher) finalizeExecution(ctx, execCtx context.Context, task *store.Task, exec *store.Execution, result store.ExecutionResult, runErr error) {
	if ctx.Err() != nil {
		if result.Status == statusBudgetExceeded {
			if result.ErrorMessage == "" {
				result.ErrorMessage = errBudgetExceeded.Error()
			}
			d.finishBudgetExceededExecution(ctx, task, exec, result)
			return
		}
		if result.Status == statusSucceeded || result.Status == statusTestTamperingDetected {
			saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer saveCancel()
			_, _ = d.store.CompleteExecution(saveCtx, exec.ID, result, "")
			return
		}
		if result.Status == statusFailed && !errors.Is(runErr, context.Canceled) && !errors.Is(context.Cause(execCtx), context.Canceled) {
			nextExecID := fmt.Sprintf("%s-att%d", exec.TaskID, exec.AttemptNumber+1)
			var nonRetryable *NonRetryableExecutionError
			if errors.As(runErr, &nonRetryable) {
				nextExecID = ""
			}
			saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer saveCancel()
			_, _ = d.store.CompleteExecution(saveCtx, exec.ID, result, nextExecID)
			return
		}
		// Context-caused failure or uncompleted execution interrupted by shutdown:
		// Leave the execution row in 'running' so the orphan sweeper reaps it and schedules attempt N+1.
		return
	}

	nextExecID := fmt.Sprintf("%s-att%d", exec.TaskID, exec.AttemptNumber+1)
	var nonRetryable *NonRetryableExecutionError
	if (result.Status == statusFailed || result.Status == statusTestTamperingDetected) && errors.As(runErr, &nonRetryable) {
		nextExecID = ""
	}
	_, _ = d.store.CompleteExecution(ctx, exec.ID, result, nextExecID)
}

func (d *TaskDispatcher) budgetCleanupTimeoutDuration() time.Duration {
	if d.budgetCleanupTimeout > 0 {
		return d.budgetCleanupTimeout
	}
	return 30 * time.Second
}

func (d *TaskDispatcher) finishBudgetExceededExecution(ctx context.Context, task *store.Task, exec *store.Execution, result store.ExecutionResult) {
	cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), d.budgetCleanupTimeoutDuration())
	defer cleanupCancel()
	d.cleanupBudgetExceededRunner(cleanupCtx, task, exec)

	saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer saveCancel()
	_, _ = d.store.CompleteExecution(saveCtx, exec.ID, result, "")
}

func (d *TaskDispatcher) cleanupBudgetExceededRunner(ctx context.Context, task *store.Task, exec *store.Execution) {
	if exec == nil {
		return
	}
	sbxName := ""
	if exec.SandboxName != nil {
		sbxName = *exec.SandboxName
	}
	if sbxName == "" && d.store != nil {
		if latest, err := d.store.GetExecution(ctx, exec.ID); err == nil && latest != nil && latest.SandboxName != nil {
			sbxName = *latest.SandboxName
		}
	}
	if sbxName == "" {
		sbxName = fmt.Sprintf("sbx-%s", cleanResourceID(exec.ID))
	}
	if d.brokerCapabilities != nil {
		_ = d.brokerCapabilities.RevokeSandbox(ctx, exec.Namespace, sbxName, cleanResourceID(exec.ID))
	}
	revokeSandboxConnectorCapabilitiesDetached(ctx, d.getConnectorStore(), exec.Namespace, sbxName, cleanResourceID(exec.ID))
	revokeSandboxPlatformMCPCapabilitiesDetached(ctx, d.getPlatformMCPStore(), exec.Namespace, sbxName, cleanResourceID(exec.ID))
	sandboxDeleted := true
	if d.client != nil {
		sbx := &sandboxesv1alpha1.Sandbox{}
		if err := d.client.Get(ctx, client.ObjectKey{Namespace: exec.Namespace, Name: sbxName}, sbx); err == nil {
			if sbx.Status.PodName != "" {
				_ = d.client.Delete(ctx, &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{
						Namespace: exec.Namespace,
						Name:      sbx.Status.PodName,
					},
				})
			}
			_ = d.client.Delete(ctx, sbx)
			if err := d.waitForSandboxDeleted(ctx, exec.Namespace, sbxName); err != nil {
				sandboxDeleted = false
			}
		} else if !k8serrors.IsNotFound(err) {
			sandboxDeleted = false
		}
	}
	if sandboxDeleted && task != nil && task.ThreadID != nil && *task.ThreadID != "" {
		if ws, ok := d.store.(warmThreadStore); ok {
			dbCtx, dbCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer dbCancel()
			if th, err := ws.GetThread(dbCtx, *task.ThreadID); err == nil && th != nil && th.WarmSandboxName == sbxName {
				_ = ws.ClearThreadWarmSandbox(dbCtx, th.ID)
			}
		}
	}
}

const (
	defaultHarness  = "default"
	defaultPoolName = "default"
	statusFailed    = "failed"
	statusSucceeded = "succeeded"
	statusCancelled = "cancelled"
	exitCodeConfig  = 78
)

func (d *TaskDispatcher) resolveTaskCredentialMeta(ctx context.Context, task *store.Task, credID string) (credentials.Metadata, error) {
	if credID == "" {
		return credentials.Metadata{}, nil
	}
	if d.providerCredentials == nil {
		return credentials.Metadata{}, fmt.Errorf("provider credential store is not configured on gateway")
	}
	type idLookup interface {
		GetByIDInNamespace(context.Context, string, string, string, string) (credentials.Metadata, error)
	}
	lookup, ok := d.providerCredentials.(idLookup)
	if !ok {
		return credentials.Metadata{}, fmt.Errorf("provider credential store does not support credentialId lookup")
	}
	meta, err := lookup.GetByIDInNamespace(ctx, credID, task.UserID, task.Namespace, "")
	if err != nil {
		return credentials.Metadata{}, fmt.Errorf("referenced provider credential %q was not found or is not accessible: %w", credID, err)
	}
	return meta, nil
}

func resolveTaskModel(task *store.Task, profile *store.Agent, credMeta credentials.Metadata) string {
	if task != nil && task.ModelName != nil && strings.TrimSpace(*task.ModelName) != "" {
		return strings.TrimSpace(*task.ModelName)
	}
	taskOverrodeCred := task != nil && task.CredentialID != nil && strings.TrimSpace(*task.CredentialID) != "" &&
		(profile == nil || profile.CredentialID == nil || strings.TrimSpace(*task.CredentialID) != strings.TrimSpace(*profile.CredentialID))
	if taskOverrodeCred && strings.TrimSpace(credMeta.DefaultModel) != "" {
		return strings.TrimSpace(credMeta.DefaultModel)
	}
	if profile != nil && strings.TrimSpace(profile.ModelName) != "" {
		return strings.TrimSpace(profile.ModelName)
	}
	if strings.TrimSpace(credMeta.DefaultModel) != "" {
		return strings.TrimSpace(credMeta.DefaultModel)
	}
	return ""
}

func resolveTaskHarnessID(profile *store.Agent, harness *agents.HarnessSpec) string {
	if harness != nil && harness.ID != "" {
		return harness.ID
	}
	return agents.CanonicalHarnessID(profile.HarnessType)
}

func resolveTaskCredentialID(task *store.Task, profile *store.Agent) string {
	if task != nil && task.CredentialID != nil && strings.TrimSpace(*task.CredentialID) != "" {
		return strings.TrimSpace(*task.CredentialID)
	}
	if profile != nil && profile.CredentialID != nil && strings.TrimSpace(*profile.CredentialID) != "" {
		return strings.TrimSpace(*profile.CredentialID)
	}
	return ""
}

func (d *TaskDispatcher) configureProviderCredentialsForSandbox(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan agents.RunPlan,
	sbx *sandboxesv1alpha1.Sandbox,
	sbxName string,
) ([]byte, error) {
	provider := plan.Provider
	credID := resolveTaskCredentialID(task, profile)
	if provider == "" && credID == "" {
		return nil, nil
	}
	model := ""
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
	timeoutSec := plan.TimeoutSeconds
	verifySec := plan.VerificationTimeoutSeconds
	exp := time.Now().Add(time.Duration(timeoutSec+verifySec+1800) * time.Second)
	expiresAt := &exp

	if d.providerCredentials == nil || d.brokerCapabilities == nil {
		return nil, &NonRetryableExecutionError{
			Err: fmt.Errorf("provider credential store is not configured on gateway"),
		}
	}

	cleanExecID := cleanResourceID(exec.ID)
	creationID := cleanExecID
	if sbx.Annotations == nil {
		sbx.Annotations = make(map[string]string)
	}
	sbx.Annotations[sandboxCreationIDAnnotation] = creationID

	hash, err := BuildProviderBinding(ctx, d.providerCredentials, d.brokerCapabilities, ProviderBindingParams{
		UserID:                   task.UserID,
		Namespace:                task.Namespace,
		SandboxName:              sbxName,
		CreationID:               creationID,
		Provider:                 provider,
		CredentialID:             credID,
		Model:                    model,
		ExpiresAt:                expiresAt,
		TaskID:                   task.ID,
		ExecutionID:              exec.ID,
		HarnessSupportedAPIModes: plan.SupportedAPIModes,
		HarnessPreferredAPIMode:  plan.PreferredAPIMode,
	}, sbx)
	if err != nil {
		var pErr *ProviderBindingError
		if errors.As(err, &pErr) && (pErr.StatusCode == http.StatusConflict || pErr.StatusCode == http.StatusBadRequest) {
			return nil, &NonRetryableExecutionError{
				Err: fmt.Errorf("configure provider credentials: %w", err),
			}
		}
		return nil, fmt.Errorf("configure provider credentials: %w", err)
	}
	return hash, nil
}

func (d *TaskDispatcher) revokeRunnerCapabilities(
	ctx context.Context,
	providerHash []byte,
	connectorHash []byte,
	platformMCPHash []byte,
	namespace, sandboxName string,
) {
	if len(providerHash) > 0 && d.brokerCapabilities != nil {
		_ = d.brokerCapabilities.Revoke(ctx, providerHash)
	}
	revokeConnectorCapabilityDetached(ctx, d.getConnectorStore(), connectorHash, namespace, sandboxName)
	revokePlatformMCPCapabilityDetached(ctx, d.getPlatformMCPStore(), platformMCPHash, namespace, sandboxName)
}

func (d *TaskDispatcher) activateRunnerCapabilities(
	ctx context.Context,
	providerHash []byte,
	connectorHash []byte,
	platformMCPHash []byte,
	sbx *sandboxesv1alpha1.Sandbox,
) error {
	if len(providerHash) > 0 && d.brokerCapabilities != nil {
		if err := d.brokerCapabilities.Activate(ctx, providerHash, string(sbx.UID)); err != nil {
			d.revokeRunnerCapabilities(ctx, providerHash, connectorHash, platformMCPHash, sbx.Namespace, sbx.Name)
			_ = d.client.Delete(ctx, sbx)
			return fmt.Errorf("unable to activate provider capability: %w", err)
		}
	}
	if cs := d.getConnectorStore(); len(connectorHash) > 0 && cs != nil {
		if err := cs.ActivateCapability(ctx, connectorHash, string(sbx.UID)); err != nil {
			d.revokeRunnerCapabilities(ctx, providerHash, connectorHash, platformMCPHash, sbx.Namespace, sbx.Name)
			_ = d.client.Delete(ctx, sbx)
			return fmt.Errorf("unable to activate connector capability: %w", err)
		}
	}
	if ps := d.getPlatformMCPStore(); len(platformMCPHash) > 0 && ps != nil {
		if err := ps.ActivatePlatformMCPCapability(ctx, platformMCPHash, string(sbx.UID)); err != nil {
			d.revokeRunnerCapabilities(ctx, providerHash, connectorHash, platformMCPHash, sbx.Namespace, sbx.Name)
			_ = d.client.Delete(ctx, sbx)
			return fmt.Errorf("unable to activate platform mcp capability: %w", err)
		}
	}
	return nil
}

func (d *TaskDispatcher) acquireDedicatedWorkspaceRunner(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan agents.RunPlan,
) (RunnerInstance, error) {
	return d.acquireDedicatedWorkspaceRunnerWithPlan(ctx, task, exec, profile, &plan)
}

func (d *TaskDispatcher) acquireDedicatedWorkspaceRunnerWithPlan(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan *agents.RunPlan,
) (RunnerInstance, error) {
	cleanExecID := cleanResourceID(exec.ID)
	sbxName := fmt.Sprintf("sbx-%s", cleanExecID)
	image := plan.Image

	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      sbxName,
			Namespace: task.Namespace,
			Labels: map[string]string{
				"sandboxes.buddy.io/task-id":      task.ID,
				"sandboxes.buddy.io/execution-id": exec.ID,
			},
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image:      image,
			Args:       []string{"sleep", "infinity"},
			TestOracle: append([]string(nil), task.TestOracle...),
		},
	}
	if wsName := strings.TrimSpace(task.WorkspaceName); wsName != "" {
		sbx.Spec.WorkspaceRef = &corev1.LocalObjectReference{
			Name: wsName,
		}
	}

	if plan.IsCustomHarness {
		d.mu.Lock()
		customCfg := d.customHarnesses
		d.mu.Unlock()
		if !customCfg.Enabled || strings.TrimSpace(customCfg.RuntimeClassName) == "" {
			return nil, &NonRetryableExecutionError{
				Err: errors.New("custom harness runtime class is not configured"),
			}
		}
		rc := strings.TrimSpace(customCfg.RuntimeClassName)
		allowInternetWeb := false
		allowDNS := true
		sbx.Spec.Command = []string{"/opt/buddy/bin/buddy-runner", "wait"}
		sbx.Spec.Args = nil
		sbx.Spec.RuntimeClassName = &rc
		sbx.Spec.Network = sandboxesv1alpha1.NetworkSpec{
			AllowInternetWeb: &allowInternetWeb,
			AllowAPIBroker:   true,
			AllowDNS:         &allowDNS,
		}
	}

	capabilityHash, err := d.configureProviderCredentialsForSandbox(ctx, task, exec, profile, *plan, sbx, sbxName)
	if err != nil {
		return nil, err
	}

	creationID := cleanExecID
	if sbx.Annotations != nil && sbx.Annotations[sandboxCreationIDAnnotation] != "" {
		creationID = sbx.Annotations[sandboxCreationIDAnnotation]
	}
	connectorCapHash, err := d.issueConnectorCapabilityForSandbox(ctx, task, exec, profile, plan, sbx, creationID)
	if err != nil {
		if len(capabilityHash) > 0 && d.brokerCapabilities != nil {
			_ = d.brokerCapabilities.Revoke(ctx, capabilityHash)
		}
		return nil, err
	}
	platformMCPCapHash, err := d.issuePlatformMCPCapabilityForSandbox(ctx, task, exec, profile, plan, sbx, creationID)
	if err != nil {
		d.revokeRunnerCapabilities(ctx, capabilityHash, connectorCapHash, nil, task.Namespace, sbxName)
		return nil, err
	}

	if err := d.client.Create(ctx, sbx); err != nil && !k8serrors.IsAlreadyExists(err) {
		d.revokeRunnerCapabilities(ctx, capabilityHash, connectorCapHash, platformMCPCapHash, task.Namespace, sbxName)
		return nil, fmt.Errorf("create sandbox: %w", err)
	}

	if err := d.activateRunnerCapabilities(ctx, capabilityHash, connectorCapHash, platformMCPCapHash, sbx); err != nil {
		return nil, err
	}

	if err := d.store.BindExecutionRunner(ctx, exec.ID, "", sbxName); err != nil {
		d.revokeRunnerCapabilities(context.Background(), capabilityHash, connectorCapHash, platformMCPCapHash, task.Namespace, sbxName)
		_ = d.client.Delete(context.Background(), sbx)
		return nil, fmt.Errorf("bind execution runner: %w", err)
	}

	waitCtx, waitCancel := context.WithTimeout(ctx, 180*time.Second)
	defer waitCancel()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-waitCtx.Done():
			d.revokeRunnerCapabilities(context.Background(), capabilityHash, connectorCapHash, platformMCPCapHash, task.Namespace, sbxName)
			_ = d.client.Delete(context.Background(), sbx)
			return nil, fmt.Errorf("readiness timeout waiting for sandbox %s", sbxName)
		case <-ticker.C:
			current := &sandboxesv1alpha1.Sandbox{}
			if err := d.client.Get(waitCtx, client.ObjectKey{Namespace: task.Namespace, Name: sbxName}, current); err != nil {
				continue
			}
			if current.Status.Phase == sandboxesv1alpha1.SandboxPhaseRunning && current.Status.PodName != "" {
				return &dedicatedSandboxRunner{
					client:                    d.client,
					namespace:                 task.Namespace,
					name:                      sbxName,
					podName:                   current.Status.PodName,
					brokerCapabilities:        d.brokerCapabilities,
					capabilityHash:            capabilityHash,
					connectorCapabilities:     d.getConnectorStore(),
					connectorCapabilityHash:   connectorCapHash,
					platformMCPCapabilities:   d.getPlatformMCPStore(),
					platformMCPCapabilityHash: platformMCPCapHash,
				}, nil
			}
			if current.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
				d.revokeRunnerCapabilities(context.Background(), capabilityHash, connectorCapHash, platformMCPCapHash, task.Namespace, sbxName)
				_ = d.client.Delete(context.Background(), sbx)
				return nil, fmt.Errorf("sandbox %s failed during startup", sbxName)
			}
		}
	}
}

func (d *TaskDispatcher) acquireRunner(ctx context.Context, task *store.Task, exec *store.Execution, profile *store.Agent, plan *agents.RunPlan) (RunnerInstance, error) {
	if d.client == nil {
		return nil, fmt.Errorf("kubernetes client not configured")
	}

	if task != nil && task.ThreadID != nil && strings.TrimSpace(*task.ThreadID) != "" {
		return d.acquireThreadWarmRunner(ctx, task, exec, profile, plan)
	}
	if task != nil && strings.TrimSpace(task.WorkspaceName) != "" {
		d.preemptIdleWarmWorkspace(ctx, task.Namespace, task.WorkspaceName, "")
		return d.acquireDedicatedWorkspaceRunnerWithPlan(ctx, task, exec, profile, plan)
	}
	if runner, used, err := d.acquirePoolScratchRunner(ctx, task, exec, profile, plan); used || err != nil {
		return runner, err
	}
	return d.acquireDedicatedWorkspaceRunnerWithPlan(ctx, task, exec, profile, plan)
}

func (d *TaskDispatcher) resolveExecutionHarness(ctx context.Context, profile *store.Agent) (*agents.HarnessSpec, error) {
	harnessID := agents.CanonicalHarnessID(profile.HarnessType)
	if profile.HarnessID != nil && strings.TrimSpace(*profile.HarnessID) != "" {
		harnessID = strings.TrimSpace(*profile.HarnessID)
	}

	d.mu.Lock()
	harnesses := d.harnesses
	customCfg := d.customHarnesses
	d.mu.Unlock()

	if harnesses == nil {
		builtin, ok := agents.BuiltinHarness(harnessID)
		if !ok {
			return nil, nil
		}
		spec := agents.ResolveHarness(builtin)
		spec.RequirePinnedDigests = customCfg.RequirePinnedDigests
		return spec, nil
	}

	h, err := harnesses.GetHarness(ctx, harnessID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, &NonRetryableExecutionError{
				Err: fmt.Errorf("unknown or unsupported harness %q", harnessID),
			}
		}
		return nil, fmt.Errorf("resolve harness %q: %w", harnessID, err)
	}
	if !h.Enabled {
		return nil, &NonRetryableExecutionError{
			Err: fmt.Errorf("harness %q is disabled", h.ID),
		}
	}
	if !h.Builtin {
		if !customCfg.Enabled {
			return nil, &NonRetryableExecutionError{
				Err: fmt.Errorf("custom harness %q cannot run when BUDDY_CUSTOM_HARNESSES is disabled", h.ID),
			}
		}
		if strings.TrimSpace(customCfg.RuntimeClassName) == "" || len(customCfg.RegistryAllowlist) == 0 {
			return nil, &NonRetryableExecutionError{
				Err: fmt.Errorf("custom harness %q requires runtime class and registry allowlist configuration", h.ID),
			}
		}
		if err := agents.ValidateCustomImage(h.Image, customCfg.RegistryAllowlist); err != nil {
			return nil, &NonRetryableExecutionError{
				Err: fmt.Errorf("custom harness %q image failed validation: %w", h.ID, err),
			}
		}
		if err := agents.ValidateEntrypoint(h.Entrypoint); err != nil {
			return nil, &NonRetryableExecutionError{
				Err: fmt.Errorf("custom harness %q entrypoint failed validation: %w", h.ID, err),
			}
		}
	}

	return agents.ResolveHarness(&agents.HarnessSpec{
		ID:                   h.ID,
		Name:                 h.Name,
		Image:                h.Image,
		Entrypoint:           h.Entrypoint,
		Provider:             h.Provider,
		RequiresWorkspace:    h.RequiresWorkspace,
		ModelAllowlist:       h.ModelAllowlist,
		AllowedNamespaces:    h.AllowedNamespaces,
		SupportedAPIModes:    h.SupportedAPIModes,
		PreferredAPIMode:     h.PreferredAPIMode,
		Builtin:              h.Builtin,
		SpecVersion:          h.SpecVersion,
		RequirePinnedDigests: customCfg.RequirePinnedDigests,
	}), nil
}

func applyResumeSpec(task *store.Task, agent *agents.Agent, resume *resumeSpec) *store.Task {
	if resume == nil {
		return task
	}
	if resume.sessionID != "" {
		agent.HarnessSessionID = resume.sessionID
	}
	if resume.prompt != "" {
		copied := *task
		copied.Prompt = resume.prompt
		return &copied
	}
	return task
}

type scheduleLookupStore interface {
	GetSchedule(ctx context.Context, namespace, id string) (*store.Schedule, error)
}

func (d *TaskDispatcher) resolveScheduleTimezone(ctx context.Context, namespace, scheduleID string) (string, *time.Location) {
	ss, ok := d.store.(scheduleLookupStore)
	if !ok {
		slog.Warn("schedule store unavailable for timezone context", "scheduleId", scheduleID, "namespace", namespace)
		return "", nil
	}
	sched, err := ss.GetSchedule(ctx, namespace, scheduleID)
	if err != nil {
		slog.Warn("failed to load schedule for timezone context", "scheduleId", scheduleID, "namespace", namespace, "error", err)
		return "", nil
	}
	tz := strings.TrimSpace(sched.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		slog.Warn("invalid schedule timezone for runtime context", "scheduleId", scheduleID, "namespace", namespace, "timezone", tz, "error", err)
		return "", nil
	}
	return tz, loc
}

func applyVolatileTurnHeader(task *store.Task, tz, mode string, now time.Time) *store.Task {
	if task == nil {
		return task
	}
	header := agents.FormatVolatileTurnHeader(now, tz, mode)
	copied := *task
	if strings.TrimSpace(copied.Prompt) == "" {
		copied.Prompt = header
	} else {
		copied.Prompt = header + "\n\n" + copied.Prompt
	}
	return &copied
}

func (d *TaskDispatcher) prepareScheduleRuntimeContext(ctx context.Context, namespace string, task *store.Task, resume *resumeSpec) (*store.Task, string) {
	if resume != nil || task == nil {
		return task, ""
	}
	mode := agents.TurnModeInteractive
	tz := ""
	if task.ScheduleID != nil {
		if schedID := strings.TrimSpace(*task.ScheduleID); schedID != "" {
			mode = agents.TurnModeScheduled
			resolvedTZ, loc := d.resolveScheduleTimezone(ctx, namespace, schedID)
			if resolvedTZ != "" && loc != nil {
				tz = resolvedTZ
			}
		}
	}
	return applyVolatileTurnHeader(task, tz, mode, time.Now().UTC()), tz
}

func applyScheduleTZEnv(plan *agents.RunPlan, tz string) {
	if tz == "" {
		return
	}
	if err := plan.SetEnv("TZ", tz); err != nil {
		slog.Warn("failed to set TZ on schedule execution plan", "timezone", tz, "error", err)
	}
}

func (d *TaskDispatcher) executeHarness(ctx context.Context, task *store.Task, exec *store.Execution, profile *store.Agent) (result store.ExecutionResult, retErr error) {
	return d.executeHarnessWithResume(ctx, task, exec, profile, nil)
}

func (d *TaskDispatcher) populateConnectorsDigest(ctx context.Context, task *store.Task, agentID, sandboxName string, agent *agents.Agent) {
	if task == nil || agent == nil || task.ThreadID == nil || *task.ThreadID == "" {
		return
	}
	resolved, rErr := d.resolveConnectorBindings(ctx, task.Namespace, agentID, task.ID, *task.ThreadID, sandboxName)
	if rErr != nil {
		slog.Warn("failed to resolve connector bindings for session fingerprint",
			"namespace", task.Namespace,
			"agentId", agentID,
			"threadId", *task.ThreadID,
			"sandbox", sandboxName,
			"err", rErr,
		)
		return
	}
	agent.ConnectorsDigest = resolved.digest
}

func startTaskExecuteSpan(ctx context.Context, task *store.Task, exec *store.Execution, agentID string) (context.Context, func(*store.ExecutionResult, *int64)) {
	start := time.Now()
	var queueToStartMS *int64
	if !exec.CreatedAt.IsZero() {
		qms := time.Since(exec.CreatedAt).Milliseconds()
		if qms < 0 {
			qms = 0
		}
		queueToStartMS = &qms
	}
	ctx, execSpan := otel.Tracer("buddy-api").Start(ctx, telemetry.SpanTaskExecute,
		trace.WithAttributes(
			attribute.String(telemetry.AttrTaskID, task.ID),
			attribute.String(telemetry.AttrExecutionID, exec.ID),
			attribute.String(telemetry.AttrAgentID, agentID),
			attribute.String(telemetry.AttrNamespace, task.Namespace),
		),
	)
	return ctx, func(result *store.ExecutionResult, sandboxAcquireMS *int64) {
		if sc := execSpan.SpanContext(); sc.IsValid() {
			result.TraceID = sc.TraceID().String()
		}
		if queueToStartMS != nil {
			result.QueueToStartMS = queueToStartMS
		}
		if sandboxAcquireMS != nil {
			result.SandboxAcquireMS = sandboxAcquireMS
		}
		if llmMS, toolMS := telemetry.DrainExecutionTimings(exec.ID); llmMS != nil || toolMS != nil {
			result.LLMTotalMS = llmMS
			result.ToolTotalMS = toolMS
		}
		telemetry.RecordGenAIInvokeDuration(result.Status, time.Since(start))
		execSpan.End()
	}
}

func (d *TaskDispatcher) acquireRunnerWithTelemetry(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	plan *agents.RunPlan,
	isWarm bool,
) (RunnerInstance, int64, error) {
	acquireMode := "cold"
	if isWarm {
		acquireMode = inputModeWarm
	}
	acqStart := time.Now()
	acqCtx, acqSpan := otel.Tracer("buddy-api").Start(ctx, telemetry.SpanSandboxAcquire,
		trace.WithAttributes(
			attribute.String("mode", acquireMode),
			attribute.String(telemetry.AttrNamespace, task.Namespace),
		),
	)
	runner, err := d.acquireRunner(acqCtx, task, exec, profile, plan)
	acqDur := time.Since(acqStart)
	acqSpan.End()
	telemetry.RecordSandboxAcquire(acquireMode, acqDur)
	return runner, acqDur.Milliseconds(), err
}

func (d *TaskDispatcher) executeHarnessWithResume(ctx context.Context, task *store.Task, exec *store.Execution, profile *store.Agent, resume *resumeSpec) (result store.ExecutionResult, retErr error) {
	if profile == nil {
		exitCode := 1
		err := errors.New("agent profile is required for headless task execution")
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: err.Error(),
		}, &NonRetryableExecutionError{Err: err}
	}

	harness, err := d.resolveExecutionHarness(ctx, profile)
	if err != nil {
		exitCode := 1
		var nonRetryable *NonRetryableExecutionError
		var runErr error = err
		if errors.As(err, &nonRetryable) {
			runErr = nonRetryable
		}
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: err.Error(),
		}, runErr
	}

	if harness != nil && len(harness.AllowedNamespaces) > 0 && !slices.Contains(harness.AllowedNamespaces, task.Namespace) {
		exitCode := 1
		err := fmt.Errorf("harness %q is not allowed in namespace %q", harness.ID, task.Namespace)
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: err.Error(),
		}, &NonRetryableExecutionError{Err: err}
	}

	agent := agents.AgentFromStore(profile)
	agent.PlatformInstructions = d.loadPlatformInstructions(ctx)
	credID := resolveTaskCredentialID(task, profile)
	credMeta, credErr := d.resolveTaskCredentialMeta(ctx, task, credID)
	if credErr != nil {
		exitCode := 1
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: credErr.Error(),
		}, &NonRetryableExecutionError{Err: credErr}
	}
	agent.Provider = credMeta.Service
	if resolvedModel := resolveTaskModel(task, profile, credMeta); resolvedModel != "" {
		agent.Model = resolvedModel
	}
	d.loadAgentMemoriesForPlan(ctx, agent, profile.ID, task.Namespace, task.WorkspaceName)
	d.loadThreadHistoryForPlan(ctx, agent, task)
	var warmSandboxName string
	if ws, ok := d.store.(warmThreadStore); ok && task.ThreadID != nil && *task.ThreadID != "" {
		if th, e := ws.GetThread(ctx, *task.ThreadID); e == nil && th != nil {
			agent.HarnessSessionID, agent.SessionFingerprint = th.HarnessSessionID, th.SessionFingerprint
			warmSandboxName = th.WarmSandboxName
		}
	}
	ctx = withConnectorBindingsCache(ctx)
	planTask := applyResumeSpec(task, agent, resume)
	planTask, scheduleTimezone := d.prepareScheduleRuntimeContext(ctx, task.Namespace, planTask, resume)
	d.populateConnectorsDigest(ctx, task, profile.ID, warmSandboxName, agent)
	plan, err := agents.PlanWithExecution(planTask, exec, agent, harness)
	if err != nil {
		exitCode := 1
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: err.Error(),
		}, &NonRetryableExecutionError{Err: err}
	}
	applyScheduleTZEnv(&plan, scheduleTimezone)

	baseRef := ""
	if task.TargetBranch != nil {
		baseRef = *task.TargetBranch
	}
	harnessID := resolveTaskHarnessID(profile, harness)
	snap := store.ExecutionSnapshot{
		AgentID:      profile.ID,
		HarnessID:    harnessID,
		Image:        plan.Image,
		Model:        agent.Model,
		CredentialID: credID,
		Workspace:    task.WorkspaceName,
		BaseRef:      baseRef,
	}
	if err := d.store.RecordExecutionSnapshot(ctx, exec.ID, snap); err != nil && !errors.Is(err, store.ErrNotFound) {
		exitCode := 1
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: fmt.Sprintf("record execution snapshot: %v", err),
		}, err
	}

	d.mu.Lock()
	harnesses := d.harnesses
	d.mu.Unlock()
	if harnesses != nil && harness != nil {
		if err := harnesses.RecordExecutionHarness(ctx, exec.ID, harness.ID, plan.Image); err != nil {
			exitCode := 1
			return store.ExecutionResult{
				Status:       statusFailed,
				ExitCode:     &exitCode,
				ErrorMessage: fmt.Sprintf("record execution harness: %v", err),
			}, err
		}
	}

	if d.executor == nil || d.client == nil {
		exitCode := 1
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: fmt.Sprintf("no execution runner configured for harness %q (execution %s)", profile.HarnessType, exec.ID),
		}, nil
	}

	ctx, finishTaskSpan := startTaskExecuteSpan(ctx, task, exec, profile.ID)
	var sandboxAcquireMS *int64
	defer func() { finishTaskSpan(&result, sandboxAcquireMS) }()

	events := startCapture(ctx, d.store, exec.ID)
	defer func() { finishExecutionEvents(events, result.Status, retErr) }()
	events.phase("waking")
	runner, acquireMS, err := d.acquireRunnerWithTelemetry(ctx, task, exec, profile, &plan, warmSandboxName != "")
	sandboxAcquireMS = &acquireMS
	if err != nil {
		exitCode := 1
		var nonRetryable *NonRetryableExecutionError
		var runErr error = err
		if errors.As(err, &nonRetryable) {
			runErr = nonRetryable
		}
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: fmt.Sprintf("acquire runner: %v", err),
		}, runErr
	}

	var finalSuccess bool
	telemetry.BindSandboxExecution(runner.Namespace(), runner.SandboxName(), exec.ID)
	defer telemetry.UnbindSandboxExecution(runner.Namespace(), runner.SandboxName(), exec.ID)
	defer d.activity.BeginTurn(runner.Namespace(), runner.SandboxName())()
	defer func() {
		forceDelete := finalSuccess || errors.Is(context.Cause(ctx), errBudgetExceeded)
		if relErr := runner.Release(ctx, exec.AttemptNumber, task.MaxAttempts, forceDelete); relErr != nil {
			slog.Warn("failed to release execution sandbox",
				"taskId", task.ID,
				"executionId", exec.ID,
				"namespace", runner.Namespace(),
				"sandbox", runner.SandboxName(),
				"error", relErr,
			)
		}
	}()

	cleanExecID := cleanResourceID(exec.ID)

	events.phase("starting")
	harnessID = resolveTaskHarnessID(profile, harness)
	prefix := enableEvents(&plan, harnessID)
	d.applySkillDeliveryPlan(task, profile, harnessID, &plan)
	// 1-3b. Deliver task inputs (/run/buddy/task.json, prompt.txt, system-prompt.txt, memory.md, skills)
	isScheduled := task.ScheduleID != nil && strings.TrimSpace(*task.ScheduleID) != ""
	if res, err := d.deliverTaskInputs(ctx, task.Namespace, task.WorkspaceName, runner, plan, isScheduled); err != nil {
		return res, err
	}

	// 4. Launch supervised agent run under PTY session
	harnessCmd := []string{
		"/opt/buddy/bin/buddy-runner", "start", fmt.Sprintf("harness-%s", cleanExecID),
		"--dir", "/workspace", "--tty=false", "--",
	}
	harnessCmd = append(harnessCmd, plan.Command...)

	totalDeadline := time.Duration(plan.TimeoutSeconds+plan.VerificationTimeoutSeconds)*time.Second + 30*time.Second
	harnessCtx, harnessCancel := context.WithTimeout(ctx, totalDeadline)
	defer harnessCancel()

	logWriter := newLiveLogWriter(ctx, d.store, exec.ID)
	defer func() {
		_ = logWriter.Close()
	}()

	stdout := &lineCapture{sink: events, logs: logWriter, stream: "stdout", prefix: prefix}
	stderr := &lineCapture{sink: events, logs: logWriter, stream: "stderr"}
	events.phase("running")
	exitCode, execErr, detached := d.streamHarnessExec(ctx, harnessCtx, exec.ID, runner, harnessCmd, events, logWriter, stdout, stderr, prefix)
	if detached {
		stdout.close()
		stderr.close()
		_ = logWriter.Close()
		return store.ExecutionResult{
			Status: statusWaitingForInput,
		}, nil
	}
	stdout.close()
	stderr.close()
	events.phase("verifying")

	// Skip stop when the supervisor exited cleanly with no exec or context error.
	// buddy-runner start removes its pid/socket files and writes the exit record before returning 0.
	d.stopHarnessIfNeeded(ctx, harnessCtx, runner, cleanExecID, exitCode, execErr)

	_ = logWriter.Close()
	fullLog := logWriter.String()

	result, succeeded, err := d.finishHarnessExecution(ctx, task, exec, profile, runner, harnessCtx, exitCode, execErr, fullLog)
	result.SessionFingerprint = plan.SessionFingerprint
	finalSuccess = succeeded
	return result, err
}

func (d *TaskDispatcher) stopHarnessIfNeeded(ctx, harnessCtx context.Context, runner RunnerInstance, cleanExecID string, exitCode int, execErr error) {
	if !shouldStopHarness(ctx, harnessCtx, exitCode, execErr) {
		return
	}
	// Clean up any lingering supervisor process
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopCancel()
	sessionID := fmt.Sprintf("harness-%s", cleanExecID)
	ep, ok, err := d.ensureRunnerControl(stopCtx, runner)
	if err != nil {
		slog.Warn("failed to establish runner control channel to stop harness",
			"namespace", runner.Namespace(),
			"pod", runner.PodName(),
			"sessionID", sessionID,
			"error", err,
		)
		return
	}
	if ok {
		if stopErr := ep.client().Stop(stopCtx, ep.baseURL, sessionID); stopErr != nil {
			if isRunnerControlTransportError(stopErr) {
				d.controlCache.deleteIfMatch(runner.Namespace()+"/"+runner.PodName(), ep)
			}
			slog.Warn("failed to stop harness via runner control channel",
				"namespace", runner.Namespace(),
				"pod", runner.PodName(),
				"sessionID", sessionID,
				"error", stopErr,
			)
		}
		return
	}
	stopCmd := []string{buddyRunnerBinary, "stop", sessionID}
	_, _ = d.executor.StreamExec(stopCtx, runner.Namespace(), runner.PodName(), stopCmd, false, nil, nil, io.Discard, nil)
}

func shouldStopHarness(ctx, harnessCtx context.Context, exitCode int, execErr error) bool {
	return exitCode != 0 || execErr != nil || ctx.Err() != nil || harnessCtx.Err() != nil
}

func (d *TaskDispatcher) registerExecutionInputOwner(ctx context.Context, execID string) func() {
	ownerStore, ok := d.store.(executionInputOwnerStore)
	if !ok || d.workerID == "" {
		return func() {}
	}
	if err := ownerStore.SetExecutionInputOwner(ctx, execID, d.workerID); err != nil {
		slog.Warn("failed to set execution input owner", "execution_id", execID, "worker_id", d.workerID, "err", err)
	}
	return func() {
		clearCtx, clearCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer clearCancel()
		if err := ownerStore.ClearExecutionInputOwner(clearCtx, execID, d.workerID); err != nil {
			slog.Warn("failed to clear execution input owner", "execution_id", execID, "worker_id", d.workerID, "err", err)
		}
	}
}

func (d *TaskDispatcher) persistWaitingForInput(ctx context.Context, execID, reqID string, events *capture) {
	is, ok := d.store.(executionInputStore)
	if !ok {
		return
	}
	var setErr error
	for attempt := 0; attempt < 3; attempt++ {
		if setErr = is.SetExecutionWaitingForInput(ctx, execID, reqID); setErr == nil {
			break
		}
		time.Sleep(time.Duration(attempt+1) * 50 * time.Millisecond)
	}
	if setErr != nil {
		slog.Error("failed to set waiting_for_input",
			"execution_id", execID,
			"request_id", reqID,
			"err", setErr,
		)
		events.emit("error", map[string]string{
			"message": fmt.Sprintf("failed to persist waiting_for_input state: %v", setErr),
		})
	}
}

func (d *TaskDispatcher) startInputReconcileLoop(parent context.Context, execID, reqID string, interval time.Duration) context.CancelFunc {
	if _, ok := d.store.(executionInputEventLookup); !ok {
		return nil
	}
	pollCtx, cancel := context.WithCancel(parent)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				d.reconcileWaitingInput(execID, reqID)
			}
		}
	}()
	return cancel
}

func (d *TaskDispatcher) streamHarnessExec(
	ctx, harnessCtx context.Context,
	execID string,
	runner RunnerInstance,
	cmd []string,
	events *capture,
	logWriter *liveLogWriter,
	stdout, stderr *lineCapture,
	prefix string,
) (int, error, bool) {
	if d.inputs == nil {
		code, err := d.streamHarnessNoInput(harnessCtx, runner, cmd, stdout, stderr)
		return code, err, false
	}
	streamCtx, cancelStream := context.WithCancel(harnessCtx)
	defer cancelStream()

	stdinR, stdinW := io.Pipe()
	defer func() { _ = stdinR.Close() }()
	defer func() { _ = stdinW.Close() }()

	warmTimeout := d.inputWaitWarmTimeout
	if warmTimeout <= 0 {
		warmTimeout = defaultInputWaitSuspendThreshold
	}
	pollInterval := d.inputPollInterval
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}

	var waitMu sync.Mutex
	var waitingReqID string
	var detached bool
	var waitTimer *time.Timer
	var pollCancel context.CancelFunc
	stopWaitLocked := func() {
		if waitTimer != nil {
			waitTimer.Stop()
			waitTimer = nil
		}
		if pollCancel != nil {
			pollCancel()
			pollCancel = nil
		}
	}
	defer func() {
		waitMu.Lock()
		stopWaitLocked()
		waitMu.Unlock()
		d.inputs.clearWaiting(execID, "")
	}()

	unreg := d.inputs.registerWithHook(execID, stdinW, func(frame drivers.ControlFrame) {
		if frame.Type != drivers.ControlInputResponse {
			return
		}
		var endWait bool
		waitMu.Lock()
		if frame.RequestID == "" || waitingReqID == frame.RequestID {
			if waitingReqID != "" {
				endWait = true
			}
			waitingReqID = ""
			stopWaitLocked()
			d.inputs.clearWaiting(execID, frame.RequestID)
		}
		waitMu.Unlock()
		if endWait && d.activity != nil {
			d.activity.EndInputWait(runner.Namespace(), runner.SandboxName())
		}
	})
	defer unreg()

	defer d.registerExecutionInputOwner(ctx, execID)()

	stdout.sink = events
	stdout.logs = logWriter
	stdout.stream = "stdout"
	stdout.prefix = prefix
	stdout.onInputRequired = func(reqID string) {
		if reqID == "" {
			return
		}
		d.persistWaitingForInput(ctx, execID, reqID, events)
		if d.activity != nil {
			d.activity.BeginInputWait(runner.Namespace(), runner.SandboxName())
		}
		waitMu.Lock()
		stopWaitLocked()
		waitingReqID = reqID
		d.inputs.setWaiting(execID, reqID)
		pollCancel = d.startInputReconcileLoop(streamCtx, execID, reqID, pollInterval)
		waitTimer = time.AfterFunc(warmTimeout, func() {
			waitMu.Lock()
			stillWaiting := waitingReqID == reqID
			waitMu.Unlock()
			if !stillWaiting {
				return
			}
			cur, getErr := d.store.GetExecution(context.Background(), execID)
			if getErr != nil || cur == nil || cur.Status != statusWaitingForInput || cur.PendingInputRequestID != reqID {
				return
			}
			waitMu.Lock()
			if waitingReqID != reqID {
				waitMu.Unlock()
				return
			}
			detached = true
			stopWaitLocked()
			d.inputs.clearWaiting(execID, reqID)
			waitMu.Unlock()
			cancelStream()
		})
		waitMu.Unlock()
	}

	code, err := d.streamHarnessWithInput(streamCtx, runner, execID, cmd, stdinR, stdout, stderr)
	waitMu.Lock()
	reqID := waitingReqID
	isDetached := detached
	waitMu.Unlock()
	if reqID != "" && !isDetached {
		if cur, getErr := d.store.GetExecution(context.Background(), execID); getErr == nil && cur != nil && cur.Status == statusWaitingForInput && cur.PendingInputRequestID == reqID {
			isDetached = true
		}
	}
	if isDetached {
		if d.activity != nil {
			d.activity.EndInputWait(runner.Namespace(), runner.SandboxName())
		}
		events.emit(eventTypeStatus, map[string]string{
			"phase":      "waiting_for_input_detached",
			"request_id": reqID,
		})
		return 0, nil, true
	}
	return code, err, false
}

func (d *TaskDispatcher) finishHarnessExecution(
	ctx context.Context,
	task *store.Task,
	exec *store.Execution,
	profile *store.Agent,
	runner RunnerInstance,
	harnessCtx context.Context,
	exitCode int,
	execErr error,
	fullLog string,
) (store.ExecutionResult, bool, error) {
	if len(task.TestOracle) > 0 {
		if tamperRes, tamperErr := d.verifyTestOracleFromControlPlane(ctx, runner.Namespace(), runner.PodName(), fullLog); tamperErr != nil {
			return tamperRes, false, tamperErr
		}
	}
	if execErr != nil {
		if errors.Is(execErr, context.DeadlineExceeded) || errors.Is(harnessCtx.Err(), context.DeadlineExceeded) {
			exitCode = 124
			return store.ExecutionResult{
				Status:       statusFailed,
				ExitCode:     &exitCode,
				ErrorMessage: "execution total deadline exceeded",
				LogBuffer:    fullLog,
			}, false, execErr
		}
		exitCode = 1
		errMsg, termReason, termExitCode := streamExecErrorInfo(ctx, d.client, runner.Namespace(), runner.PodName(), execErr)
		if strings.TrimSpace(fullLog) == "" && termReason != "" {
			fullLog = d.fetchCrashLogTail(ctx, runner.Namespace(), runner.PodName())
		}
		return store.ExecutionResult{
			Status:              statusFailed,
			ExitCode:            &exitCode,
			ErrorMessage:        errMsg,
			TerminationReason:   termReason,
			TerminationExitCode: termExitCode,
			LogBuffer:           fullLog,
		}, false, execErr
	}
	includeDiff := strings.TrimSpace(task.WorkspaceName) != ""
	var (
		snapRaw  []byte
		diffStat string
		diff     string
		usedSnap bool
	)
	snap, okSnap, snapErr := d.readFinishSnapshot(ctx, runner.Namespace(), runner.PodName(), includeDiff)
	if snapErr != nil {
		failCode := exitCode
		if failCode == 0 {
			failCode = 1
		}
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &failCode,
			ErrorMessage: fmt.Sprintf("read finish snapshot: %v", snapErr),
			LogBuffer:    fullLog,
		}, false, snapErr
	}
	if okSnap {
		usedSnap = true
		snapRaw = snap.Result
		diffStat = snap.DiffStat
		diff = snap.Diff
	}
	result, ok, err := d.evaluateInGuestResultWithRaw(ctx, task, exec.ID, profile, exitCode, fullLog, usedSnap, snapRaw)
	if !ok || err != nil {
		return result, false, err
	}
	if includeDiff && usedSnap {
		result.DiffStat, result.Diff = diffStat, diff
	}
	result.Status = statusSucceeded
	return result, true, nil
}

type runnerFinishSnapshot struct {
	HasResult *bool           `json:"hasResult,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	DiffStat  string          `json:"diffStat,omitempty"`
	Diff      string          `json:"diff,omitempty"`
}

func (d *TaskDispatcher) readFinishSnapshot(ctx context.Context, namespace, podName string, includeDiff bool) (runnerFinishSnapshot, bool, error) {
	timeout := 10 * time.Second
	if includeDiff {
		timeout = 30 * time.Second
	}
	snapCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()

	ep, ok, err := d.ensureRunnerControl(snapCtx, &staticRunnerRef{namespace: namespace, podName: podName})
	if err != nil {
		return runnerFinishSnapshot{}, false, err
	}
	if ok {
		snap, snapErr := ep.client().FinishSnapshot(
			snapCtx, ep.baseURL, agents.DefaultResultFile, "/workspace", includeDiff,
		)
		if snapErr != nil {
			if isRunnerControlTransportError(snapErr) {
				d.controlCache.deleteIfMatch(namespace+"/"+podName, ep)
			}
			return runnerFinishSnapshot{}, false, snapErr
		}
		if snap.HasResult == nil {
			return runnerFinishSnapshot{}, false, nil
		}
		return snap, true, nil
	}

	cmd := []string{
		"/opt/buddy/bin/buddy-runner", "finish-snapshot",
		"--result-file", agents.DefaultResultFile,
		"--workdir", "/workspace",
		fmt.Sprintf("--include-diff=%t", includeDiff),
	}
	var out bytes.Buffer
	code, execErr := d.executor.StreamExec(snapCtx, namespace, podName, cmd, false, nil, &out, io.Discard, nil)
	if execErr != nil || code != 0 || out.Len() == 0 {
		return runnerFinishSnapshot{}, false, nil
	}
	var snap runnerFinishSnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil || snap.HasResult == nil {
		return runnerFinishSnapshot{}, false, nil
	}
	return snap, true, nil
}

func (d *TaskDispatcher) evaluateInGuestResultWithRaw(
	ctx context.Context,
	task *store.Task,
	execID string,
	profile *store.Agent,
	exitCode int,
	fullLog string,
	usedSnap bool,
	snapRaw []byte,
) (store.ExecutionResult, bool, error) {
	result := store.ExecutionResult{
		ExitCode:  &exitCode,
		LogBuffer: fullLog,
	}

	rawResult := snapRaw
	if !usedSnap || len(rawResult) == 0 {
		failCode := exitCode
		if failCode == 0 {
			failCode = 1
		}
		result.Status = statusFailed
		result.ExitCode = &failCode
		result.ErrorMessage = fmt.Sprintf("missing result record %s", agents.DefaultResultFile)
		return result, false, nil
	}

	var resSpec agents.ResultSpec
	if err := json.Unmarshal(rawResult, &resSpec); err != nil {
		failCode := exitCode
		if failCode == 0 {
			failCode = 1
		}
		result.Status = statusFailed
		result.ExitCode = &failCode
		result.ErrorMessage = fmt.Sprintf("unmarshal result record: %v", err)
		return result, false, nil
	}

	result.Response = resSpec.Summary
	result.HarnessSessionID = resSpec.HarnessSessionID

	if resSpec.Verification != nil {
		result.VerificationPassed = &resSpec.Verification.Passed
		result.VerificationOutput = resSpec.Verification.Output
		if d.store != nil {
			_ = d.store.TransitionExecutionToVerifying(ctx, execID)
		}
	}

	if resSpec.Status == statusFailed || resSpec.ExitCode != 0 || (resSpec.Verification != nil && !resSpec.Verification.Passed) {
		result.Status = statusFailed
		exitC := resSpec.ExitCode
		if exitC == 0 && exitCode != 0 {
			exitC = exitCode
		} else if exitC == 0 {
			exitC = 1
		}
		result.ExitCode = &exitC
		if resSpec.Verification != nil && !resSpec.Verification.Passed {
			result.ErrorMessage = "verification gate failed"
		} else {
			result.ErrorMessage = fmt.Sprintf("agent harness exited with code %d", exitC)
		}
		if exitC == exitCodeConfig {
			return result, false, &NonRetryableExecutionError{Err: errors.New(result.ErrorMessage)}
		}
		return result, false, nil
	}

	if exitCode != 0 {
		result.Status = statusFailed
		result.ErrorMessage = fmt.Sprintf("agent harness exited with code %d", exitCode)
		if exitCode == exitCodeConfig {
			return result, false, &NonRetryableExecutionError{Err: errors.New(result.ErrorMessage)}
		}
		return result, false, nil
	}

	isScheduled := task.ScheduleID != nil && strings.TrimSpace(*task.ScheduleID) != ""
	if memStore, ok := d.store.(AgentMemoryStore); ok && !isScheduled && profile != nil && profile.ID != "" && len(resSpec.ProposedMemories) > 0 {
		inputs := make([]store.AgentMemoryInput, 0, len(resSpec.ProposedMemories))
		for _, pm := range resSpec.ProposedMemories {
			inputs = append(inputs, store.AgentMemoryInput{
				Key:     pm.Key,
				Content: pm.Content,
			})
		}
		if err := memStore.UpsertAgentMemories(ctx, profile.ID, task.Namespace, task.WorkspaceName, task.ID, execID, inputs); err != nil {
			slog.Warn("failed to upsert proposed agent memories", "agentId", profile.ID, "taskId", task.ID, "err", err)
		}
	}

	return result, true, nil
}

func (d *TaskDispatcher) loadAgentMemoriesForPlan(ctx context.Context, agent *agents.Agent, agentID, namespace, workspaceName string) {
	if agent == nil || agentID == "" {
		return
	}
	memStore, ok := d.store.(AgentMemoryStore)
	if !ok {
		return
	}
	memories, err := memStore.ListAgentMemories(ctx, agentID, namespace, workspaceName, store.DefaultAgentMemoryIndexLimit)
	if err != nil || len(memories) == 0 {
		return
	}
	// Only pinned memories enter effectiveSystemPrompt / SessionFingerprint.
	// Unpinned topic memories are appended post-PlanWithExecution inside deliverTaskInputs.
	seen := make(map[string]bool, len(memories))
	agent.Memories = make([]agents.ProposedMemory, 0, len(memories))
	for _, m := range memories {
		if !m.Pinned || seen[m.Key] {
			continue
		}
		seen[m.Key] = true
		agent.Memories = append(agent.Memories, agents.ProposedMemory{
			Key:     m.Key,
			Content: m.Content,
			Kind:    m.Kind,
		})
	}
}

func (d *TaskDispatcher) loadTopicMemoriesForDelivery(ctx context.Context, agentID, namespace, workspaceName string) []store.AgentMemory {
	if strings.TrimSpace(agentID) == "" {
		return nil
	}
	memStore, ok := d.store.(AgentMemoryStore)
	if !ok {
		return nil
	}
	memories, err := memStore.ListAgentMemories(ctx, agentID, namespace, workspaceName, store.DefaultAgentMemoryIndexLimit)
	if err != nil || len(memories) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(memories))
	topics := make([]store.AgentMemory, 0, len(memories))
	for _, m := range memories {
		if seen[m.Key] {
			continue
		}
		seen[m.Key] = true
		if m.Pinned {
			continue
		}
		topics = append(topics, m)
	}
	return topics
}

func (d *TaskDispatcher) loadThreadHistoryForPlan(ctx context.Context, agent *agents.Agent, task *store.Task) {
	if agent == nil || task == nil || task.ThreadID == nil || strings.TrimSpace(*task.ThreadID) == "" {
		return
	}
	historyStore, ok := d.store.(ThreadHistoryStore)
	if !ok {
		return
	}
	turns, err := historyStore.ListRecentCompletedThreadTurns(ctx, *task.ThreadID, task.ID, 10)
	if err != nil || len(turns) == 0 {
		return
	}
	agent.ThreadTurns = make([]agents.ThreadTurn, 0, len(turns))
	for _, turn := range turns {
		agent.ThreadTurns = append(agent.ThreadTurns, agents.ThreadTurn{
			Prompt:   turn.Prompt,
			Response: turn.Response,
			Status:   turn.Status,
		})
	}
}

// SetKubeClient configures an optional typed Kubernetes clientset used to
// capture bounded crash log tails when sandbox executions drop unexpectedly.
func (d *TaskDispatcher) SetKubeClient(kc kubernetes.Interface) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.kubeClient = kc
}

func (d *TaskDispatcher) fetchCrashLogTail(ctx context.Context, namespace, podName string) string {
	d.mu.Lock()
	kc := d.kubeClient
	d.mu.Unlock()
	if kc == nil || namespace == "" || podName == "" {
		return ""
	}
	logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	tail := int64(200)
	readLogs := func(previous bool) string {
		req := kc.CoreV1().Pods(namespace).GetLogs(podName, &corev1.PodLogOptions{
			Container: agentLogContainer,
			TailLines: &tail,
			Previous:  previous,
		})
		rc, err := req.Stream(logCtx)
		if err != nil {
			return ""
		}
		defer func() { _ = rc.Close() }()
		raw, err := io.ReadAll(io.LimitReader(rc, 64<<10))
		if err != nil {
			return ""
		}
		return string(raw)
	}
	if out := readLogs(false); strings.TrimSpace(out) != "" {
		return out
	}
	return readLogs(true)
}

// SetPluginCache configures the verified archive cache used for pointer-backed plugin skills.
func (d *TaskDispatcher) SetPluginCache(cache plugins.ArchiveCache) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.pluginCache = cache
	d.mu.Unlock()
}

// SetCatalogStore configures the catalog store used to extract bundled plugin skills
// for bound connectors.
func (d *TaskDispatcher) SetCatalogStore(cs ConnectorCatalogStore) {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.catalogStore = cs
	d.mu.Unlock()
}

type stagedSkillManifestEntry struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path"`
}

type stagedSkillFile struct {
	path  string
	data  []byte
	label string
}

func (d *TaskDispatcher) appendCatalogPluginSkills(
	ctx context.Context,
	namespace string,
	catalogSlugs []string,
	manifestBaseDir string,
	seenSkills map[string]bool,
	manifestEntries *[]stagedSkillManifestEntry,
	skillFiles *[]stagedSkillFile,
) {
	if len(catalogSlugs) == 0 {
		return
	}
	if manifestBaseDir == "" {
		manifestBaseDir = "/run/buddy/skills"
	}
	d.mu.Lock()
	catStore := d.catalogStore
	cache := d.pluginCache
	d.mu.Unlock()
	if catStore == nil || cache == nil {
		return
	}
	for _, catSlug := range catalogSlugs {
		entry, err := catStore.GetConnectorCatalogBySlug(ctx, catSlug, true)
		if err != nil {
			slog.Warn("skipping catalog plugin skills due to catalog lookup error",
				"namespace", namespace, "catalogSlug", catSlug, "err", err)
			continue
		}
		if entry == nil || entry.PluginSourceRepo == "" || entry.PluginCommitSHA == "" {
			continue
		}
		var (
			skillsMeta   []plugins.SkillMetadata
			filesBySkill map[string][]plugins.SkillFile
			cacheKey     string
			cacheHit     bool
		)
		if entry.PluginArchiveSHA256 != "" {
			cacheKey = entry.PluginSourceRepo + "\x00" + entry.PluginCommitSHA + "\x00" + entry.PluginSubpath + "\x00" + entry.PluginArchiveSHA256
			if cached, ok := d.getParsedCatalogSkills(cacheKey); ok {
				skillsMeta = cached.skillsMeta
				filesBySkill = cached.filesBySkill
				cacheHit = true
			}
		}
		if !cacheHit {
			archiveBytes, err := plugins.ReadOrFetchVerifiedArchiveWithSubpath(
				ctx,
				cache,
				entry.PluginSourceRepo,
				entry.PluginCommitSHA,
				entry.PluginSubpath,
				entry.PluginArchiveSHA256,
				plugins.MaxCompressedBytes,
				plugins.FetchOptions{},
			)
			if err != nil {
				slog.Warn("skipping catalog plugin skills due to archive cache error",
					"namespace", namespace, "catalogSlug", catSlug, "repo", entry.PluginSourceRepo, "sha", entry.PluginCommitSHA, "err", err)
				continue
			}
			skillsMeta, filesBySkill, err = plugins.ReadAllSkillFilesFromArchive(archiveBytes, entry.PluginSubpath)
			if err != nil {
				slog.Warn("skipping catalog plugin skills due to archive parse error",
					"namespace", namespace, "catalogSlug", catSlug, "err", err)
				continue
			}
			if cacheKey != "" {
				d.putParsedCatalogSkills(cacheKey, cachedParsedSkills{
					skillsMeta:   skillsMeta,
					filesBySkill: filesBySkill,
				})
			}
		}
		for _, sk := range skillsMeta {
			rawName := rawSafeSkillName(sk.Name)
			dirName := sanitizeSkillDirName(sk.Name)
			if rawName == "" || dirName == "" || seenSkills[rawName] {
				continue
			}
			extracted := filesBySkill[sk.Name]
			if len(extracted) == 0 {
				continue
			}
			skillBase := "/run/buddy/skills/" + dirName
			*manifestEntries = append(*manifestEntries, stagedSkillManifestEntry{
				Name:        rawName,
				Description: sk.Description,
				Path:        manifestBaseDir + "/" + dirName + "/SKILL.md",
			})
			seenSkills[rawName] = true
			for _, ef := range extracted {
				*skillFiles = append(*skillFiles, stagedSkillFile{
					path:  skillBase + "/" + ef.RelPath,
					data:  ef.Data,
					label: "skill " + rawName + "/" + ef.RelPath,
				})
			}
		}
	}
}

func (d *TaskDispatcher) applySkillDeliveryPlan(task *store.Task, profile *store.Agent, harnessID string, plan *agents.RunPlan) {
	if targetDir := agents.SkillsTargetDirForHarness(harnessID); targetDir != "" {
		plan.SkillsTargetDir = targetDir
		if err := plan.SetProviderEnv(map[string]string{"BUDDY_SKILLS_TARGET_DIR": targetDir}); err != nil {
			slog.Warn("failed to set BUDDY_SKILLS_TARGET_DIR", "harness", harnessID, "err", err)
		}
	}
	if plan.AgentID == "" && task != nil && task.AgentID != nil {
		plan.AgentID = strings.TrimSpace(*task.AgentID)
	}
	if plan.AgentID == "" && profile != nil {
		plan.AgentID = profile.ID
	}
}

func sanitizeSkillDirName(name string) string {
	clean := filepath.Base(strings.TrimSpace(name))
	if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, ".") || strings.ContainsAny(clean, `/\`) {
		return ""
	}
	for _, r := range clean {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	return clean
}

func rawSafeSkillName(name string) string {
	clean := filepath.Base(strings.TrimSpace(name))
	if clean == "" || clean == "." || clean == ".." || strings.ContainsAny(clean, `/\`) {
		return ""
	}
	return clean
}

type controlFileInput struct {
	path    string
	data    []byte
	label   string
	require bool
}

func validateControlFileRelPath(fullPath string) (string, error) {
	if !strings.HasPrefix(fullPath, "/run/buddy/") {
		return "", fmt.Errorf("control file path %q outside /run/buddy/", fullPath)
	}
	rel := strings.TrimPrefix(fullPath, "/run/buddy/")
	if rel == "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "-") || strings.Contains(rel, "\\") {
		return "", fmt.Errorf("invalid control file relative path %q", rel)
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid control file path segment in %q", rel)
		}
	}
	for i := 0; i < len(rel); i++ {
		c := rel[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' || c == '/') {
			return "", fmt.Errorf("disallowed character %q in control file path %q", c, rel)
		}
	}
	return rel, nil
}

func packControlFilesTar(files []controlFileInput) ([]byte, []string, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	relPaths := make([]string, 0, len(files))
	for _, f := range files {
		rel, err := validateControlFileRelPath(f.path)
		if err != nil {
			return nil, nil, err
		}
		hdr := &tar.Header{
			Name:     rel,
			Mode:     0o600,
			Size:     int64(len(f.data)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, nil, fmt.Errorf("pack control file header %s: %w", rel, err)
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, nil, fmt.Errorf("pack control file body %s: %w", rel, err)
		}
		relPaths = append(relPaths, rel)
	}
	if err := tw.Close(); err != nil {
		return nil, nil, err
	}
	return buf.Bytes(), relPaths, nil
}

func buildBatchControlFilesCmd(relPaths []string) string {
	var b strings.Builder
	b.WriteString("set -eu\numask 077\n")
	b.WriteString("if [ -L /run/buddy ]; then echo 'symlink forbidden: /run/buddy' >&2; exit 1; fi\n")
	b.WriteString("mkdir -p /run/buddy /run/buddy/skills\n")
	b.WriteString("if [ -L /run/buddy/skills ]; then echo 'symlink forbidden: /run/buddy/skills' >&2; exit 1; fi\n")
	b.WriteString("find /run/buddy/skills -mindepth 1 -maxdepth 1 -type d -exec rm -rf -- {} +\n")
	for _, rel := range relPaths {
		fmt.Fprintf(&b, "if [ -L '/run/buddy/%s' ]; then echo 'symlink forbidden: /run/buddy/%s' >&2; exit 1; fi\n", rel, rel)
	}
	b.WriteString("exec tar -xf - -C /run/buddy")
	return b.String()
}

func (d *TaskDispatcher) deliverControlFiles(ctx context.Context, runner RunnerInstance, inputs []controlFileInput) (store.ExecutionResult, error) {
	toWrite := make([]controlFileInput, 0, len(inputs))
	for _, in := range inputs {
		if !in.require && len(in.data) == 0 {
			continue
		}
		toWrite = append(toWrite, in)
	}
	if len(toWrite) == 0 {
		return store.ExecutionResult{}, nil
	}
	ep, ok, err := d.ensureRunnerControl(ctx, runner)
	if err != nil {
		exitCode := 1
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: fmt.Sprintf("runner control mTLS: %v", err),
		}, err
	}
	if ok {
		files := make([]RunnerControlFile, 0, len(toWrite))
		for _, in := range toWrite {
			files = append(files, RunnerControlFile{Path: in.path, Content: in.data})
		}
		if writeErr := ep.client().WriteFiles(ctx, ep.baseURL, files); writeErr != nil {
			if isRunnerControlTransportError(writeErr) {
				d.controlCache.deleteIfMatch(runner.Namespace()+"/"+runner.PodName(), ep)
			}
			exitCode := 1
			return store.ExecutionResult{
				Status:       statusFailed,
				ExitCode:     &exitCode,
				ErrorMessage: fmt.Sprintf("write control files: %v", writeErr),
			}, writeErr
		}
		return store.ExecutionResult{}, nil
	}
	tarBytes, relPaths, packErr := packControlFilesTar(toWrite)
	if packErr != nil {
		slog.Warn("failed to pack control files tar, falling back to per-file write-file", "err", packErr)
	} else {
		var errBuf bytes.Buffer
		cmd := []string{"/bin/sh", "-c", buildBatchControlFilesCmd(relPaths)}
		if _, err := d.executor.StreamExec(
			ctx,
			runner.Namespace(),
			runner.PodName(),
			cmd,
			false,
			bytes.NewReader(tarBytes),
			nil,
			&errBuf,
			nil,
		); err == nil {
			return store.ExecutionResult{}, nil
		} else {
			slog.Warn("batched control file write failed, falling back to per-file write-file",
				"err", err,
				"stderr", strings.TrimSpace(errBuf.String()),
			)
		}
	}
	for _, in := range toWrite {
		cmd := []string{"/opt/buddy/bin/buddy-runner", "write-file", in.path}
		_, err := d.executor.StreamExec(
			ctx,
			runner.Namespace(),
			runner.PodName(),
			cmd,
			false,
			bytes.NewReader(in.data),
			nil,
			nil,
			nil,
		)
		if err != nil {
			exitCode := 1
			return store.ExecutionResult{
				Status:       statusFailed,
				ExitCode:     &exitCode,
				ErrorMessage: fmt.Sprintf("write %s: %v", in.label, err),
			}, err
		}
	}
	return store.ExecutionResult{}, nil
}

func (d *TaskDispatcher) deliverTaskInputs(ctx context.Context, namespace, workspaceName string, runner RunnerInstance, plan agents.RunPlan, isScheduled bool) (store.ExecutionResult, error) {
	writeCtx, writeCancel := context.WithTimeout(ctx, 120*time.Second)
	defer writeCancel()

	manifestBaseDir := "/run/buddy/skills"
	if target := strings.TrimRight(strings.TrimSpace(plan.SkillsTargetDir), "/"); target != "" {
		manifestBaseDir = target
	}

	manifestEntries := make([]stagedSkillManifestEntry, 0)
	var skillFiles []stagedSkillFile

	var connectorsEntries []ConnectorIndexEntry
	var boundCatalogSlugs []string
	var taskMeta struct {
		TaskID      string            `json:"task_id"`
		ThreadID    string            `json:"thread_id"`
		ProviderEnv map[string]string `json:"provider_env"`
	}
	if len(plan.TaskJSON) > 0 {
		if uErr := json.Unmarshal(plan.TaskJSON, &taskMeta); uErr != nil {
			slog.Warn("failed to unmarshal task metadata during input delivery",
				"namespace", namespace,
				"agentId", plan.AgentID,
				"err", uErr,
			)
		}
	}
	if resolved, rErr := d.resolveConnectorBindings(writeCtx, namespace, plan.AgentID, taskMeta.TaskID, taskMeta.ThreadID, runner.SandboxName()); rErr == nil {
		connectorsEntries = resolved.entries
		boundCatalogSlugs = resolved.catalogSlugs
	} else {
		slog.Warn("failed to resolve connector bindings during task input delivery",
			"namespace", namespace,
			"agentId", plan.AgentID,
			"taskId", taskMeta.TaskID,
			"threadId", taskMeta.ThreadID,
			"sandbox", runner.SandboxName(),
			"err", rErr,
		)
	}
	if connectorsEntries == nil {
		connectorsEntries = []ConnectorIndexEntry{}
	}

	seenSkills := make(map[string]bool)
	if strings.TrimSpace(namespace) != "" {
		var skills []store.Skill
		var listErr error
		if scs, ok := d.store.(scopedSkillStore); ok {
			skills, listErr = scs.ListScopedSkills(writeCtx, namespace, plan.AgentID, plan.BoundConnectorSlugs)
		} else if ss, ok := d.store.(skillStore); ok {
			skills, listErr = ss.ListSkills(writeCtx, namespace)
		}
		if listErr != nil {
			slog.Warn("failed to list skills for namespace",
				"namespace", namespace,
				"agentId", plan.AgentID,
				"err", listErr,
			)
		} else {
			d.mu.Lock()
			cache := d.pluginCache
			d.mu.Unlock()
			for _, sk := range skills {
				if !sk.Enabled {
					continue
				}
				rawName := rawSafeSkillName(sk.Name)
				dirName := sanitizeSkillDirName(sk.Name)
				if rawName == "" || dirName == "" {
					continue
				}
				skillBase := "/run/buddy/skills/" + dirName
				manifestPath := manifestBaseDir + "/" + dirName + "/SKILL.md"
				if sk.SourceType == "git_pointer" {
					key := plugins.ArchiveKeyWithSubpath(sk.SourceRepo, sk.PinnedCommitSHA, sk.Subpath)
					archiveBytes, err := plugins.VerifyAndReadArchive(writeCtx, cache, key, sk.ArchiveSHA256, plugins.MaxCompressedBytes)
					if err != nil {
						slog.Warn("skipping git_pointer skill due to archive cache error",
							"namespace", namespace, "skill", rawName, "key", key, "err", err)
						continue
					}
					extracted, err := plugins.ReadSkillFilesFromArchive(archiveBytes, sk.Subpath, rawName)
					if err != nil {
						slog.Warn("skipping git_pointer skill due to archive extraction error",
							"namespace", namespace, "skill", rawName, "err", err)
						continue
					}
					manifestEntries = append(manifestEntries, stagedSkillManifestEntry{
						Name:        rawName,
						Description: sk.Description,
						Path:        manifestPath,
					})
					seenSkills[rawName] = true
					for _, ef := range extracted {
						skillFiles = append(skillFiles, stagedSkillFile{
							path:  skillBase + "/" + ef.RelPath,
							data:  ef.Data,
							label: "skill " + rawName + "/" + ef.RelPath,
						})
					}
					continue
				}
				manifestEntries = append(manifestEntries, stagedSkillManifestEntry{
					Name:        rawName,
					Description: sk.Description,
					Path:        manifestPath,
				})
				seenSkills[rawName] = true
				skillFiles = append(skillFiles, stagedSkillFile{
					path:  skillBase + "/SKILL.md",
					data:  []byte(sk.Content),
					label: "skill " + rawName,
				})
			}
		}
		d.appendCatalogPluginSkills(writeCtx, namespace, boundCatalogSlugs, manifestBaseDir, seenSkills, &manifestEntries, &skillFiles)
	}
	manifestJSON, err := json.Marshal(manifestEntries)
	if err != nil {
		slog.Warn("failed to marshal skills manifest", "namespace", namespace, "err", err)
		manifestJSON = []byte("[]")
	}
	connectorsJSON, err := json.Marshal(connectorsEntries)
	if err != nil {
		slog.Warn("failed to marshal connectors index", "namespace", namespace, "err", err)
		connectorsJSON = []byte("[]")
	}
	var caps PlatformMCPCapabilities
	if strings.TrimSpace(taskMeta.ProviderEnv["BUDDY_PLATFORM_MCP_URL"]) != "" &&
		strings.TrimSpace(taskMeta.ProviderEnv["BUDDY_PLATFORM_MCP_TOKEN"]) != "" {
		hasAgent := strings.TrimSpace(plan.AgentID) != ""
		caps = PlatformMCPCapabilities{
			HasConnectorsRead: true,
			HasCallConnector:  true,
			HasSearchTools:    true,
			HasCallTool:       true,
			HasScheduleRead:   true,
			HasScheduleWrite:  !isScheduled && hasAgent,
			HasMemoriesRead:   hasAgent,
			HasMemoriesWrite:  !isScheduled && hasAgent,
		}
	}
	// Append unpinned topic memory index and bound connectors after
	// agents.PlanWithExecution so SessionFingerprint stays invariant.
	topicMemories := d.loadTopicMemoriesForDelivery(writeCtx, plan.AgentID, namespace, workspaceName)
	systemPromptText := AppendBuddyMemoriesIndexWithCaps(plan.SystemPromptText, topicMemories, caps)
	systemPromptText = AppendBuddyConnectorsIndexWithCaps(systemPromptText, connectorsEntries, caps)
	memoryFileText := AppendBuddyMemoriesIndexWithCaps(plan.MemoryText, topicMemories, caps)

	inputs := []controlFileInput{
		{path: agents.DefaultTaskFile, data: plan.TaskJSON, label: "task specification", require: true},
		{path: agents.DefaultPromptFile, data: plan.PromptText, label: "prompt file", require: true},
		{path: "/run/buddy/prompt-with-history.txt", data: plan.HistoryPrompt, label: "history prompt"},
		{path: "/run/buddy/skills/manifest.json", data: manifestJSON, label: "skills manifest", require: true},
		{path: "/run/buddy/connectors.json", data: connectorsJSON, label: "connectors index", require: true},
		{path: agents.DefaultSystemPromptFile, require: true, data: systemPromptText, label: "system prompt file"},
		{path: agents.DefaultMemoryFile, require: true, data: memoryFileText, label: "memory file"},
	}
	if res, err := d.deliverControlFiles(writeCtx, runner, inputs); err != nil {
		return res, err
	}
	if err := d.deliverSkillFiles(writeCtx, runner, plan.SkillsTargetDir, skillFiles); err != nil {
		exitCode := 1
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &exitCode,
			ErrorMessage: err.Error(),
		}, err
	}
	return store.ExecutionResult{}, nil
}

func computeStagedSkillsDigest(files []stagedSkillFile) string {
	sorted := make([]stagedSkillFile, len(files))
	copy(sorted, files)
	slices.SortFunc(sorted, func(a, b stagedSkillFile) int {
		return strings.Compare(a.path, b.path)
	})
	h := sha256.New()
	for _, sf := range sorted {
		rel := strings.TrimPrefix(sf.path, "/run/buddy/skills/")
		_, _ = fmt.Fprintf(h, "%d:%s\n%d:", len(rel), rel, len(sf.data))
		_, _ = h.Write(sf.data)
		_, _ = h.Write([]byte("\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func packStagedSkillsTarGz(files []stagedSkillFile) ([]byte, error) {
	sorted := make([]stagedSkillFile, len(files))
	copy(sorted, files)
	slices.SortFunc(sorted, func(a, b stagedSkillFile) int {
		return strings.Compare(a.path, b.path)
	})
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, sf := range sorted {
		rel := strings.TrimPrefix(sf.path, "/run/buddy/skills/")
		hdr := &tar.Header{
			Name:     rel,
			Mode:     0o644,
			Size:     int64(len(sf.data)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("pack skill header %s: %w", rel, err)
		}
		if _, err := tw.Write(sf.data); err != nil {
			return nil, fmt.Errorf("pack skill body %s: %w", rel, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (d *TaskDispatcher) deliverSkillFiles(ctx context.Context, runner RunnerInstance, targetDir string, files []stagedSkillFile) error {
	ep, ok, err := d.ensureRunnerControl(ctx, runner)
	if err != nil {
		return fmt.Errorf("runner control mTLS: %w", err)
	}
	if ok {
		if strings.TrimSpace(targetDir) != "" {
			digest := computeStagedSkillsDigest(files)
			var outBuf bytes.Buffer
			checkCmd := []string{"/opt/buddy/bin/buddy-runner", "unpack-skills", "--target", targetDir, "--digest", digest, "--check-digest"}
			code, checkErr := ep.client().ExecStream(ctx, ep.baseURL, checkCmd, "", nil, &outBuf, nil)
			if checkErr == nil && code == 0 {
				if strings.TrimSpace(outBuf.String()) == "HIT" {
					return nil
				}
				bundle, packErr := packStagedSkillsTarGz(files)
				if packErr != nil {
					return packErr
				}
				unpackCmd := []string{"/opt/buddy/bin/buddy-runner", "unpack-skills", "--target", targetDir, "--digest", digest}
				uCode, unpackErr := ep.client().ExecStream(ctx, ep.baseURL, unpackCmd, "", bundle, nil, nil)
				if unpackErr == nil && uCode == 0 {
					return nil
				}
				if errors.Is(unpackErr, errRunnerExecNotStarted) && isRunnerControlTransportError(unpackErr) {
					d.controlCache.deleteIfMatch(runner.Namespace()+"/"+runner.PodName(), ep)
					return fmt.Errorf("unpack-skills transport error: %w", unpackErr)
				}
				slog.Warn("unpack-skills failed over mTLS, falling back to WriteFiles staging", "code", uCode, "err", unpackErr)
			} else {
				if errors.Is(checkErr, errRunnerExecNotStarted) && isRunnerControlTransportError(checkErr) {
					d.controlCache.deleteIfMatch(runner.Namespace()+"/"+runner.PodName(), ep)
					return fmt.Errorf("unpack-skills check-digest transport error: %w", checkErr)
				}
				slog.Warn("unpack-skills check-digest failed over mTLS, falling back to WriteFiles staging", "target", targetDir, "code", code, "err", checkErr)
			}
		}
		if writeErr := d.writeStagedSkillFilesOverControl(ctx, ep, files); writeErr != nil {
			if isRunnerControlTransportError(writeErr) {
				d.controlCache.deleteIfMatch(runner.Namespace()+"/"+runner.PodName(), ep)
			}
			return writeErr
		}
		return nil
	}

	if strings.TrimSpace(targetDir) != "" {
		digest := computeStagedSkillsDigest(files)
		var outBuf bytes.Buffer
		checkCmd := []string{"/opt/buddy/bin/buddy-runner", "unpack-skills", "--target", targetDir, "--digest", digest, "--check-digest"}
		if _, err := d.executor.StreamExec(ctx, runner.Namespace(), runner.PodName(), checkCmd, false, nil, &outBuf, nil, nil); err == nil {
			if strings.TrimSpace(outBuf.String()) == "HIT" {
				return nil
			}
			bundle, packErr := packStagedSkillsTarGz(files)
			if packErr != nil {
				return packErr
			}
			unpackCmd := []string{"/opt/buddy/bin/buddy-runner", "unpack-skills", "--target", targetDir, "--digest", digest}
			if _, unpackErr := d.executor.StreamExec(ctx, runner.Namespace(), runner.PodName(), unpackCmd, false, bytes.NewReader(bundle), nil, nil, nil); unpackErr == nil {
				return nil
			} else {
				slog.Warn("unpack-skills failed, falling back to write-file staging", "err", unpackErr)
			}
		} else {
			slog.Warn("unpack-skills check-digest failed, falling back to write-file staging", "target", targetDir, "err", err)
		}
	}
	return d.writeStagedSkillFiles(ctx, runner, files)
}

func (d *TaskDispatcher) writeStagedSkillFilesOverControl(ctx context.Context, ep runnerControlEndpoint, files []stagedSkillFile) error {
	var cleanErrBuf bytes.Buffer
	cleanCmd := []string{"/bin/sh", "-c", "mkdir -p /run/buddy/skills && find /run/buddy/skills -mindepth 1 -maxdepth 1 -type d -exec rm -rf -- {} +"}
	code, err := ep.client().ExecStream(ctx, ep.baseURL, cleanCmd, "", nil, nil, &cleanErrBuf)
	if err != nil || code != 0 {
		detail := strings.TrimSpace(cleanErrBuf.String())
		if err == nil {
			err = fmt.Errorf("exit code %d", code)
		}
		if detail != "" {
			err = fmt.Errorf("%w: %s", err, detail)
		}
		return fmt.Errorf("reset staged skill dirs: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	rcFiles := make([]RunnerControlFile, 0, len(files))
	for _, sf := range files {
		rcFiles = append(rcFiles, RunnerControlFile{Path: sf.path, Content: sf.data})
	}
	if err := ep.client().WriteFiles(ctx, ep.baseURL, rcFiles); err != nil {
		return fmt.Errorf("write staged skill files: %w", err)
	}
	return nil
}

func (d *TaskDispatcher) writeStagedSkillFiles(ctx context.Context, runner RunnerInstance, files []stagedSkillFile) error {
	var cleanErrBuf bytes.Buffer
	if _, err := d.executor.StreamExec(ctx, runner.Namespace(), runner.PodName(),
		[]string{"/bin/sh", "-c", "mkdir -p /run/buddy/skills && find /run/buddy/skills -mindepth 1 -maxdepth 1 -type d -exec rm -rf -- {} +"},
		false, nil, nil, &cleanErrBuf, nil); err != nil {
		detail := strings.TrimSpace(cleanErrBuf.String())
		if detail != "" {
			err = fmt.Errorf("%w: %s", err, detail)
		}
		return fmt.Errorf("reset staged skill dirs: %w", err)
	}
	if len(files) == 0 {
		return nil
	}
	const maxWorkers = 8
	workers := maxWorkers
	if len(files) < workers {
		workers = len(files)
	}
	execCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	jobs := make(chan stagedSkillFile, len(files))
	for _, sf := range files {
		jobs <- sf
	}
	close(jobs)

	var (
		mu       sync.Mutex
		firstErr error
		wg       sync.WaitGroup
	)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for sf := range jobs {
				if execCtx.Err() != nil {
					return
				}
				cmd := []string{"/opt/buddy/bin/buddy-runner", "write-file", sf.path}
				_, err := d.executor.StreamExec(
					execCtx,
					runner.Namespace(),
					runner.PodName(),
					cmd,
					false,
					bytes.NewReader(sf.data),
					nil,
					nil,
					nil,
				)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("write %s: %w", sf.label, err)
						cancel()
					}
					mu.Unlock()
					return
				}
			}
		}()
	}
	wg.Wait()
	return firstErr
}

type liveLogWriter struct {
	ctx     context.Context
	store   TaskStore
	execID  string
	mu      sync.Mutex
	flushMu sync.Mutex
	buf     *tailBuffer
	pending bytes.Buffer
	stopCh  chan struct{}
	doneCh  chan struct{}
}

func newLiveLogWriter(ctx context.Context, store TaskStore, execID string) *liveLogWriter {
	w := &liveLogWriter{
		ctx:    ctx,
		store:  store,
		execID: execID,
		buf:    newTailBuffer(maxLogBufferSize),
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	go w.flusher()
	return w
}

const maxLogBufferSize = 64 * 1024

func (w *liveLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	_, _ = w.buf.Write(p)
	w.pending.Write(p)
	shouldFlush := w.pending.Len() >= 4096
	w.mu.Unlock()

	if shouldFlush {
		w.flush()
	}
	return len(p), nil
}

func (w *liveLogWriter) flush() {
	w.flushMu.Lock()
	defer w.flushMu.Unlock()

	w.mu.Lock()
	if w.pending.Len() == 0 {
		w.mu.Unlock()
		return
	}
	chunk := w.pending.String()
	w.pending.Reset()
	w.mu.Unlock()

	if w.store != nil {
		flushCtx := w.ctx
		if flushCtx.Err() != nil {
			var cancel context.CancelFunc
			flushCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		if err := w.store.AppendExecutionLog(flushCtx, w.execID, chunk); err != nil {
			slog.Warn("failed to append execution log chunk",
				"executionId", w.execID,
				"bytes", len(chunk),
				"err", err,
			)
		}
	}
}

func (w *liveLogWriter) flusher() {
	defer close(w.doneCh)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-w.stopCh:
			w.flush()
			return
		case <-ticker.C:
			w.flush()
		}
	}
}

func (w *liveLogWriter) Close() error {
	w.mu.Lock()
	select {
	case <-w.stopCh:
		w.mu.Unlock()
		return nil
	default:
		close(w.stopCh)
	}
	w.mu.Unlock()
	<-w.doneCh
	return nil
}

func (w *liveLogWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func (d *TaskDispatcher) verifyTestOracleFromControlPlane(
	ctx context.Context,
	namespace, podName, fullLog string,
) (store.ExecutionResult, error) {
	verifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()

	verifyCmd := []string{"/opt/buddy/bin/buddy-runner", "verify-oracle", "--workdir", "/workspace", "--pristine", agents.DefaultPristineTestsMountPath}
	var out bytes.Buffer
	var errBuf bytes.Buffer
	var (
		code int
		err  error
	)
	ep, ok, ctrlErr := d.ensureRunnerControl(verifyCtx, &staticRunnerRef{namespace: namespace, podName: podName})
	if ctrlErr != nil {
		failCode := 1
		errMsg := fmt.Sprintf("test oracle verification mTLS bootstrap failed: %v", ctrlErr)
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &failCode,
			ErrorMessage: errMsg,
			LogBuffer:    fullLog,
		}, fmt.Errorf("%s", errMsg)
	}
	if ok {
		code, err = ep.client().ExecStream(verifyCtx, ep.baseURL, verifyCmd, "", nil, &out, &errBuf)
		if errors.Is(err, errRunnerExecNotStarted) && isRunnerControlTransportError(err) {
			d.controlCache.deleteIfMatch(namespace+"/"+podName, ep)
		}
	} else {
		code, err = d.executor.StreamExec(
			verifyCtx,
			namespace,
			podName,
			verifyCmd,
			false,
			nil,
			&out,
			&errBuf,
			nil,
		)
	}
	if code == 86 {
		msg := strings.TrimSpace(out.String())
		if msg == "" {
			msg = strings.TrimSpace(errBuf.String())
		}
		if msg == "" && err != nil {
			msg = err.Error()
		}
		tamperCode := 86
		passed := false
		return store.ExecutionResult{
			Status:             statusTestTamperingDetected,
			ExitCode:           &tamperCode,
			VerificationPassed: &passed,
			VerificationOutput: msg,
			TamperDetected:     true,
			ErrorMessage:       fmt.Sprintf("test oracle tampering detected: %s", msg),
			LogBuffer:          fullLog,
		}, &NonRetryableExecutionError{Err: fmt.Errorf("test oracle tampering detected: %s", msg)}
	}
	if err != nil || code != 0 {
		failCode := code
		if failCode == 0 {
			failCode = 1
		}
		errMsg := fmt.Sprintf("test oracle verification failed: %v", err)
		if err == nil {
			errMsg = fmt.Sprintf("test oracle verification exited with code %d", code)
		}
		return store.ExecutionResult{
			Status:       statusFailed,
			ExitCode:     &failCode,
			ErrorMessage: errMsg,
			LogBuffer:    fullLog,
		}, fmt.Errorf("%s", errMsg)
	}

	return store.ExecutionResult{}, nil
}
