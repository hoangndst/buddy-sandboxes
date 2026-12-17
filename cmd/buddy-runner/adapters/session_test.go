package adapters

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSessionExistsRequiresSessionIDInSQLite(t *testing.T) {
	for _, tc := range []struct {
		harness, env, relative, table, column string
	}{
		{"opencode", "XDG_DATA_HOME", "opencode/opencode.db", "session", "id"},
		{"hermes", "HERMES_HOME", "state.db", "sessions", "session_id"},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			root := t.TempDir()
			dbPath := filepath.Join(root, tc.relative)
			if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", dbPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`CREATE TABLE "` + tc.table + `" ("` + tc.column + `" TEXT PRIMARY KEY)`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO "`+tc.table+`" ("`+tc.column+`") VALUES (?)`, "session-present"); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			t.Setenv(tc.env, root)
			if !SessionExists(tc.harness, "session-present") {
				t.Fatal("expected stored session to exist")
			}
			if SessionExists(tc.harness, "session-missing") {
				t.Fatal("missing session ID must not be resumable")
			}
		})
	}
}
