package adapters

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const (
	hermesHarnessID   = "hermes"
	opencodeHarnessID = "opencode"
)

// SessionExists checks native session storage before selecting a resume command.
func SessionExists(harness, id string) bool {
	if !validID.MatchString(id) {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	dir := func(key, def string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return filepath.Join(home, def)
	}
	var pattern string
	switch harness {
	case "codex":
		pattern = filepath.Join(dir("CODEX_HOME", ".codex"), "sessions", "*", "*", "*", "rollout-*-"+id+".jsonl")
	case "claude-code", "claude":
		pattern = filepath.Join(dir("CLAUDE_CONFIG_DIR", ".claude"), "projects", "*", id+".jsonl")
	case opencodeHarnessID:
		pattern = filepath.Join(dir("XDG_DATA_HOME", ".local/share"), "opencode", "opencode.db")
	case hermesHarnessID:
		pattern = filepath.Join(dir("HERMES_HOME", ".hermes"), "state.db")
	default:
		return false
	}
	files, _ := filepath.Glob(pattern)
	for _, file := range files {
		if info, e := os.Lstat(file); e == nil && info.Mode().IsRegular() && info.Size() > 0 {
			if harness == opencodeHarnessID || harness == hermesHarnessID {
				return sqliteSessionExists(file, harness, id)
			}
			return true
		}
	}
	return false
}

func sqliteSessionExists(path, harness, id string) bool {
	dbURL := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	db, err := sql.Open("sqlite", dbURL.String()+"?mode=ro")
	if err != nil {
		return false
	}
	defer func() { _ = db.Close() }()
	table, candidateColumns := "session", []string{"id"}
	if harness == hermesHarnessID {
		table, candidateColumns = "sessions", []string{"session_id", "id"}
	}
	tableName := strings.ReplaceAll(table, `"`, `""`)
	columns, err := db.Query(`PRAGMA table_info("` + tableName + `")`)
	if err != nil {
		return false
	}
	defer func() { _ = columns.Close() }()
	available := make(map[string]string)
	for columns.Next() {
		var cid int
		var name, typ string
		var notNull, primaryKey int
		var defaultValue any
		if columns.Scan(&cid, &name, &typ, &notNull, &defaultValue, &primaryKey) == nil {
			available[strings.ToLower(name)] = name
		}
	}
	if columns.Err() != nil {
		return false
	}
	for _, candidate := range candidateColumns {
		column, ok := available[candidate]
		if !ok {
			continue
		}
		query := `SELECT 1 FROM "` + tableName + `" WHERE "` + strings.ReplaceAll(column, `"`, `""`) + `" = ? LIMIT 1`
		var found int
		if db.QueryRow(query, id).Scan(&found) == nil {
			return true
		}
	}
	return false
}
