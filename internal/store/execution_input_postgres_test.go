package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func seedInputRoutingFixture(t *testing.T, ctx context.Context, db *Postgres) (execID, reqID string) {
	t.Helper()
	suffix := time.Now().UTC().Format("20060102150405.000000")
	userID := "user-in-" + suffix
	ns := "tenant-in-" + suffix
	taskID := "task-in-" + suffix
	execID = "exec-in-" + suffix
	reqID = "req-in-" + suffix

	if _, err := db.Pool.Exec(ctx, `INSERT INTO users(id, namespace) VALUES ($1, $2) ON CONFLICT DO NOTHING`, userID, ns); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO tasks(id, user_id, namespace, prompt, status) VALUES ($1, $2, $3, 'test prompt', 'running')`, taskID, userID, ns); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO executions(id, task_id, namespace, attempt_number, status, pending_input_request_id) VALUES ($1, $2, $3, 1, 'waiting_for_input', $4)`, execID, taskID, ns, reqID); err != nil {
		t.Fatalf("seed execution: %v", err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = db.Pool.Exec(bg, `DELETE FROM execution_events WHERE execution_id = $1`, execID)
		_, _ = db.Pool.Exec(bg, `DELETE FROM executions WHERE id = $1`, execID)
		_, _ = db.Pool.Exec(bg, `DELETE FROM tasks WHERE id = $1`, taskID)
		_, _ = db.Pool.Exec(bg, `DELETE FROM users WHERE id = $1`, userID)
	})
	return execID, reqID
}

