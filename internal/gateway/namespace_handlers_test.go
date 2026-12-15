package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/agents"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	pkgstore "github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type memNamespaceStore struct {
	memberships map[string]identity.NamespaceMembership
	namespaces  map[string][]identity.NamespaceSummary
	members     map[string][]identity.NamespaceMember
	invitations map[string]identity.NamespaceInvitation
	previews    map[string]identity.NamespaceInvitationPreview
}

func newMemNamespaceStore() *memNamespaceStore {
	return &memNamespaceStore{
		memberships: make(map[string]identity.NamespaceMembership),
		namespaces:  make(map[string][]identity.NamespaceSummary),
		members:     make(map[string][]identity.NamespaceMember),
		invitations: make(map[string]identity.NamespaceInvitation),
		previews:    make(map[string]identity.NamespaceInvitationPreview),
	}
}

func membershipKey(ns, userID string) string { return ns + "|" + userID }

func (m *memNamespaceStore) GetNamespaceMembership(_ context.Context, namespace, userID string) (identity.NamespaceMembership, error) {
	item, ok := m.memberships[membershipKey(namespace, userID)]
	if !ok {
		return identity.NamespaceMembership{}, identity.ErrMembershipNotFound
	}
	return item, nil
}

func (m *memNamespaceStore) ListUserNamespaces(_ context.Context, userID string) ([]identity.NamespaceSummary, error) {
	return m.namespaces[userID], nil
}

func (m *memNamespaceStore) UpdateNamespaceDisplayName(_ context.Context, namespace, displayName, actorID string) (identity.NamespaceSummary, error) {
	mem, ok := m.memberships[membershipKey(namespace, actorID)]
	if !ok {
		return identity.NamespaceSummary{}, identity.ErrMembershipNotFound
	}
	if !identity.CanManageNamespaceResources(mem.Role) {
		return identity.NamespaceSummary{}, identity.ErrForbiddenNamespaceAction
	}
	return identity.NamespaceSummary{Name: namespace, DisplayName: displayName, Role: mem.Role}, nil
}

func (m *memNamespaceStore) ListNamespaceMembers(_ context.Context, namespace string) ([]identity.NamespaceMember, error) {
	return m.members[namespace], nil
}

func (m *memNamespaceStore) UpdateNamespaceMemberRole(_ context.Context, namespace, targetUserID, nextRole, actorID string) (identity.NamespaceMember, error) {
	actor, ok := m.memberships[membershipKey(namespace, actorID)]
	if !ok {
		return identity.NamespaceMember{}, identity.ErrMembershipNotFound
	}
	if actor.Role != identity.NamespaceRoleOwner {
		return identity.NamespaceMember{}, identity.ErrForbiddenNamespaceAction
	}
	return identity.NamespaceMember{UserID: targetUserID, Role: nextRole}, nil
}

func (m *memNamespaceStore) RemoveNamespaceMember(_ context.Context, namespace, targetUserID, actorID string) error {
	actor, ok := m.memberships[membershipKey(namespace, actorID)]
	if !ok {
		return identity.ErrMembershipNotFound
	}
	target, ok := m.memberships[membershipKey(namespace, targetUserID)]
	if !ok {
		return identity.ErrMembershipNotFound
	}
	if !identity.CanRemoveNamespaceMember(actor.Role, target.Role, targetUserID == actorID) {
		return identity.ErrForbiddenNamespaceAction
	}
	delete(m.memberships, membershipKey(namespace, targetUserID))
	return nil
}

func (m *memNamespaceStore) CreateNamespaceInvitation(_ context.Context, namespace, invitedEmail, role, invitedBy string, ttl time.Duration) (identity.NamespaceInvitation, string, error) {
	actor, ok := m.memberships[membershipKey(namespace, invitedBy)]
	if !ok {
		return identity.NamespaceInvitation{}, "", identity.ErrMembershipNotFound
	}
	if !identity.CanInviteNamespaceRole(actor.Role, role) {
		return identity.NamespaceInvitation{}, "", identity.ErrForbiddenNamespaceAction
	}
	inv := identity.NamespaceInvitation{
		ID:           "inv_test_1",
		Namespace:    namespace,
		InvitedEmail: invitedEmail,
		Role:         role,
		InvitedBy:    invitedBy,
		ExpiresAt:    time.Now().Add(ttl),
		CreatedAt:    time.Now(),
	}
	m.invitations[inv.ID] = inv
	return inv, "raw-token-1", nil
}

