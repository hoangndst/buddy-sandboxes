package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
)

const maxFinishSnapshotDiffBytes = 64 * 1024

type finishSnapshot struct {
	HasResult bool            `json:"hasResult"`
	Result    json.RawMessage `json:"result,omitempty"`
	DiffStat  string          `json:"diffStat,omitempty"`
	Diff      string          `json:"diff,omitempty"`
}

type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.max - b.buf.Len()
	if remaining <= 0 {
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *cappedBuffer) String() string {
	return b.buf.String()
}

func dispatchUtilityCommand(cmd string, args []string) error {
	switch cmd {
	case "bootstrap":
		if err := runBootstrap(args); err != nil {
			return fmt.Errorf("bootstrap error: %w", err)
		}
		return nil
	case "finish-snapshot":
		if err := runFinishSnapshot(args, os.Stdout); err != nil {
			return fmt.Errorf("finish snapshot error: %w", err)
		}
		return nil
	case "control-token":
		if err := runControlToken(os.Stdin); err != nil {
			return fmt.Errorf("control token error: %w", err)
		}
		return nil
	case "serve":
		if err := runServeControl(args); err != nil {
			return fmt.Errorf("control serve error: %w", err)
		}
		return nil
	default:
		return dispatchSkillsCommand(cmd, args)
	}
}

func runFinishSnapshot(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("finish-snapshot", flag.ContinueOnError)
	resultFile := fs.String("result-file", agents.DefaultResultFile, "Path to result JSON")
	workDir := fs.String("workdir", "/workspace", "Working directory for git diff")
	includeDiff := fs.Bool("include-diff", false, "Include git diff stat and patch")
	if err := fs.Parse(args); err != nil {
		return err
	}

	snap := collectFinishSnapshot(*resultFile, *workDir, *includeDiff)
	enc := json.NewEncoder(stdout)
	if err := enc.Encode(snap); err != nil {
		return fmt.Errorf("encode finish snapshot: %w", err)
	}
	return nil
}

func collectFinishSnapshot(resultFile, workDir string, includeDiff bool) finishSnapshot {
	var snap finishSnapshot
	if raw, err := os.ReadFile(strings.TrimSpace(resultFile)); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		trimmed := bytes.TrimSpace(raw)
		if json.Valid(trimmed) {
			snap.HasResult = true
			snap.Result = append(json.RawMessage(nil), trimmed...)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		snap.HasResult = false
	}

	if includeDiff && strings.TrimSpace(workDir) != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		snap.DiffStat, snap.Diff = collectLocalGitDiff(ctx, workDir)
	}
	return snap
}

func collectLocalGitDiff(ctx context.Context, workDir string) (string, string) {
	if err := exec.CommandContext(ctx, "git", "-C", workDir, "rev-parse", "--is-inside-work-tree").Run(); err != nil {
		return "", ""
	}
	diffRef := "HEAD"
	if err := exec.CommandContext(ctx, "git", "-C", workDir, "rev-parse", "--verify", "HEAD").Run(); err != nil {
		diffRef = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
	}
	_ = exec.CommandContext(ctx, "git", "-C", workDir, "add", "-A", "-N", "--", ".", ":(exclude).buddy").Run()

	statOut := &cappedBuffer{max: maxFinishSnapshotDiffBytes}
	statCmd := exec.CommandContext(
		ctx, "git", "-C", workDir, "-c", "core.fsmonitor=",
		"diff", "--no-ext-diff", "--stat", diffRef, "--", ".", ":(exclude).buddy",
	)
	statCmd.Stdout = statOut
	_ = statCmd.Run()

	patchOut := &cappedBuffer{max: maxFinishSnapshotDiffBytes}
	patchCmd := exec.CommandContext(
		ctx, "git", "-C", workDir, "-c", "core.fsmonitor=",
		"diff", "--no-ext-diff", diffRef, "--", ".", ":(exclude).buddy",
	)
	patchCmd.Stdout = patchOut
	_ = patchCmd.Run()

	return statOut.String(), patchOut.String()
}
