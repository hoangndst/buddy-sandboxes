package gateway

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-chi/chi/v5"
	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/gitrepo"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

var dnsSubdomainRegex = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

const (
	sandboxCreationIDAnnotation       = "sandboxes.buddy.io/creation-id"
	sandboxCredentialIDAnnotation     = "sandboxes.buddy.io/credential-id"
	sandboxCreatedByAnnotation        = "sandboxes.buddy.io/created-by"
	sandboxCreatedByNameAnnotation    = "sandboxes.buddy.io/created-by-name"
	gitCredentialRedemptionAnnotation = "sandboxes.buddy.io/git-credential-redemption"
	workspaceMountPath                = "/workspace"
	queryTrue                         = "true"
	queryFalse                        = "false"
	agentLogContainer                 = "agent"
	maxDiagnosticEvents               = 25
)

func validateSandboxName(name string) error {
	if len(name) < 1 || len(name) > 63 {
		return fmt.Errorf("sandbox name must be between 1 and 63 characters")
	}
	if !dnsSubdomainRegex.MatchString(name) {
		return fmt.Errorf("sandbox name must consist of lowercase alphanumeric characters or '-', and must start and end with an alphanumeric character (RFC 1123)")
	}
	return nil
}

func filterAndValidateLabels(userLabels map[string]string) (map[string]string, error) {
	out := map[string]string{
		"app.kubernetes.io/managed-by": "buddy-api",
		"buddy.io/created-at":          strconv.FormatInt(time.Now().Unix(), 10),
	}

	for k, v := range userLabels {
		lowerK := strings.ToLower(k)
		if strings.HasPrefix(lowerK, "buddy.io/") || strings.HasPrefix(lowerK, "kubernetes.io/") || strings.HasPrefix(lowerK, "k8s.io/") {
			return nil, fmt.Errorf("label key %q uses a reserved prefix (buddy.io/, kubernetes.io/, k8s.io/)", k)
		}
		out[k] = v
	}

	return out, nil
}

func generateRandomID(prefix string) string {
	bytes := make([]byte, 6)
	_, _ = rand.Read(bytes)
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(bytes))
}

