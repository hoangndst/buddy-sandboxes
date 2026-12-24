package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func TestOverviewHandlerSeries24h(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Hour)
	ms := newMemTaskStore()
	ms.tasks = map[string]*store.Task{
		"task-recent-1": {
			ID:               "task-recent-1",
			Namespace:        "ns-a",
			Status:           "succeeded",
			UsedInputTokens:  100,
			UsedOutputTokens: 50,
			UsedCachedTokens: 25,
			CreatedAt:        now.Add(10 * time.Minute),
		},
		"task-prev-hour": {
			ID:               "task-prev-hour",
			Namespace:        "ns-a",
			Status:           "running",
			UsedInputTokens:  200,
			UsedOutputTokens: 40,
			CreatedAt:        now.Add(-1*time.Hour + 5*time.Minute),
		},
		"task-old": {
			ID:              "task-old",
			Namespace:       "ns-a",
			Status:          "succeeded",
			UsedInputTokens: 999,
			CreatedAt:       now.Add(-30 * time.Hour),
		},
		"task-other-ns": {
			ID:              "task-other-ns",
			Namespace:       "ns-b",
			Status:          "succeeded",
			UsedInputTokens: 500,
			CreatedAt:       now.Add(5 * time.Minute),
		},
	}

	s := &Server{taskStore: ms}
	ctx := WithPrincipal(context.Background(), identity.Principal{ID: "u1", Role: "user"})
	ctx = WithTenantNamespace(ctx, "ns-a")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil).WithContext(ctx)
	rec := httptest.NewRecorder()

	s.OverviewHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp apiv1.OverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(resp.Series24h) != 24 {
		t.Fatalf("expected 24 hourly buckets, got %d", len(resp.Series24h))
	}
	last := resp.Series24h[23]
	if last.Tasks != 1 || last.Tokens != 175 {
		t.Fatalf("unexpected current hour bucket: %+v", last)
	}
	prev := resp.Series24h[22]
	if prev.Tasks != 1 || prev.Tokens != 240 {
		t.Fatalf("unexpected previous hour bucket: %+v", prev)
	}
}

func TestCredentialMetadataUsageAndExpiry(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	exp := now.Add(7 * 24 * time.Hour)

	apiMeta := credentialMetadataToAPI(credentials.Metadata{
		ID:         "cred-1",
		Service:    "openai",
		Scope:      "namespace",
		Namespace:  "ns-a",
		LastUsedAt: &now,
		ExpiresAt:  &exp,
		UpdatedAt:  now,
	})
	if apiMeta.LastUsedAt == nil || !apiMeta.LastUsedAt.Equal(now) {
		t.Fatalf("expected lastUsedAt=%v, got %v", now, apiMeta.LastUsedAt)
	}
	if apiMeta.ExpiresAt == nil || !apiMeta.ExpiresAt.Equal(exp) {
		t.Fatalf("expected expiresAt=%v, got %v", exp, apiMeta.ExpiresAt)
	}

	raw, err := json.Marshal(credentialMetadataToAPI(credentials.Metadata{
		ID:        "cred-2",
		Service:   "anthropic",
		Scope:     "namespace",
		Namespace: "ns-a",
		UpdatedAt: now,
	}))
	if err != nil {
		t.Fatalf("marshal credential metadata: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal credential metadata: %v", err)
	}
	val, exists := decoded["expiresAt"]
	if !exists || val != nil {
		t.Fatalf("expected explicit expiresAt: null, got exists=%v val=%v", exists, val)
	}
}

func TestAgentToResponseActivityFields(t *testing.T) {
	last := time.Now().UTC().Truncate(time.Second)
	harness := testHarnessCodex
	resp := agentToResponse(&store.Agent{
		ID:           "agent-1",
		Name:         "Builder",
		HarnessID:    &harness,
		OwnerKind:    "namespace",
		ThreadCount:  3,
		TaskCount:    12,
		LastActiveAt: &last,
	})
	if resp.ThreadCount != 3 || resp.TaskCount != 12 {
		t.Fatalf("unexpected activity counts: threadCount=%d taskCount=%d", resp.ThreadCount, resp.TaskCount)
	}
	if resp.LastActiveAt == nil || !resp.LastActiveAt.Equal(last) {
		t.Fatalf("expected lastActiveAt=%v, got %v", last, resp.LastActiveAt)
	}
}
