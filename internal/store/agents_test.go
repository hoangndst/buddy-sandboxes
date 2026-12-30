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
