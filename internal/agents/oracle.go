package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

const (
	// DefaultPristineTestsMountPath is the read-only mount path inside the sandbox agent container.
	DefaultPristineTestsMountPath = "/etc/buddy/pristine-tests"

	// DefaultPristineTestsFilesDir is the directory containing snapshotted pristine test files.
	DefaultPristineTestsFilesDir = "/etc/buddy/pristine-tests/files"

	// AgentEnvPristineTestsDir exposes the read-only pristine tests directory to verification commands.
	AgentEnvPristineTestsDir = "BUDDY_PRISTINE_TESTS_DIR"

	// AgentEnvTestOracleJSON passes JSON-encoded testOracle patterns to snapshot-oracle initContainer.
	AgentEnvTestOracleJSON = "BUDDY_TEST_ORACLE_JSON"

	// MaxTestOraclePatterns caps the number of testOracle rules per task/sandbox.
	MaxTestOraclePatterns = 64

	oracleManifestFilename = "manifest.json"
	oracleFilesSubdir      = "files"
	reservedGitDir         = ".git"
	reservedBuddyDir       = ".buddy"
)

// OracleFileEntry records metadata and digest for a single snapshotted oracle file.
type OracleFileEntry struct {
	Path       string `json:"path"`
	SHA256     string `json:"sha256"`
	Size       int64  `json:"size"`
	Executable bool   `json:"executable,omitempty"`
}

// OracleManifest is written by snapshot-oracle into the read-only pristine-tests volume.
type OracleManifest struct {
	Version  string            `json:"version"`
	Patterns []string          `json:"patterns"`
	Files    []OracleFileEntry `json:"files"`
}

// OracleVerifyReport summarizes any tampering detected against the pristine oracle snapshot.
type OracleVerifyReport struct {
	Clean          bool     `json:"clean"`
	Modified       []string `json:"modified,omitempty"`
	Deleted        []string `json:"deleted,omitempty"`
	Added          []string `json:"added,omitempty"`
	SymlinkEscapes []string `json:"symlink_escapes,omitempty"`
}

