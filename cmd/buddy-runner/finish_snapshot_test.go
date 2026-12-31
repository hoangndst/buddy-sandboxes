package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunFinishSnapshotResultOnlyAndMissing(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")

	var out bytes.Buffer
	if err := runFinishSnapshot([]string{"--result-file", missing, "--workdir", dir}, &out); err != nil {
		t.Fatalf("runFinishSnapshot(missing): %v", err)
	}
	var snap finishSnapshot
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if snap.HasResult || snap.DiffStat != "" || snap.Diff != "" {
		t.Fatalf("expected empty snapshot, got %+v", snap)
	}

	resultPath := filepath.Join(dir, "result.json")
	rawResult := []byte(`{"specVersion":"1","status":"succeeded","exitCode":0,"summary":"ok"}`)
	if err := os.WriteFile(resultPath, rawResult, 0o600); err != nil {
		t.Fatalf("write result.json: %v", err)
	}
	out.Reset()
	args := []string{"--result-file", resultPath, "--workdir", dir, "--include-diff=true"}
	if err := runFinishSnapshot(args, &out); err != nil {
		t.Fatalf("runFinishSnapshot(present non-git): %v", err)
	}
	if err := json.Unmarshal(out.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if !snap.HasResult || !strings.Contains(string(snap.Result), `"summary":"ok"`) {
		t.Fatalf("unexpected result snapshot: %+v", snap)
	}
	if snap.DiffStat != "" || snap.Diff != "" {
		t.Fatalf("expected empty diff for non-git dir, got stat=%q diff=%q", snap.DiffStat, snap.Diff)
	}
}

func TestCollectLocalGitDiff(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v (%s)", args, err, string(out))
		}
	}

	runGit("init")
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("v1\n"), 0o600); err != nil {
		t.Fatalf("write hello.txt: %v", err)
	}
	runGit("add", "hello.txt")
	runGit("-c", "commit.gpgsign=false", "commit", "-m", "init")
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("v2\n"), 0o600); err != nil {
		t.Fatalf("update hello.txt: %v", err)
	}

	stat, diff := collectLocalGitDiff(t.Context(), dir)
	if !strings.Contains(stat, "hello.txt") {
		t.Fatalf("expected hello.txt in diffStat, got %q", stat)
	}
	if !strings.Contains(diff, "-v1") || !strings.Contains(diff, "+v2") {
		t.Fatalf("expected v1->v2 patch in diff, got %q", diff)
	}
}
