package sbx

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const testNamespacePolicyPath = "/api/v1/admin/namespaces/buddy-alice/policy"

type quotaPolicyTestState struct {
	lastSettingsPatch apiv1.UpdateSystemSettingsRequest
	lastPolicyPatch   apiv1.UpdateNamespacePolicyRequest
	lastUserQuota     *int
	userQuotaSet      bool
	userDisabled      *bool
	resetPolicyHit    bool
}

func newQuotaPolicyTestServer(t *testing.T) (*httptest.Server, *quotaPolicyTestState) {
	t.Helper()
	now := time.Now().UTC()
	defaultPolicy := apiv1.TenantPolicy{
		ResourceQuota: map[string]string{
			"pods":                   "20",
			"requests.cpu":           "4",
			"requests.memory":        "8Gi",
			"limits.cpu":             "8",
			"limits.memory":          "16Gi",
			"persistentvolumeclaims": "10",
			"requests.storage":       "50Gi",
		},
		DefaultRequests: map[string]string{"cpu": "250m", "memory": "256Mi"},
		DefaultLimits:   map[string]string{"cpu": "1", "memory": "1Gi"},
	}
	state := &quotaPolicyTestState{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/admin/settings":
			_ = json.NewEncoder(w).Encode(apiv1.SystemSettingsResponse{
				DefaultMaxOwnedNamespaces:   3,
				ProvisioningEnabled:         true,
				ProvisioningTenantLimit:     10,
				ProvisioningConcurrentLimit: 2,
				DefaultTenantPolicy:         &defaultPolicy,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/admin/settings":
			_ = json.NewDecoder(r.Body).Decode(&state.lastSettingsPatch)
			resp := apiv1.SystemSettingsResponse{
				DefaultMaxOwnedNamespaces:   3,
				ProvisioningEnabled:         true,
				ProvisioningTenantLimit:     10,
				ProvisioningConcurrentLimit: 2,
				DefaultTenantPolicy:         &defaultPolicy,
			}
			if state.lastSettingsPatch.ProvisioningTenantLimit != nil {
				resp.ProvisioningTenantLimit = *state.lastSettingsPatch.ProvisioningTenantLimit
			}
			if state.lastSettingsPatch.DefaultTenantPolicy != nil {
				resp.DefaultTenantPolicy = state.lastSettingsPatch.DefaultTenantPolicy
			}
			_ = json.NewEncoder(w).Encode(resp)
		case r.Method == http.MethodGet && r.URL.Path == testNamespacePolicyPath:
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: false,
				Policy:         defaultPolicy,
				Usage:          map[string]string{"pods": "2"},
				Hard:           map[string]string{"pods": "20"},
				UpdatedAt:      &now,
			})
		case r.Method == http.MethodPatch && r.URL.Path == testNamespacePolicyPath:
			_ = json.NewDecoder(r.Body).Decode(&state.lastPolicyPatch)
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: true,
				Policy:         defaultPolicy,
				UpdatedAt:      &now,
			})
		case r.Method == http.MethodDelete && r.URL.Path == testNamespacePolicyPath:
			state.resetPolicyHit = true
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: false,
				Policy:         defaultPolicy,
				UpdatedAt:      &now,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/admin/users/usr_alice/quota":
			var req apiv1.UpdateUserQuotaRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			state.userQuotaSet = true
			state.lastUserQuota = req.MaxOwnedNamespaces
			eff := 3
			if req.MaxOwnedNamespaces != nil {
				eff = *req.MaxOwnedNamespaces
			}
			_ = json.NewEncoder(w).Encode(apiv1.User{
				ID:                          "usr_alice",
				MaxOwnedNamespaces:          req.MaxOwnedNamespaces,
				EffectiveMaxOwnedNamespaces: eff,
				OwnedNamespaces:             1,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/admin/users/usr_alice":
			var req struct {
				Disabled bool `json:"disabled"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			state.userDisabled = &req.Disabled
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/admin/users":
			override := 10
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []apiv1.User{
					{
						ID:                          "usr_alice",
						DisplayName:                 "Alice",
						Namespace:                   "buddy-alice",
						Role:                        "user",
						MaxOwnedNamespaces:          &override,
						EffectiveMaxOwnedNamespaces: 10,
						OwnedNamespaces:             2,
						Created:                     now,
					},
					{
						ID:                          "usr_bob",
						DisplayName:                 "Bob",
						Namespace:                   "buddy-bob",
						Role:                        "user",
						EffectiveMaxOwnedNamespaces: 3,
						OwnedNamespaces:             1,
						Created:                     now,
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, state
}

func runRootCmd(t *testing.T, endpoint string, args ...string) (string, error) {
	t.Helper()
	cmd := NewRootCmdWithOptions(&RootOptions{Endpoint: endpoint, Token: "admin-token"})
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return buf.String(), err
}

func mustRunRootCmd(t *testing.T, endpoint string, args ...string) string {
	t.Helper()
	out, err := runRootCmd(t, endpoint, args...)
	if err != nil {
		t.Fatalf("buddy-sbx %v failed: %v (output: %s)", args, err, out)
	}
	return out
}

func TestAdminTopLevelCommandRemoved(t *testing.T) {
	cmd := NewRootCmdWithOptions(&RootOptions{})
	for _, sub := range cmd.Commands() {
		if sub.Name() == "admin" {
			t.Fatal("expected top-level admin command to be removed")
		}
	}
}

func TestSettingsKubectlCLI(t *testing.T) {
	srv, state := newQuotaPolicyTestServer(t)

	out := mustRunRootCmd(t, srv.URL, "get", "settings")
	if !strings.Contains(out, "PROVISIONING TENANT LIMIT") || !strings.Contains(out, "DEFAULT QUOTA pods") {
		t.Fatalf("unexpected get settings output: %s", out)
	}

	aliasOut := mustRunRootCmd(t, srv.URL, "get", "setting", "-o", "json")
	if !strings.Contains(aliasOut, `"provisioningTenantLimit": 10`) {
		t.Fatalf("unexpected get setting -o json output: %s", aliasOut)
	}

	if _, err := runRootCmd(t, srv.URL, "get", "settings", "extra"); err == nil {
		t.Fatal("expected error for get settings with unexpected positional arg")
	}

	mustRunRootCmd(t, srv.URL, "set", "settings", "--tenant-limit", "50", "--pods", "40", "--apply-to-existing")
	if state.lastSettingsPatch.ProvisioningTenantLimit == nil || *state.lastSettingsPatch.ProvisioningTenantLimit != 50 {
		t.Fatalf("expected tenantLimit=50, got %+v", state.lastSettingsPatch.ProvisioningTenantLimit)
	}
	if !state.lastSettingsPatch.ApplyToExisting {
		t.Fatal("expected applyToExisting=true")
	}
	if state.lastSettingsPatch.DefaultTenantPolicy == nil ||
		state.lastSettingsPatch.DefaultTenantPolicy.ResourceQuota["pods"] != "40" ||
		state.lastSettingsPatch.DefaultTenantPolicy.ResourceQuota["requests.cpu"] != "4" {
		t.Fatalf("expected merged defaultTenantPolicy, got %+v", state.lastSettingsPatch.DefaultTenantPolicy)
	}

	if _, err := runRootCmd(t, srv.URL, "set", "settings"); err == nil {
		t.Fatal("expected error for set settings with no flags")
	}

	if _, err := runRootCmd(t, srv.URL, "set", "settings", "--tenant-limit", "50", "--apply-to-existing"); err == nil {
		t.Fatal("expected error for --apply-to-existing without policy flags")
	}
}

func TestNamespacePolicyKubectlCLI(t *testing.T) {
	srv, state := newQuotaPolicyTestServer(t)

	for _, alias := range []string{"namespace-policy", "namespace-policies", "ns-policy", "nspolicy"} {
		nsOut := mustRunRootCmd(t, srv.URL, "get", alias, "buddy-alice")
		if !strings.Contains(nsOut, "buddy-alice") || !strings.Contains(nsOut, "used: 2, hard: 20") {
			t.Fatalf("unexpected get %s output: %s", alias, nsOut)
		}
	}

	mustRunRootCmd(t, srv.URL, "set", "ns-policy", "buddy-alice", "--pods", "60", "--default-cpu-limit", "2")
	if state.lastPolicyPatch.ResourceQuota["pods"] != "60" || len(state.lastPolicyPatch.ResourceQuota) != 1 {
		t.Fatalf("unexpected policy resourceQuota patch: %+v", state.lastPolicyPatch.ResourceQuota)
	}
	if state.lastPolicyPatch.DefaultLimits["cpu"] != "2" || len(state.lastPolicyPatch.DefaultLimits) != 1 {
		t.Fatalf("unexpected policy defaultLimits patch: %+v", state.lastPolicyPatch.DefaultLimits)
	}

	if _, err := runRootCmd(t, srv.URL, "set", "namespace-policy", "buddy-alice"); err == nil {
		t.Fatal("expected error for set namespace-policy with no flags")
	}

	delOut := mustRunRootCmd(t, srv.URL, "delete", "namespace-policy", "buddy-alice", "-o", "json")
	if !state.resetPolicyHit || !strings.Contains(delOut, `"customOverride": false`) {
		t.Fatalf("unexpected delete namespace-policy -o json output (hit=%v): %s", state.resetPolicyHit, delOut)
	}
}

func TestUserQuotaKubectlCLI(t *testing.T) {
	srv, state := newQuotaPolicyTestServer(t)

	usersOut := mustRunRootCmd(t, srv.URL, "get", "users")
	if !strings.Contains(usersOut, "MAX NAMESPACES") ||
		!strings.Contains(usersOut, "2/10 (override)") ||
		!strings.Contains(usersOut, "1/3") {
		t.Fatalf("unexpected get users output: %s", usersOut)
	}

	mustRunRootCmd(t, srv.URL, "set", "user", "usr_alice", "--disable", "--max-owned-namespaces", "12")
	if state.userDisabled == nil || !*state.userDisabled {
		t.Fatalf("expected user disabled=true, got %+v", state.userDisabled)
	}
	if !state.userQuotaSet || state.lastUserQuota == nil || *state.lastUserQuota != 12 {
		t.Fatalf("expected user quota=12, got set=%v val=%+v", state.userQuotaSet, state.lastUserQuota)
	}

	mustRunRootCmd(t, srv.URL, "set", "user", "usr_alice", "--reset-quota")
	if !state.userQuotaSet || state.lastUserQuota != nil {
		t.Fatalf("expected user quota reset to nil, got %+v", state.lastUserQuota)
	}

	state.userQuotaSet = false
	delOut := mustRunRootCmd(t, srv.URL, "delete", "user-quota", "usr_alice")
	if !state.userQuotaSet || state.lastUserQuota != nil || !strings.Contains(delOut, "reset to global default") {
		t.Fatalf("unexpected delete user-quota output (set=%v val=%+v): %s",
			state.userQuotaSet, state.lastUserQuota, delOut)
	}

	for _, bad := range [][]string{
		{"set", "user", "usr_alice"},
		{"set", "user", "usr_alice", "--enable", "--disable"},
		{"set", "user", "usr_alice", "--max-owned-namespaces", "5", "--reset-quota"},
		{"set", "user", "usr_alice", "--max-owned-namespaces", "-1"},
	} {
		if _, err := runRootCmd(t, srv.URL, bad...); err == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}
}
