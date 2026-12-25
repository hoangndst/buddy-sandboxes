package provisioning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/config/tenancy"

	api "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const SystemNamespace = "buddy-sandboxes-system"

// Publisher delivers committed reservations and observes controller status.
// Only the API accesses PostgreSQL. A lost create response is recovered by name.
type Publisher struct {
	Store           *Store
	Client          client.Client
	ID              string
	Limit           int
	SystemNamespace string
}

func (p *Publisher) systemNamespace() string {
	if strings.TrimSpace(p.SystemNamespace) != "" {
		return strings.TrimSpace(p.SystemNamespace)
	}
	return SystemNamespace
}

func (p *Publisher) Check(ctx context.Context) error {
	if p.ID == "" {
		return errors.New("tenant publisher requires a host name")
	}
	if err := tenancy.Check(ctx, p.Client); err != nil {
		return err
	}
	tenantLimit := p.Limit
	if p.Store != nil && p.Store.pool != nil {
		effective, err := p.Store.EffectiveConfig(ctx, AdmissionConfig{TenantLimit: p.Limit})
		if err != nil {
			return err
		}
		if effective.TenantLimit >= 1 {
			tenantLimit = effective.TenantLimit
		}
	}
	limit, err := tenantQuota(ctx, p.Client, p.systemNamespace())
	if err != nil {
		return err
	}
	if limit != int64(tenantLimit) {
		if err := p.SyncTenantQuotaLimit(ctx, tenantLimit); err != nil {
			return err
		}
	}
	var granted bool
	err = p.Store.pool.QueryRow(ctx, `SELECT has_function_privilege(current_user,'public.buddy_tenant_proof(text,text)','EXECUTE')
 AND has_function_privilege(current_user,'public.buddy_release_failed_tenant_slot(text)','EXECUTE')
 AND NOT has_schema_privilege(current_user,'tenant_private','USAGE')
 AND NOT has_table_privilege(current_user,'schema_migrations','UPDATE')`).Scan(&granted)
	if err != nil {
		return err
	}
	if !granted {
		return errors.New("provisioning requires a restricted API database role")
	}
	return p.Client.List(ctx, &api.TenantList{}, client.InNamespace(p.systemNamespace()), client.Limit(1))
}

// Run keeps readiness verification active while allowing
// an installation to pause new Tenant publication after accounts are created.
func (p *Publisher) Run(ctx context.Context, enabled bool) {
	p.run(ctx, enabled, p.publishNext, p.refresh, 2*time.Second, 15*time.Second)
}

func (p *Publisher) run(ctx context.Context, publishEnabled bool, publish, refreshFn func(context.Context) error, publishInterval, refreshInterval time.Duration) {
	refresh := time.NewTicker(refreshInterval)
	defer refresh.Stop()
	var publishC <-chan time.Time
	if publishEnabled {
		tick := time.NewTicker(publishInterval)
		publishC = tick.C
		defer tick.Stop()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-refresh.C:
			work, cancel := context.WithTimeout(ctx, 12*time.Second)
			err := refreshFn(work)
			cancel()
			if err != nil && ctx.Err() == nil {
				slog.Error("refresh tenant readiness", "error", err)
			}
		case <-publishC:
			work, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := publish(work)
			cancel()
			if err != nil && ctx.Err() == nil && !errors.Is(err, ErrDisabled) && !errors.Is(err, ErrClaimLost) {
				slog.Error("publish tenant reservation", "error", err)
			}
		}
	}
}

// ApplyTenantPolicy updates an existing Tenant CR with a new signed policy snapshot.
func (p *Publisher) ApplyTenantPolicy(ctx context.Context, op Operation, policy TenantPolicy, proof string) error {
	if strings.TrimSpace(op.Namespace) == "" || strings.TrimSpace(proof) == "" {
		return errors.New("tenant namespace and proof are required")
	}
	if err := policy.Validate(); err != nil {
		return fmt.Errorf("invalid tenant policy: %w", err)
	}
	key := client.ObjectKey{Namespace: p.systemNamespace(), Name: op.Namespace}
	digest := policy.Digest()
	apiPolicy := policy.ToAPIPolicy()
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var t api.Tenant
		if err := p.Client.Get(ctx, key, &t); err != nil {
			return err
		}
		if op.ID != "" && t.Spec.OperationID != op.ID {
			return fmt.Errorf("tenant %s operation mismatch", op.Namespace)
		}
		t.Spec.PolicyDigest = digest
		t.Spec.Proof = proof
		t.Spec.Policy = apiPolicy
		return p.Client.Update(ctx, &t)
	})
}

