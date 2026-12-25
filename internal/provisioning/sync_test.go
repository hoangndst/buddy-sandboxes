package provisioning

import (
	"context"
	"strings"
	"testing"
	"time"

	api "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestPublisherRefreshesReadinessWhenProvisioningDisabled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	refreshed := make(chan struct{}, 1)
	published := make(chan struct{}, 1)
	p := &Publisher{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.run(ctx, false,
			func(context.Context) error { published <- struct{}{}; return nil },
			func(context.Context) error { refreshed <- struct{}{}; cancel(); return nil },
			time.Millisecond, time.Millisecond)
	}()
	select {
	case <-refreshed:
	case <-time.After(time.Second):
		t.Fatal("readiness refresh did not run while provisioning was disabled")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("publisher did not stop after cancellation")
	}
	select {
	case <-published:
		t.Fatal("publisher created a Tenant while provisioning was disabled")
	default:
	}
}

func newPublisherTestClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	if err := scheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := api.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
}

func TestPublisherApplyTenantPolicy(t *testing.T) {
	ctx := t.Context()
	ns := "buddy-" + strings.Repeat("c", 26)
	opID := "op_" + strings.Repeat("c", 26)
	initial := testTenantPolicy()
	tenant := &api.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: ns, Namespace: SystemNamespace},
		Spec: api.TenantSpec{
			Kind:          "personal",
			OperationID:   opID,
			UserID:        "usr_publisher_test_123",
			PolicyVersion: "local-v1",
			PolicyDigest:  initial.Digest(),
			Proof:         strings.Repeat("1", 64),
			Policy:        initial.ToAPIPolicy(),
		},
	}
	c := newPublisherTestClient(t, tenant)
	p := &Publisher{Client: c, SystemNamespace: SystemNamespace}

	updated := testTenantPolicy()
	updated.ResourceQuota = copyStringMap(updated.ResourceQuota)
	updated.ResourceQuota["pods"] = "75"
	newProof := strings.Repeat("2", 64)

	if err := p.ApplyTenantPolicy(ctx, Operation{ID: "op_wrong", Namespace: ns}, updated, newProof); err == nil {
		t.Fatal("expected operation mismatch error")
	}
	badPolicy := updated
	badPolicy.ResourceQuota = copyStringMap(updated.ResourceQuota)
	badPolicy.ResourceQuota["pods"] = "0"
	if err := p.ApplyTenantPolicy(ctx, Operation{ID: opID, Namespace: ns}, badPolicy, newProof); err == nil {
		t.Fatal("expected invalid policy error")
	}
	if err := p.ApplyTenantPolicy(ctx, Operation{ID: opID, Namespace: ns}, updated, newProof); err != nil {
		t.Fatalf("ApplyTenantPolicy: %v", err)
	}

	var got api.Tenant
	if err := c.Get(ctx, client.ObjectKey{Namespace: SystemNamespace, Name: ns}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Spec.PolicyVersion != "local-v1" || got.Spec.PolicyDigest != updated.Digest() || got.Spec.Proof != newProof {
		t.Fatalf("unexpected tenant spec after ApplyTenantPolicy: %+v", got.Spec)
	}
	if !equality.Semantic.DeepEqual(got.Spec.Policy, updated.ToAPIPolicy()) {
		t.Fatalf("tenant inline policy=%+v, want %+v", got.Spec.Policy, updated.ToAPIPolicy())
	}
}

func TestPublisherSyncTenantQuotaLimit(t *testing.T) {
	ctx := t.Context()
	q := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Name: QuotaName, Namespace: SystemNamespace},
		Spec:       corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{TenantCount: resource.MustParse("20")}},
	}
	c := newPublisherTestClient(t, q)
	p := &Publisher{Client: c, SystemNamespace: SystemNamespace}

	if err := p.SyncTenantQuotaLimit(ctx, 0); err == nil {
		t.Fatal("expected error for tenantLimit < 1")
	}
	if err := p.SyncTenantQuotaLimit(ctx, 50); err != nil {
		t.Fatalf("SyncTenantQuotaLimit(50): %v", err)
	}
	var got corev1.ResourceQuota
	if err := c.Get(ctx, client.ObjectKey{Namespace: SystemNamespace, Name: QuotaName}, &got); err != nil {
		t.Fatal(err)
	}
	if val := got.Spec.Hard[TenantCount]; val.String() != "50" {
		t.Fatalf("quota hard=%s, want 50", val.String())
	}
	// Repeating the same limit is a no-op.
	if err := p.SyncTenantQuotaLimit(ctx, 50); err != nil {
		t.Fatalf("SyncTenantQuotaLimit(50) repeat: %v", err)
	}
}

