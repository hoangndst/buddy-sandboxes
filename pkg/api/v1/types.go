package v1

import (
	"time"
)

// Sub-channel multiplexing constants for WebSocket streams.
const (
	ChannelStdin  byte = 0
	ChannelStdout byte = 1
	ChannelStderr byte = 2
	ChannelExit   byte = 3
	ChannelResize byte = 4
)

// CreateSandboxRequest defines the input payload to provision a sandbox.
type CreateSandboxRequest struct {
	Name                    string                `json:"name,omitempty"`
	CreationID              string                `json:"creationID,omitempty"`
	Agent                   string                `json:"agent,omitempty"`
	Provider                string                `json:"provider,omitempty"`
	CredentialID            string                `json:"credentialId,omitempty"`
	Model                   string                `json:"model,omitempty"`
	Image                   string                `json:"image,omitempty"`
	Command                 []string              `json:"command,omitempty"`
	Args                    []string              `json:"args,omitempty"`
	WorkingDir              string                `json:"workingDir,omitempty"`
	RuntimeClassName        *string               `json:"runtimeClassName,omitempty"`
	ShareProcessNamespace   *bool                 `json:"shareProcessNamespace,omitempty"`
	MaxDurationSeconds      *int64                `json:"maxDurationSeconds,omitempty"`
	ProviderTokenTTLSeconds *int64                `json:"providerTokenTTLSeconds,omitempty"`
	Resources               *ResourceRequirements `json:"resources,omitempty"`
	Env                     []EnvVar              `json:"env,omitempty"`
	Labels                  map[string]string     `json:"labels,omitempty"`
	Workspace               *WorkspaceSpec        `json:"workspace,omitempty"`
	Network                 *NetworkSpec          `json:"network,omitempty"`
	MCPServers              []MCPServerSpec       `json:"mcpServers,omitempty"`
}

// MCPServerSpec defines an MCP sidecar in the external REST API.
type MCPServerSpec struct {
	Name                   string                `json:"name"`
	Image                  string                `json:"image"`
	Port                   int32                 `json:"port"`
	Command                []string              `json:"command,omitempty"`
	Args                   []string              `json:"args,omitempty"`
	Env                    []EnvVar              `json:"env,omitempty"`
	Resources              *ResourceRequirements `json:"resources,omitempty"`
	MountWorkspace         bool                  `json:"mountWorkspace,omitempty"`
	MountWorkspaceReadOnly bool                  `json:"mountWorkspaceReadOnly,omitempty"`
}

// ResourceRequirements describes resource limits and requests.
type ResourceRequirements struct {
	Limits   map[string]string `json:"limits,omitempty"`
	Requests map[string]string `json:"requests,omitempty"`
}

// EnvVar represents an environment variable inside the container.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// GitRepositorySpec defines repository seeding configuration.
type GitRepositorySpec struct {
	URL       string `json:"url"`
	Revision  string `json:"revision,omitempty"`
	Depth     int32  `json:"depth,omitempty"`
	Subpath   string `json:"subpath,omitempty"`
	SecretRef string `json:"secretRef,omitempty"`
}

