package provisioning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func provisioningTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN is required for PostgreSQL integration tests")
	}
	db, err := store.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	lock, err := db.Pool.Acquire(t.Context())
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := lock.Exec(t.Context(), `SELECT pg_advisory_lock(901225771)`); err != nil {
		lock.Release()
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = lock.Exec(context.Background(), `SELECT pg_advisory_unlock(901225771)`)
		lock.Release()
		db.Close()
	})
	_, _ = db.Pool.Exec(t.Context(), `DELETE FROM external_identities WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE actor_user_id LIKE 'usr_provisioning_%')`)
	_, _ = db.Pool.Exec(t.Context(), `DELETE FROM personal_tenant_slots WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE actor_user_id LIKE 'usr_provisioning_%')`)
	_, _ = db.Pool.Exec(t.Context(), `DELETE FROM provisioning_idempotency WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE actor_user_id LIKE 'usr_provisioning_%')`)
	_, _ = db.Pool.Exec(t.Context(), `DELETE FROM users WHERE id IN (SELECT user_id FROM personal_tenant_operations WHERE actor_user_id LIKE 'usr_provisioning_%')`)
	_, _ = db.Pool.Exec(t.Context(), `DELETE FROM namespace_registry WHERE name IN (SELECT namespace FROM personal_tenant_operations WHERE actor_user_id LIKE 'usr_provisioning_%')`)
	_, _ = db.Pool.Exec(t.Context(), `DELETE FROM audit_events WHERE target IN (SELECT id FROM personal_tenant_operations WHERE actor_user_id LIKE 'usr_provisioning_%')`)
	_, _ = db.Pool.Exec(t.Context(), `DELETE FROM personal_tenant_operations WHERE actor_user_id LIKE 'usr_provisioning_%'`)
	_, _ = db.Pool.Exec(t.Context(), `UPDATE system_settings SET updated_by=NULL WHERE key IN ('provisioning.enabled','provisioning.tenantLimit','provisioning.concurrentLimit')`)
	_, _ = db.Pool.Exec(t.Context(), `UPDATE personal_tenant_capacity SET enabled=false,tenant_limit=0,concurrent_limit=0 WHERE id=true`)
	userID := fmt.Sprintf("usr_provisioning_%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(t.Context(), `INSERT INTO users(id,email,display_name,role) VALUES($1,$2,'Provisioning Test','admin')`, userID, userID+"@example.com"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = db.Pool.Exec(cleanupCtx, `DELETE FROM external_identities WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE actor_user_id=$1)`, userID)
		_, _ = db.Pool.Exec(cleanupCtx, `DELETE FROM personal_tenant_slots WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE actor_user_id=$1)`, userID)
		_, _ = db.Pool.Exec(cleanupCtx, `DELETE FROM provisioning_idempotency WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE actor_user_id=$1)`, userID)
		_, _ = db.Pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE target IN (SELECT id FROM personal_tenant_operations WHERE actor_user_id=$1)`, userID)
		_, _ = db.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id IN (SELECT user_id FROM personal_tenant_operations WHERE actor_user_id=$1)`, userID)
		_, _ = db.Pool.Exec(cleanupCtx, `DELETE FROM namespace_registry WHERE name IN (SELECT namespace FROM personal_tenant_operations WHERE actor_user_id=$1)`, userID)
		_, _ = db.Pool.Exec(cleanupCtx, `DELETE FROM personal_tenant_operations WHERE actor_user_id=$1`, userID)
		_, _ = db.Pool.Exec(cleanupCtx, `UPDATE system_settings SET updated_by=NULL WHERE key IN ('provisioning.enabled','provisioning.tenantLimit','provisioning.concurrentLimit')`)
		_, _ = db.Pool.Exec(cleanupCtx, `UPDATE personal_tenant_capacity SET enabled=false,tenant_limit=0,concurrent_limit=0 WHERE id=true`)
		_, _ = db.Pool.Exec(cleanupCtx, `DELETE FROM users WHERE id=$1`, userID)
	})
	return NewStore(db.Pool), userID
}

func testTenantPolicy() TenantPolicy {
	return TenantPolicy{
		ResourceQuota: map[string]string{
			"pods": "10", "requests.cpu": "4", "requests.memory": "8Gi", "limits.cpu": "8", "limits.memory": "16Gi",
			"persistentvolumeclaims": "5", "requests.storage": "50Gi",
		},
		DefaultRequests: map[string]string{"cpu": "100m", "memory": "256Mi"},
		DefaultLimits:   map[string]string{"cpu": "1", "memory": "1Gi"},
	}
}

