package sbx

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

func newDeleteCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagSandbox      string
		flagUser         string
		flagRepo         string
		flagName         string
		flagCredentialID string
		flagOutput       string
		flagYes          bool
	)

	cmd := &cobra.Command{
		Use:   "delete <resource> <name...>",
		Short: "Delete resources by resource and name",
		Long: `Delete removes resources from the Kubernetes cluster.

Supported resource types:
  - sandboxes (aliases: sandbox, sbx)
  - sessions  (aliases: session, sess)
  - secrets   (aliases: secret)
  - tokens    (aliases: token)
  - tasks       (aliases: task)
  - agents      (aliases: agent)
  - schedules   (aliases: schedule)
  - namespaces  (aliases: namespace, ns)
  - members     (aliases: member)
  - invitations      (aliases: invitation, invite)
  - account          (aliases: me)
  - namespace-policy (aliases: namespace-policies, ns-policy, nspolicy; reset override to global default)
  - user-quota       (alias: user-quotas; reset user override to global default)`,
		Example: `  # Delete a single sandbox
  buddy-sbx delete sandbox my-box

  # Delete multiple sandboxes
  buddy-sbx delete sbx my-box-1 my-box-2

  # Delete a sandbox belonging to another user (admin only)
  buddy-sbx delete sbx my-box --user usr_alice

  # Delete a detached supervisor session
  buddy-sbx delete session sess-9b9ad3488cc2 -s my-box

  # Delete a session in path format
  buddy-sbx delete sess my-box/sess-9b9ad3488cc2

  # Delete a stored credential secret
  buddy-sbx delete secret openai --name primary

  # Delete a stored credential by ID
  buddy-sbx delete secret --credential-id cred-123

  # Delete a user token
  buddy-sbx delete token tok_abc --user usr_alice

  # Delete an agent
  buddy-sbx delete agent agent-go

  # Delete an owned namespace
  buddy-sbx delete namespace buddy-xyz

  # Delete your own account and solely-owned namespaces
  buddy-sbx delete account --yes

  # Reset a managed namespace's quota policy override to the global default
  buddy-sbx delete namespace-policy buddy-alice

  # Reset a user's owned-namespace quota override to the global default
  buddy-sbx delete user-quota usr_alice`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			defer func() {
				flagSandbox = ""
				flagUser = ""
				flagRepo = ""
				flagName = ""
				flagCredentialID = ""
				flagOutput = ""
				flagYes = false
			}()

			resourceType := strings.ToLower(args[0])
			names := args[1:]

			if resourceType != resourceSecrets && resourceType != resourceSecret &&
				resourceType != "account" && resourceType != "me" && len(names) == 0 {
				return fmt.Errorf("requires at least 1 resource name for %q", args[0])
			}

			c, err := opt.GetClient()
			if err != nil {
				return err
			}

			switch resourceType {
			case resourceSandboxes, resourceSandbox, resourceSbx:
				return runDeleteSandboxes(cmd, c, names, flagUser)

			case resourceSessions, resourceSession, resourceSess:
				return runDeleteSessions(cmd, c, names, flagSandbox)

			case resourceSecrets, resourceSecret:
				return runDeleteSecrets(cmd, c, names, flagSandbox, flagRepo, flagName, flagCredentialID)

			case resourceTokens, resourceToken:
				if flagUser == "" {
					return fmt.Errorf("deleting a token requires --user <user-id>")
				}
				return runDeleteTokens(cmd, c, names, flagUser)

			case resourceTasks, resourceTask:
				return runDeleteTasks(cmd, c, names)

			case resourceAgents, resourceAgent:
				return runDeleteAgents(cmd, c, names)

			case resourceSchedules, resourceSchedule:
				return runDeleteSchedules(cmd, c, names)

			case resourceThreads, resourceThread:
				return runDeleteThreads(cmd, c, names)

			case "agent-memories", "agent-memory":
				return runDeleteAgentMemories(cmd, c, names, "")

			case "namespaces", "namespace", "ns":
				return runDeleteNamespaces(cmd, c, names)

			case "members", "member":
				return runDeleteMembers(cmd, c, names)

			case "invitations", "invitation", "invite":
				return runDeleteInvitations(cmd, c, names)

			case "account", "me":
				return runDeleteAccount(cmd, c, flagYes)

			case resourceNamespacePolicy, resourceNamespacePolicies, resourceNSPolicy, resourceNSPolicyCompact:
				return runDeleteNamespacePolicy(cmd, c, names, flagOutput)

			case resourceUserQuota, resourceUserQuotas:
				return runDeleteUserQuotas(cmd, c, names)

			default:
				return fmt.Errorf("unknown resource type %q; choose from: sandboxes (sbx), sessions (sess), "+
					"secrets, tokens, tasks, agents, schedules, namespaces (ns), members, invitations, "+
					"account, namespace-policy, user-quota", args[0])
			}
		},
	}

	cmd.Flags().StringVarP(&flagSandbox, "sandbox", "s", "", "Target sandbox for child resources (sessions)")
	cmd.Flags().StringVarP(&flagUser, "user", "u", "", "Target user ID (for token revocation or admin sandbox deletion)")
	cmd.Flags().StringVar(&flagRepo, "repo", "", "Repository URL for Git credentials")
	cmd.Flags().StringVar(&flagName, "name", "", "Named credential key (for secrets)")
	cmd.Flags().StringVar(&flagCredentialID, "credential-id", "", "Credential ID to delete (for secrets)")
	cmd.Flags().StringVarP(&flagOutput, "output", "o", "", "Output format (json, for namespace-policy)")
	cmd.Flags().BoolVarP(&flagYes, "yes", "y", false, "Confirm destructive account deletion")

	return cmd
}

