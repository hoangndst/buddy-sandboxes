package provisioning

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	admission "k8s.io/api/admissionregistration/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/yaml"

	api "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const testNamespaceUID = "namespace-uid"

func TestTenantReconciliation(t *testing.T) {
	ctx := t.Context()
	s := runtime.NewScheme()
	if err := scheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := api.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("a", 32))
	name := "buddy-" + strings.Repeat("a", 26)
	obj := &api.Tenant{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: SystemNamespace, UID: "tenant-uid", Generation: 1}, Spec: api.TenantSpec{OperationID: "op_a", UserID: "usr_a", PolicyVersion: "v1", PolicyDigest: testTenantPolicy().Digest()}}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("buddy-tenant-v1|" + SystemNamespace + "|" + name + "|op_a|usr_a|v1|" + obj.Spec.PolicyDigest))
	obj.Spec.Proof = hex.EncodeToString(mac.Sum(nil))
	hard := corev1.ResourceList{TenantCount: resource.MustParse("4")}
	q := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: QuotaName, Namespace: SystemNamespace}, Spec: corev1.ResourceQuotaSpec{Hard: hard}, Status: corev1.ResourceQuotaStatus{Hard: hard}}
	c := fake.NewClientBuilder().WithScheme(s).WithStatusSubresource(&api.Tenant{}).WithObjects(obj, q).Build()
	f, err := os.Open("../../config/tenancy/admission.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	dec := yaml.NewYAMLOrJSONDecoder(f, 4096)
	for _, resource := range []client.Object{&admission.ValidatingAdmissionPolicy{}, &admission.ValidatingAdmissionPolicyBinding{}, &admission.ValidatingAdmissionPolicy{}, &admission.ValidatingAdmissionPolicyBinding{}} {
		if err := dec.Decode(resource); err != nil {
			t.Fatal(err)
		}
		if err := c.Create(ctx, resource); err != nil {
			t.Fatal(err)
		}
	}
	r := TenantReconciler{Client: c, SystemNamespace: SystemNamespace, Key: key, Policies: map[string]TenantPolicy{"v1": testTenantPolicy()}}
	forged := obj.DeepCopy()
	forged.Spec.UserID = "another"
	if reason, _ := r.ensure(ctx, forged); reason != invalidReservation {
		t.Fatal(reason)
	}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(obj)}
	reconcile := func() {
		t.Helper()
		if _, err := r.Reconcile(ctx, req); err != nil {
			t.Fatal(err)
		}
		if err := c.Get(ctx, req.NamespacedName, obj); err != nil {
			t.Fatal(err)
		}
	}
	reconcile()
	var ns corev1.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
		t.Fatal(err)
	}
	if len(ns.OwnerReferences) != 0 || verifiedUntil(obj) != nil {
		t.Fatal("unsafe namespace creation")
	}
	ns.UID = testNamespaceUID
	if err := c.Update(ctx, &ns); err != nil {
		t.Fatal(err)
	}
	ns.Status.Phase = corev1.NamespaceActive
	if err := c.Status().Update(ctx, &ns); err != nil {
		t.Fatal(err)
	}
	reconcile()
	reconcile()
	if verifiedUntil(obj) == nil {
		t.Fatalf("not ready: %+v", obj.Status)
	}
	if err := c.Delete(ctx, &ns); err != nil {
		t.Fatal(err)
	}
	reconcile()
	if verifiedUntil(obj) != nil || obj.Status.Conditions[0].Reason != namespaceLost {
		t.Fatal(obj.Status)
	}
}

