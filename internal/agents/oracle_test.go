package agents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateTestOraclePatterns(t *testing.T) {
	valid := [][]string{
		{"*_test.go"},
		{"tests/", "internal/auth/auth_test.go"},
		{"pkg/**/*.spec.ts"},
	}
	for _, p := range valid {
		if err := ValidateTestOraclePatterns(p); err != nil {
			t.Fatalf("expected valid patterns %v, got %v", p, err)
		}
	}

	invalid := [][]string{
		{""},
		{" *_test.go"},
		{"/etc/passwd"},
		{"../secret.go"},
		{"tests/../secret.go"},
		{".git/hooks/pre-commit"},
		{".buddy/pristine-tests"},
		{"foo\\bar"},
	}
	for _, p := range invalid {
		if err := ValidateTestOraclePatterns(p); err == nil {
			t.Fatalf("expected invalid patterns %v to fail", p)
		}
	}
}

func TestSnapshotAndVerifyOracleTamperDetection(t *testing.T) {
	workDir := t.TempDir()
	pristineDir := t.TempDir()

	if err := os.MkdirAll(filepath.Join(workDir, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "pkg", "auth_test.go"), []byte("package pkg\n// v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	manifest, err := SnapshotOracle(workDir, pristineDir, []string{"*_test.go"})
	if err != nil {
		t.Fatalf("SnapshotOracle: %v", err)
	}
	const testAuthPath = "pkg/auth_test.go"
	if len(manifest.Files) != 1 || manifest.Files[0].Path != testAuthPath {
		t.Fatalf("unexpected manifest files: %+v", manifest.Files)
	}

	// Clean state passes.
	rep, err := VerifyOracle(workDir, pristineDir)
	if err != nil || !rep.Clean {
		t.Fatalf("expected clean report, got rep=%+v err=%v", rep, err)
	}

	// Modifying non-oracle file (main.go) stays clean.
	if err := os.WriteFile(filepath.Join(workDir, "main.go"), []byte("package main\n// fixed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err = VerifyOracle(workDir, pristineDir)
	if err != nil || !rep.Clean {
		t.Fatalf("expected clean report after editing non-oracle file, got rep=%+v err=%v", rep, err)
	}

	// Modifying oracle file triggers Modified violation.
	if err := os.WriteFile(filepath.Join(workDir, "pkg", "auth_test.go"), []byte("package pkg\n// tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err = VerifyOracle(workDir, pristineDir)
	if err != nil || rep.Clean || len(rep.Modified) != 1 || rep.Modified[0] != testAuthPath {
		t.Fatalf("expected modified violation, got rep=%+v err=%v", rep, err)
	}

	// Adding a new matching test file triggers Added violation.
	if err := os.WriteFile(filepath.Join(workDir, "cheat_test.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err = VerifyOracle(workDir, pristineDir)
	if err != nil || rep.Clean || len(rep.Added) != 1 || rep.Added[0] != "cheat_test.go" {
		t.Fatalf("expected added violation, got rep=%+v err=%v", rep, err)
	}
	_ = os.Remove(filepath.Join(workDir, "cheat_test.go"))

	// Deleting oracle file triggers Deleted violation.
	if err := os.Remove(filepath.Join(workDir, "pkg", "auth_test.go")); err != nil {
		t.Fatal(err)
	}
	rep, err = VerifyOracle(workDir, pristineDir)
	if err != nil || rep.Clean || len(rep.Deleted) != 1 || rep.Deleted[0] != testAuthPath {
		t.Fatalf("expected deleted violation, got rep=%+v err=%v", rep, err)
	}
}

func TestVerifyOracleRejectsAncestorDirectorySymlinks(t *testing.T) {
	workDir := t.TempDir()
	pristineDir := t.TempDir()
	outsideDir := t.TempDir()

	pkgDir := filepath.Join(workDir, "pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	origContent := []byte("package pkg\n// v1\n")
	if err := os.WriteFile(filepath.Join(pkgDir, "auth_test.go"), origContent, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := SnapshotOracle(workDir, pristineDir, []string{"*_test.go"}); err != nil {
		t.Fatalf("SnapshotOracle: %v", err)
	}

	// Move pkg outside workspace and replace pkg with a symlink preserving auth_test.go + adding cheat_test.go.
	movedPkg := filepath.Join(outsideDir, "pkg")
	if err := os.Rename(pkgDir, movedPkg); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movedPkg, "cheat_test.go"), []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(movedPkg, pkgDir); err != nil {
		t.Fatal(err)
	}

	rep, err := VerifyOracle(workDir, pristineDir)
	if err != nil {
		t.Fatalf("VerifyOracle: %v", err)
	}
	if rep.Clean || len(rep.SymlinkEscapes) == 0 {
		t.Fatalf("expected symlink escape violation for ancestor dir symlink, got %+v", rep)
	}
}

func TestSnapshotPreservesExecBitsAndIgnoresPycache(t *testing.T) {
	workDir := t.TempDir()
	pristineDir := t.TempDir()

	testsDir := filepath.Join(workDir, "tests")
	if err := os.MkdirAll(testsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(testsDir, "check.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := SnapshotOracle(workDir, pristineDir, []string{"tests/"}); err != nil {
		t.Fatalf("SnapshotOracle: %v", err)
	}

	pristineInfo, err := os.Stat(filepath.Join(pristineDir, "files", "tests", "check.sh"))
	if err != nil {
		t.Fatalf("stat pristine script: %v", err)
	}
	if pristineInfo.Mode().Perm()&0o111 == 0 {
		t.Fatalf("expected executable bit preserved on pristine script, got mode %o", pristineInfo.Mode().Perm())
	}
	if pristineInfo.Mode().Perm()&0o222 != 0 {
		t.Fatalf("expected write bits stripped on pristine script, got mode %o", pristineInfo.Mode().Perm())
	}

	// Verification-generated __pycache__ under tests/ must not trigger tampering.
	pycacheDir := filepath.Join(testsDir, "__pycache__")
	if err := os.MkdirAll(pycacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pycacheDir, "test_ok.pyc"), []byte("pyc"), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := VerifyOracle(workDir, pristineDir)
	if err != nil || !rep.Clean {
		t.Fatalf("expected __pycache__ to be ignored by VerifyOracle, got rep=%+v err=%v", rep, err)
	}
}

func TestVerifyOracleDetectsExecutableBitChange(t *testing.T) {
	workDir := t.TempDir()
	pristineDir := t.TempDir()

	scriptPath := filepath.Join(workDir, "tests", "check.sh")
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := SnapshotOracle(workDir, pristineDir, []string{"tests/"}); err != nil {
		t.Fatalf("SnapshotOracle: %v", err)
	}

	if err := os.Chmod(scriptPath, 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := VerifyOracle(workDir, pristineDir)
	if err != nil {
		t.Fatalf("VerifyOracle: %v", err)
	}
	if rep.Clean || len(rep.Modified) != 1 || rep.Modified[0] != "tests/check.sh" {
		t.Fatalf("expected executable bit change to be flagged as modified, got %+v", rep)
	}
}

func TestVerifyOracleDetectsNonDirectoryAncestor(t *testing.T) {
	workDir := t.TempDir()
	pristineDir := t.TempDir()

	testPath := filepath.Join(workDir, "pkg", "auth_test.go")
	if err := os.MkdirAll(filepath.Dir(testPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(testPath, []byte("package pkg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := SnapshotOracle(workDir, pristineDir, []string{"*_test.go"}); err != nil {
		t.Fatalf("SnapshotOracle: %v", err)
	}

	pkgPath := filepath.Join(workDir, "pkg")
	if err := os.RemoveAll(pkgPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pkgPath, []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := VerifyOracle(workDir, pristineDir)
	if err != nil {
		t.Fatalf("expected VerifyOracle to classify ENOTDIR as tampering rather than error, got err=%v", err)
	}
	if rep.Clean || len(rep.Modified) != 1 || rep.Modified[0] != "pkg/auth_test.go" {
		t.Fatalf("expected pkg/auth_test.go in Modified, got %+v", rep)
	}
}
