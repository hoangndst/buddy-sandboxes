package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
)

func TestWriteFileSubcommand(t *testing.T) {
	tmpDir := t.TempDir()
	origPrefix := allowedWritePrefix
	allowedWritePrefix = tmpDir
	defer func() { allowedWritePrefix = origPrefix }()

	targetFile := filepath.Join(tmpDir, "sub", "test.txt")

	// Test writing inline content
	err := runWriteFile([]string{"--content", "hello buddy-runner", targetFile})
	if err != nil {
		t.Fatalf("runWriteFile failed: %v", err)
	}

	content, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("read target file: %v", err)
	}
	if string(content) != "hello buddy-runner" {
		t.Fatalf("expected 'hello buddy-runner', got %q", string(content))
	}

	fi, err := os.Stat(targetFile)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("expected mode 0600, got %o", fi.Mode().Perm())
	}
}

func TestWriteFilePathTraversalRejected(t *testing.T) {
	tmpDir := t.TempDir()
	origPrefix := allowedWritePrefix
	allowedWritePrefix = tmpDir
	defer func() { allowedWritePrefix = origPrefix }()

	// Try writing outside allowed prefix
	escapedFile := filepath.Join(tmpDir, "..", "escape.txt")
	err := runWriteFile([]string{"--content", "evil", escapedFile})
	if err == nil || !strings.Contains(err.Error(), "path traversal forbidden") {
		t.Fatalf("expected path traversal forbidden error, got: %v", err)
	}

	// Absolute path outside allowed prefix
	err = runWriteFile([]string{"--content", "evil", "/etc/passwd"})
	if err == nil || !strings.Contains(err.Error(), "path traversal forbidden") {
		t.Fatalf("expected path traversal forbidden error for /etc/passwd, got: %v", err)
	}

	// Target is the root directory of allowed prefix itself
	err = runWriteFile([]string{"--content", "evil", tmpDir})
	if err == nil || !strings.Contains(err.Error(), "path traversal forbidden") {
		t.Fatalf("expected error when target is the prefix root, got: %v", err)
	}

	// Target is a symlink pointing outside
	symlinkTarget := filepath.Join(tmpDir, "symlink-to-escape")
	_ = os.Symlink("/etc", symlinkTarget)
	err = runWriteFile([]string{"--content", "evil", symlinkTarget})
	if err == nil || !strings.Contains(err.Error(), "path traversal forbidden") {
		t.Fatalf("expected error when target is a symlink, got: %v", err)
	}
}

func TestAgentRunVerificationSuccess(t *testing.T) {
	tmpDir := t.TempDir()
	taskFile := filepath.Join(tmpDir, "task.json")
	resultFile := filepath.Join(tmpDir, "result.json")
	harnessScript := filepath.Join(tmpDir, "harness.sh")

	err := os.WriteFile(harnessScript, []byte("#!/bin/sh\necho 'harness completed'\n"), 0755)
	if err != nil {
		t.Fatal(err)
	}

	taskSpec := agents.TaskSpec{
		SpecVersion: agents.SpecVersion,
		TaskID:      "task-test-1",
		Prompt:      "run verification test",
		Verify: &agents.VerifySpec{
			Command: "echo 'verification passed'",
			Timeout: 10,
		},
	}
	taskData, _ := json.Marshal(taskSpec)
	if err := os.WriteFile(taskFile, taskData, 0644); err != nil {
		t.Fatal(err)
	}

	err = runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", tmpDir,
	})
	if err != nil {
		t.Fatalf("runAgentRun failed: %v", err)
	}

	resData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result file: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resData, &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.Status != "succeeded" {
		t.Fatalf("expected status succeeded, got %q", res.Status)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", res.ExitCode)
	}
	if res.Verification == nil || !res.Verification.Passed {
		t.Fatalf("expected verification to pass: %+v", res.Verification)
	}
}

