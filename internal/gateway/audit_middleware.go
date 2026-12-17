package gateway

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

type namespaceAuditRecorder interface {
	RecordNamespaceAudit(ctx context.Context, rec identity.NamespaceAuditRecord) error
}

type auditScopeContextKey struct{}

// AuditScope allows handlers to attach resource identifiers and changed field names
// to the request context for NamespaceAuditMiddleware.
type AuditScope struct {
	Namespace     string
	ResourceID    string
	ResourceName  string
	ChangedFields []string
}

// SetAuditResource records target resource metadata on the request's AuditScope if present.
func SetAuditResource(ctx context.Context, resourceID, resourceName string, changedFields ...string) {
	scope, ok := ctx.Value(auditScopeContextKey{}).(*AuditScope)
	if !ok || scope == nil {
		return
	}
	if resourceID != "" {
		scope.ResourceID = resourceID
	}
	if resourceName != "" {
		scope.ResourceName = resourceName
	}
	if len(changedFields) > 0 {
		scope.ChangedFields = append([]string(nil), changedFields...)
	}
}

type auditRouteSpec struct {
	action       string
	resourceType string
	idParam      string
	queryID      string
}

var namespaceAuditRoutes = map[string]auditRouteSpec{
	"GET /api/v1/admin/tasks":                                                        {action: "admin.task.list", resourceType: "task"},
	"GET /api/v1/admin/agents":                                                       {action: "admin.agent.list", resourceType: "agent"},
	"GET /api/v1/admin/namespaces":                                                   {action: "admin.namespace.list", resourceType: "namespace"},
	"GET /api/v1/admin/sandboxes":                                                    {action: "admin.sandbox.list", resourceType: "sandbox"},
	http.MethodPost + " /api/v1/sandboxes":                                           {action: "sandbox.create", resourceType: "sandbox"},
	http.MethodDelete + " /api/v1/sandboxes/{name}":                                  {action: "sandbox.delete", resourceType: "sandbox", idParam: "name"},
	http.MethodPost + " /api/v1/sandboxes/{name}/suspend":                            {action: "sandbox.suspend", resourceType: "sandbox", idParam: "name"},
	http.MethodPost + " /api/v1/sandboxes/{name}/resume":                             {action: "sandbox.resume", resourceType: "sandbox", idParam: "name"},
	http.MethodPost + " /api/v1/sandboxes/{name}/sessions":                           {action: "session.create", resourceType: "session"},
	http.MethodDelete + " /api/v1/sandboxes/{name}/sessions/{sessionID}":             {action: "session.delete", resourceType: "session", idParam: "sessionID"},
	http.MethodPost + " /api/v1/agents":                                              {action: "agent.create", resourceType: "agent"},
	http.MethodPatch + " /api/v1/agents/{id}":                                        {action: "agent.update", resourceType: "agent", idParam: "id"},
	http.MethodDelete + " /api/v1/agents/{id}":                                       {action: "agent.delete", resourceType: "agent", idParam: "id"},
	http.MethodPut + " /api/v1/agents/{id}/memories":                                 {action: "agent_memory.upsert", resourceType: "agent_memory", idParam: "id"},
	http.MethodDelete + " /api/v1/agents/{id}/memories/{key}":                        {action: "agent_memory.delete", resourceType: "agent_memory", idParam: "key"},
	http.MethodPost + " /api/v1/threads":                                             {action: "thread.create", resourceType: "thread"},
	http.MethodPatch + " /api/v1/threads/{id}":                                       {action: "thread.update", resourceType: "thread", idParam: "id"},
	http.MethodDelete + " /api/v1/threads/{id}":                                      {action: "thread.delete", resourceType: "thread", idParam: "id"},
	http.MethodPost + " /api/v1/tasks":                                               {action: "task.create", resourceType: "task"},
	http.MethodPost + " /api/v1/tasks/{id}/cancel":                                   {action: "task.cancel", resourceType: "task", idParam: "id"},
	http.MethodDelete + " /api/v1/tasks/{id}":                                        {action: "task.delete", resourceType: "task", idParam: "id"},
	http.MethodPut + " /api/v1/credentials/{service}":                                {action: "credential.upsert", resourceType: "credential", idParam: "service"},
	http.MethodPost + " /api/v1/credentials/{service}":                               {action: "credential.upsert", resourceType: "credential", idParam: "service"},
	http.MethodPatch + " /api/v1/credentials":                                        {action: "credential.update", resourceType: "credential", queryID: "id"},
	http.MethodDelete + " /api/v1/credentials":                                       {action: "credential.delete", resourceType: "credential", queryID: "id"},
	http.MethodDelete + " /api/v1/credentials/{service}":                             {action: "credential.delete", resourceType: "credential", idParam: "service"},
	http.MethodPut + " /api/v1/git-credentials":                                      {action: "git_credential.upsert", resourceType: "git_credential"},
	http.MethodDelete + " /api/v1/git-credentials":                                   {action: "git_credential.delete", resourceType: "git_credential"},
	http.MethodPatch + " /api/v1/namespaces/{namespace}":                             {action: "namespace.update", resourceType: "namespace", idParam: "namespace"},
	http.MethodDelete + " /api/v1/namespaces/{namespace}":                            {action: "namespace.delete", resourceType: "namespace", idParam: "namespace"},
	http.MethodPatch + " /api/v1/namespaces/{namespace}/members/{userId}":            {action: "member.role_update", resourceType: "member", idParam: "userId"},
	http.MethodDelete + " /api/v1/namespaces/{namespace}/members/{userId}":           {action: "member.remove", resourceType: "member", idParam: "userId"},
	http.MethodPost + " /api/v1/namespaces/{namespace}/invitations":                  {action: "invitation.create", resourceType: "invitation"},
	http.MethodDelete + " /api/v1/namespaces/{namespace}/invitations/{invitationId}": {action: "invitation.revoke", resourceType: "invitation", idParam: "invitationId"},
	http.MethodPost + " /api/v1/invitations/accept":                                  {action: "invitation.accept", resourceType: "member"},
}

type auditStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *auditStatusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditStatusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func (w *auditStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// NamespaceAuditMiddleware records mutating namespace-scoped API operations into namespace_audit_events.
func NamespaceAuditMiddleware(recorder namespaceAuditRecorder, next http.Handler) http.Handler {
	if recorder == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			if !adminReadPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			next.ServeHTTP(w, r)
			return
		}
		if isWebSocketUpgrade(r) {
			next.ServeHTTP(w, r)
			return
		}

		scope := &AuditScope{}
		ctx := context.WithValue(r.Context(), auditScopeContextKey{}, scope)
		sw := &auditStatusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r.WithContext(ctx))

		statusCode := sw.status
		if statusCode == 0 {
			statusCode = http.StatusOK
		}
		rctx := chi.RouteContext(ctx)
		if rctx == nil {
			return
		}
		pattern := strings.TrimSuffix(rctx.RoutePattern(), "/")
		spec, ok := namespaceAuditRoutes[r.Method+" "+pattern]
		if !ok {
			return
		}

		ns := strings.TrimSpace(chi.URLParam(r, "namespace"))
		if ns == "" {
			ns = strings.TrimSpace(scope.Namespace)
		}
		if ns == "" {
			ns, _ = TenantNamespaceFromContext(ctx)
		}
		if ns == "" {
			return
		}

		outcome := identity.AuditOutcomeSucceeded
		if statusCode == http.StatusForbidden {
			outcome = identity.AuditOutcomeDenied
		} else if statusCode >= 400 {
			outcome = identity.AuditOutcomeFailed
		}
		if spec.action == "namespace.delete" && outcome == identity.AuditOutcomeSucceeded {
			return
		}

		resourceID := strings.TrimSpace(scope.ResourceID)
		if resourceID == "" && spec.idParam != "" {
			resourceID = strings.TrimSpace(chi.URLParam(r, spec.idParam))
		}
		if resourceID == "" && spec.queryID != "" {
			resourceID = strings.TrimSpace(r.URL.Query().Get(spec.queryID))
		}

		principal, _ := PrincipalFromContext(ctx)
		actorType := "user"
		if principal.TokenKind == identity.TokenKindCLI {
			actorType = "cli"
		} else if principal.ID == "" {
			actorType = "api_token"
		}

		err := recorder.RecordNamespaceAudit(context.WithoutCancel(ctx), identity.NamespaceAuditRecord{
			Namespace:        ns,
			ActorUserID:      principal.ID,
			ActorDisplayName: principal.DisplayName,
			ActorEmail:       principal.Email,
			ActorType:        actorType,
			RequestID:        strings.TrimSpace(r.Header.Get("X-Request-Id")),
			SourceIP:         strings.TrimSpace(r.RemoteAddr),
			UserAgent:        r.UserAgent(),
			Action:           spec.action,
			Outcome:          outcome,
			StatusCode:       statusCode,
			ResourceType:     spec.resourceType,
			ResourceID:       resourceID,
			ResourceName:     strings.TrimSpace(scope.ResourceName),
			ChangedFields:    scope.ChangedFields,
		})
		if err != nil {
			slog.Warn("record namespace audit event failed", "namespace", ns, "action", spec.action, "error", err)
		}
	})
}
