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