func TestAgentRunVerificationFailsHarnessSucceeded(t *testing.T) {
	tmpDir := t.TempDir()
	taskFile := filepath.Join(tmpDir, "task.json")
	resultFile := filepath.Join(tmpDir, "result.json")
	harnessScript := filepath.Join(tmpDir, "harness.sh")

	err := os.WriteFile(harnessScript, []byte("#!/bin/sh\nexit 0\n"), 0755)
	if err != nil {
		t.Fatal(err)
	}

	taskSpec := agents.TaskSpec{
		SpecVersion: agents.SpecVersion,
		TaskID:      "task-test-2",
		Prompt:      "failing verify test",
		Verify: &agents.VerifySpec{
			Command: "echo 'test failure' >&2 && exit 1",
			Timeout: 10,
		},
	}
	taskData, _ := json.Marshal(taskSpec)
	if err := os.WriteFile(taskFile, taskData, 0644); err != nil {
		t.Fatal(err)
	}

	err = runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", tmpDir,
	})
	if err == nil {
		t.Fatal("expected runAgentRun to fail due to verification gate failure")
	}

	resData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result file: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resData, &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.Status != "failed" {
		t.Fatalf("expected status failed when verification gate fails, got %q", res.Status)
	}
	if res.ExitCode != 1 {
		t.Fatalf("expected exit code 1, got %d", res.ExitCode)
	}
	if res.Verification == nil || res.Verification.Passed {
		t.Fatalf("expected verification to be failed: %+v", res.Verification)
	}
}

func TestAgentRunVerificationTimeoutKillsProcessGroup(t *testing.T) {
	tmpDir := t.TempDir()
	taskFile := filepath.Join(tmpDir, "task.json")
	resultFile := filepath.Join(tmpDir, "result.json")
	harnessScript := filepath.Join(tmpDir, "harness.sh")

	err := os.WriteFile(harnessScript, []byte("#!/bin/sh\nexit 0\n"), 0755)
	if err != nil {
		t.Fatal(err)
	}

	// Children like sleep spawned in background must be killed when verify times out
	taskSpec := agents.TaskSpec{
		SpecVersion: agents.SpecVersion,
		TaskID:      "task-test-timeout",
		Prompt:      "timeout test",
		Verify: &agents.VerifySpec{
			Command: "sh -c 'sleep 60 & wait'",
			Timeout: 1, // 1 second timeout
		},
	}
	taskData, _ := json.Marshal(taskSpec)
	if err := os.WriteFile(taskFile, taskData, 0644); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	err = runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", tmpDir,
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected runAgentRun to fail on verification timeout")
	}

	// Must finish within 4s (1s timeout + wait delay slack), not wait 60s
	if elapsed > 4*time.Second {
		t.Fatalf("verification timeout did not terminate child process promptly, elapsed: %v", elapsed)
	}

	resData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result file: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resData, &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.Status != "failed" {
		t.Fatalf("expected status failed, got %q", res.Status)
	}
	if res.ExitCode != 124 {
		t.Fatalf("expected exit code 124 for timeout, got %d", res.ExitCode)
	}
	if res.Verification == nil || res.Verification.Passed {
		t.Fatalf("expected verification to record failure: %+v", res.Verification)
	}
	if res.Verification.ExitCode != 124 {
		t.Fatalf("expected verification exit code 124, got %d", res.Verification.ExitCode)
	}
}

func TestAgentRunExit78OnMissingEntrypoint(t *testing.T) {
	tmpDir := t.TempDir()
	taskFile := filepath.Join(tmpDir, "task.json")
	resultFile := filepath.Join(tmpDir, "result.json")
	missingEntrypoint := filepath.Join(tmpDir, "nonexistent-harness.sh")

	taskSpec := agents.TaskSpec{
		SpecVersion: agents.SpecVersion,
		TaskID:      "task-missing-ep",
		Prompt:      "missing entrypoint test",
	}
	taskData, _ := json.Marshal(taskSpec)
	if err := os.WriteFile(taskFile, taskData, 0644); err != nil {
		t.Fatal(err)
	}

	err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", missingEntrypoint,
		"--workdir", tmpDir,
	})
	if err == nil {
		t.Fatal("expected error for missing entrypoint")
	}

	resData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result file: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resData, &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.ExitCode != 78 {
		t.Fatalf("expected exit code 78 for missing entrypoint, got %d", res.ExitCode)
	}
}

