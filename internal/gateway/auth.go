package gateway

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

type contextKey string

const (
	tenantNamespaceKey   contextKey = "tenantNamespace"
	namespaceRoleKey     contextKey = "namespaceRole"
	principalKey         contextKey = "principal"
	roleAdmin                       = identity.RoleAdmin
	HeaderBuddyNamespace            = "X-Buddy-Namespace"
)

var (
	ErrUnauthorized = errors.New("unauthorized: missing or invalid authentication token")
)

const (
	errVerifyNamespaceMembership = "Unable to verify namespace membership"
	errForbiddenNamespaceMember  = "Forbidden: not a member of requested namespace"
)

// Authenticator validates request credentials and returns the assigned tenant namespace.
type Authenticator interface {
	Authenticate(r *http.Request) (string, error)
}

type PrincipalAuthenticator interface {
	AuthenticatePrincipal(r *http.Request) (identity.Principal, error)
}

type NamespaceMembershipResolver interface {
	ResolveNamespaceMembership(ctx context.Context, namespace, userID string) (identity.NamespaceMembership, error)
}

type UserNamespaceLister interface {
	ListUserNamespaces(ctx context.Context, userID string) ([]identity.NamespaceSummary, error)
}

type DatabaseTokenAuthenticator struct {
	store *identity.Store
}

func NewDatabaseTokenAuthenticator(store *identity.Store) *DatabaseTokenAuthenticator {
	return &DatabaseTokenAuthenticator{store: store}
}

func (a *DatabaseTokenAuthenticator) ResolveNamespaceMembership(ctx context.Context, namespace, userID string) (identity.NamespaceMembership, error) {
	return a.store.ResolveActiveNamespaceMembership(ctx, namespace, userID)
}

func (a *DatabaseTokenAuthenticator) ListUserNamespaces(ctx context.Context, userID string) ([]identity.NamespaceSummary, error) {
	return a.store.ListUserNamespaces(ctx, userID)
}

func (a *DatabaseTokenAuthenticator) Authenticate(r *http.Request) (string, error) {
	principal, err := a.AuthenticatePrincipal(r)
	return principal.Namespace, err
}

func (a *DatabaseTokenAuthenticator) AuthenticatePrincipal(r *http.Request) (identity.Principal, error) {
	token := bearerToken(r)
	if token == "" && r.URL.Query().Get("ticket") != "" {
		if !isWebSocketUpgrade(r) {
			return identity.Principal{}, ErrUnauthorized
		}
		purpose, target, ok := wsTicketTarget(r)
		if !ok {
			return identity.Principal{}, ErrUnauthorized
		}
		return a.store.RedeemWSTicket(r.Context(), r.URL.Query().Get("ticket"), purpose, target)
	}
	return a.store.Authenticate(r.Context(), token)
}

