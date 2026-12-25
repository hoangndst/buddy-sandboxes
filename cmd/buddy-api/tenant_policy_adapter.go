package main

import (
	"context"
	"errors"
	"fmt"
	"maps"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/hoangndst/buddy-sandboxes/internal/gateway"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

type tenantPolicyStore interface {
	GetTenantPolicy(ctx context.Context, namespace string) (provisioning.NamespacePolicyRecord, error)
	ListManagedTenantNamespaces(ctx context.Context) ([]string, error)
	UpdateTenantPolicy(
		ctx context.Context,
		namespace string,
		policy provisioning.TenantPolicy,
		actorID string,
		customOverride bool,
	) (provisioning.Operation, string, error)
}

type tenantPolicyPublisher interface {
	ApplyTenantPolicy(
		ctx context.Context,
		op provisioning.Operation,
		policy provisioning.TenantPolicy,
		proof string,
	) error
	SyncTenantQuotaLimit(ctx context.Context, tenantLimit int) error
	GetNamespaceQuotaUsage(ctx context.Context, namespace string) (used, hard map[string]string, err error)
}

type tenantPolicyAdapter struct {
	store     tenantPolicyStore
	publisher tenantPolicyPublisher
}

func newTenantPolicyAdapter(store tenantPolicyStore, publisher tenantPolicyPublisher) gateway.TenantPolicyManager {
	return &tenantPolicyAdapter{store: store, publisher: publisher}
}

func (a *tenantPolicyAdapter) GetNamespacePolicy(
	ctx context.Context,
	namespace string,
) (apiv1.NamespacePolicyResponse, error) {
	rec, err := a.store.GetTenantPolicy(ctx, namespace)
	if err != nil {
		if errors.Is(err, provisioning.ErrOperation) {
			return apiv1.NamespacePolicyResponse{}, gateway.ErrManagedNamespaceNotFound
		}
		return apiv1.NamespacePolicyResponse{}, err
	}
	return a.toResponse(ctx, rec), nil
}

func (a *tenantPolicyAdapter) UpdateNamespacePolicy(
	ctx context.Context,
	actorID, namespace string,
	policy apiv1.TenantPolicy,
	customOverride bool,
) (apiv1.NamespacePolicyResponse, error) {
	provPolicy := toProvisioningPolicy(policy)
	op, proof, err := a.store.UpdateTenantPolicy(ctx, namespace, provPolicy, actorID, customOverride)
	if err != nil {
		if errors.Is(err, provisioning.ErrOperation) {
			return apiv1.NamespacePolicyResponse{}, gateway.ErrManagedNamespaceNotFound
		}
		return apiv1.NamespacePolicyResponse{}, err
	}
	if err := a.publisher.ApplyTenantPolicy(ctx, op, provPolicy, proof); err != nil {
		if !apierrors.IsNotFound(err) || (op.Status != "pending" && op.Status != "retry_backoff") {
			return apiv1.NamespacePolicyResponse{}, err
		}
	}
	updated, err := a.store.GetTenantPolicy(ctx, namespace)
	if err != nil {
		return apiv1.NamespacePolicyResponse{
			Namespace:      namespace,
			CustomOverride: customOverride,
			Policy:         fromProvisioningPolicy(provPolicy),
		}, nil
	}
	return a.toResponse(ctx, updated), nil
}

func (a *tenantPolicyAdapter) ResetNamespacePolicy(
	ctx context.Context,
	actorID, namespace string,
	defaultPolicy apiv1.TenantPolicy,
) (apiv1.NamespacePolicyResponse, error) {
	return a.UpdateNamespacePolicy(ctx, actorID, namespace, defaultPolicy, false)
}

func (a *tenantPolicyAdapter) SyncDefaultPolicyToExisting(
	ctx context.Context,
	actorID string,
	policy apiv1.TenantPolicy,
) (int, error) {
	namespaces, err := a.store.ListManagedTenantNamespaces(ctx)
	if err != nil {
		return 0, err
	}
	provPolicy := toProvisioningPolicy(policy)
	updated := 0
	var errs []error
	for _, ns := range namespaces {
		rec, err := a.store.GetTenantPolicy(ctx, ns)
		if err != nil {
			if errors.Is(err, provisioning.ErrOperation) {
				continue
			}
			errs = append(errs, fmt.Errorf("namespace %s: %w", ns, err))
			continue
		}
		if rec.CustomOverride {
			continue
		}
		op, proof, err := a.store.UpdateTenantPolicy(ctx, ns, provPolicy, actorID, false)
		if err != nil {
			if errors.Is(err, provisioning.ErrOperation) {
				continue
			}
			errs = append(errs, fmt.Errorf("namespace %s: %w", ns, err))
			continue
		}
		if err := a.publisher.ApplyTenantPolicy(ctx, op, provPolicy, proof); err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, fmt.Errorf("namespace %s: %w", ns, err))
			continue
		}
		updated++
	}
	return updated, errors.Join(errs...)
}

func (a *tenantPolicyAdapter) SyncTenantQuotaLimit(ctx context.Context, tenantLimit int) error {
	if tenantLimit < 1 {
		// Postgres tenant_limit=0 blocks new provisioning; keep Kubernetes ResourceQuota positive.
		return nil
	}
	return a.publisher.SyncTenantQuotaLimit(ctx, tenantLimit)
}

func (a *tenantPolicyAdapter) toResponse(
	ctx context.Context,
	rec provisioning.NamespacePolicyRecord,
) apiv1.NamespacePolicyResponse {
	resp := apiv1.NamespacePolicyResponse{
		Namespace:      rec.Namespace,
		PolicyVersion:  rec.PolicyVersion,
		CustomOverride: rec.CustomOverride,
		Policy:         fromProvisioningPolicy(rec.Policy),
	}
	if !rec.UpdatedAt.IsZero() {
		updatedAt := rec.UpdatedAt.UTC()
		resp.UpdatedAt = &updatedAt
	}
	if used, hard, err := a.publisher.GetNamespaceQuotaUsage(ctx, rec.Namespace); err == nil {
		resp.Usage = used
		resp.Hard = hard
	}
	return resp
}

func toProvisioningPolicy(p apiv1.TenantPolicy) provisioning.TenantPolicy {
	return provisioning.TenantPolicy{
		ResourceQuota:   maps.Clone(p.ResourceQuota),
		DefaultRequests: maps.Clone(p.DefaultRequests),
		DefaultLimits:   maps.Clone(p.DefaultLimits),
	}
}

func fromProvisioningPolicy(p provisioning.TenantPolicy) apiv1.TenantPolicy {
	return apiv1.TenantPolicy{
		ResourceQuota:   maps.Clone(p.ResourceQuota),
		DefaultRequests: maps.Clone(p.DefaultRequests),
		DefaultLimits:   maps.Clone(p.DefaultLimits),
	}
}