func (m *memNamespaceStore) ListNamespaceInvitations(_ context.Context, namespace string) ([]identity.NamespaceInvitation, error) {
	var out []identity.NamespaceInvitation
	for _, inv := range m.invitations {
		if inv.Namespace == namespace {
			out = append(out, inv)
		}
	}
	return out, nil
}

func (m *memNamespaceStore) RevokeNamespaceInvitation(_ context.Context, namespace, invitationID, actorID string) error {
	actor, ok := m.memberships[membershipKey(namespace, actorID)]
	if !ok {
		return identity.ErrMembershipNotFound
	}
	if !identity.CanManageNamespaceResources(actor.Role) {
		return identity.ErrForbiddenNamespaceAction
	}
	if _, ok := m.invitations[invitationID]; !ok {
		return identity.ErrInvitationNotFound
	}
	delete(m.invitations, invitationID)
	return nil
}

func (m *memNamespaceStore) VerifyNamespaceInvitation(_ context.Context, rawToken string) (identity.NamespaceInvitationPreview, error) {
	p, ok := m.previews[rawToken]
	if !ok {
		return identity.NamespaceInvitationPreview{}, identity.ErrInvitationNotFound
	}
	return p, nil
}

func (m *memNamespaceStore) AcceptNamespaceInvitation(_ context.Context, rawToken string, principal identity.Principal) (identity.NamespaceMembership, error) {
	p, ok := m.previews[rawToken]
	if !ok {
		return identity.NamespaceMembership{}, identity.ErrInvitationNotFound
	}
	if p.InvitedEmail != principal.Email {
		return identity.NamespaceMembership{}, identity.ErrInvitationEmailMismatch
	}
	mem := identity.NamespaceMembership{Namespace: p.Namespace, UserID: principal.ID, Role: p.Role, CreatedAt: time.Now()}
	m.memberships[membershipKey(p.Namespace, principal.ID)] = mem
	return mem, nil
}

func (m *memNamespaceStore) DeleteNamespace(ctx context.Context, namespace, actorID string, preDBCleanup func(context.Context) error) error {
	mem, ok := m.memberships[membershipKey(namespace, actorID)]
	if !ok {
		return identity.ErrMembershipNotFound
	}
	if mem.Role != identity.NamespaceRoleOwner {
		return identity.ErrForbiddenNamespaceAction
	}
	if preDBCleanup != nil {
		if err := preDBCleanup(ctx); err != nil {
			return err
		}
	}
	delete(m.namespaces, namespace)
	return nil
}

type membershipResolverAuth struct {
	principal identity.Principal
	store     *memNamespaceStore
}

func (a membershipResolverAuth) Authenticate(r *http.Request) (string, error) {
	p, err := a.AuthenticatePrincipal(r)
	return p.Namespace, err
}

func (a membershipResolverAuth) AuthenticatePrincipal(_ *http.Request) (identity.Principal, error) {
	return a.principal, nil
}

func (a membershipResolverAuth) ResolveNamespaceMembership(ctx context.Context, namespace, userID string) (identity.NamespaceMembership, error) {
	return a.store.GetNamespaceMembership(ctx, namespace, userID)
}

