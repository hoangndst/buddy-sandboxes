package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type credentialTestKey struct {
	userID  string
	service string
	name    string
	scope   string
	sandbox string
}

type memoryCredentialStore struct {
	values  map[credentialTestKey]bool
	deleted []credentialTestKey
}

func (s *memoryCredentialStore) List(context.Context, string) ([]credentials.Metadata, error) {
	return nil, nil
}

func (s *memoryCredentialStore) Set(_ context.Context, userID, service, scope, sandbox, _ string, opts ...credentials.Options) error {
	var name string
	if len(opts) > 0 {
		name = opts[0].Name
	}
	s.values[credentialTestKey{userID: userID, service: service, name: name, scope: scope, sandbox: sandbox}] = true
	return nil
}

func (s *memoryCredentialStore) SetAudited(ctx context.Context, userID, service, scope, sandbox, value string, opts ...credentials.Options) error {
	return s.Set(ctx, userID, service, scope, sandbox, value, opts...)
}

func (s *memoryCredentialStore) Delete(_ context.Context, userID, service, scope, sandbox string, targetKey ...string) error {
	var name string
	if len(targetKey) > 0 {
		name = targetKey[0]
	}
	key := credentialTestKey{userID: userID, service: service, name: name, scope: scope, sandbox: sandbox}
	s.deleted = append(s.deleted, key)
	delete(s.values, key)
	return nil
}

func (s *memoryCredentialStore) DeleteAudited(ctx context.Context, userID, service, scope, sandbox string, targetKey ...string) error {
	return s.Delete(ctx, userID, service, scope, sandbox, targetKey...)
}

func (s *memoryCredentialStore) ListInNamespace(context.Context, string, string) ([]credentials.Metadata, error) {
	return nil, nil
}

func (s *memoryCredentialStore) SetNamespaceAudited(_ context.Context, actorUserID, namespace, service, _ string, opts ...credentials.Options) error {
	var name string
	if len(opts) > 0 {
		name = opts[0].Name
	}
	s.values[credentialTestKey{userID: namespace, service: service, name: name, scope: credentials.ScopeNamespace}] = true
	_ = actorUserID
	return nil
}

func (s *memoryCredentialStore) DeleteNamespaceAudited(_ context.Context, _ string, namespace, service string, targetKey ...string) error {
	var name string
	if len(targetKey) > 0 {
		name = targetKey[0]
	}
	key := credentialTestKey{userID: namespace, service: service, name: name, scope: credentials.ScopeNamespace}
	s.deleted = append(s.deleted, key)
	delete(s.values, key)
	return nil
}

func (s *memoryCredentialStore) SetSandboxAudited(ctx context.Context, userID, _, service, sandboxName, value string, opts ...credentials.Options) error {
	return s.Set(ctx, userID, service, credentials.ScopeSandbox, sandboxName, value, opts...)
}

func (s *memoryCredentialStore) DeleteSandboxAudited(ctx context.Context, userID, _, service, sandboxName string, targetKey ...string) error {
	return s.Delete(ctx, userID, service, credentials.ScopeSandbox, sandboxName, targetKey...)
}

type credentialAuditStub struct{}

func (credentialAuditStub) Audit(context.Context, string, string, string, bool) error { return nil }

type memoryGitCredentialStore struct {
	items   []credentials.GitMetadata
	set     []credentialTestKey
	value   string
	deleted []credentialTestKey
}

