package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
)

func newTasksTestDatabase(t *testing.T) (*Postgres, string) {
	t.Helper()
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN is required for PostgreSQL integration tests")
	}
	ctx := t.Context()
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to postgres: %v", err)
	}
	t.Cleanup(db.Close)

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userID := fmt.Sprintf("usr_task_test_%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users(id,email,display_name,role) VALUES($1,$2,'Task Test','admin')", userID, strings.ToLower(userID)+"@example.com"); err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE id=$1", userID)
	})

	return db, userID
}

func TestRequireCurrentSchemaAcceptsLatestMigrationPostgres(t *testing.T) {
	db, _ := newTasksTestDatabase(t)
	if err := db.RequireCurrentSchema(t.Context()); err != nil {
		t.Fatalf("latest schema rejected: %v", err)
	}
	var legacyMarker, latestMarker bool
	if err := db.Pool.QueryRow(t.Context(), `SELECT
		EXISTS(SELECT 1 FROM schema_migrations WHERE version='007_execution_diff'),
		EXISTS(SELECT 1 FROM schema_migrations WHERE version='012_ws_tickets')`).Scan(&legacyMarker, &latestMarker); err != nil {
		t.Fatal(err)
	}
	if !legacyMarker || !latestMarker {
		t.Fatalf("schema markers: legacy=%v latest=%v", legacyMarker, latestMarker)
	}
}

func TestRequireCurrentSchemaRejectsSchemaBeforeAuthMigrationsPostgres(t *testing.T) {
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN is required for PostgreSQL integration tests")
	}
	admin, err := Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("buddy_schema_check_%d", time.Now().UnixNano())
	if _, err := admin.Pool.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		_, _ = admin.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
		t.Fatal(err)
	}
	db := &Postgres{Pool: pool}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.RequireCurrentSchema(t.Context()); err != nil {
		t.Fatalf("latest schema rejected: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM schema_migrations WHERE version='027_user_email'`); err != nil {
		t.Fatal(err)
	}
	if err := db.RequireCurrentSchema(t.Context()); err == nil {
		t.Fatal("schema without the user email migration was accepted")
	}
}

func TestPostgresPreserveTaskCancellationOnFailure(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	taskID := fmt.Sprintf("task_cancel_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_cancel_%d", time.Now().UnixNano())
	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  fmt.Sprintf("ws_%d", time.Now().UnixNano()),
		Prompt:         "Fix bug",
		IdempotencyKey: fmt.Sprintf("key_%d", time.Now().UnixNano()),
		MaxAttempts:    1,
	}

	_, _, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	exec, err := db.ClaimNextExecution(ctx, "worker-1")
	if err != nil || exec == nil {
		t.Fatalf("claim execution: %v, exec: %v", err, exec)
	}

	// Cancel the task
	if err := db.CancelTask(ctx, taskID); err != nil {
		t.Fatalf("cancel task: %v", err)
	}

	// Complete execution with failed status
	exitCode := 1
	retried, err := db.CompleteExecution(ctx, exec.ID, ExecutionResult{
		Status:       "failed",
		ExitCode:     &exitCode,
		ErrorMessage: "execution error",
	}, "")
	if err != nil {
		t.Fatalf("complete execution: %v", err)
	}
	if retried {
		t.Fatal("expected retried = false")
	}

	// Assert task is still cancelled
	tGot, err := db.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if tGot.Status != statusCancelled {
		t.Fatalf("expected task status to remain cancelled, got %s", tGot.Status)
	}
}

func TestPostgresRejectLateCompletionOfTerminalExecution(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	taskID := fmt.Sprintf("task_late_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_late_%d", time.Now().UnixNano())
	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  fmt.Sprintf("ws_%d", time.Now().UnixNano()),
		Prompt:         "Fix bug",
		IdempotencyKey: fmt.Sprintf("key_%d", time.Now().UnixNano()),
		MaxAttempts:    2,
	}

	_, _, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	exec, err := db.ClaimNextExecution(ctx, "worker-stale")
	if err != nil || exec == nil {
		t.Fatalf("claim execution: %v, exec: %v", err, exec)
	}

	// Reap execution by making heartbeat stale
	_, err = db.Pool.Exec(ctx, "UPDATE executions SET last_heartbeat_at = NOW() - INTERVAL '60 seconds' WHERE id = $1", exec.ID)
	if err != nil {
		t.Fatalf("age heartbeat: %v", err)
	}

	reaped, err := db.ReapOrphanExecutions(ctx, 30*time.Second)
	if err != nil || len(reaped) != 1 {
		t.Fatalf("expected 1 reaped execution, got %v, err: %v", reaped, err)
	}

	// Late completion
	exitZero := 0
	retried, err := db.CompleteExecution(ctx, exec.ID, ExecutionResult{
		Status:   "succeeded",
		ExitCode: &exitZero,
		DiffStat: "1 file changed",
	}, "")
	if err != nil {
		t.Fatalf("complete execution error: %v", err)
	}
	if retried {
		t.Fatal("expected retried = false")
	}

	eGot, err := db.GetExecution(ctx, exec.ID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if eGot.Status != statusFailed {
		t.Fatalf("expected execution status failed after reap, got %s", eGot.Status)
	}

	tGot, err := db.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("get task: %v", err)
	}
	if tGot.Status == statusSucceeded {
		t.Fatal("late completion overwrote task status to succeeded")
	}
}

func TestTruncateOutputPreservesUTF8Boundaries(t *testing.T) {
	// maxOutputCap is 64 * 1024 = 65536.
	// Create string with "head" followed by 3-byte rune '€' and then 65535 ASCII bytes.
	suffix := strings.Repeat("a", maxOutputCap-1)
	input := "head" + "€" + suffix

	truncated := truncateOutput(input)
	if !utf8.ValidString(truncated) {
		t.Fatalf("truncateOutput produced invalid UTF-8 string: %q", truncated)
	}

	if !strings.HasPrefix(truncated, "[TRUNCATED]\n") {
		t.Fatalf("expected truncated string to have prefix [TRUNCATED]\\n, got %q", truncated[:min(len(truncated), 30)])
	}
	if len([]byte(truncated)) > maxOutputCap {
		t.Fatalf("truncated string length %d exceeds maxOutputCap", len([]byte(truncated)))
	}
	if !strings.HasSuffix(truncated, "a") {
		t.Fatalf("expected truncated string to preserve tail")
	}
}

