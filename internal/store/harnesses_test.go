package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestHarnessMigrationAndStorePostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	harnesses, err := db.ListHarnesses(ctx)
	if err != nil {
		t.Fatalf("ListHarnesses: %v", err)
	}
	seen := make(map[string]Harness, len(harnesses))
	for _, h := range harnesses {
		seen[h.ID] = h
	}
	for _, required := range []string{"codex", "claude-code", "opencode", "hermes", "shell"} {
		h, ok := seen[required]
		if !ok {
			t.Fatalf("expected seeded builtin harness %q", required)
		}
		if !h.Builtin || !h.Enabled {
			t.Fatalf("expected seeded builtin %q to be builtin=true enabled=true, got %+v", required, h)
		}
	}

	opencode, err := db.GetHarness(ctx, "opencode")
	if err != nil {
		t.Fatalf("GetHarness(opencode): %v", err)
	}
	if opencode.Image != "buddy-sandboxes-opencode:local" || !opencode.RequiresWorkspace {
		t.Fatalf("unexpected opencode harness: %+v", opencode)
	}

	// Restore opencode after test mutations.
	origImage := opencode.Image
	origEnabled := opencode.Enabled
	t.Cleanup(func() {
		_, _ = db.UpdateHarness(context.WithoutCancel(ctx), userID, "opencode", HarnessUpdate{
			Image:   &origImage,
			Enabled: &origEnabled,
		})
	})

	// Builtin harness rejects entrypoint/provider/requiresWorkspace/allowlist mutations.
	badEntry := "/bin/sh"
	if _, err := db.UpdateHarness(ctx, userID, "opencode", HarnessUpdate{Entrypoint: &badEntry}); !errors.Is(err, ErrBuiltinHarnessImmutable) {
		t.Fatalf("expected ErrBuiltinHarnessImmutable for entrypoint update, got %v", err)
	}
	badProvider := "openai"
	if _, err := db.UpdateHarness(ctx, userID, "opencode", HarnessUpdate{Provider: &badProvider}); !errors.Is(err, ErrBuiltinHarnessImmutable) {
		t.Fatalf("expected ErrBuiltinHarnessImmutable for provider update, got %v", err)
	}

	// Builtin harness allows image + enabled updates and records audit event.
	newImage := "ghcr.io/hoangndst/buddy-sandboxes-opencode:v1.2.3"
	disabled := false
	updated, err := db.UpdateHarness(ctx, userID, "opencode", HarnessUpdate{
		Image:   &newImage,
		Enabled: &disabled,
	})
	if err != nil {
		t.Fatalf("UpdateHarness(opencode): %v", err)
	}
	if updated.Image != newImage || updated.Enabled {
		t.Fatalf("unexpected updated harness: %+v", updated)
	}

	var auditCount int
	if err := db.Pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM audit_events
		WHERE actor_user_id = $1 AND action = 'update_harness' AND target = 'opencode' AND succeeded = true
	`, userID).Scan(&auditCount); err != nil {
		t.Fatalf("query audit_events: %v", err)
	}
	if auditCount == 0 {
		t.Fatal("expected audit_events row for update_harness")
	}

	// Verify relaxed agent_profiles_harness_type_check accepts opencode, hermes, shell and persists harness_id.
	for _, ht := range []string{"opencode", "hermes", "shell"} {
		profID := fmt.Sprintf("prof-%s-%d", ht, time.Now().UnixNano())
		hid := ht
		if err := db.CreateAgentProfile(ctx, &AgentProfile{
			ID:          profID,
			Name:        "Test " + ht,
			HarnessType: ht,
			HarnessID:   &hid,
			ModelName:   "gpt-4o",
		}); err != nil {
			t.Fatalf("CreateAgentProfile(%s): %v", ht, err)
		}
		gotProf, err := db.GetAgentProfile(ctx, profID)
		if err != nil {
			t.Fatalf("GetAgentProfile(%s): %v", profID, err)
		}
		if gotProf.HarnessID == nil || *gotProf.HarnessID != hid {
			t.Fatalf("expected HarnessID=%q, got %v", hid, gotProf.HarnessID)
		}
		t.Cleanup(func() {
			_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agent_profiles WHERE id=$1", profID)
		})
	}

	// Verify RecordExecutionHarness snapshots resolved harness ID and image.
	taskID := fmt.Sprintf("task-harness-%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec-harness-%d", time.Now().UnixNano())
	_, _, err = db.CreateTask(ctx, &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  "ws-harness-test",
		Prompt:         "test snapshot",
		IdempotencyKey: fmt.Sprintf("idem-%d", time.Now().UnixNano()),
		MaxAttempts:    1,
	}, execID)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM tasks WHERE id=$1", taskID)
	})

	if err := db.RecordExecutionHarness(ctx, execID, "opencode", newImage); err != nil {
		t.Fatalf("RecordExecutionHarness: %v", err)
	}
	exec, err := db.GetExecution(ctx, execID)
	if err != nil {
		t.Fatalf("GetExecution: %v", err)
	}
	if exec.ResolvedHarnessID == nil || *exec.ResolvedHarnessID != "opencode" {
		t.Fatalf("expected ResolvedHarnessID=opencode, got %v", exec.ResolvedHarnessID)
	}
	if exec.ResolvedHarnessImage == nil || *exec.ResolvedHarnessImage != newImage {
		t.Fatalf("expected ResolvedHarnessImage=%q, got %v", newImage, exec.ResolvedHarnessImage)
	}
}