// PersistentVolumeClaimWorkspace defines a pre-existing PVC to mount.
type PersistentVolumeClaimWorkspace struct {
	ClaimName string `json:"claimName"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

// WorkspaceSpec configures sandbox storage.
type WorkspaceSpec struct {
	Ephemeral             bool                            `json:"ephemeral"`
	MountPath             string                          `json:"mountPath,omitempty"`
	Git                   *GitRepositorySpec              `json:"git,omitempty"`
	PersistentVolumeClaim *PersistentVolumeClaimWorkspace `json:"persistentVolumeClaim,omitempty"`
}

// EffectiveWorkspace describes the workspace mount resolved for a sandbox.
type EffectiveWorkspace struct {
	MountPath string `json:"mountPath"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

// ExternalIdentitySummary describes a linked external identity provider for the caller.
type ExternalIdentitySummary struct {
	Provider string `json:"provider"`
	Login    string `json:"login,omitempty"`
}

// WhoAmIResponse represents the authenticated caller identity and assigned namespace.
type WhoAmIResponse struct {
	ID                          string                    `json:"id,omitempty"`
	Email                       string                    `json:"email,omitempty"`
	User                        string                    `json:"user"`
	Namespace                   string                    `json:"namespace"`
	ActiveNamespace             string                    `json:"activeNamespace,omitempty"`
	ActiveNamespaceDisplayName  string                    `json:"activeNamespaceDisplayName,omitempty"`
	ActiveNamespaceRole         string                    `json:"activeNamespaceRole,omitempty"`
	Namespaces                  []NamespaceSummary        `json:"namespaces,omitempty"`
	OwnedNamespaces             int                       `json:"ownedNamespaces"`
	MaxOwnedNamespaces          *int                      `json:"maxOwnedNamespaces,omitempty"`
	EffectiveMaxOwnedNamespaces int                       `json:"effectiveMaxOwnedNamespaces,omitempty"`
	Role                        string                    `json:"role,omitempty"`
	Roles                       []string                  `json:"roles,omitempty"`
	AuthMode                    string                    `json:"authMode"`
	ExternalIdentities          []ExternalIdentitySummary `json:"externalIdentities,omitempty"`
}

// User represents a managed user identity.
type User struct {
	ID                          string    `json:"id"`
	Email                       string    `json:"email"`
	DisplayName                 string    `json:"displayName,omitempty"`
	Namespace                   string    `json:"namespace"`
	Role                        string    `json:"role"`
	Disabled                    bool      `json:"disabled"`
	Created                     time.Time `json:"created"`
	MaxOwnedNamespaces          *int      `json:"maxOwnedNamespaces,omitempty"`
	EffectiveMaxOwnedNamespaces int       `json:"effectiveMaxOwnedNamespaces"`
	OwnedNamespaces             int       `json:"ownedNamespaces"`
}

// TenantPolicy defines ResourceQuota and LimitRange defaults for a managed tenant namespace.
type TenantPolicy struct {
	ResourceQuota   map[string]string `json:"resourceQuota"`
	DefaultRequests map[string]string `json:"defaultRequests"`
	DefaultLimits   map[string]string `json:"defaultLimits"`
}

// SystemSettingsResponse represents runtime-configurable platform settings.
type SystemSettingsResponse struct {
	DefaultMaxOwnedNamespaces   int           `json:"defaultMaxOwnedNamespaces"`
	ProvisioningEnabled         bool          `json:"provisioningEnabled"`
	ProvisioningTenantLimit     int           `json:"provisioningTenantLimit"`
	ProvisioningConcurrentLimit int           `json:"provisioningConcurrentLimit"`
	DefaultTenantPolicy         *TenantPolicy `json:"defaultTenantPolicy,omitempty"`
}

// UpdateSystemSettingsRequest updates runtime-configurable platform settings.
type UpdateSystemSettingsRequest struct {
	DefaultMaxOwnedNamespaces   *int          `json:"defaultMaxOwnedNamespaces,omitempty"`
	ProvisioningEnabled         *bool         `json:"provisioningEnabled,omitempty"`
	ProvisioningTenantLimit     *int          `json:"provisioningTenantLimit,omitempty"`
	ProvisioningConcurrentLimit *int          `json:"provisioningConcurrentLimit,omitempty"`
	DefaultTenantPolicy         *TenantPolicy `json:"defaultTenantPolicy,omitempty"`
	ApplyToExisting             bool          `json:"applyToExisting,omitempty"`
}

// PlatformInstructionsResponse represents the active platform instructions and embedded default.
type PlatformInstructionsResponse struct {
	Content        string     `json:"content"`
	IsDefault      bool       `json:"isDefault"`
	DefaultContent string     `json:"defaultContent"`
	UpdatedBy      string     `json:"updatedBy,omitempty"`
	UpdatedAt      *time.Time `json:"updatedAt,omitempty"`
	MaxBytes       int        `json:"maxBytes"`
}

// UpdatePlatformInstructionsRequest updates the admin-managed platform instructions override.
type UpdatePlatformInstructionsRequest struct {
	Content string `json:"content"`
}

// NamespacePolicyResponse describes the effective quota policy and live usage for a namespace.
type NamespacePolicyResponse struct {
	Namespace      string            `json:"namespace"`
	PolicyVersion  string            `json:"policyVersion"`
	CustomOverride bool              `json:"customOverride"`
	Policy         TenantPolicy      `json:"policy"`
	Usage          map[string]string `json:"usage,omitempty"`
	Hard           map[string]string `json:"hard,omitempty"`
	UpdatedAt      *time.Time        `json:"updatedAt,omitempty"`
}

// UpdateNamespacePolicyRequest defines partial overrides merged onto a namespace's policy.
type UpdateNamespacePolicyRequest struct {
	ResourceQuota   map[string]string `json:"resourceQuota,omitempty"`
	DefaultRequests map[string]string `json:"defaultRequests,omitempty"`
	DefaultLimits   map[string]string `json:"defaultLimits,omitempty"`
}

// UpdateUserQuotaRequest sets or clears a user's owned-namespace quota override.
type UpdateUserQuotaRequest struct {
	MaxOwnedNamespaces *int `json:"maxOwnedNamespaces"`
}

// CreateNamespaceRequest requests provisioning of a new user-owned namespace.
type CreateNamespaceRequest struct {
	DisplayName    string `json:"displayName"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

// NamespaceProvisioningResponse describes an asynchronous namespace provisioning operation.
type NamespaceProvisioningResponse struct {
	OperationID string     `json:"operationId"`
	Namespace   string     `json:"namespace"`
	DisplayName string     `json:"displayName,omitempty"`
	Status      string     `json:"status"`
	Stage       string     `json:"stage"`
	FailureCode string     `json:"failureCode,omitempty"`
	RetryAt     *time.Time `json:"retryAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// ProvisioningOperation describes an asynchronous personal namespace request.
type ProvisioningOperation struct {
	ID          string     `json:"id"`
	UserID      string     `json:"userId"`
	Email       string     `json:"email,omitempty"`
	Namespace   string     `json:"namespace"`
	DisplayName string     `json:"displayName,omitempty"`
	Source      string     `json:"source"`
	Status      string     `json:"status"`
	Stage       string     `json:"stage"`
	FailureCode string     `json:"failureCode,omitempty"`
	RetryAt     *time.Time `json:"retryAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// IssuedTokenResponse is returned when a new login token is issued.
type IssuedTokenResponse struct {
	ID        string    `json:"id"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Attribution records actor user IDs and display names for resource mutations.
type Attribution struct {
	CreatedBy            string `json:"createdBy,omitempty"`
	CreatedByDisplayName string `json:"createdByDisplayName,omitempty"`
	UpdatedBy            string `json:"updatedBy,omitempty"`
	UpdatedByDisplayName string `json:"updatedByDisplayName,omitempty"`
}

// DiscoveredCapabilities captures server-probed wire-protocol support for an
// OpenAI-compatible credential endpoint.
type DiscoveredCapabilities struct {
	ChatCompletions    string    `json:"chatCompletions,omitempty"`
	ResponsesAPI       string    `json:"responsesApi,omitempty"`
	SupportedAPIModes  []string  `json:"supportedApiModes,omitempty"`
	RecommendedAPIMode string    `json:"recommendedApiMode,omitempty"`
	ProbedAt           time.Time `json:"probedAt,omitempty"`
}

// CredentialMetadata describes a stored provider key without revealing its value.
type CredentialMetadata struct {
	ID                     string                  `json:"id"`
	Service                string                  `json:"service"`
	Name                   string                  `json:"name,omitempty"`
	Scope                  string                  `json:"scope"`
	Namespace              string                  `json:"namespace,omitempty"`
	SandboxName            string                  `json:"sandboxName,omitempty"`
	BaseURL                string                  `json:"baseUrl,omitempty"`
	DefaultModel           string                  `json:"defaultModel,omitempty"`
	AuthType               string                  `json:"authType,omitempty"`
	APIMode                string                  `json:"apiMode,omitempty"`
	DiscoveredCapabilities *DiscoveredCapabilities `json:"discoveredCapabilities,omitempty"`
	Repository             string                  `json:"repository,omitempty"`
	RequestsPerMinute      int                     `json:"requestsPerMinute,omitempty"`
	MaxConcurrent          int                     `json:"maxConcurrent,omitempty"`
	TokensPerMinute        int64                   `json:"tokensPerMinute,omitempty"`
	LastUsedAt             *time.Time              `json:"lastUsedAt,omitempty"`
	ExpiresAt              *time.Time              `json:"expiresAt"`
	UpdatedAt              time.Time               `json:"updatedAt"`
	Attribution
}

// SetGitCredentialRequest defines a GitHub repository credential value.
type SetGitCredentialRequest struct {
	Value string `json:"value"`
}

// SetCredentialRequest defines parameters for storing a provider API key.
type SetCredentialRequest struct {
	Name              string `json:"name,omitempty"`
	Value             string `json:"value"`
	BaseURL           string `json:"baseUrl,omitempty"`
	DefaultModel      string `json:"defaultModel,omitempty"`
	AuthType          string `json:"authType,omitempty"`
	APIMode           string `json:"apiMode,omitempty"`
	RequestsPerMinute int    `json:"requestsPerMinute,omitempty"`
	MaxConcurrent     int    `json:"maxConcurrent,omitempty"`
	TokensPerMinute   int64  `json:"tokensPerMinute,omitempty"`
}

// UpdateCredentialRequest defines partial updates for an existing provider credential.
type UpdateCredentialRequest struct {
	Name              *string `json:"name,omitempty"`
	Value             *string `json:"value,omitempty"`
	BaseURL           *string `json:"baseUrl,omitempty"`
	DefaultModel      *string `json:"defaultModel,omitempty"`
	AuthType          *string `json:"authType,omitempty"`
	APIMode           *string `json:"apiMode,omitempty"`
	RequestsPerMinute *int    `json:"requestsPerMinute,omitempty"`
	MaxConcurrent     *int    `json:"maxConcurrent,omitempty"`
	TokensPerMinute   *int64  `json:"tokensPerMinute,omitempty"`
}

// NetworkSpec configures sandbox network boundaries.
type NetworkSpec struct {
	AllowAPIBroker       bool     `json:"allowAPIBroker,omitempty"`
	AllowInternetWeb     bool     `json:"allowInternetWeb"`
	AllowDNS             bool     `json:"allowDNS"`
	BlockClusterInternal bool     `json:"blockClusterInternal"`
	BlockMetadataService bool     `json:"blockMetadataService"`
	AllowedDomains       []string `json:"allowedDomains,omitempty"`
}

// SandboxResponse represents the returned metadata and status of a sandbox.
type SandboxResponse struct {
	ID                      string              `json:"id"`
	CreationID              string              `json:"creationID,omitempty"`
	Name                    string              `json:"name"`
	Namespace               string              `json:"namespace"`
	Image                   string              `json:"image"`
	RuntimeClassName        *string             `json:"runtimeClassName,omitempty"`
	ShareProcessNamespace   bool                `json:"shareProcessNamespace"`
	Phase                   string              `json:"phase"`
	FailureReason           string              `json:"failureReason,omitempty"`
	FailureMessage          string              `json:"failureMessage,omitempty"`
	Suspend                 bool                `json:"suspend"`
	SuspensionPhase         string              `json:"suspensionPhase"`
	PodName                 string              `json:"podName,omitempty"`
	PodUID                  string              `json:"podUID,omitempty"`
	PodIP                   string              `json:"podIP,omitempty"`
	Labels                  map[string]string   `json:"labels,omitempty"`
	CredentialID            *string             `json:"credentialId,omitempty"`
	CredentialName          *string             `json:"credentialName,omitempty"`
	CredentialService       *string             `json:"credentialService,omitempty"`
	Workspace               *WorkspaceSpec      `json:"workspace,omitempty"`
	WorkspaceRef            string              `json:"workspaceRef,omitempty"`
	EffectiveWorkspace      *EffectiveWorkspace `json:"effectiveWorkspace,omitempty"`
	StartTime               *time.Time          `json:"startTime,omitempty"`
	CompletionTime          *time.Time          `json:"completionTime,omitempty"`
	ExitCode                *int32              `json:"exitCode,omitempty"`
	MCPServers              []MCPServerSpec     `json:"mcpServers,omitempty"`
	Network                 *NetworkSpec        `json:"network,omitempty"`
	InteractiveCommand      []string            `json:"interactiveCommand,omitempty"`
	TaskPromptArgs          []string            `json:"taskPromptArgs,omitempty"`
	TaskPassthroughPrefixes []string            `json:"taskPassthroughPrefixes,omitempty"`
	InitWorkspaceGit        bool                `json:"initWorkspaceGit,omitempty"`
	CreatedAt               time.Time           `json:"createdAt"`
	Attribution
}

// ListSandboxesResponse represents a paginated list of sandboxes.
type ListSandboxesResponse struct {
	Items []SandboxResponse `json:"items"`
	Total int               `json:"total"`
}

// OverviewSeriesPoint represents one hourly bucket of task and token activity.
type OverviewSeriesPoint struct {
	Timestamp time.Time `json:"timestamp"`
	Tasks     int       `json:"tasks"`
	Tokens    int64     `json:"tokens"`
}

// OverviewResponse summarizes active namespace counts and recent sandboxes.
type OverviewResponse struct {
	Namespace        string                `json:"namespace"`
	SandboxesTotal   int                   `json:"sandboxesTotal"`
	SandboxesRunning int                   `json:"sandboxesRunning"`
	TasksTotal       int                   `json:"tasksTotal"`
	TasksActive      int                   `json:"tasksActive"`
	AgentsTotal      int                   `json:"agentsTotal"`
	CredentialsTotal int                   `json:"credentialsTotal"`
	Series24h        []OverviewSeriesPoint `json:"series24h,omitempty"`
	RecentSandboxes  []SandboxResponse     `json:"recentSandboxes"`
}

// ResizeMessage communicates terminal dimension changes across Channel 4.
type ResizeMessage struct {
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
	Width  uint16 `json:"width,omitempty"`
	Height uint16 `json:"height,omitempty"`
}

// ExitMessage communicates process exit status across Channel 3.
type ExitMessage struct {
	ExitCode int    `json:"exitCode"`
	Error    string `json:"error,omitempty"`
}

// SessionState represents the lifecycle phase of an in-guest session.
type SessionState string

const (
	SessionStatePending    SessionState = "pending"
	SessionStateRunning    SessionState = "running"
	SessionStateCompleted  SessionState = "completed"
	SessionStateFailed     SessionState = "failed"
	SessionStateTerminated SessionState = "terminated"
)

// CreateSessionRequest defines the input payload to launch a session.
type CreateSessionRequest struct {
	Command    []string          `json:"command"`
	WorkingDir string            `json:"workingDir,omitempty"`
	TTY        *bool             `json:"tty,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
}

// SessionResponse represents session details returned by the API.
type SessionResponse struct {
	ID          string            `json:"id"`
	Namespace   string            `json:"namespace"`
	SandboxName string            `json:"sandboxName"`
	Command     []string          `json:"command"`
	WorkingDir  string            `json:"workingDir"`
	TTY         bool              `json:"tty"`
	State       SessionState      `json:"state"`
	ExitCode    *int              `json:"exitCode,omitempty"`
	PID         *int              `json:"pid,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
	StartedAt   *time.Time        `json:"startedAt,omitempty"`
	CompletedAt *time.Time        `json:"completedAt,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// ListSessionsResponse represents the list of sessions for a sandbox.
type ListSessionsResponse struct {
	Sessions []SessionResponse `json:"sessions"`
}

// TaskState represents the lifecycle phase of an autonomous task.
type TaskState string

const (
	TaskStatePending               TaskState = "pending"
	TaskStateRunning               TaskState = "running"
	TaskStateSucceeded             TaskState = "succeeded"
	TaskStateFailed                TaskState = "failed"
	TaskStateCancelled             TaskState = "cancelled"
	TaskStateTestTamperingDetected TaskState = "TestTamperingDetected"
	TaskStateBudgetExceeded        TaskState = "BudgetExceeded"
)

// ExecutionState represents the lifecycle phase of an individual task execution attempt.
type ExecutionState string

const (
	ExecutionStateScheduled             ExecutionState = "scheduled"
	ExecutionStateRunning               ExecutionState = "running"
	ExecutionStateVerifying             ExecutionState = "verifying"
	ExecutionStateSucceeded             ExecutionState = "succeeded"
	ExecutionStateFailed                ExecutionState = "failed"
	ExecutionStateCancelled             ExecutionState = "cancelled"
	ExecutionStateTestTamperingDetected ExecutionState = "TestTamperingDetected"
	ExecutionStateBudgetExceeded        ExecutionState = "BudgetExceeded"
)

// CreateTaskRequest defines the payload to submit an autonomous task.
type CreateTaskRequest struct {
	Namespace      string   `json:"namespace,omitempty"`
	ThreadID       string   `json:"threadId,omitempty"`
	WorkspaceName  string   `json:"workspaceName,omitempty"`
	AgentID        string   `json:"agentId,omitempty"`
	CredentialID   *string  `json:"credentialId,omitempty"`
	ModelName      *string  `json:"modelName,omitempty"`
	Prompt         string   `json:"prompt"`
	TargetBranch   *string  `json:"targetBranch,omitempty"`
	MaxAttempts    *int     `json:"maxAttempts,omitempty"`
	MaxTotalTokens *int64   `json:"maxTotalTokens,omitempty"`
	MaxCostCents   *int64   `json:"maxCostCents,omitempty"`
	MaxTurns       *int     `json:"maxTurns,omitempty"`
	TestOracle     []string `json:"testOracle,omitempty"`
}

// TaskResponse represents the API response for a task.
type TaskResponse struct {
	ID                string     `json:"id"`
	UserID            string     `json:"userId"`
	Namespace         string     `json:"namespace"`
	ThreadID          *string    `json:"threadId,omitempty"`
	ScheduleID        *string    `json:"scheduleId,omitempty"`
	AgentID           *string    `json:"agentId,omitempty"`
	AgentName         *string    `json:"agentName,omitempty"`
	CredentialID      *string    `json:"credentialId,omitempty"`
	CredentialName    *string    `json:"credentialName,omitempty"`
	CredentialService *string    `json:"credentialService,omitempty"`
	ModelName         *string    `json:"modelName,omitempty"`
	WorkspaceName     string     `json:"workspaceName"`
	Prompt            string     `json:"prompt"`
	TargetBranch      *string    `json:"targetBranch,omitempty"`
	TestOracle        []string   `json:"testOracle,omitempty"`
	IdempotencyKey    string     `json:"idempotencyKey"`
	Status            TaskState  `json:"status"`
	MaxAttempts       int        `json:"maxAttempts"`
	MaxTotalTokens    *int64     `json:"maxTotalTokens,omitempty"`
	MaxCostCents      *int64     `json:"maxCostCents,omitempty"`
	MaxTurns          *int       `json:"maxTurns,omitempty"`
	UsedInputTokens   int64      `json:"usedInputTokens"`
	UsedOutputTokens  int64      `json:"usedOutputTokens"`
	UsedCachedTokens  int64      `json:"usedCachedTokens"`
	UsedTurns         int        `json:"usedTurns"`
	UsedCostCents     float64    `json:"usedCostCents"`
	ActiveExecutionID *string    `json:"activeExecutionId,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	CompletedAt       *time.Time `json:"completedAt,omitempty"`
	Attribution
}

// ListTasksResponse represents a list of tasks.
type ListTasksResponse struct {
	Tasks      []TaskResponse `json:"tasks"`
	NextCursor string         `json:"nextCursor,omitempty"`
	Total      *int           `json:"total,omitempty"`
}

// CreateThreadRequest represents a request to create a persistent agent thread.
type CreateThreadRequest struct {
	Namespace     string `json:"namespace,omitempty"`
	AgentID       string `json:"agentId"`
	WorkspaceName string `json:"workspaceName,omitempty"`
	Title         string `json:"title,omitempty"`
}

// UpdateThreadRequest represents mutable fields on a thread.
type UpdateThreadRequest struct {
	Title  *string `json:"title,omitempty"`
	Status *string `json:"status,omitempty"`
}

// ThreadResponse represents a persistent agent thread.
type ThreadResponse struct {
	ID              string     `json:"id"`
	Namespace       string     `json:"namespace"`
	UserID          *string    `json:"userId,omitempty"`
	AgentID         *string    `json:"agentId,omitempty"`
	AgentName       *string    `json:"agentName,omitempty"`
	WorkspaceName   string     `json:"workspaceName"`
	Title           string     `json:"title"`
	Status          string     `json:"status"`
	WarmSandboxName string     `json:"warmSandboxName,omitempty"`
	WarmState       string     `json:"warmState,omitempty"`
	IdleExpiresAt   *time.Time `json:"idleExpiresAt,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	LastTaskAt      *time.Time `json:"lastTaskAt,omitempty"`
}

// ThreadTurnResponse summarizes one task turn inside a thread.
type ThreadTurnResponse struct {
	TaskID          string     `json:"taskId"`
	ExecutionID     string     `json:"executionId,omitempty"`
	ExecutionStatus string     `json:"executionStatus,omitempty"`
	Prompt          string     `json:"prompt"`
	Response        string     `json:"response,omitempty"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"createdAt"`
	CompletedAt     *time.Time `json:"completedAt,omitempty"`
}

// GetThreadResponse returns a thread and its ordered conversation turns.
type GetThreadResponse struct {
	Thread ThreadResponse       `json:"thread"`
	Turns  []ThreadTurnResponse `json:"turns"`
}

// ListThreadsResponse represents a paginated list of threads.
type ListThreadsResponse struct {
	Threads []ThreadResponse `json:"threads"`
	Total   int              `json:"total"`
	Limit   int              `json:"limit"`
	Offset  int              `json:"offset"`
}

// AgentMemoryResponse represents a persistent memory entry (Agent Home) for an agent.
type AgentMemoryResponse struct {
	ID                string    `json:"id"`
	AgentID           string    `json:"agentId"`
	Namespace         string    `json:"namespace"`
	WorkspaceName     string    `json:"workspaceName,omitempty"`
	Key               string    `json:"key"`
	Content           string    `json:"content"`
	Summary           string    `json:"summary,omitempty"`
	Kind              string    `json:"kind,omitempty"`
	UpdatedBy         string    `json:"updatedBy,omitempty"`
	Pinned            bool      `json:"pinned"`
	SourceTaskID      string    `json:"sourceTaskId,omitempty"`
	SourceExecutionID string    `json:"sourceExecutionId,omitempty"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// ListAgentMemoriesResponse represents persistent memories for an agent.
type ListAgentMemoriesResponse struct {
	Memories []AgentMemoryResponse `json:"memories"`
}

// PutAgentMemoryRequest upserts a single memory entry for an agent.
type PutAgentMemoryRequest struct {
	WorkspaceName string `json:"workspaceName,omitempty"`
	Key           string `json:"key"`
	Content       string `json:"content"`
	Summary       string `json:"summary,omitempty"`
	Kind          string `json:"kind,omitempty"`
	Pinned        *bool  `json:"pinned,omitempty"`
}

// ExecutionResponse represents the API response for an execution attempt.
type ExecutionResponse struct {
	ID                    string         `json:"id"`
	TaskID                string         `json:"taskId"`
	Namespace             string         `json:"namespace"`
	ThreadID              *string        `json:"threadId,omitempty"`
	WorkspaceName         string         `json:"workspaceName"`
	AttemptNumber         int            `json:"attemptNumber"`
	WorkerID              *string        `json:"workerId,omitempty"`
	LeaseName             *string        `json:"leaseName,omitempty"`
	SandboxName           *string        `json:"sandboxName,omitempty"`
	ResolvedCredentialID  *string        `json:"resolvedCredentialId,omitempty"`
	CredentialName        *string        `json:"credentialName,omitempty"`
	CredentialService     *string        `json:"credentialService,omitempty"`
	Status                ExecutionState `json:"status"`
	PendingInputRequestID string         `json:"pendingInputRequestId,omitempty"`
	ExitCode              *int           `json:"exitCode,omitempty"`
	VerificationPassed    *bool          `json:"verificationPassed,omitempty"`
	VerificationOutput    *string        `json:"verificationOutput,omitempty"`
	TamperDetected        bool           `json:"tamperDetected,omitempty"`
	DiffStat              *string        `json:"diffStat,omitempty"`
	Diff                  *string        `json:"diff,omitempty"`
	ErrorMessage          *string        `json:"errorMessage,omitempty"`
	LogBuffer             *string        `json:"logBuffer,omitempty"`
	Response              *string        `json:"response,omitempty"`
	UsedInputTokens       int64          `json:"usedInputTokens"`
	UsedOutputTokens      int64          `json:"usedOutputTokens"`
	UsedCachedTokens      int64          `json:"usedCachedTokens"`
	UsedTurns             int            `json:"usedTurns"`
	UsedCostCents         float64        `json:"usedCostCents"`
	StartedAt             *time.Time     `json:"startedAt,omitempty"`
	LastHeartbeatAt       *time.Time     `json:"lastHeartbeatAt,omitempty"`
	CompletedAt           *time.Time     `json:"completedAt,omitempty"`
	CreatedAt             time.Time      `json:"createdAt"`
}

// ListExecutionsResponse represents a list of executions.
type ListExecutionsResponse struct {
	Executions []ExecutionResponse `json:"executions"`
}

// AgentResponse represents a persisted agent configuration.
type AgentResponse struct {
	ID                         string     `json:"id"`
	Name                       string     `json:"name"`
	Description                string     `json:"description,omitempty"`
	HarnessID                  string     `json:"harnessId"`
	OwnerKind                  string     `json:"ownerKind"`
	OwnerNamespace             string     `json:"ownerNamespace,omitempty"`
	CredentialID               *string    `json:"credentialId,omitempty"`
	CredentialName             *string    `json:"credentialName,omitempty"`
	CredentialService          *string    `json:"credentialService,omitempty"`
	Enabled                    bool       `json:"enabled"`
	ModelName                  string     `json:"modelName"`
	Identity                   string     `json:"identity,omitempty"`
	SystemPrompt               string     `json:"systemPrompt,omitempty"`
	VerificationCommand        string     `json:"verificationCommand,omitempty"`
	MaxSteps                   int        `json:"maxSteps"`
	TimeoutSeconds             int        `json:"timeoutSeconds"`
	VerificationTimeoutSeconds int        `json:"verificationTimeoutSeconds"`
	ThreadCount                int        `json:"threadCount"`
	TaskCount                  int        `json:"taskCount"`
	LastActiveAt               *time.Time `json:"lastActiveAt,omitempty"`
	CreatedAt                  time.Time  `json:"createdAt"`
	UpdatedAt                  time.Time  `json:"updatedAt"`
	Attribution
}

// CreateAgentRequest defines the payload to create an agent.
type CreateAgentRequest struct {
	ID                         string  `json:"id,omitempty"`
	Name                       string  `json:"name"`
	Description                string  `json:"description,omitempty"`
	HarnessID                  string  `json:"harnessId"`
	OwnerKind                  string  `json:"ownerKind,omitempty"`
	OwnerNamespace             string  `json:"ownerNamespace,omitempty"`
	CredentialID               *string `json:"credentialId,omitempty"`
	Enabled                    *bool   `json:"enabled,omitempty"`
	ModelName                  string  `json:"modelName,omitempty"`
	Identity                   string  `json:"identity,omitempty"`
	SystemPrompt               string  `json:"systemPrompt,omitempty"`
	VerificationCommand        string  `json:"verificationCommand,omitempty"`
	MaxSteps                   *int    `json:"maxSteps,omitempty"`
	TimeoutSeconds             *int    `json:"timeoutSeconds,omitempty"`
	VerificationTimeoutSeconds *int    `json:"verificationTimeoutSeconds,omitempty"`
}

// UpdateAgentRequest defines the payload to patch an existing agent.
type UpdateAgentRequest struct {
	Name                       *string `json:"name,omitempty"`
	Description                *string `json:"description,omitempty"`
	HarnessID                  *string `json:"harnessId,omitempty"`
	CredentialID               *string `json:"credentialId,omitempty"`
	ModelName                  *string `json:"modelName,omitempty"`
	Identity                   *string `json:"identity,omitempty"`
	SystemPrompt               *string `json:"systemPrompt,omitempty"`
	VerificationCommand        *string `json:"verificationCommand,omitempty"`
	MaxSteps                   *int    `json:"maxSteps,omitempty"`
	TimeoutSeconds             *int    `json:"timeoutSeconds,omitempty"`
	VerificationTimeoutSeconds *int    `json:"verificationTimeoutSeconds,omitempty"`
	Enabled                    *bool   `json:"enabled,omitempty"`
}

// ListAgentsResponse represents a list of agents.
type ListAgentsResponse struct {
	Agents     []AgentResponse `json:"agents"`
	NextCursor string          `json:"nextCursor,omitempty"`
	Total      *int            `json:"total,omitempty"`
}

// HarnessSummary describes a user-visible agent runtime harness without internal cluster details.
type HarnessSummary struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Provider          string   `json:"provider,omitempty"`
	RequiresWorkspace bool     `json:"requiresWorkspace"`
	Builtin           bool     `json:"builtin"`
	SupportedAPIModes []string `json:"supportedApiModes"`
	PreferredAPIMode  string   `json:"preferredApiMode,omitempty"`
}

// ListHarnessesResponse represents harnesses available to the authenticated caller.
type ListHarnessesResponse struct {
	Items []HarnessSummary `json:"items"`
}

// SkillResponse represents a namespace-scoped reusable skill.
type SkillResponse struct {
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	Namespace           string    `json:"namespace"`
	Description         string    `json:"description,omitempty"`
	Content             string    `json:"content,omitempty"`
	Enabled             bool      `json:"enabled"`
	SourceType          string    `json:"sourceType"`
	ConnectorSlug       string    `json:"connectorSlug,omitempty"`
	DefaultForNamespace bool      `json:"defaultForNamespace"`
	SourceRepo          string    `json:"sourceRepo,omitempty"`
	PinnedCommitSHA     string    `json:"pinnedCommitSha,omitempty"`
	Subpath             string    `json:"subpath,omitempty"`
	CreatedAt           time.Time `json:"createdAt"`
	UpdatedAt           time.Time `json:"updatedAt"`
}

// CreateSkillRequest defines the payload to create a skill.
type CreateSkillRequest struct {
	Name                string `json:"name"`
	Description         string `json:"description,omitempty"`
	Content             string `json:"content,omitempty"`
	Enabled             *bool  `json:"enabled,omitempty"`
	ConnectorSlug       string `json:"connectorSlug,omitempty"`
	DefaultForNamespace *bool  `json:"defaultForNamespace,omitempty"`
}

// UpdateSkillRequest defines the payload to update a skill.
type UpdateSkillRequest struct {
	Description         *string `json:"description,omitempty"`
	Content             *string `json:"content,omitempty"`
	Enabled             *bool   `json:"enabled,omitempty"`
	ConnectorSlug       *string `json:"connectorSlug,omitempty"`
	DefaultForNamespace *bool   `json:"defaultForNamespace,omitempty"`
}

// ListSkillsResponse represents a list of skills in a namespace.
type ListSkillsResponse struct {
	Skills []SkillResponse `json:"skills"`
}

// ContainerDiagnostic describes the runtime state of a single pod container.
type ContainerDiagnostic struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	State        string `json:"state"`
	Ready        bool   `json:"ready"`
	RestartCount int32  `json:"restartCount"`
	Reason       string `json:"reason,omitempty"`
	Message      string `json:"message,omitempty"`
	ExitCode     *int32 `json:"exitCode,omitempty"`
}

// PodEventDiagnostic describes a Kubernetes event associated with the sandbox pod.
type PodEventDiagnostic struct {
	Type     string     `json:"type"`
	Reason   string     `json:"reason"`
	Message  string     `json:"message"`
	Count    int32      `json:"count"`
	LastSeen *time.Time `json:"lastSeen,omitempty"`
}

// SandboxDiagnosticsResponse represents pod container statuses and recent events for a sandbox.
type SandboxDiagnosticsResponse struct {
	SandboxName string                `json:"sandboxName"`
	Namespace   string                `json:"namespace"`
	PodName     string                `json:"podName"`
	PodPhase    string                `json:"podPhase"`
	Containers  []ContainerDiagnostic `json:"containers"`
	Events      []PodEventDiagnostic  `json:"events"`
}

// FileEntry describes a single file or directory inside a sandbox workspace.
type FileEntry struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	Type      string    `json:"type"` // file, dir, symlink
	Size      int64     `json:"size"`
	Mode      string    `json:"mode"`
	ModTime   time.Time `json:"modTime"`
	IsSymlink bool      `json:"isSymlink,omitempty"`
}

// ListFilesResponse represents a directory listing inside a sandbox workspace.
type ListFilesResponse struct {
	Path      string      `json:"path"`
	Entries   []FileEntry `json:"entries"`
	Truncated bool        `json:"truncated,omitempty"`
}

// ReadFileResponse represents a text preview or binary metadata response for a workspace file.
type ReadFileResponse struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	MimeType  string `json:"mimeType"`
	IsBinary  bool   `json:"isBinary"`
	Truncated bool   `json:"truncated,omitempty"`
	Content   string `json:"content,omitempty"`
}

