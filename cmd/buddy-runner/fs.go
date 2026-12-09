package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

const (
	defaultWorkspaceRoot = "/workspace"
	maxListEntries       = 1000
	maxPreviewBytes      = 1 << 20   // 1 MiB
	maxDownloadBytes     = 100 << 20 // 100 MiB
	maxWriteBytes        = 50 << 20  // 50 MiB
	fsTypeDir            = "dir"
	fsTypeFile           = "file"
	fsTypeSymlink        = "symlink"
)

func runFS(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("invalid: usage: buddy-runner fs <list|read|download|write|mkdir|delete> [flags]")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list":
		return runFSList(rest)
	case "read":
		return runFSRead(rest)
	case "download":
		return runFSDownload(rest)
	case "write":
		return runFSWrite(rest)
	case "mkdir":
		return runFSMkdir(rest)
	case "delete":
		return runFSDelete(rest)
	default:
		return fmt.Errorf("invalid: unknown fs subcommand %q", sub)
	}
}

func parseFSFlags(name string, args []string, extra func(*flag.FlagSet)) (rootDir, relPath string, err error) {
	fs := flag.NewFlagSet("fs "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	rootFlag := fs.String("root", defaultWorkspaceRoot, "Workspace root directory")
	pathFlag := fs.String("path", ".", "Workspace-relative path")
	if extra != nil {
		extra(fs)
	}
	if err := fs.Parse(args); err != nil {
		return "", "", fmt.Errorf("invalid: %w", err)
	}
	return *rootFlag, *pathFlag, nil
}

func openWorkspaceRoot(rootDir, rawRel string, allowRoot bool) (*os.Root, string, error) {
	rel, err := normalizeWorkspaceRelPath(rootDir, rawRel, allowRoot)
	if err != nil {
		return nil, "", err
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, "", fmt.Errorf("open workspace root %q: %w", rootDir, err)
	}
	return root, rel, nil
}

func normalizeWorkspaceRelPath(rootDir, raw string, allowRoot bool) (string, error) {
	if strings.ContainsRune(raw, 0) {
		return "", errors.New("forbidden: path contains NUL byte")
	}
	trimmed := raw
	if trimmed == "" || trimmed == "." || trimmed == "/" {
		if !allowRoot {
			return "", errors.New("invalid: path is required")
		}
		return ".", nil
	}
	cleanRoot := path.Clean(strings.TrimSpace(rootDir))
	if cleanRoot != "" && cleanRoot != "/" {
		if trimmed == cleanRoot {
			if !allowRoot {
				return "", errors.New("invalid: path is required")
			}
			return ".", nil
		}
		if after, ok := strings.CutPrefix(trimmed, cleanRoot+"/"); ok {
			trimmed = after
		}
	}
	if strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("forbidden: path %q must be relative to workspace", raw)
	}
	cleaned := path.Clean(trimmed)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("forbidden: path %q escapes workspace root", raw)
	}
	if cleaned == "." && !allowRoot {
		return "", errors.New("invalid: path cannot refer to workspace root")
	}
	return cleaned, nil
}

func wrapFSError(err error, rel string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("not found: %s", rel)
	}
	if errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "escapes from parent") {
		return fmt.Errorf("forbidden: %v", err)
	}
	return err
}