func wsTicketTarget(r *http.Request) (string, string, bool) {
	path, ok := canonicalRequestPath(r)
	if !ok {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 4 || parts[0] != pathSegmentAPI || parts[1] != "v1" || parts[2] != pathSegmentSandboxes {
		return "", "", false
	}
	name := parts[3]
	switch {
	case len(parts) == 5 && parts[4] == "exec":
		return identity.WSPurposePTY, name, true
	case len(parts) == 5 && parts[4] == "portforward":
		port := r.URL.Query().Get("port")
		if port == "" {
			return "", "", false
		}
		return identity.WSPurposePortForward, name + ":" + port, true
	case len(parts) == 7 && parts[4] == "sessions" && parts[6] == "stream":
		lease, mode, follow := "0", "rw", "1"
		if r.URL.Query().Get("take_lease") == queryTrue {
			lease = "1"
		}
		if r.URL.Query().Get("mode") == "ro" {
			mode = "ro"
		}
		if r.URL.Query().Get("follow") == queryFalse {
			follow = "0"
		}
		return identity.WSPurposeSessionStream, name + "/" + parts[5] + "|lease=" + lease + "|mode=" + mode + "|follow=" + follow, true
	default:
		return "", "", false
	}
}

func isWebSocketUpgrade(r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	for _, value := range strings.Split(r.Header.Get("Connection"), ",") {
		if strings.EqualFold(strings.TrimSpace(value), "upgrade") {
			return true
		}
	}
	return false
}

// wsTicketOriginMiddleware validates browser origin before authentication can
// atomically consume a one-time ticket.
func wsTicketOriginMiddleware(checkOrigin func(http.ResponseWriter, *http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if bearerToken(r) == "" && r.URL.Query().Has("ticket") && isWebSocketUpgrade(r) {
			if _, _, ok := wsTicketTarget(r); ok && (checkOrigin == nil || !checkOrigin(w, r)) {
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func wsTicketRequestScrubMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("ticket") {
			cleanURL := *r.URL
			query := cleanURL.Query()
			query.Del("ticket")
			cleanURL.RawQuery = query.Encode()
			r.RequestURI = cleanURL.RequestURI()
		}
		next.ServeHTTP(w, r)
	})
}

// StaticTokenAuthenticator maps static pre-shared bearer tokens to Kubernetes namespaces.
type StaticTokenAuthenticator struct {
	tokens map[string]string // token -> namespace
}

// NewStaticTokenAuthenticator creates a token authenticator with the provided mapping.
func NewStaticTokenAuthenticator(tokens map[string]string) *StaticTokenAuthenticator {
	return &StaticTokenAuthenticator{tokens: tokens}
}

// Authenticate extracts the token from Authorization header and resolves namespace.
func (a *StaticTokenAuthenticator) Authenticate(r *http.Request) (string, error) {
	token := bearerToken(r)

	if token == "" {
		return "", ErrUnauthorized
	}

	namespace, ok := a.tokens[token]
	if !ok {
		return "", ErrUnauthorized
	}

	return namespace, nil
}

func bearerToken(r *http.Request) string {
	value := r.Header.Get("Authorization")
	if strings.HasPrefix(value, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(value, "Bearer "))
	}
	return ""
}

// WithTenantNamespace injects the resolved tenant namespace into the context.
func WithTenantNamespace(ctx context.Context, namespace string) context.Context {
	return context.WithValue(ctx, tenantNamespaceKey, namespace)
}

// TenantNamespaceFromContext extracts the tenant namespace from the context.
func TenantNamespaceFromContext(ctx context.Context) (string, bool) {
	ns, ok := ctx.Value(tenantNamespaceKey).(string)
	return ns, ok
}

// WithNamespaceRole injects the principal's role in the active namespace into the context.
func WithNamespaceRole(ctx context.Context, role string) context.Context {
	return context.WithValue(ctx, namespaceRoleKey, role)
}

// NamespaceRoleFromContext extracts the principal's role in the active namespace.
func NamespaceRoleFromContext(ctx context.Context) (string, bool) {
	role, ok := ctx.Value(namespaceRoleKey).(string)
	return role, ok
}

func effectiveNamespaceRole(ctx context.Context, principal identity.Principal, ns string) string {
	if role, ok := NamespaceRoleFromContext(ctx); ok && role != "" {
		return role
	}
	if principal.Role == roleAdmin {
		return identity.NamespaceRoleOwner
	}
	if ns != "" && principal.Namespace == ns {
		return identity.NamespaceRoleOwner
	}
	return ""
}

func canManageActiveNamespace(ctx context.Context, principal identity.Principal) bool {
	if principal.Role == roleAdmin {
		return true
	}
	ns, _ := TenantNamespaceFromContext(ctx)
	return identity.CanManageNamespaceResources(effectiveNamespaceRole(ctx, principal, ns))
}

func WithPrincipal(ctx context.Context, principal identity.Principal) context.Context {
	return context.WithValue(ctx, principalKey, principal)
}

func PrincipalFromContext(ctx context.Context) (identity.Principal, bool) {
	principal, ok := ctx.Value(principalKey).(identity.Principal)
	return principal, ok
}

func requestTokenID(r *http.Request) string {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		return ""
	}
	return principal.TokenID
}

