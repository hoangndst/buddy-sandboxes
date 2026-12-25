package provisioning

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/config/tenancy"

	api "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const (
	namespaceLost                           = "NamespaceLost"
	invalidReservation                      = "InvalidReservation"
	invalidPolicyReason                     = "InvalidPolicy"
	unknownPolicyReason                     = "UnknownPolicy"
	ReadyCondition                          = "Ready"
	tenantFinalizer                         = "buddy.io/tenant-cleanup"
	verificationPeriod                      = 30 * time.Second
	QuotaName                               = "buddy-personal-tenants"
	TenantCount         corev1.ResourceName = "count/tenants.sandboxes.buddy.io"
)

var namespacePattern = regexp.MustCompile("^buddy-[a-z2-7]{26}$")

// TenantReconciler uses direct reads for ownership and readiness decisions.
type TenantReconciler struct {
	client.Client
	SystemNamespace string
	Key             []byte
	Policies        map[string]TenantPolicy
}

func (r *TenantReconciler) SetupWithManager(mgr ctrl.Manager, concurrency int) error {
	if len(r.Key) < 32 || r.SystemNamespace == "" || concurrency < 1 {
		return errors.New("invalid tenant controller configuration")
	}
	for _, p := range r.Policies {
		if err := p.Validate(); err != nil {
			return err
		}
	}
	return ctrl.NewControllerManagedBy(mgr).For(&api.Tenant{}).WithOptions(controller.Options{MaxConcurrentReconciles: concurrency}).Complete(r)
}

func (r *TenantReconciler) authorized(t *api.Tenant) bool {
	mac := hmac.New(sha256.New, r.Key)
	_, _ = mac.Write([]byte(strings.Join([]string{"buddy-tenant-v1", t.Namespace, t.Name, t.Spec.OperationID, t.Spec.UserID, t.Spec.PolicyVersion, t.Spec.PolicyDigest}, "|")))
	proof, err := hex.DecodeString(t.Spec.Proof)
	return err == nil && len(r.Key) >= 32 && namespacePattern.MatchString(t.Name) && hmac.Equal(mac.Sum(nil), proof)
}

func (r *TenantReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	if req.Namespace != r.SystemNamespace {
		return ctrl.Result{}, nil
	}
	var t api.Tenant
	if err := r.Get(ctx, req.NamespacedName, &t); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !t.DeletionTimestamp.IsZero() {
		return r.reconcileDelete(ctx, &t)
	}
	if !controllerutil.ContainsFinalizer(&t, tenantFinalizer) {
		controllerutil.AddFinalizer(&t, tenantFinalizer)
		if err := r.Update(ctx, &t); err != nil {
			return ctrl.Result{}, err
		}
	}
	before := t.DeepCopy()
	reason, err := r.ensure(ctx, &t)
	condition := metav1.Condition{Type: ReadyCondition, Status: metav1.ConditionFalse, Reason: reason, Message: reason, ObservedGeneration: t.Generation}
	if reason == "Verified" {
		condition.Status = metav1.ConditionTrue
		if t.Status.VerifiedAt == nil || time.Since(t.Status.VerifiedAt.Time) >= verificationPeriod {
			now := metav1.Now()
			t.Status.VerifiedAt = &now
		}
	}
	meta.SetStatusCondition(&t.Status.Conditions, condition)
	if !equality.Semantic.DeepEqual(t.Status, before.Status) {
		if updateErr := r.Status().Update(ctx, &t); updateErr != nil {
			return ctrl.Result{}, updateErr
		}
	}
	return ctrl.Result{RequeueAfter: verificationPeriod}, err
}

