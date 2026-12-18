package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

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