// WriteFileResponse represents the result of uploading/writing a workspace file.
type WriteFileResponse struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// MkdirResponse represents the result of creating a directory in a sandbox workspace.
type MkdirResponse struct {
	Path string `json:"path"`
}

// DeleteFileResponse represents the result of deleting a file or directory in a sandbox workspace.
type DeleteFileResponse struct {
	Path    string `json:"path"`
	Deleted bool   `json:"deleted"`
}

// NamespaceSummary describes a namespace the authenticated user belongs to.
type NamespaceSummary struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName,omitempty"`
	Role        string `json:"role"`
	IsDefault   bool   `json:"isDefault"`
	MemberCount int    `json:"memberCount,omitempty"`
	IsShared    bool   `json:"isShared,omitempty"`
}

// ListNamespacesResponse represents namespaces accessible to the user.
type ListNamespacesResponse struct {
	Items []NamespaceSummary `json:"items"`
}

// UpdateNamespaceRequest updates editable namespace metadata.
type UpdateNamespaceRequest struct {
	DisplayName string `json:"displayName"`
}

// NamespaceMember represents a member in a namespace.
type NamespaceMember struct {
	UserID      string    `json:"userId"`
	Email       string    `json:"email"`
	DisplayName string    `json:"displayName,omitempty"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"createdAt"`
}

