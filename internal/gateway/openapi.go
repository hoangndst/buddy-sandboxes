package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// NewHumaConfig returns the canonical OpenAPI 3.1 configuration for Buddy Sandboxes.
func NewHumaConfig() huma.Config {
	cfg := huma.DefaultConfig("Buddy Sandboxes API", "v1.0.0")
	cfg.CreateHooks = nil
	cfg.OnAddOperation = append(cfg.OnAddOperation, func(oapi *huma.OpenAPI, op *huma.Operation) {
		if op.Responses == nil {
			op.Responses = make(map[string]*huma.Response)
		}
		op.Responses["default"] = &huma.Response{
			Description: "Error response",
			Content: map[string]*huma.MediaType{
				"text/plain": {
					Schema: &huma.Schema{
						Type:        "string",
						Description: "Error message",
					},
				},
			},
		}
		if oapi.Components != nil && oapi.Components.Schemas != nil {
			delete(oapi.Components.Schemas.Map(), "ErrorModel")
		}
	})
	cfg.OpenAPI.Info.Description = "Kubernetes-native isolated execution sandbox platform for AI coding agents."
	cfg.DocsPath = "/docs"
	cfg.OpenAPIPath = "/openapi"
	if cfg.OpenAPI.Components == nil {
		cfg.OpenAPI.Components = &huma.Components{}
	}
	cfg.OpenAPI.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		"BearerAuth": {
			Type:         "http",
			Scheme:       "bearer",
			BearerFormat: "Token",
			Description:  "Buddy user authentication token or service capability token",
		},
	}
	cfg.OpenAPI.Security = []map[string][]string{
		{"BearerAuth": {}},
	}
	return cfg
}

// Sandbox Inputs and Outputs for OpenAPI Documentation

type CreateSandboxInput struct {
	Body apiv1.CreateSandboxRequest
}

type CreateSandboxOutput struct {
	Body apiv1.SandboxResponse
}

type ListSandboxesInput struct{}

type ListSandboxesOutput struct {
	Body apiv1.ListSandboxesResponse
}

type GetSandboxInput struct {
	Name string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
}

type GetSandboxOutput struct {
	Body apiv1.SandboxResponse
}

type DeleteSandboxInput struct {
	Name string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
}

type DeleteSandboxOutput struct {
	Status int
}

type GetSandboxLogsInput struct {
	Name       string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Follow     bool   `query:"follow" doc:"Stream logs continuously"`
	Previous   bool   `query:"previous" doc:"Return logs for the previous terminated container instance"`
	TailLines  int64  `query:"tailLines" doc:"Number of lines to read from the end of the logs"`
	Timestamps bool   `query:"timestamps" doc:"Include RFC3339 timestamps in log output"`
	Container  string `query:"container" doc:"Target container to stream logs from (defaults to agent)"`
}

type GetSandboxLogsOutput struct {
	ContentType string `header:"Content-Type" example:"text/plain; charset=utf-8"`
	Body        []byte
}

type GetSandboxDiagnosticsInput struct {
	Name string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
}

type GetSandboxDiagnosticsOutput struct {
	Body apiv1.SandboxDiagnosticsResponse
}

type SuspendSandboxInput struct {
	Name string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
}

type SuspendSandboxOutput struct {
	Body apiv1.SandboxResponse
}

type ResumeSandboxInput struct {
	Name string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
}

type ResumeSandboxOutput struct {
	Body apiv1.SandboxResponse
}

type UploadSandboxWorkspaceResponse struct {
	Status string `json:"status" doc:"Upload operation status" example:"uploaded"`
	Path   string `json:"path" doc:"Destination filesystem path in sandbox" example:"/workspace"`
}

type UploadSandboxWorkspaceInput struct {
	Name      string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Path      string `query:"path" doc:"Target directory inside sandbox workspace"`
	File      string `query:"file" doc:"Filename when uploading a single file"`
	Directory string `query:"directory" doc:"Directory name when uploading a directory"`
	RawBody   []byte
}

type ListSandboxFilesInput struct {
	Name string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Path string `query:"path" doc:"Workspace-relative directory path"`
}

type ListSandboxFilesOutput struct {
	Body apiv1.ListFilesResponse
}

type ReadSandboxFileContentInput struct {
	Name     string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Path     string `query:"path" doc:"Workspace-relative file path" required:"true"`
	Download bool   `query:"download" doc:"Stream raw file bytes as attachment when true"`
}

type ReadSandboxFileContentOutput struct {
	Body apiv1.ReadFileResponse
}

type WriteSandboxFileContentInput struct {
	Name    string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Path    string `query:"path" doc:"Workspace-relative file path" required:"true"`
	RawBody []byte
}

type WriteSandboxFileContentOutput struct {
	Body apiv1.WriteFileResponse
}

type MkdirSandboxWorkspaceInput struct {
	Name string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Path string `query:"path" doc:"Workspace-relative directory path" required:"true"`
}

type MkdirSandboxWorkspaceOutput struct {
	Body apiv1.MkdirResponse
}

type DeleteSandboxFileInput struct {
	Name      string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Path      string `query:"path" doc:"Workspace-relative file or directory path" required:"true"`
	Recursive bool   `query:"recursive" doc:"Delete directory contents recursively"`
}

type DeleteSandboxFileOutput struct {
	Body apiv1.DeleteFileResponse
}

type UploadSandboxWorkspaceOutput struct {
	Body UploadSandboxWorkspaceResponse
}

type DownloadSandboxWorkspaceInput struct {
	Name          string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Path          string `query:"path" doc:"Path within workspace to archive and download"`
	WorkspaceRoot bool   `query:"workspaceRoot" doc:"Archive the contents of the effective workspace mount"`
}

type DownloadSandboxWorkspaceOutput struct {
	ContentType string `header:"Content-Type" example:"application/x-tar"`
	Body        []byte
}

type ExecSandboxInput struct {
	Name string   `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Cmd  []string `query:"cmd" doc:"Command and arguments to execute"`
	TTY  bool     `query:"tty" doc:"Allocate pseudo-TTY"`
}

type PortForwardSandboxInput struct {
	Name string `path:"name" doc:"Unique sandbox identifier" minLength:"1" maxLength:"63"`
	Port int    `query:"port" required:"true" doc:"Target TCP port inside sandbox pod"`
}

// Session Inputs and Outputs for OpenAPI Documentation

type CreateSessionInput struct {
	SandboxName string `path:"name" doc:"Parent sandbox identifier"`
	Body        apiv1.CreateSessionRequest
}

type CreateSessionOutput struct {
	Body apiv1.SessionResponse
}

type ListSessionsInput struct {
	SandboxName string `path:"name" doc:"Parent sandbox identifier"`
}

type ListSessionsOutput struct {
	Body apiv1.ListSessionsResponse
}

type GetSessionInput struct {
	SandboxName string `path:"name" doc:"Parent sandbox identifier"`
	SessionID   string `path:"sessionID" doc:"Unique session UUID"`
}

type GetSessionOutput struct {
	Body apiv1.SessionResponse
}

type DeleteSessionInput struct {
	SandboxName string `path:"name" doc:"Parent sandbox identifier"`
	SessionID   string `path:"sessionID" doc:"Unique session UUID"`
}

type DeleteSessionOutput struct {
	Body struct {
		Status string `json:"status" doc:"Session termination status" example:"terminated"`
	}
}

type StreamSessionInput struct {
	SandboxName string `path:"name" doc:"Parent sandbox identifier"`
	SessionID   string `path:"sessionID" doc:"Unique session UUID"`
}

// Task Inputs and Outputs for OpenAPI Documentation

type CreateTaskInput struct {
	IdempotencyKey string `header:"Idempotency-Key" required:"true" maxLength:"128" doc:"Unique idempotency key for task submission"`
	Body           apiv1.CreateTaskRequest
}

type CreateTaskOutput struct {
	Body apiv1.TaskResponse
}

type ListTasksInput struct {
	Namespace  string `query:"namespace" doc:"Filter tasks by namespace (admin only)"`
	ThreadID   string `query:"threadId" doc:"Filter tasks by thread identifier"`
	ScheduleID string `query:"scheduleId" doc:"Filter tasks by schedule identifier"`
	Workspace  string `query:"workspace" doc:"Filter tasks by workspace name"`
	Status     string `query:"status" doc:"Filter tasks by lifecycle status (pending, running, waiting_for_input, verifying, succeeded, failed, cancelled, TestTamperingDetected, BudgetExceeded)"`
	Q          string `query:"q" maxLength:"128" doc:"Case-insensitive substring search across task ID, prompt, workspace name, and agent name"`
	Limit      int    `query:"limit" doc:"Maximum number of tasks to return (1-100, default 50)"`
	Offset     int    `query:"offset" doc:"Number of matching tasks to skip"`
}

type ListTasksOutput struct {
	Body apiv1.ListTasksResponse
}

type GetTaskInput struct {
	ID string `path:"id" doc:"Unique task identifier"`
}

type GetTaskOutput struct {
	Body apiv1.TaskResponse
}

type CancelTaskInput struct {
	ID string `path:"id" doc:"Unique task identifier"`
}

type CancelTaskOutput struct {
	Body struct {
		ID     string `json:"id" doc:"Cancelled task identifier"`
		Status string `json:"status" doc:"Cancellation status (cancelled)" example:"cancelled"`
	}
}

type ListExecutionsInput struct {
	TaskID string `path:"id" doc:"Parent task identifier"`
}

type ListExecutionsOutput struct {
	Body apiv1.ListExecutionsResponse
}

type GetExecutionInput struct {
	ID string `path:"id" doc:"Unique execution identifier"`
}

type GetExecutionOutput struct {
	Body apiv1.ExecutionResponse
}

type GetExecutionEventsInput struct {
	ID     string `path:"id"`
	After  int32  `query:"after" minimum:"0"`
	LastID string `header:"Last-Event-ID"`
	Follow bool   `query:"follow" default:"true"`
}

type GetExecutionEventsOutput struct {
	ContentType string `header:"Content-Type" example:"text/event-stream; charset=utf-8"`
	Body        []byte
}

type GetExecutionLogsInput struct {
	ID string `path:"id" doc:"Unique execution identifier"`
}

type GetExecutionLogsOutput struct {
	ContentType string `header:"Content-Type" example:"text/plain; charset=utf-8"`
	Body        []byte
}

type CreateAgentInput struct {
	Body apiv1.CreateAgentRequest
}

type CreateAgentOutput struct {
	Body apiv1.AgentResponse
}

type ListAgentsInput struct {
	Namespace string `query:"namespace" doc:"Filter agents by owner namespace (admin only)"`
	Status    string `query:"status" doc:"Filter agents by enabled state (enabled, disabled, all)"`
	Q         string `query:"q" maxLength:"128" doc:"Case-insensitive substring search across agent ID, name, description, harness ID, and model name"`
	Limit     int    `query:"limit" doc:"Optional maximum number of agents to return (1-100)"`
	Offset    int    `query:"offset" doc:"Number of matching agents to skip"`
}

type ListAgentsOutput struct {
	Body apiv1.ListAgentsResponse
}

type GetAgentInput struct {
	ID string `path:"id" doc:"Unique agent identifier" minLength:"1"`
}

type GetAgentOutput struct {
	Body apiv1.AgentResponse
}

type UpdateAgentInput struct {
	ID   string `path:"id" doc:"Unique agent identifier" minLength:"1"`
	Body apiv1.UpdateAgentRequest
}

type UpdateAgentOutput struct {
	Body apiv1.AgentResponse
}

type DeleteAgentInput struct {
	ID string `path:"id" doc:"Unique agent identifier" minLength:"1"`
}

type DeleteAgentOutput struct{}

type ListAgentMemoriesInput struct {
	ID        string `path:"id" doc:"Unique agent identifier" minLength:"1"`
	Workspace string `query:"workspace" doc:"Optional workspace name filter"`
	Global    string `query:"global" doc:"Set to true to return only namespace-global memories"`
	Pinned    string `query:"pinned" doc:"Optional filter: true or false"`
	Kind      string `query:"kind" doc:"Optional memory kind filter (user, convention, tool_note, fact, preference, topic)"`
}

type ListAgentMemoriesOutput struct {
	Body apiv1.ListAgentMemoriesResponse
}

type PutAgentMemoryInput struct {
	ID   string `path:"id" doc:"Unique agent identifier" minLength:"1"`
	Body apiv1.PutAgentMemoryRequest
}

type PutAgentMemoryOutput struct {
	Body apiv1.AgentMemoryResponse
}

type DeleteAgentMemoryInput struct {
	ID        string `path:"id" doc:"Unique agent identifier" minLength:"1"`
	Key       string `path:"key" doc:"Memory key" minLength:"1"`
	Workspace string `query:"workspace" doc:"Optional workspace name"`
}

type DeleteAgentMemoryOutput struct{}

type CreateThreadInput struct {
	Body apiv1.CreateThreadRequest
}

type CreateThreadOutput struct {
	Body apiv1.ThreadResponse
}

type ListThreadsInput struct {
	AgentID   string `query:"agentId" doc:"Filter by agent identifier"`
	Workspace string `query:"workspace" doc:"Filter by workspace name"`
	Status    string `query:"status" doc:"Filter by status (active, archived)"`
	Limit     int    `query:"limit" doc:"Maximum number of threads to return"`
	Offset    int    `query:"offset" doc:"Pagination offset"`
}

type ListThreadsOutput struct {
	Body apiv1.ListThreadsResponse
}

type GetThreadInput struct {
	ID string `path:"id" doc:"Unique thread identifier" minLength:"1"`
}

type GetThreadOutput struct {
	Body apiv1.GetThreadResponse
}

type UpdateThreadInput struct {
	ID   string `path:"id" doc:"Unique thread identifier" minLength:"1"`
	Body apiv1.UpdateThreadRequest
}

type UpdateThreadOutput struct {
	Body apiv1.ThreadResponse
}

type DeleteThreadInput struct {
	ID string `path:"id" doc:"Unique thread identifier" minLength:"1"`
}

type DeleteThreadOutput struct{}

// Identity and Credential Inputs and Outputs

type WhoAmIInput struct{}

type WhoAmIOutput struct {
	Body apiv1.WhoAmIResponse
}

type OwnTokensInput struct {
	IncludeRevoked bool `query:"includeRevoked"`
}
type OwnTokensOutput struct{ Body []identity.TokenRecord }
type RevokeOwnTokenInput struct {
	TokenID string `path:"tokenID"`
}
type RevokeOwnTokenOutput struct{ Status int }
type CreateAuthSessionInput struct{}
type CreateAuthSessionOutput struct{ Body map[string]any }
type RevokeCurrentAuthSessionInput struct{}
type RevokeCurrentAuthSessionOutput struct{ Status int }
type StartDeviceAuthorizationInput struct {
	Body struct {
		ClientLabel string `json:"clientLabel"`
	}
}
type StartDeviceAuthorizationOutput struct {
	Body struct {
		DeviceCode      string    `json:"deviceCode"`
		UserCode        string    `json:"userCode"`
		VerificationURI string    `json:"verificationUri"`
		ExpiresAt       time.Time `json:"expiresAt"`
		Interval        int       `json:"interval"`
	}
}
type PollDeviceAuthorizationInput struct {
	Body struct {
		DeviceCode string `json:"deviceCode"`
	}
}
type PollDeviceAuthorizationOutput struct {
	Body struct {
		Status         string    `json:"status"`
		Token          string    `json:"token,omitempty"`
		ExpiresAt      time.Time `json:"expiresAt"`
		TokenExpiresAt time.Time `json:"tokenExpiresAt,omitempty"`
		Interval       int       `json:"interval"`
	}
}
type StartGitHubOAuthInput struct {
	Body struct {
		Intent           string `json:"intent" enum:"login,link"`
		State            string `json:"state" minLength:"32" maxLength:"200"`
		HandoffChallenge string `json:"handoffChallenge" minLength:"43" maxLength:"43"`
	}
}
type StartGitHubOAuthOutput struct {
	Body struct {
		TransactionID    string    `json:"transactionId"`
		AuthorizationURL string    `json:"authorizationUrl"`
		ExpiresAt        time.Time `json:"expiresAt"`
	}
}
type GitHubOAuthCallbackInput struct {
	Code  string `query:"code"`
	State string `query:"state"`
}
type GitHubOAuthCallbackOutput struct {
	Status   int
	Location string `header:"Location"`
}
type ExchangeBrowserHandoffInput struct {
	Body struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
	}
}
type ExchangeBrowserHandoffOutput struct{ Body map[string]any }
type GitHubLoginAttemptInput struct {
	AttemptID string `path:"attemptID"`
}
type GitHubLoginAttemptOutput struct{ Body map[string]any }
type CompleteGitHubLoginAttemptOutput struct{ Body map[string]any }
type DeviceAuthorizationActionInput struct {
	Body struct {
		UserCode string `json:"userCode"`
	}
}
type InspectDeviceAuthorizationOutput struct {
	Body struct {
		ClientLabel                 string         `json:"clientLabel"`
		ClientLabelVerified         bool           `json:"clientLabelVerified"`
		RequestedAt                 time.Time      `json:"requestedAt"`
		ExpiresAt                   time.Time      `json:"expiresAt"`
		CredentialKind              string         `json:"credentialKind"`
		CredentialLifetimeSeconds   int            `json:"credentialLifetimeSeconds"`
		Permissions                 []string       `json:"permissions"`
		Account                     map[string]any `json:"account"`
		ProviderCredentialsIncluded bool           `json:"providerCredentialsIncluded"`
	}
}
type DeviceAuthorizationActionOutput struct{ Status int }
type IssueWSTicketInput struct {
	Body struct {
		Purpose  string `json:"purpose"`
		TargetID string `json:"targetId"`
	}
}
type IssueWSTicketOutput struct {
	Body struct {
		Ticket    string    `json:"ticket"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
}