func newCreationID() (string, error) {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

// AgentReader defines read operations for resolving agents during sandbox creation.
type AgentReader interface {
	GetAgent(ctx context.Context, id string) (*store.Agent, error)
	ListAgents(ctx context.Context) ([]store.Agent, error)
}

// Handlers holds dependency references for REST route handlers.
type sandboxSessionTerminator interface {
	TerminateSandboxSessions(ctx context.Context, namespace, sandboxName, sandboxUID string)
}

type ExternalIdentityReader interface {
	ListExternalIdentities(ctx context.Context, userID string) ([]identity.ExternalIdentityRecord, error)
}

type UserNamespacesReader interface {
	ListUserNamespaces(ctx context.Context, userID string) ([]identity.NamespaceSummary, error)
}

type threadWarmStateSync interface {
	GetThread(ctx context.Context, id string) (*store.Thread, error)
	SyncThreadSuspensionState(ctx context.Context, threadID string, suspend bool, idleTTL time.Duration) error
}

type Handlers struct {
	client              client.Client
	kubeClient          kubernetes.Interface
	remoteExec          RemoteStreamExecutor
	providerCredentials credentials.ProviderCredentialPolicy
	brokerCapabilities  credentials.ProviderCapabilityLifecycle
	gitCredentials      credentials.GitSandboxCredentialService
	sessionTerminator   sandboxSessionTerminator
	agents              AgentReader
	harnesses           HarnessReader
	customHarnesses     CustomHarnessConfig
	externalIdentities  ExternalIdentityReader
	userNamespaces      UserNamespacesReader
	threadWarmSync      threadWarmStateSync
	threadIdleTTL       time.Duration
}

func (h *Handlers) SetThreadWarmStateSync(syncer threadWarmStateSync, idleTTL time.Duration) {
	h.threadWarmSync = syncer
	if idleTTL <= 0 {
		idleTTL = 5 * time.Minute
	}
	h.threadIdleTTL = idleTTL
}

func (h *Handlers) SetExternalIdentityReader(reader ExternalIdentityReader) {
	h.externalIdentities = reader
}

func (h *Handlers) SetUserNamespacesReader(reader UserNamespacesReader) {
	h.userNamespaces = reader
}

func (h *Handlers) SetGitCredentials(store credentials.GitSandboxCredentialService) {
	h.gitCredentials = store
}

func (h *Handlers) SetSessionTerminator(terminator sandboxSessionTerminator) {
	h.sessionTerminator = terminator
}

// SetAgentServices configures agent/harness stores and custom harness settings for interactive sandboxes.
func (h *Handlers) SetAgentServices(agentStore AgentReader, harnessStore HarnessReader, customHarnesses CustomHarnessConfig) {
	h.agents = agentStore
	h.harnesses = harnessStore
	h.customHarnesses = customHarnesses
}

// NewHandlers creates a new Handlers instance.
func NewHandlers(c client.Client, k kubernetes.Interface, remoteExec RemoteStreamExecutor) *Handlers {
	return &Handlers{client: c, kubeClient: k, remoteExec: remoteExec}
}

func (h *Handlers) SetProviderServices(providerCredentials credentials.ProviderCredentialPolicy, brokerCapabilities credentials.ProviderCapabilityLifecycle) {
	h.providerCredentials = providerCredentials
	h.brokerCapabilities = brokerCapabilities
}

// CreateSandboxHandler handles POST /api/v1/sandboxes.
//
//nolint:gocyclo // This handler validates a single create request before translating it to the Kubernetes API.
func (h *Handlers) CreateSandboxHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}

	var req apiv1.CreateSandboxRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, fmt.Sprintf("Invalid request payload: %v", err), http.StatusBadRequest)
		return
	}

	var interactivePlan *agents.InteractivePlan
	var resolvedAgentID string
	if strings.TrimSpace(req.Agent) != "" {
		plan, agentID, statusCode, errMsg := h.prepareAgentSandboxRequest(r.Context(), ns, &req)
		if statusCode != 0 {
			http.Error(w, errMsg, statusCode)
			return
		}
		interactivePlan = plan
		resolvedAgentID = agentID
	} else if req.Image == "" {
		http.Error(w, "image is required", http.StatusBadRequest)
		return
	}
	providerService, providerSupported := credentials.LookupService(req.Provider)
	if req.Provider != "" && (!providerSupported || providerService.Kind != credentials.ServiceKindProvider) {
		http.Error(w, "Unsupported provider", http.StatusBadRequest)
		return
	}
	if req.Model != "" && req.Provider != "" && !providerService.SupportsDefaultModel {
		if interactivePlan == nil {
			http.Error(w, "Selected provider does not support model overrides", http.StatusBadRequest)
			return
		}
		// Agent models are validated by PlanInteractive and passed via InteractiveCommand.
		req.Model = ""
	}
	needsProvider := req.Provider != "" || strings.TrimSpace(req.CredentialID) != ""
	if needsProvider && (h.providerCredentials == nil || h.brokerCapabilities == nil) {
		http.Error(w, "Provider broker is unavailable", http.StatusServiceUnavailable)
		return
	}
	var managedGitRepository *credentials.GitHubRepository
	if req.Workspace != nil && req.Workspace.Git != nil && req.Workspace.Git.SecretRef == "" {
		if repository, err := credentials.ParseGitHubRepository(req.Workspace.Git.URL); err == nil {
			managedGitRepository = &repository
		}
	}
	githubClone := managedGitRepository != nil
	if githubClone {
		// Creation IDs for Git credential bindings are generated only by the API.
		req.CreationID = ""
	}
	if req.CreationID != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(req.CreationID)
		if err != nil || len(decoded) != 16 || base64.RawURLEncoding.EncodeToString(decoded) != req.CreationID {
			http.Error(w, "creationID must be a 16-byte unpadded base64url value", http.StatusBadRequest)
			return
		}
	}
	if req.MaxDurationSeconds != nil && *req.MaxDurationSeconds < 1 {
		http.Error(w, "maxDurationSeconds must be at least 1 when specified", http.StatusBadRequest)
		return
	}
	if req.MaxDurationSeconds != nil && *req.MaxDurationSeconds > sandboxesv1alpha1.MaxActiveDeadlineSeconds {
		http.Error(w, fmt.Sprintf("maxDurationSeconds cannot exceed %d", sandboxesv1alpha1.MaxActiveDeadlineSeconds), http.StatusBadRequest)
		return
	}
	if req.ProviderTokenTTLSeconds != nil {
		maxProviderTTLSec := int64(maxProviderCapabilityTTL / time.Second)
		if *req.ProviderTokenTTLSeconds < 1 {
			http.Error(w, "providerTokenTTLSeconds must be at least 1 when specified", http.StatusBadRequest)
			return
		}
		if *req.ProviderTokenTTLSeconds > maxProviderTTLSec {
			http.Error(w, fmt.Sprintf("providerTokenTTLSeconds cannot exceed %d", maxProviderTTLSec), http.StatusBadRequest)
			return
		}
		if req.MaxDurationSeconds != nil && *req.ProviderTokenTTLSeconds > *req.MaxDurationSeconds {
			http.Error(w, "providerTokenTTLSeconds cannot exceed maxDurationSeconds", http.StatusBadRequest)
			return
		}
	}
	for _, env := range req.Env {
		if sandboxesv1alpha1.IsReservedAgentEnvName(env.Name) || env.Name == "OPENAI_API_KEY" || env.Name == "ANTHROPIC_API_KEY" || env.Name == "BUDDY_PROVIDER_MODE" || env.Name == "ANTHROPIC_BASE_URL" || env.Name == "OPENAI_BASE_URL" {
			http.Error(w, fmt.Sprintf("environment variable %q is reserved by the sandbox controller", env.Name), http.StatusBadRequest)
			return
		}
	}
	if req.Workspace != nil && req.Workspace.Git != nil {
		if err := gitrepo.ValidateSubpath(req.Workspace.Git.Subpath); err != nil {
			http.Error(w, fmt.Sprintf("Invalid Git subpath: %v", err), http.StatusBadRequest)
			return
		}
		if managedGitRepository == nil {
			gitURL, err := url.Parse(req.Workspace.Git.URL)
			unsafeUserinfo := false
			if gitURL != nil && gitURL.User != nil {
				_, hasPassword := gitURL.User.Password()
				unsafeUserinfo = strings.EqualFold(gitURL.Scheme, "http") || strings.EqualFold(gitURL.Scheme, "https") || hasPassword
			}
			if (err != nil && strings.Contains(req.Workspace.Git.URL, "://")) || unsafeUserinfo {
				http.Error(w, "Git repository URLs must not contain userinfo", http.StatusBadRequest)
				return
			}
		}
		if req.Workspace.Git.SecretRef != "" {
			if err := gitrepo.ValidateCredentialURL(req.Workspace.Git.URL); err != nil {
				http.Error(w, fmt.Sprintf("Invalid credentialed Git repository URL: %v", err), http.StatusBadRequest)
				return
			}
		}
	}

	sandboxName := req.Name
	if sandboxName != "" {
		if err := validateSandboxName(sandboxName); err != nil {
			http.Error(w, fmt.Sprintf("Invalid sandbox name: %v", err), http.StatusBadRequest)
			return
		}
	} else {
		sandboxName = generateRandomID("sbx")
	}
	if needsProvider && req.CreationID == "" {
		creationID, err := newCreationID()
		if err != nil {
			http.Error(w, "Unable to create Sandbox", http.StatusInternalServerError)
			return
		}
		req.CreationID = creationID
	}
	principal, hasPrincipal := PrincipalFromContext(r.Context())
	if needsProvider && (!hasPrincipal || principal.ID == "" || ns == "") {
		http.Error(w, "Provider credentials require a user identity", http.StatusForbidden)
		return
	}

	mergedLabels, err := filterAndValidateLabels(req.Labels)
	if err != nil {
		http.Error(w, fmt.Sprintf("Invalid labels: %v", err), http.StatusBadRequest)
		return
	}
	if resolvedAgentID != "" {
		mergedLabels["buddy.io/agent-id"] = resolvedAgentID
	}

	sbx := sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      sandboxName,
			Namespace: ns,
			Labels:    mergedLabels,
			Annotations: func() map[string]string {
				if req.CreationID == "" {
					return nil
				}
				return map[string]string{sandboxCreationIDAnnotation: req.CreationID}
			}(),
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			Image:                 req.Image,
			Command:               req.Command,
			Args:                  req.Args,
			WorkingDir:            req.WorkingDir,
			MaxDurationSeconds:    req.MaxDurationSeconds,
			ShareProcessNamespace: req.ShareProcessNamespace,
			RuntimeClassName:      req.RuntimeClassName,
		},
	}
	setSandboxCreatorAnnotations(&sbx, principal)

	if req.Workspace != nil {
		sbx.Spec.Workspace = sandboxesv1alpha1.WorkspaceSpec{
			Ephemeral: &req.Workspace.Ephemeral,
			MountPath: req.Workspace.MountPath,
		}
		if req.Workspace.Git != nil {
			sbx.Spec.Workspace.Git = &sandboxesv1alpha1.GitRepositorySpec{
				URL:      req.Workspace.Git.URL,
				Revision: req.Workspace.Git.Revision,
				Depth:    req.Workspace.Git.Depth,
				Subpath:  req.Workspace.Git.Subpath,
			}
			if req.Workspace.Git.SecretRef != "" {
				sbx.Spec.Workspace.Git.SecretRef = &corev1.LocalObjectReference{
					Name: req.Workspace.Git.SecretRef,
				}
			}
		}
		if req.Workspace.PersistentVolumeClaim != nil {
			sbx.Spec.Workspace.PersistentVolumeClaim = &sandboxesv1alpha1.PersistentVolumeClaimWorkspace{
				ClaimName: req.Workspace.PersistentVolumeClaim.ClaimName,
				ReadOnly:  req.Workspace.PersistentVolumeClaim.ReadOnly,
			}
		}
	} else {
		ephemeral := true
		sbx.Spec.Workspace = sandboxesv1alpha1.WorkspaceSpec{
			Ephemeral: &ephemeral,
			MountPath: workspaceMountPath,
		}
	}

	if req.Network != nil {
		sbx.Spec.Network = sandboxesv1alpha1.NetworkSpec{
			AllowAPIBroker:       req.Network.AllowAPIBroker,
			AllowInternetWeb:     boolPtr(req.Network.AllowInternetWeb),
			AllowDNS:             boolPtr(req.Network.AllowDNS),
			BlockClusterInternal: boolPtr(req.Network.BlockClusterInternal),
			BlockMetadataService: boolPtr(req.Network.BlockMetadataService),
			AllowedDomains:       req.Network.AllowedDomains,
		}
	} else {
		sbx.Spec.Network = sandboxesv1alpha1.NetworkSpec{
			AllowInternetWeb:     boolPtr(true),
			AllowDNS:             boolPtr(true),
			BlockClusterInternal: boolPtr(true),
			BlockMetadataService: boolPtr(true),
		}
	}

	if req.Resources != nil {
		resList := corev1.ResourceRequirements{
			Limits:   corev1.ResourceList{},
			Requests: corev1.ResourceList{},
		}
		for k, v := range req.Resources.Limits {
			q, err := resource.ParseQuantity(v)
			if err != nil {
				http.Error(w, fmt.Sprintf("Invalid resource limit for %s: %v", k, err), http.StatusBadRequest)
				return
			}
			resList.Limits[corev1.ResourceName(k)] = q
		}
		for k, v := range req.Resources.Requests {
			q, err := resource.ParseQuantity(v)
			if err != nil {
				http.Error(w, fmt.Sprintf("Invalid resource request for %s: %v", k, err), http.StatusBadRequest)
				return
			}
			resList.Requests[corev1.ResourceName(k)] = q
		}
		sbx.Spec.Resources = resList
	}

	if len(req.Env) > 0 {
		for _, e := range req.Env {
			sbx.Spec.Env = append(sbx.Spec.Env, corev1.EnvVar{
				Name:  e.Name,
				Value: e.Value,
			})
		}
	}
	var capabilityHash []byte
	var gitBinding credentials.GitBinding
	var hasGitBinding bool
	if githubClone && h.gitCredentials != nil {
		if !hasPrincipal || principal.ID == "" || ns == "" {
			http.Error(w, "Git credentials require a user identity", http.StatusForbidden)
			return
		}
		creationID, err := newCreationID()
		if err != nil {
			http.Error(w, "Unable to create Sandbox", http.StatusInternalServerError)
			return
		}
		req.CreationID = creationID
		if sbx.Annotations == nil {
			sbx.Annotations = make(map[string]string)
		}
		sbx.Annotations[sandboxCreationIDAnnotation] = creationID
		gitBinding, hasGitBinding, err = h.gitCredentials.PrepareBinding(r.Context(), principal.ID, ns, sandboxName, creationID, *managedGitRepository)
		if err != nil {
			http.Error(w, "Unable to resolve GitHub credentials", http.StatusServiceUnavailable)
			return
		}
		if hasGitBinding {
			sbx.Annotations[gitCredentialRedemptionAnnotation] = queryTrue
		}
	}
	if needsProvider {
		hash, err := BuildProviderBinding(r.Context(), h.providerCredentials, h.brokerCapabilities, ProviderBindingParams{
			UserID:                  principal.ID,
			Namespace:               ns,
			SandboxName:             sandboxName,
			CreationID:              req.CreationID,
			Provider:                req.Provider,
			CredentialID:            strings.TrimSpace(req.CredentialID),
			Model:                   req.Model,
			MaxDurationSeconds:      req.MaxDurationSeconds,
			ProviderTokenTTLSeconds: req.ProviderTokenTTLSeconds,
		}, &sbx)
		if err != nil {
			var pErr *ProviderBindingError
			if errors.As(err, &pErr) {
				http.Error(w, pErr.Message, pErr.StatusCode)
			} else {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
		capabilityHash = hash
	}

	if err := applyMCPServers(&sbx, req.MCPServers); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := h.client.Create(r.Context(), &sbx); err != nil {
		if hasGitBinding {
			created := &sandboxesv1alpha1.Sandbox{}
			getErr := h.client.Get(r.Context(), client.ObjectKey{Namespace: ns, Name: sandboxName}, created)
			if getErr == nil && created.Annotations[sandboxCreationIDAnnotation] == gitBinding.CreationID && created.UID != "" {
				if bindErr := h.gitCredentials.Bind(r.Context(), gitBinding.ID, string(created.UID)); bindErr == nil {
					sbx = *created
					hasGitBinding = false
				} else {
					_ = h.gitCredentials.RollbackBinding(r.Context(), gitBinding.ID)
					http.Error(w, "Unable to bind GitHub credentials to Sandbox", http.StatusServiceUnavailable)
					return
				}
			} else if getErr != nil && !apierrors.IsNotFound(getErr) {
				http.Error(w, "Unable to confirm Sandbox creation", http.StatusServiceUnavailable)
				return
			} else {
				_ = h.gitCredentials.RollbackBinding(r.Context(), gitBinding.ID)
				hasGitBinding = false
			}
		}
		if hasGitBinding {
			http.Error(w, "Unable to confirm Sandbox creation", http.StatusServiceUnavailable)
			return
		}
		if sbx.UID == "" {
			if len(capabilityHash) > 0 {
				_ = h.brokerCapabilities.Revoke(r.Context(), capabilityHash)
			}
			if apierrors.IsAlreadyExists(err) {
				http.Error(w, fmt.Sprintf("Sandbox %s already exists", sandboxName), http.StatusConflict)
				return
			}
			http.Error(w, fmt.Sprintf("Failed to create sandbox custom resource: %v", err), http.StatusInternalServerError)
			return
		}
	}
	if len(capabilityHash) > 0 {
		if err := h.brokerCapabilities.Activate(r.Context(), capabilityHash, string(sbx.UID)); err != nil {
			_ = h.brokerCapabilities.Revoke(r.Context(), capabilityHash)
			_ = h.client.Delete(r.Context(), &sbx)
			http.Error(w, "Unable to activate provider capability", http.StatusServiceUnavailable)
			return
		}
	}
	if hasGitBinding {
		if err := h.gitCredentials.Bind(r.Context(), gitBinding.ID, string(sbx.UID)); err != nil {
			_ = h.gitCredentials.RollbackBinding(r.Context(), gitBinding.ID)
			_ = h.client.Delete(r.Context(), &sbx)
			http.Error(w, "Unable to bind GitHub credentials to Sandbox", http.StatusServiceUnavailable)
			return
		}
	}

	resp := mapSandboxToResponse(&sbx)
	h.enrichSandboxResponse(r.Context(), ns, &resp)
	if interactivePlan != nil {
		resp.InteractiveCommand = interactivePlan.InteractiveCommand
		resp.TaskPromptArgs = interactivePlan.TaskPromptArgs
		resp.TaskPassthroughPrefixes = interactivePlan.TaskPassthroughPrefixes
		resp.InitWorkspaceGit = interactivePlan.InitWorkspaceGit
	}
	SetAuditResource(r.Context(), sbx.Name, sbx.Name)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(resp)
}

func (h *Handlers) prepareAgentSandboxRequest(
	ctx context.Context, ns string, req *apiv1.CreateSandboxRequest,
) (*agents.InteractivePlan, string, int, string) {
	if strings.TrimSpace(req.Image) != "" {
		return nil, "", http.StatusBadRequest, "image cannot be specified when agent is set"
	}
	if h.agents == nil {
		return nil, "", http.StatusServiceUnavailable, "Agent store is unavailable"
	}
	principal, hasPrincipal := PrincipalFromContext(ctx)
	if !hasPrincipal || principal.ID == "" || ns == "" {
		return nil, "", http.StatusForbidden, "Agent sandboxes require a user identity"
	}

	agentRecord, status, errMsg := h.lookupAgentForSandbox(ctx, principal, ns, strings.TrimSpace(req.Agent))
	if status != 0 {
		return nil, "", status, errMsg
	}
	if !agents.CanViewAgent(principal, ns, agentRecord) {
		return nil, "", http.StatusForbidden, fmt.Sprintf("Forbidden: cannot use agent %q", req.Agent)
	}
	if !agentRecord.Enabled {
		return nil, "", http.StatusBadRequest, fmt.Sprintf("Agent %q is disabled", agentRecord.ID)
	}
	if !agents.CanUseAgent(principal, ns, agentRecord) {
		return nil, "", http.StatusForbidden, fmt.Sprintf("Forbidden: cannot use agent %q", req.Agent)
	}

	harnessSpec, status, errMsg := h.resolveHarnessForSandbox(ctx, ns, agentRecord)
	if status != 0 {
		return nil, "", status, errMsg
	}

	credOverridden := req.CredentialID != "" &&
		(agentRecord.CredentialID == nil || strings.TrimSpace(req.CredentialID) != strings.TrimSpace(*agentRecord.CredentialID))
	if req.CredentialID == "" && agentRecord.CredentialID != nil && strings.TrimSpace(*agentRecord.CredentialID) != "" {
		req.CredentialID = strings.TrimSpace(*agentRecord.CredentialID)
	}
	agentSpec := agents.AgentFromStore(agentRecord)
	if req.CredentialID != "" && h.providerCredentials != nil {
		type idLookup interface {
			GetByIDInNamespace(context.Context, string, string, string, string) (credentials.Metadata, error)
		}
		if lookup, ok := any(h.providerCredentials).(idLookup); ok {
			meta, credErr := lookup.GetByIDInNamespace(ctx, req.CredentialID, principal.ID, ns, req.Name)
			if credErr != nil {
				return nil, "", http.StatusConflict, "Referenced provider credential was not found or is not accessible"
			}
			agentSpec.Provider = meta.Service
			if strings.TrimSpace(meta.DefaultModel) != "" && (credOverridden || strings.TrimSpace(agentSpec.Model) == "") {
				agentSpec.Model = strings.TrimSpace(meta.DefaultModel)
			}
		}
	}

	plan, err := agents.PlanInteractive(agentSpec, harnessSpec, agents.InteractiveOptions{
		ModelOverride: req.Model,
	})
	if err != nil {
		return nil, "", http.StatusBadRequest, err.Error()
	}

	if err := applyInteractivePlanToRequest(req, plan, h.customHarnesses); err != nil {
		return nil, "", http.StatusBadRequest, err.Error()
	}
	return &plan, agentRecord.ID, 0, ""
}

func (h *Handlers) lookupAgentForSandbox(
	ctx context.Context, principal identity.Principal, ns, rawAgent string,
) (*store.Agent, int, string) {
	agentRecord, err := h.agents.GetAgent(ctx, rawAgent)
	if err == nil {
		return agentRecord, 0, ""
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, http.StatusInternalServerError, msgInternalServerError
	}

	list, listErr := h.agents.ListAgents(ctx)
	if listErr != nil {
		return nil, http.StatusInternalServerError, msgInternalServerError
	}
	var matched *store.Agent
	for i := range list {
		candidate := list[i]
		if !strings.EqualFold(strings.TrimSpace(candidate.Name), rawAgent) {
			continue
		}
		if !agents.CanViewAgent(principal, ns, &candidate) {
			continue
		}
		if matched == nil || (candidate.OwnerKind != agents.OwnerKindPlatform && matched.OwnerKind == agents.OwnerKindPlatform) {
			copyCandidate := candidate
			matched = &copyCandidate
		}
	}
	if matched == nil {
		return nil, http.StatusNotFound, fmt.Sprintf("Agent %q not found", rawAgent)
	}
	return matched, 0, ""
}

func (h *Handlers) resolveHarnessForSandbox(
	ctx context.Context, ns string, agentRecord *store.Agent,
) (*agents.HarnessSpec, int, string) {
	harnessID := agents.CanonicalHarnessID(agentRecord.HarnessType)
	if agentRecord.HarnessID != nil && strings.TrimSpace(*agentRecord.HarnessID) != "" {
		harnessID = strings.TrimSpace(*agentRecord.HarnessID)
	}
	if h.harnesses == nil {
		builtin, ok := agents.BuiltinHarness(harnessID)
		if !ok {
			return nil, http.StatusBadRequest, fmt.Sprintf("Harness %q not found", harnessID)
		}
		spec := agents.ResolveHarness(builtin)
		spec.RequirePinnedDigests = h.customHarnesses.RequirePinnedDigests
		return spec, 0, ""
	}

	rec, err := h.harnesses.GetHarness(ctx, harnessID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, http.StatusBadRequest, fmt.Sprintf("Harness %q not found", harnessID)
		}
		return nil, http.StatusInternalServerError, msgInternalServerError
	}
	if !rec.Enabled {
		return nil, http.StatusBadRequest, fmt.Sprintf("Harness %q is disabled", rec.ID)
	}
	if !rec.Builtin && !h.customHarnesses.Enabled {
		return nil, http.StatusForbidden, msgCustomHarnessesDisabled
	}
	if len(rec.AllowedNamespaces) > 0 && !slices.Contains(rec.AllowedNamespaces, ns) {
		return nil, http.StatusForbidden, fmt.Sprintf("Harness %q is not allowed in namespace %q", rec.ID, ns)
	}
	if !rec.Builtin {
		if strings.TrimSpace(h.customHarnesses.RuntimeClassName) == "" || len(h.customHarnesses.RegistryAllowlist) == 0 {
			return nil, http.StatusServiceUnavailable, "Custom harness runtime class and registry allowlist are not configured"
		}
		if err := agents.ValidateCustomImage(rec.Image, h.customHarnesses.RegistryAllowlist); err != nil {
			return nil, http.StatusBadRequest, fmt.Sprintf("Custom harness %q image failed validation: %v", rec.ID, err)
		}
		if err := agents.ValidateEntrypoint(rec.Entrypoint); err != nil {
			return nil, http.StatusBadRequest, fmt.Sprintf("Custom harness %q entrypoint failed validation: %v", rec.ID, err)
		}
	}

	return agents.ResolveHarness(&agents.HarnessSpec{
		ID:                   rec.ID,
		Name:                 rec.Name,
		Image:                rec.Image,
		Entrypoint:           rec.Entrypoint,
		Provider:             rec.Provider,
		RequiresWorkspace:    rec.RequiresWorkspace,
		ModelAllowlist:       rec.ModelAllowlist,
		AllowedNamespaces:    rec.AllowedNamespaces,
		Builtin:              rec.Builtin,
		SpecVersion:          rec.SpecVersion,
		RequirePinnedDigests: h.customHarnesses.RequirePinnedDigests,
	}), 0, ""
}

