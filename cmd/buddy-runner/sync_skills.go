package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	skillsDigestFileName     = ".buddy-skills-digest"
	maxUnpackSkillFileBytes  = 1 << 20
	maxUnpackSkillTotalBytes = 64 << 20
)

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
		if !strings.HasPrefix(entry.Name(), "buddy-") || !entry.IsDir() {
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
	for _, entry := range existing {
		if strings.HasPrefix(entry.Name(), "buddy-") {
			if err := os.Rename(filepath.Join(target, entry.Name()), filepath.Join(backup, entry.Name())); err != nil {
				return err
			}
			saved = append(saved, entry.Name())
		}
	}
	staged, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	for _, entry := range staged {
		if err := os.Rename(filepath.Join(stage, entry.Name()), filepath.Join(target, entry.Name())); err != nil {
			return err
		}
		installed = append(installed, entry.Name())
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
	line := skillsDigestFileName
	for _, l := range strings.Split(string(existing), "\n") {
		if strings.TrimSpace(l) == line {
			return
		}
	}
	var out string
	if len(existing) > 0 && !strings.HasSuffix(string(existing), "\n") {
		out = "\n"
	}
	out += line + "\n"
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
		if cleaned == "." || cleaned == ".." ||
			strings.HasPrefix(cleaned, "/") ||
			strings.HasPrefix(cleaned, "../") ||
			strings.Contains(cleaned, "\\") ||
			!strings.HasPrefix(cleaned, "buddy-") ||
			!strings.Contains(cleaned, "/") {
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
		mode := os.FileMode(hdr.Mode) & 0o755
		if mode == 0 {
			mode = 0o644
		}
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
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "buddy-") {
			return true
		}
	}
	return false
}
