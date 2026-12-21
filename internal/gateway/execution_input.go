package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type executionInputStore interface {
	SetExecutionWaitingForInput(ctx context.Context, id, requestID string) error
	ConsumeExecutionInput(ctx context.Context, id, requestID string) error
	AppendExecutionEvent(ctx context.Context, id string, event store.ExecutionEvent) (store.ExecutionEvent, error)
}

type coldResumeFunc func(ctx context.Context, exec *store.Execution, task *store.Task, sessionID, prompt string) error

type controlWriter struct {
	mu          sync.Mutex
	w           io.WriteCloser
	onDelivered func(drivers.ControlFrame)
}

// execInputRouter holds live exec stdin handles for active executions so POST /executions/{id}/input
// can forward control frames without reopening the container exec stream.
type execInputRouter struct {
	mu      sync.Mutex
	writers map[string]*controlWriter
}

func (r *execInputRouter) register(execID string, w io.WriteCloser) func() {
	return r.registerWithHook(execID, w, nil)
}

func (r *execInputRouter) registerWithHook(execID string, w io.WriteCloser, onDelivered func(drivers.ControlFrame)) func() {
	if r == nil || execID == "" || w == nil {
		return func() {}
	}
	cw := &controlWriter{w: w, onDelivered: onDelivered}
	r.mu.Lock()
	if r.writers == nil {
		r.writers = make(map[string]*controlWriter)
	}
	r.writers[execID] = cw
	r.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			if r.writers[execID] == cw {
				delete(r.writers, execID)
			}
			r.mu.Unlock()
		})
	}
}

func (r *execInputRouter) has(execID string) bool {
	if r == nil || execID == "" {
		return false
	}
	r.mu.Lock()
	_, ok := r.writers[execID]
	r.mu.Unlock()
	return ok
}

func (r *execInputRouter) send(execID string, frame drivers.ControlFrame) bool {
	if r == nil || execID == "" {
		return false
	}
	r.mu.Lock()
	cw := r.writers[execID]
	r.mu.Unlock()
	if cw == nil {
		return false
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return false
	}
	cw.mu.Lock()
	_, err = cw.w.Write(append(raw, '\n'))
	cb := cw.onDelivered
	cw.mu.Unlock()
	if err != nil {
		return false
	}
	if cb != nil {
		cb(frame)
	}
	return true
}

type executionInputRequest struct {
	RequestID string         `json:"request_id"`
	Decision  string         `json:"decision,omitempty"`
	OptionID  string         `json:"option_id,omitempty"`
	Answers   map[string]any `json:"answers,omitempty"`
	Message   string         `json:"message,omitempty"`
}

func findInputRequiredEvent(ctx context.Context, db TaskStore, execID, requestID string) map[string]any {
	reader, ok := db.(eventReader)
	if !ok {
		return nil
	}
	after := 0
	for {
		events, err := reader.ExecutionEvents(ctx, execID, after)
		if err != nil || len(events) == 0 {
			return nil
		}
		for _, ev := range events {
			after = ev.Seq
			if ev.Type != drivers.EventInputRequired {
				continue
			}
			var data map[string]any
			if json.Unmarshal(ev.Data, &data) != nil {
				continue
			}
			if fmt.Sprint(data["request_id"]) == requestID {
				return data
			}
		}
		if len(events) < 64 {
			return nil
		}
	}
}

func buildInputContinuationPrompt(req executionInputRequest, orig map[string]any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The user has responded to your pending input request (%s).\n", req.RequestID)
	if orig != nil {
		if tool, ok := orig["tool"].(string); ok && tool != "" {
			fmt.Fprintf(&b, "Tool: %s\n", tool)
		}
		if prompt, ok := orig["prompt"].(string); ok && prompt != "" {
			fmt.Fprintf(&b, "Prompt: %s\n", prompt)
		}
	}
	if req.Decision != "" {
		fmt.Fprintf(&b, "Decision: %s\n", req.Decision)
	}
	if req.OptionID != "" {
		fmt.Fprintf(&b, "Selected option: %s\n", req.OptionID)
	}
	if len(req.Answers) > 0 {
		if raw, err := json.Marshal(req.Answers); err == nil {
			fmt.Fprintf(&b, "Answers: %s\n", raw)
		}
	}
	if strings.TrimSpace(req.Message) != "" {
		fmt.Fprintf(&b, "Message: %s\n", strings.TrimSpace(req.Message))
	}
	b.WriteString("Proceed directly using this response without re-asking for this approval.")
	return b.String()
}

