package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// MaxCompressedBytes is the maximum allowed compressed size for a repacked/cached plugin archive (16 MiB).
	MaxCompressedBytes = 16 << 20
	// MaxDownloadCompressedBytes is the maximum allowed compressed size streamed from an upstream repository tarball (64 MiB).
	MaxDownloadCompressedBytes = 64 << 20
	// MaxUncompressedBytes is the maximum allowed total uncompressed archive size (64 MiB).
	MaxUncompressedBytes = 64 << 20
	// MaxFileBytes is the maximum allowed single file size inside an archive (1 MiB).
	MaxFileBytes = 1 << 20
	// MaxFiles is the maximum allowed file count inside an archive.
	MaxFiles = 2048
	// MaxDepth is the maximum allowed relative directory depth inside a plugin archive.
	MaxDepth = 12
	// MaxScannedEntries is the maximum number of tar headers scanned during stream filtering.
	MaxScannedEntries = 100_000
	// MaxScannedStreamBytes is the maximum raw decompressed tar bytes scanned during stream filtering.
	MaxScannedStreamBytes = 256 << 20
	skillFileName         = "SKILL.md"
	// rootPluginManifestFile is the standard root plugin manifest filename.
	rootPluginManifestFile = "plugin.json"
)

var (
	// ErrInvalidSubpath is returned when subpath attempts traversal or is absolute.
	ErrInvalidSubpath = errors.New("invalid plugin subpath")
	// ErrUnsafeArchiveEntry is returned for symlinks, hardlinks, devices, setuid, or zip-slip entries.
	ErrUnsafeArchiveEntry = errors.New("unsafe archive entry")
	// ErrArchiveLimitExceeded is returned when uncompressed size, file size, count, or depth limits are exceeded.
	ErrArchiveLimitExceeded = errors.New("archive extraction limit exceeded")
	// ErrMissingPluginManifest is returned when plugin.json is absent at the selected subpath.
	ErrMissingPluginManifest = errors.New("plugin.json is required")
	// ErrInvalidMCPConfig is returned when mcp.json violates declarative security rules.
	ErrInvalidMCPConfig = errors.New("invalid mcp.json configuration")

	// pluginManifestPaths defines candidate manifest paths in deterministic priority order.
	pluginManifestPaths = []string{
		rootPluginManifestFile,
		".plugin/plugin.json",
		".claude-plugin/plugin.json",
		".cursor-plugin/plugin.json",
		".antigravity-plugin/plugin.json",
		".codex-plugin/plugin.json",
		".kimi-plugin/plugin.json",
	}

	// pluginMCPConfigPaths defines candidate MCP config paths in deterministic priority order.
	pluginMCPConfigPaths = []string{
		"mcp.json",
		".mcp.json",
		"mcp_config.json",
	}
)

// PluginAuthor holds optional author metadata parsed from plugin.json.
// It accepts either a plain string ("Acme") or an object ({name, email, url}).
type PluginAuthor struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
	URL   string `json:"url,omitempty"`
}

// UnmarshalJSON parses author metadata from either a JSON string or an object.
func (a *PluginAuthor) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*a = PluginAuthor{}
		return nil
	}
	if trimmed[0] == '"' {
		var name string
		if err := json.Unmarshal(trimmed, &name); err != nil {
			return err
		}
		*a = PluginAuthor{Name: strings.TrimSpace(name)}
		return nil
	}
	if trimmed[0] == '{' {
		var obj struct {
			Name  string `json:"name"`
			Email string `json:"email"`
			URL   string `json:"url"`
		}
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return err
		}
		*a = PluginAuthor{
			Name:  strings.TrimSpace(obj.Name),
			Email: strings.TrimSpace(obj.Email),
			URL:   strings.TrimSpace(obj.URL),
		}
		return nil
	}
	return fmt.Errorf("author must be a string or object")
}

// PluginManifest represents the declarative metadata parsed from plugin.json.
type PluginManifest struct {
	Schema      string        `json:"$schema,omitempty"`
	Name        string        `json:"name"`
	DisplayName string        `json:"displayName,omitempty"`
	Version     string        `json:"version"`
	Description string        `json:"description"`
	Author      *PluginAuthor `json:"author,omitempty"`
	Category    string        `json:"category,omitempty"`
	Homepage    string        `json:"homepage,omitempty"`
	License     string        `json:"license,omitempty"`
	Keywords    []string      `json:"keywords,omitempty"`
	Icon        string        `json:"icon,omitempty"`
	Logo        string        `json:"logo,omitempty"`
	IconURL     string        `json:"iconUrl,omitempty"`
	MCPServers  any           `json:"mcpServers,omitempty"`
}

// MCPServerDefinition holds sanitized declarative MCP endpoint settings extracted from mcp.json.
// Secret header values are always stripped; only header name hints are retained.
type MCPServerDefinition struct {
	Name       string `json:"name"`
	URL        string `json:"url"`
	Transport  string `json:"transport,omitempty"`
	AuthType   string `json:"authType,omitempty"`
	HeaderName string `json:"headerName,omitempty"`
}

// SkillMetadata holds metadata for a discovered skill under skills/<name>/SKILL.md.
type SkillMetadata struct {
	Name        string
	Description string
	RelDir      string // relative to subpath, e.g. "skills/my-skill"
}

// SkillFile holds a single extracted skill or reference file ready for sandbox delivery.
type SkillFile struct {
	RelPath string // relative to skill directory, e.g. "SKILL.md" or "references/api.md"
	Data    []byte
}

