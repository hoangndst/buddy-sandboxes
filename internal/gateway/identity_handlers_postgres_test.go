package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func newGatewayIdentityTestStore(t *testing.T) (*identity.Store, string) {
	t.Helper()
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN is required for PostgreSQL integration tests")
	}
	db, err := store.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	userID := fmt.Sprintf("usr_gateway_auth_%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,role) VALUES($1,$2,'Gateway Auth Test','admin')`, userID, userID+"@example.com"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	cleanup := func() {
		_, _ = db.Pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, userID)
		db.Close()
	}
	t.Cleanup(cleanup)
	return identity.NewStore(db.Pool), userID
}

func TestOwnTokenListAndRevocationPostgres(t *testing.T) {
	s, userA := newGatewayIdentityTestStore(t)
	_, userB := newGatewayIdentityTestStore(t)
	apiA, err := s.IssueToken(t.Context(), userA)
	if err != nil {
		t.Fatal(err)
	}
	otherA, err := s.IssueToken(t.Context(), userA)
	if err != nil {
		t.Fatal(err)
	}
	sessionA, _, err := s.IssueSession(t.Context(), userA)
	if err != nil {
		t.Fatal(err)
	}
	apiB, err := s.IssueToken(t.Context(), userB)
	if err != nil {
		t.Fatal(err)
	}
	handlers := NewIdentityHandlers(s)
	listRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/tokens", nil)
	listRequest = listRequest.WithContext(WithPrincipal(listRequest.Context(), identity.Principal{ID: userA, TokenID: apiA.ID, TokenKind: identity.TokenKindAPI}))
	listResponse := httptest.NewRecorder()
	handlers.ListOwnTokens(listResponse, listRequest)
	if listResponse.Code != http.StatusOK {
		t.Fatalf("list tokens status=%d: %s", listResponse.Code, listResponse.Body.String())
	}
	var tokens []map[string]json.RawMessage
	if err := json.Unmarshal(listResponse.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 3 {
		t.Fatalf("user A listed %d tokens, want 3", len(tokens))
	}
	listedIDs := make(map[string]bool, len(tokens))
	for _, token := range tokens {
		var id string
		if err := json.Unmarshal(token["id"], &id); err != nil {
			t.Fatal(err)
		}
		listedIDs[id] = true
		for _, key := range []string{"token", "value", "tokenHash", "hash"} {
			if _, ok := token[key]; ok {
				t.Errorf("token response exposed %q", key)
			}
		}
	}
	if listedIDs[apiB.ID] || !listedIDs[apiA.ID] || !listedIDs[otherA.ID] || !listedIDs[sessionA.ID] {
		t.Fatalf("unexpected tokens listed: %v", listedIDs)
	}

	revoke := func(actor identity.Principal, tokenID string) *httptest.ResponseRecorder {
		router := chi.NewRouter()
		router.Delete("/api/v1/auth/tokens/{tokenID}", handlers.RevokeOwnToken)
		req := httptest.NewRequest(http.MethodDelete, "/api/v1/auth/tokens/"+tokenID, nil)
		req = req.WithContext(WithPrincipal(req.Context(), actor))
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		return resp
	}
	actorA := identity.Principal{ID: userA, TokenKind: identity.TokenKindAPI}
	ownerSession := identity.Principal{ID: userA, TokenKind: identity.TokenKindSession}
	if response := revoke(ownerSession, apiB.ID); response.Code != http.StatusNotFound {
		t.Fatalf("user A revoking user B token status=%d, want 404", response.Code)
	}
	if _, err := s.Authenticate(t.Context(), apiB.Value); err != nil {
		t.Fatalf("user B token stopped working: %v", err)
	}
	if response := revoke(identity.Principal{ID: userA, TokenKind: identity.TokenKindSession}, apiA.ID); response.Code != http.StatusNotFound {
		t.Fatalf("session revoking API token status=%d, want 404", response.Code)
	}
	if _, err := s.Authenticate(t.Context(), apiA.Value); err != nil {
		t.Fatalf("API token stopped working after rejected session revoke: %v", err)
	}
	if response := revoke(identity.Principal{ID: userA, TokenKind: identity.TokenKindSession}, sessionA.ID); response.Code != http.StatusNoContent {
		t.Fatalf("session revocation status=%d, want 204", response.Code)
	}
	if _, err := s.Authenticate(t.Context(), sessionA.Value); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("revoked session error=%v, want unauthorized", err)
	}
	if response := revoke(actorA, apiA.ID); response.Code != http.StatusForbidden {
		t.Fatalf("API credential owner revocation status=%d, want 403", response.Code)
	}
	if _, err := s.Authenticate(t.Context(), apiA.Value); err != nil {
		t.Fatalf("API token stopped working after rejected owner revoke: %v", err)
	}
	if _, err := s.Authenticate(t.Context(), otherA.Value); err != nil {
		t.Fatalf("other user A token stopped working: %v", err)
	}
}

func TestRevokeCurrentSessionMakesBearerUnauthorizedPostgres(t *testing.T) {
	s, userID := newGatewayIdentityTestStore(t)
	issued, _, err := s.IssueSession(t.Context(), userID)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewAuthSessionHandlers(s)
	request := httptest.NewRequest(http.MethodDelete, "/api/v1/auth/sessions/current", nil)
	request = request.WithContext(WithPrincipal(request.Context(), identity.Principal{
		ID: userID, TokenID: issued.ID, TokenKind: identity.TokenKindSession,
	}))
	response := httptest.NewRecorder()
	handler.RevokeCurrent(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("revoke current status=%d: %s", response.Code, response.Body.String())
	}
	if _, err := s.Authenticate(t.Context(), issued.Value); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("revoked bearer error=%v, want unauthorized", err)
	}
}
