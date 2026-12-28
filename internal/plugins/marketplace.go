package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

// PluginSource describes a discovered plugin entry inside a marketplace or monorepo archive.
type PluginSource struct {
	Slug        string
	DisplayName string
	Description string
	Category    string
	SourceRepo  string
	Ref         string
	Subpath     string
	IconURL     string
}

// marketplaceManifestPaths defines candidate marketplace manifest paths in priority order.
var marketplaceManifestPaths = []string{
	".cursor-plugin/marketplace.json",
	".claude-plugin/marketplace.json",
	".github/plugin/marketplace.json",
	".agents/plugins/marketplace.json",
	"marketplace.json",
}

type marketplaceManifest struct {
	Metadata struct {
		PluginRoot string `json:"pluginRoot,omitempty"`
	} `json:"metadata,omitempty"`
	Plugins []marketplacePluginEntry `json:"plugins"`
}

type marketplacePluginEntry struct {
	Name        string          `json:"name"`
	DisplayName string          `json:"displayName,omitempty"`
	Description string          `json:"description,omitempty"`
	Category    string          `json:"category,omitempty"`
	Source      json.RawMessage `json:"source"`
	Icon        string          `json:"icon,omitempty"`
	Logo        string          `json:"logo,omitempty"`
	IconURL     string          `json:"iconUrl,omitempty"`
}

// DiscoverMarketplacePlugins inspects a repository tarball for a marketplace.json manifest.
// If no marketplace manifest exists, it falls back to scanning for **/plugin.json manifests.
func DiscoverMarketplacePlugins(archiveBytes []byte, repoURL, commitSHA string, allowedHosts []string) ([]PluginSource, error) {
	if int64(len(archiveBytes)) > MaxCompressedBytes {
		return nil, ErrArchiveTooLarge
	}
	return DiscoverMarketplacePluginsFromReader(bytes.NewReader(archiveBytes), repoURL, commitSHA, allowedHosts)
}

// DiscoverMarketplacePluginsFromReader streams a repository tarball without buffering the
// entire compressed archive in memory, inspecting marketplace.json or falling back to **/plugin.json.
func DiscoverMarketplacePluginsFromReader(r io.Reader, repoURL, commitSHA string, allowedHosts []string) ([]PluginSource, error) {
	if len(allowedHosts) == 0 {
		allowedHosts = AllowedHostsFromEnv()
	}
	candidates, err := extractDiscoveryFilesFromReader(r)
	if err != nil {
		return nil, err
	}

	if data, _, ok := findFirstMatchingFile(candidates, marketplaceManifestPaths); ok {
		return parseMarketplaceManifest(data, repoURL, commitSHA, allowedHosts)
	}
	return discoverFallbackPluginManifests(candidates, repoURL, commitSHA, allowedHosts)
}

func isDiscoveryCandidatePath(rel string) bool {
	for _, p := range marketplaceManifestPaths {
		if rel == p || strings.HasSuffix(rel, "/"+p) {
			return true
		}
	}
	return path.Base(rel) == rootPluginManifestFile
}

func extractDiscoveryFilesFromReader(r io.Reader) (map[string][]byte, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("open gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(io.LimitReader(gz, MaxScannedStreamBytes+1))
	var entries []rawArchiveEntry
	var scannedEntries int
	var fileCount int
	var totalBytes int64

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
		switch hdr.Typeflag {
		case tar.TypeReg, tar.TypeDir:
		case tar.TypeXHeader, tar.TypeXGlobalHeader:
			continue
		case tar.TypeSymlink:
			if _, err := validateArchiveEntryPath(hdr.Name); err != nil {
				return nil, err
			}
			continue
		default:
			continue
		}
		cleanPath, err := validateArchiveEntryPath(hdr.Name)
		if err != nil {
			return nil, err
		}
		if cleanPath == "." {
			continue
		}
		if hdr.Typeflag == tar.TypeDir {
			entries = append(entries, rawArchiveEntry{cleanPath: cleanPath, isDir: true})
			continue
		}
		if !isDiscoveryCandidatePath(cleanPath) {
			continue
		}
		fileCount++
		if fileCount > MaxFiles {
			return nil, fmt.Errorf("%w: exceeds max file count %d", ErrArchiveLimitExceeded, MaxFiles)
		}
		if hdr.Size > MaxFileBytes {
			return nil, fmt.Errorf("%w: file %q exceeds %d bytes", ErrArchiveLimitExceeded, cleanPath, MaxFileBytes)
		}
		data, err := io.ReadAll(io.LimitReader(tr, MaxFileBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read tar file %q: %w", cleanPath, err)
		}
		if int64(len(data)) > MaxFileBytes {
			return nil, fmt.Errorf("%w: file %q exceeds %d bytes", ErrArchiveLimitExceeded, cleanPath, MaxFileBytes)
		}
		totalBytes += int64(len(data))
		if totalBytes > MaxUncompressedBytes {
			return nil, fmt.Errorf("%w: total uncompressed size exceeds %d bytes", ErrArchiveLimitExceeded, MaxUncompressedBytes)
		}
		entries = append(entries, rawArchiveEntry{cleanPath: cleanPath, isDir: false, data: data})
	}

	topPrefix, allShareTop := detectSingleTopDir(entries)
	files := make(map[string][]byte)
	for _, e := range entries {
		if e.isDir {
			continue
		}
		rel := e.cleanPath
		if allShareTop && topPrefix != "" {
			if rel == topPrefix {
				continue
			}
			rel = strings.TrimPrefix(rel, topPrefix+"/")
		}
		if isDiscoveryCandidatePath(rel) {
			files[rel] = e.data
		}
	}
	return files, nil
}

func parseMarketplaceManifest(data []byte, repoURL, commitSHA string, allowedHosts []string) ([]PluginSource, error) {
	var manifest marketplaceManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("parse marketplace manifest: %w", err)
	}
	pluginRoot, err := ValidateSubpath(manifest.Metadata.PluginRoot)
	if err != nil {
		return nil, fmt.Errorf("invalid marketplace metadata.pluginRoot: %w", err)
	}
	out := make([]PluginSource, 0, len(manifest.Plugins))
	seen := make(map[string]struct{}, len(manifest.Plugins))
	for _, entry := range manifest.Plugins {
		srcRepo, ref, subpath, err := normalizeMarketplaceSource(entry.Source, repoURL, allowedHosts)
		if err != nil {
			return nil, fmt.Errorf("plugin %q: %w", strings.TrimSpace(entry.Name), err)
		}
		if pluginRoot != "" && strings.EqualFold(srcRepo, repoURL) && subpath != "" && subpath != pluginRoot && !strings.HasPrefix(subpath, pluginRoot+"/") {
			joined, jErr := ValidateSubpath(path.Join(pluginRoot, subpath))
			if jErr != nil {
				return nil, fmt.Errorf("plugin %q: %w", strings.TrimSpace(entry.Name), jErr)
			}
			subpath = joined
		}
		slug := normalizePluginSlug(entry.Name, subpath)
		if slug == "" {
			continue
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}

		iconSHA := commitSHA
		if !strings.EqualFold(srcRepo, repoURL) {
			iconSHA = ""
		}
		iconURL := ResolveManifestIconURL(PluginManifest{
			Icon:    entry.Icon,
			Logo:    entry.Logo,
			IconURL: entry.IconURL,
		}, srcRepo, iconSHA, subpath, allowedHosts)

		out = append(out, PluginSource{
			Slug:        slug,
			DisplayName: strings.TrimSpace(entry.DisplayName),
			Description: strings.TrimSpace(entry.Description),
			Category:    strings.TrimSpace(entry.Category),
			SourceRepo:  srcRepo,
			Ref:         ref,
			Subpath:     subpath,
			IconURL:     iconURL,
		})
	}
	return out, nil
}

