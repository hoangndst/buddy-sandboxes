package gateway

import (
	"log/slog"
	"net/http"
	"path"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

const (
	pathSegmentAPI       = "api"
	pathSegmentAdmin     = "admin"
	pathSegmentTokens    = "tokens"
	pathSegmentSandboxes = "sandboxes"
	pathSegmentSkills    = "skills"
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
			if sessionRouteRequiresAdmin(cleanedPath) && p.Role != identity.RoleAdmin {
				rejectSessionRoute(store, p, w, r)
				return
			}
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
					if token.ID == tokenID && (token.Kind == identity.TokenKindSession || token.Kind == identity.TokenKindCLI) {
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
	return sessionAuthRouteAllowed(method, path) || sessionManagementRouteAllowed(method, path) || sessionNamespaceRouteAllowed(method, path) || sessionSandboxRouteAllowed(method, path) || sessionTaskRouteAllowed(method, path) || sessionConnectorRouteAllowed(method, path)
}

func sessionAuthRouteAllowed(method, path string) bool {
	switch {
	case method == http.MethodGet && path == "/api/v1/auth/whoami":
		return true
	case method == http.MethodGet && path == "/api/v1/auth/tokens":
		return true
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/v1/auth/"+pathSegmentTokens+"/") && strings.TrimPrefix(path, "/api/v1/auth/"+pathSegmentTokens+"/") != "":
		return true
	case method == http.MethodDelete && path == "/api/v1/auth/sessions/current":
		return true
	case method == http.MethodDelete && path == "/api/v1/auth/me":
		return true
	case method == http.MethodPost && (path == "/api/v1/auth/device/authorizations/inspect" || path == "/api/v1/auth/device/authorizations/approve" || path == "/api/v1/auth/device/authorizations/deny"):
		return true
	case method == http.MethodPost && path == "/api/v1/ws-tickets":
		return true
	default:
		return false
	}
}

func sessionManagementRouteAllowed(method, path string) bool {
	switch {
	case (method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete) && (path == "/api/v1/credentials" || path == "/api/v1/credentials/"):
		return true
	case routeInGroup(path, "/api/v1/admin/users"):
		return sessionAdminUserRouteAllowed(method, path)
	case routeInGroup(path, "/api/v1/admin/provisioning"):
		return sessionAdminProvisioningRouteAllowed(method, path)
	case routeInGroup(path, "/api/v1/admin/harnesses"):
		return sessionAdminHarnessRouteAllowed(method, path)
	case routeInGroup(path, "/api/v1/admin/connector-catalog"):
		return sessionAdminCatalogRouteAllowed(method, path)
	case routeInGroup(path, "/api/v1/admin/settings"):
		return path == "/api/v1/admin/settings" && (method == http.MethodGet || method == http.MethodPatch)
	case routeInGroup(path, "/api/v1/admin/platform-instructions"):
		return (path == "/api/v1/admin/platform-instructions" && (method == http.MethodGet || method == http.MethodPut)) ||
			(path == "/api/v1/admin/platform-instructions/reset" && method == http.MethodPost)
	case routeInGroup(path, "/api/v1/admin/namespaces"):
		return sessionAdminNamespaceRouteAllowed(method, path)
	case path == "/api/v1/admin/agents" || path == "/api/v1/admin/tasks":
		return method == http.MethodGet
	case path == "/api/v1/git-credentials" && (method == http.MethodPut || method == http.MethodDelete):
		return true
	case path == "/api/v1/credentials/test-connection" && method == http.MethodPost:
		return true
	case strings.HasPrefix(path, "/api/v1/credentials/"):
		parts := strings.Split(strings.Trim(path, "/"), "/")
		return len(parts) == 4 && (method == http.MethodPut || method == http.MethodDelete)
	default:
		return false
	}
}

func sessionNamespaceRouteAllowed(method, path string) bool {
	if path == "/api/v1/invitations/accept" {
		return method == http.MethodPost
	}
	if path == "/api/v1/namespaces" || path == "/api/v1/namespaces/" {
		return method == http.MethodGet || method == http.MethodPost
	}
	if !strings.HasPrefix(path, "/api/v1/namespaces/") {
		return false
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 5 && parts[3] == "provisioning" && operationIDPattern.MatchString(parts[4]) {
		return method == http.MethodGet
	}
	// /api/v1/namespaces/{namespace}
	if len(parts) == 4 && parts[3] != "" {
		return method == http.MethodPatch || method == http.MethodDelete
	}
	const routeConnectorApprovals = "connector-approvals"
	// /api/v1/namespaces/{namespace}/members, /invitations, /audit, /connector-approvals, or /connector-grants
	if len(parts) == 5 && parts[3] != "" {
		switch parts[4] {
		case "members", "audit", routeConnectorApprovals, "connector-grants":
			return method == http.MethodGet
		case "invitations":
			return method == http.MethodGet || method == http.MethodPost
		}
		return false
	}
	// /api/v1/namespaces/{namespace}/members/{userId}, /invitations/{id}, /connector-grants/{id}, or /connector-approvals/stream
	if len(parts) == 6 && parts[3] != "" && parts[5] != "" {
		switch parts[4] {
		case "members":
			return method == http.MethodPatch || method == http.MethodDelete
		case "invitations", "connector-grants":
			return method == http.MethodDelete
		case routeConnectorApprovals:
			return parts[5] == "stream" && method == http.MethodGet
		}
	}
	// /api/v1/namespaces/{namespace}/connector-approvals/{id}/decision or /reissue
	if len(parts) == 7 && parts[3] != "" && parts[4] == routeConnectorApprovals && parts[5] != "" {
		switch parts[6] {
		case "decision", "reissue":
			return method == http.MethodPost
		}
	}
	return false
}

func sessionSandboxRouteAllowed(method, path string) bool {
	switch {
	case strings.HasPrefix(path, "/api/v1/sandboxes/"):
		return method == http.MethodGet || method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
	case path == "/api/v1/sandboxes" || path == "/api/v1/sandboxes/":
		return method == http.MethodGet || method == http.MethodPost
	case path == "/api/v1/overview" || path == "/api/v1/overview/":
		return method == http.MethodGet
	default:
		return false
	}
}

func sessionRouteRequiresAdmin(path string) bool {
	return routeInGroup(path, "/api/v1/admin/users") ||
		routeInGroup(path, "/api/v1/admin/provisioning") ||
		routeInGroup(path, "/api/v1/admin/harnesses") ||
		routeInGroup(path, "/api/v1/admin/connector-catalog") ||
		routeInGroup(path, "/api/v1/admin/settings") ||
		routeInGroup(path, "/api/v1/admin/platform-instructions") ||
		routeInGroup(path, "/api/v1/admin/namespaces") ||
		routeInGroup(path, "/api/v1/admin/agents") ||
		routeInGroup(path, "/api/v1/admin/tasks")
}

func sessionAdminProvisioningRouteAllowed(method, path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	return method == http.MethodGet && len(parts) == 5 && operationIDPattern.MatchString(parts[4])
}

func sessionAdminNamespaceRouteAllowed(method, path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	return len(parts) == 6 &&
		parts[0] == pathSegmentAPI &&
		parts[1] == "v1" &&
		parts[2] == pathSegmentAdmin &&
		parts[3] == "namespaces" &&
		parts[4] != "" &&
		parts[5] == "policy" &&
		(method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete)
}

func sessionAdminHarnessRouteAllowed(method, path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != pathSegmentAPI || parts[1] != "v1" || parts[2] != pathSegmentAdmin || parts[3] != "harnesses" {
		return false
	}
	switch len(parts) {
	case 4:
		return method == http.MethodGet || method == http.MethodPost
	case 5:
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	default:
		return false
	}
}

func sessionAdminCatalogRouteAllowed(method, path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != pathSegmentAPI || parts[1] != "v1" || parts[2] != pathSegmentAdmin || parts[3] != "connector-catalog" {
		return false
	}
	switch len(parts) {
	case 4:
		return method == http.MethodPost
	case 5:
		if parts[4] == "import" || parts[4] == "discover" || parts[4] == "bulk-import" {
			return method == http.MethodPost
		}
		return method == http.MethodPatch || method == http.MethodDelete
	case 6:
		return parts[5] == "sync" && method == http.MethodPost
	default:
		return false
	}
}

func sessionAdminUserRouteAllowed(method, path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != pathSegmentAPI || parts[1] != "v1" || parts[2] != pathSegmentAdmin || parts[3] != "users" {
		return false
	}
	switch len(parts) {
	case 4:
		return method == http.MethodGet || method == http.MethodPost
	case 5:
		return method == http.MethodPatch
	case 6:
		return (parts[5] == "role" || parts[5] == "quota") && method == http.MethodPatch || parts[5] == pathSegmentTokens && method == http.MethodPost || parts[5] == pathSegmentSandboxes && method == http.MethodGet
	case 7:
		return (parts[5] == pathSegmentTokens || parts[5] == pathSegmentSandboxes) && method == http.MethodDelete
	default:
		return false
	}
}

func sessionRouteIsClassified(method, route string) bool {
	if sessionRouteAllowed(method, route) {
		return true
	}
	switch {
	case routeInGroup(route, "/api/v1/auth"):
		return true
	case routeInGroup(route, "/api/v1/admin/users"), routeInGroup(route, "/api/v1/admin/provisioning"), routeInGroup(route, "/api/v1/admin/harnesses"), routeInGroup(route, "/api/v1/admin/connector-catalog"), routeInGroup(route, "/api/v1/admin/settings"), routeInGroup(route, "/api/v1/admin/platform-instructions"), routeInGroup(route, "/api/v1/admin/namespaces"), routeInGroup(route, "/api/v1/admin/agents"), routeInGroup(route, "/api/v1/admin/tasks"):
		return true
	case routeInGroup(route, "/api/v1/credentials"):
		return true
	case routeInGroup(route, "/api/v1/git-credentials"):
		return true
	case routeInGroup(route, "/api/v1/connector-catalog"),
		routeInGroup(route, "/api/v1/connector-credentials"),
		routeInGroup(route, "/api/v1/connectors"),
		routeInGroup(route, "/api/v1/connector-bindings"),
		routeInGroup(route, "/api/v1/connector-audit-events"):
		return true
	case routeInGroup(route, "/api/v1/ws-tickets"):
		return true
	case routeInGroup(route, "/api/v1/sandboxes"):
		return method == http.MethodGet || method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
	case routeInGroup(route, "/api/v1/overview"):
		return method == http.MethodGet
	case routeInGroup(route, "/api/v1/tasks"), routeInGroup(route, "/api/v1/executions"), routeInGroup(route, "/api/v1/agents"), routeInGroup(route, "/api/v1/skills"), routeInGroup(route, "/api/v1/threads"), routeInGroup(route, "/api/v1/schedules"), routeInGroup(route, "/api/v1/harnesses"):
		return true
	case routeInGroup(route, "/api/v1/namespaces"), routeInGroup(route, "/api/v1/invitations"):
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
	if len(parts) < 3 || parts[0] != pathSegmentAPI || parts[1] != "v1" {
		return false
	}
	switch parts[2] {
	case "tasks":
		return sessionTasksCollectionAllowed(method, parts)
	case "executions":
		return sessionExecutionRouteAllowed(method, parts)
	case pathSegmentSkills:
		return sessionSkillRouteAllowed(method, parts)
	case "agents":
		return sessionAgentRouteAllowed(method, parts)
	case "harnesses":
		return len(parts) == 3 && method == http.MethodGet
	case "threads":
		return sessionThreadRouteAllowed(method, parts)
	case "schedules":
		return sessionScheduleRouteAllowed(method, parts)
	}
	return false
}

func sessionTasksCollectionAllowed(method string, parts []string) bool {
	switch {
	case len(parts) == 3:
		return method == http.MethodGet || method == http.MethodPost
	case len(parts) == 4:
		return method == http.MethodGet || method == http.MethodDelete
	case len(parts) == 5 && parts[4] == "cancel":
		return method == http.MethodPost
	case len(parts) == 5 && parts[4] == "executions":
		return method == http.MethodGet
	default:
		return false
	}
}

func sessionExecutionRouteAllowed(method string, parts []string) bool {
	if len(parts) == 4 && method == http.MethodGet {
		return true
	}
	if len(parts) == 5 && (parts[4] == "logs" || parts[4] == "events") && method == http.MethodGet {
		return true
	}
	return len(parts) == 5 && parts[4] == "input" && method == http.MethodPost
}

func sessionSkillRouteAllowed(method string, parts []string) bool {
	switch len(parts) {
	case 3:
		return method == http.MethodGet || method == http.MethodPost
	case 4:
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	default:
		return false
	}
}

func sessionAgentRouteAllowed(method string, parts []string) bool {
	switch {
	case len(parts) == 3:
		return method == http.MethodGet || method == http.MethodPost
	case len(parts) == 4:
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	case len(parts) == 5 && parts[4] == "memories":
		return method == http.MethodGet || method == http.MethodPut
	case len(parts) == 6 && parts[4] == "memories" && parts[5] != "":
		return method == http.MethodDelete
	case len(parts) == 5 && parts[4] == pathSegmentSkills:
		return method == http.MethodGet
	case len(parts) == 6 && parts[4] == pathSegmentSkills && parts[5] != "":
		return method == http.MethodPut || method == http.MethodDelete
	default:
		return false
	}
}

func sessionThreadRouteAllowed(method string, parts []string) bool {
	switch len(parts) {
	case 3:
		return method == http.MethodGet || method == http.MethodPost
	case 4:
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	default:
		return false
	}
}

func sessionScheduleRouteAllowed(method string, parts []string) bool {
	switch {
	case len(parts) == 3:
		return method == http.MethodGet || method == http.MethodPost
	case len(parts) == 4:
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	case len(parts) == 5 && parts[4] == "trigger":
		return method == http.MethodPost
	case len(parts) == 5 && parts[4] == "runs":
		return method == http.MethodGet
	default:
		return false
	}
}

func sessionConnectorRouteAllowed(method, path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 3 || parts[0] != pathSegmentAPI || parts[1] != "v1" {
		return false
	}
	switch parts[2] {
	case "connector-catalog":
		return (len(parts) == 3 || len(parts) == 4) && method == http.MethodGet
	case "connector-credentials":
		return sessionConnectorCredentialRouteAllowed(method, parts)
	case "connectors":
		return sessionConnectorResourceRouteAllowed(method, parts)
	case "connector-bindings":
		return (len(parts) == 3 && (method == http.MethodGet || method == http.MethodPost)) ||
			(len(parts) == 4 && method == http.MethodDelete)
	case "connector-audit-events":
		return len(parts) == 3 && method == http.MethodGet
	}
	return false
}

func sessionConnectorCredentialRouteAllowed(method string, parts []string) bool {
	switch len(parts) {
	case 3:
		return method == http.MethodGet || method == http.MethodPost
	case 4:
		return method == http.MethodPatch || method == http.MethodDelete
	case 6:
		return parts[3] != "" && parts[4] == "oauth" && parts[5] == "disconnect" && method == http.MethodPost
	}
	return false
}

func sessionConnectorResourceRouteAllowed(method string, parts []string) bool {
	switch len(parts) {
	case 3:
		return method == http.MethodGet || method == http.MethodPost
	case 4:
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	case 5:
		return parts[4] == "discover-tools" && method == http.MethodPost
	case 6:
		return parts[3] != "" && parts[4] == "oauth" && parts[5] == "start" && method == http.MethodPost
	}
	return false
}