func TestTruncateHeadDiffPreservesHeaders(t *testing.T) {
	header := "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n"
	hugeBody := strings.Repeat("+ println(\"hello world\")\n", 4000) // ~96 KB
	input := header + hugeBody

	cut := truncateHead(input)
	if !strings.HasPrefix(cut, "diff --git a/main.go") {
		t.Fatalf("expected diff to preserve file headers at head, got %q", cut[:min(len(cut), 40)])
	}
	if !strings.HasSuffix(cut, "\n[TRUNCATED]") {
		t.Fatalf("expected diff truncation marker \\n[TRUNCATED] at end, got %q", cut[max(0, len(cut)-20):])
	}
	if len([]byte(cut)) > maxOutputCap {
		t.Fatalf("expected truncated diff byte length %d <= maxOutputCap %d", len([]byte(cut)), maxOutputCap)
	}
	if !utf8.ValidString(cut) {
		t.Fatal("expected truncated diff to be valid UTF-8")
	}
}

func TestCompleteExecutionPersistsDiff(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	taskID := fmt.Sprintf("task_diff_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_diff_%d", time.Now().UnixNano())
	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  "ws-diff",
		Prompt:         "prompt",
		IdempotencyKey: fmt.Sprintf("idemp_diff_%d", time.Now().UnixNano()),
	}

	_, _, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	exec, err := db.ClaimNextExecution(ctx, "worker-1")
	if err != nil || exec == nil {
		t.Fatalf("claim execution: %v", err)
	}

	exitZero := 0
	expectedDiff := "--- a/main.go\n+++ b/main.go\n@@ -1 +1 @@\n-old\n+new\n"
	_, err = db.CompleteExecution(ctx, exec.ID, ExecutionResult{
		Status:   "succeeded",
		ExitCode: &exitZero,
		DiffStat: "1 file changed, 1 insertion(+), 1 deletion(-)",
		Diff:     expectedDiff,
	}, "")
	if err != nil {
		t.Fatalf("complete execution: %v", err)
	}

	eGot, err := db.GetExecution(ctx, exec.ID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if eGot.Diff == nil || *eGot.Diff != expectedDiff {
		t.Fatalf("expected diff %q, got %v", expectedDiff, eGot.Diff)
	}
}

func TestAppendExecutionLogIncremental(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	taskID := fmt.Sprintf("task_log_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_log_%d", time.Now().UnixNano())
	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  "ws-log",
		Prompt:         "prompt",
		IdempotencyKey: fmt.Sprintf("idemp_log_%d", time.Now().UnixNano()),
	}

	_, _, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	exec, err := db.ClaimNextExecution(ctx, "worker-1")
	if err != nil || exec == nil {
		t.Fatalf("claim execution: %v", err)
	}

	// Append first chunk
	if err := db.AppendExecutionLog(ctx, exec.ID, "chunk 1\n"); err != nil {
		t.Fatalf("append chunk 1: %v", err)
	}

	e1, err := db.GetExecution(ctx, exec.ID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if e1.LogBuffer == nil || *e1.LogBuffer != "chunk 1\n" {
		t.Fatalf("expected log 'chunk 1\\n', got %v", e1.LogBuffer)
	}

	// Append second chunk
	if err := db.AppendExecutionLog(ctx, exec.ID, "chunk 2\n"); err != nil {
		t.Fatalf("append chunk 2: %v", err)
	}

	e2, err := db.GetExecution(ctx, exec.ID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if e2.LogBuffer == nil || *e2.LogBuffer != "chunk 1\nchunk 2\n" {
		t.Fatalf("expected concatenated log, got %v", e2.LogBuffer)
	}
}

func TestAppendExecutionLogTailTruncation(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	taskID := fmt.Sprintf("task_tail_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_tail_%d", time.Now().UnixNano())
	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  "ws-tail",
		Prompt:         "prompt",
		IdempotencyKey: fmt.Sprintf("idemp_tail_%d", time.Now().UnixNano()),
	}

	_, _, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	exec, err := db.ClaimNextExecution(ctx, "worker-tail")
	if err != nil || exec == nil {
		t.Fatalf("claim execution: %v", err)
	}

	// Append large chunk > 65536 bytes
	largeData := strings.Repeat("A", 40000)
	if err := db.AppendExecutionLog(ctx, exec.ID, largeData); err != nil {
		t.Fatalf("append largeData 1: %v", err)
	}

	largeData2 := strings.Repeat("B", 40000)
	if err := db.AppendExecutionLog(ctx, exec.ID, largeData2); err != nil {
		t.Fatalf("append largeData 2: %v", err)
	}

	e, err := db.GetExecution(ctx, exec.ID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if e.LogBuffer == nil {
		t.Fatal("expected non-nil log buffer")
	}
	log := *e.LogBuffer
	if !strings.HasPrefix(log, "[TRUNCATED]\n") {
		t.Fatalf("expected log to start with [TRUNCATED]\\n, got %q", log[:min(len(log), 50)])
	}
	// The tail must end with all B's
	if !strings.HasSuffix(log, strings.Repeat("B", 40000)) {
		t.Fatal("expected log tail to contain the second chunk")
	}
}

func TestBindExecutionRunner(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	taskID := fmt.Sprintf("task_bind_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_bind_%d", time.Now().UnixNano())
	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  "ws-bind",
		Prompt:         "prompt",
		IdempotencyKey: fmt.Sprintf("idemp_bind_%d", time.Now().UnixNano()),
	}

	_, _, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	// Non-existent execution returns ErrNotFound
	if err := db.BindExecutionRunner(ctx, "non-existent-exec", "", "sbx-test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for non-existent execution, got %v", err)
	}

	// Valid execution binds successfully
	if err := db.BindExecutionRunner(ctx, execID, "", "sbx-test"); err != nil {
		t.Fatalf("expected success binding execution, got %v", err)
	}

	e, err := db.GetExecution(ctx, execID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if e.SandboxName == nil || *e.SandboxName != "sbx-test" {
		t.Fatalf("expected sandboxName 'sbx-test', got %v", e.SandboxName)
	}
}

