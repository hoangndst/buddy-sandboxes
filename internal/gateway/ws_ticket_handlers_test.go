package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/sessions"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const sessionStreamTicketRequest = `{"purpose":"session-stream","targetId":"sandbox/session-1|lease=0|mode=rw|follow=1"}`

func TestIssueWSTicketRequiresApprovedCredentialAndValidTarget(t *testing.T) {
	issuer := &wsTicketIssuerStub{}
	handler := NewWSTicketHandlers(issuer, &Server{})
	apiRequest := httptest.NewRequest(http.MethodPost, "/api/v1/ws-tickets", strings.NewReader(sessionStreamTicketRequest))
	apiRequest.Header.Set("Content-Type", "application/json")
	apiRequest = apiRequest.WithContext(WithPrincipal(apiRequest.Context(), identity.Principal{
		ID: "user-1", Namespace: "tenant", TokenID: "api-1", TokenKind: identity.TokenKindAPI,
	}))
	apiResponse := httptest.NewRecorder()
	handler.Issue(apiResponse, apiRequest)
	if apiResponse.Code != http.StatusForbidden {
		t.Fatalf("API token ticket issuance returned %d, want 403", apiResponse.Code)
	}
	cliRequest := httptest.NewRequest(http.MethodPost, "/api/v1/ws-tickets", strings.NewReader(`{"purpose":"pty","targetId":""}`))
	cliRequest.Header.Set("Content-Type", "application/json")
	cliRequest = cliRequest.WithContext(WithPrincipal(cliRequest.Context(), identity.Principal{
		ID: "user-1", Namespace: "tenant", TokenID: "cli-1", TokenKind: identity.TokenKindCLI,
	}))
	cliResponse := httptest.NewRecorder()
	handler.Issue(cliResponse, cliRequest)
	if cliResponse.Code != http.StatusBadRequest {
		t.Fatalf("invalid CLI ticket target returned %d, want 400", cliResponse.Code)
	}

	badTarget := `{"purpose":"session-stream","targetId":"not-a-valid-target"}`
	badRequest := httptest.NewRequest(http.MethodPost, "/api/v1/ws-tickets", strings.NewReader(badTarget))
	badRequest.Header.Set("Content-Type", "application/json")
	badRequest = badRequest.WithContext(WithPrincipal(badRequest.Context(), identity.Principal{
		ID: "user-1", Namespace: "tenant", TokenID: "session-1", TokenKind: identity.TokenKindSession,
	}))
	badResponse := httptest.NewRecorder()
	handler.Issue(badResponse, badRequest)
	if badResponse.Code != http.StatusBadRequest {
		t.Fatalf("bad target ticket issuance returned %d, want 400", badResponse.Code)
	}
	if issuer.issued != 0 {
		t.Fatalf("ticket issuer called %d times for invalid requests", issuer.issued)
	}
}

type wsTicketSessionStoreStub struct {
	session *sessions.Session
	err     error
}

func (s wsTicketSessionStoreStub) GetSession(context.Context, string) (*sessions.Session, error) {
	return s.session, s.err
}

type wsTicketIssuerStub struct {
	issued int
	target string
}

func (s *wsTicketIssuerStub) IssueWSTicket(_ context.Context, _, _, _, target string) (identity.WSTicket, error) {
	s.issued++
	s.target = target
	return identity.WSTicket{Value: "wst_test", ExpiresAt: time.Now().Add(30 * time.Second)}, nil
}

func TestIssueSessionStreamTicketAllowsTerminalSessionStates(t *testing.T) {
	for _, state := range []apiv1.SessionState{apiv1.SessionStateCompleted, apiv1.SessionStateFailed} {
		t.Run(string(state), func(t *testing.T) {
			issuer := &wsTicketIssuerStub{}
			scheme := setupTestScheme(t)
			sandbox := &sandboxesv1alpha1.Sandbox{
				ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant"},
				Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning},
			}
			server := &Server{client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(sandbox).Build()}
			handler := NewWSTicketHandlers(issuer, server)
			handler.sessionStore = wsTicketSessionStoreStub{session: &sessions.Session{
				ID: "session-1", Namespace: "tenant", SandboxName: "sandbox", State: state,
			}}

			req := httptest.NewRequest(http.MethodPost, "/api/v1/ws-tickets", strings.NewReader(sessionStreamTicketRequest))
			req.Header.Set("Content-Type", "application/json")
			req = req.WithContext(WithPrincipal(req.Context(), identity.Principal{
				ID: "user-1", Namespace: "tenant", TokenID: "token-1", TokenKind: identity.TokenKindSession,
			}))
			resp := httptest.NewRecorder()

			handler.Issue(resp, req)

			if resp.Code != http.StatusCreated {
				t.Fatalf("ticket issuance returned %d: %s", resp.Code, resp.Body.String())
			}
			if issuer.issued != 1 || issuer.target != "sandbox/session-1|lease=0|mode=rw|follow=1" {
				t.Fatalf("ticket issuer called %d times with target %q", issuer.issued, issuer.target)
			}
		})
	}
}

