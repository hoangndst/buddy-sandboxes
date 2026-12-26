package store

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestNextCronRunAndDST(t *testing.T) {
	// Standard UTC cron.
	base := time.Date(2026, 5, 10, 10, 7, 0, 0, time.UTC)
	next, err := NextCronRun("*/15 * * * *", "UTC", base)
	if err != nil {
		t.Fatalf("NextCronRun UTC: %v", err)
	}
	want := time.Date(2026, 5, 10, 10, 15, 0, 0, time.UTC)
	if !next.Equal(want) {
		t.Fatalf("got %v, want %v", next, want)
	}

	// DST spring-forward in America/New_York: 2026-03-08 02:00 jumps to 03:00 EDT (UTC-4).
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("load America/New_York: %v", err)
	}
	beforeSpring := time.Date(2026, 3, 8, 1, 30, 0, 0, ny) // 06:30 UTC
	nextSpring, err := NextCronRun("0 3 * * *", "America/New_York", beforeSpring)
	if err != nil {
		t.Fatalf("NextCronRun spring-forward: %v", err)
	}
	wantSpring := time.Date(2026, 3, 8, 3, 0, 0, 0, ny).UTC() // 07:00 UTC
	if !nextSpring.Equal(wantSpring) {
		t.Fatalf("spring-forward: got %v, want %v", nextSpring, wantSpring)
	}

	// DST fall-back in America/New_York: 2026-11-01 02:00 EDT -> 01:00 EST (UTC-5).
	beforeFall := time.Date(2026, 11, 1, 0, 30, 0, 0, ny) // 04:30 UTC
	nextFall, err := NextCronRun("0 3 * * *", "America/New_York", beforeFall)
	if err != nil {
		t.Fatalf("NextCronRun fall-back: %v", err)
	}
	wantFall := time.Date(2026, 11, 1, 3, 0, 0, 0, ny).UTC() // 08:00 UTC
	if !nextFall.Equal(wantFall) {
		t.Fatalf("fall-back: got %v, want %v", nextFall, wantFall)
	}

	// Invalid cron and timezone errors.
	if _, err := NextCronRun("not-a-cron", "UTC", base); err == nil {
		t.Fatal("expected error for invalid cron expression")
	}
	if _, err := NextCronRun("* * * * *", "Mars/Olympus_Mons", base); err == nil {
		t.Fatal("expected error for invalid timezone")
	}
}

func TestValidateScheduleFields(t *testing.T) {
	if err := ValidateScheduleFields("0 * * * *", "UTC", ConcurrencyForbid, nil, 45); err != nil {
		t.Fatalf("valid fields rejected: %v", err)
	}
	if err := ValidateScheduleFields("0 * * * *", "UTC", "Skip", nil, 45); err == nil {
		t.Fatal("expected error for invalid concurrencyPolicy")
	}
	zero := 0
	if err := ValidateScheduleFields("0 * * * *", "UTC", ConcurrencyAllow, &zero, 45); err == nil {
		t.Fatal("expected error for startingDeadlineSeconds == 0")
	}
	if err := ValidateScheduleFields("0 * * * *", "UTC", ConcurrencyAllow, nil, -1); err == nil {
		t.Fatal("expected error for negative preWakeSeconds")
	}
	if err := ValidateScheduleFields("0 * * * *", "UTC", ConcurrencyAllow, nil, MaxPreWakeSeconds+1); err == nil {
		t.Fatal("expected error for preWakeSeconds > MaxPreWakeSeconds")
	}
}

func TestScheduleIdempotencyKey(t *testing.T) {
	ts := time.Date(2026, 5, 10, 10, 15, 0, 0, time.UTC)
	got := ScheduleIdempotencyKey("sched-abc", ts)
	want := "sched:sched-abc:1778408100"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func setupScheduleTestPrereqs(t *testing.T, db *Postgres, userID string) (ns, agentID, threadID string) {
	t.Helper()
	ctx := t.Context()
	ns = "ns-sched-" + userID
	agentID = "agent-" + userID
	threadID = "thread-" + userID

	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name) VALUES($1) ON CONFLICT DO NOTHING`, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO tenant_memberships(namespace, user_id, role) VALUES($1, $2, 'owner') ON CONFLICT DO NOTHING`, ns, userID); err != nil {
		t.Fatalf("insert tenant membership: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(t.Context(), `DELETE FROM namespace_registry WHERE name=$1`, ns)
	})

	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO agents(id, name, harness_id, model_name, owner_kind, owner_namespace, enabled)
		VALUES($1, $2, 'shell', 'gpt-5', 'namespace', $3, true)
	`, agentID, "sched-agent", ns); err != nil {
		t.Fatalf("insert agent: %v", err)
	}

	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO threads(id, namespace, user_id, agent_id, workspace_name, title, status, warm_sandbox_name, warm_state)
		VALUES($1, $2, $3, $4, '', 'sched-thread', 'active', 'warm-sbx-1', 'sleeping')
	`, threadID, ns, userID, agentID); err != nil {
		t.Fatalf("insert thread: %v", err)
	}
	return ns, agentID, threadID
}

