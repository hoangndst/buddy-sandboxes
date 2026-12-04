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

func TestPostgresCustomHarnessCreateUpdateDelete(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	id := fmt.Sprintf("harness-test-%d", time.Now().UnixNano())
	created, err := db.CreateHarness(ctx, userID, Harness{
		ID:                id,
		Name:              "my-custom-agent",
		Image:             "ghcr.io/buddy-org/agent@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Entrypoint:        "/etc/buddy/agent/run.sh",
		Provider:          "openai",
		RequiresWorkspace: true,
		ModelAllowlist:    []string{"gpt-5"},
		AllowedNamespaces: []string{"team-a"},
		Enabled:           true,
	})
	if err != nil {
		t.Fatalf("CreateHarness failed: %v", err)
	}
	if created.ID != id || created.Builtin || len(created.AllowedNamespaces) != 1 || created.AllowedNamespaces[0] != "team-a" {
		t.Fatalf("unexpected created harness: %+v", created)
	}

	// Duplicate ID returns ErrConflict.
	if _, err := db.CreateHarness(ctx, userID, Harness{
		ID:         id,
		Name:       "dup",
		Image:      created.Image,
		Entrypoint: created.Entrypoint,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate CreateHarness err = %v, want ErrConflict", err)
	}

	// Immutable fields (image, entrypoint, provider) cannot be patched on custom harnesses.
	newImg := "ghcr.io/buddy-org/other@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if _, err := db.UpdateHarness(ctx, userID, id, HarnessUpdate{Image: &newImg}); !errors.Is(err, ErrCustomHarnessImmutable) {
		t.Fatalf("UpdateHarness image on custom err = %v, want ErrCustomHarnessImmutable", err)
	}

	// AllowedNamespaces and Enabled can be patched.
	disabled := false
	updated, err := db.UpdateHarness(ctx, userID, id, HarnessUpdate{
		Enabled:              &disabled,
		HasAllowedNamespaces: true,
		AllowedNamespaces:    []string{"team-a", "team-b"},
	})
	if err != nil {
		t.Fatalf("UpdateHarness failed: %v", err)
	}
	if updated.Enabled || len(updated.AllowedNamespaces) != 2 {
		t.Fatalf("unexpected updated harness: %+v", updated)
	}

	// Deleting a builtin harness is forbidden.
	if err := db.DeleteHarness(ctx, userID, "codex"); !errors.Is(err, ErrBuiltinHarnessDeleteForbidden) {
		t.Fatalf("DeleteHarness builtin err = %v, want ErrBuiltinHarnessDeleteForbidden", err)
	}

	// Referencing harness in an active execution blocks deletion with ErrHarnessInUse / ErrConflict.
	taskID := fmt.Sprintf("task-h-%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec-h-%d", time.Now().UnixNano())
	if _, _, err := db.CreateTask(ctx, &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "team-a",
		WorkspaceName:  "ws-1",
		Prompt:         "hi",
		IdempotencyKey: taskID,
		MaxAttempts:    1,
	}, execID); err != nil {
		t.Fatalf("CreateTask failed: %v", err)
	}
	if err := db.RecordExecutionHarness(ctx, execID, id, created.Image); err != nil {
		t.Fatalf("RecordExecutionHarness failed: %v", err)
	}
	if err := db.DeleteHarness(ctx, userID, id); !errors.Is(err, ErrHarnessInUse) || !errors.Is(err, ErrConflict) {
		t.Fatalf("DeleteHarness with active execution err = %v, want ErrHarnessInUse", err)
	}

	// Completing the execution allows deletion.
	exitZero := 0
	if _, err := db.CompleteExecution(ctx, execID, ExecutionResult{Status: "succeeded", ExitCode: &exitZero}, ""); err != nil {
		t.Fatalf("CompleteExecution failed: %v", err)
	}
	if err := db.DeleteHarness(ctx, userID, id); err != nil {
		t.Fatalf("DeleteHarness after completion failed: %v", err)
	}
	if _, err := db.GetHarness(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetHarness after delete err = %v, want ErrNotFound", err)
	}
}