func TestReserveEnforcesAtomicIdempotencyAndCapacityPostgres(t *testing.T) {
	s, actorID := provisioningTestStore(t)
	config := AdmissionConfig{Enabled: true, TenantLimit: 1, ConcurrentLimit: 1, PolicyVersion: "v1", Policy: testTenantPolicy()}
	request := ReservationRequest{ActorUserID: actorID, Source: "admin", Action: "create_user", Email: "new-user@example.com", DisplayName: "New User", IdempotencyKey: actorID + "-request-key"}
	first, replayed, err := s.Reserve(t.Context(), request, config)
	if err != nil || replayed {
		t.Fatalf("first reservation=%+v replayed=%v err=%v", first, replayed, err)
	}
	if first.Status != "pending" || first.UserID == "" || first.Namespace == "" || first.ID == "" {
		t.Fatalf("incomplete reservation: %+v", first)
	}
	replay, replayed, err := s.Reserve(t.Context(), request, config)
	if err != nil || !replayed || replay.ID != first.ID {
		t.Fatalf("idempotent reservation=%+v replayed=%v err=%v", replay, replayed, err)
	}
	changed := request
	changed.DisplayName = "Different User"
	if _, _, err := s.Reserve(t.Context(), changed, config); !errors.Is(err, ErrIdempotency) {
		t.Fatalf("changed request error=%v, want idempotency conflict", err)
	}
	second := request
	second.IdempotencyKey = actorID + "-another-request-key"
	if _, _, err := s.Reserve(t.Context(), second, config); !errors.Is(err, ErrEmailConflict) {
		t.Fatalf("duplicate in-flight email error=%v, want ErrEmailConflict", err)
	}
	second.Email = "another-user@example.com"
	if _, _, err := s.Reserve(t.Context(), second, config); !errors.Is(err, ErrCapacity) {
		t.Fatalf("over-capacity request error=%v, want capacity error", err)
	}
	got, err := s.GetOperation(t.Context(), first.ID)
	if err != nil || got.UserID != first.UserID || got.Namespace != first.Namespace {
		t.Fatalf("read operation=%+v err=%v", got, err)
	}
}

func TestClaimLeaseFencesStaleWorkersPostgres(t *testing.T) {
	s, actorID := provisioningTestStore(t)
	config := AdmissionConfig{Enabled: true, TenantLimit: 2, ConcurrentLimit: 1, PolicyVersion: "v1", Policy: testTenantPolicy()}
	_, _, err := s.Reserve(t.Context(), ReservationRequest{ActorUserID: actorID, Source: "admin", Action: "create_user", Email: "worker-user@example.com", DisplayName: "Worker User", IdempotencyKey: actorID + "-worker-request"}, config)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	s.SetClock(func() time.Time { return now })
	first, err := s.Claim(t.Context(), "worker-a")
	if err != nil || first == nil || first.LeaseGeneration != 1 {
		t.Fatalf("first claim=%+v err=%v", first, err)
	}
	if second, err := s.Claim(t.Context(), "worker-b"); err != nil || second != nil {
		t.Fatalf("concurrency limit claim=%+v err=%v", second, err)
	}
	if err := s.SetStage(t.Context(), *first, "namespace-created"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Renew(t.Context(), *first); err != nil {
		t.Fatalf("renew current lease: %v", err)
	}
	now = now.Add(leaseDuration + time.Second)
	second, err := s.Claim(t.Context(), "worker-b")
	if err != nil || second == nil || second.LeaseGeneration != 2 || second.LeaseID == first.LeaseID {
		t.Fatalf("replacement claim=%+v err=%v", second, err)
	}
	if err := s.SetStage(t.Context(), *first, "stale-write"); !errors.Is(err, ErrClaimLost) {
		t.Fatalf("stale worker stage update error=%v, want ErrClaimLost", err)
	}
}

func TestCompleteActivatesUserAndNamespaceAtomicallyPostgres(t *testing.T) {
	s, actorID := provisioningTestStore(t)
	config := AdmissionConfig{Enabled: true, TenantLimit: 2, ConcurrentLimit: 1, PolicyVersion: "v1", Policy: testTenantPolicy()}
	reserved, _, err := s.Reserve(t.Context(), ReservationRequest{ActorUserID: actorID, Source: "admin", Action: "create_user", Email: "ready-user@example.com", DisplayName: "Ready User", IdempotencyKey: actorID + "-ready-request"}, config)
	if err != nil {
		t.Fatal(err)
	}
	var userExists bool
	if err := s.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1)`, reserved.UserID).Scan(&userExists); err != nil {
		t.Fatal(err)
	}
	if userExists {
		t.Fatal("reserved user became active before namespace readiness")
	}
	claim, err := s.Claim(t.Context(), "worker-ready")
	if err != nil || claim == nil {
		t.Fatalf("claim=%+v err=%v", claim, err)
	}
	if _, err := s.Complete(t.Context(), *claim); err == nil {
		t.Fatal("unverified activation accepted")
	}
	expiry := time.Now().Add(time.Minute)
	claim.TenantUID = "tenant-uid"
	claim.NamespaceUID = testNamespaceUID
	claim.VerifiedUntil = &expiry
	if _, err := s.pool.Exec(t.Context(), "UPDATE personal_tenant_operations SET tenant_uid=$1 WHERE id=$2", claim.TenantUID, claim.ID); err != nil {
		t.Fatal(err)
	}
	activated, err := s.Complete(t.Context(), *claim)
	if err != nil || activated.Status != "ready" || activated.UserID != reserved.UserID {
		t.Fatalf("activated operation=%+v err=%v", activated, err)
	}
	var ready bool
	if err := s.pool.QueryRow(t.Context(), `SELECT ready FROM namespace_registry WHERE name=$1`, reserved.Namespace).Scan(&ready); err != nil || !ready {
		t.Fatalf("namespace ready=%v err=%v", ready, err)
	}
	if err := s.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND namespace=$2)`, reserved.UserID, reserved.Namespace).Scan(&userExists); err != nil || !userExists {
		t.Fatalf("activated user exists=%v err=%v", userExists, err)
	}
}

