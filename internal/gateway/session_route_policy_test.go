package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type routePolicyStore struct {
	IdentityDataStore
	tokens []identity.TokenRecord
	audits []routePolicyAudit
}

type routePolicyAudit struct {
	actorID, action, target string
	succeeded               bool
}

func (s *routePolicyStore) ListTokens(_ context.Context, _ string, _ bool) ([]identity.TokenRecord, error) {
	return s.tokens, nil
}

func (s *routePolicyStore) Audit(_ context.Context, actorID, action, target string, succeeded bool) error {
	s.audits = append(s.audits, routePolicyAudit{actorID: actorID, action: action, target: target, succeeded: succeeded})
	return nil
}

func TestSessionRoutePolicyCoverage(t *testing.T) {
	cases := []struct {
		method, path string
		allowed      bool
	}{
		{http.MethodGet, "/api/v1/auth/whoami", true},
		{http.MethodGet, "/api/v1/auth/tokens", true},
		{http.MethodDelete, "/api/v1/auth/sessions/current", true},
		{http.MethodDelete, "/api/v1/auth/me", true},
		{http.MethodDelete, "/api/v1/namespaces/buddy-abc", true},
		{http.MethodPost, "/api/v1/ws-tickets", true},
		{http.MethodGet, "/api/v1/credentials", true},
		{http.MethodGet, "/api/v1/credentials/", true},
		{http.MethodPatch, "/api/v1/credentials", true},
		{http.MethodPatch, "/api/v1/credentials/", true},
		{http.MethodGet, "/api/v1/credentials/github", false},
		{http.MethodPut, "/api/v1/credentials/github", true},
		{http.MethodDelete, "/api/v1/credentials/github", true},
		{http.MethodPut, "/api/v1/git-credentials", true},
		{http.MethodDelete, "/api/v1/git-credentials", true},
		{http.MethodGet, "/api/v1/admin/users", true},
		{http.MethodPost, "/api/v1/admin/users", true},
		{http.MethodGet, "/api/v1/admin/provisioning/op_aaaaaaaaaaaaaaaaaaaaaaaaaa", true},
		{http.MethodPatch, "/api/v1/admin/users/user_1234567890123456/role", true},
		{http.MethodDelete, "/api/v1/admin/users/user_1234567890123456/sandboxes/demo", true},
		{http.MethodPost, "/api/v1/agents", true},
		{http.MethodGet, "/api/v1/sandboxes", true},
		{http.MethodPost, "/api/v1/sandboxes/", true},
		{http.MethodGet, "/api/v1/overview", true},
		{http.MethodDelete, "/api/v1/sandboxes/demo/sessions/s1", true},
		{http.MethodGet, "/api/v1/tasks", true},
		{http.MethodPost, "/api/v1/tasks/demo/cancel", true},
		{http.MethodGet, "/api/v1/tasks-extra", false},
		{http.MethodGet, "/api/v1/executions/demo/logs", true},
		{http.MethodGet, "/api/v1/agents", true},
		{http.MethodDelete, "/api/v1/tasks/demo", true},
		{http.MethodGet, "/api/v1/other", false},
		{http.MethodPost, "/api/v1/auth/sessions", false},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			if got := sessionRouteAllowed(tc.method, tc.path); got != tc.allowed {
				t.Fatalf("sessionRouteAllowed() = %v, want %v", got, tc.allowed)
			}
		})
	}
}

func TestSessionRoutePolicyCoversRegisteredRoutes(t *testing.T) {
	server := NewServer(Config{
		Auth:                NewStaticTokenAuthenticator(map[string]string{"api-token": "default"}),
		IdentityStore:       newMemIdentityStore(),
		GitHubOAuthHandlers: &GitHubOAuthHandlers{},
		TaskStore:           newMemTaskStore(),
		Credentials:         http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}),
	})
	registered := 0
	err := chi.Walk(server.router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/v1") {
			return nil
		}
		registered++
		if !sessionRouteIsClassified(method, route) {
			t.Errorf("route has no session allow or deny policy: %s %s", method, route)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("chi.Walk failed: %v", err)
	}
	if registered == 0 {
		t.Fatal("no API routes were registered")
	}
}