func TestScheduleCRUDAndPreWakeDedupPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ns, agentID, threadID := setupScheduleTestPrereqs(t, db, userID)
	ctx := t.Context()

	due := time.Now().UTC().Add(30 * time.Second)
	created, err := db.CreateSchedule(ctx, Schedule{
		ID:                "sched-crud-1",
		Namespace:         ns,
		UserID:            &userID,
		Name:              "nightly",
		CronExpr:          "*/5 * * * *",
		Timezone:          "UTC",
		AgentID:           agentID,
		ThreadID:          &threadID,
		Prompt:            "run check",
		ConcurrencyPolicy: ConcurrencyForbid,
		PreWakeSeconds:    60,
		NextRunAt:         due,
	})
	if err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}
	if created.PreWakeAt == nil {
		t.Fatal("expected pre_wake_at to be populated")
	}

	// Pre-wake should claim once at now (since due - 60s <= now).
	c1, err := db.ClaimDuePreWakeSchedules(ctx, time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("ClaimDuePreWakeSchedules #1: %v", err)
	}
	if len(c1) != 1 || c1[0].WarmSandboxName != "warm-sbx-1" {
		t.Fatalf("unexpected pre-wake candidates: %+v", c1)
	}

	// Second call for the same next_run_at must not re-claim.
	c2, err := db.ClaimDuePreWakeSchedules(ctx, time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("ClaimDuePreWakeSchedules #2: %v", err)
	}
	if len(c2) != 0 {
		t.Fatalf("expected 0 pre-wake candidates on dedup, got %d", len(c2))
	}

	// Update and Delete.
	newPrompt := "updated check"
	updated, err := db.UpdateSchedule(ctx, ns, created.ID, SchedulePatch{Prompt: &newPrompt})
	if err != nil || updated.Prompt != newPrompt {
		t.Fatalf("UpdateSchedule: %v, prompt=%q", err, updated.Prompt)
	}
	list, err := db.ListSchedules(ctx, ns)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListSchedules: len=%d err=%v", len(list), err)
	}
	if err := db.DeleteSchedule(ctx, ns, created.ID); err != nil {
		t.Fatalf("DeleteSchedule: %v", err)
	}
}