const msgCustomHarnessesDisabled = "Custom harnesses are disabled"

func applyInteractivePlanToRequest(
	req *apiv1.CreateSandboxRequest,
	plan agents.InteractivePlan,
	customCfg CustomHarnessConfig,
) error {
	req.Image = plan.Image
	if plan.Provider != "" {
		if req.Provider != "" && !strings.EqualFold(strings.TrimSpace(req.Provider), plan.Provider) {
			return fmt.Errorf("provider %q does not match agent harness provider %q", req.Provider, plan.Provider)
		}
		req.Provider = plan.Provider
		if req.Network == nil {
			req.Network = &apiv1.NetworkSpec{
				AllowInternetWeb:     true,
				AllowDNS:             true,
				BlockClusterInternal: true,
				BlockMetadataService: true,
			}
		}
		req.Network.AllowAPIBroker = true
	}
	if len(req.Command) == 0 {
		req.Command = plan.ContainerCommand
	}
	if req.MaxDurationSeconds == nil && plan.TimeoutSeconds > 0 {
		dur := int64(plan.TimeoutSeconds)
		req.MaxDurationSeconds = &dur
	}
	if plan.IsCustomHarness {
		rc := strings.TrimSpace(customCfg.RuntimeClassName)
		req.RuntimeClassName = &rc
		req.Command = []string{"/opt/buddy/bin/buddy-runner", "wait"}
		req.Args = nil
		req.Network = &apiv1.NetworkSpec{
			AllowAPIBroker:       true,
			AllowInternetWeb:     false,
			AllowDNS:             true,
			BlockClusterInternal: true,
			BlockMetadataService: true,
		}
	}
	if len(plan.Env) > 0 {
		existing := make(map[string]bool, len(req.Env))
		for _, e := range req.Env {
			existing[e.Name] = true
		}
		for k, v := range plan.Env {
			if !existing[k] {
				req.Env = append(req.Env, apiv1.EnvVar{Name: k, Value: v})
			}
		}
	}
	return nil
}