// AuthMiddleware wraps an http.Handler with token-to-namespace authentication.
func AuthMiddleware(auth Authenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if principalAuth, ok := auth.(PrincipalAuthenticator); ok {
			principal, err := principalAuth.AuthenticatePrincipal(r)
			if err != nil {
				http.Error(w, ErrUnauthorized.Error(), http.StatusUnauthorized)
				return
			}
			activeNS, nsRole, status, msg := resolveActiveNamespace(r, auth, principal)
			if status != 0 {
				http.Error(w, msg, status)
				return
			}
			if activeNS == "" && principal.Namespace != "" {
				principal.Namespace = ""
			}
			ctx = WithPrincipal(ctx, principal)
			ctx = WithTenantNamespace(ctx, activeNS)
			if nsRole != "" {
				ctx = WithNamespaceRole(ctx, nsRole)
			}
		} else {
			namespace, err := auth.Authenticate(r)
			if err != nil {
				http.Error(w, ErrUnauthorized.Error(), http.StatusUnauthorized)
				return
			}
			ctx = WithTenantNamespace(ctx, namespace)
		}
		if r.URL.Query().Has("ticket") {
			cleanURL := *r.URL
			query := cleanURL.Query()
			query.Del("ticket")
			cleanURL.RawQuery = query.Encode()
			r = r.Clone(ctx)
			r.URL = &cleanURL
			r.RequestURI = cleanURL.RequestURI()
		} else {
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

func resolveActiveNamespace(r *http.Request, auth Authenticator, principal identity.Principal) (string, string, int, string) {
	requested := strings.TrimSpace(r.Header.Get(HeaderBuddyNamespace))
	resolver, hasResolver := auth.(NamespaceMembershipResolver)
	if requested != "" {
		if hasResolver {
			membership, err := resolver.ResolveNamespaceMembership(r.Context(), requested, principal.ID)
			if err != nil {
				if errors.Is(err, identity.ErrMembershipNotFound) {
					return "", "", http.StatusForbidden, errForbiddenNamespaceMember
				}
				return "", "", http.StatusServiceUnavailable, errVerifyNamespaceMembership
			}
			return membership.Namespace, membership.Role, 0, ""
		}
		if principal.Namespace != requested && principal.Role != roleAdmin {
			return "", "", http.StatusForbidden, errForbiddenNamespaceMember
		}
		if principal.Namespace == requested {
			return requested, identity.NamespaceRoleOwner, 0, ""
		}
		return requested, "", 0, ""
	}
	isTicketAuth := bearerToken(r) == "" && r.URL.Query().Get("ticket") != ""
	activeNS := strings.TrimSpace(principal.Namespace)
	if activeNS != "" {
		if !hasResolver {
			return activeNS, identity.NamespaceRoleOwner, 0, ""
		}
		membership, err := resolver.ResolveNamespaceMembership(r.Context(), activeNS, principal.ID)
		if err == nil {
			return membership.Namespace, membership.Role, 0, ""
		}
		if !errors.Is(err, identity.ErrMembershipNotFound) {
			return "", "", http.StatusServiceUnavailable, errVerifyNamespaceMembership
		}
		if isTicketAuth {
			return "", "", http.StatusForbidden, errForbiddenNamespaceMember
		}
	}
	if isTicketAuth {
		return "", "", 0, ""
	}
	if lister, ok := auth.(UserNamespaceLister); ok && principal.ID != "" {
		namespaces, err := lister.ListUserNamespaces(r.Context(), principal.ID)
		if err != nil {
			return "", "", http.StatusServiceUnavailable, errVerifyNamespaceMembership
		}
		for _, candidate := range namespaces {
			if candidate.Name == "" || candidate.Name == activeNS {
				continue
			}
			if !hasResolver {
				return candidate.Name, candidate.Role, 0, ""
			}
			membership, err := resolver.ResolveNamespaceMembership(r.Context(), candidate.Name, principal.ID)
			if err == nil {
				return membership.Namespace, membership.Role, 0, ""
			}
			if !errors.Is(err, identity.ErrMembershipNotFound) {
				return "", "", http.StatusServiceUnavailable, errVerifyNamespaceMembership
			}
		}
	}
	return "", "", 0, ""
}
