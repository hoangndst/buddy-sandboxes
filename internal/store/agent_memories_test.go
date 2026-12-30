package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestValidateAgentMemoryKindAndSlots(t *testing.T) {
	validKinds := []string{
		AgentMemoryKindUser,
		AgentMemoryKindConvention,
		AgentMemoryKindToolNote,
		AgentMemoryKindFact,
		AgentMemoryKindPreference,
		AgentMemoryKindTopic,
	}
	for _, k := range validKinds {
		if err := ValidateAgentMemoryKind(k); err != nil {
			t.Fatalf("ValidateAgentMemoryKind(%q) unexpected error: %v", k, err)
		}
	}
	if err := ValidateAgentMemoryKind("unknown"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for unknown kind, got %v", err)
	}
	if err := validateAgentMemoryKindAndPinned(AgentMemoryKindTopic, true); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for pinned topic, got %v", err)
	}
	if err := validateAgentMemoryKindAndPinned(AgentMemoryKindTopic, false); err != nil {
		t.Fatalf("unpinned topic should be valid, got %v", err)
	}
	if MaxAgentMemoryTotalPinnedBytes != 8192 {
		t.Fatalf("MaxAgentMemoryTotalPinnedBytes = %d, want 8192", MaxAgentMemoryTotalPinnedBytes)
	}
	if MaxAgentMemoryPinnedSlotBytes != 2048 {
		t.Fatalf("MaxAgentMemoryPinnedSlotBytes = %d, want 2048", MaxAgentMemoryPinnedSlotBytes)
	}
	if agentMemoryPinnedSlot(AgentMemoryKindFact) != agentMemoryPinnedSlot(AgentMemoryKindPreference) {
		t.Fatalf("fact and preference must share the same pinned slot")
	}
	if agentMemoryPinnedSlot(AgentMemoryKindUser) == agentMemoryPinnedSlot(AgentMemoryKindConvention) {
		t.Fatalf("user and convention must use separate pinned slots")
	}
	if agentMemoryPinnedSlot(AgentMemoryKindToolNote) == agentMemoryPinnedSlot(AgentMemoryKindUser) {
		t.Fatalf("tool_note and user must use separate pinned slots")
	}
}

func TestTruncateUTF8Bytes(t *testing.T) {
	// 3-byte UTF-8 rune repeated 50 times (150 bytes total).
	s := strings.Repeat("中", 50)
	truncated := truncateUTF8Bytes(s, 128)
	if len(truncated) > 128 {
		t.Fatalf("expected truncated length <= 128, got %d", len(truncated))
	}
	if !utf8.ValidString(truncated) {
		t.Fatalf("expected valid UTF-8 after truncation, got %q", truncated)
	}
	if len(truncated) != 126 {
		t.Fatalf("expected 126 bytes (42 3-byte runes), got %d", len(truncated))
	}
}

func TestAgentMemoryLockKeyUTF8SafeAndCollisionFree(t *testing.T) {
	k1 := agentMemoryLockKey("a|b", "c", "")
	k2 := agentMemoryLockKey("a", "b|c", "")
	if k1 == k2 {
		t.Fatalf("expected distinct lock keys, both got %q", k1)
	}
	if strings.ContainsRune(k1, '\x00') || strings.ContainsRune(k2, '\x00') {
		t.Fatalf("lock key must not contain NUL bytes: %q, %q", k1, k2)
	}
	if !utf8.ValidString(k1) || !utf8.ValidString(k2) {
		t.Fatalf("lock key must be valid UTF-8: %q, %q", k1, k2)
	}
}