func TestAuthMiddlewareXBuddyNamespaceSwitching(t *testing.T) {
	store := newMemNamespaceStore()
	store.memberships[membershipKey("ns-home", "usr-1")] = identity.NamespaceMembership{Namespace: "ns-home", UserID: "usr-1", Role: identity.NamespaceRoleOwner}
	store.memberships[membershipKey("ns-shared", "usr-1")] = identity.NamespaceMembership{Namespace: "ns-shared", UserID: "usr-1", Role: identity.NamespaceRoleMember}

	auth := membershipResolverAuth{
		principal: identity.Principal{ID: "usr-1", Email: "u1@example.com", Namespace: "ns-home", Role: identity.RoleUser},
		store:     store,
	}

	var gotNS, gotRole string
	handler := AuthMiddleware(auth, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotNS, _ = TenantNamespaceFromContext(r.Context())
		gotRole, _ = NamespaceRoleFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	// Default namespace without header.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || gotNS != "ns-home" || gotRole != identity.NamespaceRoleOwner {
		t.Fatalf("default ns: code=%d ns=%q role=%q", rec.Code, gotNS, gotRole)
	}

	// Switch to shared namespace via X-Buddy-Namespace.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	req.Header.Set(HeaderBuddyNamespace, "ns-shared")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || gotNS != "ns-shared" || gotRole != identity.NamespaceRoleMember {
		t.Fatalf("switched ns: code=%d ns=%q role=%q", rec.Code, gotNS, gotRole)
	}

	// Non-member namespace returns 403 Forbidden.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes", nil)
	req.Header.Set(HeaderBuddyNamespace, "ns-other")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-member namespace, got %d", rec.Code)
	}

	// Removed default-namespace member gets cleared principal.Namespace so agent visibility fails closed.
	delete(store.memberships, membershipKey("ns-home", "usr-1"))
	var clearedPrincipal identity.Principal
	var clearedNS string
	removedHandler := AuthMiddleware(auth, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clearedPrincipal, _ = PrincipalFromContext(r.Context())
		clearedNS, _ = TenantNamespaceFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	req = httptest.NewRequest(http.MethodGet, "/api/v1/agents", nil)
	rec = httptest.NewRecorder()
	removedHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || clearedNS != "" || clearedPrincipal.Namespace != "" {
		t.Fatalf("expected cleared namespace on removed member, got code=%d ns=%q principal.ns=%q", rec.Code, clearedNS, clearedPrincipal.Namespace)
	}
	if agents.CanViewAgent(clearedPrincipal, clearedNS, &pkgstore.Agent{OwnerKind: agents.OwnerKindNamespace, OwnerNamespace: "ns-home"}) {
		t.Fatal("removed member must not retain view access to former default namespace agents")
	}
}

func TestNamespaceHandlersAndSessionRoutePolicy(t *testing.T) {
	store := newMemNamespaceStore()
	store.memberships[membershipKey("ns-1", "usr-owner")] = identity.NamespaceMembership{Namespace: "ns-1", UserID: "usr-owner", Role: identity.NamespaceRoleOwner}
	store.memberships[membershipKey("ns-1", "usr-member")] = identity.NamespaceMembership{Namespace: "ns-1", UserID: "usr-member", Role: identity.NamespaceRoleMember}
	store.previews["tok-valid"] = identity.NamespaceInvitationPreview{
		Namespace:    "ns-1",
		InvitedEmail: "bob@example.com",
		Role:         identity.NamespaceRoleMember,
		ExpiresAt:    time.Now().Add(time.Hour),
	}

	nh := NewNamespaceHandlers(store)
	r := chi.NewRouter()
	r.Get("/api/v1/invitations/verify", nh.VerifyInvitation)
	r.Route("/api/v1/namespaces/{namespace}", func(ns chi.Router) {
		ns.Patch("/", nh.UpdateNamespace)
		ns.Post("/invitations", nh.CreateInvitation)
	})
	r.Post("/api/v1/invitations/accept", nh.AcceptInvitation)

	// Member cannot rename namespace -> 403.
	body, _ := json.Marshal(apiv1.UpdateNamespaceRequest{DisplayName: "Team"})
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/namespaces/ns-1", bytes.NewReader(body))
	req = req.WithContext(WithPrincipal(req.Context(), identity.Principal{ID: "usr-member", Role: identity.RoleUser}))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for member namespace rename, got %d", rec.Code)
	}

	// Owner can invite -> 201.
	invBody, _ := json.Marshal(apiv1.CreateNamespaceInvitationRequest{Email: "bob@example.com", Role: identity.NamespaceRoleMember})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/namespaces/ns-1/invitations", bytes.NewReader(invBody))
	req = req.WithContext(WithPrincipal(req.Context(), identity.Principal{ID: "usr-owner", Role: identity.RoleUser}))
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for owner invite, got %d: %s", rec.Code, rec.Body.String())
	}

	// SessionRoutePolicy allows session tokens on /api/v1/namespaces and /api/v1/invitations/accept.
	for _, tc := range []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodGet, "/api/v1/namespaces", true},
		{http.MethodPatch, "/api/v1/namespaces/ns-1", true},
		{http.MethodGet, "/api/v1/namespaces/ns-1/members", true},
		{http.MethodPost, "/api/v1/namespaces/ns-1/invitations", true},
		{http.MethodDelete, "/api/v1/namespaces/ns-1/invitations/inv_1", true},
		{http.MethodPost, "/api/v1/invitations/accept", true},
	} {
		if got := sessionRouteAllowed(tc.method, tc.path); got != tc.want {
			t.Errorf("sessionRouteAllowed(%s, %s) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestListTasksRejectsForeignNamespaceQuery(t *testing.T) {
	th := NewTaskHandlers(nil, newMemTaskStore(), nil)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?namespace=ns-other", nil)
	ctx := WithPrincipal(req.Context(), identity.Principal{ID: "usr-1", Namespace: "ns-home", Role: identity.RoleUser})
	ctx = WithTenantNamespace(ctx, "ns-home")
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	th.ListTasksHandler(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for foreign namespace query, got %d: %s", rec.Code, rec.Body.String())
	}

	// Same namespace or empty query succeeds.
	reqSame := httptest.NewRequest(http.MethodGet, "/api/v1/tasks?namespace=ns-home", nil).WithContext(ctx)
	recSame := httptest.NewRecorder()
	th.ListTasksHandler(recSame, reqSame)
	if recSame.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for active namespace query, got %d: %s", recSame.Code, recSame.Body.String())
	}

	// Non-admin with explicitly empty active namespace cannot create tasks in "default".
	emptyCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr-1", Role: identity.RoleUser})
	emptyCtx = WithTenantNamespace(emptyCtx, "")
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/tasks", bytes.NewReader([]byte(`{"agentId":"codex","prompt":"hi"}`))).WithContext(emptyCtx)
	reqCreate.Header.Set("Idempotency-Key", "idem-empty-ns")
	recCreate := httptest.NewRecorder()
	th.CreateTaskHandler(recCreate, reqCreate)
	if recCreate.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden when non-admin has empty active namespace, got %d: %s", recCreate.Code, recCreate.Body.String())
	}
}

