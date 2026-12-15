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
	obj := &api.Tenant{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: SystemNamespace, UID: "tenant-uid", Generation: 1}, Spec: api.TenantSpec{OperationID: "op_a", UserID: "usr_a", PolicyVersion: "v1", PolicyDigest: testTenantPolicy().digest()}}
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
