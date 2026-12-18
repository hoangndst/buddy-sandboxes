package main

import (
	"os"
	"path/filepath"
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