func TestSessionRoutePolicyCoverageRejectsUnknownAPIGroup(t *testing.T) {
	if sessionRouteIsClassified(http.MethodPost, "/api/v1/new-api-group") {
		t.Fatal("unknown API route group was classified instead of requiring an explicit policy")
	}
}

type sessionRouteTestAuthenticator struct{}

func (sessionRouteTestAuthenticator) Authenticate(*http.Request) (string, error) {
	return "tenant", nil
}

func (sessionRouteTestAuthenticator) AuthenticatePrincipal(*http.Request) (identity.Principal, error) {
	return identity.Principal{ID: "user", Namespace: "tenant", Role: identity.RoleAdmin, TokenID: "session", TokenKind: identity.TokenKindSession}, nil
}

func TestSessionRoutePolicyRejectsTraversalOnRealRouter(t *testing.T) {
	sensitiveCalls := 0
	scheme := setupTestScheme(t)
	server := NewServer(Config{
		Auth:          sessionRouteTestAuthenticator{},
		IdentityStore: newMemIdentityStore(),
		Client:        fake.NewClientBuilder().WithScheme(scheme).Build(),
		Credentials: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			sensitiveCalls++
			w.WriteHeader(http.StatusNoContent)
		}),
	})
	paths := []string{
		"/api/v1/sandboxes/../admin/users/",
		"/api/v1/sandboxes/./admin/users/",
		"/api/v1/sandboxes//../admin/users/",
		"/api/v1/sandboxes/%2e%2e/admin/users/",
		"/api/v1/sandboxes/demo%2f..%2fadmin/users/",
		"/api/v1/%73andboxes/../admin/users/",
		"/api/v1/sandboxes/../credentials/openai",
		"/api/v1/sandboxes/../auth/tokens/tok_0123456789abcdef",
	}
	for _, target := range paths {
		t.Run(target, func(t *testing.T) {
			req := requestWithRawTarget(target)
			resp := httptest.NewRecorder()
			server.router.ServeHTTP(resp, req)
			if resp.Code == http.StatusOK || resp.Code == http.StatusNoContent {
				t.Fatalf("traversal request %q reached a successful handler", target)
			}
		})
	}
	for _, target := range []string{"/api/v1/credentials/", "/api/v1/sandboxes/"} {
		t.Run("valid trailing slash "+target, func(t *testing.T) {
			req := requestWithRawTarget(target)
			resp := httptest.NewRecorder()
			server.router.ServeHTTP(resp, req)
			if resp.Code == http.StatusForbidden {
				t.Fatalf("valid trailing slash %q was rejected", target)
			}
		})
	}
	if sensitiveCalls != 1 {
		t.Fatalf("credential handler calls=%d, want only the valid trailing-slash request", sensitiveCalls)
	}
}

func requestWithRawTarget(target string) *http.Request {
	u, err := url.ParseRequestURI(target)
	if err != nil {
		panic(err)
	}
	return &http.Request{Method: http.MethodGet, URL: u, Header: make(http.Header), RequestURI: target}
}

func TestCanonicalRequestPath(t *testing.T) {
	for _, tc := range []struct {
		path  string
		valid bool
	}{
		{path: "/api/v1/sandboxes/", valid: true},
		{path: "/api/v1/credentials/", valid: true},
		{path: "/api/v1/sandboxes/../admin/users", valid: false},
		{path: "/api/v1/sandboxes//admin/users", valid: false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req := requestWithRawTarget(tc.path)
			_, valid := canonicalRequestPath(req)
			if valid != tc.valid {
				t.Fatalf("canonicalRequestPath valid=%v, want %v", valid, tc.valid)
			}
		})
	}
	for _, raw := range []string{"/api/v1/sandboxes/%2e%2e/admin", "/api/v1/sandboxes/a%2fb"} {
		t.Run(raw, func(t *testing.T) {
			req := requestWithRawTarget(raw)
			if _, valid := canonicalRequestPath(req); valid {
				t.Fatalf("canonicalRequestPath accepted escaped traversal %q", raw)
			}
		})
	}
}

