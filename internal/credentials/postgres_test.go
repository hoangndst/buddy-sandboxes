package credentials

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

func newCredentialTestDatabase(t *testing.T) (*store.Postgres, string, *KeySet) {
	t.Helper()
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN is required for PostgreSQL integration tests")
	}
	ctx := t.Context()
	db, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatal("connect to the test PostgreSQL database")
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	userID, err := randomCredentialID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO users(id,email,display_name,role) VALUES($1,$2,'Credential test','admin')", userID, userID+"@example.com"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Pool.Exec(context.WithoutCancel(ctx), "DELETE FROM users WHERE id=$1", userID); err != nil {
			t.Error(err)
		}
	})
	return db, userID, &KeySet{activeVersion: 1, keys: map[int][]byte{1: make([]byte, 32)}}
}

func TestCleanupGitBindingPreservesReplacement(t *testing.T) {
	db, userID, keys := newCredentialTestDatabase(t)
	ctx := t.Context()
	git := NewGitStore(db.Pool, keys)
	const rawURL = "https://github.com/example/test.git"
	const name = "recreated"
	repo, err := ParseGitHubRepository(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := git.Set(ctx, userID, rawURL, ScopeSandbox, name, "test-token"); err != nil {
		t.Fatal(err)
	}
	old, found, err := git.PrepareBinding(ctx, userID, userID, name, "first", repo)
	if err != nil || !found {
		t.Fatalf("prepare original binding: found=%t, err=%v", found, err)
	}
	if err := git.Bind(ctx, old.ID, "old-uid"); err != nil {
		t.Fatal(err)
	}

	replacement, found, err := git.PrepareBinding(ctx, userID, userID, name, "second", repo)
	if err != nil || !found || replacement.CredentialID != old.CredentialID {
		t.Fatalf("prepare replacement binding for the same credential: found=%t, err=%v", found, err)
	}
	if err := git.CleanupBinding(ctx, old.ID, userID, name, "old-uid", "first"); err != nil {
		t.Fatal(err)
	}
	if err := git.Bind(ctx, replacement.ID, "new-uid"); err != nil {
		t.Fatalf("bind replacement after cleanup: %v", err)
	}
	remaining, err := git.List(ctx, userID)
	if err != nil || len(remaining) != 1 {
		t.Fatalf("list credentials after original cleanup: count=%d, err=%v", len(remaining), err)
	}
	if err := git.CleanupBinding(ctx, replacement.ID, userID, name, "new-uid", "second"); err != nil {
		t.Fatal(err)
	}
	remaining, err = git.List(ctx, userID)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("list credentials after final cleanup: count=%d, err=%v", len(remaining), err)
	}
}

func TestStoreProviderCredentialOptionsPostgres(t *testing.T) {
	db, userID, keys := newCredentialTestDatabase(t)
	providers := NewStore(db.Pool, keys)
	for _, tc := range []struct{ scope, sandbox string }{
		{scope: ScopeUser},
		{scope: ScopeSandbox, sandbox: "workspace"},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			ctx := t.Context()
			if err := providers.Set(ctx, userID, ServiceOpenAI, tc.scope, tc.sandbox, "initial-token", Options{Name: "primary"}); err != nil {
				t.Fatalf("create credential without options: %v", err)
			}
			initial, err := providers.GetRecordForSandbox(ctx, userID, ServiceOpenAI, tc.sandbox, "primary")
			if want := (Record{Key: "initial-token"}); err != nil || initial != want {
				t.Fatalf("read credential without options: %v", err)
			}
			opts := Options{Name: "primary", BaseURL: "https://api.openai.com/v1", DefaultModel: "test-model", AuthType: "bearer"}
			if err := providers.Set(ctx, userID, ServiceOpenAI, tc.scope, tc.sandbox, "updated-token", opts); err != nil {
				t.Fatalf("update credential with options: %v", err)
			}
			want := Record{Key: "updated-token", BaseURL: opts.BaseURL, DefaultModel: opts.DefaultModel, AuthType: opts.AuthType}
			updated, err := providers.GetRecordForSandbox(ctx, userID, ServiceOpenAI, tc.sandbox, "primary")
			if err != nil || updated != want {
				t.Fatalf("read updated credential with options: %v", err)
			}
			if err := providers.Set(ctx, userID, ServiceOpenAI, tc.scope, tc.sandbox, "rotated-token", Options{Name: "primary"}); err != nil {
				t.Fatalf("rotate credential without options: %v", err)
			}
			want.Key = "rotated-token"
			rotated, err := providers.GetRecordForSandbox(ctx, userID, ServiceOpenAI, tc.sandbox, "primary")
			if err != nil || rotated != want {
				t.Fatalf("read rotated credential with retained options: %v", err)
			}
		})
	}
}

