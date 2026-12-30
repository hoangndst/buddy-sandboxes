package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents/prompts"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type fakePlatformInstructionsIdentityStore struct {
	IdentityDataStore
	rec identity.PlatformInstructionsRecord
	err error
}

func (f *fakePlatformInstructionsIdentityStore) GetPlatformInstructions(_ context.Context) (identity.PlatformInstructionsRecord, error) {
	if f.err != nil {
		return identity.PlatformInstructionsRecord{}, f.err
	}
	return f.rec, nil
}

func (f *fakePlatformInstructionsIdentityStore) SetPlatformInstructions(_ context.Context, actorID, content string) (identity.PlatformInstructionsRecord, error) {
	if f.err != nil {
		return identity.PlatformInstructionsRecord{}, f.err
	}
	now := time.Now().UTC()
	f.rec = identity.PlatformInstructionsRecord{
		Content:     content,
		HasOverride: true,
		UpdatedBy:   actorID,
		UpdatedAt:   &now,
	}
	return f.rec, nil
}

func (f *fakePlatformInstructionsIdentityStore) ResetPlatformInstructions(_ context.Context, _ string) error {
	if f.err != nil {
		return f.err
	}
	f.rec = identity.PlatformInstructionsRecord{}
	return nil
}

func TestPlatformInstructionsHandlersAndDispatcherFallback(t *testing.T) {
	fs := &fakePlatformInstructionsIdentityStore{}
	h := NewIdentityHandlers(fs)

	// GET default
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/platform-instructions", nil)
	rec := httptest.NewRecorder()
	h.GetPlatformInstructions(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET default status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got apiv1.PlatformInstructionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode GET default: %v", err)
	}
	if !got.IsDefault || got.Content != prompts.PlatformInstructions() || got.DefaultContent != prompts.PlatformInstructions() || got.MaxBytes != prompts.MaxPlatformInstructionsBytes {
		t.Fatalf("unexpected default response: %+v", got)
	}

	// PUT valid payload larger than 8 KiB (verifying 32 KiB body cap)
	large := strings.Repeat("a", 12<<10)
	body, _ := json.Marshal(apiv1.UpdatePlatformInstructionsRequest{Content: large})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/admin/platform-instructions", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	h.UpdatePlatformInstructions(rec, req, "admin-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT 12KiB status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updated apiv1.PlatformInstructionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode PUT: %v", err)
	}
	if updated.IsDefault || updated.Content != large || updated.UpdatedBy != "admin-1" || updated.UpdatedAt == nil {
		t.Fatalf("unexpected updated response: isDefault=%v len=%d updatedBy=%q", updated.IsDefault, len(updated.Content), updated.UpdatedBy)
	}

	// PUT empty rejected
	emptyBody, _ := json.Marshal(apiv1.UpdatePlatformInstructionsRequest{Content: "   "})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/admin/platform-instructions", bytes.NewReader(emptyBody))
	rec = httptest.NewRecorder()
	h.UpdatePlatformInstructions(rec, req, "admin-1")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT empty status=%d, want 400", rec.Code)
	}

	// PUT > 16 KiB rejected
	tooLarge, _ := json.Marshal(apiv1.UpdatePlatformInstructionsRequest{Content: strings.Repeat("b", prompts.MaxPlatformInstructionsBytes+1)})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/admin/platform-instructions", bytes.NewReader(tooLarge))
	rec = httptest.NewRecorder()
	h.UpdatePlatformInstructions(rec, req, "admin-1")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT oversize status=%d, want 400", rec.Code)
	}

	// Dispatcher returns override when set
	d := &TaskDispatcher{}
	if got := d.loadPlatformInstructions(t.Context()); got != prompts.PlatformInstructions() {
		t.Fatalf("expected embedded default when store is nil")
	}
	d.SetPlatformInstructionsStore(fs)
	if got := d.loadPlatformInstructions(t.Context()); got != large {
		t.Fatalf("expected override from dispatcher, got len=%d", len(got))
	}
	fs.err = errors.New("boom")
	if got := d.loadPlatformInstructions(t.Context()); got != prompts.PlatformInstructions() {
		t.Fatalf("expected embedded default on store error")
	}
	fs.err = nil

	// POST reset restores default
	req = httptest.NewRequest(http.MethodPost, "/api/v1/admin/platform-instructions/reset", nil)
	rec = httptest.NewRecorder()
	h.ResetPlatformInstructions(rec, req, "admin-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reset status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resetResp apiv1.PlatformInstructionsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resetResp); err != nil {
		t.Fatalf("decode reset: %v", err)
	}
	if !resetResp.IsDefault || resetResp.Content != prompts.PlatformInstructions() {
		t.Fatalf("unexpected reset response: %+v", resetResp)
	}
}
