package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const testNamespacePolicyPath = "/api/v1/admin/namespaces/buddy-alice/policy"

func TestSettingsAndNamespacePolicyClient(t *testing.T) {
	samplePolicy := apiv1.TenantPolicy{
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

	var gotSettingsPatch apiv1.UpdateSystemSettingsRequest
	var gotPolicyPatch apiv1.UpdateNamespacePolicyRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/admin/settings":
			_ = json.NewEncoder(w).Encode(apiv1.SystemSettingsResponse{
				DefaultMaxOwnedNamespaces: 3,
				ProvisioningEnabled:       true,
				ProvisioningTenantLimit:   10,
				DefaultTenantPolicy:       &samplePolicy,
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/admin/settings":
			if err := json.NewDecoder(r.Body).Decode(&gotSettingsPatch); err != nil {
				t.Errorf("decode settings patch: %v", err)
			}
			_ = json.NewEncoder(w).Encode(apiv1.SystemSettingsResponse{
				DefaultMaxOwnedNamespaces: 5,
				ProvisioningEnabled:       true,
				ProvisioningTenantLimit:   50,
				DefaultTenantPolicy:       gotSettingsPatch.DefaultTenantPolicy,
			})
		case r.Method == http.MethodGet && r.URL.Path == testNamespacePolicyPath:
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: false,
				Policy:         samplePolicy,
				Usage:          map[string]string{"pods": "1"},
				Hard:           map[string]string{"pods": "20"},
			})
		case r.Method == http.MethodPatch && r.URL.Path == testNamespacePolicyPath:
			if err := json.NewDecoder(r.Body).Decode(&gotPolicyPatch); err != nil {
				t.Errorf("decode policy patch: %v", err)
			}
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: true,
				Policy:         samplePolicy,
			})
		case r.Method == http.MethodDelete && r.URL.Path == testNamespacePolicyPath:
			_ = json.NewEncoder(w).Encode(apiv1.NamespacePolicyResponse{
				Namespace:      "buddy-alice",
				PolicyVersion:  "v1",
				CustomOverride: false,
				Policy:         samplePolicy,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{Endpoint: srv.URL, Token: "admin-token"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	gotSettings, err := c.GetSystemSettings(ctx)
	if err != nil {
		t.Fatalf("GetSystemSettings: %v", err)
	}
	if gotSettings.DefaultTenantPolicy == nil || gotSettings.DefaultTenantPolicy.ResourceQuota["pods"] != "20" {
		t.Fatalf("unexpected settings: %+v", gotSettings)
	}

	limit := 50
	updatedSettings, err := c.UpdateSystemSettings(ctx, &apiv1.UpdateSystemSettingsRequest{
		ProvisioningTenantLimit: &limit,
		DefaultTenantPolicy:     &samplePolicy,
		ApplyToExisting:         true,
	})
	if err != nil {
		t.Fatalf("UpdateSystemSettings: %v", err)
	}
	if !gotSettingsPatch.ApplyToExisting || updatedSettings.ProvisioningTenantLimit != 50 {
		t.Fatalf("unexpected settings update: patch=%+v resp=%+v", gotSettingsPatch, updatedSettings)
	}

	nsPolicy, err := c.GetNamespacePolicy(ctx, "buddy-alice")
	if err != nil {
		t.Fatalf("GetNamespacePolicy: %v", err)
	}
	if nsPolicy.Namespace != "buddy-alice" || nsPolicy.Usage["pods"] != "1" {
		t.Fatalf("unexpected namespace policy: %+v", nsPolicy)
	}

	updatedPolicy, err := c.UpdateNamespacePolicy(ctx, "buddy-alice", &apiv1.UpdateNamespacePolicyRequest{
		ResourceQuota: map[string]string{"pods": "50"},
	})
	if err != nil {
		t.Fatalf("UpdateNamespacePolicy: %v", err)
	}
	if gotPolicyPatch.ResourceQuota["pods"] != "50" || !updatedPolicy.CustomOverride {
		t.Fatalf("unexpected namespace policy update: patch=%+v resp=%+v", gotPolicyPatch, updatedPolicy)
	}

	resetPolicy, err := c.ResetNamespacePolicy(ctx, "buddy-alice")
	if err != nil {
		t.Fatalf("ResetNamespacePolicy: %v", err)
	}
	if resetPolicy.CustomOverride {
		t.Fatalf("expected customOverride=false after reset, got %+v", resetPolicy)
	}
}
