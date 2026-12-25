package sbx

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

func newGetCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagSandbox   string
		flagUser      string
		flagWorkspace string
		flagTask      string
		flagOutput    string
		flagDiff      bool
	)

	cmd := &cobra.Command{
		Use:   "get <resource> [name]",
		Short: "Display one or many resources",
		Long: `Get displays resources in a tabular or JSON format.

Supported resource types:
  - sandboxes  (aliases: sandbox, sbx)
  - sessions   (aliases: session, sess)
  - secrets    (aliases: secret)
  - users      (aliases: user)
  - tasks      (aliases: task)
  - executions (aliases: execution, execs)
  - agents     (aliases: agent)
  - schedules  (aliases: schedule)
  - namespaces (aliases: namespace, ns)
  - members    (aliases: member)
  - audit            (namespace audit events)
  - provisioning     (administrator user operation)
  - settings         (alias: setting; administrator runtime platform settings)
  - namespace-policy (aliases: namespace-policies, ns-policy, nspolicy; administrator namespace quota policy)`,
		Example: `  # List all sandboxes
  buddy-sbx get sandboxes

  # List sandboxes in short form
  buddy-sbx get sbx

  # List sandboxes with wide details
  buddy-sbx get sbx -o wide

  # Get a specific sandbox
  buddy-sbx get sbx my-box

  # List sandboxes belonging to a specific user
  buddy-sbx get sbx --user usr_alice

  # List sessions inside a sandbox
  buddy-sbx get sessions -s my-box

  # List credential secrets
  buddy-sbx get secrets

  # List tasks
  buddy-sbx get tasks

  # Get a specific task
  buddy-sbx get task task_01jfa3

  # Check a personal namespace operation
  buddy-sbx get provisioning op_01jfa3

  # Get runtime platform settings (admin only)
  buddy-sbx get settings

  # Get effective quota policy and usage for a managed namespace (admin only)
  buddy-sbx get namespace-policy buddy-alice

  # List executions for a task
  buddy-sbx get executions --task task_01jfa3

  # List agents
  buddy-sbx get agents`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			defer func() {
				flagSandbox = ""
				flagUser = ""
				flagWorkspace = ""
				flagTask = ""
				flagOutput = ""
			}()

			resourceType := strings.ToLower(args[0])
			var resourceName string
			if len(args) == 2 {
				resourceName = args[1]
			}

			c, err := opt.GetClient()
			if err != nil {
				return err
			}

			switch resourceType {
			case resourceSandboxes, resourceSandbox, resourceSbx:
				return runGetSandboxes(cmd, c, resourceName, flagUser, flagOutput)
			case resourceSessions, resourceSession, resourceSess:
				var sbxID, sessID string
				if slashIdx := strings.IndexByte(resourceName, '/'); slashIdx >= 0 {
					sbxID = resourceName[:slashIdx]
					sessID = resourceName[slashIdx+1:]
				} else {
					sbxID = flagSandbox
					sessID = resourceName
					if sbxID == "" && sessID != "" {
						sbxID = sessID
						sessID = ""
					}
				}
				if sbxID == "" {
					return fmt.Errorf("session resource requires --sandbox or <sandbox-id>")
				}
				return runGetSessions(cmd, c, sbxID, sessID, flagOutput)
			case "provisioning":
				if resourceName == "" {
					return fmt.Errorf("provisioning operation ID is required")
				}
				operation, err := c.GetProvisioning(cmd.Context(), resourceName)
				if err != nil {
					return err
				}
				if flagOutput == outputJSON {
					return json.NewEncoder(cmd.OutOrStdout()).Encode(operation)
				}
				_, err = fmt.Fprintf(cmd.OutOrStdout(),
					"OPERATION ID  USER ID  NAMESPACE  STATUS  STAGE  FAILURE CODE\n%s  %s  %s  %s  %s  %s\n",
					operation.ID, operation.UserID, operation.Namespace, operation.Status, operation.Stage, operation.FailureCode)
				return err
			case resourceSecrets, resourceSecret:
				return runGetSecrets(cmd, c, resourceName, flagOutput)
			case resourceUsers, resourceUser:
				return runGetUsers(cmd, c, resourceName, flagOutput)
			case resourceTasks, resourceTask:
				return runGetTasks(cmd, c, resourceName, flagWorkspace, flagOutput, flagDiff)
			case resourceExecutions, resourceExecution, resourceExecs:
				return runGetExecutions(cmd, c, flagTask, resourceName, flagOutput)
			case resourceAgents, resourceAgent:
				return runGetAgents(cmd, c, resourceName, flagOutput)
			case resourceSchedules, resourceSchedule:
				return runGetSchedules(cmd, c, resourceName, flagOutput)
			case "skills", "skill":
				return runGetSkills(cmd, c, resourceName, flagOutput)
			case resourceThreads, resourceThread:
				return runGetThreads(cmd, c, resourceName, flagWorkspace, flagOutput)
			case "agent-memories", "agent-memory":
				return runGetAgentMemories(cmd, c, resourceName, flagWorkspace, flagOutput)
			case "namespaces", "namespace", "ns":
				return runGetNamespaces(cmd, c, resourceName, flagOutput)
			case "members", "member":
				return runGetMembers(cmd, c, resourceName, flagOutput)
			case "audit":
				return runGetAudit(cmd, c, resourceName, flagOutput)
			case resourceSettings, resourceSetting:
				return runGetSettings(cmd, c, resourceName, flagOutput)
			case resourceNamespacePolicy, resourceNamespacePolicies, resourceNSPolicy, resourceNSPolicyCompact:
				return runGetNamespacePolicy(cmd, c, resourceName, flagOutput)
			default:
				return fmt.Errorf("unknown resource type %q; choose from: sandboxes (sbx), sessions (sess), "+
					"secrets, users, tasks, executions, agents, schedules, namespaces (ns), members, audit, "+
					"provisioning, settings, namespace-policy", args[0])
			}
		},
	}

	cmd.Flags().StringVarP(&flagSandbox, "sandbox", "s", "", "Target sandbox for child resources (sessions)")
	cmd.Flags().StringVarP(&flagUser, "user", "u", "", "Filter sandboxes by user ID (admin only)")
	cmd.Flags().StringVarP(&flagWorkspace, "workspace", "w", "", "Filter tasks by workspace name")
	cmd.Flags().StringVarP(&flagTask, "task", "t", "", "Filter executions by task ID")
	cmd.Flags().StringVarP(&flagOutput, "output", "o", "", "Output format (json or wide)")
	cmd.Flags().BoolVar(&flagDiff, "diff", false, "Display the unified git diff produced by the task's execution")

	return cmd
}

