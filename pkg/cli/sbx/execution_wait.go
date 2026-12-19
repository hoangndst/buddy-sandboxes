package sbx

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"github.com/hoangndst/buddy-sandboxes/pkg/client"
)

const (
	waitStatusCompleted = "completed"
	waitStatusFailed    = "failed"
	decisionApprove     = "approve"
	decisionDeny        = "deny"
)

var errStreamTerminal = errors.New("stream terminal")

type taskWaitOptions struct {
	autoApprove  bool
	autoDeny     bool
	approveDelay time.Duration
	timeout      time.Duration
	outputJSON   bool
	interactive  bool
	stdin        io.Reader
}

type taskWaitSummary struct {
	ThreadID    string         `json:"threadId,omitempty"`
	TaskID      string         `json:"taskId"`
	ExecutionID string         `json:"executionId"`
	Status      string         `json:"status"`
	Response    string         `json:"response,omitempty"`
	EventCounts map[string]int `json:"eventCounts"`
	DurationMs  int64          `json:"durationMs"`
	Error       string         `json:"error,omitempty"`
}

type waitTracker struct {
	client   *client.Client
	opts     taskWaitOptions
	out      io.Writer
	errOut   io.Writer
	reader   *bufio.Reader
	summary  taskWaitSummary
	msgBuf   strings.Builder
	lastErr  string
	exitCode int
}

func (w *waitTracker) handleEvent(ctx context.Context, ev client.ExecutionEvent) error {
	w.summary.EventCounts[ev.Type]++
	switch ev.Type {
	case "status":
		return w.handleStatus(ev.Data)
	case "reasoning":
		if !w.opts.outputJSON {
			if txt := eventMessageText(ev.Data); txt != "" {
				_, _ = fmt.Fprintf(w.errOut, "%s", txt)
			}
		}
	case "message":
		if txt := eventMessageText(ev.Data); txt != "" {
			w.msgBuf.WriteString(txt)
			if !w.opts.outputJSON {
				_, _ = fmt.Fprint(w.out, txt)
			}
		}
	case "tool_call", "tool_result":
		if !w.opts.outputJSON {
			_, _ = fmt.Fprintf(w.errOut, "[%s] %s\n", ev.Type, string(ev.Data))
		}
	case "error":
		var em map[string]any
		if json.Unmarshal(ev.Data, &em) == nil {
			if m, ok := em["message"].(string); ok && m != "" {
				w.lastErr = m
			}
		}
		if !w.opts.outputJSON {
			_, _ = fmt.Fprintf(w.errOut, "[error] %s\n", string(ev.Data))
		}
	case "input_required":
		return w.handleInputRequired(ctx, ev.Data)
	}
	return nil
}

func (w *waitTracker) handleStatus(raw json.RawMessage) error {
	var st map[string]any
	if json.Unmarshal(raw, &st) != nil {
		return nil
	}
	phase, _ := st["phase"].(string)
	if !w.opts.outputJSON {
		if msg, _ := st["message"].(string); msg != "" {
			_, _ = fmt.Fprintf(w.errOut, "[%s] %s\n", phase, msg)
		} else if phase != "" {
			_, _ = fmt.Fprintf(w.errOut, "[%s]\n", phase)
		}
	}
	switch phase {
	case waitStatusFailed:
		if eStr, ok := st["error"].(string); ok && eStr != "" {
			w.lastErr = eStr
		}
		w.summary.Status = waitStatusFailed
		w.exitCode = 1
		return errStreamTerminal
	case "finished":
		if w.summary.Status == "" {
			w.summary.Status = waitStatusCompleted
		}
		return errStreamTerminal
	}
	return nil
}