func TestStoreNamedProviderCredentialsPostgres(t *testing.T) {
	db, userID, keys := newCredentialTestDatabase(t)
	providers := NewStore(db.Pool, keys)
	ctx := t.Context()

	// Unnamed credentials are rejected.
	if err := providers.Set(ctx, userID, ServiceOpenAI, ScopeUser, "", "sk-unnamed"); err == nil {
		t.Fatal("expected error for unnamed credential")
	}

	defaultOpts := Options{Name: "primary", BaseURL: "https://api.openai.com/v1", DefaultModel: "gpt-4o"}
	if err := providers.Set(ctx, userID, ServiceOpenAI, ScopeUser, "", "sk-default", defaultOpts); err != nil {
		t.Fatalf("store primary credential: %v", err)
	}
	xaiOpts := Options{Name: "xai", BaseURL: "https://api.x.ai/v1", DefaultModel: "grok-3", AuthType: "bearer"}
	if err := providers.Set(ctx, userID, ServiceOpenAI, ScopeUser, "", "xai-user-key", xaiOpts); err != nil {
		t.Fatalf("store named user credential: %v", err)
	}
	xaiSandboxOpts := Options{Name: "xai", BaseURL: "https://api.x.ai/v1", DefaultModel: "grok-3-mini"}
	if err := providers.Set(ctx, userID, ServiceOpenAI, ScopeSandbox, "box-1", "xai-sandbox-key", xaiSandboxOpts); err != nil {
		t.Fatalf("store named sandbox credential: %v", err)
	}

	// Primary credential remains intact and does not collide with other named credentials.
	defRec, err := providers.GetRecordForSandbox(ctx, userID, ServiceOpenAI, "box-1", "primary")
	if err != nil || defRec.Key != "sk-default" || defRec.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("primary record = %+v, err=%v", defRec, err)
	}

	// Named sandbox override wins over named user credential for box-1.
	xaiBox1, err := providers.GetRecordForSandbox(ctx, userID, ServiceOpenAI, "box-1", "xai")
	if err != nil || xaiBox1.Key != "xai-sandbox-key" || xaiBox1.DefaultModel != "grok-3-mini" {
		t.Fatalf("xai box-1 record = %+v, err=%v", xaiBox1, err)
	}

	// Other sandboxes fall back to named user credential.
	xaiBox2, err := providers.GetRecordForSandbox(ctx, userID, ServiceOpenAI, "box-2", "xai")
	if err != nil || xaiBox2.Key != "xai-user-key" || xaiBox2.DefaultModel != "grok-3" {
		t.Fatalf("xai box-2 record = %+v, err=%v", xaiBox2, err)
	}

	// Missing named credential returns false / error instead of falling back.
	hasMissing, err := providers.HasForSandbox(ctx, userID, ServiceOpenAI, "box-1", "nonexistent")
	if err != nil || hasMissing {
		t.Fatalf("HasForSandbox(nonexistent) = %v, err=%v", hasMissing, err)
	}

	// List returns credentials with ID and Name populated.
	listed, err := providers.List(ctx, userID)
	if err != nil || len(listed) != 3 {
		t.Fatalf("List len=%d, err=%v", len(listed), err)
	}
	if listed[0].ID == "" {
		t.Fatalf("expected non-empty credential ID in List, got %+v", listed[0])
	}

	// Lookup and decrypt by credential ID.
	byIDRec, byIDMeta, err := providers.GetRecordByIDInNamespace(ctx, listed[0].ID, userID, "", "box-1")
	if err != nil || byIDMeta.ID != listed[0].ID || byIDRec.Key == "" {
		t.Fatalf("GetRecordByIDInNamespace = rec:%+v meta:%+v err:%v", byIDRec, byIDMeta, err)
	}

	// Deleting named credential leaves primary credential untouched.
	if err := providers.Delete(ctx, userID, ServiceOpenAI, ScopeUser, "", "xai"); err != nil {
		t.Fatalf("delete named user credential: %v", err)
	}
	hasXaiBox2, err := providers.HasForSandbox(ctx, userID, ServiceOpenAI, "box-2", "xai")
	if err != nil || hasXaiBox2 {
		t.Fatalf("HasForSandbox(box-2, xai) after delete = %v, err=%v", hasXaiBox2, err)
	}
	hasDefault, err := providers.HasForSandbox(ctx, userID, ServiceOpenAI, "box-2", "primary")
	if err != nil || !hasDefault {
		t.Fatalf("HasForSandbox(box-2, primary) after named delete = %v, err=%v", hasDefault, err)
	}
}

func TestCapabilitiesCredentialKeyPostgres(t *testing.T) {
	db, userID, _ := newCredentialTestDatabase(t)
	caps := NewCapabilities(db.Pool)
	ctx := t.Context()

	token, hash, err := caps.IssuePending(ctx, userID, "default", "box-1", "cid-1", ServiceOpenAI, "xai", time.Now().Add(time.Hour), []string{"* /api/v1/provider/openai/v1/*"})
	if err != nil {
		t.Fatalf("IssuePending: %v", err)
	}
	if err := caps.Activate(ctx, hash, "uid-1"); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	cap, err := caps.Authenticate(ctx, token, "POST", "/api/v1/provider/openai/v1/responses")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if cap.CredentialKey != "xai" {
		t.Fatalf("CredentialKey = %q, want xai", cap.CredentialKey)
	}
}