func TestFailReleasesSlotAndPendingIdentityPostgres(t *testing.T) {
	s, actorID := provisioningTestStore(t)
	config := AdmissionConfig{Enabled: true, TenantLimit: 1, ConcurrentLimit: 1, PolicyVersion: "v1", Policy: testTenantPolicy()}
	subject := fmt.Sprintf("sub_%d", time.Now().UnixNano())
	reserved, _, err := s.Reserve(t.Context(), ReservationRequest{
		ActorUserID:    actorID,
		Source:         ReservationSourceGitHub,
		Action:         "github_login",
		Email:          "failed-user@example.com",
		EmailVerified:  true,
		DisplayName:    "Failed User",
		Issuer:         "https://github.com",
		Subject:        subject,
		ProviderLogin:  "failed-user",
		IdempotencyKey: actorID + "-fail-request",
	}, config)
	if err != nil {
		t.Fatal(err)
	}
	claim, err := s.Claim(t.Context(), "worker-fail")
	if err != nil || claim == nil {
		t.Fatalf("claim=%+v err=%v", claim, err)
	}
	if err := s.Fail(t.Context(), *claim, "namespace_lost", nil, false); err != nil {
		t.Fatalf("fail operation: %v", err)
	}
	got, err := s.GetOperation(t.Context(), reserved.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "conflict" || got.FailureCode != "namespace_lost" {
		t.Fatalf("failed operation=%+v, want conflict/namespace_lost", got)
	}
	var slotExists, identityExists bool
	if err := s.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM personal_tenant_slots WHERE operation_id=$1)`, reserved.ID).Scan(&slotExists); err != nil {
		t.Fatal(err)
	}
	if err := s.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM external_identities WHERE issuer=$1 AND subject=$2)`, "https://github.com", subject).Scan(&identityExists); err != nil {
		t.Fatal(err)
	}
	if slotExists || identityExists {
		t.Fatalf("slotExists=%v identityExists=%v, want both false", slotExists, identityExists)
	}
	next, replayed, err := s.Reserve(t.Context(), ReservationRequest{
		ActorUserID:    actorID,
		Source:         "admin",
		Action:         "create_user",
		Email:          "replacement-user@example.com",
		DisplayName:    "Replacement User",
		IdempotencyKey: actorID + "-replacement-request",
	}, config)
	if err != nil || replayed || next.ID == reserved.ID {
		t.Fatalf("replacement reservation=%+v replayed=%v err=%v", next, replayed, err)
	}
}