func TestCompleteExecutionNonASCIITruncation(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	taskID := fmt.Sprintf("task_nonascii_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_nonascii_%d", time.Now().UnixNano())
	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  "ws-nonascii",
		Prompt:         "prompt",
		IdempotencyKey: fmt.Sprintf("idemp_nonascii_%d", time.Now().UnixNano()),
	}

	_, _, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	exec, err := db.ClaimNextExecution(ctx, "worker-nonascii")
	if err != nil || exec == nil {
		t.Fatalf("claim execution: %v", err)
	}

	// Payload > 64 KiB with 3-byte and 4-byte runes
	nonASCIIPayload := strings.Repeat("你好世界🚀\n", 8000) // ~136 KB
	exitCode := 0
	passed := true
	res := ExecutionResult{
		Status:             "succeeded",
		ExitCode:           &exitCode,
		VerificationPassed: &passed,
		VerificationOutput: nonASCIIPayload,
		LogBuffer:          nonASCIIPayload,
	}

	retried, err := db.CompleteExecution(ctx, exec.ID, res, "")
	if err != nil {
		t.Fatalf("complete execution: %v", err)
	}
	if retried {
		t.Fatal("expected retried to be false on success")
	}

	e, err := db.GetExecution(ctx, exec.ID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if e.LogBuffer == nil || e.VerificationOutput == nil {
		t.Fatal("expected non-nil log buffer and verification output")
	}

	for name, val := range map[string]string{
		"logBuffer":          *e.LogBuffer,
		"verificationOutput": *e.VerificationOutput,
	} {
		if len([]byte(val)) > maxOutputCap {
			t.Fatalf("%s byte length %d exceeded maxOutputCap %d", name, len([]byte(val)), maxOutputCap)
		}
		if !strings.HasPrefix(val, "[TRUNCATED]\n") {
			t.Fatalf("%s missing [TRUNCATED]\\n prefix", name)
		}
		if !utf8.ValidString(val) {
			t.Fatalf("%s contains invalid UTF-8 sequences", name)
		}
		if !strings.HasSuffix(val, "你好世界🚀\n") {
			t.Fatalf("%s tail does not match end of original output", name)
		}
	}
}

func TestAppendExecutionLogConcurrent(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	taskID := fmt.Sprintf("task_concurrent_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_concurrent_%d", time.Now().UnixNano())
	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		WorkspaceName:  "ws-concurrent",
		Prompt:         "prompt",
		IdempotencyKey: fmt.Sprintf("idemp_concurrent_%d", time.Now().UnixNano()),
	}

	_, _, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	exec, err := db.ClaimNextExecution(ctx, "worker-concurrent")
	if err != nil || exec == nil {
		t.Fatalf("claim execution: %v", err)
	}

	// 50 concurrent writers pushing chunks through AppendExecutionLog
	const numWriters = 50
	errCh := make(chan error, numWriters)
	var wg sync.WaitGroup

	for i := 0; i < numWriters; i++ {
		wg.Add(1)
		go func(writerID int) {
			defer wg.Done()
			chunk := fmt.Sprintf("writer-%02d\n", writerID)
			if err := db.AppendExecutionLog(ctx, exec.ID, chunk); err != nil {
				errCh <- fmt.Errorf("writer %d failed: %w", writerID, err)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}

	e, err := db.GetExecution(ctx, exec.ID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	if e.LogBuffer == nil {
		t.Fatal("expected non-nil log buffer")
	}
	log := *e.LogBuffer

	// Assert that ALL 50 chunks are present (no dropped chunks from concurrent updates)
	for i := 0; i < numWriters; i++ {
		expectedChunk := fmt.Sprintf("writer-%02d\n", i)
		if !strings.Contains(log, expectedChunk) {
			t.Fatalf("missing expected chunk %q from log buffer", expectedChunk)
		}
	}
}

func TestRecordExecutionSnapshotPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	agentID := fmt.Sprintf("agent_snap_%d", time.Now().UnixNano())
	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "Snapshot Agent",
		HarnessType:    "claude",
		OwnerKind:      "namespace",
		OwnerNamespace: "team-alpha",
		Enabled:        true,
		ModelName:      "claude-sonnet-4-5",
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM agents WHERE id=$1", agentID)
	})

	gotAgent, err := db.GetAgent(ctx, agentID)
	if err != nil {
		t.Fatalf("get agent: %v", err)
	}
	if gotAgent.HarnessID == nil || *gotAgent.HarnessID != "claude-code" {
		t.Fatalf("expected canonical harnessId claude-code, got %v", gotAgent.HarnessID)
	}
	if gotAgent.OwnerKind != "namespace" || gotAgent.OwnerNamespace != "team-alpha" || !gotAgent.Enabled {
		t.Fatalf("unexpected agent metadata: ownerKind=%q ownerNamespace=%q enabled=%v", gotAgent.OwnerKind, gotAgent.OwnerNamespace, gotAgent.Enabled)
	}

	taskID := fmt.Sprintf("task_snap_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_snap_%d", time.Now().UnixNano())
	baseRef := "main"
	_, _, err = db.CreateTask(ctx, &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "team-alpha",
		AgentID:        &agentID,
		WorkspaceName:  "ws-snap",
		Prompt:         "snapshot test",
		TargetBranch:   &baseRef,
		IdempotencyKey: fmt.Sprintf("idemp_snap_%d", time.Now().UnixNano()),
	}, execID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM tasks WHERE id=$1", taskID)
	})

	snap := ExecutionSnapshot{
		AgentID:       agentID,
		HarnessID:     "claude-code",
		Image:         "buddy-sandboxes-claude-code:local",
		Model:         "claude-sonnet-4-5",
		CredentialKey: "team-anthropic",
		Workspace:     "ws-snap",
		BaseRef:       "main",
	}
	if err := db.RecordExecutionSnapshot(ctx, execID, snap); err != nil {
		t.Fatalf("record execution snapshot: %v", err)
	}

	gotExec, err := db.GetExecution(ctx, execID)
	if err != nil {
		t.Fatalf("get execution: %v", err)
	}
	assertSnapField := func(name string, got *string, want string) {
		t.Helper()
		if got == nil || *got != want {
			t.Fatalf("%s = %v, want %q", name, got, want)
		}
	}
	assertSnapField("ResolvedAgentID", gotExec.ResolvedAgentID, snap.AgentID)
	assertSnapField("ResolvedHarnessID", gotExec.ResolvedHarnessID, snap.HarnessID)
	assertSnapField("ResolvedImage", gotExec.ResolvedImage, snap.Image)
	assertSnapField("ResolvedHarnessImage", gotExec.ResolvedHarnessImage, snap.Image)
	assertSnapField("ResolvedModel", gotExec.ResolvedModel, snap.Model)
	assertSnapField("ResolvedCredentialKey", gotExec.ResolvedCredentialKey, snap.CredentialKey)
	assertSnapField("ResolvedWorkspace", gotExec.ResolvedWorkspace, snap.Workspace)
	assertSnapField("ResolvedBaseRef", gotExec.ResolvedBaseRef, snap.BaseRef)

	execs, err := db.ListExecutionsByTask(ctx, taskID)
	if err != nil || len(execs) != 1 {
		t.Fatalf("list executions: len=%d err=%v", len(execs), err)
	}
	assertSnapField("List.ResolvedAgentID", execs[0].ResolvedAgentID, snap.AgentID)
	assertSnapField("List.ResolvedImage", execs[0].ResolvedImage, snap.Image)
}

