package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() {
		os.Stdout = oldStdout
	}()

	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = buf.ReadFrom(r)
		close(done)
	}()

	runErr := fn()
	_ = w.Close()
	<-done
	_ = r.Close()
	return buf.String(), runErr
}

func withStdin(t *testing.T, data []byte, fn func() error) (string, error) {
	t.Helper()
	oldStdin := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin = r
	defer func() {
		os.Stdin = oldStdin
	}()
	go func() {
		_, _ = w.Write(data)
		_ = w.Close()
	}()
	out, runErr := captureStdout(t, fn)
	_ = r.Close()
	return out, runErr
}

func TestFSListAndConfinement(t *testing.T) {
	ws := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(ws, "escape-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, "empty-dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	out, err := captureStdout(t, func() error {
		return runFS([]string{"list", "--root", ws, "--path", "empty-dir"})
	})
	if err != nil {
		t.Fatalf("list empty dir failed: %v", err)
	}
	var emptyResp apiv1.ListFilesResponse
	if err := json.Unmarshal([]byte(out), &emptyResp); err != nil {
		t.Fatalf("unmarshal empty list: %v", err)
	}
	if len(emptyResp.Entries) != 0 {
		t.Fatalf("expected 0 entries in empty dir, got %+v", emptyResp.Entries)
	}

	out, err = captureStdout(t, func() error {
		return runFS([]string{"list", "--root", ws, "--path", "."})
	})
	if err != nil {
		t.Fatalf("list root failed: %v", err)
	}
	var listResp apiv1.ListFilesResponse
	if err := json.Unmarshal([]byte(out), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(listResp.Entries) != 4 || listResp.Entries[0].Name != "empty-dir" || listResp.Entries[0].Type != fsTypeDir {
		t.Fatalf("expected dir first then files, got %+v", listResp.Entries)
	}

	// Path traversal and symlink escape must be rejected.
	if _, err := captureStdout(t, func() error {
		return runFS([]string{"read", "--root", ws, "--path", "../secret.txt"})
	}); err == nil || !strings.Contains(err.Error(), "forbidden:") {
		t.Fatalf("expected forbidden error on traversal, got %v", err)
	}
	if _, err := captureStdout(t, func() error {
		return runFS([]string{"read", "--root", ws, "--path", "escape-link"})
	}); err == nil || !strings.Contains(err.Error(), "forbidden:") {
		t.Fatalf("expected forbidden error on symlink read, got %v", err)
	}
}

func TestFSReadBinaryFIFOAndTruncation(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	bigBytes := bytes.Repeat([]byte("x"), maxPreviewBytes+100)
	if err := os.WriteFile(filepath.Join(ws, "big.txt"), bigBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	largeInvalid := bytes.Repeat([]byte{0xff}, maxPreviewBytes+100)
	if err := os.WriteFile(filepath.Join(ws, "large-bin.dat"), largeInvalid, 0o644); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(ws, "pipe.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := captureStdout(t, func() error {
		return runFS([]string{"read", "--root", ws, "--path", "bin.dat"})
	})
	if err != nil {
		t.Fatalf("read binary failed: %v", err)
	}
	var binResp apiv1.ReadFileResponse
	if err := json.Unmarshal([]byte(out), &binResp); err != nil {
		t.Fatal(err)
	}
	if !binResp.IsBinary || binResp.Content != "" {
		t.Fatalf("expected IsBinary=true and empty content, got %+v", binResp)
	}

	out, err = captureStdout(t, func() error {
		return runFS([]string{"read", "--root", ws, "--path", "big.txt"})
	})
	if err != nil {
		t.Fatalf("read big.txt failed: %v", err)
	}
	var bigResp apiv1.ReadFileResponse
	if err := json.Unmarshal([]byte(out), &bigResp); err != nil {
		t.Fatal(err)
	}
	if !bigResp.Truncated || len(bigResp.Content) != maxPreviewBytes {
		t.Fatalf(
			"expected Truncated=true and len=%d, got truncated=%v len=%d",
			maxPreviewBytes, bigResp.Truncated, len(bigResp.Content),
		)
	}

	out, err = captureStdout(t, func() error {
		return runFS([]string{"read", "--root", ws, "--path", "large-bin.dat"})
	})
	if err != nil {
		t.Fatalf("read large-bin.dat failed: %v", err)
	}
	var largeBinResp apiv1.ReadFileResponse
	if err := json.Unmarshal([]byte(out), &largeBinResp); err != nil {
		t.Fatal(err)
	}
	if !largeBinResp.IsBinary || largeBinResp.Content != "" {
		t.Fatalf("expected large invalid UTF-8 file to be detected as binary, got %+v", largeBinResp)
	}

	if _, err := captureStdout(t, func() error {
		return runFS([]string{"read", "--root", ws, "--path", "pipe.fifo"})
	}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected non-regular file rejection for FIFO, got %v", err)
	}
}

func TestFSWriteMkdirDownloadDelete(t *testing.T) {
	ws := t.TempDir()

	if _, err := captureStdout(t, func() error {
		return runFS([]string{"mkdir", "--root", ws, "--path", "nested/dir"})
	}); err != nil {
		t.Fatalf("mkdir failed: %v", err)
	}

	out, err := withStdin(t, []byte("hello world\n"), func() error {
		return runFS([]string{"write", "--root", ws, "--path", "nested/dir/hello.txt"})
	})
	if err != nil {
		t.Fatalf("write failed: %v", err)
	}
	var writeResp apiv1.WriteFileResponse
	if err := json.Unmarshal([]byte(out), &writeResp); err != nil {
		t.Fatal(err)
	}
	if writeResp.Path != "nested/dir/hello.txt" || writeResp.Size != 12 {
		t.Fatalf("unexpected write response: %+v", writeResp)
	}

	// Overwriting an executable file must preserve its permission bits.
	scriptPath := filepath.Join(ws, "run.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := withStdin(t, []byte("#!/bin/sh\necho 2\n"), func() error {
		return runFS([]string{"write", "--root", ws, "--path", "run.sh"})
	}); err != nil {
		t.Fatalf("overwrite run.sh failed: %v", err)
	}
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Fatalf("expected preserved mode 0755, got %o", info.Mode().Perm())
	}

	dl, err := captureStdout(t, func() error {
		return runFS([]string{"download", "--root", ws, "--path", "nested/dir/hello.txt"})
	})
	if err != nil || dl != "hello world\n" {
		t.Fatalf("unexpected download output %q, err=%v", dl, err)
	}

	if _, err := captureStdout(t, func() error {
		return runFS([]string{"delete", "--root", ws, "--path", "."})
	}); err == nil {
		t.Fatal("expected error deleting workspace root")
	}

	if _, err := captureStdout(t, func() error {
		return runFS([]string{"delete", "--root", ws, "--path", "nested", "--recursive"})
	}); err != nil {
		t.Fatalf("recursive delete failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ws, "nested")); !os.IsNotExist(err) {
		t.Fatalf("expected nested dir to be removed, stat err=%v", err)
	}

	// Leading/trailing whitespace in filenames must be preserved across write and delete.
	if _, err := withStdin(t, []byte("normal"), func() error {
		return runFS([]string{"write", "--root", ws, "--path", "report"})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := withStdin(t, []byte("trailing-space"), func() error {
		return runFS([]string{"write", "--root", ws, "--path", "report "})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := captureStdout(t, func() error {
		return runFS([]string{"delete", "--root", ws, "--path", "report "})
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, "report")); err != nil {
		t.Fatalf("expected 'report' to remain intact after deleting 'report ', err=%v", err)
	}

	// Filenames near NAME_MAX (e.g. 250 bytes) must succeed without tmp-name overflow.
	longName := strings.Repeat("a", 250)
	if _, err := withStdin(t, []byte("long-name-content"), func() error {
		return runFS([]string{"write", "--root", ws, "--path", longName})
	}); err != nil {
		t.Fatalf("write 250-char filename failed: %v", err)
	}

	// Incomplete framed stream (missing terminating zero-length frame) must preserve existing file.
	keepPath := filepath.Join(ws, "keep.txt")
	if err := os.WriteFile(keepPath, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	incompleteFrame := []byte{0, 0, 0, 4, 't', 'r', 'u', 'n'} // 4-byte chunk without terminating 0-frame
	if _, err := withStdin(t, incompleteFrame, func() error {
		return runFS([]string{"write", "--framed", "--root", ws, "--path", "keep.txt"})
	}); err == nil {
		t.Fatal("expected error for incomplete framed upload")
	}
	gotKeep, err := os.ReadFile(keepPath)
	if err != nil || string(gotKeep) != "original" {
		t.Fatalf("expected original file to remain untouched, got %q err=%v", string(gotKeep), err)
	}
}