func (w *waitTracker) handleInputRequired(ctx context.Context, raw json.RawMessage) error {
	var req map[string]any
	_ = json.Unmarshal(raw, &req)
	reqID := fmt.Sprint(req["request_id"])
	if w.opts.autoApprove || w.opts.autoDeny {
		decision := decisionApprove
		if w.opts.autoDeny {
			decision = decisionDeny
		}
		if w.opts.approveDelay > 0 {
			select {
			case <-time.After(w.opts.approveDelay):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if _, err := w.client.SubmitExecutionInput(ctx, w.summary.ExecutionID, client.ExecutionInputRequest{
			RequestID: reqID,
			Decision:  decision,
		}); err != nil {
			w.lastErr = fmt.Sprintf("submit input: %v", err)
			w.summary.Status = waitStatusFailed
			w.exitCode = 1
			return errStreamTerminal
		}
		return nil
	}
	if w.reader != nil {
		_, _ = fmt.Fprintf(w.errOut, "\n[input_required %s] %s\nApprove? [a]pprove / [d]eny: ", reqID, string(raw))
		line, _ := w.reader.ReadString('\n')
		decision := decisionDeny
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "a") {
			decision = decisionApprove
		}
		if _, err := w.client.SubmitExecutionInput(ctx, w.summary.ExecutionID, client.ExecutionInputRequest{
			RequestID: reqID,
			Decision:  decision,
		}); err != nil {
			_, _ = fmt.Fprintf(w.errOut, "[error] submit input: %v\n", err)
		}
		return nil
	}
	w.summary.Status = "waiting_for_input"
	w.summary.Error = fmt.Sprintf("execution waiting for input (request_id=%s)", reqID)
	w.exitCode = 2
	return errStreamTerminal
}

func waitForExecutionID(ctx context.Context, c *client.Client, taskID string) (string, error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		execs, err := c.ListExecutions(ctx, taskID)
		if err == nil && execs != nil && len(execs.Executions) > 0 {
			return execs.Executions[len(execs.Executions)-1].ID, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}

func eventMessageText(raw json.RawMessage) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	if txt, ok := m["text"].(string); ok && txt != "" {
		return txt
	}
	if content, ok := m["content"].(map[string]any); ok {
		if txt, ok := content["text"].(string); ok && txt != "" {
			return txt
		}
	}
	return ""
}

func waitForTaskExecution(
	ctx context.Context,
	c *client.Client,
	task *apiv1.TaskResponse,
	opts taskWaitOptions,
	out io.Writer,
	errOut io.Writer,
) (int, error) {
	start := time.Now()
	timeout := opts.timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	threadID := ""
	if task.ThreadID != nil {
		threadID = *task.ThreadID
	}
	wt := &waitTracker{
		client: c,
		opts:   opts,
		out:    out,
		errOut: errOut,
		summary: taskWaitSummary{
			ThreadID:    threadID,
			TaskID:      task.ID,
			EventCounts: make(map[string]int),
		},
	}
	if opts.interactive && opts.stdin != nil {
		wt.reader = bufio.NewReader(opts.stdin)
	}

	execID, err := waitForExecutionID(waitCtx, c, task.ID)
	if err != nil {
		wt.summary.Status = "timeout"
		wt.summary.Error = err.Error()
		wt.summary.DurationMs = time.Since(start).Milliseconds()
		writeWaitSummary(out, wt.summary, opts.outputJSON)
		return 2, nil
	}
	wt.summary.ExecutionID = execID

	streamErr := c.StreamExecutionEvents(waitCtx, execID, 0, func(ev client.ExecutionEvent) error {
		return wt.handleEvent(waitCtx, ev)
	})
	if streamErr != nil && !errors.Is(streamErr, errStreamTerminal) {
		switch {
		case errors.Is(streamErr, context.DeadlineExceeded):
			wt.summary.Status = "timeout"
			wt.summary.Error = streamErr.Error()
			wt.exitCode = 2
		case errors.Is(streamErr, context.Canceled):
			wt.summary.Status = "cancelled"
			wt.exitCode = 1
		default:
			wt.summary.Status = waitStatusFailed
			wt.summary.Error = streamErr.Error()
			wt.exitCode = 1
		}
	}

	wt.finalize(c, execID, start)
	return wt.exitCode, nil
}

func (w *waitTracker) finalize(c *client.Client, execID string, start time.Time) {
	if exec, err := c.GetExecution(context.Background(), execID); err == nil && exec != nil {
		if exec.Response != nil && *exec.Response != "" {
			w.summary.Response = *exec.Response
		}
		if w.summary.Status == "" || w.summary.Status == waitStatusCompleted {
			switch exec.Status {
			case apiv1.ExecutionStateFailed:
				w.summary.Status = waitStatusFailed
				w.exitCode = 1
			case apiv1.ExecutionStateSucceeded:
				w.summary.Status = waitStatusCompleted
			}
		}
		if exec.ErrorMessage != nil && *exec.ErrorMessage != "" && w.summary.Error == "" {
			w.summary.Error = *exec.ErrorMessage
		}
	}
	if w.summary.Response == "" {
		w.summary.Response = w.msgBuf.String()
	}
	if w.summary.Error == "" {
		w.summary.Error = w.lastErr
	}
	if w.summary.Status == waitStatusCompleted && strings.TrimSpace(w.summary.Response) == "" {
		w.exitCode = 1
	}
	w.summary.DurationMs = time.Since(start).Milliseconds()
	if !w.opts.outputJSON && w.msgBuf.Len() > 0 {
		_, _ = fmt.Fprintln(w.out)
	}
	writeWaitSummary(w.out, w.summary, w.opts.outputJSON)
}

func writeWaitSummary(out io.Writer, s taskWaitSummary, asJSON bool) {
	if !asJSON {
		return
	}
	data, _ := json.MarshalIndent(s, "", "  ")
	_, _ = fmt.Fprintln(out, string(data))
}

func runAttachThread(
	ctx context.Context,
	c *client.Client,
	threadID string,
	in io.Reader,
	out, errOut io.Writer,
) error {
	_, _ = fmt.Fprintf(errOut, "Attached to thread %s (Ctrl+D to detach, Ctrl+C to cancel active turn)\n", threadID)
	br := bufio.NewReader(in)
	for {
		_, _ = fmt.Fprintf(errOut, "\n> ")
		line, err := br.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) {
				_, _ = fmt.Fprintf(errOut, "\n[Detached from thread %s]\n", threadID)
				return nil
			}
			return err
		}
		prompt := strings.TrimSpace(line)
		if prompt == "" {
			continue
		}
		task, err := c.CreateTask(ctx, uuid.New().String(), &apiv1.CreateTaskRequest{
			ThreadID: threadID,
			Prompt:   prompt,
		})
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "Error: %v\n", err)
			continue
		}
		turnCtx, cancelTurn := context.WithCancel(ctx)
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt)
		go func() {
			select {
			case <-sigCh:
				_ = c.CancelTask(context.Background(), task.ID)
				cancelTurn()
			case <-turnCtx.Done():
			}
		}()
		_, _ = waitForTaskExecution(turnCtx, c, task, taskWaitOptions{
			timeout:     5 * time.Minute,
			interactive: true,
			stdin:       br,
		}, out, errOut)
		signal.Stop(sigCh)
		cancelTurn()
	}
}

