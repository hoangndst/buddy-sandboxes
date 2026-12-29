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

func makeSkillsTarGz(t *testing.T, entries []struct {
	name string
	mode int64
	body string
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{
			Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUnpackSkillsTarGzPreservesSafeExecutableModes(t *testing.T) {
	target := filepath.Join(t.TempDir(), ".agents", "skills")
	archive := makeSkillsTarGz(t, []struct {
		name string
		mode int64
		body string
	}{
		{name: "buddy-exec/scripts/run.sh", mode: 0o755, body: "#!/bin/sh\necho ok\n"},
		{name: "buddy-exec/scripts/wide.sh", mode: 0o777, body: "#!/bin/sh\necho wide\n"},
		{name: "buddy-exec/SKILL.md", mode: 0o666, body: "# doc\n"},
		{name: "buddy-exec/zero.txt", mode: 0o000, body: "default\n"},
		{name: "buddy-exec/ro.txt", mode: 0o444, body: "readonly\n"},
		{name: "buddy-exec/priv.sh", mode: 0o700, body: "#!/bin/sh\n"},
	})
	if err := unpackSkillsTarGz(bytes.NewReader(archive), target, "execdigest"); err != nil {
		t.Fatalf("unpackSkillsTarGz: %v", err)
	}

	wantModes := map[string]os.FileMode{
		"buddy-exec/scripts/run.sh":  0o755,
		"buddy-exec/scripts/wide.sh": 0o755,
		"buddy-exec/SKILL.md":        0o644,
		"buddy-exec/zero.txt":        0o600,
		"buddy-exec/ro.txt":          0o644,
		"buddy-exec/priv.sh":         0o700,
	}
	for rel, want := range wantModes {
		info, err := os.Stat(filepath.Join(target, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("stat %s: %v", rel, err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s perm = %o, want %o", rel, got, want)
		}
	}

	dirInfo, err := os.Stat(filepath.Join(target, "buddy-exec", "scripts"))
	if err != nil {
		t.Fatalf("stat scripts dir: %v", err)
	}
	if dirInfo.Mode().Perm()&0o111 != 0o111 {
		t.Fatalf("scripts dir not navigable: %o", dirInfo.Mode().Perm())
	}

	for _, badMode := range []int64{0o4755, 0o2755} {
		badArchive := makeSkillsTarGz(t, []struct {
			name string
			mode int64
			body string
		}{
			{name: "buddy-bad/scripts/suid.sh", mode: badMode, body: "#!/bin/sh\n"},
		})
		if err := unpackSkillsTarGz(bytes.NewReader(badArchive), target, "baddigest"); err == nil {
			t.Fatalf("expected mode %o to be rejected", badMode)
		}
	}
}

func TestEnsureGitExcludeDigestWalksUpward(t *testing.T) {
	ws := t.TempDir()
	gitInfo := filepath.Join(ws, ".git", "info")
	if err := os.MkdirAll(gitInfo, 0o755); err != nil {
		t.Fatal(err)
	}
	excludePath := filepath.Join(gitInfo, "exclude")
	if err := os.WriteFile(excludePath, []byte("*.log"), 0o644); err != nil {
		t.Fatal(err)
	}

	deepTarget := filepath.Join(ws, "apps", "web", ".agents", "skills")
	ensureGitExcludeDigest(deepTarget)
	ensureGitExcludeDigest(deepTarget) // idempotent

	raw, err := os.ReadFile(excludePath)
	if err != nil {
		t.Fatalf("read exclude: %v", err)
	}
	got := string(raw)
	want := "*.log\n" + skillsDigestFileName + "\n" + skillsManifestFileName + "\n"
	if got != want {
		t.Fatalf("exclude = %q, want %q", got, want)
	}

	// No .git ancestor should be a safe no-op.
	ensureGitExcludeDigest(filepath.Join(t.TempDir(), "a", "b", "c", "skills"))
}

func TestUnpackNativeSkillNamesAndManifestOwnership(t *testing.T) {
	target := t.TempDir()

	// Pre-existing unmanaged user skill and legacy buddy-* skill.
	if err := os.MkdirAll(filepath.Join(target, "user-custom"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "user-custom", "SKILL.md"), []byte("user"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(target, "buddy-legacy"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "buddy-legacy", "SKILL.md"), []byte("legacy"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Install native skill names (including one colliding with unmanaged user-custom).
	archive1 := makeSkillsTarGz(t, []struct {
		name string
		mode int64
		body string
	}{
		{name: "ai-sdk/SKILL.md", mode: 0o644, body: "# ai-sdk"},
		{name: "ai-sdk/scripts/run.sh", mode: 0o755, body: "#!/bin/sh\n"},
		{name: "vercel-cli/SKILL.md", mode: 0o644, body: "# vercel-cli"},
		{name: "user-custom/SKILL.md", mode: 0o644, body: "should-not-overwrite"},
	})
	if err := unpackSkillsTarGz(bytes.NewReader(archive1), target, "d1"); err != nil {
		t.Fatalf("unpackSkillsTarGz #1: %v", err)
	}

	// Legacy buddy-legacy must be removed.
	if _, err := os.Stat(filepath.Join(target, "buddy-legacy")); !os.IsNotExist(err) {
		t.Fatalf("expected legacy buddy-legacy to be cleaned up")
	}
	// Native skills installed with exact names.
	if _, err := os.Stat(filepath.Join(target, "ai-sdk", "scripts", "run.sh")); err != nil {
		t.Fatalf("expected ai-sdk/scripts/run.sh: %v", err)
	}
	// Unmanaged user-custom skill must be preserved untouched.
	gotUser, err := os.ReadFile(filepath.Join(target, "user-custom", "SKILL.md"))
	if err != nil || string(gotUser) != "user" {
		t.Fatalf("unmanaged user-custom was clobbered: %q err=%v", string(gotUser), err)
	}

	// Update bundle removing vercel-cli; manifest ensures vercel-cli is removed while user-custom stays.
	archive2 := makeSkillsTarGz(t, []struct {
		name string
		mode int64
		body string
	}{
		{name: "ai-sdk/SKILL.md", mode: 0o644, body: "# ai-sdk v2"},
	})
	if err := unpackSkillsTarGz(bytes.NewReader(archive2), target, "d2"); err != nil {
		t.Fatalf("unpackSkillsTarGz #2: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "vercel-cli")); !os.IsNotExist(err) {
		t.Fatalf("expected removed managed skill vercel-cli to be deleted")
	}
	gotV2, err := os.ReadFile(filepath.Join(target, "ai-sdk", "SKILL.md"))
	if err != nil || string(gotV2) != "# ai-sdk v2" {
		t.Fatalf("expected updated ai-sdk v2, got %q err=%v", string(gotV2), err)
	}
	if _, err := os.Stat(filepath.Join(target, "user-custom", "SKILL.md")); err != nil {
		t.Fatalf("expected user-custom to survive second sync: %v", err)
	}

	// Reject dotfile top-level directory names in tar.
	dotArchive := makeSkillsTarGz(t, []struct {
		name string
		mode int64
		body string
	}{
		{name: ".hidden/SKILL.md", mode: 0o644, body: "bad"},
	})
	if err := unpackSkillsTarGz(bytes.NewReader(dotArchive), target, "d3"); err == nil {
		t.Fatalf("expected dotfile top-level skill dir to be rejected")
	}
}