func TestPostgresAgentMemoriesTenantIsolationAndScratchConcurrency(t *testing.T) {
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN not set")
	}

	ctx := context.Background()
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer db.Close()

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	agentID := "agent-mem-iso-test"
	_ = db.CreateAgent(ctx, &Agent{
		ID:          agentID,
		Name:        "Mem Iso Test",
		HarnessType: "shell",
		ModelName:   "none",
		OwnerKind:   "platform",
		Enabled:     true,
	})
	defer func() {
		_, _ = db.Pool.Exec(ctx, "DELETE FROM agent_memories WHERE agent_id = $1", agentID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM agents WHERE id = $1", agentID)
	}()

	// Persist multibyte content > 4096 bytes in namespace team-a.
	longUTF8 := strings.Repeat("あ", 1500) // 4500 bytes
	err = db.UpsertAgentMemories(ctx, agentID, "team-a", "", "task-a", "exec-a", []AgentMemoryInput{
		{Key: "secret-note", Content: longUTF8},
	})
	if err != nil {
		t.Fatalf("UpsertAgentMemories team-a: %v", err)
	}

	// team-b must NOT see team-a memories.
	memsB, err := db.ListAgentMemories(ctx, agentID, "team-b", "", 10)
	if err != nil {
		t.Fatalf("ListAgentMemories team-b: %v", err)
	}
	if len(memsB) != 0 {
		t.Fatalf("expected 0 memories for team-b, got %+v", memsB)
	}

	// team-a sees its truncated valid-UTF-8 memory.
	memsA, err := db.ListAgentMemories(ctx, agentID, "team-a", "", 10)
	if err != nil {
		t.Fatalf("ListAgentMemories team-a: %v", err)
	}
	if len(memsA) != 1 || !utf8.ValidString(memsA[0].Content) || len(memsA[0].Content) > MaxAgentMemoryTopicBytes {
		t.Fatalf("unexpected team-a memories: %+v", memsA)
	}

	// Concurrent scratch executions in the same namespace must both be claimable.
	const userID = "usr-scratch-conc"
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users(id, email, display_name, role) VALUES($1, $2, 'Scratch', 'admin') ON CONFLICT (id) DO NOTHING", userID, userID+"@example.com"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	_, _, err = db.CreateTask(ctx, &Task{
		ID: "task-sc-1", UserID: userID, Namespace: "team-a", WorkspaceName: "", Prompt: "p1", IdempotencyKey: "k-sc-1",
	}, "exec-sc-1")
	if err != nil {
		t.Fatalf("CreateTask 1: %v", err)
	}
	_, _, err = db.CreateTask(ctx, &Task{
		ID: "task-sc-2", UserID: userID, Namespace: "team-a", WorkspaceName: "", Prompt: "p2", IdempotencyKey: "k-sc-2",
	}, "exec-sc-2")
	if err != nil {
		t.Fatalf("CreateTask 2: %v", err)
	}
	defer func() {
		_, _ = db.Pool.Exec(ctx, "DELETE FROM executions WHERE id IN ('exec-sc-1', 'exec-sc-2')")
		_, _ = db.Pool.Exec(ctx, "DELETE FROM tasks WHERE id IN ('task-sc-1', 'task-sc-2')")
	}()

	e1, err := db.ClaimNextExecution(ctx, "w-1")
	if err != nil || e1 == nil {
		t.Fatalf("expected first scratch execution claimable, got e1=%v err=%v", e1, err)
	}
	e2, err := db.ClaimNextExecution(ctx, "w-2")
	if err != nil || e2 == nil {
		t.Fatalf("expected second concurrent scratch execution claimable in same namespace, got e2=%v err=%v", e2, err)
	}
}

