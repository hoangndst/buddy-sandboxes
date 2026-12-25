package provisioning

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/types"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	TenantUIDAnnotation     = "buddy.io/tenant-uid"
	ManagedByLabel          = "buddy.io/managed-by"
	ManagedByValue          = "buddy-tenant-controller"
	OperationAnnotation     = "buddy.io/provisioning-operation"
	UserAnnotation          = "buddy.io/user-id"
	PolicyAnnotation        = "buddy.io/tenant-policy-version"
	TenantNamespaceLabel    = "sandboxes.buddy.io/tenant"
	TenantCapacityQuotaName = "buddy-tenant-capacity"
)

var ErrProvisioningConflict = errors.New("namespace resource is owned by another object")

func tenantObjects(claim Claim, uid types.UID, systemNamespace string) ([]client.Object, error) {
	labels := map[string]string{
		ManagedByLabel: ManagedByValue, TenantNamespaceLabel: "enabled",
		"buddy.io/user-id": userIDLabelValue(claim.UserID), "buddy.io/provisioning-operation": claim.ID,
		"buddy.io/tenant-policy-version": claim.PolicyVersion,
	}
	annotations := map[string]string{
		OperationAnnotation: claim.ID, UserAnnotation: claim.UserID, PolicyAnnotation: claim.PolicyVersion,
		TenantUIDAnnotation: string(uid),
	}
	nsLabels := copyStringMap(labels)
	nsLabels["kubernetes.io/metadata.name"] = claim.Namespace
	objects := []client.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: claim.Namespace, Labels: nsLabels, Annotations: annotations}},
		&networkingv1.NetworkPolicy{ObjectMeta: metav1.ObjectMeta{Namespace: claim.Namespace, Name: "buddy-default-deny", Labels: copyStringMap(labels), Annotations: copyStringMap(annotations)}, Spec: networkingv1.NetworkPolicySpec{PodSelector: metav1.LabelSelector{}, PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress, networkingv1.PolicyTypeEgress}}},
	}
	quota, err := quotaForPolicy(claim.Namespace, claim.Policy, labels, annotations)
	if err != nil {
		return nil, err
	}
	objects = append(objects, quota)
	limit, err := limitRangeForPolicy(claim.Namespace, claim.Policy, labels, annotations)
	if err != nil {
		return nil, err
	}
	objects = append(objects, limit)
	objects = append(objects, &rbacv1.RoleBinding{
		ObjectMeta: metav1.ObjectMeta{Namespace: claim.Namespace, Name: "buddy-api-sandbox-access", Labels: copyStringMap(labels), Annotations: copyStringMap(annotations)},
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: "buddy-api-sandbox-access"},
		Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "buddy-api", Namespace: systemNamespace}},
	})
	return objects, nil
}

func quotaForPolicy(namespace string, policy TenantPolicy, labels, annotations map[string]string) (*corev1.ResourceQuota, error) {
	quota := corev1.ResourceList{}
	for name, value := range policy.ResourceQuota {
		quantity, err := resource.ParseQuantity(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("parse resource quota %q: %w", name, err)
		}
		quota[corev1.ResourceName(name)] = quantity
	}
	return &corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: TenantCapacityQuotaName, Labels: copyStringMap(labels), Annotations: copyStringMap(annotations)}, Spec: corev1.ResourceQuotaSpec{Hard: quota}}, nil
}

func limitRangeForPolicy(namespace string, policy TenantPolicy, labels, annotations map[string]string) (*corev1.LimitRange, error) {
	requests, limits := corev1.ResourceList{}, corev1.ResourceList{}
	for name, value := range policy.DefaultRequests {
		quantity, err := resource.ParseQuantity(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("parse default request %q: %w", name, err)
		}
		requests[corev1.ResourceName(name)] = quantity
	}
	for name, value := range policy.DefaultLimits {
		quantity, err := resource.ParseQuantity(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("parse default limit %q: %w", name, err)
		}
		limits[corev1.ResourceName(name)] = quantity
	}
	return &corev1.LimitRange{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "buddy-tenant-defaults", Labels: copyStringMap(labels), Annotations: copyStringMap(annotations)}, Spec: corev1.LimitRangeSpec{Limits: []corev1.LimitRangeItem{{Type: corev1.LimitTypeContainer, Default: limits, DefaultRequest: requests}}}}, nil
}

