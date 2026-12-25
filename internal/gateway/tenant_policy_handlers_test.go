package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
	"golang.org/x/time/rate"
)

func testDefaultTenantPolicy() apiv1.TenantPolicy {
	return apiv1.TenantPolicy{
		ResourceQuota: map[string]string{
			"pods":                   "20",
			"requests.cpu":           "4",
			"requests.memory":        "8Gi",
			"limits.cpu":             "8",
			"limits.memory":          "16Gi",
			"persistentvolumeclaims": "10",
			"requests.storage":       "50Gi",
		},
		DefaultRequests: map[string]string{
			"cpu":    "250m",
			"memory": "256Mi",
		},
		DefaultLimits: map[string]string{
			"cpu":    "1",
			"memory": "1Gi",
		},
	}
}

func cloneTestPolicy(p apiv1.TenantPolicy) apiv1.TenantPolicy {
	return apiv1.TenantPolicy{
		ResourceQuota:   maps.Clone(p.ResourceQuota),
		DefaultRequests: maps.Clone(p.DefaultRequests),
		DefaultLimits:   maps.Clone(p.DefaultLimits),
	}
}

type fakeSettingsIdentityStore struct {
	*memIdentityStore
	settings identity.SystemSettings
}

func (f *fakeSettingsIdentityStore) GetSystemSettings(context.Context) (identity.SystemSettings, error) {
	return f.settings, nil
}

func (f *fakeSettingsIdentityStore) UpdateSystemSettings(_ context.Context, _ string, patch identity.SystemSettingsPatch) (identity.SystemSettings, error) {
	if patch.DefaultTenantPolicy != nil {
		if err := identity.ValidateTenantPolicy(*patch.DefaultTenantPolicy); err != nil {
			return identity.SystemSettings{}, err
		}
		p := cloneTestPolicy(*patch.DefaultTenantPolicy)
		f.settings.DefaultTenantPolicy = &p
	}
	if patch.DefaultMaxOwnedNamespaces != nil {
		if *patch.DefaultMaxOwnedNamespaces < 0 {
			return identity.SystemSettings{}, identity.ErrInvalidSetting
		}
		f.settings.DefaultMaxOwnedNamespaces = *patch.DefaultMaxOwnedNamespaces
	}
	if patch.ProvisioningEnabled != nil {
		f.settings.ProvisioningEnabled = *patch.ProvisioningEnabled
	}
	if patch.ProvisioningTenantLimit != nil {
		if *patch.ProvisioningTenantLimit < 0 {
			return identity.SystemSettings{}, identity.ErrInvalidSetting
		}
		f.settings.ProvisioningTenantLimit = *patch.ProvisioningTenantLimit
	}
	if patch.ProvisioningConcurrentLimit != nil {
		if *patch.ProvisioningConcurrentLimit < 0 {
			return identity.SystemSettings{}, identity.ErrInvalidSetting
		}
		f.settings.ProvisioningConcurrentLimit = *patch.ProvisioningConcurrentLimit
	}
	return f.settings, nil
}

func (f *fakeSettingsIdentityStore) UpdateUserQuota(context.Context, string, string, *int) (identity.User, error) {
	return identity.User{}, nil
}

type fakeTenantPolicyManager struct {
	policies          map[string]apiv1.NamespacePolicyResponse
	syncedLimit       *int
	syncLimitErr      error
	syncedDefault     *apiv1.TenantPolicy
	syncedActor       string
	syncDefaultCount  int
	syncDefaultErr    error
	lastOverrideState *bool
	lastUpdatedPolicy *apiv1.TenantPolicy
	resetCalled       bool
}

func (m *fakeTenantPolicyManager) GetNamespacePolicy(_ context.Context, namespace string) (apiv1.NamespacePolicyResponse, error) {
	p, ok := m.policies[namespace]
	if !ok {
		return apiv1.NamespacePolicyResponse{}, ErrManagedNamespaceNotFound
	}
	p.Policy = cloneTestPolicy(p.Policy)
	return p, nil
}

func (m *fakeTenantPolicyManager) UpdateNamespacePolicy(_ context.Context, _ string, namespace string, policy apiv1.TenantPolicy, customOverride bool) (apiv1.NamespacePolicyResponse, error) {
	p, ok := m.policies[namespace]
	if !ok {
		return apiv1.NamespacePolicyResponse{}, ErrManagedNamespaceNotFound
	}
	now := time.Now().UTC()
	p.Policy = cloneTestPolicy(policy)
	p.CustomOverride = customOverride
	p.UpdatedAt = &now
	m.policies[namespace] = p
	m.lastOverrideState = &customOverride
	copied := cloneTestPolicy(policy)
	m.lastUpdatedPolicy = &copied
	return p, nil
}