func TestPostgresAgentMemoryKindsBudgetsAndActors(t *testing.T) {
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN not set")
	}

	ctx := context.Background()
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer db.Close()

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := db.RequireCurrentSchema(ctx); err != nil {
		t.Fatalf("RequireCurrentSchema: %v", err)
	}

	const agentID = "agent-mem-kinds-test"
	const ns = "team-kinds"
	_ = db.CreateAgent(ctx, &Agent{
		ID:          agentID,
		Name:        "Mem Kinds Test",
		HarnessType: "shell",
		ModelName:   "none",
		OwnerKind:   "platform",
		Enabled:     true,
	})
	defer func() {
		_, _ = db.Pool.Exec(ctx, "DELETE FROM agent_memories WHERE agent_id = $1", agentID)
		_, _ = db.Pool.Exec(ctx, "DELETE FROM agents WHERE id = $1", agentID)
	}()

	// DB check constraint rejects pinned topic rows.
	if _, err := db.Pool.Exec(ctx, `
		INSERT INTO agent_memories(id, agent_id, namespace, workspace_name, memory_key, content, kind, pinned, updated_by)
		VALUES('mem-bad-topic', $1, $2, '', 'bad-topic', 'x', 'topic', true, 'user')`,
		agentID, ns,
	); err == nil {
		t.Fatalf("expected CHECK constraint failure for pinned topic")
	}

	// Each of the 4 pinned slots holds 2048 bytes (8192 total across slots).
	slotContent := strings.Repeat("s", 1200)
	if _, err := db.PutAgentMemoryWithKindAndActor(ctx, agentID, ns, "", "u1", slotContent, "", "", "", AgentMemoryKindUser, AgentMemoryUpdatedByUser, true); err != nil {
		t.Fatalf("put user slot: %v", err)
	}
	if _, err := db.PutAgentMemoryWithKindAndActor(ctx, agentID, ns, "", "c1", slotContent, "", "", "", AgentMemoryKindConvention, AgentMemoryUpdatedByAgent, true); err != nil {
		t.Fatalf("put convention slot: %v", err)
	}
	if _, err := db.PutAgentMemoryWithKindAndActor(ctx, agentID, ns, "", "t1", slotContent, "", "", "", AgentMemoryKindToolNote, AgentMemoryUpdatedByAgent, true); err != nil {
		t.Fatalf("put tool_note slot: %v", err)
	}
	if _, err := db.PutAgentMemoryWithKindAndActor(ctx, agentID, ns, "", "f1", slotContent, "", "", "", AgentMemoryKindFact, AgentMemoryUpdatedByAgent, true); err != nil {
		t.Fatalf("put fact slot: %v", err)
	}

	// preference shares slot with fact; 1200 + 1000 > 2048 must fail.
	if _, err := db.PutAgentMemoryWithKindAndActor(ctx, agentID, ns, "", "p1", strings.Repeat("p", 1000), "", "", "", AgentMemoryKindPreference, AgentMemoryUpdatedByAgent, true); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for fact+preference slot overflow, got %v", err)
	}

	// Agent cannot overwrite or delete user-managed entry.
	if _, err := db.PutAgentMemoryWithKindAndActor(ctx, agentID, ns, "", "u1", "agent override", "", "t-1", "e-1", AgentMemoryKindUser, AgentMemoryUpdatedByAgent, true); !errors.Is(err, ErrMemoryUserManaged) {
		t.Fatalf("expected ErrMemoryUserManaged on agent overwrite, got %v", err)
	}
	if err := db.DeleteAgentMemoryByActor(ctx, agentID, ns, "", "u1", AgentMemoryUpdatedByAgent); !errors.Is(err, ErrMemoryUserManaged) {
		t.Fatalf("expected ErrMemoryUserManaged on agent delete, got %v", err)
	}

	// Kind filter returns only matching kind.
	convs, err := db.ListAgentMemoriesForAPIWithKindFilter(ctx, agentID, ns, "", true, nil, AgentMemoryKindConvention, 20)
	if err != nil {
		t.Fatalf("ListAgentMemoriesForAPIWithKindFilter: %v", err)
	}
	if len(convs) != 1 || convs[0].Key != "c1" || convs[0].Kind != AgentMemoryKindConvention {
		t.Fatalf("unexpected convention memories: %+v", convs)
	}

	// User can overwrite and delete user-managed entry.
	if _, err := db.PutAgentMemoryWithKindAndActor(ctx, agentID, ns, "", "u1", "user updated", "", "", "", AgentMemoryKindUser, AgentMemoryUpdatedByUser, true); err != nil {
		t.Fatalf("user overwrite failed: %v", err)
	}
	if err := db.DeleteAgentMemoryByActor(ctx, agentID, ns, "", "u1", AgentMemoryUpdatedByUser); err != nil {
		t.Fatalf("user delete failed: %v", err)
	}
}