// ParsedPlugin contains validated declarative plugin metadata extracted from a pinned tarball.
type ParsedPlugin struct {
	Manifest         PluginManifest
	MCPServers       []MCPServerDefinition
	DiscoveredSkills []SkillMetadata
	SkippedPaths     []string
}

// ValidateSubpath normalizes and validates a relative POSIX subpath (empty allowed).
func ValidateSubpath(subpath string) (string, error) {
	raw := strings.TrimSpace(subpath)
	if raw == "" || raw == "." {
		return "", nil
	}
	if strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\\x00") {
		return "", ErrInvalidSubpath
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", ErrInvalidSubpath
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", ErrInvalidSubpath
	}
	if depth := len(strings.Split(cleaned, "/")); depth > MaxDepth {
		return "", fmt.Errorf("%w: subpath depth exceeds %d", ErrArchiveLimitExceeded, MaxDepth)
	}
	return cleaned, nil
}

func validateArchiveEntryPath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, '\x00') || strings.ContainsRune(name, '\\') {
		return "", fmt.Errorf("%w: invalid entry path %q", ErrUnsafeArchiveEntry, name)
	}
	if strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("%w: absolute path %q", ErrUnsafeArchiveEntry, name)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: control character in path %q", ErrUnsafeArchiveEntry, name)
		}
	}
	trimmed := strings.TrimSuffix(name, "/")
	if trimmed == "" || trimmed == "." {
		return ".", nil
	}
	parts := strings.Split(trimmed, "/")
	for _, p := range parts {
		if p == ".." {
			return "", fmt.Errorf("%w: path traversal in %q", ErrUnsafeArchiveEntry, name)
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: path traversal in %q", ErrUnsafeArchiveEntry, name)
	}
	return cleaned, nil
}

func isSafeRelativeLinkTarget(linkname string) bool {
	trimmed := strings.TrimSpace(linkname)
	if trimmed == "" || strings.HasPrefix(trimmed, "/") || strings.ContainsAny(trimmed, "\\\x00") {
		return false
	}
	for _, p := range strings.Split(trimmed, "/") {
		if p == ".." {
			return false
		}
	}
	return true
}

func isSkippedPrefix(rel string) bool {
	if rel == "hooks" || strings.HasPrefix(rel, "hooks/") {
		return true
	}
	if rel == ".git" || strings.HasPrefix(rel, ".git/") {
		return true
	}
	if rel == "node_modules" || strings.HasPrefix(rel, "node_modules/") {
		return true
	}
	return false
}

func isSkippedPrefixPath(cleanPath string) bool {
	if isSkippedPrefix(cleanPath) {
		return true
	}
	if idx := strings.IndexByte(cleanPath, '/'); idx >= 0 {
		return isSkippedPrefix(cleanPath[idx+1:])
	}
	return false
}

func isPluginSkillContentPath(rel string) bool {
	var after string
	switch {
	case strings.HasPrefix(rel, "skills/"):
		after = strings.TrimPrefix(rel, "skills/")
	default:
		idx := strings.Index(rel, "/skills/")
		if idx < 0 {
			return false
		}
		after = rel[idx+len("/skills/"):]
	}
	// Require at least <skill-dir>/<file> under skills/.
	return after != "" && strings.Contains(after, "/")
}

func isMCPConfigFileName(rel string) bool {
	base := strings.ToLower(path.Base(rel))
	return strings.HasSuffix(base, ".json") && strings.Contains(base, "mcp")
}

func isPluginFilePath(rel string) bool {
	if path.Base(rel) == ".gitmodules" {
		return true
	}
	for _, p := range pluginManifestPaths {
		if rel == p || strings.HasSuffix(rel, "/"+p) {
			return true
		}
	}
	if isMCPConfigFileName(rel) {
		return true
	}
	return isPluginSkillContentPath(rel)
}

func isUnderSubpathCandidate(cleanPath, sub string) bool {
	if sub == "" {
		return true
	}
	if cleanPath == sub || strings.HasPrefix(cleanPath, sub+"/") {
		return true
	}
	if idx := strings.IndexByte(cleanPath, '/'); idx >= 0 {
		rest := cleanPath[idx+1:]
		if rest == sub || strings.HasPrefix(rest, sub+"/") {
			return true
		}
	}
	return false
}

func findFirstMatchingFile(files map[string][]byte, candidates []string) ([]byte, string, bool) {
	for _, candidate := range candidates {
		if data, ok := files[candidate]; ok {
			return data, candidate, true
		}
	}
	return nil, "", false
}

type rawArchiveEntry struct {
	cleanPath string
	isDir     bool
	mode      int64
	data      []byte
}

func detectSingleTopDir(entries []rawArchiveEntry) (string, bool) {
	topPrefix := ""
	allShareTop := len(entries) > 0
	for _, e := range entries {
		idx := strings.IndexByte(e.cleanPath, '/')
		if idx < 0 {
			if !e.isDir {
				return "", false
			}
			first := e.cleanPath
			if topPrefix == "" {
				topPrefix = first
			} else if topPrefix != first {
				return "", false
			}
			continue
		}
		first := e.cleanPath[:idx]
		if topPrefix == "" {
			topPrefix = first
		} else if topPrefix != first {
			return "", false
		}
	}
	if topPrefix == "skills" || topPrefix == "plugins" || topPrefix == "agents" || strings.HasSuffix(topPrefix, "-plugin") || topPrefix == ".plugin" {
		return "", false
	}
	return topPrefix, allShareTop
}

func detectSingleTopDirForSubpath(entries []rawArchiveEntry, sub string) (string, bool) {
	topPrefix, ok := detectSingleTopDir(entries)
	if !ok || sub == "" {
		return topPrefix, ok
	}
	wantPrefix := topPrefix + "/" + sub
	for _, e := range entries {
		if e.cleanPath == wantPrefix || strings.HasPrefix(e.cleanPath, wantPrefix+"/") {
			return topPrefix, true
		}
	}
	return "", false
}

