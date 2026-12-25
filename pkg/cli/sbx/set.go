package sbx

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func newSetCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	cmd := &cobra.Command{
		Use:   "set <subcommand>",
		Short: "Configure specific features on resources",
		Long: `Set modifies properties of platform resources.

Supported subcommands:
  - role             (update a user's platform role)
  - user             (enable/disable a user account or update their owned-namespace quota)
  - settings         (alias: setting; update runtime platform settings and default tenant quota policy)
  - namespace-policy (aliases: ns-policy, nspolicy; override quota policy values for a managed namespace)
  - secret           (update a stored credential's metadata or API key)
  - namespace        (update a namespace display name)
  - member-role      (update a namespace member role or transfer ownership)
  - schedule         (suspend or resume a schedule)`,
		Example: `  # Update a user's role to admin
  buddy-sbx set role usr_alice admin

  # Update a user's role to standard user
  buddy-sbx set role usr_alice user

  # Disable a user account
  buddy-sbx set user usr_alice --disable

  # Re-enable a user account
  buddy-sbx set user usr_alice --enable

  # Set a per-user owned namespace quota override
  buddy-sbx set user usr_alice --max-owned-namespaces 10

  # Reset a user's quota override back to the global default
  buddy-sbx set user usr_alice --reset-quota

  # Update global platform settings and default tenant policy
  buddy-sbx set settings --tenant-limit 50 --pods 40 --apply-to-existing

  # Override quota policy for a managed namespace
  buddy-sbx set namespace-policy buddy-alice --pods 60 --default-cpu-limit 2`,
	}

	cmd.AddCommand(newSetRoleCmd(opt))
	cmd.AddCommand(newSetUserCmd(opt))
	cmd.AddCommand(newSetSettingsCmd(opt))
	cmd.AddCommand(newSetNamespacePolicyCmd(opt))
	cmd.AddCommand(newSetSecretCmd(opt))
	cmd.AddCommand(newSetNamespaceCmd(opt))
	cmd.AddCommand(newSetMemberRoleCmd(opt))
	cmd.AddCommand(newSetThreadCmd(opt))
	cmd.AddCommand(newSetExecutionCmd(opt))
	cmd.AddCommand(newSetAgentMemoryCmd(opt))
	cmd.AddCommand(newSetScheduleCmd(opt))

	return cmd
}

func newSetRoleCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	return &cobra.Command{
		Use:   "role <user-id> <admin|user>",
		Short: "Update a user's role",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			role := strings.ToLower(args[1])
			if role != roleAdmin && role != "user" {
				return fmt.Errorf("invalid role %q; choose admin or user", args[1])
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			if err := c.SetUserRole(context.Background(), args[0], role); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Updated role for user %s to %s\n", args[0], role)
			return err
		},
	}
}

func newSetUserCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagDisable            bool
		flagEnable             bool
		flagMaxOwnedNamespaces int
		flagResetQuota         bool
	)

	cmd := &cobra.Command{
		Use:   "user <user-id>",
		Short: "Enable, disable, or update owned-namespace quota for a user account",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			fs := cmd.Flags()
			hasMaxQuota := fs.Changed("max-owned-namespaces")
			hasStatus := flagDisable || flagEnable
			hasQuota := hasMaxQuota || flagResetQuota

			if !hasStatus && !hasQuota {
				return fmt.Errorf("specify at least one flag: --enable, --disable, --max-owned-namespaces, or --reset-quota")
			}
			if flagDisable && flagEnable {
				return fmt.Errorf("cannot specify both --disable and --enable")
			}
			if hasMaxQuota && flagResetQuota {
				return fmt.Errorf("cannot specify both --max-owned-namespaces and --reset-quota")
			}
			if hasMaxQuota && flagMaxOwnedNamespaces < 0 {
				return fmt.Errorf("--max-owned-namespaces must be non-negative")
			}

			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if hasStatus {
				disabled := flagDisable
				if err := c.SetUserDisabled(ctx, args[0], disabled); err != nil {
					return err
				}
				action := "Enabled"
				if disabled {
					action = "Disabled"
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s user %s\n", action, args[0]); err != nil {
					return err
				}
			}
			if hasQuota {
				var limit *int
				if hasMaxQuota {
					v := flagMaxOwnedNamespaces
					limit = &v
				}
				updated, err := c.SetUserQuota(ctx, args[0], limit)
				if err != nil {
					return err
				}
				if limit == nil {
					_, err = fmt.Fprintf(cmd.OutOrStdout(),
						"Reset quota override for user %s (effective max owned namespaces: %d)\n",
						args[0], updated.EffectiveMaxOwnedNamespaces)
					return err
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(),
					"Updated quota for user %s to %d owned namespaces\n", args[0], *limit)
				return err
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&flagDisable, "disable", false, "Disable the user account")
	cmd.Flags().BoolVar(&flagEnable, "enable", false, "Enable the user account")
	cmd.Flags().IntVar(&flagMaxOwnedNamespaces, "max-owned-namespaces", 0, "Set per-user owned namespace quota override")
	cmd.Flags().BoolVar(&flagResetQuota, "reset-quota", false,
		"Reset per-user owned namespace quota override to global default")
	return cmd
}

func newSetSecretCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		credID        string
		name          string
		baseURL       string
		model         string
		authType      string
		rpm           int
		maxConcurrent int
		tpm           int64
		rotateKey     bool
	)

	cmd := &cobra.Command{
		Use:   "secret",
		Short: "Update or rotate a provider credential by ID",
		Args:  cobra.NoArgs,
		Example: `  # Rename or update the default model on an existing credential
  buddy-sbx set secret --credential-id cred-123 --name prod --model gpt-5

  # Rotate the API key while keeping existing agent and task bindings
  buddy-sbx set secret --credential-id cred-123 --rotate-key`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if strings.TrimSpace(credID) == "" {
				return fmt.Errorf("--credential-id is required")
			}
			var patch apiv1.UpdateCredentialRequest
			changed := false
			if cmd.Flags().Changed("name") {
				if err := credentials.ValidateCredentialName(name); err != nil {
					return err
				}
				v := strings.TrimSpace(name)
				patch.Name = &v
				changed = true
			}
			if cmd.Flags().Changed("url") {
				v := strings.TrimSpace(baseURL)
				patch.BaseURL = &v
				changed = true
			}
			if cmd.Flags().Changed("model") {
				v := strings.TrimSpace(model)
				patch.DefaultModel = &v
				changed = true
			}
			if cmd.Flags().Changed("auth-type") {
				v := strings.TrimSpace(authType)
				patch.AuthType = &v
				changed = true
			}
			if cmd.Flags().Changed("rpm") {
				if rpm < 0 {
					return fmt.Errorf("--rpm cannot be negative")
				}
				patch.RequestsPerMinute = &rpm
				changed = true
			}
			if cmd.Flags().Changed("max-concurrent") {
				if maxConcurrent < 0 {
					return fmt.Errorf("--max-concurrent cannot be negative")
				}
				patch.MaxConcurrent = &maxConcurrent
				changed = true
			}
			if cmd.Flags().Changed("tpm") {
				if tpm < 0 {
					return fmt.Errorf("--tpm cannot be negative")
				}
				patch.TokensPerMinute = &tpm
				changed = true
			}
			if rotateKey {
				key, err := readSecretValue(credentials.ServiceDescriptor{
					DisplayName: "Provider",
					Kind:        credentials.ServiceKindProvider,
				})
				if err != nil {
					return err
				}
				patch.Value = &key
				changed = true
			}
			if !changed {
				return fmt.Errorf("specify at least one field to update or --rotate-key")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			updated, err := c.UpdateCredentialByID(cmd.Context(), credID, patch)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Updated credential %s (%s/%s)\n", updated.ID, updated.Service, updated.Name)
			return err
		},
	}

	cmd.Flags().StringVar(&credID, "credential-id", "", "Credential ID to update")
	cmd.Flags().StringVar(&name, "name", "", "Updated credential name")
	cmd.Flags().StringVar(&baseURL, "url", "", "Updated custom endpoint URL (empty to clear)")
	cmd.Flags().StringVar(&model, "model", "", "Updated default model (empty to clear)")
	cmd.Flags().StringVar(&authType, "auth-type", "", "Updated auth type (empty to clear)")
	cmd.Flags().IntVar(&rpm, "rpm", 0, "Updated requests per minute limit (0 to clear)")
	cmd.Flags().IntVar(&maxConcurrent, "max-concurrent", 0, "Updated max concurrent requests limit (0 to clear)")
	cmd.Flags().Int64Var(&tpm, "tpm", 0, "Updated tokens per minute limit (0 to clear)")
	cmd.Flags().BoolVar(&rotateKey, "rotate-key", false, "Prompt or read stdin to rotate the API key")
	return cmd
}

func newSetNamespaceCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var displayName string
	cmd := &cobra.Command{
		Use:   "namespace [namespace]",
		Short: "Update a namespace display name",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			ns := strings.TrimSpace(c.Namespace())
			if len(args) > 0 {
				ns = strings.TrimSpace(args[0])
			}
			if ns == "" {
				return fmt.Errorf("namespace is required (pass --namespace, set context namespace, or specify <namespace>)")
			}
			updated, err := c.UpdateNamespaceDisplayName(cmd.Context(), ns, displayName)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Namespace %s display name set to %q\n", updated.Name, updated.DisplayName)
			return err
		},
	}
	cmd.Flags().StringVar(&displayName, "display-name", "", "New display name for the namespace (required)")
	_ = cmd.MarkFlagRequired("display-name")
	return cmd
}

func newSetMemberRoleCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	return &cobra.Command{
		Use:   "member-role <user-id> <member|admin|owner>",
		Short: "Update a namespace member role or transfer ownership",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			if strings.TrimSpace(c.Namespace()) == "" {
				return fmt.Errorf("namespace is required (pass --namespace or set a context namespace)")
			}
			member, err := c.UpdateNamespaceMemberRole(cmd.Context(), c.Namespace(), args[0], args[1])
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Updated %s role in %s to %s\n", member.UserID, c.Namespace(), member.Role)
			return err
		},
	}
}
