package gateway

import (
	"context"
	"net/http"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

type authSessionStore interface {
	IssueSession(ctx context.Context, userID string) (identity.IssuedToken, time.Time, error)
	RevokeToken(ctx context.Context, userID, tokenID string) error
	Audit(ctx context.Context, actorID, action, target string, succeeded bool) error
}

type AuthSessionHandlers struct{ store authSessionStore }

func NewAuthSessionHandlers(store authSessionStore) *AuthSessionHandlers {
	return &AuthSessionHandlers{store: store}
}

func (h *AuthSessionHandlers) Create(w http.ResponseWriter, r *http.Request) {
	p, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if p.TokenKind != identity.TokenKindAPI {
		http.Error(w, "Only API tokens can create sessions", http.StatusForbidden)
		return
	}
	issued, absolute, err := h.store.IssueSession(r.Context(), p.ID)
	if err != nil {
		http.Error(w, "Unable to create session", http.StatusInternalServerError)
		return
	}
	if err := h.store.Audit(r.Context(), p.ID, "auth.session.created", issued.ID, true); err != nil {
		http.Error(w, "Unable to record session creation", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": issued.ID, "token": issued.Value, "kind": "session", "expiresAt": issued.ExpiresAt, "absoluteExpiresAt": absolute})
}

func (h *AuthSessionHandlers) RevokeCurrent(w http.ResponseWriter, r *http.Request) {
	p, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if p.TokenKind != identity.TokenKindSession {
		http.Error(w, "Only session tokens can be revoked here", http.StatusBadRequest)
		return
	}
	if err := h.store.RevokeToken(r.Context(), p.ID, p.TokenID); err != nil {
		http.Error(w, "Unable to revoke session", http.StatusInternalServerError)
		return
	}
	if err := h.store.Audit(r.Context(), p.ID, "auth.session.revoked", p.TokenID, true); err != nil {
		http.Error(w, "Unable to record session revocation", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
