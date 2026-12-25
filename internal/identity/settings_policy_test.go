package identity

import (
	"errors"
	"maps"
	"testing"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func validTestTenantPolicy() apiv1.TenantPolicy {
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

func cloneTenantPolicy(p apiv1.TenantPolicy) apiv1.TenantPolicy {
	return apiv1.TenantPolicy{
		ResourceQuota:   maps.Clone(p.ResourceQuota),
		DefaultRequests: maps.Clone(p.DefaultRequests),
		DefaultLimits:   maps.Clone(p.DefaultLimits),
	}
}

func TestValidateTenantPolicy(t *testing.T) {
	if err := ValidateTenantPolicy(validTestTenantPolicy()); err != nil {
		t.Fatalf("expected valid policy, got error: %v", err)
	}

	large := cloneTenantPolicy(validTestTenantPolicy())
	large.ResourceQuota["pods"] = "10000"
	large.ResourceQuota["persistentvolumeclaims"] = "5000"
	large.ResourceQuota["requests.cpu"] = "500"
	large.ResourceQuota["limits.cpu"] = "1000"
	large.ResourceQuota["requests.memory"] = "2Ti"
	large.ResourceQuota["limits.memory"] = "4Ti"
	large.ResourceQuota["requests.storage"] = "10Ti"
	if err := ValidateTenantPolicy(large); err != nil {
		t.Fatalf("expected large policy without artificial ceiling to pass, got: %v", err)
	}

	for _, key := range requiredTenantQuotaKeys {
		p := cloneTenantPolicy(validTestTenantPolicy())
		delete(p.ResourceQuota, key)
		if err := ValidateTenantPolicy(p); !errors.Is(err, ErrInvalidSetting) {
			t.Fatalf("missing %q: expected ErrInvalidSetting, got %v", key, err)
		}
	}

	cases := []struct {
		name   string
		mutate func(*apiv1.TenantPolicy)
	}{
		{"zero pods", func(p *apiv1.TenantPolicy) { p.ResourceQuota["pods"] = "0" }},
		{"float pods", func(p *apiv1.TenantPolicy) { p.ResourceQuota["pods"] = "2.5" }},
		{"negative pvc", func(p *apiv1.TenantPolicy) { p.ResourceQuota["persistentvolumeclaims"] = "-1" }},
		{"zero storage", func(p *apiv1.TenantPolicy) { p.ResourceQuota["requests.storage"] = "0Gi" }},
		{"bad storage", func(p *apiv1.TenantPolicy) { p.ResourceQuota["requests.storage"] = "bogus" }},
		{"zero default cpu request", func(p *apiv1.TenantPolicy) { p.DefaultRequests["cpu"] = "0" }},
		{"default cpu request exceeds limit", func(p *apiv1.TenantPolicy) { p.DefaultRequests["cpu"] = "2" }},
		{"default mem request exceeds limit", func(p *apiv1.TenantPolicy) { p.DefaultRequests["memory"] = "2Gi" }},
		{"default cpu request exceeds quota", func(p *apiv1.TenantPolicy) {
			p.ResourceQuota["requests.cpu"] = "100m"
		}},
		{"default mem limit exceeds quota", func(p *apiv1.TenantPolicy) {
			p.ResourceQuota["limits.memory"] = "512Mi"
		}},
		{"quota cpu request exceeds quota limit", func(p *apiv1.TenantPolicy) {
			p.ResourceQuota["requests.cpu"] = "12"
			p.ResourceQuota["limits.cpu"] = "8"
		}},
		{"quota mem request exceeds quota limit", func(p *apiv1.TenantPolicy) {
			p.ResourceQuota["requests.memory"] = "24Gi"
			p.ResourceQuota["limits.memory"] = "16Gi"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := cloneTenantPolicy(validTestTenantPolicy())
			tc.mutate(&p)
			if err := ValidateTenantPolicy(p); !errors.Is(err, ErrInvalidSetting) {
				t.Fatalf("%s: expected ErrInvalidSetting, got %v", tc.name, err)
			}
		})
	}
}

func TestSystemSettingsPatchValidate(t *testing.T) {
	largeOwned := 50000
	largeTenants := 5000000
	largeConcurrent := 20000
	policy := validTestTenantPolicy()
	patch := SystemSettingsPatch{
		DefaultMaxOwnedNamespaces:   &largeOwned,
		ProvisioningTenantLimit:     &largeTenants,
		ProvisioningConcurrentLimit: &largeConcurrent,
		DefaultTenantPolicy:         &policy,
	}
	if err := patch.validate(); err != nil {
		t.Fatalf("expected large non-negative patch to validate, got: %v", err)
	}

	neg := -1
	for name, bad := range map[string]SystemSettingsPatch{
		"negative owned":      {DefaultMaxOwnedNamespaces: &neg},
		"negative tenant":     {ProvisioningTenantLimit: &neg},
		"negative concurrent": {ProvisioningConcurrentLimit: &neg},
		"invalid policy":      {DefaultTenantPolicy: &apiv1.TenantPolicy{}},
	} {
		if err := bad.validate(); !errors.Is(err, ErrInvalidSetting) {
			t.Fatalf("%s: expected ErrInvalidSetting, got %v", name, err)
		}
	}
}
