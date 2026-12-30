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

func seedTestNamespace(t *testing.T, db *Postgres) string {
	t.Helper()
	ctx := t.Context()
	ns := fmt.Sprintf("ns-agent-test-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name) VALUES($1) ON CONFLICT DO NOTHING`, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name=$1`, ns)
	})
	return ns
}

func TestAgentCRUDPostgres(t *testing.T) {
	db, _ := newTasksTestDatabase(t)
	ctx := t.Context()
	ns := seedTestNamespace(t, db)

	agentID := fmt.Sprintf("agent_crud_%d", time.Now().UnixNano())
	harnessID := testHarnessCodex

	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "CRUD Agent",
		Description:    "CRUD validation agent",
		HarnessID:      &harnessID,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
		ModelName:      "gpt-5",
		Identity:       "Focus on backend reliability.",
	}); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agents WHERE id=$1", agentID)
	})

	created, err := db.GetAgent(ctx, agentID)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	if created.Identity != "Focus on backend reliability." {
		t.Fatalf("Identity = %q, want %q", created.Identity, "Focus on backend reliability.")
	}

	// Oversized identity and soul rejected on create.
	oversized := strings.Repeat("x", MaxAgentIdentityBytes+1)
	if err := db.CreateAgent(ctx, &Agent{
		ID:        agentID + "_bad_len",
		Name:      "Bad Len",
		HarnessID: &harnessID,
		Enabled:   true,
		ModelName: "gpt-5",
		Identity:  oversized,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on oversized identity create, got %v", err)
	}

	oversizedSoul := strings.Repeat("s", MaxAgentSoulBytes+1)
	if err := db.CreateAgent(ctx, &Agent{
		ID:           agentID + "_bad_soul",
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
		ID:        agentID,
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
	updated, err := db.UpdateAgent(ctx, agentID, AgentUpdate{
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
	if _, err := db.UpdateAgent(ctx, agentID, AgentUpdate{Identity: &oversized}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on oversized identity update, got %v", err)
	}
	if _, err := db.UpdateAgent(ctx, agentID, AgentUpdate{SystemPrompt: &oversizedSoul}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput on oversized soul update, got %v", err)
	}
}

func assertHardDeleteUnreferencedAgent(t *testing.T, db *Postgres, ns, userID string) {
	t.Helper()
	ctx := t.Context()
	harnessID := testHarnessCodex
	unreferencedID := fmt.Sprintf("agent_unref_%d", time.Now().UnixNano())
	if err := db.CreateAgent(ctx, &Agent{
		ID:             unreferencedID,
		Name:           "Unreferenced Agent",
		Description:    "Will be hard-deleted",
		HarnessID:      &harnessID,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
		ModelName:      "gpt-5",
	}); err != nil {
		t.Fatalf("CreateAgent(unreferenced): %v", err)
	}

	unrefSchedID := fmt.Sprintf("sched_unref_%d", time.Now().UnixNano())
	unrefThreadID := fmt.Sprintf("thread_unref_%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO threads(id, namespace, user_id, agent_id, workspace_name, title, status)
		VALUES ($1, $2, $3, $4, 'ws-unref', 'Unref Thread', 'active')
	`, unrefThreadID, ns, userID, unreferencedID); err != nil {
		t.Fatalf("insert unreferenced thread: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO agent_schedules(id, namespace, user_id, name, cron_expr, agent_id, thread_id, prompt, next_run_at)
		VALUES ($1, $2, $3, $4, '0 * * * *', $5, $6, 'run check', NOW() + interval '1 hour')
	`, unrefSchedID, ns, userID, unrefSchedID, unreferencedID, unrefThreadID); err != nil {
		t.Fatalf("insert unreferenced schedule: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agent_schedules WHERE id=$1", unrefSchedID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM threads WHERE id=$1", unrefThreadID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agents WHERE id=$1", unreferencedID)
	})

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

	if _, err := db.DeleteAgentWithResult(ctx, unreferencedID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
}

func assertSoftDisableReferencedAgent(t *testing.T, db *Postgres, ns, userID string) {
	t.Helper()
	ctx := t.Context()
	harnessID := testHarnessCodex
	referencedID := fmt.Sprintf("agent_ref_%d", time.Now().UnixNano())
	if err := db.CreateAgent(ctx, &Agent{
		ID:             referencedID,
		Name:           "Referenced Agent",
		HarnessID:      &harnessID,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
		ModelName:      "gpt-5",
	}); err != nil {
		t.Fatalf("CreateAgent(referenced): %v", err)
	}

	taskID := fmt.Sprintf("task_ref_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_ref_%d", time.Now().UnixNano())
	_, _, err := db.CreateTask(ctx, &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      ns,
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
	if err != nil || !stillEnabled.Enabled {
		t.Fatalf("expected agent to remain enabled after ErrAgentHasActiveTasks, got %+v err=%v", stillEnabled, err)
	}

	if _, err := db.Pool.Exec(ctx, `UPDATE tasks SET status = 'succeeded', updated_at = NOW() WHERE id = $1`, taskID); err != nil {
		t.Fatalf("mark task succeeded: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO threads(id, namespace, user_id, agent_id, workspace_name, title, status, warm_sandbox_name, warm_state)
		VALUES ($1, $2, $3, $4, 'ws-ref', 'Ref Thread', 'active', 'sbx-warm-ref', 'idle_warm')
	`, refThreadID, ns, userID, referencedID); err != nil {
		t.Fatalf("insert referenced thread: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO agent_schedules(id, namespace, user_id, name, cron_expr, agent_id, thread_id, prompt, suspended, next_run_at)
		VALUES ($1, $2, $3, $4, '0 * * * *', $5, $6, 'run ref check', false, NOW() + interval '1 hour')
	`, refSchedID, ns, userID, refSchedID, referencedID, refThreadID); err != nil {
		t.Fatalf("insert referenced schedule: %v", err)
	}

	refRes, err := db.DeleteAgentWithResult(ctx, referencedID)
	if err != nil {
		t.Fatalf("DeleteAgentWithResult(referenced): %v", err)
	}
	if refRes.Status != "disabled" || refRes.Reason != "has_history" || refRes.SuspendedSchedules != 1 {
		t.Fatalf("unexpected soft-disable result: %+v", refRes)
	}
	if len(refRes.WarmSandboxes) != 1 || refRes.WarmSandboxes[0].Namespace != ns || refRes.WarmSandboxes[0].Name != "sbx-warm-ref" {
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
	if err != nil || got.Enabled {
		t.Fatalf("expected referenced agent to be soft-disabled, got %+v err=%v", got, err)
	}
}

func TestAgentDeleteSemanticsPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ns := seedTestNamespace(t, db)
	assertHardDeleteUnreferencedAgent(t, db, ns, userID)
	assertSoftDisableReferencedAgent(t, db, ns, userID)
}