type stubAccountDeleter struct {
	deletedUsers []string
	owned        []string
	err          error
}

func (s *stubAccountDeleter) DeleteUserAccount(ctx context.Context, userID string, preDBCleanup func(context.Context, []string, []string) error) error {
	if s.err != nil {
		return s.err
	}
	if preDBCleanup != nil {
		if err := preDBCleanup(ctx, s.owned, nil); err != nil {
			return err
		}
	}
	s.deletedUsers = append(s.deletedUsers, userID)
	return nil
}

func TestNamespaceAndAccountDeletionHandlers(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&sandboxesv1alpha1.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "ns-owned", Namespace: "buddy-sandboxes-system"}},
		&sandboxesv1alpha1.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "ns-acct", Namespace: "buddy-sandboxes-system"}},
	).Build()

	store := newMemNamespaceStore()
	store.memberships[membershipKey("ns-owned", "usr-owner")] = identity.NamespaceMembership{
		Namespace: "ns-owned", UserID: "usr-owner", Role: identity.NamespaceRoleOwner,
	}
	store.memberships[membershipKey("ns-owned", "usr-member")] = identity.NamespaceMembership{
		Namespace: "ns-owned", UserID: "usr-member", Role: identity.NamespaceRoleMember,
	}
	nh := NewNamespaceHandlers(store)
	nh.SetKubernetesClient(k8sClient, "buddy-sandboxes-system")

	r := chi.NewRouter()
	r.Delete("/api/v1/namespaces/{namespace}", nh.DeleteNamespace)

	// Non-owner cannot delete namespace.
	memberCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr-member", Namespace: "ns-owned"})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/namespaces/ns-owned", nil).WithContext(memberCtx))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner, got %d: %s", rec.Code, rec.Body.String())
	}

	// Owner deletes namespace and Tenant CR is removed.
	ownerCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr-owner", Namespace: "ns-owned"})
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/namespaces/ns-owned", nil).WithContext(ownerCtx))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for owner delete namespace, got %d: %s", rec.Code, rec.Body.String())
	}
	var deletedTenant sandboxesv1alpha1.Tenant
	if err := k8sClient.Get(context.Background(), client.ObjectKey{Name: "ns-owned", Namespace: "buddy-sandboxes-system"}, &deletedTenant); !apierrors.IsNotFound(err) {
		t.Fatalf("expected Tenant ns-owned to be deleted, got err=%v", err)
	}

	// Account deletion deletes owned Tenant CR and clears session cookie.
	deleter := &stubAccountDeleter{owned: []string{"ns-acct"}}
	ah := NewAuthSessionHandlers(nil)
	ah.SetAccountDeletion(deleter, k8sClient, "buddy-sandboxes-system")
	rec = httptest.NewRecorder()
	ah.DeleteCurrentAccount(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/auth/me", nil).WithContext(ownerCtx))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for DeleteCurrentAccount, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(deleter.deletedUsers) != 1 || deleter.deletedUsers[0] != "usr-owner" {
		t.Fatalf("deletedUsers = %v, want [usr-owner]", deleter.deletedUsers)
	}
	if err := k8sClient.Get(context.Background(), client.ObjectKey{Name: "ns-acct", Namespace: "buddy-sandboxes-system"}, &deletedTenant); !apierrors.IsNotFound(err) {
		t.Fatalf("expected Tenant ns-acct to be deleted, got err=%v", err)
	}
}

