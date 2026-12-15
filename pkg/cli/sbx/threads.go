package sbx

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

const (
	resourceThread  = "thread"
	resourceThreads = "threads"
)

func newCreateThreadCmd(opt *RootOptions) *cobra.Command {
	var (
		flagWorkspace string
		flagTitle     string
	)
	cmd := &cobra.Command{
		Use:   "thread <agent-id>",
		Short: "Create a persistent multi-turn agent thread",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			req := &apiv1.CreateThreadRequest{
				AgentID:       strings.TrimSpace(args[0]),
				WorkspaceName: strings.TrimSpace(flagWorkspace),
				Title:         strings.TrimSpace(flagTitle),
			}
			if ns := strings.TrimSpace(opt.Namespace); ns != "" {
				req.Namespace = ns
			}
			th, err := c.CreateThread(cmd.Context(), req)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Created thread %s (agent: %s, workspace: %s)\n",
				th.ID, derefStr(th.AgentID, "-"), emptyDash(th.WorkspaceName))
			return err
		},
	}
	cmd.Flags().StringVarP(&flagWorkspace, "workspace", "w", "", "Optional workspace name to bind to this thread")
	cmd.Flags().StringVar(&flagTitle, "title", "", "Optional thread title")
	return cmd
}

func runGetThreads(cmd *cobra.Command, c *client.Client, id, workspace, output string) error {
	if id != "" {
		res, err := c.GetThread(cmd.Context(), id)
		if err != nil {
			return err
		}
		if output == outputJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(res)
		}
		return printThreadTable(cmd, []apiv1.ThreadResponse{res.Thread})
	}
	res, err := c.ListThreads(cmd.Context(), "", workspace, "", 50, 0)
	if err != nil {
		return err
	}
	if output == outputJSON {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(res)
	}
	return printThreadTable(cmd, res.Threads)
}

func printThreadTable(cmd *cobra.Command, threads []apiv1.ThreadResponse) error {
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tAGENT\tWORKSPACE\tSTATUS\tTITLE\tUPDATED")
	for _, th := range threads {
		agent := derefStr(th.AgentName, derefStr(th.AgentID, "-"))
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			th.ID, agent, emptyDash(th.WorkspaceName), th.Status, emptyDash(th.Title),
			th.UpdatedAt.Format("2006-01-02 15:04:05"))
	}
	return w.Flush()
}

func runDescribeThread(cmd *cobra.Command, c *client.Client, id, output string) error {
	res, err := c.GetThread(cmd.Context(), id)
	if err != nil {
		return err
	}
	if output == outputJSON {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(res)
	}
	th := res.Thread
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "ID:         %s\n", th.ID)
	_, _ = fmt.Fprintf(out, "Namespace:  %s\n", th.Namespace)
	_, _ = fmt.Fprintf(out, "Agent:      %s\n", derefStr(th.AgentName, derefStr(th.AgentID, "-")))
	_, _ = fmt.Fprintf(out, "Workspace:  %s\n", emptyDash(th.WorkspaceName))
	_, _ = fmt.Fprintf(out, "Status:     %s\n", th.Status)
	_, _ = fmt.Fprintf(out, "Title:      %s\n", emptyDash(th.Title))
	_, _ = fmt.Fprintf(out, "Created:    %s\n", th.CreatedAt.Format("2006-01-02 15:04:05"))
	_, _ = fmt.Fprintf(out, "Turns (%d):\n", len(res.Turns))
	for i, turn := range res.Turns {
		_, _ = fmt.Fprintf(out, "  %d. [%s] (%s)\n", i+1, turn.TaskID, turn.Status)
		_, _ = fmt.Fprintf(out, "     Prompt:   %s\n", turn.Prompt)
		if turn.Response != "" {
			_, _ = fmt.Fprintf(out, "     Response: %s\n", turn.Response)
		}
	}
	return nil
}

func newSetThreadCmd(opt *RootOptions) *cobra.Command {
	var (
		flagTitle  string
		flagStatus string
	)
	cmd := &cobra.Command{
		Use:   "thread <thread-id>",
		Short: "Update a thread title or status",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("title") && !cmd.Flags().Changed("status") {
				return fmt.Errorf("specify --title and/or --status")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			req := &apiv1.UpdateThreadRequest{}
			if cmd.Flags().Changed("title") {
				req.Title = &flagTitle
			}
			if cmd.Flags().Changed("status") {
				req.Status = &flagStatus
			}
			updated, err := c.UpdateThread(cmd.Context(), args[0], req)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Updated thread %s (status: %s, title: %s)\n",
				updated.ID, updated.Status, emptyDash(updated.Title))
			return err
		},
	}
	cmd.Flags().StringVar(&flagTitle, "title", "", "New thread title")
	cmd.Flags().StringVar(&flagStatus, "status", "", "New thread status (active or archived)")
	return cmd
}

func runDeleteThreads(cmd *cobra.Command, c *client.Client, ids []string) error {
	for _, id := range ids {
		if err := c.DeleteThread(cmd.Context(), id); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "thread %q deleted\n", id)
	}
	return nil
}

func runGetAgentMemories(cmd *cobra.Command, c *client.Client, agentID, workspace, output string) error {
	if agentID == "" {
		return fmt.Errorf("agent ID is required: buddy-sbx get agent-memories <agent-id>")
	}
	res, err := c.ListAgentMemories(cmd.Context(), agentID, workspace, false)
	if err != nil {
		return err
	}
	if output == outputJSON {
		return json.NewEncoder(cmd.OutOrStdout()).Encode(res)
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "KEY\tWORKSPACE\tUPDATED\tCONTENT")
	for _, m := range res.Memories {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n",
			m.Key, emptyDash(m.WorkspaceName), m.UpdatedAt.Format("2006-01-02 15:04:05"), m.Content)
	}
	return w.Flush()
}

func newSetAgentMemoryCmd(opt *RootOptions) *cobra.Command {
	var (
		flagWorkspace string
		flagContent   string
	)
	cmd := &cobra.Command{
		Use:   "agent-memory <agent-id> <key>",
		Short: "Upsert a persistent Agent Home memory entry",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(flagContent) == "" {
				return fmt.Errorf("--content is required")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			mem, err := c.PutAgentMemory(cmd.Context(), args[0], &apiv1.PutAgentMemoryRequest{
				WorkspaceName: strings.TrimSpace(flagWorkspace),
				Key:           strings.TrimSpace(args[1]),
				Content:       flagContent,
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Saved memory %q for agent %s\n", mem.Key, mem.AgentID)
			return err
		},
	}
	cmd.Flags().StringVarP(&flagWorkspace, "workspace", "w", "", "Optional workspace scope (omit for namespace-global)")
	cmd.Flags().StringVar(&flagContent, "content", "", "Memory content (required)")
	return cmd
}

func runDeleteAgentMemories(cmd *cobra.Command, c *client.Client, args []string, workspace string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: buddy-sbx delete agent-memory <agent-id> <key>")
	}
	if err := c.DeleteAgentMemory(cmd.Context(), args[0], args[1], workspace); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "memory %q deleted for agent %s\n", args[1], args[0])
	return nil
}

func derefStr(ptr *string, fallback string) string {
	if ptr == nil || strings.TrimSpace(*ptr) == "" {
		return fallback
	}
	return *ptr
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}