func newSetExecutionCmd(opts ...*RootOptions) *cobra.Command {
	opt := resolveOptions(opts)
	var (
		flagRequestID string
		flagDecision  string
		flagMessage   string
	)
	cmd := &cobra.Command{
		Use:   "execution <execution-id>",
		Short: "Submit an input response for a waiting execution",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			execID := strings.TrimSpace(args[0])
			decision := strings.TrimSpace(flagDecision)
			if decision != "" && decision != decisionApprove && decision != decisionDeny {
				return fmt.Errorf("--decision must be approve or deny")
			}
			c, err := opt.GetClient()
			if err != nil {
				return err
			}
			reqID := strings.TrimSpace(flagRequestID)
			if reqID == "" {
				exec, err := c.GetExecution(cmd.Context(), execID)
				if err != nil {
					return err
				}
				reqID = strings.TrimSpace(exec.PendingInputRequestID)
				if reqID == "" {
					return fmt.Errorf("execution %s has no pendingInputRequestId; pass --request-id", execID)
				}
			}
			resp, err := c.SubmitExecutionInput(cmd.Context(), execID, client.ExecutionInputRequest{
				RequestID: reqID,
				Decision:  decision,
				Message:   flagMessage,
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Accepted input for %s (request=%s mode=%s)\n",
				resp.ExecutionID, resp.RequestID, resp.Mode)
			return err
		},
	}
	cmd.Flags().StringVar(&flagRequestID, "request-id", "", "Pending input request ID (defaults to pendingInputRequestId)")
	cmd.Flags().StringVar(&flagDecision, "decision", "", "Decision for permission request: approve or deny")
	cmd.Flags().StringVar(&flagMessage, "message", "", "Optional message to include with the decision")
	return cmd
}
