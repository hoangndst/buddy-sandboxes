package gateway

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

// SessionRoutePolicy restricts session credentials at the API boundary, before
// handlers or proxies can change the request context.
func SessionRoutePolicy(store IdentityDataStore, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := PrincipalFromContext(r.Context())
		if !ok || p.TokenKind != identity.TokenKindSession {
			next.ServeHTTP(w, r)
			return
		}
		if sessionRouteAllowed(r.Method, r.URL.Path) {
			if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/auth/tokens/") {
				tokenID := chi.URLParam(r, "tokenID")
				if tokenID == "" {
					tokenID = strings.TrimPrefix(r.URL.Path, "/api/v1/auth/tokens/")
				}
				tokens, err := store.ListTokens(r.Context(), p.ID, true)
				if err != nil {
					http.Error(w, "Unable to verify token", http.StatusInternalServerError)
					return
				}
				ownedSession := false
				for _, token := range tokens {
					if token.ID == tokenID && token.Kind == identity.TokenKindSession {
						ownedSession = true
						break
					}
				}
				if !ownedSession {
					rejectSessionRoute(store, p, w, r)
					return
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		rejectSessionRoute(store, p, w, r)
	})
}

func rejectSessionRoute(store IdentityDataStore, p identity.Principal, w http.ResponseWriter, r *http.Request) {
	slog.Warn("session route denied", "method", r.Method, "path", r.URL.Path)
	if store != nil {
		if err := store.Audit(r.Context(), p.ID, "auth.session.route_denied", r.Method+" "+r.URL.Path, false); err != nil {
			slog.Error("failed to record session route denial", "method", r.Method, "path", r.URL.Path)
		}
	}
	http.Error(w, "Forbidden", http.StatusForbidden)
}

func sessionRouteAllowed(method, path string) bool {
	switch {
	case method == http.MethodGet && path == "/api/v1/auth/whoami":
		return true
	case method == http.MethodGet && path == "/api/v1/auth/tokens":
		return true
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/v1/auth/tokens/") && strings.TrimPrefix(path, "/api/v1/auth/tokens/") != "":
		return true
	case method == http.MethodDelete && path == "/api/v1/auth/sessions/current":
		return true
	case method == http.MethodPost && path == "/api/v1/ws-tickets":
		return true
	case method == http.MethodGet && (path == "/api/v1/credentials" || path == "/api/v1/credentials/"):
		return true
	case strings.HasPrefix(path, "/api/v1/sandboxes/"):
		return method == http.MethodGet || method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
	case path == "/api/v1/sandboxes" || path == "/api/v1/sandboxes/":
		return method == http.MethodGet || method == http.MethodPost
	default:
		return sessionTaskRouteAllowed(method, path)
	}
}

func sessionTaskRouteAllowed(method, path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 3 || parts[0] != "api" || parts[1] != "v1" {
		return false
	}
	switch parts[2] {
	case "tasks":
		switch {
		case len(parts) == 3:
			return method == http.MethodGet || method == http.MethodPost
		case len(parts) == 4:
			return method == http.MethodGet || method == http.MethodDelete
		case len(parts) == 5 && parts[4] == "cancel":
			return method == http.MethodPost
		case len(parts) == 5 && parts[4] == "executions":
			return method == http.MethodGet
		}
	case "executions":
		return len(parts) == 4 && method == http.MethodGet || len(parts) == 5 && parts[4] == "logs" && method == http.MethodGet
	case "agent-profiles":
		return len(parts) == 3 && (method == http.MethodGet || method == http.MethodPost) || len(parts) == 4 && method == http.MethodGet
	}
	return false
}