// ListSandboxesHandler handles GET /api/v1/sandboxes.
func (h *Handlers) ListSandboxesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}

	var sbxList sandboxesv1alpha1.SandboxList
	if err := h.client.List(r.Context(), &sbxList, client.InNamespace(ns)); err != nil {
		http.Error(w, fmt.Sprintf("Failed to list sandboxes: %v", err), http.StatusInternalServerError)
		return
	}

	resp := apiv1.ListSandboxesResponse{
		Items: make([]apiv1.SandboxResponse, 0, len(sbxList.Items)),
		Total: len(sbxList.Items),
	}

	for i := range sbxList.Items {
		resp.Items = append(resp.Items, mapSandboxToResponse(&sbxList.Items[i]))
	}
	h.enrichSandboxResponses(r.Context(), ns, resp.Items)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// GetSandboxHandler handles GET /api/v1/sandboxes/{id}.
func (h *Handlers) GetSandboxHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}

	id := extractIDFromRequest(r)
	if id == "" {
		http.Error(w, "Missing sandbox ID", http.StatusBadRequest)
		return
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, fmt.Sprintf("Sandbox %s not found", id), http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Failed to get sandbox: %v", err), http.StatusInternalServerError)
		return
	}

	resp := mapSandboxToResponse(&sbx)
	h.enrichSandboxResponse(r.Context(), ns, &resp)
	mountPath, readOnly, err := h.resolveEffectiveWorkspace(r.Context(), ns, &sbx)
	if err == nil {
		resp.EffectiveWorkspace = &apiv1.EffectiveWorkspace{MountPath: mountPath, ReadOnly: readOnly}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// DeleteSandboxHandler handles DELETE /api/v1/sandboxes/{id}.
func (h *Handlers) DeleteSandboxHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}

	id := extractIDFromRequest(r)
	if id == "" {
		http.Error(w, "Missing sandbox ID", http.StatusBadRequest)
		return
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, fmt.Sprintf("Sandbox %s not found", id), http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Failed to get sandbox: %v", err), http.StatusInternalServerError)
		return
	}

	if err := h.client.Delete(r.Context(), &sbx); err != nil {
		http.Error(w, fmt.Sprintf("Failed to delete sandbox: %v", err), http.StatusInternalServerError)
		return
	}
	h.revokeProviderCapabilities(r.Context(), ns, id, sbx.Annotations[sandboxCreationIDAnnotation])
	if h.gitCredentials != nil {
		_ = h.gitCredentials.RevokeSandbox(r.Context(), ns, id, string(sbx.UID), sbx.Annotations[sandboxCreationIDAnnotation])
	}
	if h.sessionTerminator != nil {
		h.sessionTerminator.TerminateSandboxSessions(r.Context(), ns, id, string(sbx.UID))
	}

	w.WriteHeader(http.StatusNoContent)
}

// SetSandboxSuspensionHandler records suspend/resume desired state.
func (h *Handlers) SetSandboxSuspensionHandler(w http.ResponseWriter, r *http.Request, suspend bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}
	id := extractIDFromRequest(r)
	if id == "" {
		http.Error(w, "Missing sandbox ID", http.StatusBadRequest)
		return
	}
	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, fmt.Sprintf("Sandbox %s not found", id), http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Failed to get sandbox: %v", err), http.StatusInternalServerError)
		return
	}
	if sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseSucceeded || sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
		http.Error(w, "Sandbox is terminal and cannot be suspended or resumed", http.StatusConflict)
		return
	}
	if !gatewayWorkspaceSupportsSuspension(&sbx) {
		http.Error(w, "Suspension requires a writable PVC-backed workspace", http.StatusConflict)
		return
	}
	threadID := resolveSandboxThreadID(&sbx)
	if threadID != "" && h.threadWarmSync != nil {
		if th, err := h.threadWarmSync.GetThread(r.Context(), threadID); err == nil && th != nil {
			switch th.WarmState {
			case store.ThreadWarmStateWaking, store.ThreadWarmStateRunningTurn, store.ThreadWarmStateSuspending:
				http.Error(w, "Thread sandbox has an active or transitioning turn; retry once idle", http.StatusConflict)
				return
			}
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			slog.Warn("failed to check thread warm state before sandbox suspension change",
				"namespace", ns, "sandbox", id, "thread_id", threadID, "error", err)
		}
	}
	if sbx.Spec.Suspend != suspend {
		sbx.Spec.Suspend = suspend
		if err := h.client.Update(r.Context(), &sbx); err != nil {
			if apierrors.IsConflict(err) {
				http.Error(w, "Sandbox changed concurrently; retry the request", http.StatusConflict)
				return
			}
			http.Error(w, fmt.Sprintf("Failed to update sandbox: %v", err), http.StatusInternalServerError)
			return
		}
	}
	if threadID != "" && h.threadWarmSync != nil {
		if err := h.threadWarmSync.SyncThreadSuspensionState(r.Context(), threadID, suspend, h.threadIdleTTL); err != nil {
			slog.Warn("failed to sync thread warm_state after sandbox suspension change",
				"namespace", ns, "sandbox", id, "thread_id", threadID, "suspend", suspend, "error", err)
		}
	}
	if suspend {
		h.revokeProviderCapabilities(r.Context(), ns, id, sbx.Annotations[sandboxCreationIDAnnotation])
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	resp := mapSandboxToResponse(&sbx)
	h.enrichSandboxResponse(r.Context(), ns, &resp)
	_ = json.NewEncoder(w).Encode(resp)
}

