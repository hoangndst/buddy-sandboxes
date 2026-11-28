package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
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
		{http.MethodPost, "/api/v1/ws-tickets", true},
		{http.MethodGet, "/api/v1/credentials", true},
		{http.MethodGet, "/api/v1/credentials/", true},
		{http.MethodGet, "/api/v1/credentials/github", false},
		{http.MethodPut, "/api/v1/credentials/github", false},
		{http.MethodDelete, "/api/v1/credentials/github", false},
		{http.MethodPut, "/api/v1/git-credentials", false},
		{http.MethodDelete, "/api/v1/git-credentials", false},
		{http.MethodGet, "/api/v1/admin/users", false},
		{http.MethodPost, "/api/v1/admin/users", false},
		{http.MethodGet, "/api/v1/sandboxes", true},
		{http.MethodPost, "/api/v1/sandboxes/", true},
		{http.MethodDelete, "/api/v1/sandboxes/demo/sessions/s1", true},
		{http.MethodGet, "/api/v1/tasks", true},
		{http.MethodPost, "/api/v1/tasks/demo/cancel", true},
		{http.MethodGet, "/api/v1/tasks-extra", false},
		{http.MethodGet, "/api/v1/executions/demo/logs", true},
		{http.MethodPost, "/api/v1/agent-profiles", true},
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
	server := NewServer(Config{Auth: NewStaticTokenAuthenticator(map[string]string{"api-token": "default"})})
	registered, allowed, denied := 0, 0, 0
	err := chi.Walk(server.router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, "/api/v1") {
			return nil
		}
		registered++
		got := sessionRouteAllowed(method, route)
		if got {
			allowed++
		} else {
			denied++ // The policy's default branch explicitly denies unlisted routes.
		}
		return nil
	})
	if err != nil {
		t.Fatalf("chi.Walk failed: %v", err)
	}
	if registered == 0 || allowed == 0 || denied == 0 {
		t.Fatalf("route policy coverage incomplete: registered=%d allowed=%d default-denied=%d", registered, allowed, denied)
	}
}

func TestSessionRoutePolicyPreservesAPITokenAccessAndRestrictsTokenRevocation(t *testing.T) {
	store := &routePolicyStore{tokens: []identity.TokenRecord{{ID: "sess_1", Kind: identity.TokenKindSession}, {ID: "api_1", Kind: identity.TokenKindAPI}}}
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
		t.Fatalf("session admin request status = %d, want 403", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodPut, "/api/v1/credentials/github"); w.Code != http.StatusForbidden {
		t.Fatalf("session credential mutation status = %d, want 403", w.Code)
	}
	if w := request(identity.TokenKindSession, http.MethodDelete, "/api/v1/auth/tokens/api_1"); w.Code != http.StatusForbidden {
		t.Fatalf("session revoking API token status = %d, want 403", w.Code)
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
	if called != 3 {
		t.Fatalf("downstream calls = %d, want 3", called)
	}
	if len(store.audits) != 3 {
		t.Fatalf("denial audit events = %d, want 3", len(store.audits))
	}
	for _, event := range store.audits {
		if event.action != "auth.session.route_denied" || event.succeeded || event.actorID != "user" {
			t.Fatalf("unexpected denial audit event: %+v", event)
		}
		if strings.Count(event.target, " ") != 1 || !strings.HasPrefix(event.target, "GET /api/v1/") && !strings.HasPrefix(event.target, "PUT /api/v1/") && !strings.HasPrefix(event.target, "DELETE /api/v1/") {
			t.Fatalf("audit target must contain method and path only, got %q", event.target)
		}
	}
}