func (s *memoryGitCredentialStore) List(context.Context, string) ([]credentials.GitMetadata, error) {
	return s.items, nil
}
func (s *memoryGitCredentialStore) Set(_ context.Context, userID, repository, scope, sandbox, value string) error {
	s.set = append(s.set, credentialTestKey{userID: userID, service: repository, scope: scope, sandbox: sandbox})
	s.value = value
	return nil
}
func (s *memoryGitCredentialStore) SetAudited(ctx context.Context, userID, repository, scope, sandbox, value string) error {
	return s.Set(ctx, userID, repository, scope, sandbox, value)
}
func (s *memoryGitCredentialStore) Delete(_ context.Context, userID, repository, scope, sandbox string) error {
	s.deleted = append(s.deleted, credentialTestKey{userID: userID, service: repository, scope: scope, sandbox: sandbox})
	return nil
}
func (s *memoryGitCredentialStore) DeleteAudited(ctx context.Context, userID, repository, scope, sandbox string) error {
	return s.Delete(ctx, userID, repository, scope, sandbox)
}

func TestCredentialDeleteRemovesStaleSandboxScopeForOwnerOnly(t *testing.T) {
	const sandboxName = "removed-sandbox"
	owner := credentialTestKey{userID: "owner-a", service: credentials.ServiceAnthropic, name: "primary", scope: credentials.ScopeSandbox, sandbox: sandboxName}
	otherOwner := credentialTestKey{userID: "owner-b", service: credentials.ServiceAnthropic, name: "primary", scope: credentials.ScopeSandbox, sandbox: sandboxName}
	store := &memoryCredentialStore{values: map[credentialTestKey]bool{owner: true, otherOwner: true}}
	handler := &CredentialHandlers{store: store, users: credentialAuditStub{}}
	request := httptest.NewRequest(http.MethodDelete, credentialsPath+"/anthropic?sandbox="+sandboxName+"&name=primary", nil)
	request = request.WithContext(WithPrincipal(request.Context(), identity.Principal{ID: owner.userID, Namespace: "tenant-a", Role: identity.RoleUser}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", response.Code)
	}
	if store.values[owner] {
		t.Fatal("DELETE did not remove the owner's stale sandbox credential")
	}
	if !store.values[otherOwner] {
		t.Fatal("DELETE removed another owner's credential")
	}
	if len(store.deleted) != 1 || store.deleted[0] != owner {
		t.Fatalf("delete scope = %+v, want owner-scoped key %+v", store.deleted, owner)
	}
}

func TestCredentialPutStillRequiresOwnedSandbox(t *testing.T) {
	store := &memoryCredentialStore{values: make(map[credentialTestKey]bool)}
	scheme := runtime.NewScheme()
	if err := sandboxesv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	handler := &CredentialHandlers{store: store, client: fake.NewClientBuilder().WithScheme(scheme).Build()}
	request := httptest.NewRequest(http.MethodPut, credentialsPath+"/anthropic?sandbox=missing-sandbox", strings.NewReader(`{"value":"provider-key"}`))
	request = request.WithContext(WithPrincipal(request.Context(), identity.Principal{ID: "owner-a", Namespace: "tenant-a", Role: identity.RoleUser}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
	if len(store.values) != 0 {
		t.Fatalf("credential was stored for a missing Sandbox: %+v", store.values)
	}
}

func TestGitCredentialSetUsesBodyAndReturnsNoCredentialValue(t *testing.T) {
	store := &memoryGitCredentialStore{}
	handler := &CredentialHandlers{store: &memoryCredentialStore{values: make(map[credentialTestKey]bool)}, users: credentialAuditStub{}, git: store}
	request := httptest.NewRequest(http.MethodPut, "/api/v1/git-credentials?repository=https%3A%2F%2Fgithub.com%2Facme%2Frepo.git&sandbox=work-a", strings.NewReader(`{"value":"github_pat_example123"}`))
	request = request.WithContext(WithPrincipal(request.Context(), identity.Principal{ID: "user-a", Namespace: "tenant-a", Role: identity.RoleUser}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent || response.Body.Len() != 0 {
		t.Fatalf("unexpected credential response: status=%d body=%q", response.Code, response.Body.String())
	}
	if store.value != "github_pat_example123" || len(store.set) != 1 || store.set[0] != (credentialTestKey{userID: "user-a", service: "https://github.com/acme/repo.git", scope: credentials.ScopeSandbox, sandbox: "work-a"}) {
		t.Fatalf("credential scope was not stored for the active user: values=%+v token=%q", store.set, store.value)
	}
}

func TestGitCredentialRejectsDuplicateRepositoryQuery(t *testing.T) {
	store := &memoryGitCredentialStore{}
	handler := &CredentialHandlers{store: &memoryCredentialStore{values: make(map[credentialTestKey]bool)}, users: credentialAuditStub{}, git: store}
	request := httptest.NewRequest(http.MethodPut, "/api/v1/git-credentials?repository=https%3A%2F%2Fgithub.com%2Facme%2Frepo.git&repository=https%3A%2F%2Fgithub.com%2Facme%2Fother.git", strings.NewReader(`{"value":"github_pat_example123"}`))
	request = request.WithContext(WithPrincipal(request.Context(), identity.Principal{ID: "user-a", Namespace: "tenant-a", Role: identity.RoleUser}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || len(store.set) != 0 {
		t.Fatalf("duplicate repository parameters were not rejected: status=%d sets=%d", response.Code, len(store.set))
	}
}

func TestNamedProviderCredentialPutAndDelete(t *testing.T) {
	store := &memoryCredentialStore{values: make(map[credentialTestKey]bool)}
	handler := &CredentialHandlers{store: store, users: credentialAuditStub{}}

	putReq := httptest.NewRequest(http.MethodPut, credentialsPath+"/openai", strings.NewReader(`{"name":"xai","value":"xai-key-1","baseUrl":"https://api.x.ai/v1","defaultModel":"grok-3"}`))
	putReq = putReq.WithContext(WithNamespaceRole(WithPrincipal(putReq.Context(), identity.Principal{ID: "user-a", Namespace: "tenant-a", Role: identity.RoleUser}), identity.NamespaceRoleOwner))
	putRes := httptest.NewRecorder()
	handler.ServeHTTP(putRes, putReq)
	if putRes.Code != http.StatusNoContent {
		t.Fatalf("PUT status = %d, want 204", putRes.Code)
	}
	namedKey := credentialTestKey{userID: "tenant-a", service: credentials.ServiceOpenAI, name: "xai", scope: credentials.ScopeNamespace}
	if !store.values[namedKey] {
		t.Fatalf("named credential not stored: %+v", store.values)
	}

	delReq := httptest.NewRequest(http.MethodDelete, credentialsPath+"/openai?name=xai", nil)
	delReq = delReq.WithContext(WithNamespaceRole(WithPrincipal(delReq.Context(), identity.Principal{ID: "user-a", Namespace: "tenant-a", Role: identity.RoleUser}), identity.NamespaceRoleOwner))
	delRes := httptest.NewRecorder()
	handler.ServeHTTP(delRes, delReq)
	if delRes.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, want 204", delRes.Code)
	}
	if store.values[namedKey] || len(store.deleted) != 1 || store.deleted[0] != namedKey {
		t.Fatalf("named credential not deleted: values=%+v deleted=%+v", store.values, store.deleted)
	}
}

type mockCredentialUpdaterStore struct {
	memoryCredentialStore
	updatedID string
	patch     credentials.UpdatePatch
	resp      credentials.Metadata
	err       error
}

func (m *mockCredentialUpdaterStore) UpdateByIDAudited(_ context.Context, _ string, _ string, id string, _ bool, patch credentials.UpdatePatch) (credentials.Metadata, error) {
	m.updatedID = id
	m.patch = patch
	if m.err != nil {
		return credentials.Metadata{}, m.err
	}
	return m.resp, nil
}

func TestUpdateCredentialByIDHandler(t *testing.T) {
	store := &mockCredentialUpdaterStore{
		memoryCredentialStore: memoryCredentialStore{values: make(map[credentialTestKey]bool)},
		resp: credentials.Metadata{
			ID:           "cred-123",
			Service:      credentials.ServiceOpenAI,
			Name:         "prod",
			Scope:        credentials.ScopeNamespace,
			Namespace:    "tenant-a",
			DefaultModel: "gpt-5",
		},
	}
	handler := NewCredentialHandlers(store, nil, credentialAuditStub{})

	req := httptest.NewRequest(http.MethodPatch, "/?id=cred-123", strings.NewReader(`{"name":"prod","defaultModel":"gpt-5"}`))
	req = req.WithContext(WithPrincipal(req.Context(), identity.Principal{ID: "user-a", Namespace: "tenant-a", Role: identity.RoleUser}))
	res := httptest.NewRecorder()
	handler.CredentialRouter().ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, want 200 (body=%q)", res.Code, res.Body.String())
	}
	if store.updatedID != "cred-123" || store.patch.Name == nil || *store.patch.Name != "prod" {
		t.Fatalf("unexpected patch forwarded to store: id=%q patch=%+v", store.updatedID, store.patch)
	}

	// Missing id -> 400
	missingIDReq := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"name":"prod"}`))
	missingIDReq = missingIDReq.WithContext(WithPrincipal(missingIDReq.Context(), identity.Principal{ID: "user-a", Namespace: "tenant-a", Role: identity.RoleUser}))
	missingIDRes := httptest.NewRecorder()
	handler.CredentialRouter().ServeHTTP(missingIDRes, missingIDReq)
	if missingIDRes.Code != http.StatusBadRequest {
		t.Fatalf("missing id status = %d, want 400", missingIDRes.Code)
	}

	// Conflict -> 409
	store.err = credentials.ErrCredentialNameConflict
	conflictReq := httptest.NewRequest(http.MethodPatch, "/?id=cred-123", strings.NewReader(`{"name":"dup"}`))
	conflictReq = conflictReq.WithContext(WithPrincipal(conflictReq.Context(), identity.Principal{ID: "user-a", Namespace: "tenant-a", Role: identity.RoleUser}))
	conflictRes := httptest.NewRecorder()
	handler.CredentialRouter().ServeHTTP(conflictRes, conflictReq)
	if conflictRes.Code != http.StatusConflict {
		t.Fatalf("conflict status = %d, want 409", conflictRes.Code)
	}
}

func TestCredentialScopeUserRejectedAndMemberForbidden(t *testing.T) {
	store := &memoryCredentialStore{values: make(map[credentialTestKey]bool)}
	handler := NewCredentialHandlers(store, nil, credentialAuditStub{})

	ownerCtx := WithNamespaceRole(WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID: "user-a", Namespace: "tenant-a", Role: identity.RoleUser,
	}), "tenant-a"), identity.NamespaceRoleOwner)
	memberCtx := WithNamespaceRole(WithTenantNamespace(WithPrincipal(context.Background(), identity.Principal{
		ID: "user-b", Namespace: "tenant-a", Role: identity.RoleUser,
	}), "tenant-a"), identity.NamespaceRoleMember)

	// ?scope=user is rejected with 400
	userScopeReq := httptest.NewRequest(http.MethodPut, credentialsPath+"/openai?scope=user", strings.NewReader(`{"name":"k1","value":"sk-1"}`)).WithContext(ownerCtx)
	userScopeRes := httptest.NewRecorder()
	handler.ServeHTTP(userScopeRes, userScopeReq)
	if userScopeRes.Code != http.StatusBadRequest {
		t.Fatalf("?scope=user status = %d, want 400", userScopeRes.Code)
	}

	// member cannot create namespace credential (403)
	memberReq := httptest.NewRequest(http.MethodPut, credentialsPath+"/openai", strings.NewReader(`{"name":"k1","value":"sk-1"}`)).WithContext(memberCtx)
	memberRes := httptest.NewRecorder()
	handler.ServeHTTP(memberRes, memberReq)
	if memberRes.Code != http.StatusForbidden {
		t.Fatalf("member PUT status = %d, want 403", memberRes.Code)
	}
}