// ListNamespaceMembersResponse represents members of a namespace.
type ListNamespaceMembersResponse struct {
	Items []NamespaceMember `json:"items"`
}

// UpdateNamespaceMemberRoleRequest promotes, demotes, or transfers ownership.
type UpdateNamespaceMemberRoleRequest struct {
	Role string `json:"role"`
}

// NamespaceInvitation represents an invitation to join a namespace.
type NamespaceInvitation struct {
	ID           string     `json:"id"`
	Namespace    string     `json:"namespace"`
	InvitedEmail string     `json:"invitedEmail"`
	Role         string     `json:"role"`
	InvitedBy    string     `json:"invitedBy,omitempty"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	AcceptedBy   string     `json:"acceptedBy,omitempty"`
	AcceptedAt   *time.Time `json:"acceptedAt,omitempty"`
	RevokedAt    *time.Time `json:"revokedAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

// CreateNamespaceInvitationRequest invites an email address to join a namespace.
type CreateNamespaceInvitationRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

// CreateNamespaceInvitationResponse returns the created invitation and one-time raw token.
type CreateNamespaceInvitationResponse struct {
	Invitation NamespaceInvitation `json:"invitation"`
	Token      string              `json:"token"`
}

// ListNamespaceInvitationsResponse represents invitations for a namespace.
type ListNamespaceInvitationsResponse struct {
	Items []NamespaceInvitation `json:"items"`
}

// VerifyNamespaceInvitationResponse returns non-sensitive context for a pending invitation token.
type VerifyNamespaceInvitationResponse struct {
	Namespace            string    `json:"namespace"`
	NamespaceDisplayName string    `json:"namespaceDisplayName,omitempty"`
	InvitedEmail         string    `json:"invitedEmail"`
	Role                 string    `json:"role"`
	ExpiresAt            time.Time `json:"expiresAt"`
}

// AcceptNamespaceInvitationRequest accepts a pending invitation token.
type AcceptNamespaceInvitationRequest struct {
	Token string `json:"token"`
}

// NamespaceMembershipResponse represents the resulting membership after accepting an invitation.
type NamespaceMembershipResponse struct {
	Namespace string    `json:"namespace"`
	UserID    string    `json:"userId"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

// NamespaceAuditEvent represents an immutable audit log entry within a namespace.
type NamespaceAuditEvent struct {
	EventID          string         `json:"eventId"`
	Namespace        string         `json:"namespace"`
	OccurredAt       time.Time      `json:"occurredAt"`
	ActorUserID      string         `json:"actorUserId,omitempty"`
	ActorDisplayName string         `json:"actorDisplayName,omitempty"`
	ActorEmail       string         `json:"actorEmail,omitempty"`
	ActorType        string         `json:"actorType"`
	RequestID        string         `json:"requestId,omitempty"`
	SourceIP         string         `json:"sourceIp,omitempty"`
	UserAgent        string         `json:"userAgent,omitempty"`
	Action           string         `json:"action"`
	Outcome          string         `json:"outcome"`
	StatusCode       int            `json:"statusCode"`
	Reason           string         `json:"reason,omitempty"`
	ResourceType     string         `json:"resourceType"`
	ResourceID       string         `json:"resourceId,omitempty"`
	ResourceName     string         `json:"resourceName,omitempty"`
	ChangedFields    []string       `json:"changedFields,omitempty"`
	Metadata         map[string]any `json:"metadata,omitempty"`
}

// ListNamespaceAuditResponse represents a cursor-paginated page of namespace audit events.
type ListNamespaceAuditResponse struct {
	Items      []NamespaceAuditEvent `json:"items"`
	NextCursor string                `json:"nextCursor,omitempty"`
	HasMore    bool                  `json:"hasMore"`
	Total      *int                  `json:"total,omitempty"`
}

// ScheduleResponse represents a persisted recurring agent schedule.
type ScheduleResponse struct {
	ID                      string     `json:"id"`
	Namespace               string     `json:"namespace"`
	UserID                  *string    `json:"userId,omitempty"`
	Name                    string     `json:"name"`
	CronExpr                string     `json:"cronExpr"`
	Timezone                string     `json:"timezone"`
	AgentID                 string     `json:"agentId"`
	ThreadID                *string    `json:"threadId,omitempty"`
	WorkspaceName           string     `json:"workspaceName,omitempty"`
	Prompt                  string     `json:"prompt"`
	ConcurrencyPolicy       string     `json:"concurrencyPolicy"`
	StartingDeadlineSeconds *int       `json:"startingDeadlineSeconds,omitempty"`
	PreWakeSeconds          int        `json:"preWakeSeconds"`
	Suspended               bool       `json:"suspended"`
	NextRunAt               time.Time  `json:"nextRunAt"`
	PreWakeAt               *time.Time `json:"preWakeAt,omitempty"`
	PreWokenForRunAt        *time.Time `json:"preWokenForRunAt,omitempty"`
	LastRunAt               *time.Time `json:"lastRunAt,omitempty"`
	LastTaskID              *string    `json:"lastTaskId,omitempty"`
	CreatedAt               time.Time  `json:"createdAt"`
	UpdatedAt               time.Time  `json:"updatedAt"`
}

// CreateScheduleRequest defines the payload to create a recurring schedule.
type CreateScheduleRequest struct {
	Name                    string  `json:"name"`
	CronExpr                string  `json:"cronExpr"`
	Timezone                string  `json:"timezone,omitempty"`
	AgentID                 string  `json:"agentId"`
	ThreadID                *string `json:"threadId,omitempty"`
	WorkspaceName           string  `json:"workspaceName,omitempty"`
	Prompt                  string  `json:"prompt"`
	ConcurrencyPolicy       string  `json:"concurrencyPolicy,omitempty"`
	StartingDeadlineSeconds *int    `json:"startingDeadlineSeconds,omitempty"`
	PreWakeSeconds          *int    `json:"preWakeSeconds,omitempty"`
	Suspended               *bool   `json:"suspended,omitempty"`
}

// UpdateScheduleRequest defines the payload to update a recurring schedule.
type UpdateScheduleRequest struct {
	Name                    *string `json:"name,omitempty"`
	CronExpr                *string `json:"cronExpr,omitempty"`
	Timezone                *string `json:"timezone,omitempty"`
	AgentID                 *string `json:"agentId,omitempty"`
	ThreadID                *string `json:"threadId,omitempty"`
	WorkspaceName           *string `json:"workspaceName,omitempty"`
	Prompt                  *string `json:"prompt,omitempty"`
	ConcurrencyPolicy       *string `json:"concurrencyPolicy,omitempty"`
	StartingDeadlineSeconds *int    `json:"startingDeadlineSeconds,omitempty"`
	PreWakeSeconds          *int    `json:"preWakeSeconds,omitempty"`
	Suspended               *bool   `json:"suspended,omitempty"`
}

// ListSchedulesResponse represents a list of recurring schedules.
type ListSchedulesResponse struct {
	Schedules []ScheduleResponse `json:"schedules"`
}

// CatalogConnectorRule defines a suggested HTTP allow or deny rule in a catalog template.
type CatalogConnectorRule struct {
	Methods     []string `json:"methods"`
	PathPattern string   `json:"pathPattern"`
	Effect      string   `json:"effect"`
}

// CatalogConnectorToolRule defines a suggested MCP tool allow or deny rule in a catalog template.
type CatalogConnectorToolRule struct {
	Name   string `json:"name"`
	Effect string `json:"effect"`
}

// CatalogPluginPointer identifies the immutable pinned Git plugin bundle linked to a catalog entry.
type CatalogPluginPointer struct {
	SourceRepo string     `json:"sourceRepo"`
	CommitSHA  string     `json:"commitSha"`
	Subpath    string     `json:"subpath,omitempty"`
	Version    string     `json:"version,omitempty"`
	ImportedAt *time.Time `json:"importedAt,omitempty"`
}

// CatalogSkillSummary exposes read-only metadata for a skill bundled inside a catalog plugin.
type CatalogSkillSummary struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// ConnectorCatalogItem represents a platform-wide connector template containing zero secrets.
type ConnectorCatalogItem struct {
	ID                          string                     `json:"id"`
	Slug                        string                     `json:"slug"`
	DisplayName                 string                     `json:"displayName"`
	Description                 string                     `json:"description,omitempty"`
	IconKey                     string                     `json:"iconKey,omitempty"`
	IconURL                     string                     `json:"iconUrl,omitempty"`
	AuthorName                  string                     `json:"authorName,omitempty"`
	AuthorURL                   string                     `json:"authorUrl,omitempty"`
	HomepageURL                 string                     `json:"homepageUrl,omitempty"`
	License                     string                     `json:"license,omitempty"`
	Category                    string                     `json:"category"`
	Kind                        string                     `json:"kind"`
	DefaultUpstreamURL          string                     `json:"defaultUpstreamUrl,omitempty"`
	DefaultAuthType             string                     `json:"defaultAuthType"`
	DefaultHeaderName           string                     `json:"defaultHeaderName,omitempty"`
	DefaultQueryParam           string                     `json:"defaultQueryParam,omitempty"`
	DefaultOAuthClientID        string                     `json:"defaultOAuthClientId,omitempty"`
	DefaultOAuthScope           string                     `json:"defaultOAuthScope,omitempty"`
	HasDefaultOAuthClientSecret bool                       `json:"hasDefaultOAuthClientSecret,omitempty"`
	SuggestedRules              []CatalogConnectorRule     `json:"suggestedRules,omitempty"`
	SuggestedAllowedTools       []CatalogConnectorToolRule `json:"suggestedAllowedTools,omitempty"`
	Plugin                      *CatalogPluginPointer      `json:"plugin,omitempty"`
	DiscoveredSkills            []CatalogSkillSummary      `json:"discoveredSkills,omitempty"`
	Enabled                     bool                       `json:"enabled"`
	BuiltIn                     bool                       `json:"builtIn"`
	CreatedAt                   time.Time                  `json:"createdAt"`
	UpdatedAt                   time.Time                  `json:"updatedAt"`
}

// ListConnectorCatalogResponse lists connector catalog templates.
type ListConnectorCatalogResponse struct {
	Items []ConnectorCatalogItem `json:"items"`
}

// UpsertConnectorCatalogRequest defines the payload to create a catalog template.
type UpsertConnectorCatalogRequest struct {
	Slug                  string                     `json:"slug"`
	DisplayName           string                     `json:"displayName"`
	Description           string                     `json:"description,omitempty"`
	IconKey               string                     `json:"iconKey,omitempty"`
	IconURL               string                     `json:"iconUrl,omitempty"`
	Category              string                     `json:"category,omitempty"`
	Kind                  string                     `json:"kind"`
	DefaultUpstreamURL    string                     `json:"defaultUpstreamUrl,omitempty"`
	DefaultAuthType       string                     `json:"defaultAuthType,omitempty"`
	DefaultHeaderName     string                     `json:"defaultHeaderName,omitempty"`
	DefaultQueryParam     string                     `json:"defaultQueryParam,omitempty"`
	SuggestedRules        []CatalogConnectorRule     `json:"suggestedRules,omitempty"`
	SuggestedAllowedTools []CatalogConnectorToolRule `json:"suggestedAllowedTools,omitempty"`
	Enabled               *bool                      `json:"enabled,omitempty"`
}

// UpdateConnectorCatalogRequest defines a partial update payload for a catalog template.
type UpdateConnectorCatalogRequest struct {
	DisplayName              *string                    `json:"displayName,omitempty"`
	Description              *string                    `json:"description,omitempty"`
	IconKey                  *string                    `json:"iconKey,omitempty"`
	IconURL                  *string                    `json:"iconUrl,omitempty"`
	Category                 *string                    `json:"category,omitempty"`
	Kind                     *string                    `json:"kind,omitempty"`
	DefaultUpstreamURL       *string                    `json:"defaultUpstreamUrl,omitempty"`
	DefaultAuthType          *string                    `json:"defaultAuthType,omitempty"`
	DefaultHeaderName        *string                    `json:"defaultHeaderName,omitempty"`
	DefaultQueryParam        *string                    `json:"defaultQueryParam,omitempty"`
	DefaultOAuthClientID     *string                    `json:"defaultOAuthClientId,omitempty"`
	DefaultOAuthClientSecret *string                    `json:"defaultOAuthClientSecret,omitempty"`
	DefaultOAuthScope        *string                    `json:"defaultOAuthScope,omitempty"`
	SuggestedRules           []CatalogConnectorRule     `json:"suggestedRules,omitempty"`
	SuggestedAllowedTools    []CatalogConnectorToolRule `json:"suggestedAllowedTools,omitempty"`
	Enabled                  *bool                      `json:"enabled,omitempty"`
}

// ImportConnectorPluginRequest imports a declarative plugin bundle from a Git repository.
// Either CommitSHA (40-char lowercase hex) or Ref (resolved to a 40-char SHA) must be provided.
type ImportConnectorPluginRequest struct {
	Slug      string `json:"slug"`
	Category  string `json:"category,omitempty"`
	IconKey   string `json:"iconKey,omitempty"`
	IconURL   string `json:"iconUrl,omitempty"`
	RepoURL   string `json:"repoUrl"`
	CommitSHA string `json:"commitSha,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Subpath   string `json:"subpath,omitempty"`
}

// ImportConnectorPluginResponse summarizes an imported plugin bundle.
type ImportConnectorPluginResponse struct {
	Item             ConnectorCatalogItem `json:"item"`
	DiscoveredSkills []string             `json:"discoveredSkills"`
	SkippedPaths     []string             `json:"skippedPaths,omitempty"`
}

// SyncConnectorCatalogRequest optionally specifies a branch/tag ref when syncing a plugin template.
type SyncConnectorCatalogRequest struct {
	Ref   string `json:"ref,omitempty"`
	Force bool   `json:"force,omitempty"`
}

// SyncConnectorCatalogResponse reports the result of checking a catalog plugin for updates.
type SyncConnectorCatalogResponse struct {
	Item             ConnectorCatalogItem `json:"item"`
	Updated          bool                 `json:"updated"`
	PreviousSHA      string               `json:"previousSha,omitempty"`
	CurrentSHA       string               `json:"currentSha"`
	DiscoveredSkills []string             `json:"discoveredSkills,omitempty"`
	SkippedPaths     []string             `json:"skippedPaths,omitempty"`
}

// DiscoverConnectorPluginsRequest discovers plugin templates from a Git marketplace or monorepo.
type DiscoverConnectorPluginsRequest struct {
	RepoURL   string `json:"repoUrl"`
	CommitSHA string `json:"commitSha,omitempty"`
	Ref       string `json:"ref,omitempty"`
}

// DiscoveredConnectorPlugin represents a plugin template discovered inside a repository.
type DiscoveredConnectorPlugin struct {
	Slug            string `json:"slug"`
	DisplayName     string `json:"displayName,omitempty"`
	Description     string `json:"description,omitempty"`
	Category        string `json:"category,omitempty"`
	SourceRepo      string `json:"sourceRepo"`
	Ref             string `json:"ref,omitempty"`
	Subpath         string `json:"subpath,omitempty"`
	IconURL         string `json:"iconUrl,omitempty"`
	AlreadyImported bool   `json:"alreadyImported"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ExistingSHA     string `json:"existingSha,omitempty"`
}

// DiscoverConnectorPluginsResponse returns discovered plugins annotated with import status.
type DiscoverConnectorPluginsResponse struct {
	RepoURL   string                      `json:"repoUrl"`
	CommitSHA string                      `json:"commitSha"`
	Items     []DiscoveredConnectorPlugin `json:"items"`
}

// BulkImportConnectorPluginItem identifies a single plugin to import in a bulk request.
type BulkImportConnectorPluginItem struct {
	Slug      string `json:"slug"`
	Category  string `json:"category,omitempty"`
	IconKey   string `json:"iconKey,omitempty"`
	IconURL   string `json:"iconUrl,omitempty"`
	RepoURL   string `json:"repoUrl"`
	CommitSHA string `json:"commitSha,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Subpath   string `json:"subpath,omitempty"`
}

// BulkImportConnectorPluginsRequest imports multiple plugin templates with bounded concurrency.
type BulkImportConnectorPluginsRequest struct {
	Items []BulkImportConnectorPluginItem `json:"items"`
}

// BulkImportConnectorPluginResult reports the outcome of importing a single plugin in a bulk request.
type BulkImportConnectorPluginResult struct {
	Slug             string                `json:"slug"`
	RepoURL          string                `json:"repoUrl,omitempty"`
	Subpath          string                `json:"subpath,omitempty"`
	Status           string                `json:"status"` // imported, updated, skipped, failed
	Error            string                `json:"error,omitempty"`
	Item             *ConnectorCatalogItem `json:"item,omitempty"`
	DiscoveredSkills []string              `json:"discoveredSkills,omitempty"`
	SkippedPaths     []string              `json:"skippedPaths,omitempty"`
}

// BulkImportConnectorPluginsResponse summarizes the per-item outcomes of a bulk plugin import.
type BulkImportConnectorPluginsResponse struct {
	Results []BulkImportConnectorPluginResult `json:"results"`
}

// DiscoveredToolAnnotations carries untrusted upstream tool hints as UI labels only.
type DiscoveredToolAnnotations struct {
	ReadOnlyHint    *bool `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool `json:"openWorldHint,omitempty"`
}

// DiscoveredTool describes a single MCP tool returned by POST /api/v1/connectors/{slug}/discover-tools.
type DiscoveredTool struct {
	Name            string                     `json:"name"`
	Description     string                     `json:"description,omitempty"`
	InputSchema     map[string]any             `json:"inputSchema,omitempty"`
	Annotations     *DiscoveredToolAnnotations `json:"annotations,omitempty"`
	SchemaDigest    string                     `json:"schemaDigest"`
	SuggestedEffect string                     `json:"suggestedEffect,omitempty"`
}

// DiscoverToolsResponse returns discovered MCP tools without modifying allowed_tools.
type DiscoverToolsResponse struct {
	Tools []DiscoveredTool `json:"tools"`
}