type ListUsersInput struct{}

type ListUsersOutput struct {
	Body struct {
		Items []apiv1.User `json:"items" doc:"List of registered users"`
	}
}

type CreateUserInput struct {
	IdempotencyKey string `header:"Idempotency-Key" doc:"Installation-wide idempotency key for this request"`
	Body           struct {
		Email       string `json:"email" doc:"User email address" minLength:"3" maxLength:"254"`
		DisplayName string `json:"displayName,omitempty" doc:"Optional user display name" maxLength:"80"`
	}
}

type CreateUserOutput struct {
	Body apiv1.ProvisioningOperation
}

type GetProvisioningInput struct {
	OperationID string `path:"operationID" doc:"Provisioning operation identifier"`
}

type GetProvisioningOutput struct {
	Body apiv1.ProvisioningOperation
}

type UpdateUserStatusInput struct {
	ID   string `path:"id" doc:"Target user identifier"`
	Body struct {
		Disabled bool `json:"disabled" doc:"Whether the user account is disabled"`
	}
}

type UpdateUserStatusOutput struct {
	Status int
}

type UpdateUserRoleInput struct {
	ID   string `path:"id" doc:"Target user identifier"`
	Body struct {
		Role string `json:"role" enum:"admin,user" doc:"Assigned user role"`
	}
}

type UpdateUserRoleOutput struct {
	Status int
}

type UpdateUserQuotaInput struct {
	ID   string `path:"id" doc:"Target user identifier"`
	Body apiv1.UpdateUserQuotaRequest
}

type UpdateUserQuotaOutput struct {
	Body apiv1.User
}

type SystemSettingsOutput struct {
	Body apiv1.SystemSettingsResponse
}

type UpdateSystemSettingsInput struct {
	Body apiv1.UpdateSystemSettingsRequest
}

type PlatformInstructionsOutput struct {
	Body apiv1.PlatformInstructionsResponse
}

type UpdatePlatformInstructionsInput struct {
	Body apiv1.UpdatePlatformInstructionsRequest
}

type NamespacePolicyInput struct {
	Namespace string `path:"namespace" doc:"Managed tenant namespace name" minLength:"1" maxLength:"63"`
}

type UpdateNamespacePolicyInput struct {
	Namespace string `path:"namespace" doc:"Managed tenant namespace name" minLength:"1" maxLength:"63"`
	Body      apiv1.UpdateNamespacePolicyRequest
}

type NamespacePolicyOutput struct {
	Body apiv1.NamespacePolicyResponse
}

type IssueUserTokenInput struct {
	ID string `path:"id" doc:"Target user identifier"`
}

type IssueUserTokenOutput struct {
	Body struct {
		ID        string    `json:"id" doc:"Token identifier"`
		Token     string    `json:"token" doc:"Bearer authentication token secret"`
		ExpiresAt time.Time `json:"expiresAt" doc:"Token expiration timestamp"`
	}
}

type RevokeUserTokenInput struct {
	ID      string `path:"id" doc:"Target user identifier"`
	TokenID string `path:"tokenID" doc:"Token identifier to revoke"`
}

type RevokeUserTokenOutput struct {
	Status int
}

type ListAdminUserSandboxesInput struct {
	ID string `path:"id" doc:"Target user identifier"`
}

type DeleteAdminUserSandboxInput struct {
	ID   string `path:"id" doc:"Target user identifier"`
	Name string `path:"name" doc:"Sandbox identifier"`
}

type AdminHarnessItem struct {
	ID                string    `json:"id" doc:"Harness identifier"`
	Name              string    `json:"name,omitempty" doc:"Custom harness display name"`
	Image             string    `json:"image" doc:"Container image reference"`
	Entrypoint        string    `json:"entrypoint" doc:"Container entrypoint script"`
	Provider          string    `json:"provider" doc:"Fixed provider service if constrained"`
	RequiresWorkspace bool      `json:"requiresWorkspace" doc:"Whether a persistent workspace is required"`
	ModelAllowlist    []string  `json:"modelAllowlist,omitempty" doc:"Optional list of allowed model names"`
	AllowedNamespaces []string  `json:"allowedNamespaces,omitempty" doc:"Optional list of Kubernetes namespaces allowed to use this harness"`
	Builtin           bool      `json:"builtin" doc:"Whether this is a built-in platform harness"`
	SupportedAPIModes []string  `json:"supportedApiModes,omitempty" doc:"Wire protocol API modes supported by this harness"`
	PreferredAPIMode  string    `json:"preferredApiMode,omitempty" doc:"Preferred wire protocol API mode for this harness"`
	SpecVersion       string    `json:"specVersion" doc:"Adapter contract specification version"`
	Enabled           bool      `json:"enabled" doc:"Whether this harness is enabled for dispatch"`
	CreatedAt         time.Time `json:"createdAt" doc:"Creation timestamp"`
	UpdatedAt         time.Time `json:"updatedAt" doc:"Last update timestamp"`
}

type ListHarnessesInput struct {
	Namespace string `query:"namespace" doc:"Optional namespace filter for platform admins"`
}

type ListHarnessesOutput struct {
	Body apiv1.ListHarnessesResponse
}

type ListAdminHarnessesInput struct{}

type ListAdminHarnessesOutput struct {
	Body struct {
		Items []AdminHarnessItem `json:"items" doc:"Registered harnesses"`
	}
}

type GetAdminHarnessInput struct {
	ID string `path:"id" doc:"Target harness identifier"`
}

type GetAdminHarnessOutput struct {
	Body AdminHarnessItem
}

type UpdateAdminHarnessInput struct {
	ID   string `path:"id" doc:"Target harness identifier"`
	Body struct {
		Image             *string   `json:"image,omitempty" doc:"Updated container image reference (built-in only)"`
		Entrypoint        *string   `json:"entrypoint,omitempty" doc:"Updated entrypoint (immutable)"`
		Provider          *string   `json:"provider,omitempty" doc:"Updated provider (immutable)"`
		RequiresWorkspace *bool     `json:"requiresWorkspace,omitempty" doc:"Updated workspace requirement (non-builtin only)"`
		ModelAllowlist    *[]string `json:"modelAllowlist,omitempty" doc:"Updated model allowlist (non-builtin only)"`
		AllowedNamespaces *[]string `json:"allowedNamespaces,omitempty" doc:"Updated allowed namespaces (non-builtin only)"`
		Enabled           *bool     `json:"enabled,omitempty" doc:"Whether the harness is enabled"`
	}
}

type UpdateAdminHarnessOutput struct {
	Body AdminHarnessItem
}

type CreateAdminHarnessInput struct {
	Body struct {
		Name              string   `json:"name" doc:"Custom harness name"`
		Image             string   `json:"image" doc:"Digest-pinned container image reference"`
		Entrypoint        string   `json:"entrypoint,omitempty" doc:"Optional container entrypoint script"`
		Provider          string   `json:"provider,omitempty" doc:"Optional fixed provider service"`
		RequiresWorkspace *bool    `json:"requiresWorkspace,omitempty" doc:"Whether a persistent workspace is required"`
		ModelAllowlist    []string `json:"modelAllowlist,omitempty" doc:"Optional list of allowed model names"`
		AllowedNamespaces []string `json:"allowedNamespaces,omitempty" doc:"Optional list of Kubernetes namespaces allowed to use this harness"`
		Enabled           *bool    `json:"enabled,omitempty" doc:"Whether the harness is enabled"`
	}
}

type CreateAdminHarnessOutput struct {
	Body AdminHarnessItem
}

type DeleteAdminHarnessInput struct {
	ID string `path:"id" doc:"Target harness identifier"`
}

type DeleteAdminHarnessOutput struct {
	Status int `status:"204"`
}

type ListCredentialsInput struct{}

type ListCredentialsOutput struct {
	Body struct {
		Items []apiv1.CredentialMetadata `json:"items" doc:"List of credential metadata records"`
	}
}

type TestProviderConnectionInput struct {
	Body struct {
		CredentialID string `json:"credentialId" required:"true" doc:"ID of a saved OpenAI-compatible credential in the active namespace"`
	}
}

type TestProviderConnectionOutput struct {
	Body ProviderConnectionResult
}

type SetCredentialInput struct {
	Service string `path:"service" doc:"Model provider service name (e.g. openai, anthropic)"`
	Sandbox string `query:"sandbox" doc:"Optional sandbox scope name"`
	Body    apiv1.SetCredentialRequest
}

type SetCredentialOutput struct {
	Status int
}

type DeleteCredentialInput struct {
	Service string `path:"service" doc:"Model provider service name"`
	Sandbox string `query:"sandbox" doc:"Optional sandbox scope name"`
	Name    string `query:"name" doc:"Optional named credential key"`
}

type DeleteCredentialOutput struct {
	Status int
}