func TestTenantControllerRBACAllowsFinalizerUpdates(t *testing.T) {
	f, err := os.Open("../../config/tenancy/resources.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	dec := yaml.NewYAMLOrJSONDecoder(f, 4096)
	var controllerRole *rbacv1.ClusterRole
	for {
		var role rbacv1.ClusterRole
		err := dec.Decode(&role)
		if err != nil {
			break
		}
		if role.Kind == "ClusterRole" && role.Name == "buddy-tenant-controller" {
			controllerRole = &role
			break
		}
	}
	if controllerRole == nil {
		t.Fatal("buddy-tenant-controller ClusterRole not found")
	}
	hasTenantUpdate := false
	hasFinalizerUpdate := false
	for _, rule := range controllerRole.Rules {
		for _, res := range rule.Resources {
			for _, verb := range rule.Verbs {
				if res == "tenants" && verb == "update" {
					hasTenantUpdate = true
				}
				if res == "tenants/finalizers" && verb == "update" {
					hasFinalizerUpdate = true
				}
			}
		}
	}
	if !hasTenantUpdate || !hasFinalizerUpdate {
		t.Fatalf("missing tenant update permissions: tenants=%v tenants/finalizers=%v", hasTenantUpdate, hasFinalizerUpdate)
	}
}

func TestTenantObjectsLabelSafeUserID(t *testing.T) {
	rawUserID := "-abc_123_def_456_"
	claim := Claim{
		Operation: Operation{
			ID:        "op-label-test",
			UserID:    rawUserID,
			Namespace: "buddy-label-test",
		},
		PolicyVersion: "v1",
		Policy:        testTenantPolicy(),
	}
	objs, err := tenantObjects(claim, "uid-1", "buddy-sandboxes-system")
	if err != nil {
		t.Fatalf("tenantObjects: %v", err)
	}
	ns := objs[0].(*corev1.Namespace)
	lbl := ns.Labels["buddy.io/user-id"]
	if errs := validation.IsValidLabelValue(lbl); len(errs) > 0 {
		t.Fatalf("expected valid k8s label value, got %q: %v", lbl, errs)
	}
	if ns.Annotations[UserAnnotation] != rawUserID {
		t.Fatalf("expected raw user ID %q in annotation, got %q", rawUserID, ns.Annotations[UserAnnotation])
	}
	if !resourceOwnedBy(ns, claim) {
		t.Fatal("expected resourceOwnedBy to match rawUserID in annotation")
	}
}

func signTestTenant(key []byte, t *api.Tenant) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(strings.Join([]string{"buddy-tenant-v1", t.Namespace, t.Name, t.Spec.OperationID, t.Spec.UserID, t.Spec.PolicyVersion, t.Spec.PolicyDigest}, "|")))
	return hex.EncodeToString(mac.Sum(nil))
}