func resolveSandboxThreadID(sbx *sandboxesv1alpha1.Sandbox) string {
	if sbx == nil {
		return ""
	}
	if tid := strings.TrimSpace(sbx.Labels[labelThreadID]); tid != "" {
		return tid
	}
	if strings.HasPrefix(sbx.Name, threadSandboxPrefix) {
		return strings.TrimPrefix(sbx.Name, "sbx-")
	}
	return ""
}

func (h *Handlers) revokeProviderCapabilities(ctx context.Context, namespace, name, creationID string) {
	if h.brokerCapabilities != nil && creationID != "" {
		_ = h.brokerCapabilities.RevokeSandbox(ctx, namespace, name, creationID)
	}
}

func gatewayWorkspaceSupportsSuspension(sbx *sandboxesv1alpha1.Sandbox) bool {
	if sbx.Spec.WorkspaceRef != nil {
		return true
	}
	workspace := sbx.Spec.Workspace
	if pvc := workspace.PersistentVolumeClaim; pvc != nil && pvc.ClaimName != "" {
		return !pvc.ReadOnly
	}
	return !workspaceIsEphemeral(workspace) && workspace.Size != ""
}

func workspaceIsEphemeral(workspace sandboxesv1alpha1.WorkspaceSpec) bool {
	return workspace.Ephemeral == nil || *workspace.Ephemeral
}

func sandboxSuspensionBlocksPodAccess(sbx *sandboxesv1alpha1.Sandbox) bool {
	if sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseSucceeded || sbx.Status.Phase == sandboxesv1alpha1.SandboxPhaseFailed {
		return false
	}
	return sbx.Spec.Suspend || (sbx.Status.SuspensionPhase != "" && sbx.Status.SuspensionPhase != sandboxesv1alpha1.SuspensionPhaseNone)
}

func rejectSuspendedPodAccess(w http.ResponseWriter, sbx *sandboxesv1alpha1.Sandbox) bool {
	if !sandboxSuspensionBlocksPodAccess(sbx) {
		return false
	}
	http.Error(w, "Sandbox is suspended or transitioning; resume it before accessing the Pod", http.StatusConflict)
	return true
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// LogsHandler handles GET /api/v1/sandboxes/{id}/logs.
func (h *Handlers) LogsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		writeJSONError(w, http.StatusUnauthorized, "Tenant namespace not resolved")
		return
	}

	id := extractIDFromRequest(r)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing sandbox ID")
		return
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			writeJSONError(w, http.StatusNotFound, fmt.Sprintf("Sandbox %s not found", id))
			return
		}
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to get sandbox: %v", err))
		return
	}
	if sandboxSuspensionBlocksPodAccess(&sbx) {
		writeJSONError(w, http.StatusConflict, "Sandbox is suspended or transitioning; resume it before accessing the Pod")
		return
	}

	podName := sbx.Status.PodName
	if podName == "" {
		podName = sbx.Name
	}

	follow := r.URL.Query().Get("follow") == queryTrue
	previous := r.URL.Query().Get("previous") == queryTrue
	tailStr := r.URL.Query().Get("tailLines")
	var tailLines *int64
	if tailStr != "" {
		if t, err := strconv.ParseInt(tailStr, 10, 64); err == nil && t > 0 {
			tailLines = &t
		}
	}
	timestamps := r.URL.Query().Get("timestamps") == queryTrue
	containerName := r.URL.Query().Get("container")
	if containerName == "" {
		containerName = agentLogContainer
	}

	if h.kubeClient != nil {
		pod, err := h.kubeClient.CoreV1().Pods(ns).Get(r.Context(), podName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				writeJSONError(w, http.StatusNotFound, fmt.Sprintf("Pod %s not found", podName))
				return
			}
			writeJSONError(w, http.StatusBadGateway, fmt.Sprintf("Failed to get pod %s: %v", podName, err))
			return
		}
		if !podHasContainer(pod, containerName) {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("Container %q not found in pod %s", containerName, podName))
			return
		}
		if !previous {
			if waitingMsg := waitingContainerMessage(pod, containerName); waitingMsg != "" {
				writeJSONError(w, http.StatusConflict, waitingMsg)
				return
			}
		} else if containerRestartCount(pod, containerName) == 0 {
			writeJSONError(w, http.StatusNotFound, fmt.Sprintf("No previous terminated logs for container %q (restartCount is 0)", containerName))
			return
		}

		logOpts := &corev1.PodLogOptions{
			Container:  containerName,
			Follow:     follow,
			Previous:   previous,
			TailLines:  tailLines,
			Timestamps: timestamps,
		}

		stream, err := h.kubeClient.CoreV1().Pods(ns).GetLogs(podName, logOpts).Stream(r.Context())
		if err != nil {
			status := http.StatusBadGateway
			if apierrors.IsNotFound(err) || strings.Contains(err.Error(), "previous terminated container") {
				status = http.StatusNotFound
			} else if apierrors.IsBadRequest(err) {
				status = http.StatusBadRequest
			}
			writeJSONError(w, status, fmt.Sprintf("Failed to get logs for pod %s: %v", podName, err))
			return
		}
		defer func() { _ = stream.Close() }()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		if follow {
			if flusher, ok := w.(http.Flusher); ok {
				buf := make([]byte, 4096)
				for {
					n, readErr := stream.Read(buf)
					if n > 0 {
						_, _ = w.Write(buf[:n])
						flusher.Flush()
					}
					if readErr != nil {
						break
					}
				}
				return
			}
		}
		_, _ = io.Copy(w, stream)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, "[sandbox %s] status: %s\n", id, sbx.Status.Phase)
}

// GetSandboxDiagnosticsHandler handles GET /api/v1/sandboxes/{name}/diagnostics.
func (h *Handlers) GetSandboxDiagnosticsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		writeJSONError(w, http.StatusUnauthorized, "Tenant namespace not resolved")
		return
	}

	id := extractIDFromRequest(r)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing sandbox ID")
		return
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			writeJSONError(w, http.StatusNotFound, fmt.Sprintf("Sandbox %s not found", id))
			return
		}
		writeJSONError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to get sandbox: %v", err))
		return
	}

	podName := sbx.Status.PodName
	if podName == "" {
		podName = sbx.Name
	}

	resp := apiv1.SandboxDiagnosticsResponse{
		SandboxName: sbx.Name,
		Namespace:   ns,
		PodName:     podName,
		Containers:  []apiv1.ContainerDiagnostic{},
		Events:      []apiv1.PodEventDiagnostic{},
	}

	if h.kubeClient != nil {
		var podUID types.UID
		pod, err := h.kubeClient.CoreV1().Pods(ns).Get(r.Context(), podName, metav1.GetOptions{})
		if err != nil {
			if !apierrors.IsNotFound(err) {
				writeJSONError(w, http.StatusBadGateway, fmt.Sprintf("Failed to get pod %s: %v", podName, err))
				return
			}
		} else {
			podUID = pod.UID
			resp.PodPhase = string(pod.Status.Phase)
			resp.Containers = buildContainerDiagnostics(pod)
		}

		eventList, err := h.kubeClient.CoreV1().Events(ns).List(r.Context(), metav1.ListOptions{
			FieldSelector: "involvedObject.name=" + podName,
		})
		if err != nil {
			if !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
				writeJSONError(w, http.StatusBadGateway, fmt.Sprintf("Failed to list events for pod %s: %v", podName, err))
				return
			}
		} else {
			resp.Events = buildPodEventDiagnostics(eventList.Items, podName, podUID)
		}
	}

	writeJSON(w, http.StatusOK, resp)
}