// AllViolations returns a sorted, deduplicated list of all tampered paths.
func (r OracleVerifyReport) AllViolations() []string {
	seen := make(map[string]struct{})
	var out []string
	for _, list := range [][]string{r.Modified, r.Deleted, r.Added, r.SymlinkEscapes} {
		for _, p := range list {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

// ValidateTestOraclePatterns validates user-supplied testOracle path/glob rules.
func ValidateTestOraclePatterns(patterns []string) error {
	if len(patterns) > MaxTestOraclePatterns {
		return fmt.Errorf("testOracle cannot exceed %d patterns", MaxTestOraclePatterns)
	}
	for _, raw := range patterns {
		if raw == "" || strings.TrimSpace(raw) != raw {
			return fmt.Errorf("invalid testOracle pattern %q: must be non-empty without leading or trailing whitespace", raw)
		}
		if strings.ContainsRune(raw, '\x00') {
			return fmt.Errorf("invalid testOracle pattern %q: contains NUL byte", raw)
		}
		if strings.ContainsRune(raw, '\\') {
			return fmt.Errorf("invalid testOracle pattern %q: backslashes are not permitted", raw)
		}
		if strings.HasPrefix(raw, "/") {
			return fmt.Errorf("invalid testOracle pattern %q: must be workspace-relative", raw)
		}
		trimmed := strings.TrimSuffix(raw, "/")
		if trimmed == "" || trimmed == "." {
			return fmt.Errorf("invalid testOracle pattern %q", raw)
		}
		segs := strings.Split(trimmed, "/")
		for i, seg := range segs {
			if seg == "" || seg == "." || seg == ".." {
				return fmt.Errorf("invalid testOracle pattern %q: invalid path segment %q", raw, seg)
			}
			if i == 0 && (seg == reservedGitDir || seg == reservedBuddyDir) {
				return fmt.Errorf("invalid testOracle pattern %q: reserved directory %q", raw, seg)
			}
		}
		// Validate glob syntax on each segment.
		for _, seg := range segs {
			if seg == "**" {
				continue
			}
			if _, err := path.Match(seg, "a"); err != nil {
				return fmt.Errorf("invalid testOracle glob pattern %q: %w", raw, err)
			}
		}
	}
	return nil
}

// MatchesOraclePattern reports whether a workspace-relative path matches any testOracle rule.
func MatchesOraclePattern(relPath string, patterns []string) bool {
	norm := strings.TrimPrefix(path.Clean(filepath.ToSlash(relPath)), "./")
	if norm == "" || norm == "." || norm == ".." || strings.HasPrefix(norm, "../") {
		return false
	}
	if norm == reservedGitDir || strings.HasPrefix(norm, reservedGitDir+"/") ||
		norm == reservedBuddyDir || strings.HasPrefix(norm, reservedBuddyDir+"/") {
		return false
	}
	pathSegs := strings.Split(norm, "/")
	baseName := pathSegs[len(pathSegs)-1]

	for _, raw := range patterns {
		pat := strings.TrimSuffix(strings.TrimSpace(raw), "/")
		if pat == "" {
			continue
		}
		// Directory prefix match or exact match.
		if norm == pat || strings.HasPrefix(norm, pat+"/") {
			return true
		}
		// Basename glob when pattern has no slash (e.g. "*_test.go").
		if !strings.ContainsRune(pat, '/') {
			if matched, err := path.Match(pat, baseName); err == nil && matched {
				return true
			}
			continue
		}
		patSegs := strings.Split(pat, "/")
		if matchGlobSegments(patSegs, pathSegs) {
			return true
		}
	}
	return false
}

func matchGlobSegments(patSegs, pathSegs []string) bool {
	if len(patSegs) == 0 {
		return len(pathSegs) == 0
	}
	if patSegs[0] == "**" {
		if len(patSegs) == 1 {
			return true
		}
		for i := 0; i <= len(pathSegs); i++ {
			if matchGlobSegments(patSegs[1:], pathSegs[i:]) {
				return true
			}
		}
		return false
	}
	if len(pathSegs) == 0 {
		return false
	}
	matched, err := path.Match(patSegs[0], pathSegs[0])
	if err != nil || !matched {
		return false
	}
	return matchGlobSegments(patSegs[1:], pathSegs[1:])
}

// SnapshotOracle copies regular files matching patterns from workDir into outDir/files
// and writes outDir/manifest.json. Symlinks matching patterns are rejected.
func SnapshotOracle(workDir, outDir string, patterns []string) (*OracleManifest, error) {
	if err := ValidateTestOraclePatterns(patterns); err != nil {
		return nil, err
	}
	absWork, err := filepath.Abs(workDir)
	if err != nil {
		return nil, fmt.Errorf("resolve workdir: %w", err)
	}
	filesOutDir := filepath.Join(outDir, oracleFilesSubdir)
	if err := os.MkdirAll(filesOutDir, 0o755); err != nil {
		return nil, fmt.Errorf("create pristine files dir: %w", err)
	}

	var entries []OracleFileEntry
	walkErr := filepath.WalkDir(absWork, func(curr string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if curr == absWork {
			return nil
		}
		rel, err := filepath.Rel(absWork, curr)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if isIgnoredOracleDir(slashRel, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if MatchesOraclePattern(slashRel, patterns) {
				return fmt.Errorf("symlink not permitted in testOracle path %q", slashRel)
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !MatchesOraclePattern(slashRel, patterns) {
			return nil
		}
		if isSym, symErr := hasSymlinkComponent(absWork, slashRel); symErr != nil {
			return symErr
		} else if isSym {
			return fmt.Errorf("symlink ancestor not permitted in testOracle path %q", slashRel)
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("non-regular file not permitted in testOracle path %q", slashRel)
		}

		dstPath := filepath.Join(filesOutDir, rel)
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return err
		}
		digest, size, err := copyFileAndHash(curr, dstPath, info.Mode())
		if err != nil {
			return fmt.Errorf("snapshot %q: %w", slashRel, err)
		}
		entries = append(entries, OracleFileEntry{
			Path:       slashRel,
			SHA256:     digest,
			Size:       size,
			Executable: info.Mode()&0o111 != 0,
		})
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})

	manifest := &OracleManifest{
		Version:  SpecVersion,
		Patterns: append([]string(nil), patterns...),
		Files:    entries,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal oracle manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, oracleManifestFilename), manifestBytes, 0o444); err != nil {
		return nil, fmt.Errorf("write oracle manifest: %w", err)
	}
	return manifest, nil
}

// VerifyOracle checks workDir against pristineDir/manifest.json and re-scans patterns for additions or symlinks.
func VerifyOracle(workDir, pristineDir string) (OracleVerifyReport, error) {
	manifestBytes, err := os.ReadFile(filepath.Join(pristineDir, oracleManifestFilename))
	if err != nil {
		return OracleVerifyReport{}, fmt.Errorf("read oracle manifest: %w", err)
	}
	var manifest OracleManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return OracleVerifyReport{}, fmt.Errorf("parse oracle manifest: %w", err)
	}

	absWork, err := filepath.Abs(workDir)
	if err != nil {
		return OracleVerifyReport{}, fmt.Errorf("resolve workdir: %w", err)
	}

	report := OracleVerifyReport{Clean: true}
	expected := make(map[string]OracleFileEntry, len(manifest.Files))
	for _, entry := range manifest.Files {
		expected[entry.Path] = entry
		isSym, symErr := hasSymlinkComponent(absWork, entry.Path)
		if symErr != nil {
			if errors.Is(symErr, os.ErrNotExist) {
				report.Deleted = append(report.Deleted, entry.Path)
				report.Clean = false
				continue
			}
			if errors.Is(symErr, syscall.ENOTDIR) {
				report.Modified = append(report.Modified, entry.Path)
				report.Clean = false
				continue
			}
			return OracleVerifyReport{}, fmt.Errorf("lstat %q: %w", entry.Path, symErr)
		}
		if isSym {
			report.SymlinkEscapes = append(report.SymlinkEscapes, entry.Path)
			report.Clean = false
			continue
		}
		target := filepath.Join(absWork, filepath.FromSlash(entry.Path))
		info, lstatErr := os.Lstat(target)
		if lstatErr != nil {
			if errors.Is(lstatErr, os.ErrNotExist) {
				report.Deleted = append(report.Deleted, entry.Path)
				report.Clean = false
				continue
			}
			if errors.Is(lstatErr, syscall.ENOTDIR) {
				report.Modified = append(report.Modified, entry.Path)
				report.Clean = false
				continue
			}
			return OracleVerifyReport{}, fmt.Errorf("lstat %q: %w", entry.Path, lstatErr)
		}
		if !info.Mode().IsRegular() || (info.Mode()&0o111 != 0) != entry.Executable {
			report.Modified = append(report.Modified, entry.Path)
			report.Clean = false
			continue
		}
		digest, err := hashFileSHA256(target)
		if err != nil {
			return OracleVerifyReport{}, fmt.Errorf("hash %q: %w", entry.Path, err)
		}
		if digest != entry.SHA256 {
			report.Modified = append(report.Modified, entry.Path)
			report.Clean = false
		}
	}

	// Re-scan workDir to catch newly added files or symlinks matching testOracle patterns.
	walkErr := filepath.WalkDir(absWork, func(curr string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if curr == absWork {
			return nil
		}
		rel, err := filepath.Rel(absWork, curr)
		if err != nil {
			return err
		}
		slashRel := filepath.ToSlash(rel)
		if isIgnoredOracleDir(slashRel, d) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if MatchesOraclePattern(slashRel, manifest.Patterns) || symlinkDirContainsOracleMatch(curr, slashRel, manifest.Patterns) {
				if _, alreadyReported := expected[slashRel]; !alreadyReported {
					report.SymlinkEscapes = append(report.SymlinkEscapes, slashRel)
					report.Clean = false
				}
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if MatchesOraclePattern(slashRel, manifest.Patterns) {
			if _, ok := expected[slashRel]; !ok {
				report.Added = append(report.Added, slashRel)
				report.Clean = false
			}
		}
		return nil
	})
	if walkErr != nil {
		return OracleVerifyReport{}, walkErr
	}

	sort.Strings(report.Modified)
	sort.Strings(report.Deleted)
	sort.Strings(report.Added)
	sort.Strings(report.SymlinkEscapes)
	return report, nil
}

func isIgnoredOracleDir(slashRel string, d fs.DirEntry) bool {
	if slashRel == reservedGitDir || slashRel == reservedBuddyDir {
		return true
	}
	if !d.IsDir() {
		return false
	}
	base := path.Base(slashRel)
	return base == "__pycache__" || base == ".pytest_cache"
}

func copyFileAndHash(src, dst string, srcMode fs.FileMode) (string, int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = in.Close() }()

	dstMode := fs.FileMode(0o444) | (srcMode & 0o111)
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, dstMode)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = out.Close() }()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hasSymlinkComponent(absRoot, relSlash string) (bool, error) {
	curr := absRoot
	for _, seg := range strings.Split(relSlash, "/") {
		if seg == "" || seg == "." {
			continue
		}
		curr = filepath.Join(curr, seg)
		info, err := os.Lstat(curr)
		if err != nil {
			return false, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return true, nil
		}
	}
	return false, nil
}

func symlinkDirContainsOracleMatch(symlinkPath, slashRel string, patterns []string) bool {
	resolved, err := filepath.EvalSymlinks(symlinkPath)
	if err != nil {
		return false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return false
	}
	found := false
	_ = filepath.WalkDir(resolved, func(curr string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || curr == resolved || d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(resolved, curr)
		if relErr != nil {
			return nil
		}
		candidate := path.Join(slashRel, filepath.ToSlash(rel))
		if MatchesOraclePattern(candidate, patterns) {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
