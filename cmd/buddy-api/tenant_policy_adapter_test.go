package main

import (
	"context"
	"errors"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/hoangndst/buddy-sandboxes/internal/gateway"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type fakePolicyStore struct {
	records    map[string]provisioning.NamespacePolicyRecord
	statusByNS map[string]string
	lastFlags  map[string]bool
	updated    []string
}

func (f *fakePolicyStore) GetTenantPolicy(_ context.Context, namespace string) (provisioning.NamespacePolicyRecord, error) {
	rec, ok := f.records[namespace]
	if !ok {
		return provisioning.NamespacePolicyRecord{}, provisioning.ErrOperation
	}
	return rec, nil
}

func (f *fakePolicyStore) ListManagedTenantNamespaces(_ context.Context) ([]string, error) {
	out := make([]string, 0, len(f.records))
	for ns := range f.records {
		out = append(out, ns)
	}
	return out, nil
}

func (f *fakePolicyStore) UpdateTenantPolicy(
	_ context.Context,
	namespace string,
	policy provisioning.TenantPolicy,
	_ string,
	customOverride bool,
) (provisioning.Operation, string, error) {
	rec, ok := f.records[namespace]
	if !ok {
		return provisioning.Operation{}, "", provisioning.ErrOperation
	}
	rec.Policy = policy
	rec.CustomOverride = customOverride
	rec.UpdatedAt = time.Unix(1700000000, 0).UTC()
	f.records[namespace] = rec
	if f.lastFlags == nil {
		f.lastFlags = make(map[string]bool)
	}
	f.lastFlags[namespace] = customOverride
	f.updated = append(f.updated, namespace)
	return provisioning.Operation{ID: rec.OperationID, Namespace: namespace, Status: f.statusByNS[namespace]}, "proof-" + namespace, nil
}

type fakePolicyPublisher struct {
	syncedLimits []int
	applyErrByNS map[string]error
	applied      []string
	usageErr     error
	used         map[string]string
	hard         map[string]string
}

func (f *fakePolicyPublisher) ApplyTenantPolicy(
	_ context.Context,
	op provisioning.Operation,
	_ provisioning.TenantPolicy,
	_ string,
) error {
	f.applied = append(f.applied, op.Namespace)
	if err, ok := f.applyErrByNS[op.Namespace]; ok {
		return err
	}
	return nil
}

func (f *fakePolicyPublisher) SyncTenantQuotaLimit(_ context.Context, tenantLimit int) error {
	f.syncedLimits = append(f.syncedLimits, tenantLimit)
	return nil
}

func (f *fakePolicyPublisher) GetNamespaceQuotaUsage(_ context.Context, _ string) (used, hard map[string]string, err error) {
	if f.usageErr != nil {
		return nil, nil, f.usageErr
	}
	return f.used, f.hard, nil
}

func testSamplePolicy() apiv1.TenantPolicy {
	return apiv1.TenantPolicy{
		ResourceQuota: map[string]string{
			"pods":                   "8",
			"requests.cpu":           "4",
			"requests.memory":        "8Gi",
			"limits.cpu":             "8",
			"limits.memory":          "16Gi",
			"persistentvolumeclaims": "4",
			"requests.storage":       "40Gi",
		},
		DefaultRequests: map[string]string{"cpu": "250m", "memory": "256Mi"},
		DefaultLimits:   map[string]string{"cpu": "1", "memory": "1Gi"},
	}
}