func loadAdmissionObjects(t *testing.T, c client.Client) {
	t.Helper()
	f, err := os.Open("../../config/tenancy/admission.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	dec := yaml.NewYAMLOrJSONDecoder(f, 4096)
	for _, res := range []client.Object{&admission.ValidatingAdmissionPolicy{}, &admission.ValidatingAdmissionPolicyBinding{}, &admission.ValidatingAdmissionPolicy{}, &admission.ValidatingAdmissionPolicyBinding{}} {
		if err := dec.Decode(res); err != nil {
			t.Fatal(err)
		}
		if err := c.Create(t.Context(), res); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTenantReconciliationInlinePolicyAndUpdate(t *testing.T) {
	ctx := t.Context()
	s := runtime.NewScheme()
	if err := scheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := api.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("b", 32))
	name := "buddy-" + strings.Repeat("b", 26)
	inlinePolicy := testTenantPolicy()
	inlinePolicy.ResourceQuota["pods"] = "120"
	inlinePolicy.ResourceQuota["requests.cpu"] = "64"
	inlinePolicy.ResourceQuota["limits.cpu"] = "128"
	inlinePolicy.ResourceQuota["requests.memory"] = "128Gi"
	inlinePolicy.ResourceQuota["limits.memory"] = "256Gi"
	inlinePolicy.ResourceQuota["persistentvolumeclaims"] = "40"
	inlinePolicy.ResourceQuota["requests.storage"] = "2Ti"

	obj := &api.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: SystemNamespace, UID: "tenant-inline-uid", Generation: 1},
		Spec: api.TenantSpec{
			Kind:          "personal",
			OperationID:   "op_" + strings.Repeat("b", 26),
			UserID:        "usr_inline_user_1234",
			PolicyVersion: "custom-v1",
			PolicyDigest:  inlinePolicy.Digest(),
			Policy:        inlinePolicy.ToAPIPolicy(),
		},
	}
	obj.Spec.Proof = signTestTenant(key, obj)
	hard := corev1.ResourceList{TenantCount: resource.MustParse("4")}
	q := &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: QuotaName, Namespace: SystemNamespace}, Spec: corev1.ResourceQuotaSpec{Hard: hard}, Status: corev1.ResourceQuotaStatus{Hard: hard}}
	c := fake.NewClientBuilder().WithScheme(s).WithStatusSubresource(&api.Tenant{}).WithObjects(obj, q).Build()
	loadAdmissionObjects(t, c)

	// Empty Policies map verifies inline Tenant.Spec.Policy does not require controller-side lookup.
	r := TenantReconciler{Client: c, SystemNamespace: SystemNamespace, Key: key}

	// Forged HMAC proof fails authorization.
	badProof := obj.DeepCopy()
	badProof.Spec.Proof = strings.Repeat("0", 64)
	if reason, _ := r.ensure(ctx, badProof); reason != invalidReservation {
		t.Fatalf("bad proof reason=%q, want %q", reason, invalidReservation)
	}

	// Digest mismatch with valid HMAC fails with UnknownPolicy.
	badDigest := obj.DeepCopy()
	badDigest.Spec.PolicyDigest = strings.Repeat("f", 64)
	badDigest.Spec.Proof = signTestTenant(key, badDigest)
	if reason, _ := r.ensure(ctx, badDigest); reason != "UnknownPolicy" {
		t.Fatalf("digest mismatch reason=%q, want UnknownPolicy", reason)
	}

	// Invalid inline policy with valid HMAC fails with InvalidPolicy.
	invalidPolicy := inlinePolicy
	invalidPolicy.ResourceQuota = copyStringMap(inlinePolicy.ResourceQuota)
	invalidPolicy.ResourceQuota["requests.storage"] = "0"
	badInline := obj.DeepCopy()
	badInline.Spec.Policy = invalidPolicy.ToAPIPolicy()
	badInline.Spec.PolicyDigest = invalidPolicy.Digest()
	badInline.Spec.Proof = signTestTenant(key, badInline)
	if reason, err := r.ensure(ctx, badInline); reason != "InvalidPolicy" || err == nil {
		t.Fatalf("invalid inline policy reason=%q err=%v, want InvalidPolicy with error", reason, err)
	}

	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(obj)}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	var ns corev1.Namespace
	if err := c.Get(ctx, client.ObjectKey{Name: name}, &ns); err != nil {
		t.Fatal(err)
	}
	ns.UID = "ns-inline-uid"
	if err := c.Update(ctx, &ns); err != nil {
		t.Fatal(err)
	}
	ns.Status.Phase = corev1.NamespaceActive
	if err := c.Status().Update(ctx, &ns); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	var nsQuota corev1.ResourceQuota
	if err := c.Get(ctx, client.ObjectKey{Namespace: name, Name: TenantCapacityQuotaName}, &nsQuota); err != nil {
		t.Fatal(err)
	}
	if got := nsQuota.Spec.Hard[corev1.ResourcePods]; got.String() != "120" {
		t.Fatalf("pods quota=%s, want 120", got.String())
	}

	// Update inline policy and verify controller converges namespace ResourceQuota.
	if err := c.Get(ctx, req.NamespacedName, obj); err != nil {
		t.Fatal(err)
	}
	updatedPolicy := inlinePolicy
	updatedPolicy.ResourceQuota = copyStringMap(inlinePolicy.ResourceQuota)
	updatedPolicy.ResourceQuota["pods"] = "250"
	obj.Spec.Policy = updatedPolicy.ToAPIPolicy()
	obj.Spec.PolicyDigest = updatedPolicy.Digest()
	obj.Spec.Proof = signTestTenant(key, obj)
	obj.Generation = 2
	if err := c.Update(ctx, obj); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Reconcile(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKey{Namespace: name, Name: TenantCapacityQuotaName}, &nsQuota); err != nil {
		t.Fatal(err)
	}
	if got := nsQuota.Spec.Hard[corev1.ResourcePods]; got.String() != "250" {
		t.Fatalf("updated pods quota=%s, want 250", got.String())
	}
}