type SetGitCredentialInput struct {
	Repository string `query:"repository" required:"true" doc:"Git repository URL"`
	Sandbox    string `query:"sandbox" doc:"Optional sandbox scope name"`
	Body       apiv1.SetGitCredentialRequest
}

type SetGitCredentialOutput struct {
	Status int
}

type DeleteGitCredentialInput struct {
	Repository string `query:"repository" required:"true" doc:"Git repository URL"`
	Sandbox    string `query:"sandbox" doc:"Optional sandbox scope name"`
}

type DeleteGitCredentialOutput struct {
	Status int
}

// RegisterOpenAPIOperations populates the OpenAPI specification with all Buddy Sandboxes operations.
func RegisterOpenAPIOperations(api huma.API) {
	// --- Sandboxes ---
	huma.Register(api, huma.Operation{
		OperationID:   "createSandbox",
		Method:        http.MethodPost,
		Path:          "/api/v1/sandboxes",
		Summary:       "Create a sandbox",
		Description:   "Provisions an isolated execution sandbox pod managed by the Kubernetes controller.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *CreateSandboxInput) (*CreateSandboxOutput, error) {
		return &CreateSandboxOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listSandboxes",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes",
		Summary:       "List sandboxes",
		Description:   "Lists execution sandboxes within the caller's tenant namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *ListSandboxesInput) (*ListSandboxesOutput, error) {
		return &ListSandboxesOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getSandbox",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}",
		Summary:       "Inspect sandbox details",
		Description:   "Retrieves status conditions, runtime metadata, and networking for a specific sandbox.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *GetSandboxInput) (*GetSandboxOutput, error) {
		return &GetSandboxOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteSandbox",
		Method:        http.MethodDelete,
		Path:          "/api/v1/sandboxes/{name}",
		Summary:       "Delete a sandbox",
		Description:   "Initiates cascading deletion of the sandbox custom resource and child pods.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *DeleteSandboxInput) (*DeleteSandboxOutput, error) {
		return &DeleteSandboxOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getSandboxLogs",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/logs",
		Summary:       "Retrieve sandbox logs",
		Description:   "Fetches standard output and standard error logs from a sandbox pod container.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Standard output and error stream logs",
				Content: map[string]*huma.MediaType{
					"text/plain": {
						Schema: &huma.Schema{Type: "string"},
					},
				},
			},
		},
	}, func(ctx context.Context, input *GetSandboxLogsInput) (*GetSandboxLogsOutput, error) {
		return &GetSandboxLogsOutput{ContentType: "text/plain; charset=utf-8"}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getSandboxDiagnostics",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/diagnostics",
		Summary:       "Retrieve sandbox diagnostics",
		Description:   "Returns container runtime states and recent Kubernetes pod events for the sandbox.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *GetSandboxDiagnosticsInput) (*GetSandboxDiagnosticsOutput, error) {
		return &GetSandboxDiagnosticsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "suspendSandbox",
		Method:        http.MethodPost,
		Path:          "/api/v1/sandboxes/{name}/suspend",
		Summary:       "Suspend sandbox execution",
		Description:   "Terminates active compute pods while preserving persistent volume workspace data.",
		DefaultStatus: http.StatusAccepted,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *SuspendSandboxInput) (*SuspendSandboxOutput, error) {
		return &SuspendSandboxOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "resumeSandbox",
		Method:        http.MethodPost,
		Path:          "/api/v1/sandboxes/{name}/resume",
		Summary:       "Resume suspended sandbox",
		Description:   "Re-schedules compute pods for a previously suspended persistent workspace.",
		DefaultStatus: http.StatusAccepted,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *ResumeSandboxInput) (*ResumeSandboxOutput, error) {
		return &ResumeSandboxOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "uploadSandboxWorkspace",
		Method:        http.MethodPost,
		Path:          "/api/v1/sandboxes/{name}/upload",
		Summary:       "Upload files to sandbox workspace",
		Description:   "Extracts an uploaded tar archive stream into the sandbox workspace directory.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
		RequestBody: &huma.RequestBody{
			Description: "Tar archive stream containing workspace files",
			Content: map[string]*huma.MediaType{
				"application/x-tar": {
					Schema: &huma.Schema{Type: "string", Format: "binary"},
				},
				"application/octet-stream": {
					Schema: &huma.Schema{Type: "string", Format: "binary"},
				},
			},
			Required: true,
		},
	}, func(ctx context.Context, input *UploadSandboxWorkspaceInput) (*UploadSandboxWorkspaceOutput, error) {
		return &UploadSandboxWorkspaceOutput{Body: UploadSandboxWorkspaceResponse{Status: "uploaded", Path: "/workspace"}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "downloadSandboxWorkspace",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/download",
		Summary:       "Download files from sandbox workspace",
		Description:   "Streams a tar archive of the sandbox workspace directory.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Workspace directory tar archive stream",
				Content: map[string]*huma.MediaType{
					"application/x-tar": {
						Schema: &huma.Schema{Type: "string", Format: "binary"},
					},
				},
			},
		},
	}, func(ctx context.Context, input *DownloadSandboxWorkspaceInput) (*DownloadSandboxWorkspaceOutput, error) {
		return &DownloadSandboxWorkspaceOutput{ContentType: "application/x-tar"}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listSandboxFiles",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/files",
		Summary:       "List workspace files",
		Description:   "Lists files and directories inside the sandbox workspace root.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *ListSandboxFilesInput) (*ListSandboxFilesOutput, error) {
		return &ListSandboxFilesOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "readSandboxFileContent",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/files/content",
		Summary:       "Read or download a workspace file",
		Description:   "Returns UTF-8 text preview JSON or streams raw bytes when download=true.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *ReadSandboxFileContentInput) (*ReadSandboxFileContentOutput, error) {
		return &ReadSandboxFileContentOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "writeSandboxFileContent",
		Method:        http.MethodPut,
		Path:          "/api/v1/sandboxes/{name}/files/content",
		Summary:       "Upload or overwrite a workspace file",
		Description:   "Writes a single file inside the sandbox workspace root.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
		RequestBody: &huma.RequestBody{
			Description: "Raw file bytes or multipart form upload",
			Content: map[string]*huma.MediaType{
				"application/octet-stream": {
					Schema: &huma.Schema{Type: "string", Format: "binary"},
				},
			},
			Required: true,
		},
	}, func(ctx context.Context, input *WriteSandboxFileContentInput) (*WriteSandboxFileContentOutput, error) {
		return &WriteSandboxFileContentOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "mkdirSandboxWorkspace",
		Method:        http.MethodPost,
		Path:          "/api/v1/sandboxes/{name}/files/mkdir",
		Summary:       "Create a workspace directory",
		Description:   "Creates a directory hierarchy inside the sandbox workspace root.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *MkdirSandboxWorkspaceInput) (*MkdirSandboxWorkspaceOutput, error) {
		return &MkdirSandboxWorkspaceOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteSandboxFile",
		Method:        http.MethodDelete,
		Path:          "/api/v1/sandboxes/{name}/files",
		Summary:       "Delete a workspace file or directory",
		Description:   "Deletes a file or directory inside the sandbox workspace root.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *DeleteSandboxFileInput) (*DeleteSandboxFileOutput, error) {
		return &DeleteSandboxFileOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "execSandbox",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/exec",
		Summary:       "Interactive terminal exec WebSocket",
		Description:   "Upgrades connection to WebSocket for interactive shell execution in the sandbox container.",
		DefaultStatus: http.StatusSwitchingProtocols,
		Tags:          []string{"Sandboxes"},
		Responses: map[string]*huma.Response{
			"101": {
				Description: "WebSocket connection upgraded for interactive terminal streaming",
			},
		},
	}, func(ctx context.Context, input *ExecSandboxInput) (*struct{}, error) {
		return &struct{}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "portForwardSandbox",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/portforward",
		Summary:       "TCP port forward WebSocket",
		Description:   "Upgrades connection to WebSocket for binary TCP tunneling to target sandbox container port.",
		DefaultStatus: http.StatusSwitchingProtocols,
		Tags:          []string{"Sandboxes"},
		Responses: map[string]*huma.Response{
			"101": {
				Description: "WebSocket binary tunnel established",
			},
		},
	}, func(ctx context.Context, input *PortForwardSandboxInput) (*struct{}, error) {
		return &struct{}{}, nil
	})

	// --- Sessions ---
	huma.Register(api, huma.Operation{
		OperationID:   "createSession",
		Method:        http.MethodPost,
		Path:          "/api/v1/sandboxes/{name}/sessions",
		Summary:       "Create in-guest session",
		Description:   "Launches a command supervised by buddy-runner with PTY ring buffering.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Sessions"},
	}, func(ctx context.Context, input *CreateSessionInput) (*CreateSessionOutput, error) {
		return &CreateSessionOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listSessions",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/sessions",
		Summary:       "List sessions in sandbox",
		Description:   "Lists active and historical supervisor sessions for a given sandbox.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sessions"},
	}, func(ctx context.Context, input *ListSessionsInput) (*ListSessionsOutput, error) {
		return &ListSessionsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getSession",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/sessions/{sessionID}",
		Summary:       "Inspect session details",
		Description:   "Retrieves state, exit code, and timestamps for an individual session.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sessions"},
	}, func(ctx context.Context, input *GetSessionInput) (*GetSessionOutput, error) {
		return &GetSessionOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteSession",
		Method:        http.MethodDelete,
		Path:          "/api/v1/sandboxes/{name}/sessions/{sessionID}",
		Summary:       "Stop running session",
		Description:   "Sends termination signal to in-guest supervisor session.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sessions"},
	}, func(ctx context.Context, input *DeleteSessionInput) (*DeleteSessionOutput, error) {
		return &DeleteSessionOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "streamSession",
		Method:        http.MethodGet,
		Path:          "/api/v1/sandboxes/{name}/sessions/{sessionID}/stream",
		Summary:       "Stream live session terminal WebSocket",
		Description:   "Upgrades connection to WebSocket to stream live session terminal output and exit events.",
		DefaultStatus: http.StatusSwitchingProtocols,
		Tags:          []string{"Sessions"},
		Responses: map[string]*huma.Response{
			"101": {
				Description: "WebSocket live session stream established",
			},
		},
	}, func(ctx context.Context, input *StreamSessionInput) (*struct{}, error) {
		return &struct{}{}, nil
	})

	// --- Tasks & Executions ---
	huma.Register(api, huma.Operation{
		OperationID:   "createTask",
		Method:        http.MethodPost,
		Path:          "/api/v1/tasks",
		Summary:       "Submit autonomous task",
		Description:   "Submits a task for asynchronous execution against warm sandbox runner pools.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Tasks"},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Idempotent replay of previously submitted task",
				Content: map[string]*huma.MediaType{
					"application/json": {
						Schema: &huma.Schema{
							Ref: "#/components/schemas/TaskResponse",
						},
					},
				},
			},
			"201": {
				Description: "Task created successfully and queued for execution",
			},
		},
	}, func(ctx context.Context, input *CreateTaskInput) (*CreateTaskOutput, error) {
		return &CreateTaskOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listTasks",
		Method:        http.MethodGet,
		Path:          "/api/v1/tasks",
		Summary:       "List autonomous tasks",
		Description:   "Queries tasks across status states within the caller namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Tasks"},
	}, func(ctx context.Context, input *ListTasksInput) (*ListTasksOutput, error) {
		return &ListTasksOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getTask",
		Method:        http.MethodGet,
		Path:          "/api/v1/tasks/{id}",
		Summary:       "Inspect task details",
		Description:   "Retrieves task execution state, prompts, and active execution identifiers.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Tasks"},
	}, func(ctx context.Context, input *GetTaskInput) (*GetTaskOutput, error) {
		return &GetTaskOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteTask",
		Method:        http.MethodDelete,
		Path:          "/api/v1/tasks/{id}",
		Summary:       "Cancel autonomous task",
		Description:   "Cancels an active or pending task and releases claimed sandbox leases.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Tasks"},
	}, func(ctx context.Context, input *CancelTaskInput) (*CancelTaskOutput, error) {
		return &CancelTaskOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "cancelTask",
		Method:        http.MethodPost,
		Path:          "/api/v1/tasks/{id}/cancel",
		Summary:       "Cancel pending or running task",
		Description:   "Transitions active task to cancelled status and releases claimed sandbox leases.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Tasks"},
	}, func(ctx context.Context, input *CancelTaskInput) (*CancelTaskOutput, error) {
		return &CancelTaskOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listExecutions",
		Method:        http.MethodGet,
		Path:          "/api/v1/tasks/{id}/executions",
		Summary:       "List execution attempts for task",
		Description:   "Lists all historical execution attempts, verification outcomes, and diff statistics for a task.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Tasks"},
	}, func(ctx context.Context, input *ListExecutionsInput) (*ListExecutionsOutput, error) {
		return &ListExecutionsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getExecution",
		Method:        http.MethodGet,
		Path:          "/api/v1/executions/{id}",
		Summary:       "Inspect execution attempt",
		Description:   "Retrieves execution outcome, verification command results, and log buffers.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Tasks"},
	}, func(ctx context.Context, input *GetExecutionInput) (*GetExecutionOutput, error) {
		return &GetExecutionOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getExecutionEvents",
		Method:        http.MethodGet,
		Path:          "/api/v1/executions/{id}/events",
		Summary:       "Stream execution events",
		Description:   "Replays execution events after the supplied cursor and follows live updates.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Tasks"},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Execution event stream",
				Content: map[string]*huma.MediaType{
					"text/event-stream": {
						Schema: &huma.Schema{Type: "string"},
					},
				},
			},
		},
	}, func(ctx context.Context, input *GetExecutionEventsInput) (*GetExecutionEventsOutput, error) {
		return &GetExecutionEventsOutput{ContentType: "text/event-stream; charset=utf-8"}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "submitExecutionInput",
		Method:        http.MethodPost,
		Path:          "/api/v1/executions/{id}/input",
		Summary:       "Submit input for a paused execution",
		Description:   "Records an approval decision or elicitation response for an execution in waiting_for_input status and delivers it over the live runner control channel or wakes and resumes the sandbox session.",
		DefaultStatus: http.StatusAccepted,
		Tags:          []string{"Tasks"},
		Responses: map[string]*huma.Response{
			"202": {Description: "Input accepted (mode: warm or cold_resume)"},
			"409": {Description: "Execution is not waiting for input or request_id does not match"},
		},
	}, func(ctx context.Context, input *struct {
		ID   string `path:"id"`
		Body struct {
			RequestID string         `json:"request_id"`
			Decision  string         `json:"decision,omitempty"`
			Answers   map[string]any `json:"answers,omitempty"`
			Message   string         `json:"message,omitempty"`
		}
	}) (*struct{ Body map[string]any }, error) {
		return &struct{ Body map[string]any }{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getExecutionLogs",
		Method:        http.MethodGet,
		Path:          "/api/v1/executions/{id}/logs",
		Summary:       "Retrieve execution logs",
		Description:   "Fetches text execution output logs for a task execution.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Tasks"},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "Execution logs text output",
				Content: map[string]*huma.MediaType{
					"text/plain": {
						Schema: &huma.Schema{Type: "string"},
					},
				},
			},
		},
	}, func(ctx context.Context, input *GetExecutionLogsInput) (*GetExecutionLogsOutput, error) {
		return &GetExecutionLogsOutput{ContentType: "text/plain; charset=utf-8"}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createAgent",
		Method:        http.MethodPost,
		Path:          "/api/v1/agents",
		Summary:       "Create agent",
		Description:   "Registers a new agent configuration in the control plane.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Agents"},
	}, func(ctx context.Context, input *CreateAgentInput) (*CreateAgentOutput, error) {
		return &CreateAgentOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listAgents",
		Method:        http.MethodGet,
		Path:          "/api/v1/agents",
		Summary:       "List agents",
		Description:   "Lists agents visible to the authenticated caller.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Agents"},
	}, func(ctx context.Context, input *ListAgentsInput) (*ListAgentsOutput, error) {
		return &ListAgentsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getAgent",
		Method:        http.MethodGet,
		Path:          "/api/v1/agents/{id}",
		Summary:       "Inspect agent",
		Description:   "Retrieves model routing, timeout budgets, and harness configuration for an agent by ID.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Agents"},
	}, func(ctx context.Context, input *GetAgentInput) (*GetAgentOutput, error) {
		return &GetAgentOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateAgent",
		Method:        http.MethodPatch,
		Path:          "/api/v1/agents/{id}",
		Summary:       "Update agent",
		Description:   "Partially updates an agent configuration.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Agents"},
	}, func(ctx context.Context, input *UpdateAgentInput) (*UpdateAgentOutput, error) {
		return &UpdateAgentOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteAgent",
		Method:        http.MethodDelete,
		Path:          "/api/v1/agents/{id}",
		Summary:       "Delete agent",
		Description:   "Deletes an unreferenced agent or soft-disables an agent referenced by historic tasks.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Agents"},
	}, func(ctx context.Context, input *DeleteAgentInput) (*DeleteAgentOutput, error) {
		return &DeleteAgentOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listAgentMemories",
		Method:        http.MethodGet,
		Path:          "/api/v1/agents/{id}/memories",
		Summary:       "List agent memories",
		Description:   "Lists persistent Agent Home memories for an agent in the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Agents"},
	}, func(ctx context.Context, input *ListAgentMemoriesInput) (*ListAgentMemoriesOutput, error) {
		return &ListAgentMemoriesOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "putAgentMemory",
		Method:        http.MethodPut,
		Path:          "/api/v1/agents/{id}/memories",
		Summary:       "Upsert agent memory",
		Description:   "Upserts a persistent Agent Home memory key for an agent in the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Agents"},
	}, func(ctx context.Context, input *PutAgentMemoryInput) (*PutAgentMemoryOutput, error) {
		return &PutAgentMemoryOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteAgentMemory",
		Method:        http.MethodDelete,
		Path:          "/api/v1/agents/{id}/memories/{key}",
		Summary:       "Delete agent memory",
		Description:   "Deletes a persistent Agent Home memory key for an agent in the active namespace.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Agents"},
	}, func(ctx context.Context, input *DeleteAgentMemoryInput) (*DeleteAgentMemoryOutput, error) {
		return &DeleteAgentMemoryOutput{}, nil
	})

	// --- Threads ---
	huma.Register(api, huma.Operation{
		OperationID:   "createThread",
		Method:        http.MethodPost,
		Path:          "/api/v1/threads",
		Summary:       "Create thread",
		Description:   "Creates a persistent multi-turn conversation thread for an agent.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Threads"},
	}, func(ctx context.Context, input *CreateThreadInput) (*CreateThreadOutput, error) {
		return &CreateThreadOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listThreads",
		Method:        http.MethodGet,
		Path:          "/api/v1/threads",
		Summary:       "List threads",
		Description:   "Lists persistent agent threads in the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Threads"},
	}, func(ctx context.Context, input *ListThreadsInput) (*ListThreadsOutput, error) {
		return &ListThreadsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getThread",
		Method:        http.MethodGet,
		Path:          "/api/v1/threads/{id}",
		Summary:       "Get thread",
		Description:   "Retrieves a thread and its chronological conversation turns.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Threads"},
	}, func(ctx context.Context, input *GetThreadInput) (*GetThreadOutput, error) {
		return &GetThreadOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateThread",
		Method:        http.MethodPatch,
		Path:          "/api/v1/threads/{id}",
		Summary:       "Update thread",
		Description:   "Updates thread title or status (active or archived).",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Threads"},
	}, func(ctx context.Context, input *UpdateThreadInput) (*UpdateThreadOutput, error) {
		return &UpdateThreadOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteThread",
		Method:        http.MethodDelete,
		Path:          "/api/v1/threads/{id}",
		Summary:       "Delete thread",
		Description:   "Deletes a thread when no active tasks are running on it.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Threads"},
	}, func(ctx context.Context, input *DeleteThreadInput) (*DeleteThreadOutput, error) {
		return &DeleteThreadOutput{}, nil
	})

	// --- Identity & Credentials ---
	huma.Register(api, huma.Operation{
		OperationID:   "whoAmI",
		Method:        http.MethodGet,
		Path:          "/api/v1/auth/whoami",
		Summary:       "Check authenticated identity",
		Description:   "Returns the resolved principal name, tenant namespace, and role for the current caller.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Identity"},
	}, func(ctx context.Context, input *WhoAmIInput) (*WhoAmIOutput, error) {
		return &WhoAmIOutput{}, nil
	})

	huma.Register(api, huma.Operation{OperationID: "listOwnTokens", Method: http.MethodGet, Path: "/api/v1/auth/tokens", Summary: "List own credentials", DefaultStatus: http.StatusOK, Tags: []string{"Identity"}}, func(ctx context.Context, input *OwnTokensInput) (*OwnTokensOutput, error) {
		return &OwnTokensOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "revokeOwnToken", Method: http.MethodDelete, Path: "/api/v1/auth/tokens/{tokenID}", Summary: "Revoke own API token", DefaultStatus: http.StatusNoContent, Tags: []string{"Identity"}}, func(ctx context.Context, input *RevokeOwnTokenInput) (*RevokeOwnTokenOutput, error) {
		return &RevokeOwnTokenOutput{Status: http.StatusNoContent}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "createAuthSession", Method: http.MethodPost, Path: "/api/v1/auth/sessions", Summary: "Create browser session", DefaultStatus: http.StatusCreated, Tags: []string{"Identity"}}, func(ctx context.Context, input *CreateAuthSessionInput) (*CreateAuthSessionOutput, error) {
		return &CreateAuthSessionOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "revokeCurrentAuthSession", Method: http.MethodDelete, Path: "/api/v1/auth/sessions/current", Summary: "Revoke current browser session", DefaultStatus: http.StatusNoContent, Tags: []string{"Identity"}}, func(ctx context.Context, input *RevokeCurrentAuthSessionInput) (*RevokeCurrentAuthSessionOutput, error) {
		return &RevokeCurrentAuthSessionOutput{Status: http.StatusNoContent}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "deleteCurrentAccount", Method: http.MethodDelete, Path: "/api/v1/auth/me", Summary: "Delete current user account", DefaultStatus: http.StatusNoContent, Tags: []string{"Identity"}}, func(ctx context.Context, input *struct{}) (*RevokeCurrentAuthSessionOutput, error) {
		return &RevokeCurrentAuthSessionOutput{Status: http.StatusNoContent}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "startDeviceAuthorization", Method: http.MethodPost, Path: "/api/v1/auth/device/authorizations", Summary: "Start CLI device authorization", DefaultStatus: http.StatusCreated, Security: []map[string][]string{}, Tags: []string{"Identity"}}, func(ctx context.Context, input *StartDeviceAuthorizationInput) (*StartDeviceAuthorizationOutput, error) {
		return &StartDeviceAuthorizationOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "pollDeviceAuthorization", Method: http.MethodPost, Path: "/api/v1/auth/device/token", Summary: "Poll CLI device authorization", DefaultStatus: http.StatusOK, Security: []map[string][]string{}, Tags: []string{"Identity"}}, func(ctx context.Context, input *PollDeviceAuthorizationInput) (*PollDeviceAuthorizationOutput, error) {
		return &PollDeviceAuthorizationOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "startGitHubOAuth", Method: http.MethodPost, Path: "/api/v1/auth/github/transactions", Summary: "Start GitHub sign-in or account linking", Description: "Starts a state-bound GitHub OAuth transaction. Login is public; linking requires an authenticated browser session. The authorization request asks for no repository scopes.", DefaultStatus: http.StatusCreated, Security: []map[string][]string{}, Tags: []string{"Identity"}}, func(ctx context.Context, input *StartGitHubOAuthInput) (*StartGitHubOAuthOutput, error) {
		return &StartGitHubOAuthOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "completeGitHubOAuth", Method: http.MethodGet, Path: "/api/v1/auth/github/callback", Summary: "Complete GitHub authorization", Description: "Consumes the one-time GitHub code and state, then redirects only to the configured UI callback with a one-time handoff code.", DefaultStatus: http.StatusSeeOther, Security: []map[string][]string{}, Tags: []string{"Identity"}}, func(ctx context.Context, input *GitHubOAuthCallbackInput) (*GitHubOAuthCallbackOutput, error) {
		return &GitHubOAuthCallbackOutput{Status: http.StatusSeeOther}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "exchangeBrowserHandoff", Method: http.MethodPost, Path: "/api/v1/auth/handoffs/exchange", Summary: "Exchange a browser handoff", Description: "Consumes a one-time handoff using the BFF's PKCE verifier. Returns a Buddy session for an active user or a scoped readiness capability while a new namespace is provisioning.", DefaultStatus: http.StatusOK, Security: []map[string][]string{}, Tags: []string{"Identity"}}, func(ctx context.Context, input *ExchangeBrowserHandoffInput) (*ExchangeBrowserHandoffOutput, error) {
		return &ExchangeBrowserHandoffOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "getGitHubLoginAttempt", Method: http.MethodGet, Path: "/api/v1/auth/login-attempts/{attemptID}", Summary: "Check GitHub login readiness", Description: "The bearer is scoped to this login attempt and cannot access ordinary Buddy API routes.", DefaultStatus: http.StatusOK, Tags: []string{"Identity"}}, func(ctx context.Context, input *GitHubLoginAttemptInput) (*GitHubLoginAttemptOutput, error) {
		return &GitHubLoginAttemptOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "completeGitHubLoginAttempt", Method: http.MethodPost, Path: "/api/v1/auth/login-attempts/{attemptID}/complete", Summary: "Complete GitHub login", Description: "Consumes a ready login attempt and issues one Buddy browser session.", DefaultStatus: http.StatusOK, Tags: []string{"Identity"}}, func(ctx context.Context, input *GitHubLoginAttemptInput) (*CompleteGitHubLoginAttemptOutput, error) {
		return &CompleteGitHubLoginAttemptOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "inspectDeviceAuthorization", Method: http.MethodPost, Path: "/api/v1/auth/device/authorizations/inspect", Summary: "Inspect a CLI authorization request", DefaultStatus: http.StatusOK, Tags: []string{"Identity"}}, func(ctx context.Context, input *DeviceAuthorizationActionInput) (*InspectDeviceAuthorizationOutput, error) {
		return &InspectDeviceAuthorizationOutput{}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "approveDeviceAuthorization", Method: http.MethodPost, Path: "/api/v1/auth/device/authorizations/approve", Summary: "Approve a CLI authorization request", DefaultStatus: http.StatusNoContent, Tags: []string{"Identity"}}, func(ctx context.Context, input *DeviceAuthorizationActionInput) (*DeviceAuthorizationActionOutput, error) {
		return &DeviceAuthorizationActionOutput{Status: http.StatusNoContent}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "denyDeviceAuthorization", Method: http.MethodPost, Path: "/api/v1/auth/device/authorizations/deny", Summary: "Deny a CLI authorization request", DefaultStatus: http.StatusNoContent, Tags: []string{"Identity"}}, func(ctx context.Context, input *DeviceAuthorizationActionInput) (*DeviceAuthorizationActionOutput, error) {
		return &DeviceAuthorizationActionOutput{Status: http.StatusNoContent}, nil
	})
	huma.Register(api, huma.Operation{OperationID: "issueWSTicket", Method: http.MethodPost, Path: "/api/v1/ws-tickets", Summary: "Issue a one-time WebSocket ticket", DefaultStatus: http.StatusCreated, Tags: []string{"Identity"}}, func(ctx context.Context, input *IssueWSTicketInput) (*IssueWSTicketOutput, error) {
		return &IssueWSTicketOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listUsers",
		Method:        http.MethodGet,
		Path:          "/api/v1/admin/users",
		Summary:       "List tenant users (Admin)",
		Description:   "Lists all registered users and assigned tenant namespaces across the cluster.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *ListUsersInput) (*ListUsersOutput, error) {
		return &ListUsersOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createUser",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/users",
		Summary:       "Request tenant user provisioning (Admin)",
		Description:   "Reserves a personal namespace and returns an operation to track readiness.",
		DefaultStatus: http.StatusAccepted,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *CreateUserInput) (*CreateUserOutput, error) {
		return &CreateUserOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getProvisioningStatus",
		Method:        http.MethodGet,
		Path:          "/api/v1/admin/provisioning/{operationID}",
		Summary:       "Get user provisioning status (Admin)",
		Description:   "Returns the current state and safe failure code for a personal namespace operation.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *GetProvisioningInput) (*GetProvisioningOutput, error) {
		return &GetProvisioningOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateUserStatus",
		Method:        http.MethodPatch,
		Path:          "/api/v1/admin/users/{id}",
		Summary:       "Update tenant user status (Admin)",
		Description:   "Enables or disables a tenant user account.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *UpdateUserStatusInput) (*UpdateUserStatusOutput, error) {
		return &UpdateUserStatusOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateUserRole",
		Method:        http.MethodPatch,
		Path:          "/api/v1/admin/users/{id}/role",
		Summary:       "Update tenant user role (Admin)",
		Description:   "Assigns an administrative or standard user role to a tenant user.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *UpdateUserRoleInput) (*UpdateUserRoleOutput, error) {
		return &UpdateUserRoleOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "updateUserQuota",
		Method:      http.MethodPatch,
		Path:        "/api/v1/admin/users/{id}/quota",
		Summary:     "Update user namespace quota (Admin)",
		Description: "Sets or clears a per-user owned-namespace quota override.",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *UpdateUserQuotaInput) (*UpdateUserQuotaOutput, error) {
		return &UpdateUserQuotaOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "getSystemSettings",
		Method:      http.MethodGet,
		Path:        "/api/v1/admin/settings",
		Summary:     "Get runtime system settings (Admin)",
		Description: "Returns runtime-configurable platform defaults, provisioning limits, and the default tenant quota policy.",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *struct{}) (*SystemSettingsOutput, error) {
		return &SystemSettingsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "updateSystemSettings",
		Method:      http.MethodPatch,
		Path:        "/api/v1/admin/settings",
		Summary:     "Update runtime system settings (Admin)",
		Description: "Updates runtime-configurable platform defaults, provisioning limits, and the default tenant quota policy. Set applyToExisting to propagate default policy updates to managed namespaces without custom overrides.",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *UpdateSystemSettingsInput) (*SystemSettingsOutput, error) {
		return &SystemSettingsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "getPlatformInstructions",
		Method:      http.MethodGet,
		Path:        "/api/v1/admin/platform-instructions",
		Summary:     "Get platform instructions (Admin)",
		Description: "Returns the active platform instructions, whether the embedded default is in use, and the embedded default text.",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *struct{}) (*PlatformInstructionsOutput, error) {
		return &PlatformInstructionsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "updatePlatformInstructions",
		Method:      http.MethodPut,
		Path:        "/api/v1/admin/platform-instructions",
		Summary:     "Update platform instructions (Admin)",
		Description: "Saves an admin-managed override for platform instructions (non-empty UTF-8 up to 16 KiB).",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *UpdatePlatformInstructionsInput) (*PlatformInstructionsOutput, error) {
		return &PlatformInstructionsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "resetPlatformInstructions",
		Method:      http.MethodPost,
		Path:        "/api/v1/admin/platform-instructions/reset",
		Summary:     "Reset platform instructions to default (Admin)",
		Description: "Removes any admin-managed override and restores the embedded default platform instructions.",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *struct{}) (*PlatformInstructionsOutput, error) {
		return &PlatformInstructionsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "getNamespacePolicy",
		Method:      http.MethodGet,
		Path:        "/api/v1/admin/namespaces/{namespace}/policy",
		Summary:     "Get managed namespace quota policy (Admin)",
		Description: "Returns the effective tenant quota policy, override status, and live ResourceQuota usage for a managed namespace.",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *NamespacePolicyInput) (*NamespacePolicyOutput, error) {
		return &NamespacePolicyOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "updateNamespacePolicy",
		Method:      http.MethodPatch,
		Path:        "/api/v1/admin/namespaces/{namespace}/policy",
		Summary:     "Update managed namespace quota policy (Admin)",
		Description: "Merges partial quota and default request/limit overrides onto a managed namespace's effective policy and marks it as a custom override.",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *UpdateNamespacePolicyInput) (*NamespacePolicyOutput, error) {
		return &NamespacePolicyOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "resetNamespacePolicy",
		Method:      http.MethodDelete,
		Path:        "/api/v1/admin/namespaces/{namespace}/policy",
		Summary:     "Reset managed namespace quota policy (Admin)",
		Description: "Clears a managed namespace's custom policy override and resets it to the current global default tenant quota policy.",
		Tags:        []string{"Admin"},
	}, func(ctx context.Context, input *NamespacePolicyInput) (*NamespacePolicyOutput, error) {
		return &NamespacePolicyOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "issueUserToken",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/users/{id}/tokens",
		Summary:       "Issue user authentication token (Admin)",
		Description:   "Generates a new Bearer authentication token for a tenant user.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *IssueUserTokenInput) (*IssueUserTokenOutput, error) {
		return &IssueUserTokenOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "revokeUserToken",
		Method:        http.MethodDelete,
		Path:          "/api/v1/admin/users/{id}/tokens/{tokenID}",
		Summary:       "Revoke user authentication token (Admin)",
		Description:   "Revokes an active Bearer authentication token for a tenant user.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *RevokeUserTokenInput) (*RevokeUserTokenOutput, error) {
		return &RevokeUserTokenOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listAdminUserSandboxes",
		Method:        http.MethodGet,
		Path:          "/api/v1/admin/users/{id}/sandboxes",
		Summary:       "List tenant user sandboxes (Admin)",
		Description:   "Lists all sandboxes owned by a specific tenant user across their tenant namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *ListAdminUserSandboxesInput) (*ListSandboxesOutput, error) {
		return &ListSandboxesOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteAdminUserSandbox",
		Method:        http.MethodDelete,
		Path:          "/api/v1/admin/users/{id}/sandboxes/{name}",
		Summary:       "Delete tenant user sandbox (Admin)",
		Description:   "Deletes an individual sandbox owned by a specific tenant user.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *DeleteAdminUserSandboxInput) (*DeleteSandboxOutput, error) {
		return &DeleteSandboxOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listHarnesses",
		Method:        http.MethodGet,
		Path:          "/api/v1/harnesses",
		Summary:       "List available harnesses",
		Description:   "Lists enabled, visible agent runtime harnesses for the authenticated caller with internal cluster fields redacted.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Harnesses"},
	}, func(ctx context.Context, input *ListHarnessesInput) (*ListHarnessesOutput, error) {
		return &ListHarnessesOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listAdminHarnesses",
		Method:        http.MethodGet,
		Path:          "/api/v1/admin/harnesses",
		Summary:       "List registered harnesses (Admin)",
		Description:   "Lists all built-in and registered agent runtime harnesses.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *ListAdminHarnessesInput) (*ListAdminHarnessesOutput, error) {
		return &ListAdminHarnessesOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getAdminHarness",
		Method:        http.MethodGet,
		Path:          "/api/v1/admin/harnesses/{id}",
		Summary:       "Get harness details (Admin)",
		Description:   "Returns configuration and status for a single registered harness.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *GetAdminHarnessInput) (*GetAdminHarnessOutput, error) {
		return &GetAdminHarnessOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateAdminHarness",
		Method:        http.MethodPatch,
		Path:          "/api/v1/admin/harnesses/{id}",
		Summary:       "Update harness configuration (Admin)",
		Description:   "Updates enabled state or image (for built-in harnesses) of a registered harness.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *UpdateAdminHarnessInput) (*UpdateAdminHarnessOutput, error) {
		return &UpdateAdminHarnessOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createAdminHarness",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/harnesses",
		Summary:       "Register custom harness (Admin)",
		Description:   "Registers a new custom harness when BUDDY_CUSTOM_HARNESSES is enabled.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *CreateAdminHarnessInput) (*CreateAdminHarnessOutput, error) {
		return &CreateAdminHarnessOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteAdminHarness",
		Method:        http.MethodDelete,
		Path:          "/api/v1/admin/harnesses/{id}",
		Summary:       "Delete custom harness (Admin)",
		Description:   "Deletes a non-builtin harness if not referenced by any agent profile or active execution.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Admin"},
	}, func(ctx context.Context, input *DeleteAdminHarnessInput) (*DeleteAdminHarnessOutput, error) {
		return &DeleteAdminHarnessOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listCredentials",
		Method:        http.MethodGet,
		Path:          "/api/v1/credentials",
		Summary:       "List configured provider credentials",
		Description:   "Lists model provider API credentials configured for the caller.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Credentials"},
	}, func(ctx context.Context, input *ListCredentialsInput) (*ListCredentialsOutput, error) {
		return &ListCredentialsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "testProviderConnection",
		Method:        http.MethodPost,
		Path:          "/api/v1/credentials/test-connection",
		Summary:       "Check provider API support",
		Description:   "Namespace admins and owners can check whether a saved OpenAI-compatible credential can reach the provider and use Chat Completions or Responses. The check does not generate a model response.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Credentials"},
	}, func(ctx context.Context, input *TestProviderConnectionInput) (*TestProviderConnectionOutput, error) {
		return &TestProviderConnectionOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "setCredential",
		Method:        http.MethodPut,
		Path:          "/api/v1/credentials/{service}",
		Summary:       "Configure model provider credential",
		Description:   "Stores or updates API key credentials and rate limit budgets for a model provider.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Credentials"},
	}, func(ctx context.Context, input *SetCredentialInput) (*SetCredentialOutput, error) {
		return &SetCredentialOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteCredential",
		Method:        http.MethodDelete,
		Path:          "/api/v1/credentials/{service}",
		Summary:       "Delete model provider credential",
		Description:   "Deletes stored credentials for a model provider at user or sandbox scope.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Credentials"},
	}, func(ctx context.Context, input *DeleteCredentialInput) (*DeleteCredentialOutput, error) {
		return &DeleteCredentialOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "setGitCredentials",
		Method:        http.MethodPut,
		Path:          "/api/v1/git-credentials",
		Summary:       "Configure git repository credentials",
		Description:   "Configures an access token for authenticating git clone and push operations.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Credentials"},
	}, func(ctx context.Context, input *SetGitCredentialInput) (*SetGitCredentialOutput, error) {
		return &SetGitCredentialOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteGitCredentials",
		Method:        http.MethodDelete,
		Path:          "/api/v1/git-credentials",
		Summary:       "Delete git repository credentials",
		Description:   "Removes configured access tokens for a git repository.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Credentials"},
	}, func(ctx context.Context, input *DeleteGitCredentialInput) (*DeleteGitCredentialOutput, error) {
		return &DeleteGitCredentialOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "listNamespaces",
		Method:      http.MethodGet,
		Path:        "/api/v1/namespaces",
		Summary:     "List namespaces",
		Description: "Lists namespaces the authenticated user belongs to.",
		Tags:        []string{"Namespaces"},
	}, func(ctx context.Context, input *struct{}) (*struct {
		Body apiv1.ListNamespacesResponse
	}, error) {
		return &struct {
			Body apiv1.ListNamespacesResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createNamespace",
		Method:        http.MethodPost,
		Path:          "/api/v1/namespaces",
		Summary:       "Create a new namespace",
		Description:   "Reserves and provisions a new namespace owned by the authenticated user within their namespace quota.",
		DefaultStatus: http.StatusAccepted,
		Tags:          []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Body apiv1.CreateNamespaceRequest
	}) (*struct {
		Body apiv1.NamespaceProvisioningResponse
	}, error) {
		return &struct {
			Body apiv1.NamespaceProvisioningResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "getNamespaceProvisioningStatus",
		Method:      http.MethodGet,
		Path:        "/api/v1/namespaces/provisioning/{operationID}",
		Summary:     "Get namespace provisioning status",
		Description: "Returns the status of an asynchronous self-service namespace provisioning operation.",
		Tags:        []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		OperationID string `path:"operationID" doc:"Provisioning operation identifier"`
	}) (*struct {
		Body apiv1.NamespaceProvisioningResponse
	}, error) {
		return &struct {
			Body apiv1.NamespaceProvisioningResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "updateNamespace",
		Method:      http.MethodPatch,
		Path:        "/api/v1/namespaces/{namespace}",
		Summary:     "Update namespace display name",
		Description: "Updates the display name of a namespace.",
		Tags:        []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
		Body      apiv1.UpdateNamespaceRequest
	}) (*struct {
		Body apiv1.NamespaceSummary
	}, error) {
		return &struct {
			Body apiv1.NamespaceSummary
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteNamespace",
		Method:        http.MethodDelete,
		Path:          "/api/v1/namespaces/{namespace}",
		Summary:       "Delete namespace",
		Description:   "Deletes an owner's namespace, its Tenant resource, and associated database records.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
	}) (*struct {
		Status int
	}, error) {
		return &struct{ Status int }{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "listNamespaceMembers",
		Method:      http.MethodGet,
		Path:        "/api/v1/namespaces/{namespace}/members",
		Summary:     "List namespace members",
		Description: "Lists members of a namespace.",
		Tags:        []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
	}) (*struct {
		Body apiv1.ListNamespaceMembersResponse
	}, error) {
		return &struct {
			Body apiv1.ListNamespaceMembersResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "updateNamespaceMemberRole",
		Method:      http.MethodPatch,
		Path:        "/api/v1/namespaces/{namespace}/members/{userId}",
		Summary:     "Update namespace member role",
		Description: "Promotes, demotes, or transfers ownership of a namespace member.",
		Tags:        []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
		UserID    string `path:"userId"`
		Body      apiv1.UpdateNamespaceMemberRoleRequest
	}) (*struct {
		Body apiv1.NamespaceMember
	}, error) {
		return &struct {
			Body apiv1.NamespaceMember
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "removeNamespaceMember",
		Method:        http.MethodDelete,
		Path:          "/api/v1/namespaces/{namespace}/members/{userId}",
		Summary:       "Remove namespace member",
		Description:   "Removes a member from a namespace.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
		UserID    string `path:"userId"`
	}) (*struct {
		Status int
	}, error) {
		return &struct{ Status int }{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "listNamespaceInvitations",
		Method:      http.MethodGet,
		Path:        "/api/v1/namespaces/{namespace}/invitations",
		Summary:     "List namespace invitations",
		Description: "Lists invitations for a namespace.",
		Tags:        []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
	}) (*struct {
		Body apiv1.ListNamespaceInvitationsResponse
	}, error) {
		return &struct {
			Body apiv1.ListNamespaceInvitationsResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createNamespaceInvitation",
		Method:        http.MethodPost,
		Path:          "/api/v1/namespaces/{namespace}/invitations",
		Summary:       "Create namespace invitation",
		Description:   "Creates a single-use invitation for an email address to join a namespace.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
		Body      apiv1.CreateNamespaceInvitationRequest
	}) (*struct {
		Body apiv1.CreateNamespaceInvitationResponse
	}, error) {
		return &struct {
			Body apiv1.CreateNamespaceInvitationResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "revokeNamespaceInvitation",
		Method:        http.MethodDelete,
		Path:          "/api/v1/namespaces/{namespace}/invitations/{invitationId}",
		Summary:       "Revoke namespace invitation",
		Description:   "Revokes a pending namespace invitation.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace    string `path:"namespace"`
		InvitationID string `path:"invitationId"`
	}) (*struct {
		Status int
	}, error) {
		return &struct{ Status int }{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "verifyNamespaceInvitation",
		Method:      http.MethodGet,
		Path:        "/api/v1/invitations/verify",
		Summary:     "Verify namespace invitation token",
		Description: "Returns non-sensitive context for a pending invitation token.",
		Tags:        []string{"Namespaces"},
		Security:    []map[string][]string{},
	}, func(ctx context.Context, input *struct {
		Token string `query:"token"`
	}) (*struct {
		Body apiv1.VerifyNamespaceInvitationResponse
	}, error) {
		return &struct {
			Body apiv1.VerifyNamespaceInvitationResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateCredentialByID",
		Method:        http.MethodPatch,
		Path:          "/api/v1/credentials",
		Summary:       "Update credential by ID",
		Description:   "Updates metadata or rotates the secret value of an existing provider credential by its credential ID.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Credentials"},
	}, func(ctx context.Context, input *struct {
		ID   string                        `query:"id" doc:"Credential ID"`
		Body apiv1.UpdateCredentialRequest `json:"body"`
	}) (*struct {
		Body apiv1.CredentialMetadata
	}, error) {
		return &struct{ Body apiv1.CredentialMetadata }{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getOverview",
		Method:        http.MethodGet,
		Path:          "/api/v1/overview",
		Summary:       "Get workspace overview",
		Description:   "Returns aggregate resource counts and recent sandboxes for the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Sandboxes"},
	}, func(ctx context.Context, input *struct{}) (*struct {
		Body apiv1.OverviewResponse
	}, error) {
		return &struct{ Body apiv1.OverviewResponse }{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteCredentialByID",
		Method:        http.MethodDelete,
		Path:          "/api/v1/credentials",
		Summary:       "Delete credential by ID",
		Description:   "Removes a configured provider or git credential by its credential ID.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Credentials"},
	}, func(ctx context.Context, input *struct {
		ID string `query:"id" doc:"Credential ID"`
	}) (*struct {
		Status int
	}, error) {
		return &struct{ Status int }{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "acceptNamespaceInvitation",
		Method:      http.MethodPost,
		Path:        "/api/v1/invitations/accept",
		Summary:     "Accept namespace invitation",
		Description: "Accepts a pending namespace invitation matching the authenticated user's email.",
		Tags:        []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Body apiv1.AcceptNamespaceInvitationRequest
	}) (*struct {
		Body apiv1.NamespaceMembershipResponse
	}, error) {
		return &struct {
			Body apiv1.NamespaceMembershipResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "listNamespaceAuditEvents",
		Method:      http.MethodGet,
		Path:        "/api/v1/namespaces/{namespace}/audit",
		Summary:     "List namespace audit events",
		Description: "Returns cursor-paginated namespace audit events for namespace owners and admins.",
		Tags:        []string{"Namespaces"},
	}, func(ctx context.Context, input *struct {
		Namespace    string `path:"namespace"`
		Action       string `query:"action"`
		ResourceType string `query:"resourceType"`
		ActorUserID  string `query:"actorUserId"`
		Outcome      string `query:"outcome"`
		Q            string `query:"q" maxLength:"128" doc:"Case-insensitive substring search across action, resource, actor, request ID, and reason"`
		IncludeTotal bool   `query:"includeTotal" doc:"Include exact total count even when cursor is provided"`
		From         string `query:"from"`
		To           string `query:"to"`
		Cursor       string `query:"cursor"`
		Limit        int    `query:"limit"`
	}) (*struct {
		Body apiv1.ListNamespaceAuditResponse
	}, error) {
		return &struct {
			Body apiv1.ListNamespaceAuditResponse
		}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "listNamespaceConnectorApprovals",
		Method:      http.MethodGet,
		Path:        "/api/v1/namespaces/{namespace}/connector-approvals",
		Summary:     "List connector tool approvals",
		Description: "Returns cursor-paginated connector tool approval requests in a namespace newest-first. Namespace admins and owners see all requests; regular members see requests for their own tasks.",
		Tags:        []string{"Connectors"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
		Status    string `query:"status" doc:"Optional filter: pending, approved, denied, expired, cancelled, or superseded"`
		AgentID   string `query:"agentId" doc:"Optional filter to a single agent ID"`
		Cursor    string `query:"cursor"`
		Limit     int    `query:"limit"`
	}) (*struct {
		Body struct {
			Approvals  []map[string]any `json:"approvals"`
			NextCursor string           `json:"nextCursor,omitempty"`
		}
	}, error) {
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "streamNamespaceConnectorApprovals",
		Method:      http.MethodGet,
		Path:        "/api/v1/namespaces/{namespace}/connector-approvals/stream",
		Summary:     "Stream connector approval events (SSE)",
		Description: "Server-Sent Events stream backed by the durable connector_approval_events outbox with Last-Event-ID replay and 25s keepalive heartbeats.",
		Tags:        []string{"Connectors"},
	}, func(ctx context.Context, input *struct {
		Namespace   string `path:"namespace"`
		LastEventID string `query:"lastEventId"`
	}) (*struct{}, error) {
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "decideNamespaceConnectorApproval",
		Method:      http.MethodPost,
		Path:        "/api/v1/namespaces/{namespace}/connector-approvals/{id}/decision",
		Summary:     "Approve or deny a pending connector tool call",
		Description: "Resolves a pending connector tool approval with allow_once, always_allow (creates a durable standing grant), or deny. Allowed for platform admins, namespace admins or owners, and the task owner.",
		Tags:        []string{"Connectors"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
		ID        string `path:"id"`
		Body      struct {
			Decision   string `json:"decision" enum:"approve,allow_once,always_allow,deny"`
			GrantScope string `json:"grantScope,omitempty" enum:"agent_tool,connector_tool,schedule"`
			Reason     string `json:"reason,omitempty"`
		}
	}) (*struct {
		Body map[string]any
	}, error) {
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "reissueNamespaceConnectorApproval",
		Method:      http.MethodPost,
		Path:        "/api/v1/namespaces/{namespace}/connector-approvals/{id}/reissue",
		Summary:     "Reissue an expired connector tool approval",
		Description: "Creates a fresh pending approval card bound to the exact same tool call and arguments digest. Only expired approvals may be reissued; denied approvals return 409 Conflict.",
		Tags:        []string{"Connectors"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
		ID        string `path:"id"`
	}) (*struct {
		Body map[string]any
	}, error) {
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "listNamespaceConnectorGrants",
		Method:      http.MethodGet,
		Path:        "/api/v1/namespaces/{namespace}/connector-grants",
		Summary:     "List standing connector tool grants",
		Description: "Returns durable standing grants created via always_allow in the namespace.",
		Tags:        []string{"Connectors"},
	}, func(ctx context.Context, input *struct {
		Namespace      string `path:"namespace"`
		IncludeRevoked bool   `query:"includeRevoked"`
		AgentID        string `query:"agentId" doc:"Optional filter to grants applying to a single agent ID"`
		Limit          int    `query:"limit"`
	}) (*struct {
		Body struct {
			Grants []map[string]any `json:"grants"`
		}
	}, error) {
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "revokeNamespaceConnectorGrant",
		Method:      http.MethodDelete,
		Path:        "/api/v1/namespaces/{namespace}/connector-grants/{id}",
		Summary:     "Revoke a standing connector tool grant",
		Description: "Revokes a durable standing grant in the namespace. Requires platform admin, namespace admin, or owner.",
		Tags:        []string{"Connectors"},
	}, func(ctx context.Context, input *struct {
		Namespace string `path:"namespace"`
		ID        string `path:"id"`
	}) (*struct{}, error) {
		return nil, nil
	})
	registerPhase3OpenAPIRoutes(api)
	registerConnectorOpenAPIRoutes(api)
}

