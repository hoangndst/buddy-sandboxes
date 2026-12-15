package identity

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func openIdentitySettingsTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	store, userID := identityTestStore(t)
	ctx := t.Context()
	ns := fmt.Sprintf("ns-set-%d", time.Now().UnixNano())
	if _, err := store.pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name, ready) VALUES($1, 'Settings NS', true)`, ns); err != nil {
		t.Fatalf("seed namespace: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO tenant_memberships(namespace, user_id, role) VALUES($1, $2, 'owner')`, ns, userID); err != nil {
		t.Fatalf("seed membership: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(t.Context(), `DELETE FROM namespace_registry WHERE name=$1`, ns)
	})
	return store, userID
}

func TestSystemSettingsAndUserQuotaPostgres(t *testing.T) {
	store, userID := openIdentitySettingsTestStore(t)
	ctx := t.Context()

	orig, err := store.GetSystemSettings(ctx)
	if err != nil {
		t.Fatalf("GetSystemSettings: %v", err)
	}
	if orig.DefaultMaxOwnedNamespaces < 0 {
		t.Fatalf("unexpected DefaultMaxOwnedNamespaces: %d", orig.DefaultMaxOwnedNamespaces)
	}
	t.Cleanup(func() {
		_, _ = store.UpdateSystemSettings(t.Context(), userID, SystemSettingsPatch{
			DefaultMaxOwnedNamespaces:   &orig.DefaultMaxOwnedNamespaces,
			ProvisioningEnabled:         &orig.ProvisioningEnabled,
			ProvisioningTenantLimit:     &orig.ProvisioningTenantLimit,
			ProvisioningConcurrentLimit: &orig.ProvisioningConcurrentLimit,
		})
	})

	neg := -1
	if _, err := store.UpdateSystemSettings(ctx, userID, SystemSettingsPatch{DefaultMaxOwnedNamespaces: &neg}); !errors.Is(err, ErrInvalidSetting) {
		t.Fatalf("expected ErrInvalidSetting on negative defaultMaxOwnedNamespaces, got %v", err)
	}

	nextDefault := 5
	updated, err := store.UpdateSystemSettings(ctx, userID, SystemSettingsPatch{DefaultMaxOwnedNamespaces: &nextDefault})
	if err != nil {
		t.Fatalf("UpdateSystemSettings: %v", err)
	}
	if updated.DefaultMaxOwnedNamespaces != 5 {
		t.Fatalf("DefaultMaxOwnedNamespaces = %d, want 5", updated.DefaultMaxOwnedNamespaces)
	}

	owned, eff, override, err := store.GetUserNamespaceQuota(ctx, userID)
	if err != nil {
		t.Fatalf("GetUserNamespaceQuota: %v", err)
	}
	if owned != 1 || eff != 5 || override != nil {
		t.Fatalf("got (owned=%d, eff=%d, override=%v), want (1, 5, nil)", owned, eff, override)
	}

	custom := 9
	u, err := store.UpdateUserQuota(ctx, userID, userID, &custom)
	if err != nil {
		t.Fatalf("UpdateUserQuota(9): %v", err)
	}
	if u.MaxOwnedNamespaces == nil || *u.MaxOwnedNamespaces != 9 || u.EffectiveMaxOwnedNamespaces != 9 || u.OwnedNamespaces != 1 {
		t.Fatalf("unexpected user after quota override: %+v", u)
	}

	uCleared, err := store.UpdateUserQuota(ctx, userID, userID, nil)
	if err != nil {
		t.Fatalf("UpdateUserQuota(nil): %v", err)
	}
	if uCleared.MaxOwnedNamespaces != nil || uCleared.EffectiveMaxOwnedNamespaces != 5 {
		t.Fatalf("unexpected user after clearing quota override: %+v", uCleared)
	}

	// Partial update of provisioningTenantLimit must preserve existing enabled=true/concurrent_limit=3 in personal_tenant_capacity.
	if _, err := store.pool.Exec(ctx, `UPDATE personal_tenant_capacity SET enabled=true, tenant_limit=10, concurrent_limit=3 WHERE id=true`); err != nil {
		t.Fatalf("seed personal_tenant_capacity: %v", err)
	}
	newLimit := 25
	if _, err := store.UpdateSystemSettings(ctx, userID, SystemSettingsPatch{ProvisioningTenantLimit: &newLimit}); err != nil {
		t.Fatalf("partial UpdateSystemSettings(ProvisioningTenantLimit): %v", err)
	}
	var capEnabled bool
	var capLimit, capConcurrent int
	if err := store.pool.QueryRow(ctx, `SELECT enabled, tenant_limit, concurrent_limit FROM personal_tenant_capacity WHERE id=true`).Scan(&capEnabled, &capLimit, &capConcurrent); err != nil {
		t.Fatalf("read personal_tenant_capacity: %v", err)
	}
	if !capEnabled || capLimit != 25 || capConcurrent != 3 {
		t.Fatalf("personal_tenant_capacity = (%v, %d, %d), want (true, 25, 3)", capEnabled, capLimit, capConcurrent)
	}
}