func isSkippableOversizedSkillAsset(cleanPath string) bool {
	return isPluginSkillContentPath(cleanPath) && path.Base(cleanPath) != skillFileName
}

func readBoundedPluginFile(tr *tar.Reader, cleanPath string, hdrSize int64) ([]byte, bool, error) {
	if hdrSize > MaxFileBytes {
		if isSkippableOversizedSkillAsset(cleanPath) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("%w: file %q exceeds %d bytes", ErrArchiveLimitExceeded, cleanPath, MaxFileBytes)
	}
	data, err := io.ReadAll(io.LimitReader(tr, MaxFileBytes+1))
	if err != nil {
		return nil, false, fmt.Errorf("read tar file %q: %w", cleanPath, err)
	}
	if int64(len(data)) > MaxFileBytes {
		if isSkippableOversizedSkillAsset(cleanPath) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("%w: file %q exceeds %d bytes", ErrArchiveLimitExceeded, cleanPath, MaxFileBytes)
	}
	return data, false, nil
}

// extractSafeFiles reads and validates a gzipped tarball, filtering non-plugin files before
// applying MaxFiles/MaxFileBytes/MaxUncompressedBytes while still bounding total scanned stream
// bytes and tar headers against zip bombs.
func extractSafeFiles(archiveBytes []byte, subpath string) (map[string][]byte, []string, error) {
	if int64(len(archiveBytes)) > MaxCompressedBytes {
		return nil, nil, ErrArchiveTooLarge
	}
	return extractSafeFilesFromReader(bytes.NewReader(archiveBytes), subpath)
}

func extractSafeFilesFromReader(r io.Reader, subpath string) (map[string][]byte, []string, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, nil, fmt.Errorf("open gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(io.LimitReader(gz, MaxScannedStreamBytes+1))
	var totalBytes int64
	var fileCount int
	var scannedEntries int

	var entries []rawArchiveEntry

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read tar entry: %w", err)
		}
		scannedEntries++
		if scannedEntries > MaxScannedEntries {
			return nil, nil, fmt.Errorf("%w: exceeds max scanned entries %d", ErrArchiveLimitExceeded, MaxScannedEntries)
		}

		// Reject special entry types (symlinks, hardlinks, FIFOs, devices).
		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeDir:
		case tar.TypeXHeader, tar.TypeXGlobalHeader:
			continue
		default:
			cleanRaw, pErr := validateArchiveEntryPath(hdr.Name)
			if pErr == nil && (!isUnderSubpathCandidate(cleanRaw, subpath) || !isPluginFilePath(cleanRaw)) && hdr.Typeflag == tar.TypeSymlink {
				if isSafeRelativeLinkTarget(hdr.Linkname) {
					continue
				}
				if strings.Count(cleanRaw, "/") >= 2 {
					// Ignore deep non-plugin symlinks in large monorepos; symlinks are never extracted.
					continue
				}
			}
			return nil, nil, fmt.Errorf("%w: unsupported entry type %q for %q", ErrUnsafeArchiveEntry, hdr.Typeflag, hdr.Name)
		}

		if hdr.Mode&0o6000 != 0 {
			return nil, nil, fmt.Errorf("%w: setuid/setgid bit forbidden on %q", ErrUnsafeArchiveEntry, hdr.Name)
		}

		cleanPath, err := validateArchiveEntryPath(hdr.Name)
		if err != nil {
			return nil, nil, err
		}
		if cleanPath == "." {
			continue
		}

		isDir := hdr.Typeflag == tar.TypeDir
		if isDir {
			if subpath != "" && !isUnderSubpathCandidate(cleanPath, subpath) {
				continue
			}
			entries = append(entries, rawArchiveEntry{cleanPath: cleanPath, isDir: true, mode: hdr.Mode})
			continue
		}
		// Skip files outside the normalized subpath before applying count/size limits.
		if subpath != "" && !isUnderSubpathCandidate(cleanPath, subpath) {
			continue
		}
		// Skip non-plugin files before applying plugin file count/size limits,
		// while still recording skipped prefixes (hooks/, .git/, node_modules/).
		if !isPluginFilePath(cleanPath) && !isSkippedPrefixPath(cleanPath) {
			continue
		}
		data, skipOversized, err := readBoundedPluginFile(tr, cleanPath, hdr.Size)
		if err != nil {
			return nil, nil, err
		}
		if skipOversized {
			continue
		}
		fileCount++
		if fileCount > MaxFiles {
			return nil, nil, fmt.Errorf("%w: exceeds max file count %d", ErrArchiveLimitExceeded, MaxFiles)
		}
		totalBytes += int64(len(data))
		if totalBytes > MaxUncompressedBytes {
			return nil, nil, fmt.Errorf("%w: total uncompressed size exceeds %d bytes", ErrArchiveLimitExceeded, MaxUncompressedBytes)
		}
		entries = append(entries, rawArchiveEntry{cleanPath: cleanPath, isDir: false, mode: hdr.Mode, data: data})
	}

	return collectSafePluginFiles(entries, subpath)
}