type AdminResourceQueryInput struct {
	Namespace    string `query:"namespace" doc:"Filter results to a specific namespace"`
	User         string `query:"user" doc:"Filter results by creator user ID"`
	Status       string `query:"status" doc:"Filter tasks by task status or agents by enabled/disabled/all"`
	Q            string `query:"q" maxLength:"128" doc:"Case-insensitive substring search"`
	IncludeTotal bool   `query:"includeTotal" doc:"Include exact total count even when cursor is provided"`
	Limit        int    `query:"limit" doc:"Maximum items per page (1-99)"`
	Cursor       string `query:"cursor" doc:"Pagination cursor from a previous response"`
}

type SkillNamePathInput struct {
	Name string `path:"name" doc:"Skill name"`
}

type CreateSkillInput struct {
	Body apiv1.CreateSkillRequest
}

type UpdateSkillInput struct {
	Name string `path:"name" doc:"Skill name"`
	Body apiv1.UpdateSkillRequest
}

type SkillOutput struct {
	Body apiv1.SkillResponse
}

type ListSkillsOutput struct {
	Body apiv1.ListSkillsResponse
}

type DeleteSkillOutput struct {
	Status int `status:"204"`
}

type ScheduleIDPathInput struct {
	ID string `path:"id" doc:"Schedule identifier"`
}