func assertInputOwnerOps(t *testing.T, ctx context.Context, db *Postgres, execID string) {
	t.Helper()
	if err := db.SetExecutionInputOwner(ctx, execID, "worker-a"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if err := db.ClearExecutionInputOwner(ctx, execID, "worker-stale"); err != nil {
		t.Fatalf("clear stale owner: %v", err)
	}
	owner, _, err := db.GetExecutionInputStatus(ctx, execID)
	if err != nil {
		t.Fatalf("get status: %v", err)
	}
	if owner != "worker-a" {
		t.Fatalf("expected worker-a to remain owner, got %q", owner)
	}
}

func assertInputRollbackNoNotify(t *testing.T, ctx context.Context, db *Postgres, listener *pgx.Conn, execID, reqID string) {
	t.Helper()
	if _, err := db.ConsumeAndNotifyExecutionInput(ctx, execID, "wrong-req", ExecutionEvent{
		Type: "input_response",
		Data: json.RawMessage(`{"request_id":"wrong-req"}`),
	}); !errors.Is(err, ErrInputNotWaiting) {
		t.Fatalf("expected ErrInputNotWaiting, got %v", err)
	}

	if _, err := db.ConsumeAndNotifyExecutionInput(ctx, execID, reqID, ExecutionEvent{
		Type: "input_response",
		Data: json.RawMessage(`{not-valid-json`),
	}); err == nil {
		t.Fatal("expected error for invalid JSONB event data")
	}
	var status, pending string
	if err := db.Pool.QueryRow(ctx, `SELECT status, pending_input_request_id FROM executions WHERE id = $1`, execID).Scan(&status, &pending); err != nil {
		t.Fatalf("check execution after rollback: %v", err)
	}
	if status != "waiting_for_input" || pending != reqID {
		t.Fatalf("rollback failed: status=%q pending=%q", status, pending)
	}
	noNotifCtx, noNotifCancel := context.WithTimeout(ctx, 100*time.Millisecond)
	_, waitErr := listener.WaitForNotification(noNotifCtx)
	noNotifCancel()
	if !errors.Is(waitErr, context.DeadlineExceeded) {
		t.Fatalf("expected no notification on rollback, got err=%v", waitErr)
	}
}

func assertLargeInputNotifyAndLookup(t *testing.T, ctx context.Context, db *Postgres, listener *pgx.Conn, execID, reqID string) {
	t.Helper()
	largeMsg := strings.Repeat("x", 32*1024)
	largeData, err := json.Marshal(map[string]any{
		"request_id": reqID,
		"decision":   "approve",
		"message":    largeMsg,
	})
	if err != nil {
		t.Fatalf("marshal large payload: %v", err)
	}
	res, err := db.ConsumeAndNotifyExecutionInput(ctx, execID, reqID, ExecutionEvent{
		Type: "input_response",
		Data: largeData,
	})
	if err != nil {
		t.Fatalf("ConsumeAndNotifyExecutionInput failed: %v", err)
	}
	if res.InputOwnerID != "worker-a" || res.Event.Seq != 1 {
		t.Fatalf("unexpected consume result: owner=%q seq=%d", res.InputOwnerID, res.Event.Seq)
	}

	notifCtx, notifCancel := context.WithTimeout(ctx, 2*time.Second)
	notif, err := listener.WaitForNotification(notifCtx)
	notifCancel()
	if err != nil {
		t.Fatalf("expected notification: %v", err)
	}
	if len(notif.Payload) >= 8000 {
		t.Fatalf("expected pointer-only notify payload << 8KB, got %d bytes", len(notif.Payload))
	}
	var ptr InputNotification
	if err := json.Unmarshal([]byte(notif.Payload), &ptr); err != nil {
		t.Fatalf("unmarshal pointer payload: %v", err)
	}
	if ptr.ExecID != execID || ptr.ReqID != reqID || ptr.EventSeq != res.Event.Seq {
		t.Fatalf("unexpected notification pointer: %+v", ptr)
	}

	if err := db.MarkExecutionInputDelivered(ctx, execID, 5); err != nil {
		t.Fatalf("mark delivered 5: %v", err)
	}
	if err := db.MarkExecutionInputDelivered(ctx, execID, 2); err != nil {
		t.Fatalf("mark delivered 2: %v", err)
	}
	_, deliveredSeq, err := db.GetExecutionInputStatus(ctx, execID)
	if err != nil {
		t.Fatalf("get status after deliver: %v", err)
	}
	if deliveredSeq != 5 {
		t.Fatalf("expected monotonic delivered_seq=5, got %d", deliveredSeq)
	}

	evBySeq, err := db.GetExecutionEventBySeq(ctx, execID, res.Event.Seq)
	if err != nil {
		t.Fatalf("GetExecutionEventBySeq: %v", err)
	}
	if len(evBySeq.Data) != len(largeData) {
		t.Fatalf("expected full event data len=%d, got %d", len(largeData), len(evBySeq.Data))
	}
	evByReq, err := db.FindInputResponseEvent(ctx, execID, reqID)
	if err != nil {
		t.Fatalf("FindInputResponseEvent: %v", err)
	}
	if evByReq.Seq != res.Event.Seq {
		t.Fatalf("expected seq=%d, got %d", res.Event.Seq, evByReq.Seq)
	}
}

func TestExecutionInputRoutingPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}

	ctx := t.Context()
	db, err := Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(db.Close)

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	execID, reqID := seedInputRoutingFixture(t, ctx, db)
	assertInputOwnerOps(t, ctx, db, execID)

	listener, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect listener: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close(context.Background()) })
	if _, err := listener.Exec(ctx, "LISTEN "+InputNotifyChannel); err != nil {
		t.Fatalf("listen: %v", err)
	}

	assertInputRollbackNoNotify(t, ctx, db, listener, execID, reqID)
	assertLargeInputNotifyAndLookup(t, ctx, db, listener, execID, reqID)
	assertStaleOwnerClearedOnConsume(t, ctx, db)
}

func assertStaleOwnerClearedOnConsume(t *testing.T, ctx context.Context, db *Postgres) {
	t.Helper()
	execID, reqID := seedInputRoutingFixture(t, ctx, db)
	if err := db.SetExecutionInputOwner(ctx, execID, "dead-worker"); err != nil {
		t.Fatalf("set owner: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE executions SET last_heartbeat_at = NOW() - INTERVAL '2 minutes' WHERE id = $1`, execID); err != nil {
		t.Fatalf("backdate heartbeat: %v", err)
	}
	res, err := db.ConsumeAndNotifyExecutionInput(ctx, execID, reqID, ExecutionEvent{
		Type: "input_response",
		Data: json.RawMessage(`{"request_id":"` + reqID + `","decision":"approve"}`),
	})
	if err != nil {
		t.Fatalf("ConsumeAndNotifyExecutionInput: %v", err)
	}
	if res.InputOwnerID != "" {
		t.Fatalf("expected stale owner to be cleared, got %q", res.InputOwnerID)
	}
	owner, _, err := db.GetExecutionInputStatus(ctx, execID)
	if err != nil {
		t.Fatalf("get status: %v", err)
	}
	if owner != "" {
		t.Fatalf("expected persisted owner to be empty, got %q", owner)
	}
}