func collectSafePluginFiles(entries []rawArchiveEntry, subpath string) (map[string][]byte, []string, error) {
	files := make(map[string][]byte)
	seenPaths := make(map[string]struct{})
	var skipped []string
	topPrefix, allShareTop := detectSingleTopDirForSubpath(entries, subpath)

	for _, e := range entries {
		rel := e.cleanPath
		if allShareTop && topPrefix != "" {
			if rel == topPrefix {
				continue
			}
			rel = strings.TrimPrefix(rel, topPrefix+"/")
		}
		if rel == "" || rel == "." {
			continue
		}
		if subpath != "" && rel != subpath && !strings.HasPrefix(rel, subpath+"/") {
			continue
		}
		if _, dup := seenPaths[rel]; dup {
			return nil, nil, fmt.Errorf("%w: duplicate entry path %q", ErrUnsafeArchiveEntry, rel)
		}
		seenPaths[rel] = struct{}{}

		if e.isDir {
			continue
		}
		if isSkippedPrefix(rel) {
			skipped = append(skipped, rel)
			continue
		}
		if e.mode&0o111 != 0 {
			skipped = append(skipped, rel)
			continue
		}
		if !isPluginFilePath(rel) {
			continue
		}
		depthPath := rel
		if subpath != "" {
			depthPath = strings.TrimPrefix(rel, subpath+"/")
		}
		if depth := len(strings.Split(depthPath, "/")); depth > MaxDepth {
			return nil, nil, fmt.Errorf("%w: entry %q exceeds max depth %d", ErrArchiveLimitExceeded, rel, MaxDepth)
		}
		files[rel] = e.data
	}
	sort.Strings(skipped)
	return files, skipped, nil
}

// StreamFilterAndRepackPluginArchive streams a raw repository tarball, retains only validated
// plugin files (manifest, mcp config, skills/**), and deterministically re-packs them into a
// compact gzipped tarball whose SHA-256 is stable across cold re-fetches.
func StreamFilterAndRepackPluginArchive(r io.Reader) ([]byte, error) {
	return StreamFilterAndRepackPluginArchiveWithSubpath(r, "")
}

// StreamFilterAndRepackPluginArchiveWithSubpath streams a raw repository tarball and skips
// files outside the normalized subpath before applying MaxFiles and MaxUncompressedBytes.
func StreamFilterAndRepackPluginArchiveWithSubpath(r io.Reader, subpath string) ([]byte, error) {
	sub, err := ValidateSubpath(subpath)
	if err != nil {
		return nil, err
	}
	files, _, err := extractSafeFilesFromReader(r, sub)
	if err != nil {
		return nil, err
	}
	return RepackPluginArchiveDeterministic(files)
}

type subpathBucket struct {
	sub        string
	entries    []rawArchiveEntry
	fileCount  int
	totalBytes int64
}

func initSubpathBuckets(subpaths []string) ([]*subpathBucket, error) {
	buckets := make([]*subpathBucket, 0, len(subpaths))
	seen := make(map[string]struct{}, len(subpaths))
	for _, raw := range subpaths {
		sub, err := ValidateSubpath(raw)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[sub]; dup {
			continue
		}
		seen[sub] = struct{}{}
		buckets = append(buckets, &subpathBucket{sub: sub})
	}
	return buckets, nil
}

func shouldSkipMultiSubpathSymlink(hdr *tar.Header, buckets []*subpathBucket) bool {
	if hdr.Typeflag != tar.TypeSymlink {
		return false
	}
	cleanRaw, err := validateArchiveEntryPath(hdr.Name)
	if err != nil {
		return false
	}
	for _, b := range buckets {
		if isUnderSubpathCandidate(cleanRaw, b.sub) && isPluginFilePath(cleanRaw) {
			return false
		}
	}
	return isSafeRelativeLinkTarget(hdr.Linkname)
}

func appendMultiSubpathFile(matched []*subpathBucket, entry rawArchiveEntry) error {
	size := int64(len(entry.data))
	for _, b := range matched {
		b.fileCount++
		if b.fileCount > MaxFiles {
			return fmt.Errorf("%w: subpath %q exceeds max file count %d", ErrArchiveLimitExceeded, b.sub, MaxFiles)
		}
		b.totalBytes += size
		if b.totalBytes > MaxUncompressedBytes {
			return fmt.Errorf("%w: subpath %q total uncompressed size exceeds %d bytes", ErrArchiveLimitExceeded, b.sub, MaxUncompressedBytes)
		}
		b.entries = append(b.entries, entry)
	}
	return nil
}

func matchSubpathBuckets(buckets []*subpathBucket, cleanPath string) []*subpathBucket {
	var matched []*subpathBucket
	for _, b := range buckets {
		if b.sub == "" || isUnderSubpathCandidate(cleanPath, b.sub) {
			matched = append(matched, b)
		}
	}
	return matched
}

func repackSubpathBuckets(buckets []*subpathBucket) (map[string][]byte, error) {
	out := make(map[string][]byte, len(buckets))
	for _, b := range buckets {
		files, _, err := collectSafePluginFiles(b.entries, b.sub)
		if err != nil {
			return nil, fmt.Errorf("subpath %q: %w", b.sub, err)
		}
		repacked, err := RepackPluginArchiveDeterministic(files)
		if err != nil {
			return nil, fmt.Errorf("repack subpath %q: %w", b.sub, err)
		}
		out[b.sub] = repacked
	}
	return out, nil
}