func TestAgentRunExit78OnUnsupportedSpecVersion(t *testing.T) {
	tmpDir := t.TempDir()
	taskFile := filepath.Join(tmpDir, "task.json")
	resultFile := filepath.Join(tmpDir, "result.json")
	harnessScript := filepath.Join(tmpDir, "harness.sh")
	_ = os.WriteFile(harnessScript, []byte("#!/bin/sh\nexit 0\n"), 0755)

	taskSpec := agents.TaskSpec{
		SpecVersion: "buddy.agent/v999", // unsupported
		TaskID:      "task-bad-version",
		Prompt:      "version test",
	}
	taskData, _ := json.Marshal(taskSpec)
	if err := os.WriteFile(taskFile, taskData, 0644); err != nil {
		t.Fatal(err)
	}

	err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", tmpDir,
	})
	if err == nil {
		t.Fatal("expected error for unsupported spec version")
	}

	resData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result file: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resData, &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.ExitCode != 78 {
		t.Fatalf("expected exit code 78 for unsupported spec version, got %d", res.ExitCode)
	}
}

func TestAgentRunPreservesHarnessProposedMemories(t *testing.T) {
	tmpDir := t.TempDir()
	taskFile := filepath.Join(tmpDir, "task.json")
	resultFile := filepath.Join(tmpDir, "result.json")
	harnessScript := filepath.Join(tmpDir, "run.sh")

	taskSpec := agents.TaskSpec{
		SpecVersion: agents.SpecVersion,
		TaskID:      "task-mem-preserve",
		Prompt:      "check repo",
	}
	taskBytes, err := json.Marshal(taskSpec)
	if err != nil {
		t.Fatalf("marshal task spec: %v", err)
	}
	if err := os.WriteFile(taskFile, taskBytes, 0600); err != nil {
		t.Fatalf("write task file: %v", err)
	}

	script := `#!/bin/sh
cat <<'EOF' > "$BUDDY_RESULT_FILE"
{"summary":"checked repo","proposed_memories":[{"key":"style","content":"Run gofmt"}]}
EOF
exit 0
`
	if err := os.WriteFile(harnessScript, []byte(script), 0700); err != nil {
		t.Fatalf("write harness script: %v", err)
	}

	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", tmpDir,
	}); err != nil {
		t.Fatalf("runAgentRun failed: %v", err)
	}

	resData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result file: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resData, &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.Status != "succeeded" || res.Summary != "checked repo" {
		t.Fatalf("unexpected result status/summary: %+v", res)
	}
	if len(res.ProposedMemories) != 1 ||
		res.ProposedMemories[0].Key != "style" ||
		res.ProposedMemories[0].Content != "Run gofmt" {
		t.Fatalf("expected proposed_memories to be preserved, got %+v", res.ProposedMemories)
	}
}

func TestAgentRunDetectsTestOracleTampering(t *testing.T) {
	tmpDir := t.TempDir()
	workDir := filepath.Join(tmpDir, "workspace")
	pristineDir := filepath.Join(tmpDir, "pristine")
	taskFile := filepath.Join(tmpDir, "task.json")
	resultFile := filepath.Join(tmpDir, "result.json")
	harnessScript := filepath.Join(tmpDir, "tamper.sh")

	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	testFile := filepath.Join(workDir, "auth_test.go")
	if err := os.WriteFile(testFile, []byte("package auth\n// original\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runSnapshotOracle([]string{
		"--workdir", workDir,
		"--out", pristineDir,
		"--patterns-json", `["*_test.go"]`,
	}); err != nil {
		t.Fatalf("runSnapshotOracle: %v", err)
	}

	taskSpec := agents.TaskSpec{
		SpecVersion: agents.SpecVersion,
		TaskID:      "task-tamper-1",
		Prompt:      "fix",
		TestOracle:  []string{"*_test.go"},
	}
	taskBytes, _ := json.Marshal(taskSpec)
	if err := os.WriteFile(taskFile, taskBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Harness modifies protected test file.
	script := "#!/bin/sh\necho '// weakened' > auth_test.go\nexit 0\n"
	if err := os.WriteFile(harnessScript, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", workDir,
		"--pristine-dir", pristineDir,
	})
	if err == nil {
		t.Fatal("expected tamper error from runAgentRun")
	}

	resData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result file: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resData, &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.ExitCode != exitTamperDetected || res.Status != statusFailed {
		t.Fatalf("expected failed exit code %d, got %+v", exitTamperDetected, res)
	}
	if res.Verification == nil || !strings.Contains(res.Verification.Output, "auth_test.go") {
		t.Fatalf("expected verification output to mention auth_test.go, got %+v", res.Verification)
	}
}

