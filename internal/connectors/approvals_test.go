package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEvaluateToolPolicyDecision(t *testing.T) {
	connRules := []ToolRule{
		{Name: "get_*", Effect: EffectAllow},
		{Name: "delete_*", Effect: EffectAsk},
		{Name: "delete_prod", Effect: EffectDeny},
	}
	bindRules := []ToolRule{
		{Name: "*", Effect: EffectAllow},
		{Name: "get_secret", Effect: EffectAsk},
	}

	cases := []struct {
		tool    string
		want    string
		visible bool
	}{
		{"get_issue", EffectAllow, true},
		{"get_secret", EffectAsk, true},
		{"delete_issue", EffectAsk, true},
		{"delete_prod", EffectDeny, false},
		{"unknown_tool", EffectDeny, false},
		{"", EffectDeny, false},
	}
	for _, tc := range cases {
		if got := EvaluateToolPolicyDecision(connRules, bindRules, tc.tool); got != tc.want {
			t.Errorf("EvaluateToolPolicyDecision(%q) = %q, want %q", tc.tool, got, tc.want)
		}
		if got := ToolVisibleInList(connRules, bindRules, tc.tool); got != tc.visible {
			t.Errorf("ToolVisibleInList(%q) = %v, want %v", tc.tool, got, tc.visible)
		}
		wantAllow := tc.want == EffectAllow
		if got := EvaluateToolPolicy(connRules, bindRules, tc.tool); got != wantAllow {
			t.Errorf("EvaluateToolPolicy(%q) = %v, want %v", tc.tool, got, wantAllow)
		}
	}
	if err := ValidateToolRules(connRules); err != nil {
		t.Fatalf("ValidateToolRules rejected valid ask rule: %v", err)
	}
}