type CreateScheduleInput struct {
	Body apiv1.CreateScheduleRequest
}

type UpdateScheduleInput struct {
	ID   string `path:"id" doc:"Schedule identifier"`
	Body apiv1.UpdateScheduleRequest
}

type ScheduleOutput struct {
	Body apiv1.ScheduleResponse
}

type ListSchedulesOutput struct {
	Body apiv1.ListSchedulesResponse
}

type DeleteScheduleOutput struct {
	Status int `status:"204"`
}

type TriggerScheduleOutput struct {
	Body apiv1.TaskResponse
}

type ListScheduleRunsInput struct {
	ID           string `path:"id" doc:"Schedule identifier"`
	Status       string `query:"status" doc:"Filter runs by task lifecycle status"`
	Limit        int    `query:"limit" doc:"Maximum number of runs to return (1-99, default 50)"`
	Cursor       string `query:"cursor" doc:"Opaque pagination cursor returned by the previous page"`
	IncludeTotal bool   `query:"includeTotal" doc:"Include total count on cursor-paginated pages"`
}

func registerPhase3OpenAPIRoutes(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID:   "listAdminAgents",
		Method:        http.MethodGet,
		Path:          "/api/v1/admin/agents",
		Summary:       "List agents across namespaces (Admin)",
		Description:   "Lists agents across namespaces with optional namespace, creator, and cursor filters. Requires platform admin role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *AdminResourceQueryInput) (*ListAgentsOutput, error) {
		return &ListAgentsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listAdminTasks",
		Method:        http.MethodGet,
		Path:          "/api/v1/admin/tasks",
		Summary:       "List tasks across namespaces (Admin)",
		Description:   "Lists tasks across namespaces with optional namespace, creator, and cursor filters. Requires platform admin role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *AdminResourceQueryInput) (*ListTasksOutput, error) {
		return &ListTasksOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listSkills",
		Method:        http.MethodGet,
		Path:          "/api/v1/skills",
		Summary:       "List skills",
		Description:   "Lists namespace-scoped reusable skills in the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Skills"},
	}, func(_ context.Context, _ *struct{}) (*ListSkillsOutput, error) {
		return &ListSkillsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createSkill",
		Method:        http.MethodPost,
		Path:          "/api/v1/skills",
		Summary:       "Create skill",
		Description:   "Creates a namespace-scoped reusable skill.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Skills"},
	}, func(_ context.Context, _ *CreateSkillInput) (*SkillOutput, error) {
		return &SkillOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getSkill",
		Method:        http.MethodGet,
		Path:          "/api/v1/skills/{name}",
		Summary:       "Get skill",
		Description:   "Retrieves a namespace-scoped skill by name.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Skills"},
	}, func(_ context.Context, _ *SkillNamePathInput) (*SkillOutput, error) {
		return &SkillOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateSkill",
		Method:        http.MethodPatch,
		Path:          "/api/v1/skills/{name}",
		Summary:       "Update skill",
		Description:   "Updates a namespace-scoped skill by name.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Skills"},
	}, func(_ context.Context, _ *UpdateSkillInput) (*SkillOutput, error) {
		return &SkillOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteSkill",
		Method:        http.MethodDelete,
		Path:          "/api/v1/skills/{name}",
		Summary:       "Delete skill",
		Description:   "Deletes a namespace-scoped skill by name.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Skills"},
	}, func(_ context.Context, _ *SkillNamePathInput) (*DeleteSkillOutput, error) {
		return &DeleteSkillOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listSchedules",
		Method:        http.MethodGet,
		Path:          "/api/v1/schedules",
		Summary:       "List schedules",
		Description:   "Lists recurring agent schedules in the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Schedules"},
	}, func(_ context.Context, _ *struct{}) (*ListSchedulesOutput, error) {
		return &ListSchedulesOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createSchedule",
		Method:        http.MethodPost,
		Path:          "/api/v1/schedules",
		Summary:       "Create schedule",
		Description:   "Creates a recurring cron schedule for an agent in the active namespace.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Schedules"},
	}, func(_ context.Context, _ *CreateScheduleInput) (*ScheduleOutput, error) {
		return &ScheduleOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getSchedule",
		Method:        http.MethodGet,
		Path:          "/api/v1/schedules/{id}",
		Summary:       "Get schedule",
		Description:   "Retrieves a recurring schedule by ID in the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Schedules"},
	}, func(_ context.Context, _ *ScheduleIDPathInput) (*ScheduleOutput, error) {
		return &ScheduleOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateSchedule",
		Method:        http.MethodPatch,
		Path:          "/api/v1/schedules/{id}",
		Summary:       "Update schedule",
		Description:   "Updates a recurring schedule by ID in the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Schedules"},
	}, func(_ context.Context, _ *UpdateScheduleInput) (*ScheduleOutput, error) {
		return &ScheduleOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteSchedule",
		Method:        http.MethodDelete,
		Path:          "/api/v1/schedules/{id}",
		Summary:       "Delete schedule",
		Description:   "Deletes a recurring schedule by ID in the active namespace.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Schedules"},
	}, func(_ context.Context, _ *ScheduleIDPathInput) (*DeleteScheduleOutput, error) {
		return &DeleteScheduleOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "triggerSchedule",
		Method:        http.MethodPost,
		Path:          "/api/v1/schedules/{id}/trigger",
		Summary:       "Trigger schedule",
		Description:   "Manually triggers a recurring schedule immediately.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Schedules"},
	}, func(_ context.Context, _ *ScheduleIDPathInput) (*TriggerScheduleOutput, error) {
		return &TriggerScheduleOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "listScheduleRuns",
		Method:        http.MethodGet,
		Path:          "/api/v1/schedules/{id}/runs",
		Summary:       "List schedule runs",
		Description:   "Lists task runs created by a recurring schedule in the active namespace, ordered newest-first.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Schedules"},
	}, func(_ context.Context, _ *ListScheduleRunsInput) (*ListTasksOutput, error) {
		return &ListTasksOutput{}, nil
	})
}

