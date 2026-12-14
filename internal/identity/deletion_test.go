package identity

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestDeleteNamespaceAndUserAccountPostgres(t *testing.T) {
	store, _ := identityTestStore(t)
	ctx := t.Context()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	nsAlice := "buddy-del-a-" + suffix
	nsBob := "buddy-del-b-" + suffix

	if err := store.EnableNamespace(ctx, nsAlice); err != nil {
		t.Fatal(err)
	}
	if err := store.EnableNamespace(ctx, nsBob); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE namespace IN ($1,$2)", nsAlice, nsBob)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM namespace_registry WHERE name IN ($1,$2)", nsAlice, nsBob)
	})

	alice, err := store.CreateUser(ctx, "alice.del."+suffix+"@example.com", "Alice", nsAlice)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := store.CreateUser(ctx, "bob.del."+suffix+"@example.com", "Bob", nsBob)
	if err != nil {
		t.Fatal(err)
	}

	// Non-owner cannot delete nsAlice.
	if err := store.DeleteNamespace(ctx, nsAlice, bob.ID, nil); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("expected ErrMembershipNotFound for non-member, got %v", err)
	}

	// Owner cannot delete their only namespace via DeleteNamespace.
	if err := store.DeleteNamespace(ctx, nsAlice, alice.ID, nil); !errors.Is(err, ErrNamespaceConflict) {
		t.Fatalf("expected ErrNamespaceConflict for only namespace, got %v", err)
	}

	// Invite Bob to nsAlice as admin; Bob still cannot delete nsAlice.
	_, rawInv, err := store.CreateNamespaceInvitation(ctx, nsAlice, bob.Email, NamespaceRoleAdmin, alice.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcceptNamespaceInvitation(ctx, rawInv, Principal{ID: bob.ID, Email: bob.Email}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteNamespace(ctx, nsAlice, bob.ID, nil); !errors.Is(err, ErrForbiddenNamespaceAction) {
		t.Fatalf("expected ErrForbiddenNamespaceAction for admin, got %v", err)
	}

	// Alice cannot delete her account while she owns nsAlice with Bob as another member.
	if err := store.DeleteUserAccount(ctx, alice.ID, nil); !errors.Is(err, ErrNamespaceConflict) {
		t.Fatalf("expected ErrNamespaceConflict when owning shared namespace, got %v", err)
	}

	// Remove Bob from nsAlice, then delete Alice's account; verify preDBCleanup runs and user + nsAlice are gone.
	if err := store.RemoveNamespaceMember(ctx, nsAlice, bob.ID, alice.ID); err != nil {
		t.Fatal(err)
	}
	var cleaned []string
	if err := store.DeleteUserAccount(ctx, alice.ID, func(_ context.Context, owned, _ []string) error {
		cleaned = append(cleaned, owned...)
		return nil
	}); err != nil {
		t.Fatalf("DeleteUserAccount: %v", err)
	}
	if len(cleaned) != 1 || cleaned[0] != nsAlice {
		t.Fatalf("preDBCleanup ownedNamespaces = %v, want [%s]", cleaned, nsAlice)
	}
	if _, err := store.GetUser(ctx, alice.ID); err == nil {
		t.Fatal("expected deleted user to be gone")
	}
	if enabled, err := store.NamespaceEnabled(ctx, nsAlice); err != nil || enabled {
		t.Fatalf("expected nsAlice to be deleted, enabled=%v err=%v", enabled, err)
	}

	// Bob's account and nsBob remain intact.
	if _, err := store.GetUser(ctx, bob.ID); err != nil {
		t.Fatalf("expected bob to remain intact: %v", err)
	}

	// Shared default namespace reassignment: Carol owns nsCarol, joins nsBob, and deletes nsCarol.
	nsCarol := "buddy-del-c-" + suffix
	if err := store.EnableNamespace(ctx, nsCarol); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE namespace = $1", nsCarol)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM namespace_registry WHERE name = $1", nsCarol)
	})
	carol, err := store.CreateUser(ctx, "carol.del."+suffix+"@example.com", "Carol", nsCarol)
	if err != nil {
		t.Fatal(err)
	}
	_, rawInvCarol, err := store.CreateNamespaceInvitation(ctx, nsBob, carol.Email, NamespaceRoleMember, bob.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcceptNamespaceInvitation(ctx, rawInvCarol, Principal{ID: carol.ID, Email: carol.Email}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteNamespace(ctx, nsCarol, carol.ID, nil); err != nil {
		t.Fatalf("DeleteNamespace with shared fallback nsBob: %v", err)
	}
	updatedCarol, err := store.GetUser(ctx, carol.ID)
	if err != nil {
		t.Fatalf("GetUser carol after namespace delete: %v", err)
	}
	if updatedCarol.Namespace != nsBob {
		t.Fatalf("carol.Namespace = %q, want %q", updatedCarol.Namespace, nsBob)
	}

	// If Bob removes Carol's membership while Carol's default namespace is still nsBob,
	// Bob's account deletion is blocked by ErrNamespaceConflict instead of failing mid-cleanup.
	if err := store.RemoveNamespaceMember(ctx, nsBob, carol.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteUserAccount(ctx, bob.ID, nil); !errors.Is(err, ErrNamespaceConflict) {
		t.Fatalf("expected ErrNamespaceConflict when external user still has default namespace=nsBob, got %v", err)
	}
}

func TestDeleteAccountPreservesTransferredProvisioningPostgres(t *testing.T) {
	store, _ := identityTestStore(t)
	ctx := t.Context()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	nsBob := "buddy-tr-b-" + suffix
	nsDave := "buddy-tr-d-" + suffix
	for _, ns := range []string{nsBob, nsDave} {
		if err := store.EnableNamespace(ctx, ns); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM personal_tenant_slots WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE namespace IN ($1,$2) OR id LIKE 'op_pend_test_%')", nsBob, nsDave)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM personal_tenant_operations WHERE namespace IN ($1,$2) OR id LIKE 'op_pend_test_%'", nsBob, nsDave)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE namespace IN ($1,$2)", nsBob, nsDave)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM namespace_registry WHERE name IN ($1,$2)", nsBob, nsDave)
	})

	bob, err := store.CreateUser(ctx, "bob.tr."+suffix+"@example.com", "Bob", nsBob)
	if err != nil {
		t.Fatal(err)
	}
	dave, err := store.CreateUser(ctx, "dave.tr."+suffix+"@example.com", "Dave", nsDave)
	if err != nil {
		t.Fatal(err)
	}
	opID := "op_del_test_" + suffix
	if _, err := store.pool.Exec(ctx, `
		INSERT INTO personal_tenant_operations(id, user_id, email, namespace, display_name, source, action, idempotency_key_hash, payload_hash, policy_version, status)
		VALUES($1, $2, $3, $4, 'Dave', 'admin', 'create_user', decode('0102','hex'), decode('0304','hex'), 'v1', 'ready')`,
		opID, dave.ID, dave.Email, nsDave); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO personal_tenant_slots(namespace, user_id, operation_id) VALUES($1, $2, $3)`, nsDave, dave.ID, opID); err != nil {
		t.Fatal(err)
	}
	_, rawInvBob, err := store.CreateNamespaceInvitation(ctx, nsDave, bob.Email, NamespaceRoleAdmin, dave.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcceptNamespaceInvitation(ctx, rawInvBob, Principal{ID: bob.ID, Email: bob.Email}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpdateNamespaceMemberRole(ctx, nsDave, bob.ID, NamespaceRoleOwner, dave.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteUserAccount(ctx, dave.ID, nil); err != nil {
		t.Fatalf("DeleteUserAccount after ownership transfer: %v", err)
	}
	var opOwner string
	if err := store.pool.QueryRow(ctx, `SELECT user_id FROM personal_tenant_operations WHERE id = $1`, opID).Scan(&opOwner); err != nil {
		t.Fatalf("expected provisioning op to be preserved after ownership transfer: %v", err)
	}
	if opOwner != bob.ID {
		t.Fatalf("opOwner = %q, want %q", opOwner, bob.ID)
	}
	var slotOwner string
	if err := store.pool.QueryRow(ctx, `SELECT user_id FROM personal_tenant_slots WHERE operation_id = $1`, opID).Scan(&slotOwner); err != nil {
		t.Fatalf("expected capacity slot to be preserved after ownership transfer: %v", err)
	}
	if slotOwner != bob.ID {
		t.Fatalf("slotOwner = %q, want %q", slotOwner, bob.ID)
	}

	// Deleting a user with a pending self-service namespace passes that pending namespace to preDBCleanup.
	pendingNS := "buddy-pend-" + suffix
	pendingOpID := "op_pend_test_" + suffix
	if _, err := store.pool.Exec(ctx, `
		INSERT INTO personal_tenant_operations(id, user_id, email, namespace, display_name, source, action, idempotency_key_hash, payload_hash, policy_version, status)
		VALUES($1, $2, $3, $4, 'Pending NS', 'user', 'create_namespace', decode('0506','hex'), decode('0708','hex'), 'v1', 'pending')`,
		pendingOpID, bob.ID, bob.Email, pendingNS); err != nil {
		t.Fatal(err)
	}
	var cleanedOwned, cleanedPending []string
	if err := store.DeleteUserAccount(ctx, bob.ID, func(_ context.Context, owned, pending []string) error {
		cleanedOwned = append(cleanedOwned, owned...)
		cleanedPending = append(cleanedPending, pending...)
		return nil
	}); err != nil {
		t.Fatalf("DeleteUserAccount with pending op: %v", err)
	}
	foundPending := false
	for _, ns := range cleanedPending {
		if ns == pendingNS {
			foundPending = true
		}
	}
	if !foundPending {
		t.Fatalf("expected pending namespace %q in pending cleanup targets %v (owned=%v)", pendingNS, cleanedPending, cleanedOwned)
	}
}

func TestCollectPendingProvisioningNamespacesExcludesTransferred(t *testing.T) {
	store, _ := identityTestStore(t)
	ctx := t.Context()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	nsAlice := "buddy-xfer-a-" + suffix
	nsBob := "buddy-xfer-b-" + suffix
	if err := store.EnableNamespace(ctx, nsAlice); err != nil {
		t.Fatal(err)
	}
	if err := store.EnableNamespace(ctx, nsBob); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM personal_tenant_operations WHERE id = $1", "op_xfer_"+suffix)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE namespace IN ($1,$2)", nsAlice, nsBob)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM namespace_registry WHERE name IN ($1,$2)", nsAlice, nsBob)
	})
	alice, err := store.CreateUser(ctx, "alice-xfer-"+suffix+"@example.com", "Alice", nsAlice)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := store.CreateUser(ctx, "bob-xfer-"+suffix+"@example.com", "Bob", nsBob)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE tenant_memberships SET role = 'member' WHERE namespace = $1 AND user_id = $2`, nsAlice, alice.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO tenant_memberships(namespace, user_id, role) VALUES($1, $2, 'owner')`, nsAlice, bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
		INSERT INTO personal_tenant_operations(id, user_id, email, namespace, display_name, source, action, idempotency_key_hash, payload_hash, policy_version, status)
		VALUES($1, $2, $3, $4, 'Transferred NS', 'user', 'create_namespace', decode('1112','hex'), decode('1314','hex'), 'v1', 'repair_required')`,
		"op_xfer_"+suffix, alice.ID, alice.Email, nsAlice); err != nil {
		t.Fatal(err)
	}
	got, _, err := store.fencePendingProvisioningNamespaces(ctx, alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, ns := range got {
		if ns == nsAlice {
			t.Fatalf("expected transferred namespace %q to be excluded from %v", nsAlice, got)
		}
	}

	// Active-lease cancellation rejects deletion with ErrNamespaceConflict while preserving the
	// cleanup target for subsequent retries once the lease expires.
	nsCarol := "buddy-xfer-c-" + suffix
	if err := store.EnableNamespace(ctx, nsCarol); err != nil {
		t.Fatal(err)
	}
	retryNS := "buddy-retry-" + suffix
	retryOpID := "op_retry_" + suffix
	t.Cleanup(func() {
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM personal_tenant_operations WHERE id = $1", retryOpID)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE namespace = $1", nsCarol)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM namespace_registry WHERE name = $1", nsCarol)
	})
	carol, err := store.CreateUser(ctx, "carol-xfer-"+suffix+"@example.com", "Carol", nsCarol)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `
		INSERT INTO personal_tenant_operations(id, user_id, email, namespace, display_name, source, action, idempotency_key_hash, payload_hash, policy_version, status, lease_owner, lease_id, lease_expires_at)
		VALUES($1, $2, $3, $4, 'Retry NS', 'user', 'create_namespace', decode('2122','hex'), decode('2324','hex'), 'v1', 'pending', 'worker-1', 'lease-1', now() + interval '10 seconds')`,
		retryOpID, carol.ID, carol.Email, retryNS); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteUserAccount(ctx, carol.ID, nil); !errors.Is(err, ErrNamespaceConflict) {
		t.Fatalf("expected ErrNamespaceConflict while lease active, got %v", err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE personal_tenant_operations SET lease_expires_at = now() - interval '1 second' WHERE id = $1`, retryOpID); err != nil {
		t.Fatal(err)
	}
	var retriedPending []string
	if err := store.DeleteUserAccount(ctx, carol.ID, func(_ context.Context, _, pending []string) error {
		retriedPending = append(retriedPending, pending...)
		return nil
	}); err != nil {
		t.Fatalf("retry DeleteUserAccount after lease expiry: %v", err)
	}
	foundRetry := false
	for _, ns := range retriedPending {
		if ns == retryNS {
			foundRetry = true
		}
	}
	if !foundRetry {
		t.Fatalf("expected cancelled namespace %q to be retained in retry pending targets %v", retryNS, retriedPending)
	}
}