func TestNamespaceDeletionCleansUpLegacySandboxesWithoutTenantCR(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	k8sClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
		&sandboxesv1alpha1.Sandbox{ObjectMeta: metav1.ObjectMeta{Name: "sbx-legacy", Namespace: "ns-legacy"}},
		&sandboxesv1alpha1.Sandbox{ObjectMeta: metav1.ObjectMeta{Name: "sbx-keep", Namespace: "ns-other"}},
		&sandboxesv1alpha1.Sandbox{ObjectMeta: metav1.ObjectMeta{Name: "sbx-acct-legacy", Namespace: "ns-acct-legacy"}},
	).Build()

	store := newMemNamespaceStore()
	store.memberships[membershipKey("ns-legacy", "usr-owner")] = identity.NamespaceMembership{
		Namespace: "ns-legacy", UserID: "usr-owner", Role: identity.NamespaceRoleOwner,
	}
	nh := NewNamespaceHandlers(store)
	nh.SetKubernetesClient(k8sClient, "buddy-sandboxes-system")

	r := chi.NewRouter()
	r.Delete("/api/v1/namespaces/{namespace}", nh.DeleteNamespace)

	ownerCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr-owner", Namespace: "ns-legacy"})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/namespaces/ns-legacy", nil).WithContext(ownerCtx))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for legacy namespace delete, got %d: %s", rec.Code, rec.Body.String())
	}

	var sbx sandboxesv1alpha1.Sandbox
	if err := k8sClient.Get(context.Background(), client.ObjectKey{Name: "sbx-legacy", Namespace: "ns-legacy"}, &sbx); !apierrors.IsNotFound(err) {
		t.Fatalf("expected Sandbox sbx-legacy to be deleted, got err=%v", err)
	}
	if err := k8sClient.Get(context.Background(), client.ObjectKey{Name: "sbx-keep", Namespace: "ns-other"}, &sbx); err != nil {
		t.Fatalf("expected Sandbox sbx-keep in other namespace to remain, got err=%v", err)
	}

	deleter := &stubAccountDeleter{owned: []string{"ns-acct-legacy"}}
	ah := NewAuthSessionHandlers(nil)
	ah.SetAccountDeletion(deleter, k8sClient, "buddy-sandboxes-system")
	rec = httptest.NewRecorder()
	ah.DeleteCurrentAccount(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/auth/me", nil).WithContext(ownerCtx))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for DeleteCurrentAccount on legacy namespace, got %d: %s", rec.Code, rec.Body.String())
	}
	if err := k8sClient.Get(context.Background(), client.ObjectKey{Name: "sbx-acct-legacy", Namespace: "ns-acct-legacy"}, &sbx); !apierrors.IsNotFound(err) {
		t.Fatalf("expected Sandbox sbx-acct-legacy to be deleted, got err=%v", err)
	}
}

