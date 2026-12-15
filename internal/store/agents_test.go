package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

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
	}); err != nil {
		t.Fatalf("CreateAgent(unreferenced): %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agents WHERE id=$1", unreferencedID)
	})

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

	// UpdateAgent patches fields and preserves untouched ones.
	newName := "Updated Agent"
	newSteps := 50
	updated, err := db.UpdateAgent(ctx, unreferencedID, AgentUpdate{
		Name:     &newName,
		MaxSteps: &newSteps,
	})
	if err != nil {
		t.Fatalf("UpdateAgent: %v", err)
	}
	if updated.Name != newName || updated.MaxSteps != newSteps || !updated.Enabled {
		t.Fatalf("unexpected updated agent: %+v", updated)
	}

	// DeleteAgent on unreferenced agent hard-deletes it.
	if err := db.DeleteAgent(ctx, unreferencedID); err != nil {
		t.Fatalf("DeleteAgent(unreferenced): %v", err)
	}
	if _, err := db.GetAgent(ctx, unreferencedID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after hard delete, got %v", err)
	}

	// Deleting missing agent returns ErrNotFound.
	if err := db.DeleteAgent(ctx, unreferencedID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}

	// Create referenced agent + task, then DeleteAgent soft-disables it.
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
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM tasks WHERE id=$1", taskID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agents WHERE id=$1", referencedID)
	})

	if err := db.DeleteAgent(ctx, referencedID); err != nil {
		t.Fatalf("DeleteAgent(referenced): %v", err)
	}
	got, err := db.GetAgent(ctx, referencedID)
	if err != nil {
		t.Fatalf("GetAgent after soft-disable: %v", err)
	}
	if got.Enabled {
		t.Fatalf("expected referenced agent to be soft-disabled (enabled=false), got enabled=true")
	}
}
