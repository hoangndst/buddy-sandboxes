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

const testAdminNamespacePolicyPath = "/api/v1/admin/namespaces/buddy-alice/policy"

type adminPolicyTestState struct {
	lastSettingsPatch apiv1.UpdateSystemSettingsRequest
	lastPolicyPatch   apiv1.UpdateNamespacePolicyRequest
	resetHit          bool
}

func newAdminPolicyTestServer(t *testing.T) (*httptest.Server, *adminPolicyTestState) {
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
	state := &adminPolicyTestState{}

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
		case r.Method == http.MethodGet && r.URL.Path == testAdminNamespacePolicyPath:
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: false,
				Policy:         defaultPolicy,
				Usage:          map[string]string{"pods": "2"},
				Hard:           map[string]string{"pods": "20"},
				UpdatedAt:      &now,
			})
		case r.Method == http.MethodPatch && r.URL.Path == testAdminNamespacePolicyPath:
			_ = json.NewDecoder(r.Body).Decode(&state.lastPolicyPatch)
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: true,
				Policy:         defaultPolicy,
				UpdatedAt:      &now,
			})
		case r.Method == http.MethodDelete && r.URL.Path == testAdminNamespacePolicyPath:
			state.resetHit = true
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: false,
				Policy:         defaultPolicy,
				UpdatedAt:      &now,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, state
}

func runAdminCmd(t *testing.T, endpoint string, args ...string) string {
	t.Helper()
	cmd := newAdminCmd(&RootOptions{Endpoint: endpoint, Token: "admin-token"})
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("admin %v failed: %v", args, err)
	}
	return buf.String()
}

func TestAdminSettingsCLI(t *testing.T) {
	srv, state := newAdminPolicyTestServer(t)

	out := runAdminCmd(t, srv.URL, "settings", "get")
	if !strings.Contains(out, "PROVISIONING TENANT LIMIT") || !strings.Contains(out, "DEFAULT QUOTA pods") {
		t.Fatalf("unexpected settings get output: %s", out)
	}

	runAdminCmd(t, srv.URL, "settings", "set", "--tenant-limit", "50", "--pods", "40", "--apply-to-existing")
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

	emptySet := newAdminCmd(&RootOptions{Endpoint: srv.URL, Token: "admin-token"})
	emptySet.SetArgs([]string{"settings", "set"})
	if err := emptySet.Execute(); err == nil {
		t.Fatal("expected error for admin settings set with no flags")
	}
}

func TestAdminNamespacePolicyCLI(t *testing.T) {
	srv, state := newAdminPolicyTestServer(t)

	nsOut := runAdminCmd(t, srv.URL, "namespace", "policy", "get", "buddy-alice")
	if !strings.Contains(nsOut, "buddy-alice") || !strings.Contains(nsOut, "used: 2, hard: 20") {
		t.Fatalf("unexpected namespace policy get output: %s", nsOut)
	}

	runAdminCmd(t, srv.URL, "namespace", "policy", "set", "buddy-alice", "--pods", "60", "--default-cpu-limit", "2")
	if state.lastPolicyPatch.ResourceQuota["pods"] != "60" || len(state.lastPolicyPatch.ResourceQuota) != 1 {
		t.Fatalf("unexpected policy resourceQuota patch: %+v", state.lastPolicyPatch.ResourceQuota)
	}
	if state.lastPolicyPatch.DefaultLimits["cpu"] != "2" || len(state.lastPolicyPatch.DefaultLimits) != 1 {
		t.Fatalf("unexpected policy defaultLimits patch: %+v", state.lastPolicyPatch.DefaultLimits)
	}

	resetOut := runAdminCmd(t, srv.URL, "namespace", "policy", "reset", "buddy-alice")
	if !state.resetHit || !strings.Contains(resetOut, "CUSTOM OVERRIDE") || !strings.Contains(resetOut, "false") {
		t.Fatalf("unexpected namespace policy reset output (hit=%v): %s", state.resetHit, resetOut)
	}
}