func (r *TenantReconciler) ensure(ctx context.Context, t *api.Tenant) (string, error) {
	if !r.authorized(t) {
		return invalidReservation, nil
	}
	var policy TenantPolicy
	if t.Spec.Policy != nil {
		policy = FromAPIPolicy(t.Spec.Policy)
		if err := policy.Validate(); err != nil {
			return invalidPolicyReason, err
		}
		if policy.Digest() != t.Spec.PolicyDigest {
			return unknownPolicyReason, nil
		}
	} else {
		var ok bool
		policy, ok = r.Policies[t.Spec.PolicyVersion]
		if !ok || policy.Digest() != t.Spec.PolicyDigest {
			return unknownPolicyReason, nil
		}
	}
	if err := tenancy.Check(ctx, r.Client); err != nil {
		return "AdmissionUnavailable", err
	}
	if _, err := tenantQuota(ctx, r.Client, t.Namespace); err != nil {
		return "QuotaUnavailable", err
	}
	claim := Claim{Operation: Operation{ID: t.Spec.OperationID, UserID: t.Spec.UserID, Namespace: t.Name}, Policy: policy, PolicyVersion: t.Spec.PolicyVersion}
	objects, err := tenantObjects(claim, t.UID, t.Namespace)
	if err != nil {
		return invalidPolicyReason, err
	}
	for _, desired := range objects {
		actual, err := newObjectLike(desired)
		if err != nil {
			return invalidPolicyReason, err
		}
		key := client.ObjectKeyFromObject(desired)
		err = r.Get(ctx, key, actual)
		if apierrors.IsNotFound(err) {
			if _, ns := desired.(*corev1.Namespace); ns && t.Status.NamespaceUID != "" {
				return namespaceLost, nil
			}
			if err = r.Create(ctx, desired.DeepCopyObject().(client.Object)); err != nil {
				return "CreateFailed", err
			}
			err = r.Get(ctx, key, actual)
		}
		if err != nil {
			return "ReadFailed", err
		}
		if !actual.GetDeletionTimestamp().IsZero() || !resourceOwnedBy(actual, claim) || actual.GetAnnotations()[TenantUIDAnnotation] != string(t.UID) {
			return "OwnershipConflict", nil
		}
		if ns, ok := actual.(*corev1.Namespace); ok {
			if t.Status.NamespaceUID != "" && t.Status.NamespaceUID != string(ns.UID) {
				return namespaceLost, nil
			}
			if ns.UID == "" || ns.Status.Phase != corev1.NamespaceActive {
				return "NamespacePending", nil
			}
			t.Status.NamespaceUID = string(ns.UID)
		}
		if !equality.Semantic.DeepEqual(managedResourceProjection(actual), managedResourceProjection(desired)) {
			if updateErr := applyManagedResourceState(actual, desired); updateErr != nil {
				return "PolicyDrift", updateErr
			}
			if updateErr := r.Update(ctx, actual); updateErr != nil {
				return "PolicyDrift", updateErr
			}
		}
	}
	return "Verified", nil
}

func (r *TenantReconciler) reconcileDelete(ctx context.Context, t *api.Tenant) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(t, tenantFinalizer) {
		return ctrl.Result{}, nil
	}
	var ns corev1.Namespace
	err := r.Get(ctx, client.ObjectKey{Name: t.Name}, &ns)
	if err == nil {
		if ns.GetAnnotations()[TenantUIDAnnotation] == string(t.UID) ||
			(ns.GetLabels()[ManagedByLabel] == ManagedByValue && ns.GetAnnotations()[OperationAnnotation] == t.Spec.OperationID) {
			if ns.DeletionTimestamp.IsZero() {
				if delErr := r.Delete(ctx, &ns); delErr != nil && !apierrors.IsNotFound(delErr) {
					return ctrl.Result{}, delErr
				}
			}
			return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
		}
	} else if !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	controllerutil.RemoveFinalizer(t, tenantFinalizer)
	if err := r.Update(ctx, t); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{}, nil
}

func tenantQuota(ctx context.Context, c client.Reader, namespace string) (int64, error) {
	var q corev1.ResourceQuota
	if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: QuotaName}, &q); err != nil {
		return 0, err
	}
	hard := q.Spec.Hard[TenantCount]
	observed := q.Status.Hard[TenantCount]
	if hard.Sign() <= 0 || hard.Cmp(observed) != 0 || !q.DeletionTimestamp.IsZero() {
		return 0, fmt.Errorf("tenant object quota is not enforced")
	}
	return hard.Value(), nil
}
