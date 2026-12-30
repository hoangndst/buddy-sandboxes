package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestValidateAgentIdentity(t *testing.T) {
	if err := validateAgentIdentity(""); err != nil {
		t.Fatalf("empty identity should be valid, got %v", err)
	}
	if err := validateAgentIdentity(strings.Repeat("a", MaxAgentIdentityBytes)); err != nil {
		t.Fatalf("max-length identity should be valid, got %v", err)
	}
	if err := validateAgentIdentity(strings.Repeat("a", MaxAgentIdentityBytes+1)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for oversized identity, got %v", err)
	}
	if err := validateAgentIdentity(string([]byte{0xff, 0xfe})); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid UTF-8 identity, got %v", err)
	}
}

func TestValidateAgentSoul(t *testing.T) {
	if err := validateAgentSoul(""); err != nil {
		t.Fatalf("empty soul should be valid, got %v", err)
	}
	if err := validateAgentSoul(strings.Repeat("a", MaxAgentSoulBytes)); err != nil {
		t.Fatalf("max-length soul should be valid, got %v", err)
	}
	if err := validateAgentSoul(strings.Repeat("a", MaxAgentSoulBytes+1)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for oversized soul, got %v", err)
	}
	if err := validateAgentSoul(string([]byte{0xff, 0xfe})); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid UTF-8 soul, got %v", err)
	}
}