func TestIssueSessionStreamTicketStillChecksSessionOwnership(t *testing.T) {
	issuer := &wsTicketIssuerStub{}
	scheme := setupTestScheme(t)
	sandbox := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant"},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning},
	}
	server := &Server{client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(sandbox).Build()}
	handler := NewWSTicketHandlers(issuer, server)
	handler.sessionStore = wsTicketSessionStoreStub{session: &sessions.Session{
		ID: "session-1", Namespace: "other-tenant", SandboxName: "sandbox", State: apiv1.SessionStateCompleted,
	}}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/ws-tickets", strings.NewReader(sessionStreamTicketRequest))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(WithPrincipal(req.Context(), identity.Principal{
		ID: "user-1", Namespace: "tenant", TokenID: "token-1", TokenKind: identity.TokenKindSession,
	}))
	resp := httptest.NewRecorder()

	handler.Issue(resp, req)

	if resp.Code != http.StatusNotFound {
		t.Fatalf("ticket issuance returned %d, want 404: %s", resp.Code, resp.Body.String())
	}
	if issuer.issued != 0 {
		t.Fatalf("ticket issued %d times for a session owned by another namespace", issuer.issued)
	}
}

func TestIssueSessionStreamTicketHandlesMissingSession(t *testing.T) {
	issuer := &wsTicketIssuerStub{}
	scheme := setupTestScheme(t)
	sandbox := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant"},
		Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning},
	}
	server := &Server{client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(sandbox).Build()}
	handler := NewWSTicketHandlers(issuer, server)
	handler.sessionStore = wsTicketSessionStoreStub{err: fmt.Errorf("not found")}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/ws-tickets", strings.NewReader(sessionStreamTicketRequest))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(WithPrincipal(req.Context(), identity.Principal{
		ID: "user-1", Namespace: "tenant", TokenID: "token-1", TokenKind: identity.TokenKindSession,
	}))
	resp := httptest.NewRecorder()

	handler.Issue(resp, req)

	if resp.Code != http.StatusNotFound {
		t.Fatalf("ticket issuance returned %d, want 404: %s", resp.Code, resp.Body.String())
	}
	if issuer.issued != 0 {
		t.Fatalf("ticket issued %d times for a missing session", issuer.issued)
	}
}

func TestIssueSessionStreamTicketRejectsMismatchedSandboxUID(t *testing.T) {
	for _, tc := range []struct {
		name       string
		sessionUID string
	}{
		{name: "previous sandbox uid", sessionUID: "uid-old"},
		{name: "legacy empty uid", sessionUID: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issuer := &wsTicketIssuerStub{}
			scheme := setupTestScheme(t)
			sandbox := &sandboxesv1alpha1.Sandbox{
				ObjectMeta: metav1.ObjectMeta{Name: "sandbox", Namespace: "tenant", UID: "uid-new"},
				Status:     sandboxesv1alpha1.SandboxStatus{Phase: sandboxesv1alpha1.SandboxPhaseRunning},
			}
			server := &Server{client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(sandbox).Build()}
			handler := NewWSTicketHandlers(issuer, server)
			handler.sessionStore = wsTicketSessionStoreStub{session: &sessions.Session{
				ID: "session-1", Namespace: "tenant", SandboxName: "sandbox", SandboxUID: tc.sessionUID, State: apiv1.SessionStateRunning,
			}}

			req := httptest.NewRequest(http.MethodPost, "/api/v1/ws-tickets", strings.NewReader(sessionStreamTicketRequest))
			req.Header.Set("Content-Type", "application/json")
			req = req.WithContext(WithPrincipal(req.Context(), identity.Principal{
				ID: "user-1", Namespace: "tenant", TokenID: "token-1", TokenKind: identity.TokenKindSession,
			}))
			resp := httptest.NewRecorder()

			handler.Issue(resp, req)

			if resp.Code != http.StatusNotFound {
				t.Fatalf("ticket issuance returned %d, want 404: %s", resp.Code, resp.Body.String())
			}
			if issuer.issued != 0 {
				t.Fatalf("ticket issued %d times for mismatched sandbox UID", issuer.issued)
			}
		})
	}
}