func (m *fakeTenantPolicyManager) ResetNamespacePolicy(_ context.Context, _ string, namespace string, defaultPolicy apiv1.TenantPolicy) (apiv1.NamespacePolicyResponse, error) {
	p, ok := m.policies[namespace]
	if !ok {
		return apiv1.NamespacePolicyResponse{}, ErrManagedNamespaceNotFound
	}
	now := time.Now().UTC()
	m.resetCalled = true
	p.Policy = cloneTestPolicy(defaultPolicy)
	p.CustomOverride = false
	p.UpdatedAt = &now
	m.policies[namespace] = p
	return p, nil
}

func (m *fakeTenantPolicyManager) SyncDefaultPolicyToExisting(_ context.Context, actorID string, policy apiv1.TenantPolicy) (int, error) {
	m.syncedActor = actorID
	copied := cloneTestPolicy(policy)
	m.syncedDefault = &copied
	if m.syncDefaultErr != nil {
		return 0, m.syncDefaultErr
	}
	return m.syncDefaultCount, nil
}

func (m *fakeTenantPolicyManager) SyncTenantQuotaLimit(_ context.Context, tenantLimit int) error {
	m.syncedLimit = &tenantLimit
	return m.syncLimitErr
}

type roleAuthenticator struct {
	role identity.Role
}

func (a roleAuthenticator) Authenticate(*http.Request) (string, error) {
	return defaultTenantNamespace, nil
}

func (a roleAuthenticator) AuthenticatePrincipal(*http.Request) (identity.Principal, error) {
	return identity.Principal{
		ID:        "usr_actor_0123456789abcdef",
		Namespace: defaultTenantNamespace,
		Role:      a.role,
		TokenKind: identity.TokenKindAPI,
	}, nil
}

func newTenantPolicyTestServer(role identity.Role, idStore *fakeSettingsIdentityStore, manager TenantPolicyManager) *Server {
	return NewServer(Config{
		Auth:                roleAuthenticator{role: role},
		IdentityStore:       idStore,
		TenantPolicyManager: manager,
		RateLimiter:         NewRateLimiter(rate.Inf, 0),
	})
}

