package provisioning

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"
)

// TenantPolicy is the versioned namespace policy snapshot used for one
// provisioning operation. Installations supply capacity values explicitly.
type TenantPolicy struct {
	ResourceQuota   map[string]string `json:"resourceQuota"`
	DefaultRequests map[string]string `json:"defaultRequests"`
	DefaultLimits   map[string]string `json:"defaultLimits"`
}

func (p TenantPolicy) Validate() error {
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
		if _, err := resource.ParseQuantity(value); err != nil {
			return fmt.Errorf("tenant resource quota %q is invalid", name)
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
		quotaRequest, err := resource.ParseQuantity(p.ResourceQuota["requests."+name])
		if err != nil || quotaRequest.Cmp(request) < 0 {
			return fmt.Errorf("tenant request quota for %q is below its default request", name)
		}
		quotaLimit, err := resource.ParseQuantity(p.ResourceQuota["limits."+name])
		if err != nil || quotaLimit.Cmp(limit) < 0 {
			return fmt.Errorf("tenant limit quota for %q is below its default limit", name)
		}
	}
	return nil
}

func (p TenantPolicy) digest() string {
	data, _ := json.Marshal(p)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