func TestTaskBudgetMigrationAndValidation(t *testing.T) {
	raw, err := migrationFiles.ReadFile("migrations/019_task_budgets.sql")
	if err != nil {
		t.Fatalf("read 019_task_budgets.sql: %v", err)
	}
	sqlText := string(raw)
	for _, want := range []string{
		"max_total_tokens",
		"max_cost_microcents",
		"max_turns",
		"used_input_tokens",
		"used_output_tokens",
		"used_cached_tokens",
		"used_turns",
		"used_cost_microcents",
		"reserved_tokens",
		"reserved_turns",
		"reserved_cost_microcents",
		"task_id",
		"execution_id",
		"BudgetExceeded",
	} {
		if !strings.Contains(sqlText, want) {
			t.Fatalf("019_task_budgets.sql missing %q", want)
		}
	}

	var db Postgres
	if _, err := db.ReserveTaskBudget(t.Context(), "task_1", -1, 0, true); err == nil {
		t.Fatal("expected error for negative reserveTokens")
	}
	if _, err := db.ReserveTaskBudget(t.Context(), "task_1", 0, -5, true); err == nil {
		t.Fatal("expected error for negative reserveCostMicrocents")
	}
	if _, err := db.ReconcileTaskBudget(t.Context(), "task_1", TaskBudgetReconciliation{InputTokens: -1}); err == nil {
		t.Fatal("expected error for negative InputTokens")
	}
}

func TestPostgresTaskBudgetLifecycle(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	taskID, _ := createBudgetedTestTask(t, db, userID, 1000, 50000, 2)
	claimedExecID := verifyBudgetReserveAndReconcile(t, db, taskID)
	verifyBudgetExceededCircuitBreaker(t, db, taskID, claimedExecID)
}

func createBudgetedTestTask(t *testing.T, db *Postgres, userID string, maxTokens, maxCost int64, maxTurns int) (string, string) {
	t.Helper()
	ctx := t.Context()

	taskID := fmt.Sprintf("task_budget_%d", time.Now().UnixNano())
	execID := fmt.Sprintf("exec_budget_%d", time.Now().UnixNano())

	created, isNew, err := db.CreateTask(ctx, &Task{
		ID:                taskID,
		UserID:            userID,
		Namespace:         "default",
		WorkspaceName:     fmt.Sprintf("ws_budget_%d", time.Now().UnixNano()),
		Prompt:            "budgeted task",
		IdempotencyKey:    fmt.Sprintf("key_budget_%d", time.Now().UnixNano()),
		MaxAttempts:       2,
		MaxTotalTokens:    &maxTokens,
		MaxCostMicrocents: &maxCost,
		MaxTurns:          &maxTurns,
	}, execID)
	if err != nil || !isNew {
		t.Fatalf("CreateTask: isNew=%v err=%v", isNew, err)
	}
	if created.MaxTotalTokens == nil || *created.MaxTotalTokens != maxTokens {
		t.Fatalf("MaxTotalTokens = %v, want %d", created.MaxTotalTokens, maxTokens)
	}

	got, err := db.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.MaxCostMicrocents == nil || *got.MaxCostMicrocents != maxCost || got.MaxTurns == nil || *got.MaxTurns != maxTurns {
		t.Fatalf("unexpected budget limits on GetTask: %+v", got)
	}

	listed, err := db.ListTasks(ctx, TaskFilter{UserID: userID, Limit: 10})
	if err != nil || len(listed) == 0 {
		t.Fatalf("ListTasks: len=%d err=%v", len(listed), err)
	}

	return taskID, execID
}