func TestWhoAmIHandlerIncludesNamespacesAndDisplayName(t *testing.T) {
	store := newMemNamespaceStore()
	store.namespaces["usr-1"] = []identity.NamespaceSummary{
		{Name: "buddy-home", DisplayName: "Personal Workspace", Role: identity.NamespaceRoleOwner, IsDefault: true, MemberCount: 1, IsShared: false},
		{Name: "buddy-team", DisplayName: "Team Alpha", Role: identity.NamespaceRoleAdmin, IsDefault: false, MemberCount: 3, IsShared: true},
	}

	h := NewHandlers(nil, nil, nil)
	h.SetUserNamespacesReader(store)

	ctx := WithPrincipal(context.Background(), identity.Principal{
		ID:          "usr-1",
		Email:       "alice@example.com",
		DisplayName: "Alice",
		Role:        identity.RoleUser,
	})
	ctx = WithTenantNamespace(ctx, "buddy-team")
	ctx = WithNamespaceRole(ctx, identity.NamespaceRoleAdmin)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/whoami", nil).WithContext(ctx)
	h.WhoAmIHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var resp apiv1.WhoAmIResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode WhoAmIResponse: %v", err)
	}
	if resp.ActiveNamespace != "buddy-team" {
		t.Fatalf("ActiveNamespace = %q, want buddy-team", resp.ActiveNamespace)
	}
	if resp.ActiveNamespaceDisplayName != "Team Alpha" {
		t.Fatalf("ActiveNamespaceDisplayName = %q, want Team Alpha", resp.ActiveNamespaceDisplayName)
	}
	if len(resp.Namespaces) != 2 {
		t.Fatalf("len(Namespaces) = %d, want 2", len(resp.Namespaces))
	}
	if resp.Namespaces[0].DisplayName != "Personal Workspace" {
		t.Fatalf("Namespaces[0].DisplayName = %q, want Personal Workspace", resp.Namespaces[0].DisplayName)
	}
	if resp.Namespaces[0].MemberCount != 1 || resp.Namespaces[0].IsShared {
		t.Fatalf("Namespaces[0] sharing = (%d, %v), want (1, false)", resp.Namespaces[0].MemberCount, resp.Namespaces[0].IsShared)
	}
	if resp.Namespaces[1].MemberCount != 3 || !resp.Namespaces[1].IsShared {
		t.Fatalf("Namespaces[1] sharing = (%d, %v), want (3, true)", resp.Namespaces[1].MemberCount, resp.Namespaces[1].IsShared)
	}
}

type stubNamespaceProvisioner struct {
	op       provisioning.Operation
	existing bool
	err      error
}

func (s *stubNamespaceProvisioner) Reserve(_ context.Context, req provisioning.ReservationRequest, _ provisioning.AdmissionConfig) (provisioning.Operation, bool, error) {
	if s.err != nil {
		return provisioning.Operation{}, false, s.err
	}
	op := s.op
	op.DisplayName = req.DisplayName
	return op, s.existing, nil
}

func (s *stubNamespaceProvisioner) GetOperation(_ context.Context, _ string) (provisioning.Operation, error) {
	if s.err != nil {
		return provisioning.Operation{}, s.err
	}
	return s.op, nil
}

func TestCreateNamespaceAndGetProvisioningStatus(t *testing.T) {
	prov := &stubNamespaceProvisioner{
		op: provisioning.Operation{
			ID:        "op_aaaaaaaaaaaaaaaaaaaaaaaaaa",
			Namespace: "buddy-aaaaaaaaaaaaaaaaaaaaaaaaaa",
			Status:    "pending",
			Stage:     "reserved",
		},
	}
	nh := NewNamespaceHandlers(newMemNamespaceStore())
	nh.SetProvisioner(prov, provisioning.AdmissionConfig{Enabled: true, TenantLimit: 10, ConcurrentLimit: 2, PolicyVersion: "v1"})

	ctx := WithPrincipal(context.Background(), identity.Principal{ID: "usr-1", Role: identity.RoleUser})

	// Missing displayName -> 400
	badReq := httptest.NewRequest(http.MethodPost, "/api/v1/namespaces", strings.NewReader(`{"displayName":""}`)).WithContext(ctx)
	badRec := httptest.NewRecorder()
	nh.CreateNamespace(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("empty displayName status = %d, want 400", badRec.Code)
	}

	// Valid -> 202
	req := httptest.NewRequest(http.MethodPost, "/api/v1/namespaces", strings.NewReader(`{"displayName":"Team Beta"}`)).WithContext(ctx)
	req.Header.Set("Idempotency-Key", "idem-ns-1")
	rec := httptest.NewRecorder()
	nh.CreateNamespace(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create namespace status = %d, want 202: %s", rec.Code, rec.Body.String())
	}

	// Quota exceeded -> 403
	prov.err = provisioning.ErrNamespaceQuotaExceeded
	quotaReq := httptest.NewRequest(http.MethodPost, "/api/v1/namespaces", strings.NewReader(`{"displayName":"Team Gamma"}`)).WithContext(ctx)
	quotaReq.Header.Set("Idempotency-Key", "idem-ns-2")
	quotaRec := httptest.NewRecorder()
	nh.CreateNamespace(quotaRec, quotaReq)
	if quotaRec.Code != http.StatusForbidden {
		t.Fatalf("quota exceeded status = %d, want 403", quotaRec.Code)
	}
}

