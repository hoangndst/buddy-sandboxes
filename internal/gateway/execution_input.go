package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type executionInputStore interface {
	SetExecutionWaitingForInput(ctx context.Context, id, requestID string) error
	ConsumeExecutionInput(ctx context.Context, id, requestID string) error
	AppendExecutionEvent(ctx context.Context, id string, event store.ExecutionEvent) (store.ExecutionEvent, error)
}

type atomicExecutionInputStore interface {
	ConsumeAndNotifyExecutionInput(ctx context.Context, id, requestID string, event store.ExecutionEvent) (store.ConsumeInputResult, error)
}

type executionInputOwnerStore interface {
	SetExecutionInputOwner(ctx context.Context, id, ownerID string) error
	ClearExecutionInputOwner(ctx context.Context, id, ownerID string) error
	MarkExecutionInputDelivered(ctx context.Context, id string, seq int) error
	GetExecutionInputStatus(ctx context.Context, id string) (ownerID string, deliveredSeq int, err error)
}

type executionInputEventLookup interface {
	GetExecutionEventBySeq(ctx context.Context, id string, seq int) (store.ExecutionEvent, error)
	FindInputResponseEvent(ctx context.Context, id, requestID string) (store.ExecutionEvent, error)
}

var (
	defaultRemoteAckTimeout      = 2 * time.Second
	defaultRemoteAckPollInterval = 50 * time.Millisecond
)

type coldResumeFunc func(ctx context.Context, exec *store.Execution, task *store.Task, sessionID, prompt string) error

type controlWriter struct {
	mu            sync.Mutex
	w             io.WriteCloser
	onDelivered   func(drivers.ControlFrame)
	deliveredReqs map[string]bool
}

// execInputRouter holds live exec stdin handles for active executions so POST /executions/{id}/input
// can forward control frames without reopening the container exec stream.
type execInputRouter struct {
	mu      sync.Mutex
	writers map[string]*controlWriter
	waiting map[string]string
}

func (r *execInputRouter) register(execID string, w io.WriteCloser) func() {
	return r.registerWithHook(execID, w, nil)
}

func (r *execInputRouter) registerWithHook(execID string, w io.WriteCloser, onDelivered func(drivers.ControlFrame)) func() {
	if r == nil || execID == "" || w == nil {
		return func() {}
	}
	cw := &controlWriter{
		w:             w,
		onDelivered:   onDelivered,
		deliveredReqs: make(map[string]bool),
	}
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
				delete(r.waiting, execID)
			}
			r.mu.Unlock()
		})
	}
}

func (r *execInputRouter) setWaiting(execID, reqID string) {
	if r == nil || execID == "" || reqID == "" {
		return
	}
	r.mu.Lock()
	if r.waiting == nil {
		r.waiting = make(map[string]string)
	}
	r.waiting[execID] = reqID
	r.mu.Unlock()
}

func (r *execInputRouter) clearWaiting(execID, reqID string) {
	if r == nil || execID == "" {
		return
	}
	r.mu.Lock()
	if reqID == "" || r.waiting[execID] == reqID {
		delete(r.waiting, execID)
	}
	r.mu.Unlock()
}

func (r *execInputRouter) waitingReqID(execID string) string {
	if r == nil || execID == "" {
		return ""
	}
	r.mu.Lock()
	reqID := r.waiting[execID]
	r.mu.Unlock()
	return reqID
}

func (r *execInputRouter) waitingSnapshot() map[string]string {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.waiting) == 0 {
		return nil
	}
	out := make(map[string]string, len(r.waiting))
	for execID, reqID := range r.waiting {
		out[execID] = reqID
	}
	return out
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
	written, _ := r.sendOnce(execID, frame)
	return written
}