func TestPublisherGetNamespaceQuotaUsage(t *testing.T) {
	ctx := t.Context()
	ns := "buddy-" + strings.Repeat("d", 26)
	q := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Name: TenantCapacityQuotaName, Namespace: ns},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("20"), corev1.ResourceRequestsCPU: resource.MustParse("8")},
		},
		Status: corev1.ResourceQuotaStatus{
			Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("20"), corev1.ResourceRequestsCPU: resource.MustParse("8")},
			Used: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("3"), corev1.ResourceRequestsCPU: resource.MustParse("500m")},
		},
	}
	nsFallback := "buddy-" + strings.Repeat("e", 26)
	qFallback := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Name: TenantCapacityQuotaName, Namespace: nsFallback},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{corev1.ResourcePods: resource.MustParse("15")},
		},
	}
	c := newPublisherTestClient(t, q, qFallback)
	p := &Publisher{Client: c, SystemNamespace: SystemNamespace}

	used, hard, err := p.GetNamespaceQuotaUsage(ctx, ns)
	if err != nil {
		t.Fatalf("GetNamespaceQuotaUsage: %v", err)
	}
	if used["pods"] != "3" || used["requests.cpu"] != "500m" || hard["pods"] != "20" || hard["requests.cpu"] != "8" {
		t.Fatalf("unexpected usage=%v hard=%v", used, hard)
	}
	usedFB, hardFB, err := p.GetNamespaceQuotaUsage(ctx, nsFallback)
	if err != nil {
		t.Fatalf("GetNamespaceQuotaUsage fallback: %v", err)
	}
	if len(usedFB) != 0 || hardFB["pods"] != "15" {
		t.Fatalf("unexpected fallback usage=%v hard=%v", usedFB, hardFB)
	}
	if _, _, err := p.GetNamespaceQuotaUsage(ctx, ""); err == nil {
		t.Fatal("expected error for empty namespace")
	}
}

func TestTenantPolicyRejectsUnknownKeys(t *testing.T) {
	p := testTenantPolicy()
	p.ResourceQuota = copyStringMap(p.ResourceQuota)
	p.ResourceQuota["request.cpu"] = "8"
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "unsupported tenant resource quota key") {
		t.Fatalf("expected unknown resourceQuota key error, got %v", err)
	}

	p = testTenantPolicy()
	p.DefaultRequests = copyStringMap(p.DefaultRequests)
	p.DefaultRequests["ephemeral-storage"] = "1Gi"
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "unsupported tenant default request key") {
		t.Fatalf("expected unknown defaultRequests key error, got %v", err)
	}

	p = testTenantPolicy()
	p.DefaultLimits = copyStringMap(p.DefaultLimits)
	p.DefaultLimits["gpu"] = "1"
	if err := p.Validate(); err == nil || !strings.Contains(err.Error(), "unsupported tenant default limit key") {
		t.Fatalf("expected unknown defaultLimits key error, got %v", err)
	}
}

func TestPublisherRetriesOnConflict(t *testing.T) {
	ctx := t.Context()
	ns := "buddy-" + strings.Repeat("f", 26)
	opID := "op_" + strings.Repeat("f", 26)
	initial := testTenantPolicy()
	tenant := &api.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: ns, Namespace: SystemNamespace},
		Spec: api.TenantSpec{
			Kind:          "personal",
			OperationID:   opID,
			UserID:        "usr_publisher_retry_123",
			PolicyVersion: "local-v1",
			PolicyDigest:  initial.Digest(),
			Proof:         strings.Repeat("1", 64),
			Policy:        initial.ToAPIPolicy(),
		},
	}
	quota := &corev1.ResourceQuota{
		ObjectMeta: metav1.ObjectMeta{Name: QuotaName, Namespace: SystemNamespace},
		Spec:       corev1.ResourceQuotaSpec{Hard: corev1.ResourceList{TenantCount: resource.MustParse("20")}},
	}
	s := runtime.NewScheme()
	if err := scheme.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	if err := api.AddToScheme(s); err != nil {
		t.Fatal(err)
	}
	tenantConflicts := 0
	quotaConflicts := 0
	c := fake.NewClientBuilder().WithScheme(s).WithObjects(tenant, quota).WithInterceptorFuncs(interceptor.Funcs{
		Update: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
			switch obj.(type) {
			case *api.Tenant:
				if tenantConflicts == 0 {
					tenantConflicts++
					return apierrors.NewConflict(schema.GroupResource{Group: "sandboxes.buddy.io", Resource: "tenants"}, obj.GetName(), nil)
				}
			case *corev1.ResourceQuota:
				if quotaConflicts == 0 {
					quotaConflicts++
					return apierrors.NewConflict(schema.GroupResource{Resource: "resourcequotas"}, obj.GetName(), nil)
				}
			}
			return cl.Update(ctx, obj, opts...)
		},
	}).Build()

	p := &Publisher{Client: c, SystemNamespace: SystemNamespace}
	updated := testTenantPolicy()
	updated.ResourceQuota = copyStringMap(updated.ResourceQuota)
	updated.ResourceQuota["pods"] = "90"
	if err := p.ApplyTenantPolicy(ctx, Operation{ID: opID, Namespace: ns}, updated, strings.Repeat("3", 64)); err != nil {
		t.Fatalf("ApplyTenantPolicy conflict retry failed: %v", err)
	}
	if tenantConflicts != 1 {
		t.Fatalf("expected 1 tenant conflict retry, got %d", tenantConflicts)
	}
	if err := p.SyncTenantQuotaLimit(ctx, 42); err != nil {
		t.Fatalf("SyncTenantQuotaLimit conflict retry failed: %v", err)
	}
	if quotaConflicts != 1 {
		t.Fatalf("expected 1 quota conflict retry, got %d", quotaConflicts)
	}
}