func runFSList(args []string) error {
	rootDir, rawRel, err := parseFSFlags("list", args, nil)
	if err != nil {
		return err
	}
	root, rel, err := openWorkspaceRoot(rootDir, rawRel, true)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	if rel != "." {
		info, lerr := root.Lstat(rel)
		if lerr != nil {
			return wrapFSError(lerr, rel)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("forbidden: refusing to traverse symlink %q", rel)
		}
		if !info.IsDir() {
			return fmt.Errorf("invalid: %q is not a directory", rel)
		}
	}

	dir, err := root.Open(rel)
	if err != nil {
		return wrapFSError(err, rel)
	}
	defer func() { _ = dir.Close() }()

	dirEntries, err := dir.ReadDir(maxListEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read directory %q: %w", rel, err)
	}
	truncated := len(dirEntries) > maxListEntries
	if truncated {
		dirEntries = dirEntries[:maxListEntries]
	}

	entries := make([]apiv1.FileEntry, 0, len(dirEntries))
	for _, de := range dirEntries {
		info, ierr := de.Info()
		if ierr != nil {
			continue
		}
		entryRel := de.Name()
		if rel != "." {
			entryRel = path.Join(rel, de.Name())
		}
		isSymlink := de.Type()&os.ModeSymlink != 0
		entryType := fsTypeFile
		if isSymlink {
			entryType = fsTypeSymlink
		} else if de.IsDir() {
			entryType = fsTypeDir
		}
		entries = append(entries, apiv1.FileEntry{
			Name:      de.Name(),
			Path:      entryRel,
			Type:      entryType,
			Size:      info.Size(),
			Mode:      info.Mode().String(),
			ModTime:   info.ModTime().UTC(),
			IsSymlink: isSymlink,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		iDir := entries[i].Type == fsTypeDir
		jDir := entries[j].Type == fsTypeDir
		if iDir != jDir {
			return iDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	displayPath := rel
	if displayPath == "." {
		displayPath = ""
	}
	return json.NewEncoder(os.Stdout).Encode(apiv1.ListFilesResponse{
		Path:      displayPath,
		Entries:   entries,
		Truncated: truncated,
	})
}

func openRegularFileInRoot(root *os.Root, rel string) (*os.File, os.FileInfo, error) {
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, nil, wrapFSError(err, rel)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("forbidden: refusing to follow symlink %q", rel)
	}
	if info.IsDir() {
		return nil, nil, fmt.Errorf("invalid: %q is a directory", rel)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("forbidden: %q is not a regular file", rel)
	}

	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, wrapFSError(err, rel)
	}
	fInfo, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, wrapFSError(err, rel)
	}
	if !fInfo.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, fmt.Errorf("forbidden: %q is not a regular file", rel)
	}
	return f, fInfo, nil
}

func runFSRead(args []string) error {
	rootDir, rawRel, err := parseFSFlags("read", args, nil)
	if err != nil {
		return err
	}
	root, rel, err := openWorkspaceRoot(rootDir, rawRel, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	f, info, err := openRegularFileInRoot(root, rel)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	data, err := io.ReadAll(io.LimitReader(f, maxPreviewBytes+1))
	if err != nil {
		return fmt.Errorf("read %q: %w", rel, err)
	}

	truncated := len(data) > maxPreviewBytes
	if truncated {
		data = trimIncompleteTrailingRune(data[:maxPreviewBytes])
	}

	sample := data
	if len(sample) > 512 {
		sample = sample[:512]
	}
	mimeType := "text/plain; charset=utf-8"
	if len(sample) > 0 {
		mimeType = http.DetectContentType(sample)
	}

	isBinary := bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
	resp := apiv1.ReadFileResponse{
		Path:      rel,
		Size:      info.Size(),
		MimeType:  mimeType,
		IsBinary:  isBinary,
		Truncated: truncated && !isBinary,
	}
	if !isBinary {
		resp.Content = string(data)
	}
	return json.NewEncoder(os.Stdout).Encode(resp)
}

func runFSDownload(args []string) error {
	rootDir, rawRel, err := parseFSFlags("download", args, nil)
	if err != nil {
		return err
	}
	root, rel, err := openWorkspaceRoot(rootDir, rawRel, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	f, info, err := openRegularFileInRoot(root, rel)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	if info.Size() > maxDownloadBytes {
		return fmt.Errorf("too large: file %q (%d bytes) exceeds %d byte download limit", rel, info.Size(), maxDownloadBytes)
	}
	if _, err := io.CopyN(os.Stdout, f, info.Size()); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("stream %q: %w", rel, err)
	}
	return nil
}

func runFSWrite(args []string) error {
	var framed bool
	rootDir, rawRel, err := parseFSFlags("write", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&framed, "framed", false, "Read length-prefixed chunks terminated by a zero-length frame")
	})
	if err != nil {
		return err
	}
	root, rel, err := openWorkspaceRoot(rootDir, rawRel, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	mode := os.FileMode(0o644)
	if info, lerr := root.Lstat(rel); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("forbidden: refusing to overwrite symlink %q", rel)
		}
		if info.IsDir() {
			return fmt.Errorf("invalid: %q is a directory", rel)
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return wrapFSError(lerr, rel)
	}

	parent := path.Dir(rel)
	if parent != "." {
		if merr := root.MkdirAll(parent, 0o755); merr != nil {
			return wrapFSError(merr, parent)
		}
	}

	tmpName := fmt.Sprintf(".buddy-tmp-%d-%d", os.Getpid(), time.Now().UnixNano())
	tmpRel := tmpName
	if parent != "." {
		tmpRel = path.Join(parent, tmpName)
	}
	tmpFile, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return wrapFSError(err, tmpRel)
	}
	_ = tmpFile.Chmod(mode)
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = root.Remove(tmpRel)
		}
	}()

	var written int64
	if framed {
		written, err = copyFramedUpload(tmpFile, os.Stdin, maxWriteBytes)
	} else {
		written, err = io.Copy(tmpFile, io.LimitReader(os.Stdin, maxWriteBytes+1))
	}
	if err != nil {
		_ = tmpFile.Close()
		return err
	}
	if written > maxWriteBytes {
		_ = tmpFile.Close()
		return fmt.Errorf("too large: upload exceeds %d byte limit", maxWriteBytes)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close %q: %w", rel, err)
	}
	if err := root.Rename(tmpRel, rel); err != nil {
		return wrapFSError(err, rel)
	}
	cleanupTmp = false

	return json.NewEncoder(os.Stdout).Encode(apiv1.WriteFileResponse{
		Path: rel,
		Size: written,
	})
}