func normalizeMarketplaceSource(raw json.RawMessage, defaultRepoURL string, allowedHosts []string) (sourceRepo, ref, subpath string, err error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", "", "", errors.New("missing plugin source")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return "", "", "", fmt.Errorf("invalid source string: %w", err)
		}
		sub, err := ValidateSubpath(s)
		if err != nil {
			return "", "", "", err
		}
		return defaultRepoURL, "", sub, nil
	}
	if trimmed[0] == '{' {
		var obj struct {
			Repo string `json:"repo"`
			Ref  string `json:"ref"`
			Path string `json:"path"`
		}
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return "", "", "", fmt.Errorf("invalid source object: %w", err)
		}
		sub, err := ValidateSubpath(obj.Path)
		if err != nil {
			return "", "", "", err
		}
		repo := strings.TrimSpace(obj.Repo)
		ref = strings.TrimSpace(obj.Ref)
		if repo == "" {
			return defaultRepoURL, ref, sub, nil
		}
		if !strings.Contains(repo, "://") && strings.Count(repo, "/") == 1 && !strings.HasPrefix(repo, "/") {
			repo = "https://github.com/" + repo
		}
		if _, err := ValidateRepoURL(repo, allowedHosts); err != nil {
			return "", "", "", err
		}
		return repo, ref, sub, nil
	}
	return "", "", "", errors.New("source must be a string or object")
}

func discoverFallbackPluginManifests(files map[string][]byte, repoURL, commitSHA string, allowedHosts []string) ([]PluginSource, error) {
	paths := make([]string, 0, len(files))
	for rel := range files {
		if path.Base(rel) == rootPluginManifestFile {
			paths = append(paths, rel)
		}
	}
	sort.Strings(paths)

	out := make([]PluginSource, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, rel := range paths {
		var manifest PluginManifest
		if err := json.Unmarshal(files[rel], &manifest); err != nil {
			continue
		}
		subpath := pluginSubpathFromManifestPath(rel)
		if _, err := ValidateSubpath(subpath); err != nil {
			continue
		}
		slug := normalizePluginSlug(manifest.Name, subpath)
		if slug == "" {
			continue
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}

		iconURL := ResolveManifestIconURL(manifest, repoURL, commitSHA, subpath, allowedHosts)
		out = append(out, PluginSource{
			Slug:        slug,
			DisplayName: strings.TrimSpace(manifest.DisplayName),
			Description: strings.TrimSpace(manifest.Description),
			Category:    strings.TrimSpace(manifest.Category),
			SourceRepo:  repoURL,
			Subpath:     subpath,
			IconURL:     iconURL,
		})
	}
	return out, nil
}

func pluginSubpathFromManifestPath(rel string) string {
	dir := path.Dir(rel)
	if dir == "." || dir == "" {
		return ""
	}
	base := path.Base(dir)
	if base == ".plugin" || strings.HasSuffix(base, "-plugin") {
		parent := path.Dir(dir)
		if parent == "." {
			return ""
		}
		return parent
	}
	return dir
}

func normalizePluginSlug(name, subpath string) string {
	raw := strings.TrimSpace(name)
	if raw == "" && subpath != "" {
		raw = path.Base(subpath)
	}
	raw = strings.ToLower(raw)
	var b strings.Builder
	prevDash := false
	for _, r := range raw {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == '_' || r == ' ' || r == '/':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}