func verifyBudgetReserveAndReconcile(t *testing.T, db *Postgres, taskID string) string {
	t.Helper()
	ctx := t.Context()

	exec, err := db.ClaimNextExecution(ctx, "worker-budget")
	if err != nil || exec == nil {
		t.Fatalf("ClaimNextExecution: exec=%v err=%v", exec, err)
	}

	// Unknown model price fails closed with ErrUnknownModelPrice when max_cost_microcents is set
	if _, err := db.ReserveTaskBudget(ctx, taskID, 100, 0, false); !errors.Is(err, ErrUnknownModelPrice) {
		t.Fatalf("expected ErrUnknownModelPrice, got %v", err)
	}

	// Reserve within budget (consumes 1 reserved turn)
	resTask, err := db.ReserveTaskBudget(ctx, taskID, 400, 10000, true)
	if err != nil {
		t.Fatalf("ReserveTaskBudget: %v", err)
	}
	if resTask.ReservedTokens != 400 || resTask.ReservedTurns != 1 || resTask.ReservedCostMicrocents != 10000 {
		t.Fatalf("unexpected reservation: tokens=%d turns=%d cost=%d", resTask.ReservedTokens, resTask.ReservedTurns, resTask.ReservedCostMicrocents)
	}

	// Exceeding token limit fails atomically with ErrBudgetExceeded
	if _, err := db.ReserveTaskBudget(ctx, taskID, 700, 1000, true); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}

	// Reconcile turn 1
	recTask, err := db.ReconcileTaskBudget(ctx, taskID, TaskBudgetReconciliation{
		ExecutionID:            exec.ID,
		InputTokens:            200,
		OutputTokens:           100,
		CachedTokens:           50,
		Turns:                  1,
		CostMicrocents:         8000,
		ReleasedTokens:         400,
		ReleasedTurns:          1,
		ReleasedCostMicrocents: 10000,
	})
	if err != nil {
		t.Fatalf("ReconcileTaskBudget: %v", err)
	}
	assertReconciledTaskCounters(t, recTask)

	gotExec, err := db.GetExecution(ctx, exec.ID)
	if err != nil {
		t.Fatalf("GetExecution: %v", err)
	}
	if gotExec.UsedInputTokens != 200 || gotExec.UsedOutputTokens != 100 || gotExec.UsedCachedTokens != 50 ||
		gotExec.UsedTurns != 1 || gotExec.UsedCostMicrocents != 8000 {
		t.Fatalf("unexpected execution usage counters: %+v", gotExec)
	}

	// Concurrent turn 2 reservation consumes remaining turn budget (usedTurns=1 + reservedTurns=1 == maxTurns=2)
	if _, err := db.ReserveTaskBudget(ctx, taskID, 10, 100, true); err != nil {
		t.Fatalf("ReserveTaskBudget turn 2: %v", err)
	}
	if _, err := db.ReserveTaskBudget(ctx, taskID, 10, 100, true); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded while turn 2 reserved, got %v", err)
	}
	if _, err := db.ReconcileTaskBudget(ctx, taskID, TaskBudgetReconciliation{
		ExecutionID:            exec.ID,
		Turns:                  1,
		ReleasedTokens:         10,
		ReleasedTurns:          1,
		ReleasedCostMicrocents: 100,
	}); err != nil {
		t.Fatalf("ReconcileTaskBudget turn 2: %v", err)
	}
	if _, err := db.ReserveTaskBudget(ctx, taskID, 10, 100, true); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded after max_turns reached, got %v", err)
	}

	return exec.ID
}

func assertReconciledTaskCounters(t *testing.T, recTask *Task) {
	t.Helper()
	if recTask.UsedInputTokens != 200 || recTask.UsedOutputTokens != 100 || recTask.UsedCachedTokens != 50 ||
		recTask.UsedTurns != 1 || recTask.UsedCostMicrocents != 8000 ||
		recTask.ReservedTokens != 0 || recTask.ReservedTurns != 0 || recTask.ReservedCostMicrocents != 0 {
		t.Fatalf("unexpected reconciled task counters: %+v", recTask)
	}
}

func verifyBudgetExceededCircuitBreaker(t *testing.T, db *Postgres, taskID, execID string) {
	t.Helper()
	ctx := t.Context()

	exceededTask, err := db.MarkTaskBudgetExceeded(ctx, taskID, "max turns exceeded")
	if err != nil {
		t.Fatalf("MarkTaskBudgetExceeded: %v", err)
	}
	if exceededTask.Status != statusBudgetExceeded {
		t.Fatalf("Status = %q, want %q", exceededTask.Status, statusBudgetExceeded)
	}

	// CancelTask and CompleteExecution must not overwrite BudgetExceeded
	if err := db.CancelTask(ctx, taskID); err != nil {
		t.Fatalf("CancelTask on BudgetExceeded: %v", err)
	}
	retried, err := db.CompleteExecution(ctx, execID, ExecutionResult{Status: statusSucceeded}, "")
	if err != nil || retried {
		t.Fatalf("CompleteExecution on BudgetExceeded: retried=%v err=%v", retried, err)
	}
	finalTask, err := db.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("GetTask final: %v", err)
	}
	if finalTask.Status != statusBudgetExceeded {
		t.Fatalf("final task status = %q, want %q", finalTask.Status, statusBudgetExceeded)
	}
	finalExec, err := db.GetExecution(ctx, execID)
	if err != nil {
		t.Fatalf("GetExecution final: %v", err)
	}
	if finalExec.Status != statusBudgetExceeded {
		t.Fatalf("final exec status = %q, want %q", finalExec.Status, statusBudgetExceeded)
	}
}

func assertStringPtrEqual(t *testing.T, label string, got *string, want string) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s = %v, want %q", label, got, want)
	}
}