func runGetUserSandboxes(cmd *cobra.Command, c *client.Client, name, user, output string) error {
	sandboxes, err := c.ListUserSandboxes(cmd.Context(), user)
	if err != nil {
		return err
	}
	if name != "" {
		var filtered []apiv1.SandboxResponse
		for _, s := range sandboxes {
			if s.Name == name {
				filtered = append(filtered, s)
			}
		}
		if len(filtered) == 0 {
			return fmt.Errorf("sandbox %q not found", name)
		}
		sandboxes = filtered
	}
	if output == outputJSON {
		data, err := json.MarshalIndent(sandboxes, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if len(sandboxes) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No active sandboxes found.")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "NAME\tPHASE\tIMAGE\tNAMESPACE\tAGE"); err != nil {
		return err
	}
	now := time.Now()
	for _, s := range sandboxes {
		age := now.Sub(s.CreatedAt).Round(time.Second).String()
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
			s.Name, s.Phase, s.Image, s.Namespace, age); err != nil {
			return err
		}
	}
	return w.Flush()
}

func runGetSandboxes(cmd *cobra.Command, c *client.Client, name, user, output string) error {
	if user != "" {
		return runGetUserSandboxes(cmd, c, name, user, output)
	}

	ctx := cmd.Context()

	resp, err := c.ListSandboxes(ctx)
	if err != nil {
		return err
	}

	items := resp.Items
	if name != "" {
		var matched []apiv1.SandboxResponse
		for _, sbx := range items {
			if sbx.Name == name {
				matched = append(matched, sbx)
			}
		}
		if len(matched) == 0 {
			return fmt.Errorf("sandbox %q not found", name)
		}
		items = matched
	}

	if output == outputJSON {
		data, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}

	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No active sandboxes found.")
		return err
	}

	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	isWide := output == outputWide
	if isWide {
		_, _ = fmt.Fprintln(w, "NAME\tIMAGE\tPHASE\tAGE\tNETWORK\tPOD IP\tNAMESPACE\tMCP\tLABELS")
	} else {
		_, _ = fmt.Fprintln(w, "NAME\tIMAGE\tPHASE\tAGE\tNETWORK\tMCP\tLABELS")
	}

	now := time.Now()
	for _, sbx := range items {
		age := now.Sub(sbx.CreatedAt).Round(time.Second).String()
		netStr := "Web"
		if sbx.Network != nil {
			if len(sbx.Network.AllowedDomains) > 0 {
				netStr = fmt.Sprintf("Allowlist (%d)", len(sbx.Network.AllowedDomains))
			} else if !sbx.Network.AllowInternetWeb {
				netStr = "Isolated"
			}
		}
		var mcpParts []string
		for _, s := range sbx.MCPServers {
			mcpParts = append(mcpParts, fmt.Sprintf("%s:%d", s.Name, s.Port))
		}
		mcpStr := strings.Join(mcpParts, ",")
		if mcpStr == "" {
			mcpStr = "-"
		}
		var labelParts []string
		for k, v := range sbx.Labels {
			labelParts = append(labelParts, fmt.Sprintf("%s=%s", k, v))
		}
		labelStr := strings.Join(labelParts, ",")
		if labelStr == "" {
			labelStr = "-"
		}

		if isWide {
			podIP := sbx.PodIP
			if podIP == "" {
				podIP = "-"
			}
			ns := sbx.Namespace
			if ns == "" {
				ns = "-"
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				sbx.Name, sbx.Image, sbx.Phase, age, netStr, podIP, ns, mcpStr, labelStr)
		} else {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				sbx.Name, sbx.Image, sbx.Phase, age, netStr, mcpStr, labelStr)
		}
	}
	return w.Flush()
}