func TestSystemSettingsTenantPolicyAndSync(t *testing.T) {
	defaultPolicy := testDefaultTenantPolicy()
	idStore := &fakeSettingsIdentityStore{
		memIdentityStore: newMemIdentityStore(),
		settings: identity.SystemSettings{
			DefaultMaxOwnedNamespaces:   3,
			ProvisioningEnabled:         true,
			ProvisioningTenantLimit:     10,
			ProvisioningConcurrentLimit: 2,
			DefaultTenantPolicy:         &defaultPolicy,
		},
	}
	manager := &fakeTenantPolicyManager{
		policies:         make(map[string]apiv1.NamespacePolicyResponse),
		syncDefaultCount: 4,
	}
	srv := newTenantPolicyTestServer(identity.RoleAdmin, idStore, manager)

	// GET returns defaultTenantPolicy.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	getRR := httptest.NewRecorder()
	srv.router.ServeHTTP(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("GET settings status=%d body=%s", getRR.Code, getRR.Body.String())
	}
	var got apiv1.SystemSettingsResponse
	if err := json.Unmarshal(getRR.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.DefaultTenantPolicy == nil || got.DefaultTenantPolicy.ResourceQuota["pods"] != "20" {
		t.Fatalf("unexpected defaultTenantPolicy: %+v", got.DefaultTenantPolicy)
	}

	// PATCH without applyToExisting does not sync existing namespaces.
	updatedPolicy := cloneTestPolicy(defaultPolicy)
	updatedPolicy.ResourceQuota["pods"] = "30"
	limit := 50
	payload, _ := json.Marshal(apiv1.UpdateSystemSettingsRequest{
		ProvisioningTenantLimit: &limit,
		DefaultTenantPolicy:     &updatedPolicy,
	})
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/settings", bytes.NewReader(payload))
	patchRR := httptest.NewRecorder()
	srv.router.ServeHTTP(patchRR, patchReq)
	if patchRR.Code != http.StatusOK {
		t.Fatalf("PATCH settings status=%d body=%s", patchRR.Code, patchRR.Body.String())
	}
	if manager.syncedLimit == nil || *manager.syncedLimit != 50 {
		t.Fatalf("expected SyncTenantQuotaLimit(50), got %v", manager.syncedLimit)
	}
	if manager.syncedDefault != nil {
		t.Fatalf("expected no SyncDefaultPolicyToExisting when applyToExisting=false")
	}

	// PATCH with applyToExisting=true propagates the policy.
	updatedPolicy.ResourceQuota["pods"] = "40"
	payload, _ = json.Marshal(apiv1.UpdateSystemSettingsRequest{
		DefaultTenantPolicy: &updatedPolicy,
		ApplyToExisting:     true,
	})
	patchReq = httptest.NewRequest(http.MethodPatch, "/api/v1/admin/settings", bytes.NewReader(payload))
	patchRR = httptest.NewRecorder()
	srv.router.ServeHTTP(patchRR, patchReq)
	if patchRR.Code != http.StatusOK {
		t.Fatalf("PATCH settings applyToExisting status=%d body=%s", patchRR.Code, patchRR.Body.String())
	}
	if manager.syncedDefault == nil || manager.syncedDefault.ResourceQuota["pods"] != "40" {
		t.Fatalf("expected SyncDefaultPolicyToExisting pods=40, got %+v", manager.syncedDefault)
	}
	if manager.syncedActor != "usr_actor_0123456789abcdef" {
		t.Fatalf("unexpected syncedActor: %q", manager.syncedActor)
	}

	// PATCH with invalid policy returns 400.
	badPayload, _ := json.Marshal(apiv1.UpdateSystemSettingsRequest{
		DefaultTenantPolicy: &apiv1.TenantPolicy{ResourceQuota: map[string]string{"pods": "0"}},
	})
	badReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/settings", bytes.NewReader(badPayload))
	badRR := httptest.NewRecorder()
	srv.router.ServeHTTP(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("invalid PATCH settings status=%d, want 400", badRR.Code)
	}

	// PATCH with unknown quota key returns 400.
	typoPolicy := cloneTestPolicy(defaultPolicy)
	typoPolicy.ResourceQuota["request.cpu"] = "8"
	typoPayload, _ := json.Marshal(apiv1.UpdateSystemSettingsRequest{
		DefaultTenantPolicy: &typoPolicy,
	})
	typoReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/settings", bytes.NewReader(typoPayload))
	typoRR := httptest.NewRecorder()
	srv.router.ServeHTTP(typoRR, typoReq)
	if typoRR.Code != http.StatusBadRequest {
		t.Fatalf("unknown key PATCH settings status=%d, want 400", typoRR.Code)
	}

	// PATCH with applyToExisting=true and no defaultTenantPolicy returns 400.
	applyOnlyPayload, _ := json.Marshal(apiv1.UpdateSystemSettingsRequest{
		ProvisioningTenantLimit: &limit,
		ApplyToExisting:         true,
	})
	applyOnlyReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/settings", bytes.NewReader(applyOnlyPayload))
	applyOnlyRR := httptest.NewRecorder()
	srv.router.ServeHTTP(applyOnlyRR, applyOnlyReq)
	if applyOnlyRR.Code != http.StatusBadRequest {
		t.Fatalf("applyToExisting without policy status=%d, want 400", applyOnlyRR.Code)
	}

	// PATCH surfaces sync failures clearly.
	manager.syncLimitErr = errors.New("quota update forbidden")
	failPayload, _ := json.Marshal(apiv1.UpdateSystemSettingsRequest{ProvisioningTenantLimit: &limit})
	failReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/settings", bytes.NewReader(failPayload))
	failRR := httptest.NewRecorder()
	srv.router.ServeHTTP(failRR, failReq)
	if failRR.Code != http.StatusInternalServerError || !strings.Contains(failRR.Body.String(), "quota update forbidden") {
		t.Fatalf("sync failure status=%d body=%q", failRR.Code, failRR.Body.String())
	}
}

func TestNamespacePolicyEndpoints(t *testing.T) {
	defaultPolicy := testDefaultTenantPolicy()
	now := time.Now().UTC()
	idStore := &fakeSettingsIdentityStore{
		memIdentityStore: newMemIdentityStore(),
		settings: identity.SystemSettings{
			DefaultMaxOwnedNamespaces: 3,
			DefaultTenantPolicy:       &defaultPolicy,
		},
	}
	manager := &fakeTenantPolicyManager{
		policies: map[string]apiv1.NamespacePolicyResponse{
			"buddy-alice": {
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: false,
				Policy:         cloneTestPolicy(defaultPolicy),
				Usage:          map[string]string{"pods": "2"},
				Hard:           map[string]string{"pods": "20"},
				UpdatedAt:      &now,
			},
		},
	}

	adminSrv := newTenantPolicyTestServer(identity.RoleAdmin, idStore, manager)
	userSrv := newTenantPolicyTestServer(identity.RoleUser, idStore, manager)

	// Non-admin is denied.
	for _, method := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		req := httptest.NewRequest(method, "/api/v1/admin/namespaces/buddy-alice/policy", nil)
		rr := httptest.NewRecorder()
		userSrv.router.ServeHTTP(rr, req)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("non-admin %s status=%d, want 403", method, rr.Code)
		}
	}

	// Unknown namespace returns 404.
	notFoundReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/namespaces/buddy-missing/policy", nil)
	notFoundRR := httptest.NewRecorder()
	adminSrv.router.ServeHTTP(notFoundRR, notFoundReq)
	if notFoundRR.Code != http.StatusNotFound {
		t.Fatalf("unknown namespace GET status=%d, want 404", notFoundRR.Code)
	}

	// GET returns effective policy and usage.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/namespaces/buddy-alice/policy", nil)
	getRR := httptest.NewRecorder()
	adminSrv.router.ServeHTTP(getRR, getReq)
	if getRR.Code != http.StatusOK {
		t.Fatalf("GET namespace policy status=%d body=%s", getRR.Code, getRR.Body.String())
	}
	var got apiv1.NamespacePolicyResponse
	if err := json.Unmarshal(getRR.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Namespace != "buddy-alice" || got.Usage["pods"] != "2" || got.CustomOverride {
		t.Fatalf("unexpected GET namespace policy response: %+v", got)
	}

	// PATCH merges partial fields and marks customOverride=true.
	patchBody, _ := json.Marshal(apiv1.UpdateNamespacePolicyRequest{
		ResourceQuota: map[string]string{"pods": "50"},
	})
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/namespaces/buddy-alice/policy", bytes.NewReader(patchBody))
	patchRR := httptest.NewRecorder()
	adminSrv.router.ServeHTTP(patchRR, patchReq)
	if patchRR.Code != http.StatusOK {
		t.Fatalf("PATCH namespace policy status=%d body=%s", patchRR.Code, patchRR.Body.String())
	}
	var updated apiv1.NamespacePolicyResponse
	if err := json.Unmarshal(patchRR.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if !updated.CustomOverride || updated.Policy.ResourceQuota["pods"] != "50" || updated.Policy.ResourceQuota["requests.cpu"] != "4" {
		t.Fatalf("unexpected PATCH namespace policy response: %+v", updated)
	}
	if manager.lastOverrideState == nil || !*manager.lastOverrideState {
		t.Fatalf("expected UpdateNamespacePolicy called with customOverride=true")
	}

	// PATCH that violates invariants returns 400.
	badBody, _ := json.Marshal(apiv1.UpdateNamespacePolicyRequest{
		ResourceQuota: map[string]string{"limits.cpu": "100m"},
	})
	badReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/namespaces/buddy-alice/policy", bytes.NewReader(badBody))
	badRR := httptest.NewRecorder()
	adminSrv.router.ServeHTTP(badRR, badReq)
	if badRR.Code != http.StatusBadRequest {
		t.Fatalf("invalid PATCH namespace policy status=%d, want 400", badRR.Code)
	}

	// PATCH with unknown quota key returns 400.
	unknownBody, _ := json.Marshal(apiv1.UpdateNamespacePolicyRequest{
		ResourceQuota: map[string]string{"requests.gpu": "bad"},
	})
	unknownReq := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/namespaces/buddy-alice/policy", bytes.NewReader(unknownBody))
	unknownRR := httptest.NewRecorder()
	adminSrv.router.ServeHTTP(unknownRR, unknownReq)
	if unknownRR.Code != http.StatusBadRequest {
		t.Fatalf("unknown key PATCH namespace policy status=%d, want 400", unknownRR.Code)
	}

	// DELETE resets to global defaultTenantPolicy and clears override.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/namespaces/buddy-alice/policy", nil)
	delRR := httptest.NewRecorder()
	adminSrv.router.ServeHTTP(delRR, delReq)
	if delRR.Code != http.StatusOK {
		t.Fatalf("DELETE namespace policy status=%d body=%s", delRR.Code, delRR.Body.String())
	}
	var reset apiv1.NamespacePolicyResponse
	if err := json.Unmarshal(delRR.Body.Bytes(), &reset); err != nil {
		t.Fatal(err)
	}
	if reset.CustomOverride || reset.Policy.ResourceQuota["pods"] != "20" || !manager.resetCalled {
		t.Fatalf("unexpected DELETE namespace policy response: %+v", reset)
	}

	// DELETE returns 409 when no global default policy is configured.
	idStore.settings.DefaultTenantPolicy = nil
	noDefReq := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/namespaces/buddy-alice/policy", nil)
	noDefRR := httptest.NewRecorder()
	adminSrv.router.ServeHTTP(noDefRR, noDefReq)
	if noDefRR.Code != http.StatusConflict {
		t.Fatalf("DELETE without default policy status=%d, want 409", noDefRR.Code)
	}

	// 503 when manager is not wired.
	unwiredSrv := newTenantPolicyTestServer(identity.RoleAdmin, idStore, nil)
	unwiredReq := httptest.NewRequest(http.MethodGet, "/api/v1/admin/namespaces/buddy-alice/policy", nil)
	unwiredRR := httptest.NewRecorder()
	unwiredSrv.router.ServeHTTP(unwiredRR, unwiredReq)
	if unwiredRR.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired GET status=%d, want 503", unwiredRR.Code)
	}
}