func copyFramedUpload(dst io.Writer, src io.Reader, maxBytes int64) (int64, error) {
	var hdr [4]byte
	var total int64
	buf := make([]byte, 64*1024)
	for {
		if _, err := io.ReadFull(src, hdr[:]); err != nil {
			return total, fmt.Errorf("invalid: incomplete upload stream: %w", err)
		}
		chunkLen := binary.BigEndian.Uint32(hdr[:])
		if chunkLen == 0 {
			return total, nil
		}
		if int64(chunkLen) > int64(len(buf)) {
			return total, fmt.Errorf("invalid: frame size %d exceeds buffer", chunkLen)
		}
		if total+int64(chunkLen) > maxBytes {
			return total, fmt.Errorf("too large: upload exceeds %d byte limit", maxBytes)
		}
		if _, err := io.ReadFull(src, buf[:chunkLen]); err != nil {
			return total, fmt.Errorf("invalid: truncated upload frame: %w", err)
		}
		if _, err := dst.Write(buf[:chunkLen]); err != nil {
			return total, fmt.Errorf("write framed chunk: %w", err)
		}
		total += int64(chunkLen)
	}
}

func runFSMkdir(args []string) error {
	rootDir, rawRel, err := parseFSFlags("mkdir", args, nil)
	if err != nil {
		return err
	}
	root, rel, err := openWorkspaceRoot(rootDir, rawRel, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	if err := root.MkdirAll(rel, 0o755); err != nil {
		return wrapFSError(err, rel)
	}
	return json.NewEncoder(os.Stdout).Encode(apiv1.MkdirResponse{Path: rel})
}

func runFSDelete(args []string) error {
	var recursive bool
	rootDir, rawRel, err := parseFSFlags("delete", args, func(fs *flag.FlagSet) {
		fs.BoolVar(&recursive, "recursive", false, "Recursively delete directory contents")
	})
	if err != nil {
		return err
	}
	root, rel, err := openWorkspaceRoot(rootDir, rawRel, false)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	if _, err := root.Lstat(rel); err != nil {
		return wrapFSError(err, rel)
	}
	if recursive {
		err = root.RemoveAll(rel)
	} else {
		err = root.Remove(rel)
	}
	if err != nil {
		return wrapFSError(err, rel)
	}
	return json.NewEncoder(os.Stdout).Encode(apiv1.DeleteFileResponse{
		Path:    rel,
		Deleted: true,
	})
}

func trimIncompleteTrailingRune(data []byte) []byte {
	// Only strip an incomplete multi-byte UTF-8 sequence split across the read boundary
	// (at most utf8.UTFMax-1 bytes) so invalid interior bytes still trigger binary detection.
	for i := 1; i < utf8.UTFMax && i <= len(data); i++ {
		tail := data[len(data)-i:]
		if utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				return data[:len(data)-i]
			}
			return data
		}
	}
	return data
}