// SyncTenantQuotaLimit updates the installation-level tenant count ResourceQuota to tenantLimit.
func (p *Publisher) SyncTenantQuotaLimit(ctx context.Context, tenantLimit int) error {
	if tenantLimit < 1 {
		return fmt.Errorf("tenant quota limit must be at least 1")
	}
	key := client.ObjectKey{Namespace: p.systemNamespace(), Name: QuotaName}
	desired := resource.MustParse(strconv.Itoa(tenantLimit))
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var q corev1.ResourceQuota
		if err := p.Client.Get(ctx, key, &q); err != nil {
			return err
		}
		if q.Spec.Hard == nil {
			q.Spec.Hard = corev1.ResourceList{}
		}
		if current, ok := q.Spec.Hard[TenantCount]; ok && current.Cmp(desired) == 0 {
			return nil
		}
		q.Spec.Hard[TenantCount] = desired
		return p.Client.Update(ctx, &q)
	})
}

// GetNamespaceQuotaUsage returns the used and hard resource maps from a tenant's capacity ResourceQuota.
func (p *Publisher) GetNamespaceQuotaUsage(ctx context.Context, namespace string) (used, hard map[string]string, err error) {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return nil, nil, errors.New("namespace is required")
	}
	var q corev1.ResourceQuota
	if err := p.Client.Get(ctx, client.ObjectKey{Namespace: ns, Name: TenantCapacityQuotaName}, &q); err != nil {
		return nil, nil, err
	}
	sourceHard := q.Status.Hard
	if len(sourceHard) == 0 {
		sourceHard = q.Spec.Hard
	}
	used = make(map[string]string, len(q.Status.Used))
	for k, v := range q.Status.Used {
		used[string(k)] = v.String()
	}
	hard = make(map[string]string, len(sourceHard))
	for k, v := range sourceHard {
		hard[string(k)] = v.String()
	}
	return used, hard, nil
}

