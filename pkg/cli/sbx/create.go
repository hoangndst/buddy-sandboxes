package sbx

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func newCreateCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	cmd := &cobra.Command{
		Use:   "create <resource> [args]",
		Short: "Create a resource from flags or standard input",
		Long: `Create provisions new platform resources.

Supported resource types:
  - agent   (register an autonomous agent configuration)
  - task    (create and dispatch an autonomous agent task)
  - secret  (store a provider credential or Git token)
  - user    (create a platform user with a dedicated namespace)
  - token   (issue a login token for a user)`,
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
  buddy-sbx create user "Alice Smith" --namespace ns-alice

  # Issue an authentication token for a user
  buddy-sbx create token usr_alice`,
	}

	cmd.AddCommand(newCreateAgentCmd(opt))
	cmd.AddCommand(newCreateTaskCmd(opt))
	cmd.AddCommand(newCreateSecretCmd(opt))
	cmd.AddCommand(newCreateUserCmd(opt))
	cmd.AddCommand(newCreateTokenCmd(opt))

	return cmd
}

func newCreateTaskCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagWorkspace   string
		flagPrompt      string
		flagAgent       string
		flagBranch      string
		flagMaxAttempts int
		flagMaxTokens   int64
		flagMaxCost     int64
		flagMaxTurns    int
		flagNamespace   string
		flagTestOracle  []string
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
			if strings.TrimSpace(flagAgent) == "" {
				return fmt.Errorf("--agent is required")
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
			if flagNamespace != "" {
				req.Namespace = flagNamespace
			}
			if len(flagTestOracle) > 0 {
				req.TestOracle = flagTestOracle
			}
			task, err := c.CreateTask(cmd.Context(), idempKey, req)
			if err != nil {
				return err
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
	cmd.Flags().StringVarP(&flagAgent, "agent", "a", "", "Agent ID (required)")
	cmd.Flags().StringVarP(&flagPrompt, "prompt", "p", "", "Task instructions for the agent (required)")
	cmd.Flags().StringVarP(&flagBranch, "branch", "b", "", "Target git branch")
	cmd.Flags().IntVar(&flagMaxAttempts, "max-attempts", 1, "Maximum execution attempts")
	cmd.Flags().Int64Var(&flagMaxTokens, "max-tokens", 0, "Maximum total tokens budget (input + output)")
	cmd.Flags().Int64Var(&flagMaxCost, "max-cost", 0, "Maximum cost budget in cents")
	cmd.Flags().IntVar(&flagMaxTurns, "max-turns", 0, "Maximum agent turns budget")
	cmd.Flags().StringVarP(&flagNamespace, "namespace", "n", "", "Kubernetes namespace (defaults to user namespace)")
	cmd.Flags().StringArrayVar(&flagTestOracle, "test-oracle", nil, "Protected test paths or globs (repeatable)")

	return cmd
}

func newCreateAgentCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagID             string
		flagDescription    string
		flagHarness        string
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

	cmd.Flags().StringVar(&options.name, "name", "", "Optional named credential key (e.g. xai)")
	cmd.Flags().StringVar(&options.sandbox, "sandbox", "", "Limit the key to one of your sandboxes")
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
	var namespace string

	cmd := &cobra.Command{
		Use:   "user <display-name>",
		Short: "Create a new user with an assigned namespace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(namespace) == "" {
				return fmt.Errorf("--namespace is required")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			user, err := c.CreateUser(context.Background(), args[0], namespace)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Created user %s (ID: %s, Namespace: %s, Role: %s)\n",
				user.DisplayName, user.ID, user.Namespace, user.Role)
			return err
		},
	}

	cmd.Flags().StringVar(&namespace, "namespace", "", "Target Kubernetes namespace for user sandboxes")
	_ = cmd.MarkFlagRequired("namespace")

	return cmd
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