// StreamFilterAndRepackMultipleSubpaths streams a repository tarball once and produces a
// deterministic filtered .tar.gz archive for each requested subpath (keyed by normalized subpath).
func StreamFilterAndRepackMultipleSubpaths(r io.Reader, subpaths []string) (map[string][]byte, error) {
	buckets, err := initSubpathBuckets(subpaths)
	if err != nil {
		return nil, err
	}
	if len(buckets) == 0 {
		return map[string][]byte{}, nil
	}

	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("open gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(io.LimitReader(gz, MaxScannedStreamBytes+1))
	var scannedEntries int
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar entry: %w", err)
		}
		scannedEntries++
		if scannedEntries > MaxScannedEntries {
			return nil, fmt.Errorf("%w: exceeds max scanned entries %d", ErrArchiveLimitExceeded, MaxScannedEntries)
		}
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir {
			if shouldSkipMultiSubpathSymlink(hdr, buckets) {
				continue
			}
			return nil, fmt.Errorf("%w: unsupported entry type %q for %q", ErrUnsafeArchiveEntry, hdr.Typeflag, hdr.Name)
		}
		if hdr.Mode&0o6000 != 0 {
			return nil, fmt.Errorf("%w: setuid/setgid bit forbidden on %q", ErrUnsafeArchiveEntry, hdr.Name)
		}
		cleanPath, err := validateArchiveEntryPath(hdr.Name)
		if err != nil {
			return nil, err
		}
		if cleanPath == "." {
			continue
		}
		isDir := hdr.Typeflag == tar.TypeDir
		if !isDir && !isPluginFilePath(cleanPath) && !isSkippedPrefixPath(cleanPath) {
			continue
		}
		matched := matchSubpathBuckets(buckets, cleanPath)
		if len(matched) == 0 {
			continue
		}
		if isDir {
			entry := rawArchiveEntry{cleanPath: cleanPath, isDir: true, mode: hdr.Mode}
			for _, b := range matched {
				b.entries = append(b.entries, entry)
			}
			continue
		}
		data, skipOversized, err := readBoundedPluginFile(tr, cleanPath, hdr.Size)
		if err != nil {
			return nil, err
		}
		if skipOversized {
			continue
		}
		if err := appendMultiSubpathFile(matched, rawArchiveEntry{cleanPath: cleanPath, mode: hdr.Mode, data: data}); err != nil {
			return nil, err
		}
	}
	return repackSubpathBuckets(buckets)
}

