package identity

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestNamespaceRoleHelpers(t *testing.T) {
	if !CanInviteNamespaceRole(NamespaceRoleOwner, NamespaceRoleAdmin) {
		t.Fatal("owner should be able to invite admin")
	}
	if !CanInviteNamespaceRole(NamespaceRoleOwner, NamespaceRoleMember) {
		t.Fatal("owner should be able to invite member")
	}
	if CanInviteNamespaceRole(NamespaceRoleAdmin, NamespaceRoleAdmin) {
		t.Fatal("admin should not be able to invite admin")
	}
	if !CanInviteNamespaceRole(NamespaceRoleAdmin, NamespaceRoleMember) {
		t.Fatal("admin should be able to invite member")
	}
	if CanInviteNamespaceRole(NamespaceRoleMember, NamespaceRoleMember) {
		t.Fatal("member should not be able to invite")
	}

	if CanRemoveNamespaceMember(NamespaceRoleOwner, NamespaceRoleOwner, true) {
		t.Fatal("owner should not be removable")
	}
	if !CanRemoveNamespaceMember(NamespaceRoleMember, NamespaceRoleMember, true) {
		t.Fatal("member should be able to leave")
	}
	if CanRemoveNamespaceMember(NamespaceRoleAdmin, NamespaceRoleAdmin, false) {
		t.Fatal("admin should not remove another admin")
	}
	if !CanRemoveNamespaceMember(NamespaceRoleOwner, NamespaceRoleAdmin, false) {
		t.Fatal("owner should be able to remove admin")
	}
}

func TestNamespaceMembershipsAndInvitationsPostgres(t *testing.T) {
	store, _ := identityTestStore(t)
	ctx := t.Context()

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	nsOwner := "buddy-mem-a-" + suffix
	nsOther := "buddy-mem-b-" + suffix

	if err := store.EnableNamespace(ctx, nsOwner); err != nil {
		t.Fatal(err)
	}
	if err := store.EnableNamespace(ctx, nsOther); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE namespace IN ($1,$2)", nsOwner, nsOther)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), "DELETE FROM namespace_registry WHERE name IN ($1,$2)", nsOwner, nsOther)
	})

	alice, err := store.CreateUser(ctx, "alice."+suffix+"@example.com", "Alice", nsOwner)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := store.CreateUser(ctx, "bob."+suffix+"@example.com", "Bob", nsOther)
	if err != nil {
		t.Fatal(err)
	}

	// Owner membership is created automatically.
	mAlice, err := store.GetNamespaceMembership(ctx, nsOwner, alice.ID)
	if err != nil || mAlice.Role != NamespaceRoleOwner {
		t.Fatalf("alice membership = %+v, err=%v", mAlice, err)
	}

	// Update display name as owner.
	updatedNS, err := store.UpdateNamespaceDisplayName(ctx, nsOwner, "Team Alpha", alice.ID)
	if err != nil || updatedNS.DisplayName != "Team Alpha" {
		t.Fatalf("UpdateNamespaceDisplayName = %+v, err=%v", updatedNS, err)
	}

	// Bob cannot invite before joining.
	if _, _, err := store.CreateNamespaceInvitation(ctx, nsOwner, "carol@example.com", NamespaceRoleMember, bob.ID, time.Hour); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("expected ErrMembershipNotFound for non-member invite, got %v", err)
	}

	// Alice invites Bob as member.
	inv, rawToken, err := store.CreateNamespaceInvitation(ctx, nsOwner, bob.Email, NamespaceRoleMember, alice.ID, time.Hour)
	if err != nil {
		t.Fatalf("CreateNamespaceInvitation: %v", err)
	}
	if inv.InvitedEmail != bob.Email || rawToken == "" {
		t.Fatalf("unexpected invitation: %+v token=%q", inv, rawToken)
	}

	// Verify preview.
	preview, err := store.VerifyNamespaceInvitation(ctx, rawToken)
	if err != nil || preview.NamespaceDisplayName != "Team Alpha" || preview.Role != NamespaceRoleMember {
		t.Fatalf("VerifyNamespaceInvitation = %+v, err=%v", preview, err)
	}

	// Wrong email cannot accept.
	if _, err := store.AcceptNamespaceInvitation(ctx, rawToken, Principal{ID: alice.ID, Email: alice.Email}); !errors.Is(err, ErrInvitationEmailMismatch) {
		t.Fatalf("expected ErrInvitationEmailMismatch, got %v", err)
	}

	// Bob accepts.
	accepted, err := store.AcceptNamespaceInvitation(ctx, rawToken, Principal{ID: bob.ID, Email: bob.Email})
	if err != nil || accepted.Namespace != nsOwner || accepted.Role != NamespaceRoleMember {
		t.Fatalf("AcceptNamespaceInvitation = %+v, err=%v", accepted, err)
	}

	// Single-use: second accept fails.
	if _, err := store.AcceptNamespaceInvitation(ctx, rawToken, Principal{ID: bob.ID, Email: bob.Email}); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("expected ErrInvitationNotFound on replay, got %v", err)
	}

	// Bob now sees both namespaces.
	bobNS, err := store.ListUserNamespaces(ctx, bob.ID)
	if err != nil || len(bobNS) != 2 {
		t.Fatalf("ListUserNamespaces(bob) = %+v, err=%v", bobNS, err)
	}

	// Alice promotes Bob to admin.
	promoted, err := store.UpdateNamespaceMemberRole(ctx, nsOwner, bob.ID, NamespaceRoleAdmin, alice.ID)
	if err != nil || promoted.Role != NamespaceRoleAdmin {
		t.Fatalf("UpdateNamespaceMemberRole(admin) = %+v, err=%v", promoted, err)
	}

	// Bob (admin) cannot invite another admin.
	if _, _, err := store.CreateNamespaceInvitation(ctx, nsOwner, "dave@example.com", NamespaceRoleAdmin, bob.ID, time.Hour); !errors.Is(err, ErrForbiddenNamespaceAction) {
		t.Fatalf("expected ErrForbiddenNamespaceAction for admin inviting admin, got %v", err)
	}

	// Alice transfers ownership to Bob; Alice becomes admin.
	transferred, err := store.UpdateNamespaceMemberRole(ctx, nsOwner, bob.ID, NamespaceRoleOwner, alice.ID)
	if err != nil || transferred.Role != NamespaceRoleOwner {
		t.Fatalf("UpdateNamespaceMemberRole(owner) = %+v, err=%v", transferred, err)
	}
	aliceAfter, err := store.GetNamespaceMembership(ctx, nsOwner, alice.ID)
	if err != nil || aliceAfter.Role != NamespaceRoleAdmin {
		t.Fatalf("expected alice demoted to admin, got %+v, err=%v", aliceAfter, err)
	}

	// Bob cannot be removed while owner.
	if err := store.RemoveNamespaceMember(ctx, nsOwner, bob.ID, alice.ID); !errors.Is(err, ErrCannotRemoveOwner) {
		t.Fatalf("expected ErrCannotRemoveOwner, got %v", err)
	}

	// Bob (owner) removes Alice (admin).
	if err := store.RemoveNamespaceMember(ctx, nsOwner, alice.ID, bob.ID); err != nil {
		t.Fatalf("RemoveNamespaceMember: %v", err)
	}
}