func runDeleteSandboxes(cmd *cobra.Command, c *client.Client, names []string, userID string) error {
	ctx := cmd.Context()
	var hasErrors bool

	for _, name := range names {
		var err error
		if userID != "" {
			err = c.DeleteUserSandbox(ctx, userID, name)
		} else {
			err = c.DeleteSandbox(ctx, name)
		}

		if err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error deleting sandbox %q: %v\n", name, err)
			hasErrors = true
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "sandbox %q deleted\n", name)
		}
	}

	if hasErrors {
		return fmt.Errorf("one or more sandbox deletions failed")
	}
	return nil
}

func runDeleteAgents(cmd *cobra.Command, c *client.Client, names []string) error {
	ctx := cmd.Context()
	var hasErrors bool

	for _, id := range names {
		if err := c.DeleteAgent(ctx, id); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error deleting agent %q: %v\n", id, err)
			hasErrors = true
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "agent %q deleted\n", id)
		}
	}

	if hasErrors {
		return fmt.Errorf("one or more agent deletions failed")
	}
	return nil
}

func runDeleteSessions(cmd *cobra.Command, c *client.Client, names []string, sandboxFlag string) error {
	ctx := cmd.Context()
	var hasErrors bool

	for _, target := range names {
		var sbxID, sessID string
		if slashIdx := strings.IndexByte(target, '/'); slashIdx >= 0 {
			sbxID = target[:slashIdx]
			sessID = target[slashIdx+1:]
		} else {
			sessID = target
			sbxID = sandboxFlag
		}

		if sbxID == "" {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(),
				"Error deleting session %q: missing sandbox scope (specify --sandbox or <sandbox>/<session>)\n", sessID)
			hasErrors = true
			continue
		}

		if err := c.DeleteSession(ctx, sbxID, sessID); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error deleting session %q in sandbox %q: %v\n", sessID, sbxID, err)
			hasErrors = true
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "session %q deleted\n", sessID)
		}
	}

	if hasErrors {
		return fmt.Errorf("one or more session deletions failed")
	}
	return nil
}