func runGetSessions(cmd *cobra.Command, c *client.Client, sandboxID, sessionID, output string) error {
	resp, err := c.ListSessions(cmd.Context(), sandboxID)
	if err != nil {
		return err
	}

	sessions := resp.Sessions
	if sessionID != "" {
		var matched []apiv1.SessionResponse
		for _, s := range sessions {
			if s.ID == sessionID {
				matched = append(matched, s)
			}
		}
		if len(matched) == 0 {
			return fmt.Errorf("session %q not found in sandbox %q", sessionID, sandboxID)
		}
		sessions = matched
	}

	if output == outputJSON {
		data, err := json.MarshalIndent(sessions, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}

	if len(sessions) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No active or historical sessions found.")
		return err
	}

	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "SESSION ID\tSTATE\tEXIT CODE\tCOMMAND\tCREATED")
	for _, s := range sessions {
		exitCodeStr := "-"
		if s.ExitCode != nil {
			exitCodeStr = fmt.Sprintf("%d", *s.ExitCode)
		}
		cmdStr := strings.Join(s.Command, " ")
		if len(cmdStr) > 40 {
			cmdStr = cmdStr[:37] + "..."
		}
		createdStr := s.CreatedAt.Format(time.RFC3339)
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.ID, s.State, exitCodeStr, cmdStr, createdStr)
	}
	return w.Flush()
}

