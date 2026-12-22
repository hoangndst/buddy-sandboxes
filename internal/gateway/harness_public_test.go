package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type stubHarnessStore struct {
	store.HarnessStore
	items []store.Harness
}

func (s *stubHarnessStore) ListHarnesses(context.Context) ([]store.Harness, error) {
	return s.items, nil
}
func (s *stubHarnessStore) GetHarness(_ context.Context, id string) (*store.Harness, error) {
	for i := range s.items {
		if s.items[i].ID == id {
			h := s.items[i]
			return &h, nil
		}
	}
	return nil, store.ErrNotFound
}
func (s *stubHarnessStore) CreateHarness(context.Context, string, store.Harness) (*store.Harness, error) {
	return nil, store.ErrInvalidInput
}
func (s *stubHarnessStore) UpdateHarness(context.Context, string, string, store.HarnessUpdate) (*store.Harness, error) {
	return nil, store.ErrNotFound
}
func (s *stubHarnessStore) DeleteHarness(context.Context, string, string) error {
	return store.ErrNotFound
}

func TestHarnessDisplayName(t *testing.T) {
	cases := []struct {
		id, stored, want string
	}{
		{"codex", "", "Codex"},
		{"claude-code", "", "Claude Code"},
		{"opencode", "", "OpenCode"},
		{"hermes", "", "Hermes"},
		{"antigravity", "", "Antigravity"},
		{"shell", "", "Shell"},
		{"codex", "Custom Codex", "Custom Codex"},
		{"my-custom", "", "my-custom"},
	}
	for _, tc := range cases {
		if got := agents.HarnessDisplayName(tc.id, tc.stored); got != tc.want {
			t.Errorf("HarnessDisplayName(%q, %q) = %q, want %q", tc.id, tc.stored, got, tc.want)
		}
	}
}

func TestListPublicHarnesses_RedactionAndVisibility(t *testing.T) {
	hs := &stubHarnessStore{items: []store.Harness{
		{
			ID:                "codex",
			Name:              "",
			Image:             "registry.internal/codex@sha256:abc",
			Entrypoint:        "/usr/local/bin/entrypoint",
			Provider:          "openai",
			RequiresWorkspace: true,
			Builtin:           true,
			Enabled:           true,
			SupportedAPIModes: []string{"responses"},
			PreferredAPIMode:  "responses",
			SpecVersion:       "1",
		},
		{
			ID:                "claude-code",
			Name:              "",
			Image:             "registry.internal/claude@sha256:def",
			Provider:          "anthropic",
			RequiresWorkspace: true,
			Builtin:           true,
			Enabled:           true,
			SupportedAPIModes: nil,
		},
		{
			ID:                "antigravity",
			Name:              "",
			RequiresWorkspace: true,
			Builtin:           true,
			Enabled:           true,
			AllowedNamespaces: []string{"ns-a"},
			SupportedAPIModes: nil,
		},
		{
			ID:                "opencode",
			Name:              "",
			RequiresWorkspace: true,
			Builtin:           true,
			Enabled:           false,
		},
		{
			ID:                "shell",
			Name:              "",
			RequiresWorkspace: false,
			Builtin:           true,
			Enabled:           true,
		},
		{
			ID:                "custom-tool",
			Name:              "Custom Tool",
			RequiresWorkspace: true,
			Builtin:           false,
			Enabled:           true,
		},
		{
			ID:                "hermes",
			Name:              "",
			RequiresWorkspace: true,
			Builtin:           true,
			Enabled:           true,
			AllowedNamespaces: []string{"ns-other"},
		},
	}}

	h := NewHarnessHandlers(hs)
	h.SetCustomConfig(CustomHarnessConfig{Enabled: false})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/harnesses", nil)
	ctx := WithPrincipal(req.Context(), identity.Principal{
		ID:        "u1",
		Role:      identity.RoleUser,
		Namespace: "ns-a",
		TokenKind: identity.TokenKindSession,
	})
	ctx = WithTenantNamespace(ctx, "ns-a")
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	h.ListPublicHarnesses(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=30" {
		t.Fatalf("Cache-Control = %q, want %q", cc, "private, max-age=30")
	}

	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	itemsRaw, ok := raw["items"].([]any)
	if !ok {
		t.Fatalf("items missing or wrong type: %#v", raw)
	}
	if len(itemsRaw) != 3 {
		t.Fatalf("got %d items, want 3 (codex, claude-code, antigravity); body=%s", len(itemsRaw), rec.Body.String())
	}
	for _, entry := range itemsRaw {
		obj := entry.(map[string]any)
		for _, forbidden := range []string{"image", "entrypoint", "allowedNamespaces", "modelAllowlist", "specVersion", "createdAt", "updatedAt"} {
			if _, exists := obj[forbidden]; exists {
				t.Errorf("leaked forbidden field %q in %#v", forbidden, obj)
			}
		}
		if modes, ok := obj["supportedApiModes"]; !ok || modes == nil {
			t.Errorf("supportedApiModes must be non-nil array in %#v", obj)
		}
	}

	var resp apiv1.ListHarnessesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode typed: %v", err)
	}
	if resp.Items[0].ID != testHarnessCodex || resp.Items[0].Name != "Codex" {
		t.Errorf("unexpected first item: %+v", resp.Items[0])
	}
	if resp.Items[1].ID != "claude-code" || resp.Items[1].Name != "Claude Code" || resp.Items[1].SupportedAPIModes == nil {
		t.Errorf("unexpected second item: %+v", resp.Items[1])
	}
	if resp.Items[2].ID != "antigravity" || resp.Items[2].Name != "Antigravity" || resp.Items[2].SupportedAPIModes == nil {
		t.Errorf("unexpected third item: %+v", resp.Items[2])
	}
}