func TestAgentRunCollectsResponseFileAndCleansStale(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	pristineDir := filepath.Join(dir, "pristine")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}

	taskFile := filepath.Join(dir, "task.json")
	resultFile := filepath.Join(dir, "result.json")
	responseFile := filepath.Join(dir, "response.md")
	harnessScript := filepath.Join(dir, "run.sh")

	// Seed a stale response file that must be removed before running the harness.
	if err := os.WriteFile(responseFile, []byte("stale output from prior attempt"), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := agents.TaskSpec{
		SpecVersion:  agents.SpecVersion,
		TaskID:       "task-resp-1",
		ResponseFile: responseFile,
	}
	specData, _ := json.Marshal(spec)
	if err := os.WriteFile(taskFile, specData, 0o644); err != nil {
		t.Fatal(err)
	}

	script := `#!/bin/sh
if [ -e "$BUDDY_RESPONSE_FILE" ]; then
  echo "stale response file was not removed" >&2
  exit 1
fi
printf "## Final Answer\nAll checks passed.\n" > "$BUDDY_RESPONSE_FILE"
`
	if err := os.WriteFile(harnessScript, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", workDir,
		"--pristine-dir", pristineDir,
	}); err != nil {
		t.Fatalf("runAgentRun failed: %v", err)
	}

	resData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result file: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resData, &res); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if res.Status != statusSucceeded {
		t.Fatalf("expected status succeeded, got %q", res.Status)
	}
	want := "## Final Answer\nAll checks passed."
	if res.Summary != want {
		t.Fatalf("expected Summary %q, got %q", want, res.Summary)
	}
}

func TestStructuredStreamPreservesHarnessResponseFile(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	taskFile := filepath.Join(dir, "task.json")
	resultFile := filepath.Join(dir, "result.json")
	responseFile := filepath.Join(dir, "response.md")
	harnessScript := filepath.Join(dir, "run.sh")
	spec := agents.TaskSpec{
		SpecVersion:  agents.SpecVersion,
		TaskID:       "task-structured-response",
		HarnessID:    "claude-code",
		EventFormat:  "jsonl",
		EventNonce:   "test-nonce",
		ResponseFile: responseFile,
	}
	specData, _ := json.Marshal(spec)
	if err := os.WriteFile(taskFile, specData, 0o644); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
	printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"intermediate"}]}}'
	printf '%s\n' '{"type":"result","result":"adapter fallback"}'
	printf 'Harness final response' > "$BUDDY_RESPONSE_FILE"
	`
	if err := os.WriteFile(harnessScript, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", workDir,
		"--pristine-dir", filepath.Join(dir, "pristine"),
	}); err != nil {
		t.Fatalf("runAgentRun failed: %v", err)
	}
	resultData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	var result agents.ResultSpec
	if err := json.Unmarshal(resultData, &result); err != nil {
		t.Fatal(err)
	}
	if result.Summary != "Harness final response" {
		t.Fatalf("Summary = %q, want harness response file", result.Summary)
	}
}

func TestStructuredStreamDoesNotSavePartialResponseOnFailure(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	taskFile := filepath.Join(dir, "task.json")
	resultFile := filepath.Join(dir, "result.json")
	responseFile := filepath.Join(dir, "response.md")
	harnessScript := filepath.Join(dir, "run.sh")
	spec := agents.TaskSpec{
		SpecVersion:  agents.SpecVersion,
		TaskID:       "task-structured-failure",
		HarnessID:    "claude-code",
		EventFormat:  "jsonl",
		EventNonce:   "test-nonce",
		ResponseFile: responseFile,
	}
	specData, _ := json.Marshal(spec)
	if err := os.WriteFile(taskFile, specData, 0o644); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
	printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"partial answer"}]}}'
	exit 7
	`
	if err := os.WriteFile(harnessScript, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harnessScript,
		"--workdir", workDir,
		"--pristine-dir", filepath.Join(dir, "pristine"),
	}); err == nil {
		t.Fatal("runAgentRun succeeded after harness exit 7")
	}
	if _, err := os.Stat(responseFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("response file exists after failed structured run: %v", err)
	}
	resultData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	var result agents.ResultSpec
	if err := json.Unmarshal(resultData, &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != statusFailed || result.Summary != "" {
		t.Fatalf("failed result = %+v, want failed with no partial summary", result)
	}
}