func runGetSecrets(cmd *cobra.Command, c *client.Client, name, output string) error {
	items, err := c.ListCredentials(cmd.Context())
	if err != nil {
		return err
	}

	if name != "" {
		var matched []apiv1.CredentialMetadata
		for _, item := range items {
			qualified := item.Service
			if item.Name != "" {
				qualified += "/" + item.Name
			}
			if item.ID == name ||
				strings.EqualFold(item.Service, name) ||
				(item.Name != "" && strings.EqualFold(item.Name, name)) ||
				strings.EqualFold(qualified, name) {
				matched = append(matched, item)
			}
		}
		if len(matched) == 0 {
			return fmt.Errorf("secret %q not found", name)
		}
		items = matched
	}

	if output == outputJSON {
		data, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}

	if output == outputWide {
		return renderSecretsTable(cmd.OutOrStdout(), items, true)
	}
	return renderSecretsTable(cmd.OutOrStdout(), items, false)
}

func nonEmptyOrDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

func renderSecretsTable(out io.Writer, items []apiv1.CredentialMetadata, wide bool) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	header := "ID\tSERVICE\tNAME\tSCOPE\tSANDBOX\tREPOSITORY\tBASE_URL\tMODEL\tUPDATED"
	if wide {
		header = "ID\tSERVICE\tNAME\tSCOPE\tSANDBOX\tREPOSITORY\tBASE_URL\tMODEL\tRPM\tCONCURRENCY\tTPM\tUPDATED"
	}
	if _, err := fmt.Fprintln(w, header); err != nil {
		return err
	}
	for _, item := range items {
		updated := item.UpdatedAt.Local().Format("2006-01-02 15:04:05 MST")
		id := nonEmptyOrDash(item.ID)
		credName := nonEmptyOrDash(item.Name)
		bURL := nonEmptyOrDash(item.BaseURL)
		model := nonEmptyOrDash(item.DefaultModel)
		repo := nonEmptyOrDash(item.Repository)
		if !wide {
			if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				id, item.Service, credName, item.Scope, item.SandboxName, repo, bURL, model, updated); err != nil {
				return err
			}
			continue
		}
		rpm := "-"
		if item.RequestsPerMinute > 0 {
			rpm = strconv.Itoa(item.RequestsPerMinute)
		}
		conc := "-"
		if item.MaxConcurrent > 0 {
			conc = strconv.Itoa(item.MaxConcurrent)
		}
		tpm := "-"
		if item.TokensPerMinute > 0 {
			tpm = strconv.FormatInt(item.TokensPerMinute, 10)
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			id, item.Service, credName, item.Scope, item.SandboxName, repo, bURL, model, rpm, conc, tpm, updated); err != nil {
			return err
		}
	}
	return w.Flush()
}

func runGetUsers(cmd *cobra.Command, c *client.Client, name, output string) error {
	users, err := c.ListUsers(cmd.Context())
	if err != nil {
		return err
	}

	if name != "" {
		var matched []apiv1.User
		for _, u := range users {
			if u.ID == name || strings.EqualFold(u.DisplayName, name) {
				matched = append(matched, u)
			}
		}
		if len(matched) == 0 {
			return fmt.Errorf("user %q not found", name)
		}
		users = matched
	}

	if output == outputJSON {
		data, err := json.MarshalIndent(users, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}

	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "ID\tDISPLAY NAME\tNAMESPACE\tROLE\tSTATUS\tMAX NAMESPACES\tCREATED"); err != nil {
		return err
	}
	for _, u := range users {
		status := "active"
		if u.Disabled {
			status = "disabled"
		}
		maxNS := fmt.Sprintf("%d/%d", u.OwnedNamespaces, u.EffectiveMaxOwnedNamespaces)
		if u.MaxOwnedNamespaces != nil {
			maxNS = fmt.Sprintf("%d/%d (override)", u.OwnedNamespaces, u.EffectiveMaxOwnedNamespaces)
		}
		created := u.Created.Local().Format("2006-01-02 15:04:05 MST")
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			u.ID, u.DisplayName, u.Namespace, u.Role, status, maxNS, created); err != nil {
			return err
		}
	}
	return w.Flush()
}