func TestSessionRoutePolicyPreservesAPITokenAccessAndRestrictsTokenRevocation(t *testing.T) {
	store := &routePolicyStore{tokens: []identity.TokenRecord{{ID: "sess_1", Kind: identity.TokenKindSession}, {ID: "cli_1", Kind: identity.TokenKindCLI}, {ID: "api_1", Kind: identity.TokenKindAPI}}}
	called := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called++; w.WriteHeader(http.StatusNoContent) })
	policy := SessionRoutePolicy(store, next)
	request := func(kind, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil).WithContext(WithPrincipal(context.Background(), identity.Principal{ID: "user", TokenKind: kind}))
		w := httptest.NewRecorder()
		policy.ServeHTTP(w, req)
		return w
	}

	if w := request(identity.TokenKindSession, http.MethodGet, "/api/v1/admin/users"); w.Code != http.StatusForbidden {
		t.Fatalf("session admin request without admin role status = %d, want 403", w.Code)
	}
	adminRequest := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil).WithContext(WithPrincipal(context.Background(), identity.Principal{ID: "admin", Role: identity.RoleAdmin, TokenKind: identity.TokenKindSession}))
		w := httptest.NewRecorder()
		policy.ServeHTTP(w, req)
		return w
	}
	if w := adminRequest(http.MethodGet, "/api/v1/admin/users"); w.Code != http.StatusNoContent {
		t.Fatalf("admin session request status = %d, want 204", w.Code)
	}
	if w := adminRequest(http.MethodDelete, "/api/v1/admin/users/user_123/sandboxes/demo"); w.Code != http.StatusNoContent {
		t.Fatalf("admin session delete sandbox status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodGet, "/api/v1/agents"); w.Code != http.StatusNoContent {
		t.Fatalf("non-admin session list agents status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodPost, "/api/v1/agents"); w.Code != http.StatusNoContent {
		t.Fatalf("non-admin session create agent status = %d, want 204", w.Code)
	}
	if w := adminRequest(http.MethodPost, "/api/v1/agents"); w.Code != http.StatusNoContent {
		t.Fatalf("admin session create agent status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodPatch, "/api/v1/agents/agent-1"); w.Code != http.StatusNoContent {
		t.Fatalf("session patch agent status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodDelete, "/api/v1/agents/agent-1"); w.Code != http.StatusNoContent {
		t.Fatalf("session delete agent status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodPut, "/api/v1/credentials/github"); w.Code != http.StatusNoContent {
		t.Fatalf("session credential mutation status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodDelete, "/api/v1/auth/tokens/api_1"); w.Code != http.StatusForbidden {
		t.Fatalf("session revoking API token status = %d, want 403", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodDelete, "/api/v1/auth/tokens/cli_1"); w.Code != http.StatusNoContent {
		t.Fatalf("session revoking CLI token status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodGet, "/api/v1/namespaces/buddy-alice/connector-approvals"); w.Code != http.StatusNoContent {
		t.Fatalf("session list connector approvals status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodPost, "/api/v1/namespaces/buddy-alice/connector-approvals/appr_1/decision"); w.Code != http.StatusNoContent {
		t.Fatalf("session decide connector approval status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodDelete, "/api/v1/namespaces/buddy-alice/connector-approvals/appr_1/decision"); w.Code != http.StatusForbidden {
		t.Fatalf("session delete connector approval decision status = %d, want 403", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodPost, "/api/v1/namespaces/buddy-alice/connector-approvals/appr_1/reissue"); w.Code != http.StatusNoContent {
		t.Fatalf("session reissue connector approval status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodGet, "/api/v1/namespaces/buddy-alice/connector-grants"); w.Code != http.StatusNoContent {
		t.Fatalf("session list connector grants status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodDelete, "/api/v1/namespaces/buddy-alice/connector-grants/grant_1"); w.Code != http.StatusNoContent {
		t.Fatalf("session revoke connector grant status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodGet, "/api/v1/namespaces/buddy-alice/connector-approvals/stream"); w.Code != http.StatusNoContent {
		t.Fatalf("session stream connector approvals status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodDelete, "/api/v1/auth/tokens/sess_1"); w.Code != http.StatusNoContent {
		t.Fatalf("session revoking session token status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindAPI, http.MethodPut, "/api/v1/credentials/github"); w.Code != http.StatusNoContent {
		t.Fatalf("API credential mutation status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindAPI, http.MethodGet, "/api/v1/admin/users"); w.Code != http.StatusNoContent {
		t.Fatalf("API admin request status = %d, want 204", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodGet, "/api/v1/admin/provisioning/op_aaaaaaaaaaaaaaaaaaaaaaaaaa"); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin session provisioning status = %d, want 403", w.Code)
	}
	if called != 18 {
		t.Fatalf("downstream calls = %d, want 18", called)
	}
	if len(store.audits) != 4 {
		t.Fatalf("denial audit events = %d, want 4", len(store.audits))
	}
	for _, event := range store.audits {
		if event.action != "auth.session.route_denied" || event.succeeded || event.actorID != "user" {
			t.Fatalf("unexpected denial audit event: %+v", event)
		}
		if strings.Count(event.target, " ") != 1 || !strings.HasPrefix(event.target, "GET /api/v1/") && !strings.HasPrefix(event.target, "POST /api/v1/") && !strings.HasPrefix(event.target, "PUT /api/v1/") && !strings.HasPrefix(event.target, "DELETE /api/v1/") {
			t.Fatalf("audit target must contain method and path only, got %q", event.target)
		}
	}
}

func TestSessionTaskRouteAllowsExecutionInputAndSkills(t *testing.T) {
	allowed := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/executions/exec-123/input"},
		{http.MethodGet, "/api/v1/skills"},
		{http.MethodPost, "/api/v1/skills"},
		{http.MethodGet, "/api/v1/skills/lint-rules"},
		{http.MethodPatch, "/api/v1/skills/lint-rules"},
		{http.MethodDelete, "/api/v1/skills/lint-rules"},
		{http.MethodPost, "/api/v1/credentials/test-connection"},
	}
	for _, tc := range allowed {
		if !sessionRouteAllowed(tc.method, tc.path) {
			t.Fatalf("expected session route allowed for %s %s", tc.method, tc.path)
		}
	}
	for _, p := range []string{"/api/v1/admin/agents", "/api/v1/admin/tasks"} {
		if !sessionRouteIsClassified(http.MethodGet, p) {
			t.Fatalf("expected %s to be classified", p)
		}
	}

	denied := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/executions/exec-123/input"},
		{http.MethodDelete, "/api/v1/executions/exec-123/input"},
		{http.MethodDelete, "/api/v1/skills"},
		{http.MethodPost, "/api/v1/skills/lint-rules"},
		{http.MethodGet, "/api/v1/skills/lint-rules/extra"},
	}
	for _, tc := range denied {
		if sessionRouteAllowed(tc.method, tc.path) {
			t.Fatalf("expected session route denied for %s %s", tc.method, tc.path)
		}
	}
}

func TestSessionRoutePolicyAdminNamespacePolicy(t *testing.T) {
	store := &routePolicyStore{}
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	policy := SessionRoutePolicy(store, next)
	target := "/api/v1/admin/namespaces/buddy-alice/policy"

	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		if !sessionRouteIsClassified(method, target) {
			t.Fatalf("expected %s %s to be classified", method, target)
		}
		adminReq := httptest.NewRequest(method, target, nil).WithContext(
			WithPrincipal(context.Background(), identity.Principal{
				ID: "admin", Role: identity.RoleAdmin, TokenKind: identity.TokenKindSession,
			}),
		)
		adminRR := httptest.NewRecorder()
		policy.ServeHTTP(adminRR, adminReq)
		if adminRR.Code != http.StatusNoContent {
			t.Fatalf("admin session %s %s status=%d, want 204", method, target, adminRR.Code)
		}

		userReq := httptest.NewRequest(method, target, nil).WithContext(
			WithPrincipal(context.Background(), identity.Principal{
				ID: "user", Role: identity.RoleUser, TokenKind: identity.TokenKindSession,
			}),
		)
		userRR := httptest.NewRecorder()
		policy.ServeHTTP(userRR, userReq)
		if userRR.Code != http.StatusForbidden {
			t.Fatalf("non-admin session %s %s status=%d, want 403", method, target, userRR.Code)
		}
	}

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, target},
		{http.MethodGet, target + "/extra"},
		{http.MethodGet, "/api/v1/admin/namespaces"},
	} {
		if sessionRouteAllowed(tc.method, tc.path) {
			t.Fatalf("expected %s %s to be denied", tc.method, tc.path)
		}
	}
}