// WhoAmIHandler handles GET /api/v1/auth/whoami.
func (h *Handlers) WhoAmIHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ns, _ := TenantNamespaceFromContext(r.Context())
	principal, hasPrincipal := PrincipalFromContext(r.Context())
	if ns == "" && (!hasPrincipal || principal.ID == "") {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}

	resp := apiv1.WhoAmIResponse{
		User:      "developer",
		Namespace: ns,
		Roles:     []string{"developer"},
		AuthMode:  "bearer-token",
	}
	if ns != "" {
		resp.ActiveNamespace = ns
	}
	if nsRole, ok := NamespaceRoleFromContext(r.Context()); ok && nsRole != "" {
		resp.ActiveNamespaceRole = nsRole
	}
	if hasPrincipal {
		resp.ID = principal.ID
		resp.Email = principal.Email
		resp.User = principal.DisplayName
		resp.Role = string(principal.Role)
		resp.Roles = []string{string(principal.Role)}
		if principal.ID != "" && h.externalIdentities != nil {
			linked, err := h.externalIdentities.ListExternalIdentities(r.Context(), principal.ID)
			if err != nil {
				http.Error(w, "Unable to load linked identities", http.StatusServiceUnavailable)
				return
			}
			for _, item := range linked {
				resp.ExternalIdentities = append(resp.ExternalIdentities, apiv1.ExternalIdentitySummary{
					Provider: item.Provider,
					Login:    item.Login,
				})
			}
		}
		if principal.ID != "" && h.userNamespaces != nil {
			namespaces, err := h.userNamespaces.ListUserNamespaces(r.Context(), principal.ID)
			if err != nil {
				http.Error(w, "Unable to load namespaces", http.StatusServiceUnavailable)
				return
			}
			for _, item := range namespaces {
				resp.Namespaces = append(resp.Namespaces, namespaceSummaryToAPI(item))
				if item.Name == ns && item.DisplayName != "" {
					resp.ActiveNamespaceDisplayName = item.DisplayName
				}
			}
			type userQuotaReader interface {
				GetUserNamespaceQuota(context.Context, string) (int, int, *int, error)
			}
			if qr, ok := h.userNamespaces.(userQuotaReader); ok {
				if owned, effectiveMax, override, err := qr.GetUserNamespaceQuota(r.Context(), principal.ID); err == nil {
					resp.OwnedNamespaces = owned
					resp.EffectiveMaxOwnedNamespaces = effectiveMax
					resp.MaxOwnedNamespaces = override
				}
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

// UploadHandler handles POST /api/v1/sandboxes/{id}/upload.
func (h *Handlers) UploadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}

	id := extractIDFromRequest(r)
	if id == "" {
		http.Error(w, "Missing sandbox ID", http.StatusBadRequest)
		return
	}

	destPath := r.URL.Query().Get("path")
	if destPath == "" {
		destPath = workspaceMountPath
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, fmt.Sprintf("Sandbox %s not found", id), http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Failed to get sandbox: %v", err), http.StatusInternalServerError)
		return
	}
	if rejectSuspendedPodAccess(w, &sbx) {
		return
	}

	if sbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning {
		http.Error(w, fmt.Sprintf("Sandbox is in phase %s, must be Running to upload files", sbx.Status.Phase), http.StatusConflict)
		return
	}

	podName := sbx.Status.PodName
	if podName == "" {
		podName = sbx.Name
	}

	if h.remoteExec == nil {
		http.Error(w, "Remote execution is not configured on gateway", http.StatusInternalServerError)
		return
	}

	cmd := []string{"sh", "-c", "mkdir -p \"$1\" && umask 000 && exec tar -xf - -C \"$1\"", "--", destPath}
	if archiveName := r.URL.Query().Get("file"); archiveName != "" {
		if path.Base(archiveName) != archiveName || archiveName == "." || archiveName == "/" {
			http.Error(w, "Invalid upload filename", http.StatusBadRequest)
			return
		}
		fileScript := `set -e
DEST="$1"
NAME="$2"
if [ -d "$DEST" ]; then
  umask 000
  exec tar -xf - -C "$DEST"
fi
PARENT=$(dirname "$DEST")
mkdir -p "$PARENT"
TMP=$(mktemp -d "$PARENT/.buddy-upload.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
umask 000
tar -xf - -C "$TMP"
if [ ! -f "$TMP/$NAME" ]; then
  echo "archive does not contain expected file $NAME" >&2
  exit 1
fi
mv "$TMP/$NAME" "$DEST"
`
		cmd = []string{"sh", "-c", fileScript, "--", destPath, archiveName}
	} else if archiveName := r.URL.Query().Get("directory"); archiveName != "" {
		if path.Base(archiveName) != archiveName || archiveName == "." || archiveName == "/" {
			http.Error(w, "Invalid upload directory name", http.StatusBadRequest)
			return
		}
		directoryScript := `set -e
DEST="$1"
NAME="$2"
if [ -d "$DEST" ]; then
  umask 000
  exec tar -xf - -C "$DEST"
fi
PARENT=$(dirname "$DEST")
mkdir -p "$PARENT"
TMP=$(mktemp -d "$PARENT/.buddy-upload.XXXXXX")
trap 'rm -rf "$TMP"' EXIT
umask 000
tar -xf - -C "$TMP"
if [ ! -d "$TMP/$NAME" ]; then
  echo "archive does not contain expected directory $NAME" >&2
  exit 1
fi
mv "$TMP/$NAME" "$DEST"
`
		cmd = []string{"sh", "-c", directoryScript, "--", destPath, archiveName}
	}
	var stderrBuf strings.Builder
	exitCode, err := h.remoteExec.StreamExec(r.Context(), ns, podName, cmd, false, r.Body, nil, &stderrBuf, nil)
	if err != nil || exitCode != 0 {
		errMsg := strings.TrimSpace(stderrBuf.String())
		if errMsg == "" && err != nil {
			errMsg = err.Error()
		}
		http.Error(w, fmt.Sprintf("Upload failed (exit code %d): %s", exitCode, errMsg), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status": "uploaded",
		"path":   destPath,
	})
}

// DownloadHandler handles GET /api/v1/sandboxes/{id}/download.
func (h *Handlers) DownloadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	ns, ok := TenantNamespaceFromContext(r.Context())
	if !ok || ns == "" {
		http.Error(w, "Tenant namespace not resolved", http.StatusUnauthorized)
		return
	}

	id := extractIDFromRequest(r)
	if id == "" {
		http.Error(w, "Missing sandbox ID", http.StatusBadRequest)
		return
	}

	srcPath := r.URL.Query().Get("path")
	if srcPath == "" {
		srcPath = workspaceMountPath
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := h.client.Get(r.Context(), types.NamespacedName{Namespace: ns, Name: id}, &sbx); err != nil {
		if apierrors.IsNotFound(err) {
			http.Error(w, fmt.Sprintf("Sandbox %s not found", id), http.StatusNotFound)
			return
		}
		http.Error(w, fmt.Sprintf("Failed to get sandbox: %v", err), http.StatusInternalServerError)
		return
	}
	if rejectSuspendedPodAccess(w, &sbx) {
		return
	}

	if sbx.Status.Phase != sandboxesv1alpha1.SandboxPhaseRunning {
		http.Error(w, fmt.Sprintf("Sandbox is in phase %s, must be Running to download files", sbx.Status.Phase), http.StatusConflict)
		return
	}

	podName := sbx.Status.PodName
	if podName == "" {
		podName = sbx.Name
	}

	if h.remoteExec == nil {
		http.Error(w, "Remote execution is not configured on gateway", http.StatusInternalServerError)
		return
	}

	workspaceRoot := r.URL.Query().Get("workspaceRoot") == queryTrue
	if workspaceRoot {
		mountPath, _, err := h.resolveEffectiveWorkspace(r.Context(), ns, &sbx)
		if err != nil {
			status := http.StatusInternalServerError
			if apierrors.IsNotFound(err) {
				status = http.StatusNotFound
			}
			http.Error(w, err.Error(), status)
			return
		}
		srcPath = mountPath
	}
	srcPath = path.Clean(srcPath)
	dir := path.Dir(srcPath)
	base := path.Base(srcPath)
	if srcPath == "/" {
		dir = "/"
		base = "."
	}

	cmd := []string{"tar", "-cf", "-", "-C", dir, base}
	if workspaceRoot {
		cmd = []string{"tar", "-cf", "-", "-C", srcPath, "."}
	}

	pr, pw := io.Pipe()
	defer func() { _ = pr.Close() }()
	var stderrBuf strings.Builder

	go func() {
		exitCode, execErr := h.remoteExec.StreamExec(r.Context(), ns, podName, cmd, false, nil, pw, &stderrBuf, nil)
		if execErr != nil {
			_ = pw.CloseWithError(execErr)
		} else if exitCode != 0 {
			_ = pw.CloseWithError(fmt.Errorf("tar command failed with exit code %d: %s", exitCode, strings.TrimSpace(stderrBuf.String())))
		} else {
			_ = pw.Close()
		}
	}()

	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Add("Trailer", "X-Buddy-Stream-Error")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, pr); err != nil {
		w.Header().Set("X-Buddy-Stream-Error", err.Error())
	}
}