func TestAgentRunClearsStalePromptFileEnvironment(t *testing.T) {
	t.Setenv("BUDDY_PROMPT_FILE", "/stale/prompt-with-history.txt")

	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	taskFile := filepath.Join(dir, "task.json")
	resultFile := filepath.Join(dir, "result.json")
	taskData, err := json.Marshal(agents.TaskSpec{
		SpecVersion: agents.SpecVersion,
		TaskID:      "task-stale-prompt-env",
		ExecutionID: "exec-stale-prompt-env",
		Prompt:      "current prompt",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(taskFile, taskData, 0o644); err != nil {
		t.Fatal(err)
	}
	harness := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(harness, []byte("#!/bin/sh\n[ -z \"${BUDDY_PROMPT_FILE:-}\" ]\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harness,
		"--workdir", workDir,
		"--pristine-dir", filepath.Join(dir, "pristine"),
	}); err != nil {
		t.Fatalf("runAgentRun inherited stale prompt file: %v", err)
	}
}

func TestAgentRunFallsBackWhenHermesResumeFails(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	hermesHome := filepath.Join(dir, "hermes")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(hermesHome, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERMES_HOME", hermesHome)
	t.Setenv("BUDDY_PROMPT_FILE", "/stale/prompt.txt")
	callsFile := filepath.Join(dir, "calls.txt")
	t.Setenv("FALLBACK_CALLS", callsFile)

	db, err := sql.Open("sqlite", filepath.Join(hermesHome, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE sessions (session_id TEXT PRIMARY KEY)`)
	if err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO sessions(session_id) VALUES ('old-session')`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	taskFile := filepath.Join(dir, "task.json")
	resultFile := filepath.Join(dir, "result.json")
	responseFile := filepath.Join(dir, "response.md")
	historyFile := filepath.Join(dir, "prompt-with-history.txt")
	if err := os.WriteFile(historyFile, []byte("prior conversation\n\ncurrent request"), 0o600); err != nil {
		t.Fatal(err)
	}
	taskData, err := json.Marshal(agents.TaskSpec{
		SpecVersion:      agents.SpecVersion,
		TaskID:           "task-hermes-resume-fallback",
		ExecutionID:      "exec-hermes-resume-fallback",
		ThreadID:         "thread-1",
		HarnessID:        "hermes",
		HarnessSessionID: "old-session",
		EventFormat:      "jsonl",
		EventNonce:       "test-nonce",
		ResponseFile:     responseFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(taskFile, taskData, 0o600); err != nil {
		t.Fatal(err)
	}
	harness := filepath.Join(dir, "run.sh")
	script := `#!/bin/sh
if [ -n "${BUDDY_RESUME:-}" ]; then
  printf 'resume:%s:%s\n' "$BUDDY_RESUME" "${BUDDY_PROMPT_FILE:-}" >> "$FALLBACK_CALLS"
  exit 3
fi
printf 'cold:%s:%s\n' "${BUDDY_RESUME:-}" "${BUDDY_PROMPT_FILE:-}" >> "$FALLBACK_CALLS"
printf 'session_id:new-session\n'
printf 'completed from history\n'
`
	if err := os.WriteFile(harness, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--entrypoint", harness,
		"--workdir", workDir,
		"--pristine-dir", filepath.Join(dir, "pristine"),
	}); err != nil {
		t.Fatalf("runAgentRun: %v", err)
	}

	calls, err := os.ReadFile(callsFile)
	if err != nil {
		t.Fatal(err)
	}
	wantCalls := "resume:old-session:\ncold::" + historyFile + "\n"
	if string(calls) != wantCalls {
		t.Fatalf("harness calls = %q, want %q", calls, wantCalls)
	}
	resultData, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatal(err)
	}
	var result agents.ResultSpec
	if err := json.Unmarshal(resultData, &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != statusSucceeded || result.ResumeUsed || result.HarnessSessionID != "new-session" {
		t.Fatalf("fallback result = %+v, want succeeded cold start with new session", result)
	}
}

func TestReadResponseFilePreservesNormalAndBoundsHugeInput(t *testing.T) {
	dir := t.TempDir()

	// 128 KiB response must be preserved in full without truncation.
	mediumPath := filepath.Join(dir, "medium-response.md")
	medium := strings.Repeat("b", 128*1024)
	if err := os.WriteFile(mediumPath, []byte(medium), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readResponseFile(mediumPath); got != medium {
		t.Fatalf("expected 128 KiB response to be preserved without truncation, got len=%d", len(got))
	}

	// Responses above the 1 MiB safety bound are truncated without reading unbounded memory.
	hugePath := filepath.Join(dir, "huge-response.md")
	huge := strings.Repeat("a", (1<<20)+4096)
	if err := os.WriteFile(hugePath, []byte(huge), 0o644); err != nil {
		t.Fatal(err)
	}
	got := readResponseFile(hugePath)
	if len(got) > 1<<20 {
		t.Fatalf("expected truncated response <= 1 MiB, got %d bytes", len(got))
	}
	if !strings.HasSuffix(got, "\n[TRUNCATED]") {
		t.Fatalf("expected truncation marker suffix, got tail %q", got[len(got)-20:])
	}
}

func TestAgentRunFallsBackToStdoutWhenResponseFileMissing(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	pristineDir := filepath.Join(dir, "pristine")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pristineDir, 0o755); err != nil {
		t.Fatal(err)
	}

	taskFile := filepath.Join(dir, "task.json")
	resultFile := filepath.Join(dir, "result.json")
	responseFile := filepath.Join(dir, "response.md")
	taskBytes, _ := json.Marshal(agents.TaskSpec{
		SpecVersion:  agents.SpecVersion,
		TaskID:       "task-stdout",
		ExecutionID:  "exec-stdout",
		ResponseFile: responseFile,
		Prompt:       "review",
	})
	if err := os.WriteFile(taskFile, taskBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(dir, "run.sh")
	script := "#!/bin/sh\necho 'stderr tool trace' >&2\necho '## Review Summary'\necho 'All checks look good.'\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--workdir", workDir,
		"--pristine-dir", pristineDir,
		"--entrypoint", scriptPath,
	}); err != nil {
		t.Fatalf("runAgentRun: %v", err)
	}

	resBytes, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result.json: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resBytes, &res); err != nil {
		t.Fatalf("unmarshal result.json: %v", err)
	}
	want := "## Review Summary\nAll checks look good."
	if res.Summary != want {
		t.Fatalf("Summary = %q, want %q", res.Summary, want)
	}
}

func TestAgentRunDoesNotHangWhenBackgroundChildKeepsStdoutOpen(t *testing.T) {
	origWaitDelay := harnessStdoutWaitDelay
	harnessStdoutWaitDelay = 200 * time.Millisecond
	t.Cleanup(func() { harnessStdoutWaitDelay = origWaitDelay })

	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	pristineDir := filepath.Join(dir, "pristine")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pristineDir, 0o755); err != nil {
		t.Fatal(err)
	}

	taskFile := filepath.Join(dir, "task.json")
	resultFile := filepath.Join(dir, "result.json")
	responseFile := filepath.Join(dir, "response.md")
	taskBytes, _ := json.Marshal(agents.TaskSpec{
		SpecVersion:  agents.SpecVersion,
		TaskID:       "task-bg-stdout",
		ExecutionID:  "exec-bg-stdout",
		ResponseFile: responseFile,
		Prompt:       "start server and reply",
	})
	if err := os.WriteFile(taskFile, taskBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(dir, "run.sh")
	script := "#!/bin/sh\necho 'final answer'\nsleep 30 &\nexit 0\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--workdir", workDir,
		"--pristine-dir", pristineDir,
		"--entrypoint", scriptPath,
	}); err != nil {
		t.Fatalf("runAgentRun: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("runAgentRun hung waiting on background stdout, elapsed=%v", elapsed)
	}

	resBytes, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result.json: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resBytes, &res); err != nil {
		t.Fatalf("unmarshal result.json: %v", err)
	}
	if res.Status != statusSucceeded {
		t.Fatalf("Status = %q, want %q", res.Status, statusSucceeded)
	}
	if res.ExitCode != 0 {
		t.Fatalf("ExitCode = %d, want 0", res.ExitCode)
	}
	if res.Summary != "final answer" {
		t.Fatalf("Summary = %q, want %q", res.Summary, "final answer")
	}
}

func TestSetupAgentRunEnvProviderEnv(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("BUDDY_PROVIDER_MODE", "")
	t.Setenv("CUSTOM_USER_VAR", "")

	spec := &agents.TaskSpec{
		Env: map[string]string{
			"OPENAI_API_KEY":      "spoofed",
			"BUDDY_PROVIDER_MODE": "spoofed",
			"CUSTOM_USER_VAR":     "allowed",
		},
		ProviderEnv: map[string]string{
			"OPENAI_API_KEY":      "cap-token-123",
			"BUDDY_PROVIDER_MODE": "broker",
			"PATH":                "/tmp/evil",
		},
	}
	setupAgentRunEnv("/tmp/task.json", "/tmp/result.json", "/tmp/response.md", "/tmp/pristine", spec)

	if got := os.Getenv("CUSTOM_USER_VAR"); got != "allowed" {
		t.Fatalf("CUSTOM_USER_VAR = %q, want allowed", got)
	}
	if got := os.Getenv("OPENAI_API_KEY"); got != "cap-token-123" {
		t.Fatalf("OPENAI_API_KEY = %q, want cap-token-123", got)
	}
	if got := os.Getenv("BUDDY_PROVIDER_MODE"); got != "broker" {
		t.Fatalf("BUDDY_PROVIDER_MODE = %q, want broker", got)
	}
	if got := os.Getenv("PATH"); got == "/tmp/evil" {
		t.Fatalf("PATH must not be overwritten by ProviderEnv")
	}
}

func TestAgentRunClearsStaleResultArtifactBeforeHarness(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "work")
	pristineDir := filepath.Join(dir, "pristine")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pristineDir, 0o755); err != nil {
		t.Fatal(err)
	}

	taskFile := filepath.Join(dir, "task.json")
	resultFile := filepath.Join(dir, "result.json")
	responseFile := filepath.Join(dir, "response.md")

	// Seed stale artifacts from a previous turn on a reused warm pod.
	staleResultBytes, _ := json.Marshal(agents.ResultSpec{
		SpecVersion: agents.SpecVersion,
		Status:      statusSucceeded,
		Summary:     "stale summary from turn 1",
		ProposedMemories: []agents.ProposedMemory{
			{Key: "stale-key", Content: "stale memory"},
		},
	})
	if err := os.WriteFile(resultFile, staleResultBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(responseFile, []byte("stale response"), 0o644); err != nil {
		t.Fatal(err)
	}

	taskBytes, _ := json.Marshal(agents.TaskSpec{
		SpecVersion:  agents.SpecVersion,
		TaskID:       "task-turn2",
		ExecutionID:  "exec-turn2",
		ResponseFile: responseFile,
		Prompt:       "turn 2",
	})
	if err := os.WriteFile(taskFile, taskBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Harness exits 0 without writing result.json, response.md, or stdout.
	scriptPath := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := runAgentRun([]string{
		"--task-file", taskFile,
		"--result-file", resultFile,
		"--workdir", workDir,
		"--pristine-dir", pristineDir,
		"--entrypoint", scriptPath,
	}); err != nil {
		t.Fatalf("runAgentRun: %v", err)
	}

	resBytes, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("read result.json: %v", err)
	}
	var res agents.ResultSpec
	if err := json.Unmarshal(resBytes, &res); err != nil {
		t.Fatalf("unmarshal result.json: %v", err)
	}
	if res.Summary != "" {
		t.Fatalf("expected empty Summary, got %q", res.Summary)
	}
	if len(res.ProposedMemories) != 0 {
		t.Fatalf("expected no ProposedMemories, got %+v", res.ProposedMemories)
	}
}