func newObjectLike(object client.Object) (client.Object, error) {
	switch object.(type) {
	case *corev1.Namespace:
		return &corev1.Namespace{}, nil
	case *networkingv1.NetworkPolicy:
		return &networkingv1.NetworkPolicy{}, nil
	case *corev1.ResourceQuota:
		return &corev1.ResourceQuota{}, nil
	case *corev1.LimitRange:
		return &corev1.LimitRange{}, nil
	case *rbacv1.RoleBinding:
		return &rbacv1.RoleBinding{}, nil
	default:
		return nil, fmt.Errorf("unsupported namespace policy resource %T", object)
	}
}

func resourceOwnedBy(object client.Object, claim Claim) bool {
	annotations := object.GetAnnotations()
	labels := object.GetLabels()
	return labels[ManagedByLabel] == ManagedByValue && annotations[OperationAnnotation] == claim.ID && annotations[UserAnnotation] == claim.UserID
}

func managedResourceProjection(object client.Object) any {
	switch value := object.(type) {
	case *corev1.Namespace:
		return struct{ Labels, Annotations map[string]string }{value.Labels, value.Annotations}
	case *networkingv1.NetworkPolicy:
		return struct {
			Labels, Annotations map[string]string
			Spec                networkingv1.NetworkPolicySpec
		}{value.Labels, value.Annotations, value.Spec}
	case *corev1.ResourceQuota:
		return struct {
			Labels, Annotations map[string]string
			Spec                corev1.ResourceQuotaSpec
		}{value.Labels, value.Annotations, value.Spec}
	case *corev1.LimitRange:
		return struct {
			Labels, Annotations map[string]string
			Spec                corev1.LimitRangeSpec
		}{value.Labels, value.Annotations, value.Spec}
	case *rbacv1.RoleBinding:
		return struct {
			Labels, Annotations map[string]string
			RoleRef             rbacv1.RoleRef
			Subjects            []rbacv1.Subject
		}{value.Labels, value.Annotations, value.RoleRef, value.Subjects}
	default:
		return nil
	}
}

func applyManagedResourceState(actual, desired client.Object) error {
	actual.SetLabels(copyStringMap(desired.GetLabels()))
	actual.SetAnnotations(copyStringMap(desired.GetAnnotations()))
	switch target := actual.(type) {
	case *corev1.Namespace:
		return nil
	case *networkingv1.NetworkPolicy:
		src := desired.(*networkingv1.NetworkPolicy)
		target.Spec = src.Spec
		return nil
	case *corev1.ResourceQuota:
		src := desired.(*corev1.ResourceQuota)
		target.Spec = src.Spec
		return nil
	case *corev1.LimitRange:
		src := desired.(*corev1.LimitRange)
		target.Spec = src.Spec
		return nil
	case *rbacv1.RoleBinding:
		src := desired.(*rbacv1.RoleBinding)
		if target.RoleRef != src.RoleRef {
			return fmt.Errorf("roleRef is immutable on RoleBinding %s", target.Name)
		}
		target.Subjects = append([]rbacv1.Subject(nil), src.Subjects...)
		return nil
	default:
		return fmt.Errorf("unsupported namespace policy resource %T", actual)
	}
}

func userIDLabelValue(userID string) string {
	if userID != "" && len(validation.IsValidLabelValue(userID)) == 0 {
		return userID
	}
	sum := sha256.Sum256([]byte(userID))
	return fmt.Sprintf("u-%x", sum[:12])
}

func copyStringMap(source map[string]string) map[string]string {
	copy := make(map[string]string, len(source))
	for key, value := range source {
		copy[key] = value
	}
	return copy
}