func mapSandboxToResponse(sbx *sandboxesv1alpha1.Sandbox) apiv1.SandboxResponse {
	phase := string(sbx.Status.Phase)
	if phase == "" {
		phase = string(sandboxesv1alpha1.SandboxPhasePending)
	}
	suspensionPhase := string(sbx.Status.SuspensionPhase)
	if suspensionPhase == "" {
		suspensionPhase = string(sandboxesv1alpha1.SuspensionPhaseNone)
	}

	var startTime *time.Time
	if sbx.Status.StartTime != nil {
		t := sbx.Status.StartTime.Time
		startTime = &t
	}

	var completionTime *time.Time
	if sbx.Status.CompletionTime != nil {
		t := sbx.Status.CompletionTime.Time
		completionTime = &t
	}
	var failureReason, failureMessage string
	if phase == string(sandboxesv1alpha1.SandboxPhaseFailed) {
		if ready := meta.FindStatusCondition(sbx.Status.Conditions, sandboxesv1alpha1.ConditionReady); ready != nil && ready.Status == metav1.ConditionFalse {
			failureReason = ready.Reason
			failureMessage = ready.Message
		}
	}

	var wsSpec *apiv1.WorkspaceSpec
	if sbx.Spec.Workspace.MountPath != "" || sbx.Spec.Workspace.Ephemeral != nil || sbx.Spec.Workspace.Git != nil || sbx.Spec.Workspace.PersistentVolumeClaim != nil {
		wsSpec = &apiv1.WorkspaceSpec{
			Ephemeral: workspaceIsEphemeral(sbx.Spec.Workspace),
			MountPath: sbx.Spec.Workspace.MountPath,
		}
		if sbx.Spec.Workspace.Git != nil {
			wsSpec.Git = &apiv1.GitRepositorySpec{
				URL:      sbx.Spec.Workspace.Git.URL,
				Revision: sbx.Spec.Workspace.Git.Revision,
				Depth:    sbx.Spec.Workspace.Git.Depth,
				Subpath:  sbx.Spec.Workspace.Git.Subpath,
			}
			if sbx.Spec.Workspace.Git.SecretRef != nil {
				wsSpec.Git.SecretRef = sbx.Spec.Workspace.Git.SecretRef.Name
			}
		}
		if sbx.Spec.Workspace.PersistentVolumeClaim != nil {
			wsSpec.PersistentVolumeClaim = &apiv1.PersistentVolumeClaimWorkspace{
				ClaimName: sbx.Spec.Workspace.PersistentVolumeClaim.ClaimName,
				ReadOnly:  sbx.Spec.Workspace.PersistentVolumeClaim.ReadOnly,
			}
		}
	}

	var mcpServers []apiv1.MCPServerSpec
	if len(sbx.Spec.MCPServers) > 0 {
		for _, s := range sbx.Spec.MCPServers {
			mcpSpec := apiv1.MCPServerSpec{
				Name:                   s.Name,
				Image:                  s.Image,
				Port:                   s.Port,
				Command:                s.Command,
				Args:                   s.Args,
				MountWorkspace:         s.MountWorkspace,
				MountWorkspaceReadOnly: s.MountWorkspaceReadOnly,
			}
			if len(s.Env) > 0 {
				for _, e := range s.Env {
					mcpSpec.Env = append(mcpSpec.Env, apiv1.EnvVar{
						Name:  e.Name,
						Value: e.Value,
					})
				}
			}
			if len(s.Resources.Limits) > 0 || len(s.Resources.Requests) > 0 {
				mcpSpec.Resources = &apiv1.ResourceRequirements{
					Limits:   make(map[string]string),
					Requests: make(map[string]string),
				}
				for k, v := range s.Resources.Limits {
					mcpSpec.Resources.Limits[string(k)] = v.String()
				}
				for k, v := range s.Resources.Requests {
					mcpSpec.Resources.Requests[string(k)] = v.String()
				}
			}
			mcpServers = append(mcpServers, mcpSpec)
		}
	}

	var credentialID *string
	if rawCredID := strings.TrimSpace(sbx.Annotations[sandboxCredentialIDAnnotation]); rawCredID != "" {
		credentialID = &rawCredID
	}

	return apiv1.SandboxResponse{
		ID:                    sbx.Name,
		Name:                  sbx.Name,
		Namespace:             sbx.Namespace,
		Image:                 sbx.Spec.Image,
		RuntimeClassName:      sbx.Spec.RuntimeClassName,
		ShareProcessNamespace: sbx.Spec.ShareProcessNamespace != nil && *sbx.Spec.ShareProcessNamespace,
		Phase:                 phase,
		FailureReason:         failureReason,
		FailureMessage:        failureMessage,
		Suspend:               sbx.Spec.Suspend,
		SuspensionPhase:       suspensionPhase,
		PodName:               sbx.Status.PodName,
		PodUID:                sbx.Status.PodUID,
		Labels:                sbx.Labels,
		CredentialID:          credentialID,
		Workspace:             wsSpec,
		WorkspaceRef:          workspaceReferenceName(sbx),
		MCPServers:            mcpServers,
		Network: &apiv1.NetworkSpec{
			AllowAPIBroker:       sbx.Spec.Network.AllowAPIBroker,
			AllowInternetWeb:     derefBoolOrTrue(sbx.Spec.Network.AllowInternetWeb),
			AllowDNS:             derefBoolOrTrue(sbx.Spec.Network.AllowDNS),
			BlockClusterInternal: derefBoolOrTrue(sbx.Spec.Network.BlockClusterInternal),
			BlockMetadataService: derefBoolOrTrue(sbx.Spec.Network.BlockMetadataService),
			AllowedDomains:       sbx.Spec.Network.AllowedDomains,
		},
		StartTime:      startTime,
		CompletionTime: completionTime,
		ExitCode:       sbx.Status.ExitCode,
		CreatedAt:      sbx.CreationTimestamp.Time,
		CreationID:     sbx.Annotations[sandboxCreationIDAnnotation],
		Attribution:    sandboxAttribution(sbx),
	}
}

func setSandboxCreatorAnnotations(sbx *sandboxesv1alpha1.Sandbox, principal identity.Principal) {
	if sbx == nil || strings.TrimSpace(principal.ID) == "" {
		return
	}
	if sbx.Annotations == nil {
		sbx.Annotations = make(map[string]string)
	}
	sbx.Annotations[sandboxCreatedByAnnotation] = strings.TrimSpace(principal.ID)
	if name := strings.TrimSpace(principal.DisplayName); name != "" {
		sbx.Annotations[sandboxCreatedByNameAnnotation] = name
	}
}

func sandboxAttribution(sbx *sandboxesv1alpha1.Sandbox) apiv1.Attribution {
	if sbx == nil || sbx.Annotations == nil {
		return apiv1.Attribution{}
	}
	return apiv1.Attribution{
		CreatedBy:            strings.TrimSpace(sbx.Annotations[sandboxCreatedByAnnotation]),
		CreatedByDisplayName: strings.TrimSpace(sbx.Annotations[sandboxCreatedByNameAnnotation]),
	}
}

func (h *Handlers) enrichSandboxResponse(ctx context.Context, namespace string, item *apiv1.SandboxResponse) {
	if item == nil {
		return
	}
	items := []apiv1.SandboxResponse{*item}
	h.enrichSandboxResponses(ctx, namespace, items)
	*item = items[0]
}

func (h *Handlers) enrichSandboxResponses(ctx context.Context, namespace string, items []apiv1.SandboxResponse) {
	if len(items) == 0 || h.providerCredentials == nil {
		return
	}
	principal, ok := PrincipalFromContext(ctx)
	if !ok || principal.ID == "" {
		return
	}
	type batchMetadataLookup interface {
		GetMetadataByIDsInNamespace(context.Context, []string, string, string) (map[string]credentials.Metadata, error)
	}
	lookup, ok := h.providerCredentials.(batchMetadataLookup)
	if !ok {
		return
	}
	ids := make([]string, 0, len(items))
	for i := range items {
		if items[i].CredentialID != nil && *items[i].CredentialID != "" {
			ids = append(ids, *items[i].CredentialID)
		}
	}
	if len(ids) == 0 {
		return
	}
	metaByID, err := lookup.GetMetadataByIDsInNamespace(ctx, ids, principal.ID, namespace)
	if err != nil {
		return
	}
	for i := range items {
		if items[i].CredentialID == nil {
			continue
		}
		meta, found := metaByID[*items[i].CredentialID]
		if !found {
			continue
		}
		if meta.Name != "" {
			name := meta.Name
			items[i].CredentialName = &name
		}
		if meta.Service != "" {
			svc := meta.Service
			items[i].CredentialService = &svc
		}
	}
}