func TestTenantPolicyAdapter(t *testing.T) {
	ctx := context.Background()
	store := &fakePolicyStore{
		records: map[string]provisioning.NamespacePolicyRecord{
			"ns-default": {Namespace: "ns-default", OperationID: "op-1", PolicyVersion: "v1"},
			"ns-custom":  {Namespace: "ns-custom", OperationID: "op-2", PolicyVersion: "v1", CustomOverride: true},
			"ns-pending": {Namespace: "ns-pending", OperationID: "op-3", PolicyVersion: "v1"},
		},
	}
	pub := &fakePolicyPublisher{
		applyErrByNS: map[string]error{
			"ns-pending": apierrors.NewNotFound(schema.GroupResource{Group: "sandboxes.buddy.io", Resource: "tenants"}, "op-3"),
		},
		used: map[string]string{"pods": "1"},
		hard: map[string]string{"pods": "8"},
	}
	adapter := newTenantPolicyAdapter(store, pub)

	// 1. tenantLimit < 1 is a no-op; positive values sync.
	if err := adapter.SyncTenantQuotaLimit(ctx, 0); err != nil {
		t.Fatalf("SyncTenantQuotaLimit(0): %v", err)
	}
	if len(pub.syncedLimits) != 0 {
		t.Fatalf("expected no K8s quota sync for limit=0, got %v", pub.syncedLimits)
	}
	if err := adapter.SyncTenantQuotaLimit(ctx, 12); err != nil {
		t.Fatalf("SyncTenantQuotaLimit(12): %v", err)
	}
	if len(pub.syncedLimits) != 1 || pub.syncedLimits[0] != 12 {
		t.Fatalf("expected synced limit [12], got %v", pub.syncedLimits)
	}

	// 2. SyncDefaultPolicyToExisting skips CustomOverride and ignores Tenant NotFound for pending ops.
	count, err := adapter.SyncDefaultPolicyToExisting(ctx, "admin-1", testSamplePolicy())
	if err != nil {
		t.Fatalf("SyncDefaultPolicyToExisting: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected 2 updated namespaces, got %d (updated=%v)", count, store.updated)
	}
	if _, touchedCustom := store.lastFlags["ns-custom"]; touchedCustom {
		t.Fatalf("expected custom override namespace to be skipped")
	}

	// 3. GetNamespacePolicy maps ErrOperation to ErrManagedNamespaceNotFound and tolerates usage errors.
	if _, err := adapter.GetNamespacePolicy(ctx, "missing"); !errors.Is(err, gateway.ErrManagedNamespaceNotFound) {
		t.Fatalf("expected ErrManagedNamespaceNotFound, got %v", err)
	}
	pub.usageErr = errors.New("k8s unavailable")
	got, err := adapter.GetNamespacePolicy(ctx, "ns-default")
	if err != nil {
		t.Fatalf("GetNamespacePolicy should tolerate usage error, got %v", err)
	}
	if got.Namespace != "ns-default" || got.Usage != nil {
		t.Fatalf("unexpected fallback response: %+v", got)
	}

	// 4. UpdateNamespacePolicy sets customOverride=true; ResetNamespacePolicy clears it.
	if _, err := adapter.UpdateNamespacePolicy(ctx, "admin-1", "ns-default", testSamplePolicy(), true); err != nil {
		t.Fatalf("UpdateNamespacePolicy: %v", err)
	}
	if !store.lastFlags["ns-default"] {
		t.Fatalf("expected customOverride=true after update")
	}
	if _, err := adapter.ResetNamespacePolicy(ctx, "admin-1", "ns-default", testSamplePolicy()); err != nil {
		t.Fatalf("ResetNamespacePolicy: %v", err)
	}
	if store.lastFlags["ns-default"] {
		t.Fatalf("expected customOverride=false after reset")
	}
}

func TestTenantPolicyAdapterPendingNotFoundAndPartialSyncErrors(t *testing.T) {
	ctx := context.Background()
	notFoundErr := apierrors.NewNotFound(schema.GroupResource{Group: "sandboxes.buddy.io", Resource: "tenants"}, "op-p")
	boomErr := errors.New("api server timeout")

	store := &fakePolicyStore{
		records: map[string]provisioning.NamespacePolicyRecord{
			"ns-pending": {Namespace: "ns-pending", OperationID: "op-p", PolicyVersion: "v1"},
			"ns-backoff": {Namespace: "ns-backoff", OperationID: "op-b", PolicyVersion: "v1"},
			"ns-ready":   {Namespace: "ns-ready", OperationID: "op-r", PolicyVersion: "v1"},
			"ns-fail":    {Namespace: "ns-fail", OperationID: "op-f", PolicyVersion: "v1"},
			"ns-ok":      {Namespace: "ns-ok", OperationID: "op-o", PolicyVersion: "v1"},
		},
		statusByNS: map[string]string{
			"ns-pending": "pending",
			"ns-backoff": "retry_backoff",
			"ns-ready":   "ready",
			"ns-fail":    "ready",
			"ns-ok":      "ready",
		},
	}
	pub := &fakePolicyPublisher{
		applyErrByNS: map[string]error{
			"ns-pending": notFoundErr,
			"ns-backoff": notFoundErr,
			"ns-ready":   notFoundErr,
			"ns-fail":    boomErr,
		},
	}
	adapter := newTenantPolicyAdapter(store, pub)

	// pending and retry_backoff tolerate NotFound.
	if _, err := adapter.UpdateNamespacePolicy(ctx, "admin-1", "ns-pending", testSamplePolicy(), true); err != nil {
		t.Fatalf("expected pending NotFound to be ignored, got %v", err)
	}
	if _, err := adapter.UpdateNamespacePolicy(ctx, "admin-1", "ns-backoff", testSamplePolicy(), true); err != nil {
		t.Fatalf("expected retry_backoff NotFound to be ignored, got %v", err)
	}
	// ready returns NotFound.
	if _, err := adapter.UpdateNamespacePolicy(ctx, "admin-1", "ns-ready", testSamplePolicy(), true); !apierrors.IsNotFound(err) {
		t.Fatalf("expected ready NotFound error, got %v", err)
	}

	// SyncDefaultPolicyToExisting continues past failed namespace and returns joined error.
	delete(pub.applyErrByNS, "ns-ready")
	for ns, rec := range store.records {
		rec.CustomOverride = false
		store.records[ns] = rec
	}
	count, err := adapter.SyncDefaultPolicyToExisting(ctx, "admin-1", testSamplePolicy())
	if !errors.Is(err, boomErr) {
		t.Fatalf("expected joined error containing %v, got %v", boomErr, err)
	}
	if count != 4 {
		t.Fatalf("expected 4 succeeding namespaces despite 1 failure, got %d", count)
	}
}
