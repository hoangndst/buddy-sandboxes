package gateway

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

type authSessionStoreStub struct{ revoked string }

func (s *authSessionStoreStub) IssueSession(context.Context, string) (identity.IssuedToken, time.Time, error) {
	return identity.IssuedToken{ID: "sid", Value: "bbs_secret", ExpiresAt: time.Unix(10, 0)}, time.Unix(20, 0), nil
}
func (s *authSessionStoreStub) RevokeToken(_ context.Context, _, id string) error {
	s.revoked = id
	return nil
}
func (s *authSessionStoreStub) Audit(context.Context, string, string, string, bool) error { return nil }

func TestAuthSessionHandlersRestrictMintingAndRevokeCurrent(t *testing.T) {
	store := &authSessionStoreStub{}
	h := NewAuthSessionHandlers(store)
	api := identity.Principal{ID: "user", TokenID: "api-id", TokenKind: "api"}
	r := httptest.NewRequest("POST", "/api/v1/auth/sessions", nil).WithContext(WithPrincipal(context.Background(), api))
	w := httptest.NewRecorder()
	h.Create(w, r)
	if w.Code != 201 {
		t.Fatalf("create status=%d", w.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["token"] != "bbs_secret" || body["kind"] != "session" {
		t.Fatalf("unexpected response %v", body)
	}
	session := identity.Principal{ID: "user", TokenID: "session-id", TokenKind: "session"}
	r = httptest.NewRequest("POST", "/api/v1/auth/sessions", nil).WithContext(WithPrincipal(context.Background(), session))
	w = httptest.NewRecorder()
	h.Create(w, r)
	if w.Code != 403 {
		t.Fatalf("session mint status=%d", w.Code)
	}
	r = httptest.NewRequest("DELETE", "/api/v1/auth/sessions/current", nil).WithContext(WithPrincipal(context.Background(), session))
	w = httptest.NewRecorder()
	h.RevokeCurrent(w, r)
	if w.Code != 204 || store.revoked != "session-id" {
		t.Fatalf("revoke status=%d id=%s", w.Code, store.revoked)
	}
}