func TestPostgresEnrichedAgentsTasksExecutions(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	const (
		wantCredName    = "Primary OpenAI"
		wantCredService = "openai"
		wantAgentName   = "Codex Reviewer"
	)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	otherUserID := "usr_other_enrich_" + suffix
	credID := "cred_enrich_" + suffix
	otherCredID := "cred_other_enrich_" + suffix
	agentID := "agent_enrich_" + suffix
	taskID := "task_enrich_" + suffix
	execID := "exec_enrich_" + suffix
	otherTaskID := "task_other_enrich_" + suffix
	otherExecID := "exec_other_enrich_" + suffix

	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id, email, display_name, role) VALUES($1, $2, 'Other', 'admin')`, otherUserID, strings.ToLower(otherUserID)+"@example.com"); err != nil {
		t.Fatalf("insert other user: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx := context.WithoutCancel(ctx)
		_, _ = db.Pool.Exec(cleanCtx, `DELETE FROM executions WHERE task_id IN ($1, $2)`, taskID, otherTaskID)
		_, _ = db.Pool.Exec(cleanCtx, `DELETE FROM tasks WHERE id IN ($1, $2)`, taskID, otherTaskID)
		_, _ = db.Pool.Exec(cleanCtx, `DELETE FROM agents WHERE id = $1`, agentID)
		_, _ = db.Pool.Exec(cleanCtx, `DELETE FROM service_credentials WHERE id IN ($1, $2)`, credID, otherCredID)
		_, _ = db.Pool.Exec(cleanCtx, `DELETE FROM users WHERE id = $1`, otherUserID)
	})

	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, ready) VALUES('default', true) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatalf("ensure default namespace: %v", err)
	}
	for _, c := range []struct {
		id, uid, svc, name, scope, sbx string
	}{
		{credID, userID, wantCredService, wantCredName, "namespace", ""},
		{otherCredID, otherUserID, "anthropic", "Secret Anthropic", "sandbox", "other-sbx"},
	} {
		if c.scope == "namespace" {
			if _, err := db.Pool.Exec(ctx, `
				INSERT INTO service_credentials(id, user_id, service, target_key, scope, namespace, sandbox_name, ciphertext, options, key_version)
				VALUES($1, NULL, $2, $3, 'namespace', 'default', NULL, '\x01'::bytea, '{}'::jsonb, 1)`,
				c.id, c.svc, c.name,
			); err != nil {
				t.Fatalf("insert credential %s: %v", c.id, err)
			}
		} else {
			if _, err := db.Pool.Exec(ctx, `
				INSERT INTO service_credentials(id, user_id, service, target_key, scope, namespace, sandbox_name, ciphertext, options, key_version)
				VALUES($1, $2, $3, $4, 'sandbox', NULL, $5, '\x01'::bytea, '{}'::jsonb, 1)`,
				c.id, c.uid, c.svc, c.name, c.sbx,
			); err != nil {
				t.Fatalf("insert credential %s: %v", c.id, err)
			}
		}
	}

	harness := "codex"
	createdAgent := &Agent{
		ID:           agentID,
		Name:         wantAgentName,
		HarnessID:    &harness,
		CredentialID: &credID,
		Enabled:      true,
		ModelName:    "gpt-5",
	}
	if err := db.CreateAgent(ctx, createdAgent); err != nil {
		t.Fatalf("CreateAgent: %v", err)
	}
	assertStringPtrEqual(t, "CreateAgent CredentialName", createdAgent.CredentialName, wantCredName)
	assertStringPtrEqual(t, "CreateAgent CredentialService", createdAgent.CredentialService, wantCredService)

	gotAgent, err := db.GetAgent(ctx, agentID)
	if err != nil {
		t.Fatalf("GetAgent: %v", err)
	}
	assertStringPtrEqual(t, "GetAgent CredentialName", gotAgent.CredentialName, wantCredName)

	task := &Task{
		ID:             taskID,
		UserID:         userID,
		Namespace:      "default",
		AgentID:        &agentID,
		CredentialID:   &credID,
		WorkspaceName:  "ws-enrich",
		Prompt:         "check",
		IdempotencyKey: "idem-enrich-" + suffix,
	}
	createdTask, isNew, err := db.CreateTask(ctx, task, execID)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if !isNew {
		t.Fatal("CreateTask isNew = false, want true")
	}
	assertStringPtrEqual(t, "CreateTask AgentName", createdTask.AgentName, wantAgentName)
	assertStringPtrEqual(t, "CreateTask CredentialName", createdTask.CredentialName, wantCredName)
	assertStringPtrEqual(t, "CreateTask CredentialService", createdTask.CredentialService, wantCredService)
	if _, err := db.Pool.Exec(ctx, `UPDATE executions SET resolved_credential_id = $2 WHERE id = $1`, execID, credID); err != nil {
		t.Fatalf("set resolved_credential_id: %v", err)
	}

	gotTask, err := db.GetTask(ctx, taskID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	assertStringPtrEqual(t, "GetTask AgentName", gotTask.AgentName, wantAgentName)
	assertStringPtrEqual(t, "GetTask CredentialName", gotTask.CredentialName, wantCredName)
	assertStringPtrEqual(t, "GetTask CredentialService", gotTask.CredentialService, wantCredService)

	gotExec, err := db.GetExecution(ctx, execID)
	if err != nil {
		t.Fatalf("GetExecution: %v", err)
	}
	assertStringPtrEqual(t, "GetExecution CredentialName", gotExec.CredentialName, wantCredName)
	assertStringPtrEqual(t, "GetExecution CredentialService", gotExec.CredentialService, wantCredService)

	// Cross-user credential must not resolve metadata on task or execution.
	otherTask := &Task{
		ID:             otherTaskID,
		UserID:         userID,
		Namespace:      "default",
		AgentID:        &agentID,
		CredentialID:   &otherCredID,
		WorkspaceName:  "ws-enrich-other",
		Prompt:         "check",
		IdempotencyKey: "idem-enrich-other-" + suffix,
	}
	createdOtherTask, _, err := db.CreateTask(ctx, otherTask, otherExecID)
	if err != nil {
		t.Fatalf("CreateTask cross-user: %v", err)
	}
	if createdOtherTask.CredentialName != nil || createdOtherTask.CredentialService != nil {
		t.Fatalf("expected nil cross-user CreateTask credential metadata, got name=%v svc=%v", createdOtherTask.CredentialName, createdOtherTask.CredentialService)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE executions SET resolved_credential_id = $2 WHERE id = $1`, otherExecID, otherCredID); err != nil {
		t.Fatalf("set cross-user resolved_credential_id: %v", err)
	}
	gotOtherTask, err := db.GetTask(ctx, otherTaskID)
	if err != nil {
		t.Fatalf("GetTask cross-user: %v", err)
	}
	if gotOtherTask.CredentialName != nil || gotOtherTask.CredentialService != nil {
		t.Fatalf("expected nil cross-user task credential metadata, got name=%v svc=%v", gotOtherTask.CredentialName, gotOtherTask.CredentialService)
	}
	gotOtherExec, err := db.GetExecution(ctx, otherExecID)
	if err != nil {
		t.Fatalf("GetExecution cross-user: %v", err)
	}
	if gotOtherExec.CredentialName != nil || gotOtherExec.CredentialService != nil {
		t.Fatalf("expected nil cross-user exec credential metadata, got name=%v svc=%v", gotOtherExec.CredentialName, gotOtherExec.CredentialService)
	}
}

