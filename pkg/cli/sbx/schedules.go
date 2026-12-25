package sbx

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

func newCreateScheduleCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagCron              string
		flagTimezone          string
		flagAgent             string
		flagThread            string
		flagWorkspace         string
		flagPrompt            string
		flagConcurrencyPolicy string
		flagStartingDeadline  int
		flagPreWake           int
		flagSuspended         bool
	)

	cmd := &cobra.Command{
		Use:   "schedule <name>",
		Short: "Create a recurring cron schedule",
		Long:  `Create schedule registers a cron-triggered autonomous task schedule.`,
		Example: `  # Create an hourly schedule
  buddy-sbx create schedule hourly-review --cron "0 * * * *" --agent agent-go --prompt "Check open PRs"

  # Create a schedule in a specific timezone with pre-wake lead time
  buddy-sbx create schedule morning-sync --cron "0 9 * * 1-5" --timezone America/New_York \
    --agent agent-go --workspace repo-a --pre-wake 60 --prompt "Summarize overnight alerts"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := strings.TrimSpace(args[0])
			if name == "" {
				return fmt.Errorf("schedule name is required")
			}
			if strings.TrimSpace(flagCron) == "" {
				return fmt.Errorf("--cron is required")
			}
			if strings.TrimSpace(flagAgent) == "" {
				return fmt.Errorf("--agent is required")
			}
			if strings.TrimSpace(flagPrompt) == "" {
				return fmt.Errorf("--prompt is required")
			}

			c, err := opt.GetClient()
			if err != nil {
				return err
			}

			req := &apiv1.CreateScheduleRequest{
				Name:              name,
				CronExpr:          strings.TrimSpace(flagCron),
				Timezone:          strings.TrimSpace(flagTimezone),
				AgentID:           strings.TrimSpace(flagAgent),
				WorkspaceName:     strings.TrimSpace(flagWorkspace),
				Prompt:            flagPrompt,
				ConcurrencyPolicy: strings.TrimSpace(flagConcurrencyPolicy),
			}
			if trimmed := strings.TrimSpace(flagThread); trimmed != "" {
				req.ThreadID = &trimmed
			}
			if cmd.Flags().Changed("starting-deadline") {
				req.StartingDeadlineSeconds = &flagStartingDeadline
			}
			if cmd.Flags().Changed("pre-wake") {
				req.PreWakeSeconds = &flagPreWake
			}
			if cmd.Flags().Changed("suspended") {
				req.Suspended = &flagSuspended
			}

			sched, err := c.CreateSchedule(cmd.Context(), req)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Created schedule %s (Name: %s, Cron: %s, Agent: %s)\n",
				sched.ID, sched.Name, sched.CronExpr, sched.AgentID)
			return err
		},
	}

	cmd.Flags().StringVar(&flagCron, "cron", "", "Cron expression (required)")
	cmd.Flags().StringVar(&flagTimezone, "timezone", "", "IANA timezone (default UTC)")
	cmd.Flags().StringVar(&flagAgent, "agent", "", "Agent ID (required)")
	cmd.Flags().StringVar(&flagThread, "thread", "", "Optional thread ID to reuse across runs")
	cmd.Flags().StringVar(&flagWorkspace, "workspace", "", "Optional workspace name")
	cmd.Flags().StringVar(&flagPrompt, "prompt", "", "Task prompt (required)")
	cmd.Flags().StringVar(&flagConcurrencyPolicy, "concurrency-policy", "", "Concurrency policy (Allow, Forbid, Replace)")
	cmd.Flags().IntVar(&flagStartingDeadline, "starting-deadline", 0, "Starting deadline in seconds")
	cmd.Flags().IntVar(&flagPreWake, "pre-wake", 0, "Pre-wake lead time in seconds (0-600)")
	cmd.Flags().BoolVar(&flagSuspended, "suspended", false, "Create schedule in suspended state")

	return cmd
}

func newSetScheduleCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var flagSuspend bool

	cmd := &cobra.Command{
		Use:   "schedule <id-or-name>",
		Short: "Update a schedule's suspended state",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("suspend") {
				return fmt.Errorf("must specify --suspend=true or --suspend=false")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			target := strings.TrimSpace(args[0])
			id, err := resolveScheduleID(cmd.Context(), c, target)
			if err != nil {
				return err
			}
			updated, err := c.UpdateSchedule(cmd.Context(), id, &apiv1.UpdateScheduleRequest{
				Suspended: &flagSuspend,
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Updated schedule %s (Name: %s, Suspended: %t)\n",
				updated.ID, updated.Name, updated.Suspended)
			return err
		},
	}

	cmd.Flags().BoolVar(&flagSuspend, "suspend", false, "Suspend (true) or resume (false) the schedule")
	return cmd
}

func resolveScheduleID(ctx context.Context, c *client.Client, idOrName string) (string, error) {
	if _, err := c.GetSchedule(ctx, idOrName); err == nil {
		return idOrName, nil
	}
	listResp, err := c.ListSchedules(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range listResp.Schedules {
		if s.ID == idOrName || s.Name == idOrName {
			return s.ID, nil
		}
	}
	return idOrName, nil
}

func runGetSchedules(cmd *cobra.Command, c *client.Client, idOrName, output string) error {
	isWide := output == outputWide
	if idOrName != "" {
		s, err := c.GetSchedule(cmd.Context(), idOrName)
		if err != nil {
			listResp, listErr := c.ListSchedules(cmd.Context())
			if listErr != nil {
				return err
			}
			for i := range listResp.Schedules {
				if listResp.Schedules[i].Name == idOrName {
					found := listResp.Schedules[i]
					s = &found
					err = nil
					break
				}
			}
			if err != nil {
				return err
			}
		}
		if output == outputJSON {
			data, err := json.MarshalIndent(s, "", "  ")
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return err
		}
		if output == outputYAML {
			data, err := marshalManifestsYAML([]any{scheduleToManifest(*s)})
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
		printScheduleHeader(w, isWide)
		formatScheduleRow(w, *s, isWide)
		return w.Flush()
	}

	resp, err := c.ListSchedules(cmd.Context())
	if err != nil {
		return err
	}
	items := resp.Schedules
	if output == outputJSON {
		data, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if output == outputYAML {
		docs := make([]any, 0, len(items))
		for _, s := range items {
			docs = append(docs, scheduleToManifest(s))
		}
		data, err := marshalManifestsYAML(docs)
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(data)
		return err
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No schedules found.")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	printScheduleHeader(w, isWide)
	for _, s := range items {
		formatScheduleRow(w, s, isWide)
	}
	return w.Flush()
}

func printScheduleHeader(w *tabwriter.Writer, isWide bool) {
	if isWide {
		_, _ = fmt.Fprintln(w, "SCHEDULE ID\tNAME\tCRON\tTIMEZONE\tAGENT\tPOLICY\tPRE-WAKE\tSUSPENDED\tNEXT RUN")
		return
	}
	_, _ = fmt.Fprintln(w, "SCHEDULE ID\tNAME\tCRON\tTIMEZONE\tAGENT\tSUSPENDED\tNEXT RUN")
}

func formatScheduleRow(w *tabwriter.Writer, s apiv1.ScheduleResponse, isWide bool) {
	nextRun := "-"
	if !s.NextRunAt.IsZero() {
		nextRun = s.NextRunAt.Format(time.RFC3339)
	}
	if isWide {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%ds\t%t\t%s\n",
			s.ID, s.Name, s.CronExpr, emptyDash(s.Timezone), s.AgentID,
			emptyDash(s.ConcurrencyPolicy), s.PreWakeSeconds, s.Suspended, nextRun)
		return
	}
	_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%t\t%s\n",
		s.ID, s.Name, s.CronExpr, emptyDash(s.Timezone), s.AgentID, s.Suspended, nextRun)
}

func runDeleteSchedules(cmd *cobra.Command, c *client.Client, names []string) error {
	ctx := cmd.Context()
	var hasErrors bool

	for _, target := range names {
		err := c.DeleteSchedule(ctx, target)
		if err != nil {
			if listResp, listErr := c.ListSchedules(ctx); listErr == nil {
				for _, s := range listResp.Schedules {
					if s.Name == target {
						err = c.DeleteSchedule(ctx, s.ID)
						break
					}
				}
			}
		}
		if err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error deleting schedule %q: %v\n", target, err)
			hasErrors = true
		} else {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "schedule %q deleted\n", target)
		}
	}

	if hasErrors {
		return fmt.Errorf("one or more schedule deletions failed")
	}
	return nil
}
