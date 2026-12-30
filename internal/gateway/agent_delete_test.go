package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type fakeDeleteAgentStore struct {
	*memTaskStore
	result *store.AgentDeleteResult
	err    error
}

func (f *fakeDeleteAgentStore) DeleteAgentWithResult(_ context.Context, _ string) (*store.AgentDeleteResult, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.result, nil
}

func TestDeleteAgentHandlerOutcomes(t *testing.T) {
	harnessCodex := testHarnessCodex
	ns := "ns-agent-delete"
	owner := identity.Principal{ID: "owner-1", Role: "user"}

	newStore := func() *memTaskStore {
		s := newMemTaskStore()
		s.agents["agent-del-1"] = &store.Agent{
			ID:             "agent-del-1",
			Name:           "Temp",
			HarnessID:      &harnessCodex,
			OwnerKind:      "namespace",
			OwnerNamespace: ns,
			Enabled:        true,
		}
		return s
	}

	const (
		delPath   = "/api/v1/agents/agent-del-1"
		ownerRole = "owner"
	)

	t.Run("active tasks returns 409 conflict", func(t *testing.T) {
		fs := &fakeDeleteAgentStore{memTaskStore: newStore(), err: store.ErrAgentHasActiveTasks}
		h := NewTaskHandlers(nil, fs, nil)
		req := withGatewayAuth(httptest.NewRequest(http.MethodDelete, delPath, nil), owner, ns, ownerRole)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 Conflict, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("historic tasks returns 200 disabled summary", func(t *testing.T) {
		fs := &fakeDeleteAgentStore{
			memTaskStore: newStore(),
			result: &store.AgentDeleteResult{
				Status:             "disabled",
				Reason:             "has_history",
				SuspendedSchedules: 2,
			},
		}
		h := NewTaskHandlers(nil, fs, nil)
		req := withGatewayAuth(httptest.NewRequest(http.MethodDelete, delPath, nil), owner, ns, ownerRole)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (%s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Status               string `json:"status"`
			Reason               string `json:"reason"`
			SuspendedSchedules   int    `json:"suspendedSchedules"`
			WarmSandboxesDeleted int    `json:"warmSandboxesDeleted"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if body.Status != "disabled" || body.Reason != "has_history" || body.SuspendedSchedules != 2 {
			t.Fatalf("unexpected delete response: %+v", body)
		}
	})

	t.Run("unreferenced agent returns 200 deleted summary", func(t *testing.T) {
		fs := &fakeDeleteAgentStore{
			memTaskStore: newStore(),
			result: &store.AgentDeleteResult{
				Status: "deleted",
			},
		}
		h := NewTaskHandlers(nil, fs, nil)
		req := withGatewayAuth(httptest.NewRequest(http.MethodDelete, delPath, nil), owner, ns, ownerRole)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d (%s)", rec.Code, rec.Body.String())
		}
		var body struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if body.Status != "deleted" {
			t.Fatalf("expected status=deleted, got %q", body.Status)
		}
	})

	t.Run("unexpected store error returns generic 500", func(t *testing.T) {
		fs := &fakeDeleteAgentStore{
			memTaskStore: newStore(),
			err:          errors.New("pq: secret database detail"),
		}
		h := NewTaskHandlers(nil, fs, nil)
		req := withGatewayAuth(httptest.NewRequest(http.MethodDelete, delPath, nil), owner, ns, ownerRole)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 Internal Server Error, got %d (%s)", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "secret database detail") {
			t.Fatalf("response leaked internal error: %q", rec.Body.String())
		}
		if strings.TrimSpace(rec.Body.String()) != msgInternalServerError {
			t.Fatalf("expected %q, got %q", msgInternalServerError, rec.Body.String())
		}
	})
}
