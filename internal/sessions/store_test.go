package sessions

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func TestSessionDefaults(t *testing.T) {
	s := &Session{
		ID:          "sess_test1",
		UserID:      "usr_123",
		Namespace:   "sbx-default",
		SandboxName: "test-sbx",
		Command:     []string{"echo", "hi"},
	}
	if s.WorkingDir != "" {
		t.Fatalf("expected empty WorkingDir initially")
	}
}

func setupPostgresSessionTest(t *testing.T) (*Store, string, string, string) {
	t.Helper()
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN is required for PostgreSQL integration tests")
	}
	ctx := t.Context()
	db, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to postgres: %v", err)
	}
	t.Cleanup(db.Close)

	if err := db.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	userID := "usr_session_test_" + time.Now().Format("150405.000000")
	userNs := "ns_" + userID
	sbxName := "sbx_" + userID
	_, _ = db.Pool.Exec(ctx, "INSERT INTO namespace_registry(name) VALUES($1) ON CONFLICT DO NOTHING", userNs)
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users(id,email,display_name,role,namespace) VALUES($1,$2,'Session Test','user',$3)", userID, userID+"@example.com", userNs); err != nil {
		t.Fatalf("create user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM sessions WHERE user_id=$1", userID)
		_, _ = db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE id=$1", userID)
	})

	return NewStore(db.Pool), userID, userNs, sbxName
}

func TestSessionsIntegrationPostgres(t *testing.T) {
	ctx := t.Context()
	sessStore, userID, userNs, sbxName := setupPostgresSessionTest(t)

	sessID := "sess_" + time.Now().Format("150405999")
	sbxUID := "uid-1"
	sess := &Session{
		ID:          sessID,
		UserID:      userID,
		Namespace:   userNs,
		SandboxName: sbxName,
		SandboxUID:  sbxUID,
		Command:     []string{"sh", "-c", "echo hello"},
		WorkingDir:  "/workspace",
		TTY:         true,
		State:       apiv1.SessionStatePending,
		Metadata:    map[string]string{"env": "test"},
	}

	if err := sessStore.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	retrieved, err := sessStore.GetSession(ctx, sessID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if retrieved.ID != sessID || retrieved.State != apiv1.SessionStatePending || retrieved.SandboxUID != sbxUID {
		t.Fatalf("unexpected retrieved session: %+v", retrieved)
	}
	if len(retrieved.Command) != 3 || retrieved.Command[2] != "echo hello" {
		t.Fatalf("unexpected retrieved command: %v", retrieved.Command)
	}
	if retrieved.Metadata["env"] != "test" {
		t.Fatalf("unexpected metadata: %v", retrieved.Metadata)
	}

	pid := 4242
	if err := sessStore.UpdateSessionState(ctx, sessID, apiv1.SessionStateRunning, nil, &pid); err != nil {
		t.Fatalf("UpdateSessionState to running failed: %v", err)
	}

	retrieved, err = sessStore.GetSession(ctx, sessID)
	if err != nil || retrieved.State != apiv1.SessionStateRunning || retrieved.PID == nil || *retrieved.PID != 4242 {
		t.Fatalf("unexpected state after running: %+v, err=%v", retrieved, err)
	}

	exitCode := 0
	if err := sessStore.UpdateSessionState(ctx, sessID, apiv1.SessionStateCompleted, &exitCode, nil); err != nil {
		t.Fatalf("UpdateSessionState to completed failed: %v", err)
	}

	retrieved, err = sessStore.GetSession(ctx, sessID)
	if err != nil || retrieved.State != apiv1.SessionStateCompleted || retrieved.ExitCode == nil || *retrieved.ExitCode != 0 {
		t.Fatalf("unexpected state after completed: %+v, err=%v", retrieved, err)
	}

	list, err := sessStore.ListSessions(ctx, userNs, sbxName, sbxUID)
	if err != nil {
		t.Fatalf("ListSessions failed: %v", err)
	}
	if len(list) != 1 || list[0].ID != sessID {
		t.Fatalf("unexpected list result: %+v", list)
	}

	// Test terminate active sessions
	sessID2 := sessID + "_2"
	sess2 := &Session{
		ID:          sessID2,
		UserID:      userID,
		Namespace:   userNs,
		SandboxName: sbxName,
		SandboxUID:  sbxUID,
		Command:     []string{"sleep", "10"},
		State:       apiv1.SessionStateRunning,
	}
	if err := sessStore.CreateSession(ctx, sess2); err != nil {
		t.Fatalf("CreateSession 2 failed: %v", err)
	}
	if err := sessStore.TerminateActiveSessionsForSandbox(ctx, userNs, sbxName, sbxUID); err != nil {
		t.Fatalf("TerminateActiveSessionsForSandbox failed: %v", err)
	}
	retrieved2, _ := sessStore.GetSession(ctx, sessID2)
	if retrieved2.State != apiv1.SessionStateTerminated {
		t.Fatalf("expected terminated state, got %s", retrieved2.State)
	}
}

func TestSessionsSandboxUIDIsolationPostgres(t *testing.T) {
	ctx := t.Context()
	sessStore, userID, userNs, sbxName := setupPostgresSessionTest(t)
	baseID := "sess_uid_" + time.Now().Format("150405999")

	for _, s := range []*Session{
		{ID: baseID + "_legacy", UserID: userID, Namespace: userNs, SandboxName: sbxName, SandboxUID: "", Command: []string{"sleep", "5"}, State: apiv1.SessionStateRunning},
		{ID: baseID + "_uid1", UserID: userID, Namespace: userNs, SandboxName: sbxName, SandboxUID: "uid-1", Command: []string{"sleep", "5"}, State: apiv1.SessionStateRunning},
		{ID: baseID + "_uid2", UserID: userID, Namespace: userNs, SandboxName: sbxName, SandboxUID: "uid-2", Command: []string{"sleep", "5"}, State: apiv1.SessionStateRunning},
	} {
		if err := sessStore.CreateSession(ctx, s); err != nil {
			t.Fatalf("CreateSession %s failed: %v", s.ID, err)
		}
	}

	recreatedList, err := sessStore.ListSessions(ctx, userNs, sbxName, "uid-2")
	if err != nil {
		t.Fatalf("ListSessions for uid-2 failed: %v", err)
	}
	if len(recreatedList) != 1 || recreatedList[0].ID != baseID+"_uid2" {
		t.Fatalf("expected only uid-2 session, got: %+v", recreatedList)
	}

	if err := sessStore.TerminateActiveSessionsForSandbox(ctx, userNs, sbxName, "uid-1"); err != nil {
		t.Fatalf("TerminateActiveSessionsForSandbox failed: %v", err)
	}
	uid1Sess, err := sessStore.GetSession(ctx, baseID+"_uid1")
	if err != nil || uid1Sess.State != apiv1.SessionStateTerminated {
		t.Fatalf("expected uid-1 session terminated, got %+v, err=%v", uid1Sess, err)
	}
	uid2Sess, err := sessStore.GetSession(ctx, baseID+"_uid2")
	if err != nil || uid2Sess.State != apiv1.SessionStateRunning {
		t.Fatalf("expected uid-2 session to remain running, got %+v, err=%v", uid2Sess, err)
	}
}
