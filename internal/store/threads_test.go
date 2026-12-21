package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

const testHarnessCodex = "codex"

func TestThreadsLifecycleAndSerializationPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	ns := fmt.Sprintf("ns-thread-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name) VALUES($1, $2)`, ns, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	agentID := fmt.Sprintf("agent-thr-%d", time.Now().UnixNano())
	harnessCodex := testHarnessCodex
	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "Thread Agent",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	th, err := db.CreateThread(ctx, &Thread{
		ID:        fmt.Sprintf("thr-%d", time.Now().UnixNano()),
		Namespace: ns,
		UserID:    &userID,
		AgentID:   &agentID,
		Title:     "Debug session",
		Status:    ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	if th.AgentName == nil || *th.AgentName != "Thread Agent" {
		t.Fatalf("expected agentName 'Thread Agent', got %v", th.AgentName)
	}

	task1 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 1 prompt", 2)
	claim1 := mustClaimExecution(t, db, "worker-1")
	if claim1.TaskID != task1.ID || claim1.ThreadID == nil || *claim1.ThreadID != th.ID {
		t.Fatalf("expected claim1 for task1 on thread %s, got %+v", th.ID, claim1)
	}
	if err := db.DeleteThread(ctx, th.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict deleting active thread, got %v", err)
	}

	retryExecID := fmt.Sprintf("exec1-r2-%d", time.Now().UnixNano())
	retried, err := db.CompleteExecution(ctx, claim1.ID, ExecutionResult{Status: "failed", ErrorMessage: "transient"}, retryExecID)
	if err != nil || !retried {
		t.Fatalf("complete attempt 1: retried=%v err=%v", retried, err)
	}
	retryExec, err := db.GetExecution(ctx, retryExecID)
	if err != nil || retryExec.ThreadID == nil || *retryExec.ThreadID != th.ID {
		t.Fatalf("expected retry execution to preserve thread_id %s, got %+v err=%v", th.ID, retryExec, err)
	}

	claimRetry := mustClaimExecution(t, db, "worker-1")
	if claimRetry.ID != retryExecID {
		t.Fatalf("expected claim retry %s, got %s", retryExecID, claimRetry.ID)
	}

	task2 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 2 prompt", 1)
	if claimBlocked, err := db.ClaimNextExecution(ctx, "worker-2"); err != nil {
		t.Fatalf("claimBlocked: %v", err)
	} else if claimBlocked != nil && claimBlocked.TaskID == task2.ID {
		t.Fatalf("expected task2 to be serialized behind active task1 on thread %s", th.ID)
	}

	if _, err := db.CompleteExecution(ctx, claimRetry.ID, ExecutionResult{Status: "succeeded", Response: "Turn 1 answer"}, ""); err != nil {
		t.Fatalf("complete retry: %v", err)
	}

	claim2 := mustClaimExecution(t, db, "worker-2")
	if claim2.TaskID != task2.ID {
		t.Fatalf("expected task2 to be claimed after task1 finished, got %+v", claim2)
	}
	recent, err := db.ListRecentCompletedThreadTurns(ctx, th.ID, task2.ID, 10)
	if err != nil || len(recent) != 1 || recent[0].TaskID != task1.ID || recent[0].Response != "Turn 1 answer" {
		t.Fatalf("unexpected recent turns: %+v err=%v", recent, err)
	}

	if _, err := db.CompleteExecution(ctx, claim2.ID, ExecutionResult{Status: "succeeded", Response: "Turn 2 answer"}, ""); err != nil {
		t.Fatalf("complete task2: %v", err)
	}
	if err := db.DeleteThread(ctx, th.ID); err != nil {
		t.Fatalf("delete completed thread: %v", err)
	}
	if gotTask1, err := db.GetTask(ctx, task1.ID); err != nil || gotTask1.ThreadID != nil {
		t.Fatalf("expected task1.thread_id NULL after thread delete, got %+v err=%v", gotTask1, err)
	}
}

func TestThreadRetryPrecedesLaterQueuedTurnAndListThreadTurnsLimitPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	ns := fmt.Sprintf("ns-thread-retry-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name) VALUES($1, $2)`, ns, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	agentID := fmt.Sprintf("agent-thr-retry-%d", time.Now().UnixNano())
	harnessCodex := testHarnessCodex
	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "Retry Thread Agent",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	th, err := db.CreateThread(ctx, &Thread{
		ID:        fmt.Sprintf("thr-retry-%d", time.Now().UnixNano()),
		Namespace: ns,
		UserID:    &userID,
		AgentID:   &agentID,
		Title:     "Retry ordering",
		Status:    ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}

	// Turn 1 starts running; Turn 2 is queued BEFORE Turn 1 fails attempt 1 and schedules its retry.
	task1 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 1", 2)
	claim1 := mustClaimExecution(t, db, "worker-1")
	if claim1.TaskID != task1.ID {
		t.Fatalf("expected claim1 for task1, got %+v", claim1)
	}
	task2 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 2", 1)

	retryExecID := fmt.Sprintf("exec1-retry-%d", time.Now().UnixNano())
	retried, err := db.CompleteExecution(ctx, claim1.ID, ExecutionResult{Status: "failed", ErrorMessage: "transient"}, retryExecID)
	if err != nil || !retried {
		t.Fatalf("complete attempt 1: retried=%v err=%v", retried, err)
	}

	// Even though Turn 2's execution was created before Turn 1's retry execution,
	// ClaimNextExecution must claim Turn 1's retry before Turn 2.
	claimRetry := mustClaimExecution(t, db, "worker-1")
	if claimRetry.ID != retryExecID || claimRetry.TaskID != task1.ID {
		t.Fatalf("expected Turn 1 retry (%s / %s) before Turn 2 (%s), got %+v", retryExecID, task1.ID, task2.ID, claimRetry)
	}
	if _, err := db.CompleteExecution(ctx, claimRetry.ID, ExecutionResult{Status: "succeeded", Response: "Turn 1 ok"}, ""); err != nil {
		t.Fatalf("complete retry: %v", err)
	}

	claim2 := mustClaimExecution(t, db, "worker-2")
	if claim2.TaskID != task2.ID {
		t.Fatalf("expected Turn 2 (%s) after Turn 1 completed, got %+v", task2.ID, claim2)
	}
	if _, err := db.CompleteExecution(ctx, claim2.ID, ExecutionResult{Status: "succeeded", Response: "Turn 2 ok"}, ""); err != nil {
		t.Fatalf("complete task2: %v", err)
	}

	task3 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 3", 1)
	claim3 := mustClaimExecution(t, db, "worker-1")
	if _, err := db.CompleteExecution(ctx, claim3.ID, ExecutionResult{Status: "succeeded", Response: "Turn 3 ok"}, ""); err != nil {
		t.Fatalf("complete task3: %v", err)
	}

	// ListThreadTurns with limit=2 on 3 turns must return the latest 2 turns in chronological order.
	turns, err := db.ListThreadTurns(ctx, th.ID, 2)
	if err != nil {
		t.Fatalf("list thread turns: %v", err)
	}
	if len(turns) != 2 {
		t.Fatalf("expected 2 turns, got %d (%+v)", len(turns), turns)
	}
	if turns[0].TaskID != task2.ID || turns[1].TaskID != task3.ID {
		t.Fatalf("expected latest 2 turns [%s, %s] in chronological order, got [%s, %s]", task2.ID, task3.ID, turns[0].TaskID, turns[1].TaskID)
	}
}

func mustCreateThreadTask(t *testing.T, db *Postgres, userID, ns, threadID, agentID, prompt string, maxAttempts int) *Task {
	t.Helper()
	task, isNew, err := db.CreateTask(t.Context(), &Task{
		ID:             fmt.Sprintf("task-%d", time.Now().UnixNano()),
		UserID:         userID,
		Namespace:      ns,
		ThreadID:       &threadID,
		AgentID:        &agentID,
		Prompt:         prompt,
		IdempotencyKey: fmt.Sprintf("idem-%d", time.Now().UnixNano()),
		MaxAttempts:    maxAttempts,
	}, fmt.Sprintf("exec-%d", time.Now().UnixNano()))
	if err != nil || !isNew {
		t.Fatalf("create task %q: isNew=%v err=%v", prompt, isNew, err)
	}
	return task
}

func mustClaimExecution(t *testing.T, db *Postgres, workerID string) *Execution {
	t.Helper()
	claim, err := db.ClaimNextExecution(t.Context(), workerID)
	if err != nil || claim == nil {
		t.Fatalf("claim execution (%s): claim=%+v err=%v", workerID, claim, err)
	}
	return claim
}

func TestAgentMemoriesAPIPutListDeletePostgres(t *testing.T) {
	db, _ := newTasksTestDatabase(t)
	ctx := t.Context()

	ns := fmt.Sprintf("ns-mem-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name) VALUES($1, $2)`, ns, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	agentID := fmt.Sprintf("agent-mem-%d", time.Now().UnixNano())
	harnessCodex := testHarnessCodex
	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "Memory Agent",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	if _, err := db.PutAgentMemory(ctx, agentID, ns, "", "bad/key", "val"); err == nil {
		t.Fatalf("expected invalid key with '/' to be rejected")
	}

	m1, err := db.PutAgentMemory(ctx, agentID, ns, "", "style", "Use table-driven tests")
	if err != nil {
		t.Fatalf("put global memory: %v", err)
	}
	if m1.Key != "style" || m1.WorkspaceName != "" {
		t.Fatalf("unexpected global memory: %+v", m1)
	}

	if _, err := db.PutAgentMemory(ctx, agentID, ns, "ws-a", "repo-note", "Run go test ./..."); err != nil {
		t.Fatalf("put workspace memory: %v", err)
	}

	all, err := db.ListAgentMemoriesForAPI(ctx, agentID, ns, "", false, 200)
	if err != nil || len(all) != 2 {
		t.Fatalf("expected 2 memories, got %d err=%v", len(all), err)
	}
	globalOnly, err := db.ListAgentMemoriesForAPI(ctx, agentID, ns, "", true, 200)
	if err != nil || len(globalOnly) != 1 || globalOnly[0].Key != "style" {
		t.Fatalf("expected 1 global memory, got %+v err=%v", globalOnly, err)
	}

	if err := db.DeleteAgentMemory(ctx, agentID, ns, "", "style"); err != nil {
		t.Fatalf("delete memory: %v", err)
	}
	if err := db.DeleteAgentMemory(ctx, agentID, ns, "", "style"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
}

func TestThreadWarmStateMachinePostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	ns := fmt.Sprintf("ns-warm-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name) VALUES($1, $2)`, ns, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	agentID := fmt.Sprintf("agent-warm-%d", time.Now().UnixNano())
	harnessCodex := testHarnessCodex
	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "Warm Agent",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	th, err := db.CreateThread(ctx, &Thread{
		ID:            fmt.Sprintf("thr-warm-%d", time.Now().UnixNano()),
		Namespace:     ns,
		UserID:        &userID,
		AgentID:       &agentID,
		WorkspaceName: "ws-warm",
		Status:        ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	if th.WarmState != ThreadWarmStateNone {
		t.Fatalf("expected initial warm_state none, got %q", th.WarmState)
	}

	task1 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 1", 1)
	claim1 := mustClaimExecution(t, db, "worker-1")
	if claim1.TaskID != task1.ID {
		t.Fatalf("expected task1 claim, got %s", claim1.TaskID)
	}
	if err := db.SetThreadRunningTurn(ctx, th.ID, "sbx-warm-1"); err != nil {
		t.Fatalf("SetThreadRunningTurn: %v", err)
	}
	if err := db.DeleteThread(ctx, th.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict deleting running_turn thread, got %v", err)
	}
	if _, err := db.CompleteExecution(ctx, claim1.ID, ExecutionResult{Status: "succeeded", Response: "ok"}, ""); err != nil {
		t.Fatalf("CompleteExecution: %v", err)
	}

	got, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread: %v", err)
	}
	if got.WarmState != ThreadWarmStateIdleWarm || got.WarmSandboxName != "sbx-warm-1" || got.IdleExpiresAt == nil {
		t.Fatalf("expected idle_warm with sbx-warm-1 and idle_expires_at, got %+v", got)
	}

	// Preemptive workspace claim should transition idle_warm -> suspending.
	preempted, err := db.ClaimIdleWarmThreadsOnWorkspace(ctx, ns, "ws-warm", "other-thread")
	if err != nil || len(preempted) != 1 || preempted[0].ID != th.ID {
		t.Fatalf("expected 1 preempted thread, got %+v err=%v", preempted, err)
	}
	if err := db.CompleteThreadSuspend(ctx, th.ID, true); err != nil {
		t.Fatalf("CompleteThreadSuspend: %v", err)
	}

	gotSleeping, err := db.GetThread(ctx, th.ID)
	if err != nil || gotSleeping.WarmState != ThreadWarmStateSleeping {
		t.Fatalf("expected sleeping state, got %+v err=%v", gotSleeping, err)
	}

	delNS, delSbx, err := db.DeleteThreadWithSandbox(ctx, th.ID)
	if err != nil || delNS != ns || delSbx != "sbx-warm-1" {
		t.Fatalf("DeleteThreadWithSandbox got (%q, %q, %v)", delNS, delSbx, err)
	}
}

func TestCompleteExecutionResetsThreadWarmStateOnCancelledAndBudgetExceeded(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	ns := fmt.Sprintf("ns-cancel-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name) VALUES($1, $2)`, ns, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	agentID := fmt.Sprintf("agent-cancel-%d", time.Now().UnixNano())
	harnessCodex := testHarnessCodex
	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "Cancel Agent",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	th, err := db.CreateThread(ctx, &Thread{
		ID:            fmt.Sprintf("thr-cancel-%d", time.Now().UnixNano()),
		Namespace:     ns,
		UserID:        &userID,
		AgentID:       &agentID,
		WorkspaceName: "ws-cancel",
		Status:        ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	// Case 1: Cancelled execution while thread is waking/running_turn with a warm sandbox attached.
	task1 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 1", 1)
	claim1 := mustClaimExecution(t, db, "worker-1")
	if claim1.TaskID != task1.ID {
		t.Fatalf("expected task1 claim, got %s", claim1.TaskID)
	}
	if err := db.SetThreadRunningTurn(ctx, th.ID, "sbx-warm-cancel"); err != nil {
		t.Fatalf("SetThreadRunningTurn: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE threads SET harness_session_id = 'session-before-cancel', session_fingerprint = 'fingerprint-before-cancel' WHERE id = $1`, th.ID); err != nil {
		t.Fatalf("set existing harness session: %v", err)
	}
	if err := db.CancelTask(ctx, task1.ID); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	if _, err := db.CompleteExecution(ctx, claim1.ID, ExecutionResult{Status: "cancelled"}, ""); err != nil {
		t.Fatalf("CompleteExecution (cancelled): %v", err)
	}
	got1, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after cancel: %v", err)
	}
	if got1.WarmState != ThreadWarmStateIdleWarm || got1.IdleExpiresAt == nil {
		t.Fatalf("expected idle_warm with idle_expires_at after cancelled turn, got %+v", got1)
	}
	if got1.HarnessSessionID != "session-before-cancel" || got1.SessionFingerprint != "fingerprint-before-cancel" {
		t.Fatalf("cancelled turn cleared the existing harness session: %+v", got1)
	}

	// Case 2: Budget-exceeded execution while thread is waking without a warm sandbox attached.
	if err := db.ClearThreadWarmSandbox(ctx, th.ID); err != nil {
		t.Fatalf("ClearThreadWarmSandbox: %v", err)
	}
	task2 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 2", 2)
	claim2 := mustClaimExecution(t, db, "worker-1")
	if claim2.TaskID != task2.ID {
		t.Fatalf("expected task2 claim, got %s", claim2.TaskID)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE threads SET warm_state = 'waking', warm_sandbox_name = '' WHERE id = $1`, th.ID); err != nil {
		t.Fatalf("set thread waking: %v", err)
	}
	if _, err := db.MarkTaskBudgetExceeded(ctx, task2.ID, "cost limit exceeded"); err != nil {
		t.Fatalf("MarkTaskBudgetExceeded: %v", err)
	}
	if _, err := db.CompleteExecution(ctx, claim2.ID, ExecutionResult{Status: "failed", Response: "partial"}, ""); err != nil {
		t.Fatalf("CompleteExecution (budget exceeded): %v", err)
	}
	got2, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after budget exceeded: %v", err)
	}
	if got2.WarmState != ThreadWarmStateNone || got2.IdleExpiresAt != nil {
		t.Fatalf("expected warm_state none after budget-exceeded turn without sandbox, got %+v", got2)
	}
}

func TestFailedThreadTurnInvalidatesSessionCoverage(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()
	ns := fmt.Sprintf("ns-thread-gap-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name) VALUES($1, $2)`, ns, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})
	agentID := fmt.Sprintf("agent-thread-gap-%d", time.Now().UnixNano())
	harness := testHarnessCodex
	if err := db.CreateAgent(ctx, &Agent{ID: agentID, Name: "Gap Agent", HarnessID: &harness,
		OwnerKind: "namespace", OwnerNamespace: ns, Enabled: true}); err != nil {
		t.Fatalf("create agent: %v", err)
	}
	thread, err := db.CreateThread(ctx, &Thread{ID: fmt.Sprintf("thr-gap-%d", time.Now().UnixNano()),
		Namespace: ns, UserID: &userID, AgentID: &agentID, WorkspaceName: "ws-gap", Status: ThreadStatusActive})
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	_ = mustCreateThreadTask(t, db, userID, ns, thread.ID, agentID, "first turn", 1)
	firstClaim := mustClaimExecution(t, db, "worker-gap")
	if _, err := db.CompleteExecution(ctx, firstClaim.ID, ExecutionResult{Status: "succeeded", Response: "first answer",
		HarnessSessionID: "native-session", SessionFingerprint: "coverage-1"}, ""); err != nil {
		t.Fatalf("complete first turn: %v", err)
	}
	failed := mustCreateThreadTask(t, db, userID, ns, thread.ID, agentID, "turn missed before harness", 1)
	failedClaim := mustClaimExecution(t, db, "worker-gap")
	if failedClaim.TaskID != failed.ID {
		t.Fatalf("claimed task %s, want failed turn %s", failedClaim.TaskID, failed.ID)
	}
	if err := db.SetThreadRunningTurn(ctx, thread.ID, "sbx-gap"); err != nil {
		t.Fatalf("set running turn: %v", err)
	}
	if _, err := db.CompleteExecution(ctx, failedClaim.ID, ExecutionResult{Status: "failed", ErrorMessage: "credential unavailable"}, ""); err != nil {
		t.Fatalf("complete failed turn: %v", err)
	}
	got, err := db.GetThread(ctx, thread.ID)
	if err != nil {
		t.Fatalf("get thread: %v", err)
	}
	if got.HarnessSessionID != "native-session" || got.SessionFingerprint != "" {
		t.Fatalf("session coverage after failed turn = (%q, %q), want retained ID and cleared fingerprint", got.HarnessSessionID, got.SessionFingerprint)
	}
	turns, err := db.ListRecentCompletedThreadTurns(ctx, thread.ID, "", 10)
	if err != nil {
		t.Fatalf("list reconstructed turns: %v", err)
	}
	if len(turns) != 2 || turns[1].Prompt != "turn missed before harness" || turns[1].Status != statusFailed {
		t.Fatalf("reconstructed turns = %+v, want failed turn in history", turns)
	}
	_ = mustCreateThreadTask(t, db, userID, ns, thread.ID, agentID, "next turn", 1)
}

func TestCompleteExecutionTerminalDoesNotReleaseActiveRetryTurn(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	ns := fmt.Sprintf("ns-reap-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name) VALUES($1, $2)`, ns, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	agentID := fmt.Sprintf("agent-reap-%d", time.Now().UnixNano())
	harnessCodex := testHarnessCodex
	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "Reap Agent",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	th, err := db.CreateThread(ctx, &Thread{
		ID:            fmt.Sprintf("thr-reap-%d", time.Now().UnixNano()),
		Namespace:     ns,
		UserID:        &userID,
		AgentID:       &agentID,
		WorkspaceName: "ws-reap",
		Status:        ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	task := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 1", 1)
	if _, err := db.Pool.Exec(ctx, `UPDATE tasks SET max_attempts = 2 WHERE id = $1`, task.ID); err != nil {
		t.Fatalf("update max_attempts: %v", err)
	}

	claim1 := mustClaimExecution(t, db, "worker-1")
	if err := db.SetThreadRunningTurn(ctx, th.ID, "sbx-warm-reap"); err != nil {
		t.Fatalf("SetThreadRunningTurn: %v", err)
	}

	// Simulate worker-1 heartbeat timeout and orphan reaping, which marks claim1 failed and schedules retry.
	if _, err := db.Pool.Exec(ctx, `UPDATE executions SET last_heartbeat_at = NOW() - interval '10 minutes' WHERE id = $1`, claim1.ID); err != nil {
		t.Fatalf("backdate heartbeat: %v", err)
	}
	orphans, err := db.ReapOrphanExecutions(ctx, 1*time.Minute)
	if err != nil || len(orphans) != 1 {
		t.Fatalf("ReapOrphanExecutions: orphans=%d err=%v", len(orphans), err)
	}
	if orphans[0].ThreadID == nil || *orphans[0].ThreadID != th.ID {
		t.Fatalf("expected orphan ThreadID=%q, got %v", th.ID, orphans[0].ThreadID)
	}

	// Reaped thread with a sandbox must transition to suspending and block retry claim until cleanup completes.
	gotAfterReap, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after reap: %v", err)
	}
	if gotAfterReap.WarmState != ThreadWarmStateSuspending {
		t.Fatalf("expected warm_state %q after reap, got %q", ThreadWarmStateSuspending, gotAfterReap.WarmState)
	}
	if blocked, err := db.ClaimNextExecution(ctx, "worker-2"); err != nil {
		t.Fatalf("ClaimNextExecution while suspending: %v", err)
	} else if blocked != nil {
		t.Fatalf("expected retry claim to be fenced while thread is suspending, got %s", blocked.ID)
	}

	if err := db.CompleteThreadSuspend(ctx, th.ID, false); err != nil {
		t.Fatalf("CompleteThreadSuspend after orphan cleanup: %v", err)
	}

	// Worker-2 claims the retry execution and starts running the turn.
	claim2 := mustClaimExecution(t, db, "worker-2")
	if claim2.ID == claim1.ID {
		t.Fatalf("expected retry execution, got same execution %s", claim2.ID)
	}
	if err := db.SetThreadRunningTurn(ctx, th.ID, "sbx-warm-reap"); err != nil {
		t.Fatalf("SetThreadRunningTurn retry: %v", err)
	}

	// Stale worker-1 calls CompleteExecution for terminal claim1; it must not reset worker-2's running_turn.
	if _, err := db.CompleteExecution(ctx, claim1.ID, ExecutionResult{Status: "succeeded", Response: "late"}, ""); err != nil {
		t.Fatalf("CompleteExecution (stale claim1): %v", err)
	}
	got, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after stale CompleteExecution: %v", err)
	}
	if got.WarmState != ThreadWarmStateRunningTurn {
		t.Fatalf("expected warm_state to remain %q while retry is running, got %q", ThreadWarmStateRunningTurn, got.WarmState)
	}

	// Completing the active retry execution should release the thread back to idle_warm.
	if _, err := db.CompleteExecution(ctx, claim2.ID, ExecutionResult{Status: "succeeded", Response: "ok"}, ""); err != nil {
		t.Fatalf("CompleteExecution (claim2): %v", err)
	}
	gotAfterRetry, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after claim2 CompleteExecution: %v", err)
	}
	if gotAfterRetry.WarmState != ThreadWarmStateIdleWarm {
		t.Fatalf("expected warm_state %q after retry completes, got %q", ThreadWarmStateIdleWarm, gotAfterRetry.WarmState)
	}
}

func TestRecoverStuckSuspendingThreadsExclusiveClaimPostgres(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()

	ns := fmt.Sprintf("ns-recover-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry(name, display_name) VALUES($1, $2)`, ns, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	th, err := db.CreateThread(ctx, &Thread{
		ID:            fmt.Sprintf("thr-recover-%d", time.Now().UnixNano()),
		Namespace:     ns,
		UserID:        &userID,
		WorkspaceName: "ws-recover",
		Status:        ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	if _, err := db.Pool.Exec(ctx, `
		UPDATE threads
		SET warm_state = 'suspending',
		    warm_sandbox_name = 'sbx-stuck',
		    updated_at = NOW() - interval '2 minutes'
		WHERE id = $1
	`, th.ID); err != nil {
		t.Fatalf("mark thread suspending: %v", err)
	}

	first, err := db.RecoverStuckSuspendingThreads(ctx, 30*time.Second)
	if err != nil {
		t.Fatalf("first RecoverStuckSuspendingThreads: %v", err)
	}
	if len(first) != 1 || first[0].ID != th.ID {
		t.Fatalf("expected 1 claimed thread %s, got %+v", th.ID, first)
	}

	second, err := db.RecoverStuckSuspendingThreads(ctx, 30*time.Second)
	if err != nil {
		t.Fatalf("second RecoverStuckSuspendingThreads: %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("expected 0 claimed threads on immediate second call, got %+v", second)
	}
}

func TestCancelAndBudgetExceededReleaseWarmStateAndPendingInput(t *testing.T) {
	db, userID := newTasksTestDatabase(t)
	ctx := t.Context()
	ns := fmt.Sprintf("ns-cancel-release-%d", time.Now().UnixNano())
	if _, err := db.Pool.Exec(ctx, `INSERT INTO namespace_registry (name, display_name) VALUES ($1, $1)`, ns); err != nil {
		t.Fatalf("insert namespace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), `DELETE FROM namespace_registry WHERE name = $1`, ns)
	})

	agentID := fmt.Sprintf("agt-cancel-release-%d", time.Now().UnixNano())
	harnessCodex := testHarnessCodex
	if err := db.CreateAgent(ctx, &Agent{
		ID:             agentID,
		Name:           "Cancel Release Agent",
		HarnessID:      &harnessCodex,
		OwnerKind:      "namespace",
		OwnerNamespace: ns,
		Enabled:        true,
	}); err != nil {
		t.Fatalf("create agent: %v", err)
	}

	th, err := db.CreateThread(ctx, &Thread{
		ID:            fmt.Sprintf("thr-cancel-release-%d", time.Now().UnixNano()),
		Namespace:     ns,
		UserID:        &userID,
		AgentID:       &agentID,
		WorkspaceName: "ws-cancel-release",
		Status:        ThreadStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}

	task1 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 1", 1)
	claim1 := mustClaimExecution(t, db, "worker-1")
	if err := db.SetThreadRunningTurn(ctx, th.ID, "sbx-cancel-release"); err != nil {
		t.Fatalf("SetThreadRunningTurn: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		UPDATE executions
		SET status = 'waiting_for_input', pending_input_request_id = 'req-0'
		WHERE id = $1
	`, claim1.ID); err != nil {
		t.Fatalf("set waiting_for_input: %v", err)
	}

	// CancelTask alone (without CompleteExecution, as happens after detach) must unblock the thread.
	if err := db.CancelTask(ctx, task1.ID); err != nil {
		t.Fatalf("CancelTask: %v", err)
	}
	gotExec, err := db.GetExecution(ctx, claim1.ID)
	if err != nil {
		t.Fatalf("GetExecution: %v", err)
	}
	if gotExec.PendingInputRequestID != "" {
		t.Fatalf("expected cleared pending_input_request_id after cancel, got %q", gotExec.PendingInputRequestID)
	}
	gotTh, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread: %v", err)
	}
	if gotTh.WarmState != ThreadWarmStateIdleWarm || gotTh.IdleExpiresAt == nil {
		t.Fatalf("expected idle_warm immediately after CancelTask, got %+v", gotTh)
	}

	// Follow-up turn must be claimable immediately, and MarkTaskBudgetExceeded must also release it.
	task2 := mustCreateThreadTask(t, db, userID, ns, th.ID, agentID, "Turn 2", 2)
	claim2 := mustClaimExecution(t, db, "worker-2")
	if claim2.TaskID != task2.ID {
		t.Fatalf("expected follow-up task %s to be claimed, got %s", task2.ID, claim2.TaskID)
	}
	if err := db.SetThreadRunningTurn(ctx, th.ID, "sbx-cancel-release"); err != nil {
		t.Fatalf("SetThreadRunningTurn (turn 2): %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `
		UPDATE executions
		SET status = 'waiting_for_input', pending_input_request_id = 'req-1'
		WHERE id = $1
	`, claim2.ID); err != nil {
		t.Fatalf("set waiting_for_input (turn 2): %v", err)
	}
	if _, err := db.MarkTaskBudgetExceeded(ctx, task2.ID, "cost limit exceeded"); err != nil {
		t.Fatalf("MarkTaskBudgetExceeded: %v", err)
	}
	gotExec2, err := db.GetExecution(ctx, claim2.ID)
	if err != nil {
		t.Fatalf("GetExecution (turn 2): %v", err)
	}
	if gotExec2.PendingInputRequestID != "" {
		t.Fatalf("expected cleared pending_input_request_id after budget exceeded, got %q", gotExec2.PendingInputRequestID)
	}
	gotTh2, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread (turn 2): %v", err)
	}
	if gotTh2.WarmState != ThreadWarmStateIdleWarm || gotTh2.IdleExpiresAt == nil {
		t.Fatalf("expected idle_warm immediately after MarkTaskBudgetExceeded, got %+v", gotTh2)
	}

	// ReapOrphanExecutions must self-heal a thread stuck in running_turn with no active execution.
	if _, err := db.Pool.Exec(ctx, `
		UPDATE threads
		SET warm_state = 'running_turn', idle_expires_at = NULL, updated_at = NOW() - interval '2 minutes'
		WHERE id = $1
	`, th.ID); err != nil {
		t.Fatalf("simulate stuck running_turn: %v", err)
	}
	if _, err := db.ReapOrphanExecutions(ctx, 5*time.Minute); err != nil {
		t.Fatalf("ReapOrphanExecutions: %v", err)
	}
	healed, err := db.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatalf("GetThread after reap: %v", err)
	}
	if healed.WarmState != ThreadWarmStateIdleWarm || healed.IdleExpiresAt == nil {
		t.Fatalf("expected ReapOrphanExecutions to heal stuck running_turn to idle_warm, got %+v", healed)
	}
}