func TestClassifySuggestedToolEffect(t *testing.T) {
	tr := true
	fl := false
	cases := []struct {
		name string
		ann  *DiscoveredToolAnnotations
		want string
	}{
		{"get_issue", &DiscoveredToolAnnotations{DestructiveHint: &tr, ReadOnlyHint: &tr}, EffectAsk},
		{"custom_mystery", &DiscoveredToolAnnotations{ReadOnlyHint: &tr}, EffectAllow},
		{"delete_project", &DiscoveredToolAnnotations{DestructiveHint: &fl}, EffectAsk},
		{"list_and_delete", nil, EffectAsk},
		{"list_projects", nil, EffectAllow},
		{"get_user", nil, EffectAllow},
		{"search_docs", nil, EffectAllow},
		{"create_issue", nil, EffectAsk},
		{"ambiguous_op", nil, EffectAsk},
		{"", nil, EffectAsk},
	}
	for _, tc := range cases {
		if got := ClassifySuggestedToolEffect(tc.name, tc.ann); got != tc.want {
			t.Errorf("ClassifySuggestedToolEffect(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestComputeArgumentsDigestAndPreview(t *testing.T) {
	d1, p1 := ComputeArgumentsDigestAndPreview(map[string]any{"b": 2, "a": 1})
	d2, _ := ComputeArgumentsDigestAndPreview(map[string]any{"a": 1, "b": 2})
	if d1 != d2 || len(d1) != 64 {
		t.Fatalf("expected identical 64-hex SHA-256 digests, got %q vs %q", d1, d2)
	}
	if string(p1) != `{"a":1,"b":2}` {
		t.Fatalf("expected canonical preview, got %s", p1)
	}

	large := map[string]any{"data": strings.Repeat("x", MaxApprovalArgumentsPreviewBytes+100)}
	dLarge, pLarge := ComputeArgumentsDigestAndPreview(large)
	if len(dLarge) != 64 {
		t.Fatalf("expected 64-hex digest for large args, got %q", dLarge)
	}
	var marker map[string]any
	if err := json.Unmarshal(pLarge, &marker); err != nil {
		t.Fatalf("truncated preview must be valid JSON: %v", err)
	}
	if marker["_truncated"] != true {
		t.Fatalf("expected _truncated=true placeholder, got %v", marker)
	}
}

type fakeApprovalStore struct {
	mu      sync.Mutex
	byID    map[string]ToolApproval
	busy    bool
	active  bool
	resolve string
	granted bool
}

func (f *fakeApprovalStore) HasActiveToolGrant(_ context.Context, _, _, _, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.granted, nil
}

func (f *fakeApprovalStore) ClaimToolApproval(_ context.Context, req ApprovalRequest) (ToolApproval, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy {
		return ToolApproval{}, ErrApprovalInProgress
	}
	appr := ToolApproval{
		ID:               "appr_test1",
		RequestID:        ApprovalRequestIDPrefix + "test1",
		Namespace:        req.Namespace,
		ExecutionID:      req.ExecutionID,
		TaskID:           req.TaskID,
		ConnectorID:      req.ConnectorID,
		ConnectorSlug:    req.ConnectorSlug,
		ToolName:         req.ToolName,
		ArgumentsDigest:  req.ArgumentsDigest,
		ArgumentsPreview: req.ArgumentsPreview,
		Status:           ApprovalStatusPending,
		ExpiresAt:        req.ExpiresAt,
	}
	if f.resolve != "" {
		appr.Status = f.resolve
	}
	if f.byID == nil {
		f.byID = map[string]ToolApproval{}
	}
	f.byID[appr.ID] = appr
	return appr, nil
}

func (f *fakeApprovalStore) GetToolApproval(_ context.Context, _, id string) (ToolApproval, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	appr, ok := f.byID[id]
	if !ok {
		return ToolApproval{}, ErrNotFound
	}
	return appr, nil
}

func (f *fakeApprovalStore) ResolveToolApproval(_ context.Context, _, id, status, _, _ string) (ToolApproval, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	appr := f.byID[id]
	appr.Status = status
	f.byID[id] = appr
	return appr, nil
}

func (f *fakeApprovalStore) CancelOrExpireToolApproval(_ context.Context, id, status, _ string) (ToolApproval, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	appr := f.byID[id]
	appr.Status = status
	f.byID[id] = appr
	return appr, nil
}

func (f *fakeApprovalStore) VerifyActiveForApproval(_ context.Context, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active, nil
}

func (f *fakeApprovalStore) ExpireStaleToolApprovals(_ context.Context) (int, error) {
	return 0, nil
}

type fakeAuditSink struct {
	mu     sync.Mutex
	events []AuditEvent
}

func (s *fakeAuditSink) WriteAuditEvent(_ context.Context, e AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
	return nil
}

type fakeSingleResolver struct {
	conn    Connector
	binding Binding
}

func (r *fakeSingleResolver) ResolveConnectorAndBinding(_ context.Context, _, _ string, _ Capability) (Connector, Binding, error) {
	return r.conn, r.binding, nil
}

type fakeSingleAuth struct {
	cap Capability
}

func (a *fakeSingleAuth) AuthenticateToken(_ context.Context, _ string) (Capability, error) {
	return a.cap, nil
}

type rtFunc func(*http.Request) (*http.Response, error)

func (fn rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestBrokerMCPAskApprovalFlows(t *testing.T) {
	cases := []struct {
		name        string
		granted     bool
		active      bool
		resolve     string
		wantCalled  bool
		wantErrCode int
	}{
		{"standing_grant_allows_without_card", true, false, "", true, 0},
		{"approved_forwards_upstream", false, true, ApprovalStatusApproved, true, 0},
		{"approved_inactive_blocks", false, false, ApprovalStatusApproved, false, jsonRPCErrorApprovalDenied},
		{"denied_blocks", false, true, ApprovalStatusDenied, false, jsonRPCErrorApprovalDenied},
		{"superseded_blocks", false, true, ApprovalStatusSuperseded, false, jsonRPCErrorApprovalDenied},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			audit := &fakeAuditSink{}
			approvals := &fakeApprovalStore{granted: tc.granted, active: tc.active, resolve: tc.resolve}
			b := NewBroker(BrokerConfig{
				Authenticator: &fakeSingleAuth{cap: Capability{
					ID: "cap-1", Namespace: "ns-1", ExecutionID: "exec-1", TaskID: "task-1",
					ExpiresAt: time.Now().Add(time.Minute),
				}},
				Resolver: &fakeSingleResolver{
					conn:    Connector{ID: "c-1", Slug: "gh", Kind: KindMCP, Enabled: true, UpstreamURL: "https://example.com/mcp", AllowedTools: []ToolRule{{Name: "delete_issue", Effect: EffectAsk}}},
					binding: Binding{Enabled: true, AllowedTools: []ToolRule{{Name: "*", Effect: EffectAllow}}},
				},
				Audit:     audit,
				Approvals: approvals,
				TransportFactory: func(string) http.RoundTripper {
					return rtFunc(func(*http.Request) (*http.Response, error) {
						called = true
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": []string{"application/json"}},
							Body:       io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`)),
						}, nil
					})
				},
			})

			body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"delete_issue","arguments":{"id":42}}}`
			req := httptest.NewRequest(http.MethodPost, "/mcp/gh", bytes.NewBufferString(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Buddy-Connector-Token", "tok")
			rec := httptest.NewRecorder()
			b.ServeHTTP(rec, req)

			if called != tc.wantCalled {
				t.Fatalf("upstream called = %v, want %v (body=%s)", called, tc.wantCalled, rec.Body.String())
			}
			if tc.wantErrCode != 0 {
				var resp struct {
					Error *struct {
						Code int `json:"code"`
					} `json:"error"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Error == nil {
					t.Fatalf("expected JSON-RPC error, got %s", rec.Body.String())
				}
				if resp.Error.Code != tc.wantErrCode {
					t.Fatalf("error code = %d, want %d", resp.Error.Code, tc.wantErrCode)
				}
			}
		})
	}
}

func TestApprovalCursorAndExpiryTiers(t *testing.T) {
	if got := ApprovalExpiryForMode(ApprovalAttentionForeground); got != 30*time.Minute {
		t.Fatalf("foreground expiry = %v, want 30m", got)
	}
	if got := ApprovalExpiryForMode(ApprovalAttentionBackground); got != 3*time.Hour {
		t.Fatalf("background expiry = %v, want 3h", got)
	}
	now := time.Now().UTC().Truncate(time.Nanosecond)
	cur := encodeApprovalCursor(now, "appr_123")
	gotTS, gotID, err := decodeApprovalCursor(cur)
	if err != nil {
		t.Fatalf("decodeApprovalCursor: %v", err)
	}
	if !gotTS.Equal(now) || gotID != "appr_123" {
		t.Fatalf("decoded cursor = (%v, %q), want (%v, appr_123)", gotTS, gotID, now)
	}
	if _, _, err := decodeApprovalCursor("not-valid-base64!!!"); err == nil {
		t.Fatalf("expected error on invalid cursor")
	}
}
