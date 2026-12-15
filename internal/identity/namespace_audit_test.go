package identity

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestNamespaceAuditRecordListAndPrunePostgres(t *testing.T) {
	store, _ := identityTestStore(t)
	ctx := t.Context()
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	ns := "buddy-audit-" + suffix
	if err := store.EnableNamespace(ctx, ns); err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser(ctx, "audit-"+suffix+"@example.com", "Audit Actor", ns)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_audit_events WHERE namespace = $1`, ns)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM users WHERE id = $1`, user.ID)
		_, _ = store.pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	base := time.Now().UTC().Add(-2 * time.Hour)
	for i := range 3 {
		store.SetClock(func() time.Time { return base.Add(time.Duration(i) * time.Minute) })
		action := "sandbox.create"
		resType := "sandbox"
		outcome := AuditOutcomeSucceeded
		if i == 2 {
			action = "credential.delete"
			resType = "credential"
			outcome = AuditOutcomeDenied
		}
		if err := store.RecordNamespaceAudit(ctx, NamespaceAuditRecord{
			Namespace:        ns,
			ActorUserID:      user.ID,
			ActorDisplayName: user.DisplayName,
			ActorEmail:       user.Email,
			ActorType:        "user",
			Action:           action,
			Outcome:          outcome,
			StatusCode:       200,
			ResourceType:     resType,
			ResourceID:       fmt.Sprintf("res_%d", i),
			ResourceName:     fmt.Sprintf("name-%d", i),
			ChangedFields:    []string{"name"},
		}); err != nil {
			t.Fatalf("RecordNamespaceAudit(%d): %v", i, err)
		}
	}
	store.SetClock(time.Now)

	page1, err := store.ListNamespaceAuditEvents(ctx, NamespaceAuditFilter{Namespace: ns, Limit: 2})
	if err != nil {
		t.Fatalf("ListNamespaceAuditEvents(page1): %v", err)
	}
	if len(page1.Items) != 2 || !page1.HasMore || page1.NextCursor == "" {
		t.Fatalf("unexpected page1: len=%d hasMore=%v cursor=%q", len(page1.Items), page1.HasMore, page1.NextCursor)
	}
	if page1.Items[0].Action != "credential.delete" || page1.Items[0].Outcome != "denied" {
		t.Fatalf("unexpected first item: %+v", page1.Items[0])
	}

	page2, err := store.ListNamespaceAuditEvents(ctx, NamespaceAuditFilter{Namespace: ns, Limit: 2, Cursor: page1.NextCursor})
	if err != nil {
		t.Fatalf("ListNamespaceAuditEvents(page2): %v", err)
	}
	if len(page2.Items) != 1 || page2.HasMore {
		t.Fatalf("unexpected page2: len=%d hasMore=%v", len(page2.Items), page2.HasMore)
	}

	filtered, err := store.ListNamespaceAuditEvents(ctx, NamespaceAuditFilter{Namespace: ns, ResourceType: "credential"})
	if err != nil || len(filtered.Items) != 1 {
		t.Fatalf("filtered len=%d err=%v", len(filtered.Items), err)
	}

	// Verify append-only trigger blocks updates.
	if _, err := store.pool.Exec(ctx, `UPDATE namespace_audit_events SET reason = 'tampered' WHERE namespace = $1`, ns); err == nil {
		t.Fatal("expected append-only trigger to reject UPDATE on namespace_audit_events")
	}

	// Verify retention pruning deletes old rows.
	if _, err := store.pool.Exec(ctx, `UPDATE namespace_audit_events SET created_at = now() - interval '100 days' WHERE event_id = $1`, page2.Items[0].EventID); err == nil {
		t.Fatal("expected trigger to reject created_at update")
	}
	oldAt := time.Now().UTC().Add(-100 * 24 * time.Hour)
	if err := store.RecordNamespaceAudit(ctx, NamespaceAuditRecord{
		Namespace:    ns,
		OccurredAt:   oldAt,
		ActorType:    "system",
		Action:       "sandbox.delete",
		Outcome:      "succeeded",
		ResourceType: "sandbox",
		ResourceID:   "old-1",
	}); err != nil {
		t.Fatalf("RecordNamespaceAudit(old): %v", err)
	}
	pruned, err := store.PruneExpiredNamespaceAuditEvents(ctx, 90)
	if err != nil || pruned < 1 {
		t.Fatalf("PruneExpiredNamespaceAuditEvents = %d, err=%v", pruned, err)
	}

	// Verify DeleteUserAccount succeeds when the user has immutable namespace audit events.
	if err := store.DeleteUserAccount(ctx, user.ID, nil); err != nil {
		t.Fatalf("DeleteUserAccount with namespace audit events: %v", err)
	}
}