func TestNamespaceOnlyCredentialsMigrationPreservesDependents(t *testing.T) {
	db, _ := newTasksTestDatabase(t)
	ctx := t.Context()

	schema := fmt.Sprintf("test_mig_033_%d", time.Now().UnixNano())
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire conn: %v", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), "SET search_path TO public")
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		conn.Release()
	}()

	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	if _, err := conn.Exec(ctx, "SET search_path TO "+schema); err != nil {
		t.Fatalf("set search_path: %v", err)
	}

	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		t.Fatalf("read migrations dir: %v", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		if entry.Name() >= "033_namespace_only_credentials.sql" {
			break
		}
		sqlBytes, err := migrationFiles.ReadFile("migrations/" + entry.Name())
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		if _, err := conn.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply %s: %v", entry.Name(), err)
		}
	}

	if _, err := conn.Exec(ctx, `
		INSERT INTO namespace_registry(name, display_name) VALUES ('ns-a', 'Namespace A'), ('ns-b', 'Namespace B');
		INSERT INTO users(id, email, display_name, role, namespace) VALUES
			('u1', 'u1@example.com', 'User 1', 'user', 'ns-a'),
			('u2', 'u2@example.com', 'User 2', 'user', 'ns-a');
		INSERT INTO service_credentials(id, user_id, namespace, service, scope, sandbox_name, target_key, ciphertext, key_version, updated_at) VALUES
			('cred_sbx_cross_existing', 'u1', 'ns-b', 'openai', 'sandbox', 'sbx-cross', 'shared', '\x09', 1, now() - interval '3 hours');
		-- Existing namespace openai credential named 'shared' + colliding user credential for u1
		INSERT INTO service_credentials(id, user_id, namespace, service, scope, target_key, ciphertext, key_version, updated_at) VALUES
			('cred_ns_openai', NULL, 'ns-a', 'openai', 'namespace', 'shared', '\x01', 1, now() - interval '2 hours'),
			('cred_u1_openai', 'u1', NULL, 'openai', 'user', 'shared', '\x02', 1, now() - interval '1 hour'),
			('cred_ns_long', NULL, 'ns-a', 'anthropic', 'namespace', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', '\x05', 1, now() - interval '2 hours'),
			('cred_u1_long', 'u1', NULL, 'anthropic', 'user', 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', '\x06', 1, now() - interval '1 hour'),
			-- Two colliding user github credentials (u2 is newer so u2 wins promotion)
			('cred_u1_gh', 'u1', NULL, 'github', 'user', 'github.com/org/repo', '\x03', 1, now() - interval '2 hours'),
			('cred_u2_gh', 'u2', NULL, 'github', 'user', 'github.com/org/repo', '\x04', 1, now() - interval '1 hour');
		INSERT INTO broker_capabilities(token_hash, user_id, namespace, sandbox_name, creation_id, service, credential_id, credential_key, allowed_routes, state, expires_at) VALUES
			('\xaa'::bytea, 'u1', 'ns-a', 'sbx-1', 'cr-1', 'openai', 'cred_u1_openai', 'shared', ARRAY['/v1/chat/completions']::text[], 'active', now() + interval '1 hour'),
			('\xbb'::bytea, 'u1', 'ns-b', 'sbx-cross', 'cr-cross', 'openai', 'cred_u1_openai', 'shared', ARRAY['/v1/chat/completions']::text[], 'active', now() + interval '1 hour');
		INSERT INTO git_sandbox_bindings(id, user_id, credential_id, namespace, sandbox_name, creation_id, host, repository_path, scope, state, expires_at) VALUES
			('gsb_u1', 'u1', 'cred_u1_gh', 'ns-a', 'sbx-1', 'cr-1', 'github.com', 'org/repo', 'user', 'bound', now() + interval '1 hour'),
			('gsb_u1_cross', 'u1', 'cred_u1_gh', 'ns-b', 'sbx-cross', 'cr-cross', 'github.com', 'org/repo', 'user', 'bound', now() + interval '1 hour');
		INSERT INTO tasks(id, user_id, namespace, workspace_name, prompt, status, idempotency_key, credential_id) VALUES
			('task_u1_openai', 'u1', 'ns-a', 'ws-1', 'p1', 'pending', 'idem-1', 'cred_u1_openai'),
			('task_u1_gh', 'u1', 'ns-a', 'ws-1', 'p2', 'pending', 'idem-2', 'cred_u1_gh'),
			('task_u1_cross', 'u1', 'ns-b', 'ws-cross', 'p3', 'pending', 'idem-3', 'cred_u1_openai');
	`); err != nil {
		t.Fatalf("seed pre-033 data: %v", err)
	}

	mig033, err := migrationFiles.ReadFile("migrations/033_namespace_only_credentials.sql")
	if err != nil {
		t.Fatalf("read 033: %v", err)
	}
	if _, err := conn.Exec(ctx, string(mig033)); err != nil {
		t.Fatalf("apply 033: %v", err)
	}

	assertMigratedCredentialState(t, ctx, conn)
}