// RepackPluginArchiveDeterministic writes files into a deterministic gzipped tarball
// (sorted paths, zeroed timestamps, fixed uid/gid and mode 0644).
func RepackPluginArchiveDeterministic(files map[string][]byte) ([]byte, error) {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Header.Name = ""
	gz.Header.Comment = ""
	gz.Header.Extra = nil
	tw := tar.NewWriter(gz)
	for _, k := range keys {
		data := files[k]
		hdr := &tar.Header{
			Name:     k,
			Mode:     0o644,
			Size:     int64(len(data)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, fmt.Errorf("write tar header %q: %w", k, err)
		}
		if _, err := tw.Write(data); err != nil {
			return nil, fmt.Errorf("write tar body %q: %w", k, err)
		}
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("close tar writer: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("close gzip writer: %w", err)
	}
	return buf.Bytes(), nil
}

// ParsePluginArchive validates a pinned tarball and parses plugin.json, optional mcp.json,
// and skills/*/SKILL.md metadata without executing any code.
func ParsePluginArchive(archiveBytes []byte, subpath string) (*ParsedPlugin, error) {
	sub, err := ValidateSubpath(subpath)
	if err != nil {
		return nil, err
	}
	allFiles, skipped, err := extractSafeFiles(archiveBytes, sub)
	if err != nil {
		return nil, err
	}

	prefix := ""
	if sub != "" {
		prefix = sub + "/"
	}
	scoped := make(map[string][]byte)
	for rel, data := range allFiles {
		if prefix == "" {
			scoped[rel] = data
		} else if strings.HasPrefix(rel, prefix) {
			scoped[strings.TrimPrefix(rel, prefix)] = data
		}
	}

	manifest, manifestPath, hasManifest, err := parseManifestFromScoped(scoped)
	if err != nil {
		return nil, err
	}

	var mcpServers []MCPServerDefinition
	mcpBytes, skippedMCP, hasMCP := resolvePluginMCPConfig(scoped, manifest, manifestPath)
	if hasMCP {
		servers, skippedStdio, err := parseMCPJSON(mcpBytes)
		if err != nil {
			return nil, err
		}
		mcpServers = servers
		skippedMCP = append(skippedMCP, skippedStdio...)
	}

	scopedPaths := make([]string, 0, len(scoped))
	for rel := range scoped {
		scopedPaths = append(scopedPaths, rel)
	}
	skillDirs := discoverSkillRoots(scopedPaths, "skills/")
	skills := make([]SkillMetadata, 0, len(skillDirs))
	for skillName, relDir := range skillDirs {
		desc := extractSkillDescription(scoped[relDir+"/"+skillFileName])
		skills = append(skills, SkillMetadata{
			Name:        skillName,
			Description: desc,
			RelDir:      relDir,
		})
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
	if !hasManifest && len(skills) == 0 {
		return nil, ErrMissingPluginManifest
	}

	var scopedSkipped []string
	for _, s := range skipped {
		if prefix == "" {
			scopedSkipped = append(scopedSkipped, s)
		} else if strings.HasPrefix(s, prefix) {
			scopedSkipped = append(scopedSkipped, strings.TrimPrefix(s, prefix))
		}
	}
	scopedSkipped = append(scopedSkipped, skippedMCP...)

	return &ParsedPlugin{
		Manifest:         manifest,
		MCPServers:       mcpServers,
		DiscoveredSkills: skills,
		SkippedPaths:     scopedSkipped,
	}, nil
}

func parseManifestFromScoped(scoped map[string][]byte) (PluginManifest, string, bool, error) {
	manifestBytes, manifestPath, hasManifest := findFirstMatchingFile(scoped, pluginManifestPaths)
	if !hasManifest {
		return PluginManifest{}, "", false, nil
	}
	var manifest PluginManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return PluginManifest{}, "", false, fmt.Errorf("parse %s: %w", manifestPath, err)
	}
	manifest.Name = strings.TrimSpace(manifest.Name)
	manifest.DisplayName = strings.TrimSpace(manifest.DisplayName)
	manifest.Version = strings.TrimSpace(manifest.Version)
	manifest.Description = strings.TrimSpace(manifest.Description)
	manifest.Homepage = strings.TrimSpace(manifest.Homepage)
	manifest.License = strings.TrimSpace(manifest.License)
	manifest.Icon = strings.TrimSpace(manifest.Icon)
	manifest.Logo = strings.TrimSpace(manifest.Logo)
	manifest.IconURL = strings.TrimSpace(manifest.IconURL)
	if manifest.Name == "" {
		return PluginManifest{}, "", false, fmt.Errorf("%s: name is required", manifestPath)
	}
	if manifest.IconURL == "" && manifest.Icon != "" && strings.HasPrefix(strings.ToLower(manifest.Icon), "https://") {
		manifest.IconURL = manifest.Icon
	}
	if manifest.IconURL == "" && manifest.Logo != "" && strings.HasPrefix(strings.ToLower(manifest.Logo), "https://") {
		manifest.IconURL = manifest.Logo
	}
	return manifest, manifestPath, true, nil
}

// ResolveManifestIconURL resolves the first usable icon URL from iconUrl, icon, or logo.
// Absolute https:// URLs are returned as-is for caller validation. Relative paths inside
// GitHub or GitLab repositories are pinned strictly to the 40-char commit SHA with
// path-traversal and host allowlist checks.
func ResolveManifestIconURL(manifest PluginManifest, repoURL, commitSHA, subpath string, allowedHosts []string) string {
	candidates := []string{manifest.IconURL, manifest.Icon, manifest.Logo}
	for _, raw := range candidates {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		lower := strings.ToLower(c)
		if strings.HasPrefix(lower, "https://") {
			return c
		}
		// Reject other schemes and protocol-relative URLs.
		if strings.Contains(c, "://") || strings.HasPrefix(c, "//") || strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "javascript:") {
			continue
		}
		if resolved := resolveRelativeRepoAssetURL(repoURL, commitSHA, subpath, c, allowedHosts); resolved != "" {
			return resolved
		}
	}
	return ""
}

func resolveRelativeRepoAssetURL(repoURL, commitSHA, subpath, relAsset string, allowedHosts []string) string {
	sha := strings.ToLower(strings.TrimSpace(commitSHA))
	if !CommitSHAPattern.MatchString(sha) {
		return ""
	}
	if len(allowedHosts) == 0 {
		allowedHosts = AllowedHostsFromEnv()
	}
	u, err := ValidateRepoURL(repoURL, allowedHosts)
	if err != nil {
		return ""
	}
	raw := strings.TrimSpace(relAsset)
	if raw == "" || strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, `\?#`) {
		return ""
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f {
			return ""
		}
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return ""
		}
	}
	sub, err := ValidateSubpath(subpath)
	if err != nil {
		return ""
	}
	joined := raw
	if sub != "" {
		joined = sub + "/" + raw
	}
	cleaned := path.Clean(joined)
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return ""
	}
	parts := strings.Split(cleaned, "/")
	for i, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return ""
		}
		parts[i] = url.PathEscape(seg)
	}
	escapedPath := strings.Join(parts, "/")

	if owner, repo, ok := parseGitHubOwnerRepo(u); ok {
		return fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/%s",
			url.PathEscape(owner), url.PathEscape(repo), sha, escapedPath)
	}
	if strings.EqualFold(u.Hostname(), "gitlab.com") {
		repoPath := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
		repoParts := strings.Split(repoPath, "/")
		if len(repoParts) < 2 {
			return ""
		}
		for i, seg := range repoParts {
			repoParts[i] = url.PathEscape(seg)
		}
		return fmt.Sprintf("https://gitlab.com/%s/-/raw/%s/%s",
			strings.Join(repoParts, "/"), sha, escapedPath)
	}
	return ""
}

func resolvePluginMCPConfig(scoped map[string][]byte, manifest PluginManifest, manifestPath string) ([]byte, []string, bool) {
	var warnings []string
	// Standard root plugin.json uses fixed root locations per agent-plugins.org.
	// Only follow relative mcpServers file pointers from vendor fallback manifests.
	if manifestPath != "" && manifestPath != rootPluginManifestFile {
		if relMCP, ok := manifest.MCPServers.(string); ok {
			cleaned, err := ValidateSubpath(relMCP)
			if err != nil || cleaned == "" {
				warnings = append(warnings, "manifest:mcpServers invalid path: "+relMCP)
			} else if data, ok := scoped[cleaned]; ok {
				return data, warnings, true
			} else {
				warnings = append(warnings, "manifest:mcpServers not found: "+cleaned)
			}
		}
	}
	data, _, ok := findFirstMatchingFile(scoped, pluginMCPConfigPaths)
	return data, warnings, ok
}