// sendOnce writes frame to the active stdin stream for execID at most once per
// ControlInputResponse request_id, guarding against concurrent NOTIFY + poll delivery.
func (r *execInputRouter) sendOnce(execID string, frame drivers.ControlFrame) (written bool, alreadyDelivered bool) {
	if r == nil || execID == "" {
		return false, false
	}
	r.mu.Lock()
	cw := r.writers[execID]
	r.mu.Unlock()
	if cw == nil {
		return false, false
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return false, false
	}
	dedupKey := ""
	if frame.Type == drivers.ControlInputResponse && frame.RequestID != "" {
		dedupKey = frame.RequestID
	}
	cw.mu.Lock()
	if dedupKey != "" && cw.deliveredReqs[dedupKey] {
		cw.mu.Unlock()
		return false, true
	}
	_, err = cw.w.Write(append(raw, '\n'))
	cb := cw.onDelivered
	if err == nil && dedupKey != "" {
		cw.deliveredReqs[dedupKey] = true
	}
	cw.mu.Unlock()
	if err != nil {
		return false, false
	}
	if cb != nil {
		cb(frame)
	}
	return true, false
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

const (
	inputModeWarm       = "warm"
	inputModeQueued     = "queued"
	inputModeColdResume = "cold_resume"
)

type recordedInput struct {
	eventSeq     int
	ownerID      string
	hasOwnerInfo bool
}

func decodeExecutionInputRequest(w http.ResponseWriter, r *http.Request) (executionInputRequest, bool) {
	var req executionInputRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
	if err := dec.Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return req, false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return req, false
	}
	req.RequestID = strings.TrimSpace(req.RequestID)
	req.Decision = strings.TrimSpace(req.Decision)
	req.OptionID = strings.TrimSpace(req.OptionID)
	if req.RequestID == "" {
		writeJSONError(w, http.StatusBadRequest, "request_id is required")
		return req, false
	}
	if strings.HasPrefix(req.RequestID, connectors.ApprovalRequestIDPrefix) {
		writeJSONError(w, http.StatusBadRequest, "connector tool approvals must be resolved via /connector-approvals/{id}/decision")
		return req, false
	}
	if req.Decision != "" && req.Decision != "approve" && req.Decision != "deny" {
		writeJSONError(w, http.StatusBadRequest, "decision must be approve or deny")
		return req, false
	}
	return req, true
}

func (h *TaskHandlers) recordExecutionInput(
	ctx context.Context,
	w http.ResponseWriter,
	execID string,
	req executionInputRequest,
	ev store.ExecutionEvent,
	ownerStore executionInputOwnerStore,
	hasOwnerStore bool,
) (recordedInput, bool) {
	if atomicStore, ok := h.store.(atomicExecutionInputStore); ok {
		res, err := atomicStore.ConsumeAndNotifyExecutionInput(ctx, execID, req.RequestID, ev)
		if err != nil {
			if errors.Is(err, store.ErrInputNotWaiting) {
				writeJSONError(w, http.StatusConflict, "Execution is not waiting for input or request_id does not match")
				return recordedInput{}, false
			}
			writeJSONError(w, http.StatusInternalServerError, "Failed to record input state")
			return recordedInput{}, false
		}
		return recordedInput{
			eventSeq:     res.Event.Seq,
			ownerID:      res.InputOwnerID,
			hasOwnerInfo: true,
		}, true
	}

	inputStore, ok := h.store.(executionInputStore)
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "Execution input unavailable")
		return recordedInput{}, false
	}

	// Atomically verify execution is waiting_for_input with matching request_id.
	if err := inputStore.ConsumeExecutionInput(ctx, execID, req.RequestID); err != nil {
		if errors.Is(err, store.ErrInputNotWaiting) {
			writeJSONError(w, http.StatusConflict, "Execution is not waiting for input or request_id does not match")
			return recordedInput{}, false
		}
		writeJSONError(w, http.StatusInternalServerError, "Failed to record input state")
		return recordedInput{}, false
	}

	// Persist response event before forwarding or waking.
	persisted, err := inputStore.AppendExecutionEvent(ctx, execID, ev)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to persist input response event")
		return recordedInput{}, false
	}
	rec := recordedInput{eventSeq: persisted.Seq}
	if hasOwnerStore {
		if curOwner, _, getErr := ownerStore.GetExecutionInputStatus(ctx, execID); getErr == nil {
			rec.ownerID = curOwner
			rec.hasOwnerInfo = true
		}
	}
	return rec, true
}