type fallbackNamespaceAuth struct {
	principal  identity.Principal
	namespaces []identity.NamespaceSummary
	unready    map[string]bool
}

func (a fallbackNamespaceAuth) Authenticate(*http.Request) (string, error) {
	return a.principal.Namespace, nil
}

func (a fallbackNamespaceAuth) AuthenticatePrincipal(*http.Request) (identity.Principal, error) {
	return a.principal, nil
}

func (a fallbackNamespaceAuth) ResolveNamespaceMembership(_ context.Context, namespace, userID string) (identity.NamespaceMembership, error) {
	if a.unready[namespace] {
		return identity.NamespaceMembership{}, identity.ErrMembershipNotFound
	}
	for _, ns := range a.namespaces {
		if ns.Name == namespace {
			return identity.NamespaceMembership{Namespace: ns.Name, UserID: userID, Role: ns.Role}, nil
		}
	}
	return identity.NamespaceMembership{}, identity.ErrMembershipNotFound
}

func (a fallbackNamespaceAuth) ListUserNamespaces(_ context.Context, _ string) ([]identity.NamespaceSummary, error) {
	return a.namespaces, nil
}

func TestResolveActiveNamespaceFallback(t *testing.T) {
	var gotNS, gotRole string
	handler := AuthMiddleware(fallbackNamespaceAuth{
		principal: identity.Principal{ID: "usr_1", Role: "user", Namespace: "buddy-unready"},
		namespaces: []identity.NamespaceSummary{
			{Name: "buddy-unready", Role: identity.NamespaceRoleOwner},
			{Name: "buddy-team-1", Role: identity.NamespaceRoleAdmin},
		},
		unready: map[string]bool{"buddy-unready": true},
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotNS, _ = TenantNamespaceFromContext(r.Context())
		gotRole, _ = NamespaceRoleFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/whoami", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || gotNS != "buddy-team-1" || gotRole != identity.NamespaceRoleAdmin {
		t.Fatalf("fallback status=%d ns=%q role=%q", rec.Code, gotNS, gotRole)
	}

	// Unready-only namespaces do not fall back to an active namespace.
	var unreadyOnlyNS string
	unreadyHandler := AuthMiddleware(fallbackNamespaceAuth{
		principal:  identity.Principal{ID: "usr_3", Role: "user", Namespace: "buddy-unready"},
		namespaces: []identity.NamespaceSummary{{Name: "buddy-unready", Role: identity.NamespaceRoleOwner}},
		unready:    map[string]bool{"buddy-unready": true},
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unreadyOnlyNS, _ = TenantNamespaceFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	rec3 := httptest.NewRecorder()
	unreadyHandler.ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/api/v1/auth/whoami", nil))
	if rec3.Code != http.StatusOK || unreadyOnlyNS != "" {
		t.Fatalf("unready-only status=%d ns=%q", rec3.Code, unreadyOnlyNS)
	}

	// Zero namespaces still authenticates cleanly with empty namespace.
	var emptyNS string
	zeroHandler := AuthMiddleware(fallbackNamespaceAuth{
		principal: identity.Principal{ID: "usr_2", Role: "user", Namespace: ""},
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		emptyNS, _ = TenantNamespaceFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	rec2 := httptest.NewRecorder()
	zeroHandler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/auth/whoami", nil))
	if rec2.Code != http.StatusOK || emptyNS != "" {
		t.Fatalf("zero-ns status=%d ns=%q", rec2.Code, emptyNS)
	}

	// Ticket-authenticated request must not fall back to another namespace if its bound namespace is inactive.
	rec4 := httptest.NewRecorder()
	handler.ServeHTTP(rec4, httptest.NewRequest(http.MethodGet, "/api/v1/sandboxes/sbx-1/exec?ticket=wst_abc", nil))
	if rec4.Code != http.StatusForbidden {
		t.Fatalf("ticket with inactive bound namespace status=%d, want 403", rec4.Code)
	}
}

type mockAuditStore struct {
	*memNamespaceStore
	records []identity.NamespaceAuditRecord
}

func (m *mockAuditStore) RecordNamespaceAudit(_ context.Context, rec identity.NamespaceAuditRecord) error {
	m.records = append(m.records, rec)
	return nil
}

func (m *mockAuditStore) ListNamespaceAuditEvents(_ context.Context, filter identity.NamespaceAuditFilter) (identity.NamespaceAuditPage, error) {
	items := make([]identity.NamespaceAuditEvent, 0, len(m.records))
	for i, r := range m.records {
		if r.Namespace != filter.Namespace {
			continue
		}
		items = append(items, identity.NamespaceAuditEvent{
			ID:               int64(i + 1),
			EventID:          "evt_" + strconv.Itoa(i+1),
			Namespace:        r.Namespace,
			ActorUserID:      r.ActorUserID,
			ActorDisplayName: r.ActorDisplayName,
			ActorType:        r.ActorType,
			Action:           r.Action,
			Outcome:          r.Outcome,
			StatusCode:       r.StatusCode,
			ResourceType:     r.ResourceType,
			ResourceID:       r.ResourceID,
			ResourceName:     r.ResourceName,
		})
	}
	return identity.NamespaceAuditPage{Items: items}, nil
}

func TestNamespaceAuditMiddlewareAndRBAC(t *testing.T) {
	ms := newMemNamespaceStore()
	ms.memberships[membershipKey("buddy-ns", "usr_owner")] = identity.NamespaceMembership{Namespace: "buddy-ns", UserID: "usr_owner", Role: identity.NamespaceRoleOwner}
	ms.memberships[membershipKey("buddy-ns", "usr_member")] = identity.NamespaceMembership{Namespace: "buddy-ns", UserID: "usr_member", Role: identity.NamespaceRoleMember}
	auditStore := &mockAuditStore{memNamespaceStore: ms}
	nh := NewNamespaceHandlers(auditStore)

	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return NamespaceAuditMiddleware(auditStore, next)
	})
	r.Post("/api/v1/sandboxes/", func(w http.ResponseWriter, req *http.Request) {
		SetAuditResource(req.Context(), "sbx-1", "sbx-1")
		w.WriteHeader(http.StatusCreated)
	})
	r.Get("/api/v1/namespaces/{namespace}/audit", nh.ListAuditEvents)

	ctx := WithPrincipal(context.Background(), identity.Principal{ID: "usr_owner", DisplayName: "Owner", Role: "user", TokenKind: identity.TokenKindCLI})
	ctx = WithTenantNamespace(ctx, "buddy-ns")
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sandboxes/", nil).WithContext(ctx)
	createRec := httptest.NewRecorder()
	r.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create sandbox status = %d", createRec.Code)
	}
	if len(auditStore.records) != 1 || auditStore.records[0].Action != "sandbox.create" ||
		auditStore.records[0].ResourceID != "sbx-1" || auditStore.records[0].ActorType != "cli" {
		t.Fatalf("unexpected audit records: %+v", auditStore.records)
	}

	// Member is forbidden from reading audit log.
	memberCtx := WithPrincipal(context.Background(), identity.Principal{ID: "usr_member", Role: "user"})
	memRec := httptest.NewRecorder()
	r.ServeHTTP(memRec, httptest.NewRequest(http.MethodGet, "/api/v1/namespaces/buddy-ns/audit", nil).WithContext(memberCtx))
	if memRec.Code != http.StatusForbidden {
		t.Fatalf("member audit list status = %d, want 403", memRec.Code)
	}

	// Owner can read audit log.
	ownerRec := httptest.NewRecorder()
	r.ServeHTTP(ownerRec, httptest.NewRequest(http.MethodGet, "/api/v1/namespaces/buddy-ns/audit", nil).WithContext(ctx))
	if ownerRec.Code != http.StatusOK {
		t.Fatalf("owner audit list status = %d, want 200", ownerRec.Code)
	}
	var out apiv1.ListNamespaceAuditResponse
	if err := json.NewDecoder(ownerRec.Body).Decode(&out); err != nil || len(out.Items) != 1 {
		t.Fatalf("decode audit response: items=%d err=%v", len(out.Items), err)
	}

	// Browser session tokens are allowed to GET /api/v1/namespaces/{namespace}/audit.
	if !sessionNamespaceRouteAllowed(http.MethodGet, "/api/v1/namespaces/buddy-ns/audit") {
		t.Fatal("expected session route policy to allow GET /api/v1/namespaces/{namespace}/audit")
	}
	if sessionNamespaceRouteAllowed(http.MethodPost, "/api/v1/namespaces/buddy-ns/audit") {
		t.Fatal("expected session route policy to reject POST /api/v1/namespaces/{namespace}/audit")
	}
}