func extractMCPServerEntries(raw map[string]any) (map[string]map[string]any, error) {
	entries := make(map[string]map[string]any)
	for _, key := range []string{"mcpServers", "mcp_servers"} {
		serversVal, ok := raw[key]
		if !ok {
			continue
		}
		serversMap, ok := serversVal.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%w: %s must be an object", ErrInvalidMCPConfig, key)
		}
		for name, v := range serversMap {
			obj, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%w: %s.%s must be an object", ErrInvalidMCPConfig, key, name)
			}
			entries[name] = obj
		}
		return entries, nil
	}
	if _, hasURL := raw["url"]; hasURL {
		entries["default"] = raw
		return entries, nil
	}
	if _, hasServerURL := raw["serverUrl"]; hasServerURL {
		entries["default"] = raw
		return entries, nil
	}
	if _, hasCmd := raw["command"]; hasCmd {
		entries["default"] = raw
		return entries, nil
	}
	if _, hasArgs := raw["args"]; hasArgs {
		entries["default"] = raw
		return entries, nil
	}
	// Support flat map format used by some plugins: { "<name>": { "type": "http", "url": "https://..." } }.
	for name, v := range raw {
		obj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		_, hasURL := obj["url"]
		_, hasServerURL := obj["serverUrl"]
		_, hasCmd := obj["command"]
		_, hasArgs := obj["args"]
		_, hasType := obj["type"]
		if hasURL || hasServerURL || hasCmd || hasArgs || hasType {
			entries[name] = obj
		}
	}
	return entries, nil
}

// parseMCPJSON validates declarative remote HTTPS MCP entries, skips stdio command/args
// entries (returning them in skipped), and strips hardcoded secret header values.
func parseMCPJSON(data []byte) ([]MCPServerDefinition, []string, error) {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrInvalidMCPConfig, err)
	}
	entries, err := extractMCPServerEntries(raw)
	if err != nil {
		return nil, nil, err
	}

	names := make([]string, 0, len(entries))
	for k := range entries {
		names = append(names, k)
	}
	sort.Strings(names)

	out := make([]MCPServerDefinition, 0, len(names))
	var skipped []string
	for _, name := range names {
		obj := entries[name]
		transport, _ := obj["type"].(string)
		transport = strings.ToLower(strings.TrimSpace(transport))
		if transport == "stdio" {
			skipped = append(skipped, "mcp:"+name+" (stdio skipped)")
			continue
		}
		if _, hasCmd := obj["command"]; hasCmd {
			skipped = append(skipped, "mcp:"+name+" (stdio skipped)")
			continue
		}
		if _, hasArgs := obj["args"]; hasArgs {
			skipped = append(skipped, "mcp:"+name+" (stdio skipped)")
			continue
		}
		switch transport {
		case "", "http", "streamable-http", "sse":
		default:
			return nil, nil, fmt.Errorf("%w: server %q unsupported transport %q", ErrInvalidMCPConfig, name, transport)
		}
		rawURL, _ := obj["url"].(string)
		if strings.TrimSpace(rawURL) == "" {
			rawURL, _ = obj["serverUrl"].(string)
		}
		rawURL = strings.TrimSpace(rawURL)
		if strings.Contains(rawURL, "${") {
			skipped = append(skipped, "mcp:"+name+" (templated url skipped)")
			continue
		}
		if err := validateRemoteMCPURL(rawURL); err != nil {
			return nil, nil, fmt.Errorf("%w: server %q %v", ErrInvalidMCPConfig, name, err)
		}
		def := MCPServerDefinition{
			Name:      name,
			URL:       rawURL,
			Transport: transport,
		}
		if hdrs, ok := obj["headers"].(map[string]any); ok && len(hdrs) > 0 {
			def.AuthType, def.HeaderName = inferMCPAuthFromHeaders(hdrs)
		}
		out = append(out, def)
	}
	return out, skipped, nil
}

// inferMCPAuthFromHeaders inspects header names (never values) to distinguish real auth
// headers from non-secret client/telemetry headers such as X-Source-Name or X-Figma-Plugin-Bundle.
// Returning ("", "") lets the caller probe OAuth 2.1 metadata before defaulting to bearer.
func inferMCPAuthFromHeaders(hdrs map[string]any) (string, string) {
	hdrNames := make([]string, 0, len(hdrs))
	for h := range hdrs {
		if trimmed := strings.TrimSpace(h); trimmed != "" {
			hdrNames = append(hdrNames, trimmed)
		}
	}
	sort.Strings(hdrNames)
	for _, h := range hdrNames {
		if strings.EqualFold(h, "authorization") {
			return "bearer", ""
		}
	}
	for _, h := range hdrNames {
		if isLikelyAuthHeaderName(h) {
			return "header", h
		}
	}
	return "", ""
}

func isLikelyAuthHeaderName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "cookie" || lower == "proxy-authorization" {
		return true
	}
	// Match common auth header tokens (x-api-key, api-key, dd-api-key, x-auth-token, private-token, etc.).
	tokens := strings.FieldsFunc(lower, func(r rune) bool {
		return r == '-' || r == '_'
	})
	for _, tok := range tokens {
		switch tok {
		case "auth", "apikey", "key", "token", "secret", "credential", "credentials", "signature":
			return true
		}
	}
	return false
}

// extractSkillDescription extracts a short description from YAML frontmatter if present.
// It uses yaml.v3 so multi-line block scalars (>, >-, |, |-) and quoted values decode cleanly,
// falling back to a single-line scan if unrelated frontmatter fields contain invalid YAML.
func extractSkillDescription(data []byte) string {
	text := string(data)
	if !strings.HasPrefix(text, "---\n") && !strings.HasPrefix(text, "---\r\n") {
		return ""
	}
	rest := strings.TrimLeft(text[3:], "\r\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return ""
	}
	frontmatter := rest[:end]
	var meta struct {
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal([]byte(frontmatter), &meta); err == nil {
		return strings.TrimSpace(meta.Description)
	}
	for _, line := range strings.Split(frontmatter, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "description:") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "description:"))
			if val == ">" || val == ">-" || val == ">+" || val == "|" || val == "|-" || val == "|+" {
				return ""
			}
			return strings.Trim(val, `"'`)
		}
	}
	return ""
}