func TestTenantPolicyValidationAndConversion(t *testing.T) {
	high := TenantPolicy{
		ResourceQuota: map[string]string{
			"pods":                   "1000",
			"requests.cpu":           "512",
			"requests.memory":        "1Ti",
			"limits.cpu":             "1024",
			"limits.memory":          "2Ti",
			"persistentvolumeclaims": "500",
			"requests.storage":       "10Ti",
		},
		DefaultRequests: map[string]string{"cpu": "250m", "memory": "512Mi"},
		DefaultLimits:   map[string]string{"cpu": "4", "memory": "8Gi"},
	}
	if err := high.Validate(); err != nil {
		t.Fatalf("expected high-capacity policy to validate, got %v", err)
	}
	roundTrip := FromAPIPolicy(high.ToAPIPolicy())
	if roundTrip.Digest() != high.Digest() {
		t.Fatalf("round-trip digest mismatch: got %s want %s", roundTrip.Digest(), high.Digest())
	}
	if empty := FromAPIPolicy(nil); empty.Validate() == nil {
		t.Fatal("expected nil API policy conversion to fail Validate")
	}

	cases := []struct {
		name   string
		mutate func(*TenantPolicy)
	}{
		{"zero storage", func(p *TenantPolicy) { p.ResourceQuota["requests.storage"] = "0" }},
		{"negative storage", func(p *TenantPolicy) { p.ResourceQuota["requests.storage"] = "-5Gi" }},
		{"non-integer pods", func(p *TenantPolicy) { p.ResourceQuota["pods"] = "2.5" }},
		{"missing key", func(p *TenantPolicy) { delete(p.ResourceQuota, "persistentvolumeclaims") }},
		{"request quota above limit quota", func(p *TenantPolicy) {
			p.ResourceQuota["requests.cpu"] = "16"
			p.ResourceQuota["limits.cpu"] = "8"
		}},
		{"default request above default limit", func(p *TenantPolicy) {
			p.DefaultRequests["memory"] = "4Gi"
			p.DefaultLimits["memory"] = "2Gi"
		}},
		{"default limit above quota limit", func(p *TenantPolicy) {
			p.DefaultLimits["cpu"] = "10"
			p.ResourceQuota["limits.cpu"] = "8"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := testTenantPolicy()
			p.ResourceQuota = copyStringMap(p.ResourceQuota)
			p.DefaultRequests = copyStringMap(p.DefaultRequests)
			p.DefaultLimits = copyStringMap(p.DefaultLimits)
			tc.mutate(&p)
			if err := p.Validate(); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestTenantPublisherRBACAllowsPolicyAndQuotaUpdates(t *testing.T) {
	f, err := os.Open("../../config/tenancy/resources.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	dec := yaml.NewYAMLOrJSONDecoder(f, 4096)
	var publisherRole *rbacv1.Role
	for {
		var role rbacv1.Role
		if err := dec.Decode(&role); err != nil {
			break
		}
		if role.Kind == "Role" && role.Name == "buddy-tenant-publisher" {
			publisherRole = &role
			break
		}
	}
	if publisherRole == nil {
		t.Fatal("buddy-tenant-publisher Role not found")
	}
	tenantVerbs := map[string]bool{}
	quotaVerbs := map[string]bool{}
	hasQuotaName := false
	for _, rule := range publisherRole.Rules {
		for _, res := range rule.Resources {
			if res == "tenants" {
				for _, v := range rule.Verbs {
					tenantVerbs[v] = true
				}
			}
			if res == "resourcequotas" {
				for _, rn := range rule.ResourceNames {
					if rn == QuotaName {
						hasQuotaName = true
					}
				}
				for _, v := range rule.Verbs {
					quotaVerbs[v] = true
				}
			}
		}
	}
	for _, verb := range []string{"get", "create", "list", "update", "patch", "delete"} {
		if !tenantVerbs[verb] {
			t.Errorf("buddy-tenant-publisher missing tenants verb %q", verb)
		}
	}
	if !hasQuotaName {
		t.Errorf("buddy-tenant-publisher missing resourceNames=%q", QuotaName)
	}
	for _, verb := range []string{"get", "update", "patch"} {
		if !quotaVerbs[verb] {
			t.Errorf("buddy-tenant-publisher missing resourcequotas verb %q", verb)
		}
	}
}