func TestScheduleConcurrencyPoliciesAndDeadlinePostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ns, agentID, _ := setupScheduleTestPrereqs(t, db, userID)
	ctx := t.Context()

	past := time.Now().UTC().Add(-2 * time.Minute)
	deadline := 30
	sDeadline, err := db.CreateSchedule(ctx, Schedule{
		ID:                      "sched-deadline",
		Namespace:               ns,
		UserID:                  &userID,
		Name:                    "missed",
		CronExpr:                "*/5 * * * *",
		Timezone:                "UTC",
		AgentID:                 agentID,
		Prompt:                  "missed",
		ConcurrencyPolicy:       ConcurrencyAllow,
		StartingDeadlineSeconds: &deadline,
		PreWakeSeconds:          0,
		NextRunAt:               past,
	})
	if err != nil {
		t.Fatalf("CreateSchedule deadline: %v", err)
	}
	res, err := db.ClaimDueTriggerSchedules(ctx, time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("ClaimDueTriggerSchedules deadline: %v", err)
	}
	if len(res) != 1 || !res[0].Skipped || res[0].SkipReason != "starting_deadline_exceeded" {
		t.Fatalf("expected starting_deadline_exceeded skip, got %+v", res)
	}
	_ = db.DeleteSchedule(ctx, ns, sDeadline.ID)

	// Test Forbid -> Replace -> Allow.
	sForbid, err := db.CreateSchedule(ctx, Schedule{
		ID:                "sched-forbid",
		Namespace:         ns,
		UserID:            &userID,
		Name:              "forbid",
		CronExpr:          "*/5 * * * *",
		Timezone:          "UTC",
		AgentID:           agentID,
		Prompt:            "forbid",
		ConcurrencyPolicy: ConcurrencyForbid,
		PreWakeSeconds:    0,
		NextRunAt:         time.Now().UTC().Add(-10 * time.Second),
	})
	if err != nil {
		t.Fatalf("CreateSchedule forbid: %v", err)
	}
	r1, err := db.ClaimDueTriggerSchedules(ctx, time.Now().UTC(), 10)
	if err != nil || len(r1) != 1 || r1[0].Skipped {
		t.Fatalf("first trigger failed: %+v err=%v", r1, err)
	}

	// Make it due again while first task's execution is still 'scheduled'.
	if _, err := db.Pool.Exec(ctx, `UPDATE agent_schedules SET next_run_at = NOW() - INTERVAL '5 seconds' WHERE id = $1`, sForbid.ID); err != nil {
		t.Fatal(err)
	}
	r2, err := db.ClaimDueTriggerSchedules(ctx, time.Now().UTC(), 10)
	if err != nil || len(r2) != 1 || !r2[0].Skipped || r2[0].SkipReason != "concurrency_forbid" {
		t.Fatalf("expected concurrency_forbid skip, got %+v err=%v", r2, err)
	}

	// Switch to Replace and re-trigger.
	replacePolicy := ConcurrencyReplace
	if _, err := db.UpdateSchedule(ctx, ns, sForbid.ID, SchedulePatch{ConcurrencyPolicy: &replacePolicy}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE agent_schedules SET next_run_at = NOW() - INTERVAL '5 seconds' WHERE id = $1`, sForbid.ID); err != nil {
		t.Fatal(err)
	}
	r3, err := db.ClaimDueTriggerSchedules(ctx, time.Now().UTC(), 10)
	if err != nil || len(r3) != 1 || r3[0].Skipped || len(r3[0].CancelledTaskIDs) != 1 {
		t.Fatalf("expected Replace to cancel 1 task and enqueue new, got %+v err=%v", r3, err)
	}
}

func TestScheduleConcurrentSkipLockedPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ns, agentID, _ := setupScheduleTestPrereqs(t, db, userID)
	ctx := t.Context()

	_, err := db.CreateSchedule(ctx, Schedule{
		ID:                "sched-race",
		Namespace:         ns,
		UserID:            &userID,
		Name:              "race",
		CronExpr:          "*/5 * * * *",
		Timezone:          "UTC",
		AgentID:           agentID,
		Prompt:            "race",
		ConcurrencyPolicy: ConcurrencyAllow,
		PreWakeSeconds:    0,
		NextRunAt:         time.Now().UTC().Add(-5 * time.Second),
	})
	if err != nil {
		t.Fatalf("CreateSchedule: %v", err)
	}

	now := time.Now().UTC()
	var wg sync.WaitGroup
	var mu sync.Mutex
	claimed := 0
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := db.ClaimDueTriggerSchedules(ctx, now, 10)
			if err != nil {
				t.Errorf("ClaimDueTriggerSchedules: %v", err)
				return
			}
			mu.Lock()
			for _, r := range res {
				if !r.Skipped && r.TaskID != "" {
					claimed++
				}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if claimed != 1 {
		t.Fatalf("expected exactly 1 claimed trigger across concurrent replicas, got %d", claimed)
	}
}

func TestResolveScheduleUserIDTxFailClosedPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ns, _, _ := setupScheduleTestPrereqs(t, db, userID)
	ctx := t.Context()

	check := func(preferred *string) (string, error) {
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		return resolveScheduleUserIDTx(ctx, tx, ns, preferred)
	}

	if _, err := check(nil); err == nil {
		t.Fatal("expected error for nil preferred owner")
	}

	// Regular member with tenant_memberships row resolves via membership branch.
	memberID := "member-" + userID
	strangerID := "stranger-" + userID
	adminID := "admin-" + userID
	t.Cleanup(func() {
		cleanCtx := context.WithoutCancel(ctx)
		_, _ = db.Pool.Exec(cleanCtx, `DELETE FROM users WHERE id = ANY($1)`, []string{memberID, strangerID, adminID})
	})

	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO users(id, email, display_name, role, namespace, disabled)
		VALUES($1, $2, 'Member', 'user', $3, false)
	`, memberID, memberID+"@example.com", ns); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO tenant_memberships(namespace, user_id, role)
		VALUES($1, $2, 'member')
	`, ns, memberID); err != nil {
		t.Fatal(err)
	}
	if got, err := check(&memberID); err != nil || got != memberID {
		t.Fatalf("expected active non-admin member %q, got %q err=%v", memberID, got, err)
	}

	// Non-member fails closed.
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO users(id, email, display_name, role, namespace, disabled)
		VALUES($1, $2, 'Stranger', 'user', $3, false)
	`, strangerID, strangerID+"@example.com", ns); err != nil {
		t.Fatal(err)
	}
	if _, err := check(&strangerID); err == nil {
		t.Fatal("expected error for user without tenant_memberships row")
	}

	// Platform admin succeeds without tenant_memberships row.
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO users(id, email, display_name, role, namespace, disabled)
		VALUES($1, $2, 'Admin', 'admin', NULL, false)
	`, adminID, adminID+"@example.com"); err != nil {
		t.Fatal(err)
	}
	if got, err := check(&adminID); err != nil || got != adminID {
		t.Fatalf("expected platform admin %q to resolve, got %q err=%v", adminID, got, err)
	}

	// Disabled regular member fails closed.
	if _, err := db.Pool.Exec(ctx, `UPDATE users SET disabled = true WHERE id = $1`, memberID); err != nil {
		t.Fatal(err)
	}
	if _, err := check(&memberID); err == nil {
		t.Fatal("expected error for disabled member")
	}
}
