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

	verifyInvitationLifecycle(t, store, nsOwner, alice, bob)
	verifyRoleTransferAndRemoval(t, store, nsOwner, alice, bob)
}

func verifyInvitationLifecycle(t *testing.T, store *Store, nsOwner string, alice, bob User) {
	t.Helper()
	ctx := t.Context()

	mAlice, err := store.GetNamespaceMembership(ctx, nsOwner, alice.ID)
	if err != nil || mAlice.Role != NamespaceRoleOwner {
		t.Fatalf("alice membership = %+v, err=%v", mAlice, err)
	}

	updatedNS, err := store.UpdateNamespaceDisplayName(ctx, nsOwner, "Team Alpha", alice.ID)
	if err != nil || updatedNS.DisplayName != "Team Alpha" {
		t.Fatalf("UpdateNamespaceDisplayName = %+v, err=%v", updatedNS, err)
	}

	if _, _, err := store.CreateNamespaceInvitation(ctx, nsOwner, "carol@example.com", NamespaceRoleMember, bob.ID, time.Hour); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("expected ErrMembershipNotFound for non-member invite, got %v", err)
	}

	inv, rawToken, err := store.CreateNamespaceInvitation(ctx, nsOwner, bob.Email, NamespaceRoleMember, alice.ID, time.Hour)
	if err != nil || inv.InvitedEmail != bob.Email || rawToken == "" {
		t.Fatalf("CreateNamespaceInvitation = %+v token=%q err=%v", inv, rawToken, err)
	}

	preview, err := store.VerifyNamespaceInvitation(ctx, rawToken)
	if err != nil || preview.NamespaceDisplayName != "Team Alpha" || preview.Role != NamespaceRoleMember {
		t.Fatalf("VerifyNamespaceInvitation = %+v, err=%v", preview, err)
	}

	if _, err := store.AcceptNamespaceInvitation(ctx, rawToken, Principal{ID: alice.ID, Email: alice.Email}); !errors.Is(err, ErrInvitationEmailMismatch) {
		t.Fatalf("expected ErrInvitationEmailMismatch, got %v", err)
	}

	accepted, err := store.AcceptNamespaceInvitation(ctx, rawToken, Principal{ID: bob.ID, Email: bob.Email})
	if err != nil || accepted.Namespace != nsOwner || accepted.Role != NamespaceRoleMember {
		t.Fatalf("AcceptNamespaceInvitation = %+v, err=%v", accepted, err)
	}

	if _, err := store.AcceptNamespaceInvitation(ctx, rawToken, Principal{ID: bob.ID, Email: bob.Email}); !errors.Is(err, ErrInvitationNotFound) {
		t.Fatalf("expected ErrInvitationNotFound on replay, got %v", err)
	}

	bobNS, err := store.ListUserNamespaces(ctx, bob.ID)
	if err != nil || len(bobNS) != 2 {
		t.Fatalf("ListUserNamespaces(bob) = %+v, err=%v", bobNS, err)
	}
}

func verifyRoleTransferAndRemoval(t *testing.T, store *Store, nsOwner string, alice, bob User) {
	t.Helper()
	ctx := t.Context()

	promoted, err := store.UpdateNamespaceMemberRole(ctx, nsOwner, bob.ID, NamespaceRoleAdmin, alice.ID)
	if err != nil || promoted.Role != NamespaceRoleAdmin {
		t.Fatalf("UpdateNamespaceMemberRole(admin) = %+v, err=%v", promoted, err)
	}

	if _, _, err := store.CreateNamespaceInvitation(ctx, nsOwner, "dave@example.com", NamespaceRoleAdmin, bob.ID, time.Hour); !errors.Is(err, ErrForbiddenNamespaceAction) {
		t.Fatalf("expected ErrForbiddenNamespaceAction for admin inviting admin, got %v", err)
	}

	transferred, err := store.UpdateNamespaceMemberRole(ctx, nsOwner, bob.ID, NamespaceRoleOwner, alice.ID)
	if err != nil || transferred.Role != NamespaceRoleOwner {
		t.Fatalf("UpdateNamespaceMemberRole(owner) = %+v, err=%v", transferred, err)
	}
	aliceAfter, err := store.GetNamespaceMembership(ctx, nsOwner, alice.ID)
	if err != nil || aliceAfter.Role != NamespaceRoleAdmin {
		t.Fatalf("expected alice demoted to admin, got %+v, err=%v", aliceAfter, err)
	}

	if err := store.RemoveNamespaceMember(ctx, nsOwner, bob.ID, alice.ID); !errors.Is(err, ErrCannotRemoveOwner) {
		t.Fatalf("expected ErrCannotRemoveOwner, got %v", err)
	}

	if err := store.RemoveNamespaceMember(ctx, nsOwner, alice.ID, bob.ID); err != nil {
		t.Fatalf("RemoveNamespaceMember: %v", err)
	}

	if _, err := store.ResolveActiveNamespaceMembership(ctx, nsOwner, bob.ID); err != nil {
		t.Fatalf("ResolveActiveNamespaceMembership(ready): %v", err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE namespace_registry SET ready = false WHERE name = $1`, nsOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveActiveNamespaceMembership(ctx, nsOwner, bob.ID); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("expected ErrMembershipNotFound for unready namespace, got %v", err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE namespace_registry SET ready = true, verified_until = now() - interval '1 minute' WHERE name = $1`, nsOwner); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveActiveNamespaceMembership(ctx, nsOwner, bob.ID); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("expected ErrMembershipNotFound for expired namespace, got %v", err)
	}
}

func TestAuthDecoupledFromDefaultNamespacePostgres(t *testing.T) {
	store, _ := identityTestStore(t)
	ctx := t.Context()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	userID := "usr_no_ns_" + suffix
	email := "no-ns-" + suffix + "@example.com"
	if _, err := store.pool.Exec(ctx, `INSERT INTO users(id, email, display_name, role, namespace) VALUES($1, $2, 'No NS', 'user', NULL)`, userID, email); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM ws_tickets WHERE user_id = $1`, userID)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM auth_tokens WHERE user_id = $1`, userID)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM users WHERE id = $1`, userID)
	})

	sess, _, err := store.IssueSession(ctx, userID)
	if err != nil {
		t.Fatalf("IssueSession without default namespace: %v", err)
	}
	p, err := store.Authenticate(ctx, sess.Value)
	if err != nil {
		t.Fatalf("Authenticate without default namespace: %v", err)
	}
	if p.Namespace != "" {
		t.Fatalf("expected empty principal.Namespace, got %q", p.Namespace)
	}
	states, err := store.TokenStates(ctx, []string{sess.ID})
	if err != nil || !states[sess.ID] {
		t.Fatalf("TokenStates = %+v, err=%v", states, err)
	}
	if _, err := store.IssueCLIToken(ctx, userID, "cli", time.Hour); err != nil {
		t.Fatalf("IssueCLIToken without default namespace: %v", err)
	}
	if _, err := store.IssueToken(ctx, userID); err != nil {
		t.Fatalf("IssueToken without default namespace: %v", err)
	}
	ticket, err := store.IssueWSTicketInNamespace(ctx, userID, sess.ID, "", WSPurposePTY, "sbx-1")
	if err != nil {
		t.Fatalf("IssueWSTicketInNamespace without default namespace: %v", err)
	}
	if _, err := store.RedeemWSTicket(ctx, ticket.Value, WSPurposePTY, "sbx-1"); err != nil {
		t.Fatalf("RedeemWSTicket without default namespace: %v", err)
	}
}