func TestAgentCRUDAndDeleteSemanticsPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	unreferencedID := fmt.Sprintf("agent_unref_%d", time.Now().UnixNano())
	referencedID := fmt.Sprintf("agent_ref_%d", time.Now().UnixNano())
	harnessID := testHarnessCodex

	if err := db.CreateAgent(ctx, &Agent{
		ID:             unreferencedID,
		Name:           "Unreferenced Agent",
		Description:    "Will be hard-deleted",
		HarnessID:      &harnessID,
		OwnerKind:      "namespace",
		OwnerNamespace: "team-alpha",
		Enabled:        true,
		ModelName:      "gpt-5",
		Identity:       "Focus on backend reliability.",
	}); err != nil {
		t.Fatalf("CreateAgent(unreferenced): %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agents WHERE id=$1", unreferencedID)
	})

	created, err := db.GetAgent(ctx, unreferencedID)
	if err != nil {
		t.Fatalf("GetAgent(unreferenced): %v", err)
	}
	if created.Identity != "Focus on backend reliability." {
		t.Fatalf("Identity = %q, want %q", created.Identity, "Focus on backend reliability.")
	}

	// Oversized or invalid UTF-8 identity rejected on create.
	oversized := strings.Repeat("x", MaxAgentIdentityBytes+1)
	if err := db.CreateAgent(ctx, &Agent{
		ID:        unreferencedID + "_bad_len",
		Name:      "Bad Len",
		HarnessID: &harnessID,
		Enabled:   true,
		ModelName: "gpt-5",
		Identity:  oversized,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on oversized identity create, got %v", err)
	}

	// Oversized systemPrompt (soul) rejected on create.
	oversizedSoul := strings.Repeat("s", MaxAgentSoulBytes+1)
	if err := db.CreateAgent(ctx, &Agent{
		ID:           unreferencedID + "_bad_soul",
		Name:         "Bad Soul",
		HarnessID:    &harnessID,
		Enabled:      true,
		ModelName:    "gpt-5",
		SystemPrompt: oversizedSoul,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on oversized soul create, got %v", err)
	}

	// Duplicate ID returns ErrConflict.
	if err := db.CreateAgent(ctx, &Agent{
		ID:        unreferencedID,
		Name:      "Duplicate",
		HarnessID: &harnessID,
		Enabled:   true,
		ModelName: "gpt-5",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate create, got %v", err)
	}

	// UpdateAgent patches fields including Identity and preserves untouched ones.
	newName := "Updated Agent"
	newSteps := 50
	newIdentity := "Prioritize minimal, tested changes."
	updated, err := db.UpdateAgent(ctx, unreferencedID, AgentUpdate{
		Name:     &newName,
		MaxSteps: &newSteps,
		Identity: &newIdentity,
	})
	if err != nil {
		t.Fatalf("UpdateAgent: %v", err)
	}
	if updated.Name != newName || updated.MaxSteps != newSteps || updated.Identity != newIdentity || !updated.Enabled {
		t.Fatalf("unexpected updated agent: %+v", updated)
	}
	if _, err := db.UpdateAgent(ctx, unreferencedID, AgentUpdate{Identity: &oversized}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on oversized identity update, got %v", err)
	}
	if _, err := db.UpdateAgent(ctx, unreferencedID, AgentUpdate{SystemPrompt: &oversizedSoul}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on oversized soul update, got %v", err)
	}

	// Attach a schedule and thread to the unreferenced agent to verify FK cascades/set-null on hard delete.
	unrefSchedID := fmt.Sprintf("sched_unref_%d", time.Now().UnixNano())
	unrefThreadID := fmt.Sprintf("thread_unref_%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO threads(id, namespace, user_id, agent_id, workspace_name, title, status)
		VALUES ($1, 'team-alpha', $2, $3, 'ws-unref', 'Unref Thread', 'active')
	`, unrefThreadID, userID, unreferencedID); err != nil {
		t.Fatalf("insert unreferenced thread: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO agent_schedules(id, namespace, user_id, name, cron_expr, agent_id, thread_id, prompt, next_run_at)
		VALUES ($1, 'team-alpha', $2, $3, '0 * * * *', $4, $5, 'run check', NOW() + interval '1 hour')
	`, unrefSchedID, userID, unrefSchedID, unreferencedID, unrefThreadID); err != nil {
		t.Fatalf("insert unreferenced schedule: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agent_schedules WHERE id=$1", unrefSchedID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM threads WHERE id=$1", unrefThreadID)
	})

	// DeleteAgentWithResult on unreferenced agent hard-deletes it and handles FKs.
	delRes, err := db.DeleteAgentWithResult(ctx, unreferencedID)
	if err != nil {
		t.Fatalf("DeleteAgentWithResult(unreferenced): %v", err)
	}
	if delRes.Status != "deleted" {
		t.Fatalf("expected Status=deleted, got %+v", delRes)
	}
	if _, err := db.GetAgent(ctx, unreferencedID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after hard delete, got %v", err)
	}
	var schedCount int
	if err := db.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM agent_schedules WHERE id = $1`, unrefSchedID).Scan(&schedCount); err != nil {
		t.Fatalf("count unreferenced schedules: %v", err)
	}
	if schedCount != 0 {
		t.Fatalf("expected schedule to be cascade-deleted, got count=%d", schedCount)
	}
	var unrefThreadAgentID *string
	if err := db.Pool.QueryRow(ctx, `SELECT agent_id FROM threads WHERE id = $1`, unrefThreadID).Scan(&unrefThreadAgentID); err != nil {
		t.Fatalf("query unreferenced thread: %v", err)
	}
	if unrefThreadAgentID != nil {
		t.Fatalf("expected thread agent_id to be NULL after hard delete, got %q", *unrefThreadAgentID)
	}

	// Deleting missing agent returns ErrNotFound.
	if _, err := db.DeleteAgentWithResult(ctx, unreferencedID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}

	// Create referenced agent + active (pending) task -> ErrAgentHasActiveTasks.
	if err := db.CreateAgent(ctx, &Agent{
		ID:             referencedID,
		Name:           "Referenced Agent",
		HarnessID:      &harnessID,
		OwnerKind:      "namespace",
		OwnerNamespace: "team-alpha",
		Enabled:        true,
		ModelName:      "gpt-5",
	}); err != nil {
		t.Fatalf("CreateAgent(referenced): %v", err)
	}
	taskID := fmt.Sprintf("task_ref_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_ref_%d", time.Now().UnixNano())
	_, _, err = db.CreateTask(ctx, &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "team-alpha",
		AgentID:        &referencedID,
		WorkspaceName:  "ws-ref",
		Prompt:         "referenced task",
		IdempotencyKey: fmt.Sprintf("idemp_ref_%d", time.Now().UnixNano()),
	}, execID)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	refSchedID := fmt.Sprintf("sched_ref_%d", time.Now().UnixNano())
	refThreadID := fmt.Sprintf("thread_ref_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agent_schedules WHERE id=$1", refSchedID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM threads WHERE id=$1", refThreadID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM tasks WHERE id=$1", taskID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agents WHERE id=$1", referencedID)
	})

	if _, err := db.DeleteAgentWithResult(ctx, referencedID); !errors.Is(err, ErrAgentHasActiveTasks) {
		t.Fatalf("expected ErrAgentHasActiveTasks for pending task, got %v", err)
	}
	stillEnabled, err := db.GetAgent(ctx, referencedID)
	if err != nil {
		t.Fatalf("GetAgent after active-task conflict: %v", err)
	}
	if !stillEnabled.Enabled {
		t.Fatalf("expected agent to remain enabled after ErrAgentHasActiveTasks")
	}

	// Move task to terminal status, attach active schedule and warm thread sandbox, then soft-disable.
	if _, err := db.Pool.Exec(ctx, `UPDATE tasks SET status = 'succeeded', updated_at = NOW() WHERE id = $1`, taskID); err != nil {
		t.Fatalf("mark task succeeded: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO threads(id, namespace, user_id, agent_id, workspace_name, title, status, warm_sandbox_name, warm_state)
		VALUES ($1, 'team-alpha', $2, $3, 'ws-ref', 'Ref Thread', 'active', 'sbx-warm-ref', 'idle_warm')
	`, refThreadID, userID, referencedID); err != nil {
		t.Fatalf("insert referenced thread: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO agent_schedules(id, namespace, user_id, name, cron_expr, agent_id, thread_id, prompt, suspended, next_run_at)
		VALUES ($1, 'team-alpha', $2, $3, '0 * * * *', $4, $5, 'run ref check', false, NOW() + interval '1 hour')
	`, refSchedID, userID, refSchedID, referencedID, refThreadID); err != nil {
		t.Fatalf("insert referenced schedule: %v", err)
	}

	refRes, err := db.DeleteAgentWithResult(ctx, referencedID)
	if err != nil {
		t.Fatalf("DeleteAgentWithResult(referenced): %v", err)
	}
	if refRes.Status != "disabled" || refRes.Reason != "has_history" {
		t.Fatalf("expected disabled/has_history, got %+v", refRes)
	}
	if refRes.SuspendedSchedules != 1 {
		t.Fatalf("expected SuspendedSchedules=1, got %d", refRes.SuspendedSchedules)
	}
	if len(refRes.WarmSandboxes) != 1 || refRes.WarmSandboxes[0].Namespace != "team-alpha" || refRes.WarmSandboxes[0].Name != "sbx-warm-ref" {
		t.Fatalf("unexpected WarmSandboxes: %+v", refRes.WarmSandboxes)
	}

	var suspended bool
	if err := db.Pool.QueryRow(ctx, `SELECT suspended FROM agent_schedules WHERE id = $1`, refSchedID).Scan(&suspended); err != nil {
		t.Fatalf("query schedule suspended: %v", err)
	}
	if !suspended {
		t.Fatalf("expected schedule to be suspended after soft-disable")
	}

	var warmSandboxName, warmState string
	if err := db.Pool.QueryRow(ctx, `SELECT warm_sandbox_name, warm_state FROM threads WHERE id = $1`, refThreadID).Scan(&warmSandboxName, &warmState); err != nil {
		t.Fatalf("query thread warm state: %v", err)
	}
	if warmSandboxName != "" || warmState != "none" {
		t.Fatalf("expected thread warm sandbox cleared and state=none, got name=%q state=%q", warmSandboxName, warmState)
	}

	got, err := db.GetAgent(ctx, referencedID)
	if err != nil {
		t.Fatalf("GetAgent after soft-disable: %v", err)
	}
	if got.Enabled {
		t.Fatalf("expected referenced agent to be soft-disabled (enabled=false), got enabled=true")
	}
}
