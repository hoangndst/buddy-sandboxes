package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncSkillsPreservesUserSkillsAndPrunesManagedSkills(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "source"), filepath.Join(root, "target")
	for _, dir := range []string{
		filepath.Join(source, "buddy-new"), filepath.Join(target, "buddy-old"), filepath.Join(target, "personal"),
	} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(source, "buddy-new", "SKILL.md"), []byte("instructions"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := syncSkills(source, target); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"buddy-new/SKILL.md", "personal"} {
		if _, err := os.Stat(filepath.Join(target, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(target, "buddy-old")); !os.IsNotExist(err) {
		t.Fatalf("stale skill: %v", err)
	}
	if err := syncSkills(filepath.Join(root, "missing"), target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "personal")); err != nil {
		t.Fatal(err)
	}
}

func TestSyncSkillsRejectsSymlinkTarget(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/", "relative", filepath.Join(link, "skills")} {
		if err := syncSkills(filepath.Join(root, "missing"), target); err == nil {
			t.Fatalf("accepted %s", target)
		}
	}
}

func TestInstallStagedSkillsRestoresManagedSkillsOnFailure(t *testing.T) {
	target := t.TempDir()
	old := filepath.Join(target, "buddy-old")
	if err := os.Mkdir(old, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(old, "SKILL.md")
	if err := os.WriteFile(file, []byte("preserved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := installStagedSkills(filepath.Join(target, "missing-stage"), target); err == nil {
		t.Fatal("expected installation failure")
	}
	content, err := os.ReadFile(file)
	if err != nil || string(content) != "preserved" {
		t.Fatalf("rollback content %q, err %v", content, err)
	}
}

func TestUnpackSkillsTarGzAndDigest(t *testing.T) {
	ws := t.TempDir()
	gitInfo := filepath.Join(ws, ".git", "info")
	if err := os.MkdirAll(gitInfo, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(ws, ".agents", "skills")

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	content := []byte("# cloudflare\n")
	if err := tw.WriteHeader(&tar.Header{
		Name: "buddy-cf/SKILL.md", Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()

	if err := unpackSkillsTarGz(bytes.NewReader(buf.Bytes()), target, "abc123"); err != nil {
		t.Fatalf("unpackSkillsTarGz: %v", err)
	}
	if got := readSkillsDigest(target); got != "abc123" {
		t.Fatalf("digest = %q, want abc123", got)
	}
	if _, err := os.Stat(filepath.Join(target, "buddy-cf", "SKILL.md")); err != nil {
		t.Fatalf("expected unpacked SKILL.md: %v", err)
	}
	excl, err := os.ReadFile(filepath.Join(gitInfo, "exclude"))
	if err != nil || !strings.Contains(string(excl), skillsDigestFileName) {
		t.Fatalf("expected %s in .git/info/exclude, got %q err=%v", skillsDigestFileName, excl, err)
	}

	// Reject traversal path.
	var bad bytes.Buffer
	bgz := gzip.NewWriter(&bad)
	btw := tar.NewWriter(bgz)
	if err := btw.WriteHeader(&tar.Header{
		Name: "../escape/SKILL.md", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	_, _ = btw.Write([]byte("x"))
	_ = btw.Close()
	_ = bgz.Close()
	if err := unpackSkillsTarGz(bytes.NewReader(bad.Bytes()), target, "def"); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}
}
