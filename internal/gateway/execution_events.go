package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type eventReader interface {
	ExecutionEvents(context.Context, string, int) ([]store.ExecutionEvent, error)
}

type streamLimits struct {
	sync.Mutex
	users map[string]int
	total int
}

func (l *streamLimits) acquire(user string) bool {
	l.Lock()
	defer l.Unlock()
	if l.total >= 128 || l.users[user] >= 20 {
		return false
	}
	if l.users == nil {
		l.users = make(map[string]int)
	}
	l.users[user]++
	l.total++
	return true
}

func (l *streamLimits) release(user string) {
	l.Lock()
	defer l.Unlock()
	l.total--
	l.users[user]--
	if l.users[user] == 0 {
		delete(l.users, user)
	}
}

func (h *TaskHandlers) executionEvents(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	r = r.WithContext(ctx)
	principal, _ := PrincipalFromContext(ctx)
	ns, _ := TenantNamespaceFromContext(ctx)
	exec, err := h.store.GetExecution(ctx, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	task, err := h.store.GetTask(ctx, exec.TaskID)
	if err != nil || !authorizeTask(task, principal, ns) {
		http.NotFound(w, r)
		return
	}
	reader, ok := h.store.(eventReader)
	if !ok {
		http.Error(w, "Events unavailable", 503)
		return
	}
	cursor := r.Header.Get("Last-Event-ID")
	if cursor == "" {
		cursor = r.URL.Query().Get("after")
	}
	var after int64
	if cursor != "" {
		after, err = strconv.ParseInt(cursor, 10, 32)
		if err != nil || after < 0 {
			http.Error(w, "Invalid event cursor", 400)
			return
		}
	}
	key := principal.ID
	if key == "" {
		key = ns
	}
	if !h.streams.acquire(key) {
		http.Error(w, "Too many streams", 429)
		return
	}
	defer h.streams.release(key)
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if controller.Flush() != nil {
		return
	}
	follow := r.URL.Query().Get("follow") != queryFalse
	h.streamExecutionEvents(ctx, w, r, controller, reader, id, principal, ns, exec, after, follow)
}

func (h *TaskHandlers) streamExecutionEvents(ctx context.Context, w http.ResponseWriter, r *http.Request, controller *http.ResponseController, reader eventReader, id string, principal identity.Principal, ns string, exec *store.Execution, after int64, follow bool) {
	terminal := exec.CompletedAt != nil
	var err error
	delay := 500 * time.Millisecond
	check := time.Now().Add(time.Minute)
	heartbeat := time.Now().Add(15 * time.Second)
	for ctx.Err() == nil {
		if time.Now().After(check) {
			if h.server != nil {
				if auth, ok := h.server.auth.(PrincipalAuthenticator); ok {
					fresh, e := auth.AuthenticatePrincipal(r)
					if e != nil || fresh.ID != principal.ID {
						return
					}
					active, _, code, _ := resolveActiveNamespace(r, h.server.auth, fresh)
					if code != 0 || active != ns {
						return
					}
					principal = fresh
				}
			}
			task, taskErr := h.store.GetTask(ctx, exec.TaskID)
			if taskErr != nil || !authorizeTask(task, principal, ns) {
				return
			}
			check = time.Now().Add(time.Minute)
		}
		events, e := reader.ExecutionEvents(ctx, id, int(after))
		if e != nil {
			return
		}
		for _, event := range events {
			data, e := json.Marshal(event)
			if e != nil {
				return
			}
			if _, e = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.Seq, event.Type, data); e != nil {
				return
			}
			after = int64(event.Seq)
		}
		if len(events) > 0 {
			if controller.Flush() != nil {
				return
			}
			delay = 500 * time.Millisecond
			continue
		}
		if terminal {
			_, _ = fmt.Fprint(w, "event: end\ndata: {}\n\n")
			_ = controller.Flush()
			return
		}
		if !follow {
			return
		}
		exec, err = h.store.GetExecution(ctx, id)
		if err != nil {
			return
		}
		if exec.CompletedAt != nil {
			terminal = true
			continue
		}
		if time.Now().After(heartbeat) {
			if _, e = fmt.Fprint(w, ": keepalive\n\n"); e != nil || controller.Flush() != nil {
				return
			}
			heartbeat = time.Now().Add(15 * time.Second)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(2*time.Second, 2*delay)
	}
}