func assertMigratedCredentialState(t *testing.T, ctx context.Context, conn *pgxpool.Conn) {
	t.Helper()
	var userScopedCount int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM service_credentials WHERE scope = 'user'`).Scan(&userScopedCount); err != nil {
		t.Fatalf("count user scope: %v", err)
	}
	if userScopedCount != 0 {
		t.Fatalf("expected 0 user-scoped credentials after 033, got %d", userScopedCount)
	}

	const wantNamespaceScope = "namespace"
	var openaiScope, openaiTarget string
	if err := conn.QueryRow(ctx, `SELECT scope, target_key FROM service_credentials WHERE id = 'cred_u1_openai'`).Scan(&openaiScope, &openaiTarget); err != nil {
		t.Fatalf("query preserved openai cred: %v", err)
	}
	if openaiScope != wantNamespaceScope || openaiTarget != "shared-cred_u1_open" {
		t.Fatalf("unexpected preserved openai cred: scope=%q target_key=%q", openaiScope, openaiTarget)
	}

	var longScope, longTarget string
	if err := conn.QueryRow(ctx, `SELECT scope, target_key FROM service_credentials WHERE id = 'cred_u1_long'`).Scan(&longScope, &longTarget); err != nil {
		t.Fatalf("query preserved long anthropic cred: %v", err)
	}
	if longScope != wantNamespaceScope || len(longTarget) > 63 {
		t.Fatalf("expected preserved long cred in namespace scope with len <= 63, got scope=%q len=%d (%q)", longScope, len(longTarget), longTarget)
	}

	var capOpenAIKey string
	if err := conn.QueryRow(ctx, `SELECT credential_key FROM broker_capabilities WHERE token_hash = '\xaa'::bytea`).Scan(&capOpenAIKey); err != nil {
		t.Fatalf("query openai capability: %v", err)
	}
	if capOpenAIKey != openaiTarget {
		t.Fatalf("expected openai capability key %q, got %q", openaiTarget, capOpenAIKey)
	}

	var gsbCredID, gsbScope string
	if err := conn.QueryRow(ctx, `SELECT credential_id, scope FROM git_sandbox_bindings WHERE id = 'gsb_u1'`).Scan(&gsbCredID, &gsbScope); err != nil {
		t.Fatalf("query git_sandbox_bindings: %v", err)
	}
	if gsbCredID != "cred_u2_gh" || gsbScope != wantNamespaceScope {
		t.Fatalf("expected git_sandbox_bindings migrated to (cred_u2_gh, namespace), got (%q, %q)", gsbCredID, gsbScope)
	}

	var taskOpenAICred, taskGHCred string
	if err := conn.QueryRow(ctx, `SELECT credential_id FROM tasks WHERE id = 'task_u1_openai'`).Scan(&taskOpenAICred); err != nil {
		t.Fatalf("query task_u1_openai: %v", err)
	}
	if taskOpenAICred != "cred_u1_openai" {
		t.Fatalf("expected task_u1_openai credential_id cred_u1_openai, got %q", taskOpenAICred)
	}
	if err := conn.QueryRow(ctx, `SELECT credential_id FROM tasks WHERE id = 'task_u1_gh'`).Scan(&taskGHCred); err != nil {
		t.Fatalf("query task_u1_gh: %v", err)
	}
	if taskGHCred != "cred_u2_gh" {
		t.Fatalf("expected task_u1_gh credential_id migrated to cred_u2_gh, got %q", taskGHCred)
	}

	var crossCapScope, crossCapNS, crossCapSandbox, crossCapCredID string
	if err := conn.QueryRow(ctx, `
		SELECT sc.scope, sc.namespace, sc.sandbox_name, sc.id
		FROM broker_capabilities bc
		JOIN service_credentials sc ON sc.id = bc.credential_id
		WHERE bc.token_hash = '\xbb'::bytea
	`).Scan(&crossCapScope, &crossCapNS, &crossCapSandbox, &crossCapCredID); err != nil {
		t.Fatalf("query cross-namespace capability: %v", err)
	}
	const wantSandboxScope = "sandbox"
	const wantCrossNS = "ns-b"
	if crossCapScope != wantSandboxScope || crossCapNS != wantCrossNS || crossCapSandbox != "sbx-cross" || crossCapCredID == "cred_sbx_cross_existing" {
		t.Fatalf("expected cross-namespace capability preserved as own sandbox copy in ns-b/sbx-cross, got (%q, %q, %q, %q)", crossCapScope, crossCapNS, crossCapSandbox, crossCapCredID)
	}

	var crossGSBScope, crossCredScope, crossCredNS string
	if err := conn.QueryRow(ctx, `
		SELECT gsb.scope, sc.scope, sc.namespace
		FROM git_sandbox_bindings gsb
		JOIN service_credentials sc ON sc.id = gsb.credential_id
		WHERE gsb.id = 'gsb_u1_cross'
	`).Scan(&crossGSBScope, &crossCredScope, &crossCredNS); err != nil {
		t.Fatalf("query cross-namespace git binding: %v", err)
	}
	if crossGSBScope != wantSandboxScope || crossCredScope != wantSandboxScope || crossCredNS != wantCrossNS {
		t.Fatalf("expected cross-namespace git binding preserved as sandbox in ns-b, got (%q, %q, %q)", crossGSBScope, crossCredScope, crossCredNS)
	}

	var crossTaskCredScope, crossTaskCredNS string
	if err := conn.QueryRow(ctx, `
		SELECT sc.scope, sc.namespace
		FROM tasks t
		JOIN service_credentials sc ON sc.id = t.credential_id
		WHERE t.id = 'task_u1_cross'
	`).Scan(&crossTaskCredScope, &crossTaskCredNS); err != nil {
		t.Fatalf("query cross-namespace task credential: %v", err)
	}
	if crossTaskCredScope != wantNamespaceScope || crossTaskCredNS != wantCrossNS {
		t.Fatalf("expected cross-namespace task credential preserved as namespace in ns-b, got (%q, %q)", crossTaskCredScope, crossTaskCredNS)
	}
}