// Connector OpenAPI Inputs and Outputs

type ListConnectorCredentialsOutput struct {
	Body ListConnectorCredentialsResponse
}

type CreateConnectorCredentialOpenAPIInput struct {
	Body CreateConnectorCredentialRequest
}

type UpdateConnectorCredentialOpenAPIInput struct {
	ID   string `path:"id" doc:"Connector credential identifier" minLength:"1"`
	Body UpdateConnectorCredentialRequest
}

type ConnectorCredentialIDPathInput struct {
	ID string `path:"id" doc:"Connector credential identifier" minLength:"1"`
}

type ConnectorCredentialOutput struct {
	Body ConnectorCredentialResponse
}

type ListConnectorsOutput struct {
	Body ListConnectorsResponse
}

type CreateConnectorOpenAPIInput struct {
	Body CreateConnectorRequest
}

type UpdateConnectorOpenAPIInput struct {
	Slug string `path:"slug" doc:"Connector slug (lowercase alphanumeric and hyphens)" minLength:"1" maxLength:"63"`
	Body UpdateConnectorRequest
}

type ConnectorSlugPathInput struct {
	Slug string `path:"slug" doc:"Connector slug (lowercase alphanumeric and hyphens)" minLength:"1" maxLength:"63"`
}

type DeleteConnectorCatalogOpenAPIInput struct {
	Slug  string `path:"slug" doc:"Catalog template slug (lowercase alphanumeric and hyphens)" minLength:"1" maxLength:"63"`
	Force bool   `query:"force" doc:"Delete even when active tenant connectors still reference this template (sets catalog_slug to NULL)"`
}

