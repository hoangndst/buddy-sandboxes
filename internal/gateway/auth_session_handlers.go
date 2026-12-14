package gateway

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type authSessionStore interface {
	IssueSession(ctx context.Context, userID string) (identity.IssuedToken, time.Time, error)
	RevokeToken(ctx context.Context, userID, tokenID string) error
	Audit(ctx context.Context, actorID, action, target string, succeeded bool) error
}

type accountDeletionStore interface {
	DeleteUserAccount(ctx context.Context, userID string, preDBCleanup func(context.Context, []string, []string) error) error
}

type AuthSessionHandlers struct {
	store           authSessionStore
	accountDeleter  accountDeletionStore
	kubeClient      client.Client
	systemNamespace string
}

func NewAuthSessionHandlers(store authSessionStore) *AuthSessionHandlers {
	var deleter accountDeletionStore
	if d, ok := store.(accountDeletionStore); ok {
		deleter = d
	}
	return &AuthSessionHandlers{store: store, accountDeleter: deleter}
}

// SetAccountDeletion configures the account deletion store and Kubernetes Tenant CR cleanup.
func (h *AuthSessionHandlers) SetAccountDeletion(deleter accountDeletionStore, kubeClient client.Client, systemNamespace string) {
	if deleter != nil {
		h.accountDeleter = deleter
	}
	h.kubeClient = kubeClient
	h.systemNamespace = strings.TrimSpace(systemNamespace)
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

// DeleteCurrentAccount deletes the authenticated user's account, tokens, identities, and solely-owned namespaces.
func (h *AuthSessionHandlers) DeleteCurrentAccount(w http.ResponseWriter, r *http.Request) {
	p, ok := PrincipalFromContext(r.Context())
	if !ok || p.ID == "" {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if h.accountDeleter == nil {
		http.Error(w, "Account deletion is unavailable", http.StatusServiceUnavailable)
		return
	}
	err := h.accountDeleter.DeleteUserAccount(r.Context(), p.ID, func(ctx context.Context, ownedNamespaces, pendingNamespaces []string) error {
		for _, ns := range ownedNamespaces {
			if delErr := deleteNamespaceKubernetesResources(ctx, h.kubeClient, h.systemNamespace, ns); delErr != nil {
				return delErr
			}
		}
		for _, ns := range pendingNamespaces {
			if delErr := deletePendingTenantResource(ctx, h.kubeClient, h.systemNamespace, ns); delErr != nil {
				return delErr
			}
		}
		return nil
	})
	if err != nil {
		writeNamespaceStoreError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "buddy_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	w.WriteHeader(http.StatusNoContent)
}