func (p *Publisher) publishNext(ctx context.Context) error {
	c, err := p.Store.Claim(ctx, p.ID)
	if err != nil || c == nil {
		return err
	}
	snapshot, err := json.Marshal(c.Policy)
	if err != nil {
		return err
	}
	var proof string
	if err = p.Store.pool.QueryRow(ctx, "SELECT public.buddy_tenant_proof($1,$2)", c.ID, string(snapshot)).Scan(&proof); err != nil {
		return err
	}
	expected := api.TenantSpec{
		Kind:          "personal",
		OperationID:   c.ID,
		UserID:        c.UserID,
		PolicyVersion: c.PolicyVersion,
		PolicyDigest:  c.Policy.Digest(),
		Proof:         proof,
		Policy:        c.Policy.ToAPIPolicy(),
	}
	key := client.ObjectKey{Namespace: p.systemNamespace(), Name: c.Namespace}
	var t api.Tenant
	err = p.Client.Get(ctx, key, &t)
	if apierrors.IsNotFound(err) {
		if c.TenantUID != "" {
			return p.Store.Fail(ctx, *c, "tenant_lost", nil, false)
		}
		var stillActive bool
		if checkErr := p.Store.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM personal_tenant_operations WHERE id=$1 AND lease_id=$2 AND lease_generation=$3 AND lease_expires_at>now() AND status='pending')`, c.ID, c.LeaseID, c.LeaseGeneration).Scan(&stillActive); checkErr != nil {
			return checkErr
		}
		if !stillActive {
			return ErrClaimLost
		}
		t = api.Tenant{ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace}, Spec: expected}
		err = p.Client.Create(ctx, &t)
	}
	if err != nil {
		return err
	}
	if !equality.Semantic.DeepEqual(t.Spec, expected) || t.UID == "" || !t.DeletionTimestamp.IsZero() || (c.TenantUID != "" && c.TenantUID != string(t.UID)) {
		return p.Store.Fail(ctx, *c, "tenant_conflict", nil, false)
	}
	if c.TenantUID == "" {
		tag, err := p.Store.pool.Exec(ctx, `UPDATE personal_tenant_operations SET tenant_uid=$1,stage='reconciling'
 WHERE id=$2 AND lease_id=$3 AND lease_generation=$4 AND lease_expires_at>now() AND tenant_uid IS NULL AND status='pending'`, string(t.UID), c.ID, c.LeaseID, c.LeaseGeneration)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrClaimLost
		}
		c.TenantUID = string(t.UID)
	}
	if until := verifiedUntil(&t); until != nil {
		c.NamespaceUID = t.Status.NamespaceUID
		c.VerifiedUntil = until
		_, err = p.Store.Complete(ctx, *c)
		return err
	}
	if condition := meta.FindStatusCondition(t.Status.Conditions, ReadyCondition); condition != nil {
		switch condition.Reason {
		case "OwnershipConflict", invalidReservation, namespaceLost:
			return p.Store.Fail(ctx, *c, "tenant_conflict", nil, false)
		}
	}
	_, err = p.Store.pool.Exec(ctx, `UPDATE personal_tenant_operations SET lease_owner=NULL,lease_id=NULL,lease_expires_at=NULL,
 retry_at=now()+interval '2 seconds',updated_at=now() WHERE id=$1 AND lease_id=$2 AND lease_generation=$3 AND status='pending'`, c.ID, c.LeaseID, c.LeaseGeneration)
	return err
}

func verifiedUntil(t *api.Tenant) *time.Time {
	condition := meta.FindStatusCondition(t.Status.Conditions, ReadyCondition)
	if !t.DeletionTimestamp.IsZero() || t.Status.NamespaceUID == "" || condition == nil || condition.Status != metav1.ConditionTrue || condition.ObservedGeneration != t.Generation || t.Status.VerifiedAt == nil {
		return nil
	}
	now := time.Now()
	until := t.Status.VerifiedAt.Add(3 * verificationPeriod)
	if !until.After(now) || t.Status.VerifiedAt.After(now.Add(5*time.Second)) {
		return nil
	}
	return &until
}

func (p *Publisher) refresh(ctx context.Context) error {
	rows, err := p.Store.pool.Query(ctx, `SELECT id,namespace,tenant_uid,namespace_uid,updated_at FROM personal_tenant_operations WHERE status IN ('ready','repair_required') AND tenant_uid IS NOT NULL`)
	if err != nil {
		return err
	}
	type observation struct {
		id, name, uid, nsUID string
		updated              time.Time
	}
	var observations []observation
	for rows.Next() {
		var o observation
		if err := rows.Scan(&o.id, &o.name, &o.uid, &o.nsUID, &o.updated); err != nil {
			rows.Close()
			return err
		}
		observations = append(observations, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(observations) == 0 {
		return nil
	}
	var list api.TenantList
	if err := p.Client.List(ctx, &list, client.InNamespace(p.systemNamespace())); err != nil {
		return err
	}
	byName := map[string]*api.Tenant{}
	for i := range list.Items {
		t := &list.Items[i]
		byName[t.Name] = t
	}
	for _, o := range observations {
		id, name, uid, nsUID := o.id, o.name, o.uid, o.nsUID
		var until *time.Time
		if t := byName[name]; t != nil && t.Spec.OperationID == id && string(t.UID) == uid && t.Status.NamespaceUID == nsUID {
			until = verifiedUntil(t)
		}
		_, err = p.Store.pool.Exec(ctx, `WITH changed AS (
 UPDATE namespace_registry SET ready=$2,verified_until=COALESCE($3,verified_until)
 WHERE name=$1 AND (ready<>$2 OR ($2 AND (verified_until IS NULL OR verified_until<$3)))
 AND EXISTS(SELECT 1 FROM personal_tenant_operations WHERE id=$4 AND updated_at=$5 FOR UPDATE) RETURNING name)
 UPDATE personal_tenant_operations SET status=CASE WHEN $2 THEN 'ready' ELSE 'repair_required' END,updated_at=now()
 WHERE id=$4 AND namespace IN (SELECT name FROM changed) AND status IN ('ready','repair_required')`, name, until != nil, until, id, o.updated)
		if err != nil {
			return fmt.Errorf("update tenant readiness: %w", err)
		}
	}
	return nil
}
