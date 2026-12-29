package main

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	skillsDigestFileName     = ".buddy-skills-digest"
	skillsManifestFileName   = ".buddy-skills-manifest.json"
	maxUnpackSkillFileBytes  = 1 << 20
	maxUnpackSkillTotalBytes = 64 << 20
)

type skillsOwnershipManifest struct {
	Managed []string `json:"managed"`
}

func isValidSkillDirName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return false
	}
	if strings.ContainsAny(name, `/\`) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func readSkillsManifest(target string) map[string]bool {
	managed := make(map[string]bool)
	raw, err := os.ReadFile(filepath.Join(target, skillsManifestFileName))
	if err != nil {
		return managed
	}
	var m skillsOwnershipManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return managed
	}
	for _, name := range m.Managed {
		if isValidSkillDirName(name) {
			managed[name] = true
		}
	}
	return managed
}

func writeSkillsManifest(target string, names []string) error {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	raw, err := json.Marshal(skillsOwnershipManifest{Managed: sorted})
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(target, ".buddy-skills-manifest-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, filepath.Join(target, skillsManifestFileName)); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func dispatchSkillsCommand(cmd string, args []string) error {
	if cmd == "unpack-skills" {
		return runUnpackSkills(args)
	}
	return runSyncSkills(args)
}

func runSyncSkills(args []string) error {
	flags := flag.NewFlagSet("sync-skills", flag.ContinueOnError)
	source := flags.String("source", "/run/buddy/skills", "staged skills directory")
	target := flags.String("target", "", "native skills directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	return syncSkills(*source, *target)
}

func syncSkills(source, target string) error {
	if !filepath.IsAbs(target) || filepath.Clean(target) == "/" {
		return fmt.Errorf("skills target must be an absolute directory other than root")
	}
	target = filepath.Clean(target)
	// Reject symlink ancestors before creating or removing any entries.
	for current := target; current != "/"; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("skills target contains a symlink: %s", current)
		}
	}
	if err := os.MkdirAll(target, 0755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(target, ".buddy-stage-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	entries, err := os.ReadDir(source)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !isValidSkillDirName(entry.Name()) {
			continue
		}
		if err := copySkillTree(filepath.Join(source, entry.Name()), filepath.Join(stage, entry.Name())); err != nil {
			return err
		}
	}
	return installStagedSkills(stage, target)
}

func installStagedSkills(stage, target string) (resultErr error) {
	backup, err := os.MkdirTemp(target, ".buddy-backup-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(backup) }()

	prevManaged := readSkillsManifest(target)
	var saved []string
	installed := make([]string, 0)
	defer func() {
		if resultErr == nil {
			return
		}
		for _, name := range installed {
			_ = os.RemoveAll(filepath.Join(target, name))
		}
		for _, name := range saved {
			if err := os.Rename(filepath.Join(backup, name), filepath.Join(target, name)); err != nil {
				resultErr = fmt.Errorf("%w; restore %s: %v", resultErr, name, err)
			}
		}
	}()

	existing, err := os.ReadDir(target)
	if err != nil {
		return err
	}
	unmanaged := make(map[string]bool)
	for _, entry := range existing {
		name := entry.Name()
		if !isValidSkillDirName(name) {
			continue
		}
		if prevManaged[name] || strings.HasPrefix(name, "buddy-") {
			if err := os.Rename(filepath.Join(target, name), filepath.Join(backup, name)); err != nil {
				return err
			}
			saved = append(saved, name)
		} else {
			unmanaged[name] = true
		}
	}

	staged, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	for _, entry := range staged {
		name := entry.Name()
		if !isValidSkillDirName(name) {
			continue
		}
		if unmanaged[name] {
			_, _ = fmt.Fprintf(os.Stderr, "buddy-runner: preserving unmanaged skill %q in %s\n", name, target)
			continue
		}
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(target, name)); err != nil {
			return err
		}
		installed = append(installed, name)
	}
	if err := writeSkillsManifest(target, installed); err != nil {
		return err
	}
	return nil
}

func copySkillTree(source, target string) error {
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			return os.MkdirAll(destination, 0755)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("skill contains unsupported file: %s", path)
		}
		input, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = input.Close() }()
		output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm()&0777)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(output, input)
		closeErr := output.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

func runUnpackSkills(args []string) error {
	flags := flag.NewFlagSet("unpack-skills", flag.ContinueOnError)
	target := flags.String("target", "", "native skills directory")
	digest := flags.String("digest", "", "sha256 digest of staged skills bundle")
	checkOnly := flags.Bool("check-digest", false, "print HIT/MISS without reading stdin")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cleanTarget, err := validateSkillsTarget(*target)
	if err != nil {
		return err
	}
	expected := strings.TrimSpace(*digest)
	if *checkOnly {
		if expected != "" && readSkillsDigest(cleanTarget) == expected {
			_, _ = fmt.Fprintln(os.Stdout, "HIT")
			return nil
		}
		_, _ = fmt.Fprintln(os.Stdout, "MISS")
		return nil
	}
	return unpackSkillsTarGz(os.Stdin, cleanTarget, expected)
}

func validateSkillsTarget(target string) (string, error) {
	if !filepath.IsAbs(target) || filepath.Clean(target) == "/" {
		return "", fmt.Errorf("skills target must be an absolute directory other than root")
	}
	target = filepath.Clean(target)
	for current := target; current != "/"; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("skills target contains a symlink: %s", current)
		}
	}
	return target, nil
}

func readSkillsDigest(target string) string {
	raw, err := os.ReadFile(filepath.Join(target, skillsDigestFileName))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func ensureGitExcludeDigest(target string) {
	var gitInfoDir string
	for dir := filepath.Clean(target); ; {
		candidate := filepath.Join(dir, ".git", "info")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			gitInfoDir = candidate
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return
		}
		dir = parent
	}
	excludePath := filepath.Join(gitInfoDir, "exclude")
	existing, _ := os.ReadFile(excludePath)
	present := make(map[string]bool)
	for _, l := range strings.Split(string(existing), "\n") {
		present[strings.TrimSpace(l)] = true
	}
	var missing []string
	for _, name := range []string{skillsDigestFileName, skillsManifestFileName} {
		if !present[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return
	}
	var out string
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		out = "\n"
	}
	for _, name := range missing {
		out += name + "\n"
	}
	f, err := os.OpenFile(excludePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(out)
	_ = f.Close()
}

func unpackSkillsTarGz(r io.Reader, target, digest string) error {
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("open skills gzip: %w", err)
	}
	defer func() { _ = gz.Close() }()

	stage, err := os.MkdirTemp(target, ".buddy-stage-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()

	tr := tar.NewReader(io.LimitReader(gz, maxUnpackSkillTotalBytes+1))
	var totalBytes int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read skills tar entry: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("skills tar rejects non-regular entry %q", hdr.Name)
		}
		if hdr.Mode&0o6000 != 0 {
			return fmt.Errorf("skills tar rejects setuid/setgid entry %q", hdr.Name)
		}
		cleaned := path.Clean(strings.TrimSpace(hdr.Name))
		top, _, hasSlash := strings.Cut(cleaned, "/")
		if cleaned == "." || cleaned == ".." ||
			strings.HasPrefix(cleaned, "/") ||
			strings.HasPrefix(cleaned, "../") ||
			strings.Contains(cleaned, "\\") ||
			!hasSlash ||
			!isValidSkillDirName(top) {
			return fmt.Errorf("skills tar rejects unsafe path %q", hdr.Name)
		}
		if hdr.Size > maxUnpackSkillFileBytes {
			return fmt.Errorf("skill file %q exceeds %d bytes", cleaned, maxUnpackSkillFileBytes)
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxUnpackSkillFileBytes+1))
		if err != nil {
			return fmt.Errorf("read skill file %q: %w", cleaned, err)
		}
		if int64(len(data)) > maxUnpackSkillFileBytes {
			return fmt.Errorf("skill file %q exceeds %d bytes", cleaned, maxUnpackSkillFileBytes)
		}
		totalBytes += int64(len(data))
		if totalBytes > maxUnpackSkillTotalBytes {
			return fmt.Errorf("skills tar exceeds %d bytes", maxUnpackSkillTotalBytes)
		}
		dest := filepath.Join(stage, filepath.FromSlash(cleaned))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		mode := (os.FileMode(hdr.Mode) & 0o755) | 0o600
		if err := os.WriteFile(dest, data, mode); err != nil {
			return err
		}
	}
	if err := installStagedSkills(stage, target); err != nil {
		return err
	}
	if digest != "" {
		digestPath := filepath.Join(target, skillsDigestFileName)
		if err := os.WriteFile(digestPath, []byte(digest+"\n"), 0o644); err != nil {
			return err
		}
		ensureGitExcludeDigest(target)
	}
	return nil
}

func hasStagedSkillDirs(source string) bool {
	entries, err := os.ReadDir(source)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() && isValidSkillDirName(entry.Name()) {
			return true
		}
	}
	return false
}