func runDeleteSecrets(
	cmd *cobra.Command,
	c *client.Client,
	names []string,
	sandbox, repo, credName, credID string,
) error {
	ctx := cmd.Context()
	if strings.TrimSpace(credID) != "" {
		if err := c.DeleteCredentialByID(ctx, credID); err != nil {
			return fmt.Errorf("error deleting secret %q: %w", credID, err)
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "secret %q deleted\n", credID)
		return nil
	}
	if len(names) == 0 {
		return fmt.Errorf("secret service name or --credential-id is required")
	}
	var hasErrors bool

	for _, name := range names {
		service, err := normalizeProvider(name)
		if err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error: %v\n", err)
			hasErrors = true
			continue
		}

		descriptor, _ := credentials.LookupService(service)
		isGitRepository := descriptor.Kind == credentials.ServiceKindGitRepository

		if descriptor.RequiresRepository && repo == "" {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error: %s credentials require --repo\n", descriptor.DisplayName)
			hasErrors = true
			continue
		}
		if !descriptor.RequiresRepository && repo != "" {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error: --repo is not valid for %s credentials\n", descriptor.DisplayName)
			hasErrors = true
			continue
		}
		if isGitRepository && credName != "" {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error: --name is not valid for %s credentials\n", descriptor.DisplayName)
			hasErrors = true
			continue
		}
		if credName != "" {
			if err := credentials.ValidateCredentialName(credName); err != nil {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error: %v\n", err)
				hasErrors = true
				continue
			}
		}
		if sandbox != "" {
			_, _ = fmt.Fprintln(cmd.ErrOrStderr(),
				"Error: --sandbox is not supported for secrets; credentials are namespace-scoped")
			hasErrors = true
			continue
		}

		if isGitRepository {
			err = c.DeleteGitCredential(ctx, repo, "")
		} else {
			err = c.DeleteCredential(ctx, service, "", credName)
		}

		if err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error deleting secret %q: %v\n", name, err)
			hasErrors = true
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "secret %q deleted\n", name)
		}
	}

	if hasErrors {
		return fmt.Errorf("one or more secret deletions failed")
	}
	return nil
}

func runDeleteTokens(cmd *cobra.Command, c *client.Client, tokenIDs []string, userID string) error {
	ctx := cmd.Context()
	var hasErrors bool

	for _, tokenID := range tokenIDs {
		if err := c.RevokeUserToken(ctx, userID, tokenID); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error revoking token %q for user %q: %v\n", tokenID, userID, err)
			hasErrors = true
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "token %q revoked for user %q\n", tokenID, userID)
		}
	}

	if hasErrors {
		return fmt.Errorf("one or more token revocations failed")
	}
	return nil
}

func runDeleteTasks(cmd *cobra.Command, c *client.Client, taskIDs []string) error {
	ctx := cmd.Context()
	var hasErrors bool

	for _, taskID := range taskIDs {
		if err := c.CancelTask(ctx, taskID); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error cancelling task %q: %v\n", taskID, err)
			hasErrors = true
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "task %q cancelled\n", taskID)
		}
	}

	if hasErrors {
		return fmt.Errorf("one or more task cancellations failed")
	}
	return nil
}

func runDeleteNamespaces(cmd *cobra.Command, c *client.Client, names []string) error {
	ctx := cmd.Context()
	var hasErrors bool

	for _, ns := range names {
		if err := c.DeleteNamespace(ctx, ns); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error deleting namespace %q: %v\n", ns, err)
			hasErrors = true
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "namespace %q deleted\n", ns)
		}
	}

	if hasErrors {
		return fmt.Errorf("one or more namespace deletions failed")
	}
	return nil
}

func runDeleteMembers(cmd *cobra.Command, c *client.Client, names []string) error {
	if strings.TrimSpace(c.Namespace()) == "" {
		return fmt.Errorf("namespace is required (pass --namespace or set a context namespace)")
	}
	for _, userID := range names {
		if err := c.RemoveNamespaceMember(cmd.Context(), c.Namespace(), userID); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "member %q removed from %s\n", userID, c.Namespace())
	}
	return nil
}

func runDeleteInvitations(cmd *cobra.Command, c *client.Client, names []string) error {
	if strings.TrimSpace(c.Namespace()) == "" {
		return fmt.Errorf("namespace is required (pass --namespace or set a context namespace)")
	}
	for _, invID := range names {
		if err := c.RevokeNamespaceInvitation(cmd.Context(), c.Namespace(), invID); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "invitation %q revoked from %s\n", invID, c.Namespace())
	}
	return nil
}

func runDeleteAccount(cmd *cobra.Command, c *client.Client, confirmed bool) error {
	if !confirmed {
		return fmt.Errorf("deleting your account requires --yes")
	}
	if err := c.DeleteCurrentUser(cmd.Context()); err != nil {
		return fmt.Errorf("error deleting account: %w", err)
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), "account deleted")
	return nil
}
