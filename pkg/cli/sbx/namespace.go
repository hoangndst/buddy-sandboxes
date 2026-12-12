package sbx

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func newNamespaceCmd(opts *RootOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "namespace",
		Short: "Manage namespaces, memberships, and invitations",
	}

	cmd.AddCommand(newNamespaceListCmd(opts))
	cmd.AddCommand(newNamespaceRenameCmd(opts))
	cmd.AddCommand(newNamespaceMembersCmd(opts))
	cmd.AddCommand(newNamespaceInviteCmd(opts))
	cmd.AddCommand(newNamespaceAcceptCmd(opts))
	cmd.AddCommand(newNamespaceRoleCmd(opts))
	cmd.AddCommand(newNamespaceRemoveMemberCmd(opts))
	cmd.AddCommand(newNamespaceRevokeInviteCmd(opts))

	return cmd
}

func newNamespaceListCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List namespaces you belong to",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := opts.GetClient()
			if err != nil {
				return err
			}
			items, err := c.ListNamespaces(cmd.Context())
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "NAME\tDISPLAY NAME\tROLE\tDEFAULT")
			for _, item := range items {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%v\n", item.Name, item.DisplayName, item.Role, item.IsDefault)
			}
			return w.Flush()
		},
	}
}

func newNamespaceRenameCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <namespace> <display-name>",
		Short: "Update a namespace display name",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opts.GetClient()
			if err != nil {
				return err
			}
			updated, err := c.UpdateNamespaceDisplayName(cmd.Context(), args[0], args[1])
			if err != nil {
				return err
			}
			fmt.Printf("Namespace %s display name set to %q\n", updated.Name, updated.DisplayName)
			return nil
		},
	}
}

func newNamespaceMembersCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "members <namespace>",
		Short: "List members of a namespace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opts.GetClient()
			if err != nil {
				return err
			}
			items, err := c.ListNamespaceMembers(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "USER ID\tEMAIL\tDISPLAY NAME\tROLE")
			for _, m := range items {
				_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", m.UserID, m.Email, m.DisplayName, m.Role)
			}
			return w.Flush()
		},
	}
}

func newNamespaceInviteCmd(opts *RootOptions) *cobra.Command {
	var email string
	var role string
	cmd := &cobra.Command{
		Use:   "invite <namespace>",
		Short: "Invite a user by email to join a namespace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opts.GetClient()
			if err != nil {
				return err
			}
			resp, err := c.CreateNamespaceInvitation(cmd.Context(), args[0], email, role)
			if err != nil {
				return err
			}
			fmt.Printf("Invitation %s created for %s (%s)\nToken: %s\n",
				resp.Invitation.ID, resp.Invitation.InvitedEmail, resp.Invitation.Role, resp.Token)
			return nil
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "Email address to invite (required)")
	cmd.Flags().StringVar(&role, "role", "member", "Namespace role for the invited user (member or admin)")
	_ = cmd.MarkFlagRequired("email")
	return cmd
}

func newNamespaceAcceptCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "accept <token>",
		Short: "Accept a namespace invitation token",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opts.GetClient()
			if err != nil {
				return err
			}
			membership, err := c.AcceptNamespaceInvitation(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			fmt.Printf("Joined namespace %s as %s\n", membership.Namespace, membership.Role)
			return nil
		},
	}
}

func newNamespaceRoleCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "role <namespace> <user-id> <role>",
		Short: "Update a namespace member role or transfer ownership",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opts.GetClient()
			if err != nil {
				return err
			}
			member, err := c.UpdateNamespaceMemberRole(cmd.Context(), args[0], args[1], args[2])
			if err != nil {
				return err
			}
			fmt.Printf("Updated %s role in %s to %s\n", member.UserID, args[0], member.Role)
			return nil
		},
	}
}

func newNamespaceRemoveMemberCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "remove-member <namespace> <user-id>",
		Short: "Remove a member from a namespace",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opts.GetClient()
			if err != nil {
				return err
			}
			if err := c.RemoveNamespaceMember(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			fmt.Printf("Removed %s from %s\n", args[1], args[0])
			return nil
		},
	}
}

func newNamespaceRevokeInviteCmd(opts *RootOptions) *cobra.Command {
	return &cobra.Command{
		Use:   "revoke-invite <namespace> <invitation-id>",
		Short: "Revoke a pending namespace invitation",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opts.GetClient()
			if err != nil {
				return err
			}
			if err := c.RevokeNamespaceInvitation(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			fmt.Printf("Revoked invitation %s in %s\n", args[1], args[0])
			return nil
		},
	}
}