func (h *TaskHandlers) deliverExecutionInput(
	ctx context.Context,
	w http.ResponseWriter,
	exec *store.Execution,
	task *store.Task,
	req executionInputRequest,
	rec recordedInput,
	ownerStore executionInputOwnerStore,
	hasOwnerStore bool,
) (string, bool) {
	id := exec.ID
	frame := drivers.ControlFrame{
		Type:      drivers.ControlInputResponse,
		RequestID: req.RequestID,
		Decision:  req.Decision,
		OptionID:  req.OptionID,
		Answers:   req.Answers,
		Message:   req.Message,
	}

	mode := ""
	if h.inputs.has(id) {
		written, alreadyDelivered := h.inputs.sendOnce(id, frame)
		if written {
			if hasOwnerStore && rec.eventSeq > 0 {
				if err := ownerStore.MarkExecutionInputDelivered(ctx, id, rec.eventSeq); err != nil {
					slog.Warn("failed to mark input delivered", "execution_id", id, "seq", rec.eventSeq, "err", err)
				}
			}
			mode = inputModeWarm
		} else if alreadyDelivered {
			mode = inputModeWarm
		}
	}

	if mode == "" && rec.hasOwnerInfo && rec.ownerID != "" && hasOwnerStore {
		ackMode, err := h.waitRemoteInputDelivery(ctx, ownerStore, id, rec.eventSeq)
		if err != nil {
			// Treat lookup error conservatively as queued so we do not trigger split-brain cold_resume.
			mode = inputModeQueued
		} else if ackMode == inputModeWarm || ackMode == inputModeQueued {
			mode = ackMode
		}
	}

	if mode == "" {
		mode = inputModeColdResume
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
			return "", false
		}
	}
	return mode, true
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

	req, ok := decodeExecutionInputRequest(w, r)
	if !ok {
		return
	}

	rawData, err := json.Marshal(req)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to encode input response")
		return
	}
	ev := store.ExecutionEvent{
		Type: drivers.EventInputResponse,
		Data: rawData,
		TS:   time.Now().UTC(),
	}

	ownerStore, hasOwnerStore := h.store.(executionInputOwnerStore)
	rec, ok := h.recordExecutionInput(ctx, w, id, req, ev, ownerStore, hasOwnerStore)
	if !ok {
		return
	}

	mode, ok := h.deliverExecutionInput(ctx, w, exec, task, req, rec, ownerStore, hasOwnerStore)
	if !ok {
		return
	}

	if h.activity != nil && exec.SandboxName != nil && *exec.SandboxName != "" {
		if mode == inputModeColdResume {
			h.activity.EndInputWait(task.Namespace, *exec.SandboxName)
		}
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

func (h *TaskHandlers) waitRemoteInputDelivery(
	ctx context.Context,
	ownerStore executionInputOwnerStore,
	execID string,
	eventSeq int,
) (string, error) {
	waitCtx, cancel := context.WithTimeout(ctx, defaultRemoteAckTimeout)
	defer cancel()

	ticker := time.NewTicker(defaultRemoteAckPollInterval)
	defer ticker.Stop()

	for {
		ownerID, deliveredSeq, err := ownerStore.GetExecutionInputStatus(waitCtx, execID)
		if err != nil {
			return "", err
		}
		if eventSeq > 0 && deliveredSeq >= eventSeq {
			return inputModeWarm, nil
		}
		if ownerID == "" {
			return inputModeColdResume, nil
		}
		select {
		case <-waitCtx.Done():
			return inputModeQueued, nil
		case <-ticker.C:
		}
	}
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
