package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type fakeThreadWarmSync struct {
	thread      *store.Thread
	syncCalls   int
	lastID      string
	lastSuspend bool
	lastTTL     time.Duration
}

func (f *fakeThreadWarmSync) GetThread(_ context.Context, _ string) (*store.Thread, error) {
	return f.thread, nil
}

func (f *fakeThreadWarmSync) SyncThreadSuspensionState(_ context.Context, threadID string, suspend bool, idleTTL time.Duration) error {
	f.syncCalls++
	f.lastID = threadID
	f.lastSuspend = suspend
	f.lastTTL = idleTTL
	return nil
}

func TestSetSandboxSuspensionSyncsThreadWarmState(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatalf("AddToScheme: %v", err)
	}

	makeSbx := func(name string, suspend bool) *sandboxesv1alpha1.Sandbox {
		return &sandboxesv1alpha1.Sandbox{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns-1"},
			Spec: sandboxesv1alpha1.SandboxSpec{
				Suspend:      suspend,
				WorkspaceRef: &corev1.LocalObjectReference{Name: "ws-1"},
			},
			Status: sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning},
		}
	}

	t.Run("resume_syncs_idle_warm_with_prefix_id", func(t *testing.T) {
		sbx := makeSbx("sbx-thr-abc123", true)
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
		h := NewHandlers(cl, nil, nil)
		syncer := &fakeThreadWarmSync{thread: &store.Thread{ID: "thr-abc123", WarmState: store.ThreadWarmStateSleeping}}
		h.SetThreadWarmStateSync(syncer, 5*time.Minute)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-thr-abc123/resume", nil)
		req = req.WithContext(WithTenantNamespace(req.Context(), "ns-1"))
		rec := httptest.NewRecorder()
		h.SetSandboxSuspensionHandler(rec, req, false)

		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusAccepted, rec.Body.String())
		}
		if syncer.syncCalls != 1 || syncer.lastID != "thr-abc123" || syncer.lastSuspend {
			t.Fatalf("unexpected sync call: %+v", syncer)
		}
	})

	t.Run("drift_heal_when_spec_already_matches", func(t *testing.T) {
		sbx := makeSbx("sbx-thr-drift1", false)
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
		h := NewHandlers(cl, nil, nil)
		syncer := &fakeThreadWarmSync{thread: &store.Thread{ID: "thr-drift1", WarmState: store.ThreadWarmStateSleeping}}
		h.SetThreadWarmStateSync(syncer, 5*time.Minute)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-thr-drift1/resume", nil)
		req = req.WithContext(WithTenantNamespace(req.Context(), "ns-1"))
		rec := httptest.NewRecorder()
		h.SetSandboxSuspensionHandler(rec, req, false)

		if rec.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want %d", rec.Code, http.StatusAccepted)
		}
		if syncer.syncCalls != 1 || syncer.lastID != "thr-drift1" || syncer.lastSuspend {
			t.Fatalf("expected drift heal sync call, got %+v", syncer)
		}
	})

	t.Run("suspend_during_running_turn_returns_409", func(t *testing.T) {
		sbx := makeSbx("sbx-thr-busy1", false)
		cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(sbx).Build()
		h := NewHandlers(cl, nil, nil)
		syncer := &fakeThreadWarmSync{thread: &store.Thread{ID: "thr-busy1", WarmState: store.ThreadWarmStateRunningTurn}}
		h.SetThreadWarmStateSync(syncer, 5*time.Minute)

		req := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/sbx-thr-busy1/suspend", nil)
		req = req.WithContext(WithTenantNamespace(req.Context(), "ns-1"))
		rec := httptest.NewRecorder()
		h.SetSandboxSuspensionHandler(rec, req, true)

		if rec.Code != http.StatusConflict {
			t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusConflict, rec.Body.String())
		}
		if syncer.syncCalls != 0 {
			t.Fatalf("expected no sync call on 409, got %d", syncer.syncCalls)
		}
	})
}

func TestDecodeExecutionInputRejectsConnectorApprovalPrefix(t *testing.T) {
	body := `{"request_id":"` + connectors.ApprovalRequestIDPrefix + `abc123","decision":"approve"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/executions/exec-1/input", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	if _, ok := decodeExecutionInputRequest(rec, req); ok {
		t.Fatalf("expected %s prefix to be rejected", connectors.ApprovalRequestIDPrefix)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}
