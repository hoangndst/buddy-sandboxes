package provisioning

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	api "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// TenantPolicy is the versioned namespace policy snapshot used for one
// provisioning operation. Installations supply capacity values explicitly.
type TenantPolicy struct {
	ResourceQuota   map[string]string `json:"resourceQuota"`
	DefaultRequests map[string]string `json:"defaultRequests"`
	DefaultLimits   map[string]string `json:"defaultLimits"`
}

var allowedTenantQuotaKeys = map[string]struct{}{
	"pods":                   {},
	"requests.cpu":           {},
	"requests.memory":        {},
	"limits.cpu":             {},
	"limits.memory":          {},
	"persistentvolumeclaims": {},
	"requests.storage":       {},
}

var allowedTenantLimitKeys = map[string]struct{}{
	"cpu":    {},
	"memory": {},
}

func (p TenantPolicy) Validate() error {
	for key := range p.ResourceQuota {
		if _, ok := allowedTenantQuotaKeys[key]; !ok {
			return fmt.Errorf("unsupported tenant resource quota key %q", key)
		}
	}
	for key := range p.DefaultRequests {
		if _, ok := allowedTenantLimitKeys[key]; !ok {
			return fmt.Errorf("unsupported tenant default request key %q", key)
		}
	}
	for key := range p.DefaultLimits {
		if _, ok := allowedTenantLimitKeys[key]; !ok {
			return fmt.Errorf("unsupported tenant default limit key %q", key)
		}
	}
	requiredQuota := []string{"pods", "requests.cpu", "requests.memory", "limits.cpu", "limits.memory", "persistentvolumeclaims", "requests.storage"}
	for _, name := range requiredQuota {
		value := strings.TrimSpace(p.ResourceQuota[name])
		if value == "" {
			return fmt.Errorf("tenant resource quota %q is required", name)
		}
		if name == "pods" || name == "persistentvolumeclaims" {
			count, err := strconv.ParseInt(value, 10, 64)
			if err != nil || count < 1 {
				return fmt.Errorf("tenant resource quota %q must be a positive integer", name)
			}
			continue
		}
		quantity, err := resource.ParseQuantity(value)
		if err != nil || quantity.Sign() <= 0 {
			return fmt.Errorf("tenant resource quota %q must be a positive Kubernetes quantity", name)
		}
	}
	for _, name := range []string{"cpu", "memory"} {
		request, err := resource.ParseQuantity(strings.TrimSpace(p.DefaultRequests[name]))
		if err != nil || request.Sign() <= 0 {
			return fmt.Errorf("tenant default request %q must be a positive Kubernetes quantity", name)
		}
		limit, err := resource.ParseQuantity(strings.TrimSpace(p.DefaultLimits[name]))
		if err != nil || limit.Sign() <= 0 || request.Cmp(limit) > 0 {
			return fmt.Errorf("tenant default limit %q must be positive and at least its default request", name)
		}
		quotaRequest, err := resource.ParseQuantity(strings.TrimSpace(p.ResourceQuota["requests."+name]))
		if err != nil || quotaRequest.Cmp(request) < 0 {
			return fmt.Errorf("tenant request quota for %q is below its default request", name)
		}
		quotaLimit, err := resource.ParseQuantity(strings.TrimSpace(p.ResourceQuota["limits."+name]))
		if err != nil || quotaLimit.Cmp(limit) < 0 {
			return fmt.Errorf("tenant limit quota for %q is below its default limit", name)
		}
		if quotaRequest.Cmp(quotaLimit) > 0 {
			return fmt.Errorf("tenant limit quota for %q must be at least its request quota", name)
		}
	}
	return nil
}

// Digest returns the SHA-256 hex digest of the JSON-encoded policy snapshot.
func (p TenantPolicy) Digest() string {
	data, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// ToAPIPolicy converts a provisioning policy into its CRD spec representation.
func (p TenantPolicy) ToAPIPolicy() *api.TenantPolicySpec {
	return &api.TenantPolicySpec{
		ResourceQuota:   copyStringMap(p.ResourceQuota),
		DefaultRequests: copyStringMap(p.DefaultRequests),
		DefaultLimits:   copyStringMap(p.DefaultLimits),
	}
}

// FromAPIPolicy converts a CRD policy spec into a provisioning TenantPolicy.
func FromAPIPolicy(spec *api.TenantPolicySpec) TenantPolicy {
	if spec == nil {
		return TenantPolicy{}
	}
	return TenantPolicy{
		ResourceQuota:   copyStringMap(spec.ResourceQuota),
		DefaultRequests: copyStringMap(spec.DefaultRequests),
		DefaultLimits:   copyStringMap(spec.DefaultLimits),
	}
}