func runGetTaskDiff(cmd *cobra.Command, c *client.Client, taskID string) error {
	if taskID == "" {
		return fmt.Errorf("--diff requires a specific task ID: buddy-sbx get task <id> --diff")
	}
	t, err := c.GetTask(cmd.Context(), taskID)
	if err != nil {
		return err
	}
	if t.ActiveExecutionID == nil || *t.ActiveExecutionID == "" {
		return fmt.Errorf("no active execution for task %s", taskID)
	}
	exec, err := c.GetExecution(cmd.Context(), *t.ActiveExecutionID)
	if err != nil {
		return err
	}
	if exec.Diff != nil && *exec.Diff != "" {
		_, err = fmt.Fprint(cmd.OutOrStdout(), *exec.Diff)
		if !strings.HasSuffix(*exec.Diff, "\n") {
			_, _ = fmt.Fprintln(cmd.OutOrStdout())
		}
		return err
	}
	_, err = fmt.Fprintf(cmd.OutOrStdout(), "No diff available for execution %s (status: %s)\n", exec.ID, exec.Status)
	return err
}

func runGetTasks(cmd *cobra.Command, c *client.Client, taskID, workspace, output string, diff bool) error {
	if diff {
		return runGetTaskDiff(cmd, c, taskID)
	}

	if taskID != "" {
		t, err := c.GetTask(cmd.Context(), taskID)
		if err != nil {
			return err
		}
		if output == outputJSON {
			data, err := json.MarshalIndent(t, "", "  ")
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return err
		}
		return printTasksTable(cmd.OutOrStdout(), []apiv1.TaskResponse{*t}, output == outputWide)
	}

	resp, err := c.ListTasks(cmd.Context(), "", workspace, "")
	if err != nil {
		return err
	}
	tasks := resp.Tasks
	if output == outputJSON {
		data, err := json.MarshalIndent(tasks, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if len(tasks) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No tasks found.")
		return err
	}
	return printTasksTable(cmd.OutOrStdout(), tasks, output == outputWide)
}

func formatTaskBudgetMetric[T ~int | ~int64](used T, limit *T) string {
	if limit != nil {
		return fmt.Sprintf("%d/%d", used, *limit)
	}
	return fmt.Sprintf("%d", used)
}

func formatTaskCost(usedCents float64, limitCents *int64) string {
	if limitCents != nil {
		return fmt.Sprintf("$%.2f/$%.2f", usedCents/100.0, float64(*limitCents)/100.0)
	}
	return fmt.Sprintf("$%.2f", usedCents/100.0)
}

func printTasksTable(out io.Writer, tasks []apiv1.TaskResponse, isWide bool) error {
	w := tabwriter.NewWriter(out, 0, 8, 2, ' ', 0)
	if isWide {
		_, _ = fmt.Fprintln(w, "TASK ID\tSTATUS\tWORKSPACE\tPROMPT\tTOKENS\tCOST\tTURNS\t"+
			"ACTIVE EXECUTION\tAGENT\tNAMESPACE\tCREATED")
	} else {
		_, _ = fmt.Fprintln(w, "TASK ID\tSTATUS\tWORKSPACE\tPROMPT\tACTIVE EXECUTION\tCREATED")
	}
	for _, t := range tasks {
		promptStr := t.Prompt
		if len(promptStr) > 40 {
			promptStr = promptStr[:37] + "..."
		}
		activeExec := "-"
		if t.ActiveExecutionID != nil && *t.ActiveExecutionID != "" {
			activeExec = *t.ActiveExecutionID
		}
		createdStr := t.CreatedAt.Local().Format("2006-01-02 15:04:05")
		if isWide {
			agentStr := "-"
			if t.AgentID != nil && *t.AgentID != "" {
				agentStr = *t.AgentID
			}
			totalTokens := t.UsedInputTokens + t.UsedOutputTokens + t.UsedCachedTokens
			tokensStr := formatTaskBudgetMetric(totalTokens, t.MaxTotalTokens)
			costStr := formatTaskCost(t.UsedCostCents, t.MaxCostCents)
			turnsStr := formatTaskBudgetMetric(t.UsedTurns, t.MaxTurns)
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				t.ID, t.Status, t.WorkspaceName, promptStr, tokensStr, costStr, turnsStr,
				activeExec, agentStr, t.Namespace, createdStr)
		} else {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
				t.ID, t.Status, t.WorkspaceName, promptStr, activeExec, createdStr)
		}
	}
	return w.Flush()
}