func TestListPublicHarnesses_EmptyNamespaceFailClosedAndAdminFilter(t *testing.T) {
	hs := &stubHarnessStore{items: []store.Harness{
		{ID: testHarnessCodex, Builtin: true, Enabled: true},
		{ID: "antigravity", Builtin: true, Enabled: true, AllowedNamespaces: []string{"ns-a"}},
	}}
	h := NewHarnessHandlers(hs)

	// Non-admin with empty tenant namespace: restricted harness must be hidden.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/harnesses", nil)
	ctx := WithPrincipal(req.Context(), identity.Principal{ID: "u1", Role: identity.RoleUser})
	rec := httptest.NewRecorder()
	h.ListPublicHarnesses(rec, req.WithContext(ctx))
	var resp apiv1.ListHarnessesResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Items) != 1 || resp.Items[0].ID != testHarnessCodex {
		t.Fatalf("empty ns non-admin got %+v, want [codex]", resp.Items)
	}

	// Admin without ?namespace= sees both.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/harnesses", nil)
	ctx = WithPrincipal(req.Context(), identity.Principal{ID: "admin", Role: identity.RoleAdmin})
	rec = httptest.NewRecorder()
	h.ListPublicHarnesses(rec, req.WithContext(ctx))
	resp = apiv1.ListHarnessesResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Items) != 2 {
		t.Fatalf("admin without filter got %d items, want 2", len(resp.Items))
	}

	// Admin with ?namespace=ns-b sees only unrestricted codex.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/harnesses?namespace=ns-b", nil)
	rec = httptest.NewRecorder()
	h.ListPublicHarnesses(rec, req.WithContext(ctx))
	resp = apiv1.ListHarnessesResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Items) != 1 || resp.Items[0].ID != testHarnessCodex {
		t.Fatalf("admin ?namespace=ns-b got %+v, want [codex]", resp.Items)
	}
}

func TestSessionRoutePolicy_Harnesses(t *testing.T) {
	if !sessionRouteAllowed(http.MethodGet, "/api/v1/harnesses") {
		t.Fatal("GET /api/v1/harnesses should be allowed for session token")
	}
	if !sessionRouteIsClassified(http.MethodGet, "/api/v1/harnesses") {
		t.Fatal("/api/v1/harnesses should be classified")
	}
	if sessionRouteRequiresAdmin("/api/v1/harnesses") {
		t.Fatal("/api/v1/harnesses must not require admin")
	}
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		if sessionRouteAllowed(method, "/api/v1/harnesses") {
			t.Errorf("%s /api/v1/harnesses should be denied for session token", method)
		}
		if !sessionRouteIsClassified(method, "/api/v1/harnesses") {
			t.Errorf("%s /api/v1/harnesses should still be classified", method)
		}
	}
}