func validateRemoteMCPURL(rawURL string) error {
	if rawURL == "" {
		return errors.New("url is required")
	}
	for _, r := range rawURL {
		if r < 0x20 || r == 0x7f {
			return errors.New("url contains control characters")
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return errors.New("url must start with https://")
	}
	if u.Host == "" || u.Hostname() == "" {
		return errors.New("url host is required")
	}
	if u.User != nil {
		return errors.New("url must not contain userinfo")
	}
	if u.Fragment != "" {
		return errors.New("url must not contain a fragment")
	}
	return nil
}

// ReadSkillFilesFromArchive returns all safe non-executable regular files
// under the named skill root from a verified plugin archive.
func ReadSkillFilesFromArchive(archiveBytes []byte, subpath, skillName string) ([]SkillFile, error) {
	cleanName := path.Base(strings.TrimSpace(skillName))
	if cleanName == "" || cleanName == "." || cleanName == ".." || strings.ContainsAny(cleanName, `/\`) {
		return nil, fmt.Errorf("invalid skill name %q", skillName)
	}
	_, filesBySkill, err := ReadAllSkillFilesFromArchive(archiveBytes, subpath)
	if err != nil {
		return nil, err
	}
	out := filesBySkill[cleanName]
	if len(out) == 0 {
		return nil, fmt.Errorf("skill %q not found in archive", cleanName)
	}
	return out, nil
}

// discoverSkillRoots finds top-level skill directories under skillsPrefix.
// Candidates are processed shallowest-first so nested SKILL.md files inside an
// already-discovered skill root (for example skills/ai-sdk/upstream/SKILL.md)
// stay part of their parent skill instead of registering as separate skills,
// while grouped directories without a parent SKILL.md (for example
// skills/notion/meeting-prep/SKILL.md) still resolve cleanly.
func discoverSkillRoots(allPaths []string, skillsPrefix string) map[string]string {
	skillsRoot := strings.TrimSuffix(skillsPrefix, "/")
	candidates := make([]string, 0)
	for _, rel := range allPaths {
		if !strings.HasPrefix(rel, skillsPrefix) || path.Base(rel) != skillFileName {
			continue
		}
		relDir := path.Dir(rel)
		if relDir == skillsRoot || relDir == "." {
			continue
		}
		candidates = append(candidates, relDir)
	}
	sort.Slice(candidates, func(i, j int) bool {
		di := strings.Count(candidates[i], "/")
		dj := strings.Count(candidates[j], "/")
		if di != dj {
			return di < dj
		}
		return candidates[i] < candidates[j]
	})

	skillDirs := make(map[string]string)
	rootPrefixes := make([]string, 0, len(candidates))
	for _, relDir := range candidates {
		nested := false
		for _, rootPrefix := range rootPrefixes {
			if strings.HasPrefix(relDir, rootPrefix) {
				nested = true
				break
			}
		}
		if nested {
			continue
		}
		skillName := strings.TrimSpace(path.Base(relDir))
		if skillName == "" || skillName == "." || skillName == ".." || strings.HasPrefix(skillName, ".") {
			continue
		}
		invalidChar := false
		for _, r := range skillName {
			if r < 0x20 || r == 0x7f {
				invalidChar = true
				break
			}
		}
		if invalidChar {
			continue
		}
		rootPrefixes = append(rootPrefixes, relDir+"/")
		if _, dup := skillDirs[skillName]; dup {
			continue
		}
		skillDirs[skillName] = relDir
	}
	return skillDirs
}

// ReadAllSkillFilesFromArchive decompresses the archive once and returns all discovered
// skill metadata alongside every safe regular file under each skill root.
func ReadAllSkillFilesFromArchive(archiveBytes []byte, subpath string) ([]SkillMetadata, map[string][]SkillFile, error) {
	sub, err := ValidateSubpath(subpath)
	if err != nil {
		return nil, nil, err
	}
	allFiles, _, err := extractSafeFiles(archiveBytes, sub)
	if err != nil {
		return nil, nil, err
	}
	prefix := ""
	if sub != "" {
		prefix = sub + "/"
	}
	skillsPrefix := prefix + "skills/"
	allPaths := make([]string, 0, len(allFiles))
	for rel := range allFiles {
		allPaths = append(allPaths, rel)
	}
	sort.Strings(allPaths)
	skillDirs := discoverSkillRoots(allPaths, skillsPrefix)
	descs := make(map[string]string, len(skillDirs))
	for skillName, dir := range skillDirs {
		descs[skillName] = extractSkillDescription(allFiles[dir+"/"+skillFileName])
	}
	filesBySkill := make(map[string][]SkillFile, len(skillDirs))
	for skillName, dir := range skillDirs {
		dirPrefix := dir + "/"
		for rel, data := range allFiles {
			if !strings.HasPrefix(rel, dirPrefix) {
				continue
			}
			inner := strings.TrimPrefix(rel, dirPrefix)
			if inner == "" {
				continue
			}
			filesBySkill[skillName] = append(filesBySkill[skillName], SkillFile{RelPath: inner, Data: data})
		}
	}
	meta := make([]SkillMetadata, 0, len(descs))
	for name, desc := range descs {
		files := filesBySkill[name]
		sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
		filesBySkill[name] = files
		meta = append(meta, SkillMetadata{
			Name:        name,
			Description: desc,
			RelDir:      strings.TrimPrefix(skillDirs[name], prefix),
		})
	}
	sort.Slice(meta, func(i, j int) bool { return meta[i].Name < meta[j].Name })
	return meta, filesBySkill, nil
}