func runGetExecutions(cmd *cobra.Command, c *client.Client, taskID, executionID, output string) error {
	isWide := output == outputWide
	if executionID != "" {
		e, err := c.GetExecution(cmd.Context(), executionID)
		if err != nil {
			return err
		}
		if output == outputJSON {
			data, err := json.MarshalIndent(e, "", "  ")
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return err
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
		if isWide {
			_, _ = fmt.Fprintln(w, "EXECUTION ID\tTASK ID\tATTEMPT\tSTATUS\tWORKSPACE\tEXIT CODE\tVERIFIED\tRUNNER\tCREATED")
		} else {
			_, _ = fmt.Fprintln(w, "EXECUTION ID\tTASK ID\tATTEMPT\tSTATUS\tEXIT CODE\tVERIFIED\tCREATED")
		}
		exitStr := "-"
		if e.ExitCode != nil {
			exitStr = fmt.Sprintf("%d", *e.ExitCode)
		}
		verifiedStr := "-"
		if e.VerificationPassed != nil {
			verifiedStr = strconv.FormatBool(*e.VerificationPassed)
		}
		createdStr := e.CreatedAt.Local().Format("2006-01-02 15:04:05")
		if isWide {
			runner := "-"
			if e.SandboxName != nil && *e.SandboxName != "" {
				runner = *e.SandboxName
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n",
				e.ID, e.TaskID, e.AttemptNumber, e.Status, e.WorkspaceName, exitStr, verifiedStr, runner, createdStr)
		} else {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\t%s\n",
				e.ID, e.TaskID, e.AttemptNumber, e.Status, exitStr, verifiedStr, createdStr)
		}
		return w.Flush()
	}

	if taskID == "" {
		return fmt.Errorf("executions resource requires --task <task-id> or <execution-id>")
	}

	resp, err := c.ListExecutions(cmd.Context(), taskID)
	if err != nil {
		return err
	}
	execs := resp.Executions
	if output == outputJSON {
		data, err := json.MarshalIndent(execs, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if len(execs) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No executions found for task.")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	if isWide {
		_, _ = fmt.Fprintln(w, "EXECUTION ID\tTASK ID\tATTEMPT\tSTATUS\tWORKSPACE\tEXIT CODE\tVERIFIED\tRUNNER\tCREATED")
	} else {
		_, _ = fmt.Fprintln(w, "EXECUTION ID\tTASK ID\tATTEMPT\tSTATUS\tEXIT CODE\tVERIFIED\tCREATED")
	}
	for _, e := range execs {
		exitStr := "-"
		if e.ExitCode != nil {
			exitStr = fmt.Sprintf("%d", *e.ExitCode)
		}
		verifiedStr := "-"
		if e.VerificationPassed != nil {
			verifiedStr = strconv.FormatBool(*e.VerificationPassed)
		}
		createdStr := e.CreatedAt.Local().Format("2006-01-02 15:04:05")
		if isWide {
			runner := "-"
			if e.SandboxName != nil && *e.SandboxName != "" {
				runner = *e.SandboxName
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n",
				e.ID, e.TaskID, e.AttemptNumber, e.Status, e.WorkspaceName, exitStr, verifiedStr, runner, createdStr)
		} else {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\t%s\t%s\n",
				e.ID, e.TaskID, e.AttemptNumber, e.Status, exitStr, verifiedStr, createdStr)
		}
	}
	return w.Flush()
}