func (h *TaskHandlers) executionInput(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx := r.Context()
	principal, _ := PrincipalFromContext(ctx)
	ns, _ := TenantNamespaceFromContext(ctx)

	exec, err := h.store.GetExecution(ctx, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	task, err := h.store.GetTask(ctx, exec.TaskID)
	if err != nil || !authorizeTaskCancel(ctx, task, principal, ns) {
		http.NotFound(w, r)
		return
	}

	var req executionInputRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	req.RequestID = strings.TrimSpace(req.RequestID)
	req.Decision = strings.TrimSpace(req.Decision)
	req.OptionID = strings.TrimSpace(req.OptionID)
	if req.RequestID == "" {
		writeJSONError(w, http.StatusBadRequest, "request_id is required")
		return
	}
	if req.Decision != "" && req.Decision != "approve" && req.Decision != "deny" {
		writeJSONError(w, http.StatusBadRequest, "decision must be approve or deny")
		return
	}

	inputStore, ok := h.store.(executionInputStore)
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "Execution input unavailable")
		return
	}

	// Atomically verify execution is waiting_for_input with matching request_id.
	if err := inputStore.ConsumeExecutionInput(ctx, id, req.RequestID); err != nil {
		if errors.Is(err, store.ErrInputNotWaiting) {
			writeJSONError(w, http.StatusConflict, "Execution is not waiting for input or request_id does not match")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to record input state")
		return
	}

	// Persist response event before forwarding or waking.
	rawData, err := json.Marshal(req)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to encode input response")
		return
	}
	if _, err := inputStore.AppendExecutionEvent(ctx, id, store.ExecutionEvent{
		Type: drivers.EventInputResponse,
		Data: rawData,
		TS:   time.Now().UTC(),
	}); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to persist input response event")
		return
	}

	mode := "warm"
	frame := drivers.ControlFrame{
		Type:      drivers.ControlInputResponse,
		RequestID: req.RequestID,
		Decision:  req.Decision,
		OptionID:  req.OptionID,
		Answers:   req.Answers,
		Message:   req.Message,
	}
	if !h.inputs.send(id, frame) {
		mode = "cold_resume"
		orig := findInputRequiredEvent(ctx, h.store, id, req.RequestID)
		contPrompt := buildInputContinuationPrompt(req, orig)
		sessionID := ""
		if exec.ThreadID != nil && *exec.ThreadID != "" {
			if ws, ok := h.store.(warmThreadStore); ok {
				if th, thErr := ws.GetThread(ctx, *exec.ThreadID); thErr == nil && th != nil {
					sessionID = th.HarnessSessionID
				}
			}
		}
		if err := h.dispatchColdResume(ctx, exec, task, sessionID, contPrompt); err != nil {
			writeJSONError(w, http.StatusBadGateway, fmt.Sprintf("Failed to resume execution: %v", err))
			return
		}
	}

	if h.activity != nil && exec.SandboxName != nil && *exec.SandboxName != "" {
		h.activity.EndInputWait(task.Namespace, *exec.SandboxName)
		h.activity.Touch(task.Namespace, *exec.SandboxName)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"execution_id": id,
		"request_id":   req.RequestID,
		"status":       "accepted",
		"mode":         mode,
	})
}

func (h *TaskHandlers) dispatchColdResume(
	ctx context.Context,
	exec *store.Execution,
	task *store.Task,
	sessionID, prompt string,
) error {
	if h.coldResume == nil {
		return errors.New("cold resume dispatcher is not configured")
	}
	return h.coldResume(ctx, exec, task, sessionID, prompt)
}
