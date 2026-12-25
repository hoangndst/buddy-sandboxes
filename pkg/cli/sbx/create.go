package sbx

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const (
	provisioningStatusReady          = "ready"
	provisioningStatusConflict       = "conflict"
	provisioningStatusRepairRequired = "repair_required"
	provisioningStatusCancelled      = "cancelled"
)

func newCreateCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	cmd := &cobra.Command{
		Use:   "create <resource> [args]",
		Short: "Create a resource from flags or standard input",
		Long: `Create provisions new platform resources.

Supported resource types:
  - agent     (register an autonomous agent configuration)
  - schedule  (register a cron-triggered task schedule)
  - task      (create and dispatch an autonomous agent task)
  - secret     (store a provider credential or Git token)
  - namespace  (provision a new namespace owned by your account)
  - invitation (invite a user by email to a namespace)
  - membership (accept a namespace invitation token)
  - user       (create a platform user with a dedicated namespace)
  - token      (issue a login token for a user)`,
		Example: `  # Create an agent configuration
  buddy-sbx create agent "Go Reviewer" --harness codex --model gpt-5

  # Create an autonomous coding task
  buddy-sbx create task --workspace repo-auth --agent agent-go --prompt "Fix race condition in session manager"

  # Store an LLM provider credential secret
  buddy-sbx create secret openai

  # Store an LLM provider credential with custom endpoint and model
  buddy-sbx create secret openai --url https://example.com/v1 --model o3-mini

  # Store a Git HTTPS credential secret bound to a repository
  buddy-sbx create secret github --repo https://github.com/org/repo.git

  # Create a platform user with a dedicated namespace
  buddy-sbx create user "Alice Smith"

  # Issue an authentication token for a user
  buddy-sbx create token usr_alice`,
	}

	cmd.AddCommand(newCreateAgentCmd(opt))
	cmd.AddCommand(newCreateScheduleCmd(opt))
	cmd.AddCommand(newCreateThreadCmd(opt))
	cmd.AddCommand(newCreateTaskCmd(opt))
	cmd.AddCommand(newCreateSecretCmd(opt))
	cmd.AddCommand(newCreateNamespaceCmd(opt))
	cmd.AddCommand(newCreateInvitationCmd(opt))
	cmd.AddCommand(newCreateMembershipCmd(opt))
	cmd.AddCommand(newCreateUserCmd(opt))
	cmd.AddCommand(newCreateTokenCmd(opt))

	return cmd
}

func newCreateTaskCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagWorkspace    string
		flagThread       string
		flagPrompt       string
		flagAgent        string
		flagBranch       string
		flagMaxAttempts  int
		flagMaxTokens    int64
		flagMaxCost      int64
		flagMaxTurns     int
		flagCredentialID string
		flagTestOracle   []string
		flagWait         bool
		flagAutoApprove  bool
		flagAutoDeny     bool
		flagApproveDelay string
		flagTimeout      string
		flagOutput       string
	)

	cmd := &cobra.Command{
		Use:   "task [flags]",
		Short: "Create and dispatch an autonomous agent task",
		Long:  `Create task submits an asynchronous agent task targeting a workspace.`,
		Example: `  # Create a task targeting a workspace with an agent and prompt
  buddy-sbx create task --workspace repo-auth --agent agent-go --prompt "Fix race condition in session manager"

  # Create a task with a retry and resource budget
  buddy-sbx create task -w repo-auth -a agent-go -p "Fix bug" \
    --max-attempts 2 --max-tokens 100000 --max-cost 500 --max-turns 20`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(flagAgent) == "" && strings.TrimSpace(flagThread) == "" {
				return fmt.Errorf("--agent is required (unless --thread is specified)")
			}
			if strings.TrimSpace(flagPrompt) == "" {
				return fmt.Errorf("--prompt is required")
			}
			if cmd.Flags().Changed("max-tokens") && flagMaxTokens <= 0 {
				return fmt.Errorf("--max-tokens must be greater than 0")
			}
			if cmd.Flags().Changed("max-cost") && flagMaxCost <= 0 {
				return fmt.Errorf("--max-cost must be greater than 0")
			}
			if cmd.Flags().Changed("max-turns") && flagMaxTurns <= 0 {
				return fmt.Errorf("--max-turns must be greater than 0")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			idempKey := uuid.New().String()
			req := &apiv1.CreateTaskRequest{
				ThreadID:      strings.TrimSpace(flagThread),
				WorkspaceName: strings.TrimSpace(flagWorkspace),
				AgentID:       flagAgent,
				Prompt:        flagPrompt,
				MaxAttempts:   &flagMaxAttempts,
			}
			if cmd.Flags().Changed("max-tokens") {
				req.MaxTotalTokens = &flagMaxTokens
			}
			if cmd.Flags().Changed("max-cost") {
				req.MaxCostCents = &flagMaxCost
			}
			if cmd.Flags().Changed("max-turns") {
				req.MaxTurns = &flagMaxTurns
			}
			if flagBranch != "" {
				req.TargetBranch = &flagBranch
			}
			if strings.TrimSpace(opt.Namespace) != "" {
				req.Namespace = strings.TrimSpace(opt.Namespace)
			}
			if strings.TrimSpace(flagCredentialID) != "" {
				trimmed := strings.TrimSpace(flagCredentialID)
				req.CredentialID = &trimmed
			}
			if len(flagTestOracle) > 0 {
				req.TestOracle = flagTestOracle
			}
			task, err := c.CreateTask(cmd.Context(), idempKey, req)
			if err != nil {
				return err
			}
			if flagWait {
				if flagAutoApprove && flagAutoDeny {
					return fmt.Errorf("cannot specify both --auto-approve and --auto-deny")
				}
				var approveDelay time.Duration
				if strings.TrimSpace(flagApproveDelay) != "" {
					approveDelay, err = time.ParseDuration(flagApproveDelay)
					if err != nil {
						return fmt.Errorf("invalid --approve-delay: %w", err)
					}
				}
				timeout := 5 * time.Minute
				if strings.TrimSpace(flagTimeout) != "" {
					timeout, err = time.ParseDuration(flagTimeout)
					if err != nil {
						return fmt.Errorf("invalid --timeout: %w", err)
					}
				}
				code, waitErr := waitForTaskExecution(cmd.Context(), c, task, taskWaitOptions{
					autoApprove:  flagAutoApprove,
					autoDeny:     flagAutoDeny,
					approveDelay: approveDelay,
					timeout:      timeout,
					outputJSON:   flagOutput == outputJSON,
				}, cmd.OutOrStdout(), cmd.ErrOrStderr())
				if waitErr != nil {
					return waitErr
				}
				if code != 0 {
					return ExitCodeError{Code: code}
				}
				return nil
			}
			wsDisplay := task.WorkspaceName
			if wsDisplay == "" {
				wsDisplay = "scratch"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Created task %s (Status: %s, Workspace: %s)\n",
				task.ID, task.Status, wsDisplay)
			return err
		},
	}

	cmd.Flags().StringVarP(&flagWorkspace, "workspace", "w", "",
		"Target workspace name (optional; uses ephemeral scratch workspace if omitted)")
	cmd.Flags().StringVar(&flagThread, "thread", "", "Thread ID to continue a multi-turn conversation")
	cmd.Flags().StringVarP(&flagAgent, "agent", "a", "", "Agent ID (required unless --thread is set)")
	cmd.Flags().StringVarP(&flagPrompt, "prompt", "p", "", "Task instructions for the agent (required)")
	cmd.Flags().StringVarP(&flagBranch, "branch", "b", "", "Target git branch")
	cmd.Flags().IntVar(&flagMaxAttempts, "max-attempts", 1, "Maximum execution attempts")
	cmd.Flags().Int64Var(&flagMaxTokens, "max-tokens", 0, "Maximum total tokens budget (input + output)")
	cmd.Flags().Int64Var(&flagMaxCost, "max-cost", 0, "Maximum cost budget in cents")
	cmd.Flags().IntVar(&flagMaxTurns, "max-turns", 0, "Maximum agent turns budget")
	cmd.Flags().StringVar(&flagCredentialID, "credential-id", "", "Provider credential ID override")
	cmd.Flags().StringArrayVar(&flagTestOracle, "test-oracle", nil, "Protected test paths or globs (repeatable)")
	cmd.Flags().BoolVar(&flagWait, "wait", false, "Stream SSE events until the execution reaches a terminal state")
	cmd.Flags().BoolVarP(&flagWait, "follow", "f", false, "Alias for --wait")
	cmd.Flags().BoolVar(&flagAutoApprove, "auto-approve", false, "Automatically approve input_required permission prompts")
	cmd.Flags().BoolVar(&flagAutoDeny, "auto-deny", false, "Automatically deny input_required permission prompts")
	cmd.Flags().StringVar(&flagApproveDelay, "approve-delay", "", "Delay before auto-approve/auto-deny (e.g. 3m10s)")
	cmd.Flags().StringVar(&flagTimeout, "timeout", "5m", "Maximum wait duration when --wait is enabled")
	cmd.Flags().StringVarP(&flagOutput, "output", "o", "", "Output format when --wait is enabled (json)")

	return cmd
}

func newCreateAgentCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagID             string
		flagDescription    string
		flagHarness        string
		flagCredentialID   string
		flagModel          string
		flagOwnerKind      string
		flagOwnerNamespace string
		flagSystemPrompt   string
		flagVerifyCmd      string
		flagMaxSteps       int
		flagTimeout        int
		flagVerifyTimeout  int
	)

	cmd := &cobra.Command{
		Use:   "agent <name>",
		Short: "Register a new agent configuration",
		Long:  `Create agent registers a reusable agent bound to a harness and model.`,
		Example: `  # Create a user-owned Codex agent
  buddy-sbx create agent "Go Reviewer" --harness codex --model gpt-5

  # Create a platform-wide agent (admin only)
  buddy-sbx create agent "Default Claude" --harness claude-code --model claude-sonnet-4-5 --owner-kind platform`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return fmt.Errorf("agent name is required")
			}
			if strings.TrimSpace(flagHarness) == "" {
				return fmt.Errorf("--harness is required")
			}
			if strings.TrimSpace(flagModel) == "" {
				return fmt.Errorf("--model is required")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			req := &apiv1.CreateAgentRequest{
				ID:                  flagID,
				Name:                name,
				Description:         flagDescription,
				HarnessID:           flagHarness,
				OwnerKind:           flagOwnerKind,
				OwnerNamespace:      flagOwnerNamespace,
				ModelName:           flagModel,
				SystemPrompt:        flagSystemPrompt,
				VerificationCommand: flagVerifyCmd,
			}
			if strings.TrimSpace(flagCredentialID) != "" {
				trimmed := strings.TrimSpace(flagCredentialID)
				req.CredentialID = &trimmed
			}
			if flagMaxSteps > 0 {
				req.MaxSteps = &flagMaxSteps
			}
			if flagTimeout > 0 {
				req.TimeoutSeconds = &flagTimeout
			}
			if flagVerifyTimeout > 0 {
				req.VerificationTimeoutSeconds = &flagVerifyTimeout
			}
			agent, err := c.CreateAgent(cmd.Context(), req)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Created agent %s (Name: %s, Harness: %s, Model: %s)\n",
				agent.ID, agent.Name, agent.HarnessID, agent.ModelName)
			return err
		},
	}

	cmd.Flags().StringVar(&flagID, "id", "", "Optional explicit agent ID")
	cmd.Flags().StringVar(&flagDescription, "description", "", "Agent description")
	cmd.Flags().StringVar(&flagHarness, "harness", "", "Harness ID (required, e.g. codex, claude-code, opencode)")
	cmd.Flags().StringVar(&flagCredentialID, "credential-id", "", "Provider credential ID to bind to this agent")
	cmd.Flags().StringVar(&flagModel, "model", "", "Model identifier (required)")
	cmd.Flags().StringVar(&flagOwnerKind, "owner-kind", "", "Owner kind (user, namespace, or platform)")
	cmd.Flags().StringVar(&flagOwnerNamespace, "owner-namespace", "", "Owner namespace")
	cmd.Flags().StringVar(&flagSystemPrompt, "system-prompt", "", "System prompt")
	cmd.Flags().StringVar(&flagVerifyCmd, "verify", "", "Post-execution verification command")
	cmd.Flags().IntVar(&flagMaxSteps, "max-steps", 0, "Maximum agent steps")
	cmd.Flags().IntVar(&flagTimeout, "timeout", 0, "Execution timeout in seconds")
	cmd.Flags().IntVar(&flagVerifyTimeout, "verify-timeout", 0, "Verification timeout in seconds")

	return cmd
}

func newCreateSecretCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	options := &secretSetOptions{}

	cmd := &cobra.Command{
		Use:   "secret <service>",
		Short: "Store a credential for a supported service",
		Long: `Create secret stores an encrypted provider API key or Git token.

Supported services:
  openai, anthropic, github`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSecretSet(cmd, args[0], options, opt)
		},
	}

	cmd.Flags().StringVar(&options.name, "name", "",
		"Credential name (required for provider credentials, e.g. primary, xai)")
	cmd.Flags().StringVar(&options.repository, "repo", "", "GitHub HTTPS repository URL for GitHub credentials")
	cmd.Flags().StringVar(&options.baseURL, "url", "", "Custom provider base URL")
	cmd.Flags().StringVar(&options.baseURL, "base-url", "", "Alias for --url")
	cmd.Flags().StringVar(&options.model, "model", "", "Default model identifier (e.g. gpt-4o, o3-mini)")
	cmd.Flags().StringVar(&options.authType, "auth-type", "", "Authentication type ('bearer' or 'api-key')")
	cmd.Flags().IntVar(&options.rpm, "rpm", 0, "Maximum requests per minute for this provider key")
	cmd.Flags().IntVar(&options.maxConcurrent, "max-concurrent", 0,
		"Maximum concurrent in-flight requests for this provider key")
	cmd.Flags().Int64Var(&options.tpm, "tpm", 0, "Maximum tokens per session/minute for this provider key")

	return cmd
}

func newCreateUserCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var email string
	var namespace string
	var waitTimeout time.Duration

	cmd := &cobra.Command{
		Use:   "user [display-name]",
		Short: "Create a user with a generated personal namespace",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("namespace") {
				return fmt.Errorf("--namespace is not supported; Buddy assigns a personal namespace during provisioning")
			}
			if strings.TrimSpace(email) == "" {
				return fmt.Errorf("--email is required")
			}
			if waitTimeout <= 0 {
				return fmt.Errorf("--wait-timeout must be greater than 0")
			}
			displayName := ""
			if len(args) > 0 {
				displayName = strings.TrimSpace(args[0])
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			operation, err := c.RequestUserProvisioning(cmd.Context(), uuid.NewString(), strings.TrimSpace(email), displayName)
			if err != nil {
				return err
			}
			result, ready, err := waitForUserProvisioning(cmd.Context(), c, operation, waitTimeout)
			if err != nil {
				return err
			}
			if !ready {
				_, err = fmt.Fprintf(cmd.OutOrStdout(),
					"Provisioning operation %s remains %s. Check with: buddy-sbx get provisioning %s\n",
					result.ID, result.Status, result.ID)
				return err
			}
			if result.Status != provisioningStatusReady {
				return fmt.Errorf("user provisioning %s ended in %s (code: %s); inspect with buddy-sbx get provisioning %s",
					result.ID, result.Status, result.FailureCode, result.ID)
			}
			label := result.Email
			if result.DisplayName != "" {
				label = fmt.Sprintf("%s <%s>", result.DisplayName, result.Email)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Created user %s (ID: %s, Namespace: %s, Status: %s)\n",
				label, result.UserID, result.Namespace, provisioningStatusReady)
			return err
		},
	}

	cmd.Flags().StringVar(&email, "email", "", "User email address (required)")
	cmd.Flags().StringVar(&namespace, "namespace", "", "Unsupported: Buddy assigns a personal namespace")
	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", 2*time.Minute, "Maximum time to wait for namespace readiness")

	return cmd
}

func newCreateNamespaceCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var waitTimeout time.Duration

	cmd := &cobra.Command{
		Use:     "namespace <display-name>",
		Aliases: []string{"ns"},
		Short:   "Provision a new namespace owned by your account",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if waitTimeout <= 0 {
				return fmt.Errorf("--wait-timeout must be greater than 0")
			}
			displayName := strings.TrimSpace(args[0])
			if displayName == "" {
				return fmt.Errorf("namespace display name is required")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			op, err := c.CreateNamespace(cmd.Context(), displayName, uuid.NewString())
			if err != nil {
				return err
			}
			deadline := time.Now().Add(waitTimeout)
			for !isTerminalProvisioningStatus(op.Status) && time.Now().Before(deadline) {
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(time.Second):
				}
				op, err = c.GetNamespaceProvisioningStatus(cmd.Context(), op.OperationID)
				if err != nil {
					return err
				}
			}
			if !isTerminalProvisioningStatus(op.Status) {
				_, err = fmt.Fprintf(cmd.OutOrStdout(),
					"Namespace provisioning %s remains %s (Namespace: %s).\n",
					op.OperationID, op.Status, op.Namespace)
				return err
			}
			if op.Status != provisioningStatusReady {
				return fmt.Errorf("namespace provisioning %s ended in %s (code: %s)",
					op.OperationID, op.Status, op.FailureCode)
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Created namespace %s (Display Name: %s, Status: %s)\n",
				op.Namespace, op.DisplayName, provisioningStatusReady)
			return err
		},
	}

	cmd.Flags().DurationVar(&waitTimeout, "wait-timeout", 2*time.Minute, "Maximum time to wait for namespace readiness")

	return cmd
}

func waitForUserProvisioning(ctx context.Context, c interface {
	GetProvisioning(context.Context, string) (*apiv1.ProvisioningOperation, error)
}, initial *apiv1.ProvisioningOperation, timeout time.Duration) (*apiv1.ProvisioningOperation, bool, error) {
	if isTerminalProvisioningStatus(initial.Status) {
		return initial, true, nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	current := initial
	for {
		select {
		case <-ctx.Done():
			return current, false, ctx.Err()
		case <-timer.C:
			return current, false, nil
		case <-ticker.C:
			updated, err := c.GetProvisioning(ctx, initial.ID)
			if err != nil {
				return current, false, err
			}
			current = updated
			if isTerminalProvisioningStatus(current.Status) {
				return current, true, nil
			}
		}
	}
}

func isTerminalProvisioningStatus(status string) bool {
	return status == provisioningStatusReady || status == provisioningStatusConflict ||
		status == provisioningStatusRepairRequired || status == provisioningStatusCancelled
}

func newCreateTokenCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	return &cobra.Command{
		Use:   "token <user-id>",
		Short: "Issue a new login token for a user",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			token, err := c.IssueUserToken(context.Background(), args[0])
			if err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(),
				"Issued token for user %s.\nSave the token now; it is shown only once:\n\n%s\n\nToken ID: %s\nExpires:  %s\n",
				args[0], token.Token, token.ID, token.ExpiresAt.Local().Format("2006-01-02 15:04:05 MST"))
			return nil
		},
	}
}

func newCreateInvitationCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var email string
	var role string
	cmd := &cobra.Command{
		Use:     "invitation",
		Aliases: []string{"invite"},
		Short:   "Invite a user by email to join the active namespace",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			if strings.TrimSpace(c.Namespace()) == "" {
				return fmt.Errorf("namespace is required (pass --namespace or set a context namespace)")
			}
			resp, err := c.CreateNamespaceInvitation(cmd.Context(), c.Namespace(), email, role)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Invitation %s created for %s (%s)\nToken: %s\n",
				resp.Invitation.ID, resp.Invitation.InvitedEmail, resp.Invitation.Role, resp.Token)
			return err
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "Email address to invite (required)")
	cmd.Flags().StringVar(&role, "role", "member", "Namespace role for the invited user (member or admin)")
	_ = cmd.MarkFlagRequired("email")
	return cmd
}

func newCreateMembershipCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	return &cobra.Command{
		Use:   "membership <invitation-token>",
		Short: "Accept a namespace invitation token",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			membership, err := c.AcceptNamespaceInvitation(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Joined namespace %s as %s\n", membership.Namespace, membership.Role)
			return err
		},
	}
}
