package gateway

import (
	"log/slog"
	"net/http"
	"path"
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
		cleanedPath, ok := canonicalRequestPath(r)
		if !ok {
			rejectSessionRoute(store, p, w, r)
			return
		}
		if sessionRouteAllowed(r.Method, cleanedPath) {
			if r.Method == http.MethodDelete && strings.HasPrefix(cleanedPath, "/api/v1/auth/tokens/") {
				tokenID := chi.URLParam(r, "tokenID")
				if tokenID == "" {
					tokenID = strings.TrimPrefix(cleanedPath, "/api/v1/auth/tokens/")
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

// canonicalRequestPath rejects encoded separators and dot segments before
// authorization decisions. Chi's CleanPath changes its route path, but leaves
// URL.Path intact, so policy checks must validate and normalize the request URL.
func canonicalRequestPath(r *http.Request) (string, bool) {
	escaped := strings.ToLower(r.URL.EscapedPath())
	if strings.Contains(escaped, "%2e") || strings.Contains(escaped, "%2f") {
		return "", false
	}
	cleaned := path.Clean(r.URL.Path)
	if r.URL.Path != cleaned && r.URL.Path != cleaned+"/" {
		return "", false
	}
	return cleaned, true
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

func sessionRouteIsClassified(method, route string) bool {
	if sessionRouteAllowed(method, route) {
		return true
	}
	switch {
	case routeInGroup(route, "/api/v1/auth"):
		return true
	case routeInGroup(route, "/api/v1/admin/users"):
		return true
	case routeInGroup(route, "/api/v1/credentials"):
		return true
	case routeInGroup(route, "/api/v1/git-credentials"):
		return true
	case routeInGroup(route, "/api/v1/ws-tickets"):
		return true
	case routeInGroup(route, "/api/v1/sandboxes"):
		return method == http.MethodGet || method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
	case routeInGroup(route, "/api/v1/tasks"), routeInGroup(route, "/api/v1/executions"), routeInGroup(route, "/api/v1/agent-profiles"):
		return true
	default:
		return false
	}
}

func routeInGroup(route, group string) bool {
	return route == group || strings.HasPrefix(route, group+"/")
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
		return len(parts) == 3 && method == http.MethodGet || len(parts) == 4 && method == http.MethodGet
	}
	return false
}
