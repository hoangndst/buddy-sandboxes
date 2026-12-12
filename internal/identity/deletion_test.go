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
	if err := store.DeleteUserAccount(ctx, alice.ID, func(_ context.Context, owned []string) error {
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
}
