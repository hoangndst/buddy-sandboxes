package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

type countingPrincipalAuthenticator struct {
	calls      int
	requestURI string
}

func (a *countingPrincipalAuthenticator) Authenticate(*http.Request) (string, error) {
	a.calls++
	return "tenant", nil
}

func (a *countingPrincipalAuthenticator) AuthenticatePrincipal(r *http.Request) (identity.Principal, error) {
	a.calls++
	a.requestURI = r.RequestURI
	return identity.Principal{ID: "user", Namespace: "tenant", TokenKind: identity.TokenKindSession}, nil
}

func TestForeignOriginRejectedBeforeTicketAuthentication(t *testing.T) {
	auth := &countingPrincipalAuthenticator{}
	checkOrigin := (&WSHandler{allowedOrigins: map[string]struct{}{}}).checkOrigin
	nextCalls := 0
	handler := wsTicketOriginMiddleware(checkOrigin, AuthMiddleware(auth, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalls++
	})))
	request := httptest.NewRequest(http.MethodGet, "http://api.example.test/api/v1/sandboxes/demo/exec?ticket=secret", nil)
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Connection", "keep-alive, Upgrade")
	request.Header.Set("Origin", "https://evil.example.test")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("foreign origin status=%d, want 403", response.Code)
	}
	if auth.calls != 0 || nextCalls != 0 {
		t.Fatalf("ticket authentication calls=%d and next calls=%d, want both zero", auth.calls, nextCalls)
	}
}

func TestAuthMiddlewareScrubsTicketFromRequestURI(t *testing.T) {
	auth := &countingPrincipalAuthenticator{}
	handler := wsTicketRequestScrubMiddleware(AuthMiddleware(auth, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.RequestURI, "ticket=") || strings.Contains(r.URL.RawQuery, "ticket=") {
			t.Errorf("ticket reached downstream request URI=%q query=%q", r.RequestURI, r.URL.RawQuery)
		}
		if r.URL.Query().Get("port") != "8080" {
			t.Errorf("non-ticket query parameter was lost: %q", r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusNoContent)
	})))
	request := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/demo/portforward?port=8080&ticket=secret", nil)
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Connection", "Upgrade")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("authenticated request status=%d, want 204", response.Code)
	}
	if strings.Contains(auth.requestURI, "ticket=") {
		t.Fatalf("ticket reached authenticator in RequestURI %q", auth.requestURI)
	}
}