func workspaceReferenceName(sbx *sandboxesv1alpha1.Sandbox) string {
	if sbx.Spec.WorkspaceRef == nil {
		return ""
	}
	return sbx.Spec.WorkspaceRef.Name
}

func boolPtr(v bool) *bool {
	return &v
}

func derefBoolOrTrue(v *bool) bool {
	if v == nil {
		return true
	}
	return *v
}

func podHasContainer(pod *corev1.Pod, name string) bool {
	for _, container := range pod.Spec.InitContainers {
		if container.Name == name {
			return true
		}
	}
	for _, container := range pod.Spec.Containers {
		if container.Name == name {
			return true
		}
	}
	return false
}

func findContainerStatus(pod *corev1.Pod, name string) (corev1.ContainerStatus, bool) {
	for _, st := range pod.Status.InitContainerStatuses {
		if st.Name == name {
			return st, true
		}
	}
	for _, st := range pod.Status.ContainerStatuses {
		if st.Name == name {
			return st, true
		}
	}
	return corev1.ContainerStatus{}, false
}

func containerRestartCount(pod *corev1.Pod, name string) int32 {
	st, ok := findContainerStatus(pod, name)
	if !ok {
		return 0
	}
	return st.RestartCount
}

func waitingContainerMessage(pod *corev1.Pod, name string) string {
	st, ok := findContainerStatus(pod, name)
	if !ok || st.State.Waiting == nil {
		return ""
	}
	reason := st.State.Waiting.Reason
	if reason == "" {
		reason = "Waiting"
	}
	if st.State.Waiting.Message != "" {
		return fmt.Sprintf("Container %s is waiting: %s (%s)", name, reason, st.State.Waiting.Message)
	}
	return fmt.Sprintf("Container %s is waiting: %s", name, reason)
}

const (
	containerKindInit        = "init"
	containerKindSidecar     = "sidecar"
	containerKindMain        = "main"
	containerStateRunning    = "running"
	containerStateWaiting    = "waiting"
	containerStateTerminated = "terminated"
	containerStateUnknown    = "unknown"
)

func buildContainerDiagnostics(pod *corev1.Pod) []apiv1.ContainerDiagnostic {
	initStatuses := make(map[string]corev1.ContainerStatus, len(pod.Status.InitContainerStatuses))
	for _, st := range pod.Status.InitContainerStatuses {
		initStatuses[st.Name] = st
	}
	mainStatuses := make(map[string]corev1.ContainerStatus, len(pod.Status.ContainerStatuses))
	for _, st := range pod.Status.ContainerStatuses {
		mainStatuses[st.Name] = st
	}

	out := make([]apiv1.ContainerDiagnostic, 0, len(pod.Spec.InitContainers)+len(pod.Spec.Containers))
	for _, c := range pod.Spec.InitContainers {
		kind := containerKindInit
		if c.RestartPolicy != nil && *c.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			kind = containerKindSidecar
		}
		st, hasStatus := initStatuses[c.Name]
		out = append(out, toContainerDiagnostic(c.Name, kind, st, hasStatus))
	}
	for _, c := range pod.Spec.Containers {
		kind := containerKindSidecar
		if c.Name == agentLogContainer {
			kind = containerKindMain
		}
		st, hasStatus := mainStatuses[c.Name]
		out = append(out, toContainerDiagnostic(c.Name, kind, st, hasStatus))
	}
	return out
}

func toContainerDiagnostic(name, kind string, st corev1.ContainerStatus, hasStatus bool) apiv1.ContainerDiagnostic {
	diag := apiv1.ContainerDiagnostic{
		Name:  name,
		Kind:  kind,
		State: containerStateUnknown,
	}
	if !hasStatus {
		return diag
	}
	diag.Ready = st.Ready
	diag.RestartCount = st.RestartCount
	switch {
	case st.State.Running != nil:
		diag.State = containerStateRunning
	case st.State.Waiting != nil:
		diag.State = containerStateWaiting
		diag.Reason = st.State.Waiting.Reason
		diag.Message = st.State.Waiting.Message
	case st.State.Terminated != nil:
		diag.State = containerStateTerminated
		diag.Reason = st.State.Terminated.Reason
		diag.Message = st.State.Terminated.Message
		exitCode := st.State.Terminated.ExitCode
		diag.ExitCode = &exitCode
	}
	return diag
}

func buildPodEventDiagnostics(items []corev1.Event, podName string, podUID types.UID) []apiv1.PodEventDiagnostic {
	out := make([]apiv1.PodEventDiagnostic, 0, len(items))
	for _, ev := range items {
		if ev.InvolvedObject.Name != podName || (podUID != "" && ev.InvolvedObject.UID != podUID) {
			continue
		}
		var lastSeen *time.Time
		switch {
		case ev.Series != nil && !ev.Series.LastObservedTime.IsZero():
			t := ev.Series.LastObservedTime.Time.UTC()
			lastSeen = &t
		case !ev.LastTimestamp.IsZero():
			t := ev.LastTimestamp.Time.UTC()
			lastSeen = &t
		case !ev.EventTime.IsZero():
			t := ev.EventTime.Time.UTC()
			lastSeen = &t
		case !ev.CreationTimestamp.IsZero():
			t := ev.CreationTimestamp.Time.UTC()
			lastSeen = &t
		}
		count := ev.Count
		if count == 0 && ev.Series != nil {
			count = ev.Series.Count
		}
		if count == 0 {
			count = 1
		}
		out = append(out, apiv1.PodEventDiagnostic{
			Type:     ev.Type,
			Reason:   ev.Reason,
			Message:  ev.Message,
			Count:    count,
			LastSeen: lastSeen,
		})
	}
	slices.SortStableFunc(out, func(a, b apiv1.PodEventDiagnostic) int {
		switch {
		case a.LastSeen == nil && b.LastSeen == nil:
			return 0
		case a.LastSeen == nil:
			return 1
		case b.LastSeen == nil:
			return -1
		case a.LastSeen.After(*b.LastSeen):
			return -1
		case b.LastSeen.After(*a.LastSeen):
			return 1
		default:
			return 0
		}
	})
	if len(out) > maxDiagnosticEvents {
		out = out[:maxDiagnosticEvents]
	}
	return out
}

const sandboxPathPrefix = "/api/v1/sandboxes/"

func extractIDFromRequest(r *http.Request) string {
	if r != nil {
		if param := chi.URLParam(r, "name"); param != "" {
			return param
		}
		return extractIDFromPath(r.URL.Path)
	}
	return ""
}

func extractIDFromPath(fullPath string) string {
	trimmed := strings.TrimPrefix(fullPath, sandboxPathPrefix)
	parts := strings.Split(trimmed, "/")
	if len(parts) > 0 {
		return parts[0]
	}
	return ""
}

func applyMCPServers(sbx *sandboxesv1alpha1.Sandbox, reqMCPServers []apiv1.MCPServerSpec) error {
	if len(reqMCPServers) == 0 {
		return nil
	}
	for _, mcp := range reqMCPServers {
		serverSpec := sandboxesv1alpha1.MCPServerSpec{
			Name:                   mcp.Name,
			Image:                  mcp.Image,
			Port:                   mcp.Port,
			Command:                mcp.Command,
			Args:                   mcp.Args,
			MountWorkspace:         mcp.MountWorkspace,
			MountWorkspaceReadOnly: mcp.MountWorkspaceReadOnly,
		}
		if len(mcp.Env) > 0 {
			for _, e := range mcp.Env {
				serverSpec.Env = append(serverSpec.Env, corev1.EnvVar{
					Name:  e.Name,
					Value: e.Value,
				})
			}
		}
		if mcp.Resources != nil {
			resList := corev1.ResourceRequirements{
				Limits:   corev1.ResourceList{},
				Requests: corev1.ResourceList{},
			}
			for k, v := range mcp.Resources.Limits {
				q, err := resource.ParseQuantity(v)
				if err != nil {
					return fmt.Errorf("invalid resource limit for MCP sidecar %s %s: %w", mcp.Name, k, err)
				}
				resList.Limits[corev1.ResourceName(k)] = q
			}
			for k, v := range mcp.Resources.Requests {
				q, err := resource.ParseQuantity(v)
				if err != nil {
					return fmt.Errorf("invalid resource request for MCP sidecar %s %s: %w", mcp.Name, k, err)
				}
				resList.Requests[corev1.ResourceName(k)] = q
			}
			serverSpec.Resources = resList
		}
		sbx.Spec.MCPServers = append(sbx.Spec.MCPServers, serverSpec)
	}
	return nil
}