type ConnectorOutput struct {
	Body ConnectorResponse
}

type ListConnectorBindingsInput struct {
	TargetType string `query:"targetType" enum:"agent,task,sandbox,thread" doc:"Filter bindings by target type (agent, task, sandbox, or thread)"`
	TargetID   string `query:"targetId" doc:"Filter bindings by target identifier"`
}

type ListConnectorBindingsOutput struct {
	Body ListConnectorBindingsResponse
}

type CreateConnectorBindingOpenAPIInput struct {
	Body CreateConnectorBindingRequest
}

type ConnectorBindingIDPathInput struct {
	ID string `path:"id" doc:"Connector binding identifier" minLength:"1"`
}

type ConnectorBindingOutput struct {
	Body ConnectorBindingResponse
}

type ListConnectorAuditEventsInput struct {
	Slug     string `query:"slug" doc:"Filter audit events by connector slug"`
	TaskID   string `query:"taskId" doc:"Filter audit events by task identifier"`
	Decision string `query:"decision" enum:"allow,deny,error" doc:"Filter audit events by decision (allow, deny, or error)"`
	Limit    int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"Maximum number of audit events to return (1-200, default 50)"`
	Cursor   string `query:"cursor" doc:"Base64url-encoded pipe-delimited pagination cursor (createdAt|id) returned as nextCursor"`
}

type ListConnectorAuditEventsOutput struct {
	Body ListConnectorAuditEventsResponse
}

type ConnectorNoContentOutput struct {
	Status int `status:"204"`
}

func registerConnectorOpenAPIRoutes(api huma.API) {
	// --- Connector Credentials ---
	huma.Register(api, huma.Operation{
		OperationID:   "listConnectorCredentials",
		Method:        http.MethodGet,
		Path:          "/api/v1/connector-credentials",
		Summary:       "List connector credentials",
		Description:   "Lists metadata for encrypted connector credentials in the active namespace. Secret values and ciphertext are never returned. Accessible to namespace members, admins, and owners.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *struct{}) (*ListConnectorCredentialsOutput, error) {
		return &ListConnectorCredentialsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createConnectorCredential",
		Method:        http.MethodPost,
		Path:          "/api/v1/connector-credentials",
		Summary:       "Create connector credential",
		Description:   "Creates an encrypted credential for outbound connector authentication. Supported authType values: bearer, header, query, basic, path_token. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *CreateConnectorCredentialOpenAPIInput) (*ConnectorCredentialOutput, error) {
		return &ConnectorCredentialOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateConnectorCredential",
		Method:        http.MethodPatch,
		Path:          "/api/v1/connector-credentials/{id}",
		Summary:       "Update connector credential",
		Description:   "Updates metadata or rotates the secret value of a connector credential. Supported authType values: bearer, header, query, basic, path_token, oauth2. OAuth2 credentials cannot be rotated manually or converted to another authType. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *UpdateConnectorCredentialOpenAPIInput) (*ConnectorCredentialOutput, error) {
		return &ConnectorCredentialOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteConnectorCredential",
		Method:        http.MethodDelete,
		Path:          "/api/v1/connector-credentials/{id}",
		Summary:       "Delete connector credential",
		Description:   "Deletes a connector credential in the active namespace when no connector references it. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *ConnectorCredentialIDPathInput) (*ConnectorNoContentOutput, error) {
		return &ConnectorNoContentOutput{Status: http.StatusNoContent}, nil
	})

	// --- Connectors ---
	huma.Register(api, huma.Operation{
		OperationID:   "listConnectors",
		Method:        http.MethodGet,
		Path:          "/api/v1/connectors",
		Summary:       "List connectors",
		Description:   "Lists declarative outbound API connectors in the active namespace. Accessible to namespace members, admins, and owners.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *struct{}) (*ListConnectorsOutput, error) {
		return &ListConnectorsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createConnector",
		Method:        http.MethodPost,
		Path:          "/api/v1/connectors",
		Summary:       "Create connector",
		Description:   "Creates a declarative outbound HTTP or remote MCP connector with HTTPS upstream URL validation, optional iconKey/https-only iconUrl metadata (inherited from catalogSlug when omitted), default-deny allow/deny path policy rules, and MCP allowedTools rules. When CONNECTORS_REQUIRE_CATALOG is enabled, catalogSlug is required and kind, upstreamUrl, and credential authType must match the enabled catalog template. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *CreateConnectorOpenAPIInput) (*ConnectorOutput, error) {
		return &ConnectorOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getConnector",
		Method:        http.MethodGet,
		Path:          "/api/v1/connectors/{slug}",
		Summary:       "Get connector",
		Description:   "Retrieves a declarative connector definition by slug in the active namespace. Accessible to namespace members, admins, and owners.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *ConnectorSlugPathInput) (*ConnectorOutput, error) {
		return &ConnectorOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateConnector",
		Method:        http.MethodPatch,
		Path:          "/api/v1/connectors/{slug}",
		Summary:       "Update connector",
		Description:   "Partially updates a declarative connector definition, optional iconKey/https-only iconUrl metadata, credential reference, enabled flag, rate limit, or allow/deny policy rules. When CONNECTORS_REQUIRE_CATALOG is enabled, changing upstreamUrl, kind, or catalogSlug is forbidden (403). Requires namespace admin or owner role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *UpdateConnectorOpenAPIInput) (*ConnectorOutput, error) {
		return &ConnectorOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteConnector",
		Method:        http.MethodDelete,
		Path:          "/api/v1/connectors/{slug}",
		Summary:       "Delete connector",
		Description:   "Deletes a declarative connector by slug in the active namespace. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *ConnectorSlugPathInput) (*ConnectorNoContentOutput, error) {
		return &ConnectorNoContentOutput{Status: http.StatusNoContent}, nil
	})

	// --- Connector Bindings ---
	huma.Register(api, huma.Operation{
		OperationID:   "listConnectorBindings",
		Method:        http.MethodGet,
		Path:          "/api/v1/connector-bindings",
		Summary:       "List connector bindings",
		Description:   "Lists connector bindings in the active namespace, optionally filtered by targetType (agent, task, sandbox, thread) and targetId. Accessible to namespace members, admins, and owners.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *ListConnectorBindingsInput) (*ListConnectorBindingsOutput, error) {
		return &ListConnectorBindingsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createConnectorBinding",
		Method:        http.MethodPost,
		Path:          "/api/v1/connector-bindings",
		Summary:       "Create connector binding",
		Description:   "Binds a connector to a target (agent, task, sandbox, or thread) with optional narrowing allow/deny policy rules evaluated with AND semantics against the connector rules. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *CreateConnectorBindingOpenAPIInput) (*ConnectorBindingOutput, error) {
		return &ConnectorBindingOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteConnectorBinding",
		Method:        http.MethodDelete,
		Path:          "/api/v1/connector-bindings/{id}",
		Summary:       "Delete connector binding",
		Description:   "Deletes a connector binding by ID in the active namespace. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *ConnectorBindingIDPathInput) (*ConnectorNoContentOutput, error) {
		return &ConnectorNoContentOutput{Status: http.StatusNoContent}, nil
	})

	// --- Connector Audit Events ---
	huma.Register(api, huma.Operation{
		OperationID:   "listConnectorAuditEvents",
		Method:        http.MethodGet,
		Path:          "/api/v1/connector-audit-events",
		Summary:       "List connector audit events",
		Description:   "Lists append-only connector gateway audit events in the active namespace using cursor pagination. Cursors are base64url-encoded pipe-delimited values in the form createdAt|id (UTC RFC3339Nano timestamp and numeric event ID). Limit must be between 1 and 200 (default 50). Accessible to namespace members, admins, and owners.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *ListConnectorAuditEventsInput) (*ListConnectorAuditEventsOutput, error) {
		return &ListConnectorAuditEventsOutput{}, nil
	})

	// --- Connector Tool Discovery ---
	huma.Register(api, huma.Operation{
		OperationID:   "discoverConnectorTools",
		Method:        http.MethodPost,
		Path:          "/api/v1/connectors/{slug}/discover-tools",
		Summary:       "Discover MCP connector tools",
		Description:   "Calls initialize and tools/list against an upstream MCP connector (kind=mcp) using its decrypted credential, then terminates the ephemeral session via DELETE. Returns full descriptions, inputSchema, untrusted annotations as UI labels only, and per-tool SHA-256 schemaDigest. Never modifies allowedTools. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *ConnectorSlugPathInput) (*DiscoverConnectorToolsOutput, error) {
		return &DiscoverConnectorToolsOutput{}, nil
	})

	// --- Connector OAuth 2.1 + PKCE ---
	huma.Register(api, huma.Operation{
		OperationID:   "startConnectorOAuth",
		Method:        http.MethodPost,
		Path:          "/api/v1/connectors/{slug}/oauth/start",
		Summary:       "Start OAuth 2.1 authorization flow",
		Description:   "Runs RFC 9728 and RFC 8414 metadata discovery (requiring S256 PKCE) with optional RFC 7591 dynamic client registration, stores a hashed state and encrypted PKCE verifier, and returns the authorization URL with Cache-Control: no-store. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *StartConnectorOAuthOpenAPIInput) (*StartConnectorOAuthOpenAPIOutput, error) {
		return &StartConnectorOAuthOpenAPIOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "connectorOAuthLaunch",
		Method:        http.MethodGet,
		Path:          "/api/v1/connectors/oauth/launch",
		Summary:       "Launch OAuth 2.1 authorization flow",
		Description:   "Unauthenticated endpoint that atomically consumes a single-use launch ticket, sets a first-party HttpOnly browser-binding cookie scoped to the callback endpoint, and redirects to the upstream authorization URL.",
		DefaultStatus: http.StatusFound,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *struct {
		Ticket string `query:"ticket"`
	}) (*struct{}, error) {
		return &struct{}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "connectorOAuthCallback",
		Method:        http.MethodGet,
		Path:          "/api/v1/connectors/oauth/callback",
		Summary:       "Handle OAuth 2.1 authorization callback",
		Description:   "Unauthenticated callback endpoint that atomically consumes a single-use state token, exchanges the authorization code over SSRF-pinned HTTPS, stores encrypted OAuth tokens, and redirects strictly to the configured UI redirect URL plus a validated relative returnTo path.",
		DefaultStatus: http.StatusFound,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *struct {
		Code  string `query:"code"`
		State string `query:"state"`
		Error string `query:"error"`
	}) (*struct{}, error) {
		return &struct{}{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "disconnectConnectorOAuth",
		Method:        http.MethodPost,
		Path:          "/api/v1/connector-credentials/{id}/oauth/disconnect",
		Summary:       "Disconnect OAuth 2.1 credential",
		Description:   "Wipes all encrypted OAuth tokens for the credential and marks its status as disconnected. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connectors"},
	}, func(_ context.Context, _ *ConnectorCredentialIDPathInput) (*DisconnectConnectorOAuthOpenAPIOutput, error) {
		return &DisconnectConnectorOAuthOpenAPIOutput{}, nil
	})

	// --- Connector Catalog ---
	huma.Register(api, huma.Operation{
		OperationID:   "listConnectorCatalog",
		Method:        http.MethodGet,
		Path:          "/api/v1/connector-catalog",
		Summary:       "List connector catalog templates",
		Description:   "Lists enabled platform-wide connector templates containing zero secrets. Optionally filter by category.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connector Catalog"},
	}, func(_ context.Context, _ *ListConnectorCatalogInput) (*ListConnectorCatalogOutput, error) {
		return &ListConnectorCatalogOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "getConnectorCatalog",
		Method:        http.MethodGet,
		Path:          "/api/v1/connector-catalog/{slug}",
		Summary:       "Get connector catalog template",
		Description:   "Retrieves a single enabled connector catalog template by slug.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Connector Catalog"},
	}, func(_ context.Context, _ *ConnectorSlugPathInput) (*ConnectorCatalogItemOutput, error) {
		return &ConnectorCatalogItemOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "createConnectorCatalog",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/connector-catalog",
		Summary:       "Create connector catalog template",
		Description:   "Creates a platform-wide connector catalog template with zero secrets. Requires platform admin role.",
		DefaultStatus: http.StatusCreated,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *CreateConnectorCatalogOpenAPIInput) (*ConnectorCatalogItemOutput, error) {
		return &ConnectorCatalogItemOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "updateConnectorCatalog",
		Method:        http.MethodPatch,
		Path:          "/api/v1/admin/connector-catalog/{slug}",
		Summary:       "Update connector catalog template",
		Description:   "Partially updates a platform-wide connector catalog template. Requires platform admin role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *UpdateConnectorCatalogOpenAPIInput) (*ConnectorCatalogItemOutput, error) {
		return &ConnectorCatalogItemOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "deleteConnectorCatalog",
		Method:        http.MethodDelete,
		Path:          "/api/v1/admin/connector-catalog/{slug}",
		Summary:       "Delete connector catalog template",
		Description:   "Deletes a platform-wide connector catalog template. Returns 409 Conflict if any tenant connector still references it unless force=true is passed (which keeps existing connectors running with catalog_slug set to NULL). Requires platform admin role.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *DeleteConnectorCatalogOpenAPIInput) (*ConnectorNoContentOutput, error) {
		return &ConnectorNoContentOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "importConnectorPlugin",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/connector-catalog/import",
		Summary:       "Import declarative connector plugin",
		Description:   "Imports plugin.json (or standard fallback manifests under .plugin/, .claude-plugin/, .cursor-plugin/, .antigravity-plugin/, .codex-plugin/, .kimi-plugin/), optional mcp.json/.mcp.json/mcp_config.json, and skills/*/SKILL.md metadata from a pinned Git commit archive. Skips hooks/, rejects stdio MCP entries, and strips secret header values. Accepts either commitSha or ref (resolved to an immutable 40-char SHA). Requires platform admin role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *ImportConnectorPluginOpenAPIInput) (*ImportConnectorPluginOutput, error) {
		return &ImportConnectorPluginOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "discoverConnectorPlugins",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/connector-catalog/discover",
		Summary:       "Discover connector plugins in a repository",
		Description:   "Scans a Git repository archive for marketplace manifests or plugin.json files and returns preview items annotated with alreadyImported and updateAvailable status. Requires platform admin role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *DiscoverConnectorPluginsOpenAPIInput) (*DiscoverConnectorPluginsOutput, error) {
		return &DiscoverConnectorPluginsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "bulkImportConnectorPlugins",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/connector-catalog/bulk-import",
		Summary:       "Bulk import declarative connector plugins",
		Description:   "Imports multiple selected connector plugins using bounded concurrency (3 workers) and returns per-item results (imported, updated, skipped, failed). Requires platform admin role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *BulkImportConnectorPluginsOpenAPIInput) (*BulkImportConnectorPluginsOutput, error) {
		return &BulkImportConnectorPluginsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "syncConnectorPlugin",
		Method:        http.MethodPost,
		Path:          "/api/v1/admin/connector-catalog/{slug}/sync",
		Summary:       "Sync connector catalog plugin",
		Description:   "Checks a catalog entry's linked Git repository for a newer commit SHA using conditional ETag requests and refreshes the cached archive when changed. Pass force=true (query or body) to re-parse metadata and skills even when the commit SHA is unchanged. Requires platform admin role.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Admin"},
	}, func(_ context.Context, _ *SyncConnectorPluginOpenAPIInput) (*SyncConnectorPluginOutput, error) {
		return &SyncConnectorPluginOutput{}, nil
	})

	// --- Scoped Agent Skills ---
	huma.Register(api, huma.Operation{
		OperationID:   "listAgentSkills",
		Method:        http.MethodGet,
		Path:          "/api/v1/agents/{id}/skills",
		Summary:       "List skills bound to agent",
		Description:   "Lists skills explicitly bound to an agent within the active namespace.",
		DefaultStatus: http.StatusOK,
		Tags:          []string{"Agents"},
	}, func(_ context.Context, _ *AgentIDPathInput) (*ListSkillsOutput, error) {
		return &ListSkillsOutput{}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "bindAgentSkill",
		Method:        http.MethodPut,
		Path:          "/api/v1/agents/{id}/skills/{skillId}",
		Summary:       "Bind skill to agent",
		Description:   "Idempotently binds a namespace-owned skill to an agent. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Agents"},
	}, func(_ context.Context, _ *AgentSkillPathInput) (*ConnectorNoContentOutput, error) {
		return &ConnectorNoContentOutput{Status: http.StatusNoContent}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "unbindAgentSkill",
		Method:        http.MethodDelete,
		Path:          "/api/v1/agents/{id}/skills/{skillId}",
		Summary:       "Unbind skill from agent",
		Description:   "Removes an explicit agent-to-skill binding. Requires namespace admin or owner role.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"Agents"},
	}, func(_ context.Context, _ *AgentSkillPathInput) (*ConnectorNoContentOutput, error) {
		return &ConnectorNoContentOutput{Status: http.StatusNoContent}, nil
	})
}

type ListConnectorCatalogInput struct {
	Category string `query:"category" doc:"Optional catalog category filter."`
}

type ListConnectorCatalogOutput struct {
	Body apiv1.ListConnectorCatalogResponse
}

type ConnectorCatalogItemOutput struct {
	Body apiv1.ConnectorCatalogItem
}

type CreateConnectorCatalogOpenAPIInput struct {
	Body apiv1.UpsertConnectorCatalogRequest
}

type UpdateConnectorCatalogOpenAPIInput struct {
	Slug string `path:"slug" doc:"Catalog template slug."`
	Body apiv1.UpdateConnectorCatalogRequest
}

type ImportConnectorPluginOpenAPIInput struct {
	Body apiv1.ImportConnectorPluginRequest
}

type ImportConnectorPluginOutput struct {
	Body apiv1.ImportConnectorPluginResponse
}

type DiscoverConnectorPluginsOpenAPIInput struct {
	Body apiv1.DiscoverConnectorPluginsRequest
}

type DiscoverConnectorPluginsOutput struct {
	Body apiv1.DiscoverConnectorPluginsResponse
}

type BulkImportConnectorPluginsOpenAPIInput struct {
	Body apiv1.BulkImportConnectorPluginsRequest
}

type BulkImportConnectorPluginsOutput struct {
	Body apiv1.BulkImportConnectorPluginsResponse
}

type SyncConnectorPluginOpenAPIInput struct {
	Slug  string `path:"slug" doc:"Catalog template slug."`
	Force bool   `query:"force" doc:"Re-download and re-parse the archive even when commit SHA is unchanged."`
	Body  apiv1.SyncConnectorCatalogRequest
}

type SyncConnectorPluginOutput struct {
	Body apiv1.SyncConnectorCatalogResponse
}

type DiscoverConnectorToolsOutput struct {
	Body apiv1.DiscoverToolsResponse
}

type StartConnectorOAuthOpenAPIInput struct {
	Slug string `path:"slug" doc:"Connector slug."`
	Body StartConnectorOAuthRequest
}

type StartConnectorOAuthOpenAPIOutput struct {
	Body StartConnectorOAuthResponse
}

type DisconnectConnectorOAuthOpenAPIOutput struct {
	Body DisconnectConnectorOAuthResponse
}

type AgentIDPathInput struct {
	ID string `path:"id" doc:"Agent ID."`
}

type AgentSkillPathInput struct {
	ID      string `path:"id" doc:"Agent ID."`
	SkillID string `path:"skillId" doc:"Skill ID."`
}

// GenerateOpenAPISpec exports the complete OpenAPI 3.1 specification as formatted JSON.
func GenerateOpenAPISpec() ([]byte, error) {
	r := chi.NewRouter()
	cfg := NewHumaConfig()
	api := humachi.New(r, cfg)
	RegisterOpenAPIOperations(api)
	return json.MarshalIndent(api.OpenAPI(), "", "  ")
}