func TestSelfServiceNamespaceProvisioningQuotaAndComplete(t *testing.T) {
	s, actorID := provisioningTestStore(t)
	config := AdmissionConfig{Enabled: true, TenantLimit: 10, ConcurrentLimit: 5, PolicyVersion: "v1", Policy: testTenantPolicy()}
	ctx := t.Context()

	userNS := "ns-self-" + actorID
	if _, err := s.pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name, ready) VALUES($1, 'Home', true)`, userNS); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE users SET namespace=$2, max_owned_namespaces=2 WHERE id=$1`,
		actorID, userNS); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO tenant_memberships(namespace, user_id, role) VALUES($1, $2, 'owner')`, userNS, actorID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM personal_tenant_slots WHERE user_id=$1`, actorID)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM provisioning_idempotency WHERE actor_user_id=$1`, actorID)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM personal_tenant_operations WHERE user_id=$1`, actorID)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, actorID)
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM namespace_registry WHERE name=$1`, userNS)
	})

	op, replayed, err := s.Reserve(ctx, ReservationRequest{
		ActorUserID:    actorID,
		Source:         ReservationSourceUser,
		Action:         ReservationActionCreateNS,
		DisplayName:    "Project Two",
		IdempotencyKey: actorID + "-ns-2",
	}, config)
	if err != nil || replayed {
		t.Fatalf("Reserve create_namespace: op=%+v replayed=%v err=%v", op, replayed, err)
	}
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM namespace_registry WHERE name=$1`, op.Namespace)
	})

	// Second in-flight reservation exceeds quota (1 owned + 1 in-flight == 2)
	if _, _, err := s.Reserve(ctx, ReservationRequest{
		ActorUserID:    actorID,
		Source:         ReservationSourceUser,
		Action:         ReservationActionCreateNS,
		DisplayName:    "Project Three",
		IdempotencyKey: actorID + "-ns-3",
	}, config); !errors.Is(err, ErrNamespaceQuotaExceeded) {
		t.Fatalf("expected ErrNamespaceQuotaExceeded, got %v", err)
	}

	if _, err := s.GetUserOperation(ctx, "usr_other", op.ID); !errors.Is(err, ErrOperation) {
		t.Fatalf("expected ErrOperation for other user, got %v", err)
	}
	got, err := s.GetUserOperation(ctx, actorID, op.ID)
	if err != nil || got.ID != op.ID {
		t.Fatalf("GetUserOperation: got=%+v err=%v", got, err)
	}

	claim, err := s.Claim(ctx, "worker-ns")
	if err != nil || claim == nil {
		t.Fatalf("Claim: claim=%+v err=%v", claim, err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE personal_tenant_operations SET tenant_uid=$1 WHERE id=$2`, "tenant-uid-ns", claim.ID); err != nil {
		t.Fatal(err)
	}
	verifiedUntil := s.now().Add(30 * time.Second)
	claim.TenantUID = "tenant-uid-ns"
	claim.NamespaceUID = "ns-uid-ns"
	claim.VerifiedUntil = &verifiedUntil
	readyOp, err := s.Complete(ctx, *claim)
	const wantReadyStatus = "ready"
	if err != nil || readyOp.Status != wantReadyStatus {
		t.Fatalf("Complete: op=%+v err=%v", readyOp, err)
	}

	var role string
	if err := s.pool.QueryRow(ctx, `SELECT role FROM tenant_memberships WHERE namespace=$1 AND user_id=$2`, op.Namespace, actorID).Scan(&role); err != nil || role != "owner" {
		t.Fatalf("expected owner membership for %s, got role=%q err=%v", op.Namespace, role, err)
	}
}

func TestSyncStartupConfigRestoresAndRespectsOverride(t *testing.T) {
	s, adminID := provisioningTestStore(t)
	ctx := t.Context()
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE system_settings SET value = 'true'::jsonb, updated_by = NULL WHERE key = 'provisioning.enabled'`)
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE system_settings SET value = '10'::jsonb, updated_by = NULL WHERE key = 'provisioning.tenantLimit'`)
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE system_settings SET value = '2'::jsonb, updated_by = NULL WHERE key = 'provisioning.concurrentLimit'`)
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE personal_tenant_capacity SET enabled = true WHERE id = true`)
	})

	cfgDisabled := AdmissionConfig{Enabled: false, TenantLimit: 25, ConcurrentLimit: 4, PolicyVersion: "v1"}
	if err := s.SyncStartupConfig(ctx, cfgDisabled); err != nil {
		t.Fatalf("SyncStartupConfig(false): %v", err)
	}
	var enabled bool
	var tenantLimit, concurrentLimit int
	if err := s.pool.QueryRow(ctx, `SELECT enabled, tenant_limit, concurrent_limit FROM personal_tenant_capacity WHERE id=true`).Scan(&enabled, &tenantLimit, &concurrentLimit); err != nil {
		t.Fatal(err)
	}
	if enabled || tenantLimit != 25 || concurrentLimit != 4 {
		t.Fatalf("unexpected capacity after SyncStartupConfig(false): enabled=%v tenantLimit=%d concurrentLimit=%d", enabled, tenantLimit, concurrentLimit)
	}

	cfgEnabled := AdmissionConfig{Enabled: true, TenantLimit: 40, ConcurrentLimit: 6, PolicyVersion: "v1"}
	if err := s.SyncStartupConfig(ctx, cfgEnabled); err != nil {
		t.Fatalf("SyncStartupConfig(true): %v", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT enabled, tenant_limit, concurrent_limit FROM personal_tenant_capacity WHERE id=true`).Scan(&enabled, &tenantLimit, &concurrentLimit); err != nil {
		t.Fatal(err)
	}
	if !enabled || tenantLimit != 40 || concurrentLimit != 6 {
		t.Fatalf("unexpected capacity after SyncStartupConfig(true): enabled=%v tenantLimit=%d concurrentLimit=%d", enabled, tenantLimit, concurrentLimit)
	}

	// Admin runtime override (updated_by IS NOT NULL) takes precedence over startup flag.
	if _, err := s.pool.Exec(ctx, `UPDATE system_settings SET value = 'false'::jsonb, updated_by = $1 WHERE key = 'provisioning.enabled'`, adminID); err != nil {
		t.Fatal(err)
	}
	if err := s.SyncStartupConfig(ctx, cfgEnabled); err != nil {
		t.Fatalf("SyncStartupConfig(true) with override: %v", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT enabled FROM personal_tenant_capacity WHERE id=true`).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if enabled {
		t.Fatal("expected admin override enabled=false to be preserved")
	}
}

func TestApplyAdmissionSettingDefaultPolicy(t *testing.T) {
	startupPolicy := testTenantPolicy()
	effective := AdmissionConfig{
		Enabled:         true,
		TenantLimit:     10,
		ConcurrentLimit: 2,
		PolicyVersion:   "local-v1",
		Policy:          startupPolicy,
	}

	override := testTenantPolicy()
	override.ResourceQuota = copyStringMap(override.ResourceQuota)
	override.ResourceQuota["pods"] = "80"
	rawOverride, err := json.Marshal(override)
	if err != nil {
		t.Fatal(err)
	}
	applyAdmissionSetting(&effective, settingKeyDefaultPolicy, rawOverride)
	if effective.PolicyVersion != "local-v1" {
		t.Fatalf("PolicyVersion=%q, want local-v1", effective.PolicyVersion)
	}
	if effective.Policy.ResourceQuota["pods"] != "80" {
		t.Fatalf("effective default pods=%q, want 80", effective.Policy.ResourceQuota["pods"])
	}

	// Invalid policy override must be ignored.
	bad := override
	bad.ResourceQuota = copyStringMap(override.ResourceQuota)
	bad.ResourceQuota["requests.storage"] = "0"
	rawBad, _ := json.Marshal(bad)
	applyAdmissionSetting(&effective, settingKeyDefaultPolicy, rawBad)
	if effective.Policy.ResourceQuota["pods"] != "80" {
		t.Fatalf("invalid override mutated policy: %+v", effective.Policy)
	}
	applyAdmissionSetting(&effective, settingKeyDefaultPolicy, []byte(`{not-json`))
	if effective.Policy.ResourceQuota["pods"] != "80" {
		t.Fatalf("malformed JSON mutated policy: %+v", effective.Policy)
	}

	applyAdmissionSetting(&effective, "provisioning.tenantLimit", []byte(`100`))
	if effective.TenantLimit != 100 {
		t.Fatalf("TenantLimit=%d, want 100", effective.TenantLimit)
	}
	applyAdmissionSetting(&effective, "provisioning.tenantLimit", []byte(`-1`))
	if effective.TenantLimit != 100 {
		t.Fatalf("negative tenantLimit mutated effective config: %d", effective.TenantLimit)
	}
}

func TestDefaultPolicyAndTenantPolicyOverridesPostgres(t *testing.T) {
	s, actorID := provisioningTestStore(t)
	ctx := t.Context()
	t.Cleanup(func() {
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM system_settings WHERE key = $1`, settingKeyDefaultPolicy)
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM audit_events WHERE action = 'admin.namespace.policy_update' AND actor_user_id = $1`, actorID)
	})

	startup := AdmissionConfig{Enabled: true, TenantLimit: 5, ConcurrentLimit: 2, PolicyVersion: "local-v1", Policy: testTenantPolicy()}
	if err := s.SyncStartupConfig(ctx, startup); err != nil {
		t.Fatalf("SyncStartupConfig: %v", err)
	}
	eff, err := s.EffectiveConfig(ctx, startup)
	if err != nil {
		t.Fatalf("EffectiveConfig: %v", err)
	}
	if eff.Policy.Digest() != startup.Policy.Digest() {
		t.Fatalf("seeded effective policy digest mismatch")
	}

	adminDefault := testTenantPolicy()
	adminDefault.ResourceQuota = copyStringMap(adminDefault.ResourceQuota)
	adminDefault.ResourceQuota["pods"] = "42"
	rawAdminDefault, _ := json.Marshal(adminDefault)
	if _, err := s.pool.Exec(ctx, `UPDATE system_settings SET value = $1::jsonb, updated_by = $2 WHERE key = $3`, string(rawAdminDefault), actorID, settingKeyDefaultPolicy); err != nil {
		t.Fatal(err)
	}

	// Re-syncing startup config preserves the admin-overridden default policy.
	if err := s.SyncStartupConfig(ctx, startup); err != nil {
		t.Fatalf("SyncStartupConfig with defaultPolicy override: %v", err)
	}
	eff, err = s.EffectiveConfig(ctx, startup)
	if err != nil {
		t.Fatalf("EffectiveConfig after override: %v", err)
	}
	if eff.Policy.ResourceQuota["pods"] != "42" {
		t.Fatalf("effective default pods=%q, want 42", eff.Policy.ResourceQuota["pods"])
	}

	// Reserve uses effective overridden defaultPolicy.
	op, _, err := s.Reserve(ctx, ReservationRequest{
		ActorUserID:    actorID,
		Source:         ReservationSourceAdmin,
		Action:         ReservationActionCreateUser,
		Email:          "policy-override@example.com",
		DisplayName:    "Policy Override",
		IdempotencyKey: actorID + "-policy-override",
	}, startup)
	if err != nil {
		t.Fatalf("Reserve: %v", err)
	}
	rec, err := s.GetTenantPolicy(ctx, op.Namespace)
	if err != nil {
		t.Fatalf("GetTenantPolicy: %v", err)
	}
	if rec.OperationID != op.ID || rec.CustomOverride || rec.Policy.ResourceQuota["pods"] != "42" {
		t.Fatalf("unexpected GetTenantPolicy record: %+v", rec)
	}

	managed, err := s.ListManagedTenantNamespaces(ctx)
	if err != nil {
		t.Fatalf("ListManagedTenantNamespaces: %v", err)
	}
	found := false
	for _, ns := range managed {
		if ns == op.Namespace {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected %s in ListManagedTenantNamespaces: %v", op.Namespace, managed)
	}

	// UpdateTenantPolicy updates policy_template, custom_policy_override, proof, and audit_events.
	var hasProofFn bool
	if err := s.pool.QueryRow(ctx, `SELECT to_regprocedure('public.buddy_tenant_proof(text,text)') IS NOT NULL`).Scan(&hasProofFn); err != nil {
		t.Fatal(err)
	}
	if !hasProofFn {
		t.Skip("public.buddy_tenant_proof is not installed in test database")
	}
	customPolicy := testTenantPolicy()
	customPolicy.ResourceQuota = copyStringMap(customPolicy.ResourceQuota)
	customPolicy.ResourceQuota["pods"] = "99"
	updatedOp, proof, err := s.UpdateTenantPolicy(ctx, op.Namespace, customPolicy, actorID, true)
	if err != nil {
		t.Fatalf("UpdateTenantPolicy: %v", err)
	}
	if updatedOp.ID != op.ID || len(proof) != 64 {
		t.Fatalf("unexpected UpdateTenantPolicy result: op=%+v proofLen=%d", updatedOp, len(proof))
	}
	rec, err = s.GetTenantPolicy(ctx, op.Namespace)
	if err != nil {
		t.Fatalf("GetTenantPolicy after update: %v", err)
	}
	if !rec.CustomOverride || rec.Policy.ResourceQuota["pods"] != "99" {
		t.Fatalf("unexpected record after UpdateTenantPolicy: %+v", rec)
	}
}