func formatAgentRow(w *tabwriter.Writer, a apiv1.AgentResponse, isWide bool) {
	owner := a.OwnerKind
	if a.OwnerNamespace != "" {
		owner = fmt.Sprintf("%s:%s", a.OwnerKind, a.OwnerNamespace)
	}
	if isWide {
		verifyCmd := "-"
		if a.VerificationCommand != "" {
			verifyCmd = a.VerificationCommand
		}
		timeoutStr := fmt.Sprintf("%ds", a.TimeoutSeconds)
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%t\t%d\t%s\t%s\n",
			a.ID, a.Name, a.HarnessID, a.ModelName, owner, a.Enabled, a.MaxSteps, timeoutStr, verifyCmd)
	} else {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%t\n",
			a.ID, a.Name, a.HarnessID, a.ModelName, owner, a.Enabled)
	}
}

func runGetAgents(cmd *cobra.Command, c *client.Client, agentIDOrName, output string) error {
	isWide := output == outputWide
	if agentIDOrName != "" {
		a, err := c.GetAgent(cmd.Context(), agentIDOrName)
		if err != nil {
			// Fall back to lookup by name so `buddy-sbx get agent <name> -o yaml` works.
			listResp, listErr := c.ListAgents(cmd.Context())
			if listErr != nil {
				return err
			}
			for i := range listResp.Agents {
				if listResp.Agents[i].Name == agentIDOrName {
					found := listResp.Agents[i]
					a = &found
					err = nil
					break
				}
			}
			if err != nil {
				return err
			}
		}
		if output == outputJSON {
			data, err := json.MarshalIndent(a, "", "  ")
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return err
		}
		if output == outputYAML {
			data, err := marshalManifestsYAML([]any{agentToManifest(*a)})
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
		if isWide {
			_, _ = fmt.Fprintln(w, "AGENT ID\tNAME\tHARNESS\tMODEL\tOWNER\tENABLED\tSTEPS\tTIMEOUT\tVERIFY COMMAND")
		} else {
			_, _ = fmt.Fprintln(w, "AGENT ID\tNAME\tHARNESS\tMODEL\tOWNER\tENABLED")
		}
		formatAgentRow(w, *a, isWide)
		return w.Flush()
	}

	resp, err := c.ListAgents(cmd.Context())
	if err != nil {
		return err
	}
	agentList := resp.Agents
	if output == outputJSON {
		data, err := json.MarshalIndent(agentList, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if output == outputYAML {
		docs := make([]any, 0, len(agentList))
		for _, a := range agentList {
			docs = append(docs, agentToManifest(a))
		}
		data, err := marshalManifestsYAML(docs)
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(data)
		return err
	}
	if len(agentList) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No agents found.")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	if isWide {
		_, _ = fmt.Fprintln(w, "AGENT ID\tNAME\tHARNESS\tMODEL\tOWNER\tENABLED\tSTEPS\tTIMEOUT\tVERIFY COMMAND")
	} else {
		_, _ = fmt.Fprintln(w, "AGENT ID\tNAME\tHARNESS\tMODEL\tOWNER\tENABLED")
	}
	for _, a := range agentList {
		formatAgentRow(w, a, isWide)
	}
	return w.Flush()
}

func runGetSkills(cmd *cobra.Command, c *client.Client, name, output string) error {
	if name != "" {
		s, err := c.GetSkill(cmd.Context(), name)
		if err != nil {
			return err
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
			data, err := marshalManifestsYAML([]any{skillToManifest(*s)})
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "NAME\tNAMESPACE\tENABLED\tDESCRIPTION")
		_, _ = fmt.Fprintf(w, "%s\t%s\t%t\t%s\n", s.Name, s.Namespace, s.Enabled, s.Description)
		return w.Flush()
	}

	resp, err := c.ListSkills(cmd.Context())
	if err != nil {
		return err
	}
	if output == outputJSON {
		data, err := json.MarshalIndent(resp.Skills, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if output == outputYAML {
		docs := make([]any, 0, len(resp.Skills))
		for _, s := range resp.Skills {
			docs = append(docs, skillToManifest(s))
		}
		data, err := marshalManifestsYAML(docs)
		if err != nil {
			return err
		}
		_, err = cmd.OutOrStdout().Write(data)
		return err
	}
	if len(resp.Skills) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No skills found.")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "NAME\tNAMESPACE\tENABLED\tDESCRIPTION")
	for _, s := range resp.Skills {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%t\t%s\n", s.Name, s.Namespace, s.Enabled, s.Description)
	}
	return w.Flush()
}

func runGetNamespaces(cmd *cobra.Command, c *client.Client, name, output string) error {
	items, err := c.ListNamespaces(cmd.Context())
	if err != nil {
		return err
	}
	if name != "" {
		for _, item := range items {
			if item.Name == name {
				items = items[:1]
				items[0] = item
				goto render
			}
		}
		return fmt.Errorf("namespace %q not found", name)
	}
render:
	if output == outputJSON {
		data, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No namespaces found.")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	if output == outputWide {
		_, _ = fmt.Fprintln(w, "NAME\tDISPLAY NAME\tROLE\tMEMBERS\tSHARED")
		for _, item := range items {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%v\n",
				item.Name, item.DisplayName, item.Role, item.MemberCount, item.IsShared)
		}
	} else {
		_, _ = fmt.Fprintln(w, "NAME\tDISPLAY NAME\tROLE")
		for _, item := range items {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", item.Name, item.DisplayName, item.Role)
		}
	}
	return w.Flush()
}

func runGetMembers(cmd *cobra.Command, c *client.Client, namespace, output string) error {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = strings.TrimSpace(c.Namespace())
	}
	if ns == "" {
		return fmt.Errorf("namespace is required (pass --namespace, set context namespace, or specify <namespace>)")
	}
	items, err := c.ListNamespaceMembers(cmd.Context(), ns)
	if err != nil {
		return err
	}
	if output == outputJSON {
		data, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No members found.")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "USER ID\tEMAIL\tDISPLAY NAME\tROLE")
	for _, m := range items {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", m.UserID, m.Email, m.DisplayName, m.Role)
	}
	return w.Flush()
}

func runGetAudit(cmd *cobra.Command, c *client.Client, namespace, output string) error {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = strings.TrimSpace(c.Namespace())
	}
	if ns == "" {
		return fmt.Errorf("namespace is required (pass --namespace, set context namespace, or specify <namespace>)")
	}
	resp, err := c.ListNamespaceAudit(cmd.Context(), ns, client.NamespaceAuditListOptions{})
	if err != nil {
		return err
	}
	if output == outputJSON {
		data, err := json.MarshalIndent(resp, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
		return err
	}
	if len(resp.Items) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No audit events found.")
		return err
	}
	w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 8, 2, ' ', 0)
	if output == outputWide {
		_, _ = fmt.Fprintln(w, "EVENT ID\tTIME\tACTOR\tACTION\tOUTCOME\tRESOURCE\tSTATUS")
		for _, item := range resp.Items {
			actor := item.ActorDisplayName
			if actor == "" {
				actor = item.ActorUserID
			}
			res := item.ResourceType
			if item.ResourceID != "" {
				res += "/" + item.ResourceID
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d\n",
				item.EventID, item.OccurredAt.Local().Format(time.RFC3339), actor, item.Action, item.Outcome, res, item.StatusCode)
		}
	} else {
		_, _ = fmt.Fprintln(w, "TIME\tACTOR\tACTION\tOUTCOME\tRESOURCE")
		for _, item := range resp.Items {
			actor := item.ActorDisplayName
			if actor == "" {
				actor = item.ActorUserID
			}
			res := item.ResourceType
			if item.ResourceID != "" {
				res += "/" + item.ResourceID
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
				item.OccurredAt.Local().Format(time.RFC3339), actor, item.Action, item.Outcome, res)
		}
	}
	return w.Flush()
}
