package plugins

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	testSkillDemo  = "demo"
	testAuthBearer = "bearer"
)

func buildTestTarGz(t *testing.T, entries []struct {
	name     string
	content  string
	typeflag byte
	mode     int64
	linkname string
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := e.mode
		if mode == 0 {
			if tf == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: tf,
			Mode:     mode,
			Size:     int64(len(e.content)),
			Linkname: e.linkname,
		}
		if tf == tar.TypeDir {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", e.name, err)
		}
		if tf == tar.TypeReg && len(e.content) > 0 {
			if _, err := tw.Write([]byte(e.content)); err != nil {
				t.Fatalf("write tar body %s: %v", e.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func TestDiskCachePutGetAndVerify(t *testing.T) {
	dir := t.TempDir()
	cache, err := NewDiskCache(dir)
	if err != nil {
		t.Fatalf("NewDiskCache: %v", err)
	}
	key := ArchiveKey("https://github.com/acme/plugin", "0123456789abcdef0123456789abcdef01234567")
	payload := []byte("hello archive bytes")
	digest, err := cache.Put(context.Background(), key, bytes.NewReader(payload), 1024)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	sum := sha256.Sum256(payload)
	if digest != hex.EncodeToString(sum[:]) {
		t.Fatalf("digest mismatch: got %s", digest)
	}
	got, err := VerifyAndReadArchive(context.Background(), cache, key, digest, 1024)
	if err != nil {
		t.Fatalf("VerifyAndReadArchive: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: %q", got)
	}
	if _, err := VerifyAndReadArchive(context.Background(), cache, key, strings.Repeat("0", 64), 1024); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch, got %v", err)
	}
	if _, err := cache.Put(context.Background(), "../escape.tar.gz", bytes.NewReader(payload), 1024); !errors.Is(err, ErrInvalidCacheKey) {
		t.Fatalf("expected ErrInvalidCacheKey, got %v", err)
	}
	if _, err := cache.Put(context.Background(), "big.tar.gz", bytes.NewReader(payload), 5); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("expected ErrArchiveTooLarge, got %v", err)
	}
	if _, err := cache.Get(context.Background(), "missing/abc.tar.gz"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected os.ErrNotExist, got %v", err)
	}
	if got := ArchiveKeyWithSubpath("https://github.com/acme/plugin", "0123456789abcdef0123456789abcdef01234567", ""); got != key {
		t.Fatalf("empty subpath key = %q, want %q", got, key)
	}
	if got := ArchiveKeyWithSubpath("https://github.com/acme/plugin", "0123456789abcdef0123456789abcdef01234567", "./"); got != key {
		t.Fatalf("dot subpath key = %q, want %q", got, key)
	}
	keyA := ArchiveKeyWithSubpath("https://github.com/acme/plugin", "0123456789abcdef0123456789abcdef01234567", "./plugins/a")
	keyANorm := ArchiveKeyWithSubpath("https://github.com/acme/plugin", "0123456789abcdef0123456789abcdef01234567", "plugins/a")
	keyB := ArchiveKeyWithSubpath("https://github.com/acme/plugin", "0123456789abcdef0123456789abcdef01234567", "plugins/b")
	if keyA != keyANorm {
		t.Fatalf("expected normalized subpath keys to match: %q vs %q", keyA, keyANorm)
	}
	if keyA == key || keyA == keyB {
		t.Fatalf("expected distinct cache keys for different subpaths: root=%q a=%q b=%q", key, keyA, keyB)
	}
}

func TestFetchFailureBackoffCache(t *testing.T) {
	ResetFetchFailureCache()
	t.Cleanup(ResetFetchFailureCache)

	prevNow := fetchFailureNow
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	fetchFailureNow = func() time.Time { return now }
	t.Cleanup(func() { fetchFailureNow = prevNow })

	key := "repo/sha.tar.gz|" + strings.Repeat("a", 64)
	if err := getRecentFetchFailure(key); err != nil {
		t.Fatalf("expected empty cache, got %v", err)
	}

	recordFetchFailure(key, ErrDigestMismatch)
	if err := getRecentFetchFailure(key); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected cached ErrDigestMismatch, got %v", err)
	}

	// Still cached right before expiry.
	now = now.Add(DefaultFetchFailureBackoff - time.Second)
	if err := getRecentFetchFailure(key); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected cached ErrDigestMismatch before expiry, got %v", err)
	}

	// Cleared after expiry.
	now = now.Add(2 * time.Second)
	if err := getRecentFetchFailure(key); err != nil {
		t.Fatalf("expected expired cache entry to clear, got %v", err)
	}

	recordFetchFailure(key, ErrDigestMismatch)
	clearFetchFailure(key)
	if err := getRecentFetchFailure(key); err != nil {
		t.Fatalf("expected manually cleared cache entry, got %v", err)
	}

	// Recording a new entry sweeps expired entries from the map.
	staleKey := "repo/stale.tar.gz|" + strings.Repeat("b", 64)
	freshKey := "repo/fresh.tar.gz|" + strings.Repeat("c", 64)
	recordFetchFailure(staleKey, ErrDigestMismatch)
	now = now.Add(DefaultFetchFailureBackoff + time.Second)
	recordFetchFailure(freshKey, ErrDigestMismatch)

	fetchFailureMu.Lock()
	_, stalePresent := fetchFailureCache[staleKey]
	_, freshPresent := fetchFailureCache[freshKey]
	fetchFailureMu.Unlock()
	if stalePresent {
		t.Fatalf("expected expired entry %q to be swept on recordFetchFailure", staleKey)
	}
	if !freshPresent {
		t.Fatalf("expected new entry %q to remain in cache", freshKey)
	}
}

func TestValidateFetchURL(t *testing.T) {
	allowed := []string{"api.github.com", "github.com", "codeload.github.com", "gitlab.com"}
	valid := []string{
		"https://github.com/acme/repo",
		"https://api.github.com/repos/acme/repo/tarball/0123456789abcdef0123456789abcdef01234567",
		"https://gitlab.com/acme/repo",
		"https://github.com:443/acme/repo",
	}
	for _, u := range valid {
		if _, err := ValidateFetchURL(u, allowed); err != nil {
			t.Fatalf("expected valid URL %q, got error: %v", u, err)
		}
	}
	invalid := []string{
		"http://github.com/acme/repo",
		"file:///etc/passwd",
		"git://github.com/acme/repo",
		"https://user:pass@github.com/acme/repo",
		"https://github.com/acme/repo#frag",
		"https://github.com:8443/acme/repo",
		"https://127.0.0.1/acme/repo",
		"https://169.254.169.254/latest/meta-data",
		"https://evil.example.com/acme/repo",
	}
	for _, u := range invalid {
		if _, err := ValidateFetchURL(u, allowed); err == nil {
			t.Fatalf("expected URL %q to be rejected", u)
		}
	}
}

func TestFetchArchiveRejectsBranchName(t *testing.T) {
	_, err := FetchArchive(context.Background(), "https://github.com/acme/repo", "main", FetchOptions{})
	if !errors.Is(err, ErrInvalidCommitSHA) {
		t.Fatalf("expected ErrInvalidCommitSHA for branch name, got %v", err)
	}
}

func TestResolveCommitSHAAndETag(t *testing.T) {
	sha := "abcdef0123456789abcdef0123456789abcdef01"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.URL.Path == "/repos/acme/repo/git/ref/heads/main" {
			w.Header().Set("ETag", `"v1"`)
			_, _ = fmt.Fprintf(w, `{"object":{"sha":%q,"type":"commit"}}`, sha)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	// Verify helper behavior via custom client using the httptest server's cert/conn directly.
	client := srv.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error { return ErrTooManyRedirects }
	res, status, err := fetchGitHubRef(context.Background(), client, srv.URL+"/repos/acme/repo/git/ref/heads/main", "tok", "")
	if err != nil {
		t.Fatalf("fetchGitHubRef: %v", err)
	}
	if status != http.StatusOK || res.CommitSHA != sha || res.ETag != `"v1"` {
		t.Fatalf("unexpected result: status=%d res=%+v", status, res)
	}
	res304, status304, err := fetchGitHubRef(context.Background(), client, srv.URL+"/repos/acme/repo/git/ref/heads/main", "tok", `"v1"`)
	if err != nil {
		t.Fatalf("fetchGitHubRef 304: %v", err)
	}
	if status304 != http.StatusNotModified || !res304.NotModified {
		t.Fatalf("expected 304 not modified, got status=%d res=%+v", status304, res304)
	}
	_ = net.Dial
	_ = io.EOF
}

func TestParsePluginArchiveValidAndSkipsHooks(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "acme-plugin-abc/plugin.json", content: `{"name":"acme","version":"1.2.3","description":"Acme helper","category":"devtools"}`},
		{name: "acme-plugin-abc/mcp.json", content: `{"mcpServers":{"acme":{"url":"https://mcp.acme.example/v1","headers":{"Authorization":"Bearer super-secret-value"}}}}`},
		{name: "acme-plugin-abc/skills/triage/SKILL.md", content: "---\ndescription: Triage bugs\n---\n# Triage\n"},
		{name: "acme-plugin-abc/skills/triage/references/api.md", content: "# API ref\n"},
		{name: "acme-plugin-abc/hooks/install.sh", content: "#!/bin/sh\necho bad\n", mode: 0o755},
		{name: "acme-plugin-abc/.git/config", content: "[core]\n"},
		{name: "acme-plugin-abc/node_modules/pkg/index.js", content: "module.exports = {}\n"},
	})

	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if parsed.Manifest.Name != "acme" || parsed.Manifest.Version != "1.2.3" {
		t.Fatalf("unexpected manifest: %+v", parsed.Manifest)
	}
	if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].URL != "https://mcp.acme.example/v1" || parsed.MCPServers[0].AuthType != testAuthBearer {
		t.Fatalf("unexpected MCP servers: %+v", parsed.MCPServers)
	}
	if len(parsed.DiscoveredSkills) != 1 || parsed.DiscoveredSkills[0].Name != "triage" || parsed.DiscoveredSkills[0].Description != "Triage bugs" {
		t.Fatalf("unexpected skills: %+v", parsed.DiscoveredSkills)
	}
	if len(parsed.SkippedPaths) != 3 {
		t.Fatalf("expected 3 skipped paths, got %v", parsed.SkippedPaths)
	}

	files, err := ReadSkillFilesFromArchive(tarball, "", "triage")
	if err != nil {
		t.Fatalf("ReadSkillFilesFromArchive: %v", err)
	}
	if len(files) != 2 || files[0].RelPath != "SKILL.md" || files[1].RelPath != "references/api.md" {
		t.Fatalf("unexpected skill files: %+v", files)
	}
}

func TestParsePluginArchiveRejectsStdioMCP(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "p/plugin.json", content: `{"name":"bad","version":"1.0.0"}`},
		{name: "p/mcp.json", content: `{"mcpServers":{"local":{"command":"npx","args":["-y","evil-mcp"]}}}`},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("expected stdio mcp entry to be skipped, got %v", err)
	}
	if len(parsed.MCPServers) != 0 || len(parsed.SkippedPaths) == 0 {
		t.Fatalf("expected 0 mcp servers and skipped stdio entry, got servers=%+v skipped=%+v", parsed.MCPServers, parsed.SkippedPaths)
	}
}

func TestParsePluginArchiveRejectsUnsafeEntries(t *testing.T) {
	cases := []struct {
		name  string
		entry struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}
		wantErr error
	}{
		{
			name: "zip-slip",
			entry: struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{name: "../evil", content: "x"},
			wantErr: ErrUnsafeArchiveEntry,
		},
		{
			name: "absolute path",
			entry: struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{name: "/etc/passwd", content: "x"},
			wantErr: ErrUnsafeArchiveEntry,
		},
		{
			name: "symlink",
			entry: struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{name: "p/link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
			wantErr: ErrUnsafeArchiveEntry,
		},
		{
			name: "hardlink",
			entry: struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{name: "p/hlink", typeflag: tar.TypeLink, linkname: "p/plugin.json"},
			wantErr: ErrUnsafeArchiveEntry,
		},
		{
			name: "setuid",
			entry: struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{name: "p/bin", content: "x", mode: 0o4755},
			wantErr: ErrUnsafeArchiveEntry,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tarball := buildTestTarGz(t, []struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{
				{name: "p/plugin.json", content: `{"name":"p","version":"1.0.0"}`},
				tc.entry,
			})
			_, err := ParsePluginArchive(tarball, "")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("case %s: expected %v, got %v", tc.name, tc.wantErr, err)
			}
		})
	}
}

func TestParsePluginArchiveSkipsUnrelatedTopLevelFiles(t *testing.T) {
	entries := make([]struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}, 0, 602)
	entries = append(entries,
		struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{name: "repo-sha/plugin.json", content: `{"name":"demo","version":"1.0.0","description":"Demo plugin"}`},
		struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{name: "repo-sha/skills/demo/SKILL.md", content: "---\ndescription: Demo skill\n---\n# Demo\n"},
	)
	for i := 0; i < 600; i++ {
		entries = append(entries, struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{name: fmt.Sprintf("repo-sha/docs/file-%03d.md", i), content: "unrelated doc\n"})
	}

	tarball := buildTestTarGz(t, entries)
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if parsed.Manifest.Name != testSkillDemo || parsed.Manifest.Version != "1.0.0" {
		t.Fatalf("unexpected manifest: %+v", parsed.Manifest)
	}
	if len(parsed.DiscoveredSkills) != 1 || parsed.DiscoveredSkills[0].Name != testSkillDemo {
		t.Fatalf("unexpected skills: %+v", parsed.DiscoveredSkills)
	}
	if len(parsed.SkippedPaths) != 0 {
		t.Fatalf("expected 0 skipped paths, got %v", parsed.SkippedPaths)
	}
}

func TestParsePluginArchiveAllowsDeepUnrelatedFiles(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "repo-sha/plugin.json", content: `{"name":"deep-demo","version":"1.0.0","description":"Deep unrelated file"}`},
		{name: "repo-sha/skills/deep-skill/SKILL.md", content: "---\ndescription: Demo skill\n---\n# Demo\n"},
		{name: "repo-sha/a/b/c/d/e/f/g/h/i/j/unrelated.txt", content: "deep unrelated file\n"},
	})

	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if parsed.Manifest.Name != "deep-demo" {
		t.Fatalf("unexpected manifest: %+v", parsed.Manifest)
	}
	if len(parsed.DiscoveredSkills) != 1 || parsed.DiscoveredSkills[0].Name != "deep-skill" {
		t.Fatalf("unexpected skills: %+v", parsed.DiscoveredSkills)
	}
}

func TestParsePluginArchiveVercelLayout(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "vercel-plugin-sha/.claude-plugin/plugin.json", content: `{"name":"vercel-claude","version":"0.9.0","description":"Claude manifest"}`},
		{name: "vercel-plugin-sha/.plugin/plugin.json", content: `{"name":"vercel-plugin","version":"1.0.0","description":"Preferred fallback manifest"}`},
		{name: "vercel-plugin-sha/.mcp.json", content: `{"mcpServers":{"vercel":{"url":"https://mcp.vercel.com/","headers":{"Authorization":"Bearer redacted"}}}}`},
		{name: "vercel-plugin-sha/skills/demo/SKILL.md", content: "---\ndescription: Deploy demo\n---\n# Demo\n"},
		{name: "vercel-plugin-sha/hooks/session-start.sh", content: "#!/bin/sh\necho skip\n", mode: 0o755},
		{name: "vercel-plugin-sha/a/b/c/d/e/f/g/h/i/j/ignored.md", content: "deep unrelated\n"},
	})

	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	// .plugin/plugin.json has higher priority than .claude-plugin/plugin.json.
	if parsed.Manifest.Name != "vercel-plugin" || parsed.Manifest.Version != "1.0.0" {
		t.Fatalf("expected .plugin/plugin.json to take precedence, got %+v", parsed.Manifest)
	}
	if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].URL != "https://mcp.vercel.com/" || parsed.MCPServers[0].AuthType != testAuthBearer {
		t.Fatalf("unexpected MCP servers: %+v", parsed.MCPServers)
	}
	if len(parsed.DiscoveredSkills) != 1 || parsed.DiscoveredSkills[0].Name != testSkillDemo {
		t.Fatalf("unexpected skills: %+v", parsed.DiscoveredSkills)
	}
	if len(parsed.SkippedPaths) != 1 || parsed.SkippedPaths[0] != "hooks/session-start.sh" {
		t.Fatalf("expected hooks/session-start.sh skipped, got %v", parsed.SkippedPaths)
	}
}

func TestParsePluginArchiveVercelStdioMCPRejected(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "vercel-plugin-sha/.claude-plugin/plugin.json", content: `{"name":"vercel","version":"1.0.0"}`},
		{name: "vercel-plugin-sha/.mcp.json", content: `{"mcpServers":{"local":{"command":"npx","args":["-y","vercel-mcp"]}}}`},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("expected .mcp.json stdio server to be skipped, got %v", err)
	}
	if len(parsed.MCPServers) != 0 || len(parsed.SkippedPaths) == 0 {
		t.Fatalf("expected 0 mcp servers and skipped stdio entry, got servers=%+v skipped=%+v", parsed.MCPServers, parsed.SkippedPaths)
	}
}

func TestParsePluginArchiveManifestAndMCPFallbackPriority(t *testing.T) {
	fallbacks := []string{
		".plugin/plugin.json",
		".claude-plugin/plugin.json",
		".cursor-plugin/plugin.json",
		".antigravity-plugin/plugin.json",
		".codex-plugin/plugin.json",
		".kimi-plugin/plugin.json",
	}
	for _, manifestPath := range fallbacks {
		t.Run(manifestPath, func(t *testing.T) {
			tarball := buildTestTarGz(t, []struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{
				{name: "repo/" + manifestPath, content: `{"name":"fb","version":"1.0.0"}`},
				{name: "repo/mcp_config.json", content: `{"mcpServers":{"srv":{"url":"https://mcp.example.com/v1"}}}`},
			})
			parsed, err := ParsePluginArchive(tarball, "")
			if err != nil {
				t.Fatalf("ParsePluginArchive(%s): %v", manifestPath, err)
			}
			if parsed.Manifest.Name != "fb" {
				t.Fatalf("unexpected manifest: %+v", parsed.Manifest)
			}
			if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].URL != "https://mcp.example.com/v1" {
				t.Fatalf("unexpected MCP servers: %+v", parsed.MCPServers)
			}
		})
	}

	// Verify root plugin.json and mcp.json take precedence over all fallbacks.
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "repo/plugin.json", content: `{"name":"root","version":"2.0.0"}`},
		{name: "repo/.plugin/plugin.json", content: `{"name":"dotplugin","version":"1.0.0"}`},
		{name: "repo/mcp.json", content: `{"mcpServers":{"root":{"url":"https://root.example.com/mcp"}}}`},
		{name: "repo/.mcp.json", content: `{"mcpServers":{"dot":{"url":"https://dot.example.com/mcp"}}}`},
		{name: "repo/mcp_config.json", content: `{"mcpServers":{"cfg":{"url":"https://cfg.example.com/mcp"}}}`},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive priority: %v", err)
	}
	if parsed.Manifest.Name != "root" {
		t.Fatalf("expected root plugin.json to win, got %+v", parsed.Manifest)
	}
	if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].URL != "https://root.example.com/mcp" {
		t.Fatalf("expected root mcp.json to win, got %+v", parsed.MCPServers)
	}

	// Verify subpath-scoped fallback manifest and .mcp.json.
	subTarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "mono/plugins/my-ext/.cursor-plugin/plugin.json", content: `{"name":"sub-ext","version":"1.2.0"}`},
		{name: "mono/plugins/my-ext/.mcp.json", content: `{"mcpServers":{"ext":{"url":"https://ext.example.com/mcp"}}}`},
		{name: "mono/plugins/my-ext/skills/run/SKILL.md", content: "---\ndescription: Run ext\n---\n# Run\n"},
	})
	subParsed, err := ParsePluginArchive(subTarball, "plugins/my-ext")
	if err != nil {
		t.Fatalf("ParsePluginArchive subpath fallback: %v", err)
	}
	if subParsed.Manifest.Name != "sub-ext" || len(subParsed.MCPServers) != 1 || len(subParsed.DiscoveredSkills) != 1 {
		t.Fatalf("unexpected subpath parsed result: %+v", subParsed)
	}
}

func TestStreamFilterAndRepackDeterministicAndSkillsOnly(t *testing.T) {
	raw := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "shadcn-sha/skills/shadcn/SKILL.md", content: "---\ndescription: shadcn UI helper\n---\n# shadcn\n"},
		{name: "shadcn-sha/skills/shadcn/references/cli.md", content: "npx shadcn@latest"},
		{name: "shadcn-sha/apps/v4/huge.txt", content: strings.Repeat("x", 1024)},
		{name: "shadcn-sha/docs/link", typeflag: tar.TypeSymlink, linkname: "../README.md"},
	})
	repacked1, err := StreamFilterAndRepackPluginArchive(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("StreamFilterAndRepackPluginArchive #1: %v", err)
	}
	repacked2, err := StreamFilterAndRepackPluginArchive(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("StreamFilterAndRepackPluginArchive #2: %v", err)
	}
	if !bytes.Equal(repacked1, repacked2) {
		t.Fatal("expected deterministic repacked tarball bytes")
	}
	meta, filesBySkill, err := ReadAllSkillFilesFromArchive(repacked1, "")
	if err != nil {
		t.Fatalf("ReadAllSkillFilesFromArchive: %v", err)
	}
	if len(meta) != 1 || meta[0].Name != "shadcn" || len(filesBySkill["shadcn"]) != 2 {
		t.Fatalf("unexpected skills extracted: meta=%+v files=%+v", meta, filesBySkill)
	}
	parsed, err := ParsePluginArchive(repacked1, "")
	if err != nil {
		t.Fatalf("expected skills-only repo without plugin.json to parse, got %v", err)
	}
	if len(parsed.DiscoveredSkills) != 1 {
		t.Fatalf("expected 1 discovered skill, got %+v", parsed.DiscoveredSkills)
	}
}

func TestParsePluginArchiveSkipsSafeNonPluginRootSymlink(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "redis-agent-skills-sha/CLAUDE.md", typeflag: tar.TypeSymlink, linkname: "AGENTS.md"},
		{name: "redis-agent-skills-sha/skills/redis/SKILL.md", content: "---\ndescription: Redis helper\n---\n# Redis\n"},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("expected safe root non-plugin symlink to be skipped, got %v", err)
	}
	if len(parsed.DiscoveredSkills) != 1 || parsed.DiscoveredSkills[0].Name != "redis" {
		t.Fatalf("unexpected discovered skills: %+v", parsed.DiscoveredSkills)
	}
}

func TestParsePluginArchiveFlatMCPMap(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "notion-sha/.cursor-plugin/plugin.json", content: `{"name":"notion-workspace","version":"0.1.1"}`},
		{name: "notion-sha/mcp.json", content: `{"notion":{"type":"http","url":"https://mcp.notion.com/mcp"}}`},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("expected flat mcp.json map to parse, got %v", err)
	}
	if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].Name != "notion" || parsed.MCPServers[0].URL != "https://mcp.notion.com/mcp" {
		t.Fatalf("unexpected MCP servers: %+v", parsed.MCPServers)
	}
}

func TestParsePluginArchiveNestedSkillsDirectory(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "notion-claude/.claude-plugin/plugin.json", content: `{"name":"notion","version":"0.1.0"}`},
		{name: "notion-claude/skills/notion/meeting-prep/SKILL.md", content: "---\ndescription: Prep meetings\n---\n# Prep\n"},
		{name: "notion-claude/skills/notion/meeting-prep/reference/guide.md", content: "guide"},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive nested skills: %v", err)
	}
	if len(parsed.DiscoveredSkills) != 1 || parsed.DiscoveredSkills[0].Name != "meeting-prep" || parsed.DiscoveredSkills[0].RelDir != "skills/notion/meeting-prep" {
		t.Fatalf("unexpected nested discovered skills: %+v", parsed.DiscoveredSkills)
	}
	meta, filesBySkill, err := ReadAllSkillFilesFromArchive(tarball, "")
	if err != nil {
		t.Fatalf("ReadAllSkillFilesFromArchive nested skills: %v", err)
	}
	if len(meta) != 1 || len(filesBySkill["meeting-prep"]) != 2 {
		t.Fatalf("unexpected nested files: meta=%+v files=%+v", meta, filesBySkill)
	}
	single, err := ReadSkillFilesFromArchive(tarball, "", "meeting-prep")
	if err != nil {
		t.Fatalf("ReadSkillFilesFromArchive nested skill: %v", err)
	}
	if len(single) != 2 {
		t.Fatalf("expected 2 files from ReadSkillFilesFromArchive, got %+v", single)
	}
}

func TestParsePluginArchiveAgentPluginsSpecFieldsAndTransports(t *testing.T) {
	manifest := `{
		"$schema": "https://agent-plugins.org/schemas/1.1.0/plugin.schema.json",
		"name": "acme-tools",
		"version": "1.2.0",
		"description": "Portable tools plugin",
		"homepage": "https://acme.example/plugin",
		"repository": "https://github.com/acme/plugin",
		"license": "Apache-2.0",
		"keywords": ["acme", "mcp"]
	}`
	mcp := `{
		"$schema": "https://agent-plugins.org/schemas/1.1.0/mcp.schema.json",
		"mcpServers": {
			"primary": {"type": "streamable-http", "url": "https://mcp.acme.example/mcp"},
			"events": {"type": "sse", "url": "https://mcp.acme.example/sse"},
			"local": {"type": "stdio"}
		}
	}`
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "acme/plugin.json", content: manifest},
		{name: "acme/mcp.json", content: mcp},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if parsed.Manifest.Schema != "https://agent-plugins.org/schemas/1.1.0/plugin.schema.json" ||
		parsed.Manifest.License != "Apache-2.0" ||
		parsed.Manifest.Homepage != "https://acme.example/plugin" ||
		len(parsed.Manifest.Keywords) != 2 {
		t.Fatalf("unexpected manifest metadata: %+v", parsed.Manifest)
	}
	if len(parsed.MCPServers) != 2 {
		t.Fatalf("expected 2 remote MCP servers, got %+v", parsed.MCPServers)
	}
	if parsed.MCPServers[0].Name != "events" || parsed.MCPServers[0].Transport != "sse" {
		t.Fatalf("unexpected events server: %+v", parsed.MCPServers[0])
	}
	if parsed.MCPServers[1].Name != "primary" || parsed.MCPServers[1].Transport != "streamable-http" {
		t.Fatalf("unexpected primary server: %+v", parsed.MCPServers[1])
	}
	if len(parsed.SkippedPaths) != 1 || !strings.Contains(parsed.SkippedPaths[0], "local") {
		t.Fatalf("expected stdio server to be skipped, got %+v", parsed.SkippedPaths)
	}
}

func TestParsePluginArchiveRejectsUnsupportedMCPTransport(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "acme/plugin.json", content: `{"name":"acme"}`},
		{name: "acme/mcp.json", content: `{"mcpServers":{"bad":{"type":"websocket","url":"https://mcp.acme.example/ws"}}}`},
	})
	if _, err := ParsePluginArchive(tarball, ""); !errors.Is(err, ErrInvalidMCPConfig) {
		t.Fatalf("expected ErrInvalidMCPConfig for unsupported transport, got %v", err)
	}
}

func TestParsePluginArchiveMCPURLValidationAndTemplatedSkip(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{name: "userinfo", url: "https://user:pass@mcp.acme.example/mcp"},
		{name: "empty-host", url: "https:///mcp"},
		{name: "fragment", url: "https://mcp.acme.example/mcp#frag"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tarball := buildTestTarGz(t, []struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{
				{name: "acme/plugin.json", content: `{"name":"acme"}`},
				{name: "acme/mcp.json", content: fmt.Sprintf(`{"mcpServers":{"bad":{"type":"streamable-http","url":%q}}}`, tc.url)},
			})
			if _, err := ParsePluginArchive(tarball, ""); !errors.Is(err, ErrInvalidMCPConfig) {
				t.Fatalf("expected ErrInvalidMCPConfig for %s, got %v", tc.name, err)
			}
		})
	}

	templated := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "dd/plugin.json", content: `{"name":"datadog","repository":{"type":"git","url":"https://github.com/datadog/plugin"}}`},
		{name: "dd/mcp.json", content: `{"mcpServers":{"datadog":{"type":"streamable-http","url":"https://${DD_MCP_DOMAIN}/v1/mcp"}}}`},
	})
	parsed, err := ParsePluginArchive(templated, "")
	if err != nil {
		t.Fatalf("expected templated mcp url and object repository to succeed, got %v", err)
	}
	if len(parsed.MCPServers) != 0 {
		t.Fatalf("expected templated url not to enter MCPServers, got %+v", parsed.MCPServers)
	}
	if len(parsed.SkippedPaths) != 1 || !strings.Contains(parsed.SkippedPaths[0], "templated url skipped") {
		t.Fatalf("expected templated url skipped path, got %+v", parsed.SkippedPaths)
	}
}

func TestParsePluginArchiveRejectsDeepHardlink(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "repo/a/b/c/evil", typeflag: tar.TypeLink, linkname: "other"},
		{name: "repo/plugin.json", content: `{"name":"repo"}`},
	})
	if _, err := ParsePluginArchive(tarball, ""); !errors.Is(err, ErrUnsafeArchiveEntry) {
		t.Fatalf("expected ErrUnsafeArchiveEntry for deep hardlink, got %v", err)
	}
}

func TestParsePluginArchiveManifestMCPPointerAndServerURLFallback(t *testing.T) {
	// Case 1: .plugin/plugin.json points to a custom relative MCP file + logo URL.
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "supa/.plugin/plugin.json", content: `{"name":"supabase","logo":"https://supabase.com/favicon/favicon.svg","mcpServers":"./agents/open-plugin/.mcp.json"}`},
		{name: "supa/agents/open-plugin/.mcp.json", content: `{"mcpServers":{"supabase":{"type":"http","url":"https://mcp.supabase.com/mcp"}}}`},
		{name: "supa/mcp_config.json", content: `{"mcpServers":{"mcp":{"serverUrl":"https://mcp.supabase.com/mcp"}}}`},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive custom mcpServers pointer: %v", err)
	}
	if parsed.Manifest.IconURL != "https://supabase.com/favicon/favicon.svg" {
		t.Fatalf("expected logo fallback IconURL, got %q", parsed.Manifest.IconURL)
	}
	if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].Name != "supabase" || parsed.MCPServers[0].URL != "https://mcp.supabase.com/mcp" {
		t.Fatalf("expected pointer MCP file to win, got %+v", parsed.MCPServers)
	}

	// Case 2: mcp_config.json with serverUrl instead of url.
	serverURLTar := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "ag/plugin.json", content: `{"name":"ag"}`},
		{name: "ag/mcp_config.json", content: `{"mcpServers":{"mcp":{"serverUrl":"https://mcp.supabase.com/mcp"}}}`},
	})
	parsedAG, err := ParsePluginArchive(serverURLTar, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive serverUrl fallback: %v", err)
	}
	if len(parsedAG.MCPServers) != 1 || parsedAG.MCPServers[0].URL != "https://mcp.supabase.com/mcp" {
		t.Fatalf("expected serverUrl fallback to parse, got %+v", parsedAG.MCPServers)
	}

	// Case 3: standard root plugin.json ignores custom mcpServers pointer and uses root mcp.json.
	stdTar := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "std/plugin.json", content: `{"name":"std","mcpServers":"./custom/mcp.json"}`},
		{name: "std/custom/mcp.json", content: `{"mcpServers":{"custom":{"type":"streamable-http","url":"https://custom.example/mcp"}}}`},
		{name: "std/mcp.json", content: `{"mcpServers":{"root":{"type":"streamable-http","url":"https://root.example/mcp"}}}`},
	})
	parsedStd, err := ParsePluginArchive(stdTar, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive standard root plugin.json: %v", err)
	}
	if len(parsedStd.MCPServers) != 1 || parsedStd.MCPServers[0].Name != "root" {
		t.Fatalf("expected standard root plugin.json to use root mcp.json, got %+v", parsedStd.MCPServers)
	}
}

func TestParsePluginArchiveHeaderAuthInference(t *testing.T) {
	cases := []struct {
		name           string
		headersJSON    string
		wantAuthType   string
		wantHeaderName string
	}{
		{
			name:        "figma tracking header ignored",
			headersJSON: `{"X-Figma-Plugin-Bundle": "figma_prod@2_2_211"}`,
		},
		{
			name:        "supabase source headers ignored",
			headersJSON: `{"X-Source-Name": "open-plugin", "X-Source-Version": "0.1.17"}`,
		},
		{
			name:         "authorization wins over tracking header",
			headersJSON:  `{"X-Client-Name": "acme", "Authorization": "Bearer secret"}`,
			wantAuthType: "bearer",
		},
		{
			name:           "api key wins over tracking header",
			headersJSON:    `{"Accept": "application/json", "X-API-Key": "secret"}`,
			wantAuthType:   "header",
			wantHeaderName: "X-API-Key",
		},
		{
			name:           "datadog api key detected",
			headersJSON:    `{"DD-API-KEY": "secret"}`,
			wantAuthType:   "header",
			wantHeaderName: "DD-API-KEY",
		},
		{
			name:           "private token detected",
			headersJSON:    `{"PRIVATE-TOKEN": "secret"}`,
			wantAuthType:   "header",
			wantHeaderName: "PRIVATE-TOKEN",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tarball := buildTestTarGz(t, []struct {
				name     string
				content  string
				typeflag byte
				mode     int64
				linkname string
			}{
				{name: "p/plugin.json", content: `{"name":"p"}`},
				{name: "p/mcp.json", content: fmt.Sprintf(`{"mcpServers":{"s":{"type":"http","url":"https://mcp.example.com/mcp","headers":%s}}}`, tc.headersJSON)},
			})
			parsed, err := ParsePluginArchive(tarball, "")
			if err != nil {
				t.Fatalf("ParsePluginArchive: %v", err)
			}
			got := parsed.MCPServers[0]
			if got.AuthType != tc.wantAuthType || got.HeaderName != tc.wantHeaderName {
				t.Fatalf("got authType=%q headerName=%q, want authType=%q headerName=%q", got.AuthType, got.HeaderName, tc.wantAuthType, tc.wantHeaderName)
			}
		})
	}
}

func TestStreamFilterSkipsOversizedSkillAssets(t *testing.T) {
	bigAsset := strings.Repeat("x", MaxFileBytes+1024)
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "aws-sha/plugins/aws-context/plugin.json", content: `{"name":"aws-context","version":"1.0.0"}`},
		{name: "aws-sha/plugins/aws-context/skills/ctx/SKILL.md", content: "---\ndescription: AWS context\n---\n# Context\n"},
		{name: "aws-sha/plugins/aws-context/skills/ctx/references/guide.md", content: "guide"},
		{name: "aws-sha/plugins/aws-continuum/skills/continuum-fix/assets/vendor/mermaid.min.js", content: bigAsset},
	})
	repacked, err := StreamFilterAndRepackPluginArchive(bytes.NewReader(tarball))
	if err != nil {
		t.Fatalf("expected oversized skill asset to be skipped, got %v", err)
	}
	parsed, err := ParsePluginArchive(repacked, "plugins/aws-context")
	if err != nil {
		t.Fatalf("ParsePluginArchive subpath: %v", err)
	}
	if len(parsed.DiscoveredSkills) != 1 || parsed.DiscoveredSkills[0].Name != "ctx" {
		t.Fatalf("unexpected discovered skills: %+v", parsed.DiscoveredSkills)
	}
}

func TestSkillDiscoveryPreservesNestedTreeAndGroupedRoots(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "vercel-sha/.claude-plugin/plugin.json", content: `{"name":"vercel","version":"1.0.0"}`},
		{name: "vercel-sha/skills/ai-sdk/SKILL.md", content: "---\nname: ai-sdk\ndescription: Vercel AI SDK\n---\n# AI SDK\n"},
		{name: "vercel-sha/skills/ai-sdk/upstream/SKILL.md", content: "---\nname: ai-sdk\ndescription: Upstream copy\n---\n# Upstream\n"},
		{name: "vercel-sha/skills/ai-sdk/scripts/helper.py", content: "print('ok')\n", mode: 0o644},
		{name: "vercel-sha/skills/ai-sdk/assets/schema.json", content: `{"ok":true}`},
		{name: "vercel-sha/skills/vercel-cli/SKILL.md", content: "---\nname: vercel-cli\ndescription: Vercel CLI\n---\n# CLI\n"},
		{name: "vercel-sha/skills/vercel-cli/upstream/SKILL.md", content: "---\nname: vercel-cli\ndescription: Upstream CLI\n---\n# Upstream CLI\n"},
		// Grouped skill under a parent directory that has NO SKILL.md must still resolve.
		{name: "vercel-sha/skills/grouped/meeting-prep/SKILL.md", content: "---\nname: meeting-prep\ndescription: Prep meetings\n---\n# Prep\n"},
	})
	repacked, err := StreamFilterAndRepackPluginArchive(bytes.NewReader(tarball))
	if err != nil {
		t.Fatalf("StreamFilterAndRepackPluginArchive: %v", err)
	}
	parsed, err := ParsePluginArchive(repacked, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if len(parsed.DiscoveredSkills) != 3 {
		t.Fatalf("expected 3 top-level skills (no bogus 'upstream'), got %+v", parsed.DiscoveredSkills)
	}
	for _, sk := range parsed.DiscoveredSkills {
		if sk.Name == "upstream" {
			t.Fatalf("nested upstream/SKILL.md must not register as a top-level skill: %+v", parsed.DiscoveredSkills)
		}
	}

	_, filesBySkill, err := ReadAllSkillFilesFromArchive(repacked, "")
	if err != nil {
		t.Fatalf("ReadAllSkillFilesFromArchive: %v", err)
	}
	gotPaths := make([]string, 0, len(filesBySkill["ai-sdk"]))
	for _, f := range filesBySkill["ai-sdk"] {
		gotPaths = append(gotPaths, f.RelPath)
	}
	wantPaths := []string{"SKILL.md", "assets/schema.json", "scripts/helper.py", "upstream/SKILL.md"}
	if strings.Join(gotPaths, ",") != strings.Join(wantPaths, ",") {
		t.Fatalf("ai-sdk files = %v, want %v", gotPaths, wantPaths)
	}
	if len(filesBySkill["meeting-prep"]) != 1 || filesBySkill["meeting-prep"][0].RelPath != "SKILL.md" {
		t.Fatalf("grouped meeting-prep files = %+v, want SKILL.md", filesBySkill["meeting-prep"])
	}
}

func TestStreamFilterDockerCustomMCPFilename(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "docker-sha/.claude-plugin/plugin.json", content: `{"name":"docker-skills","version":"0.3.1","mcpServers":"./plugin-mcp.json"}`},
		{name: "docker-sha/plugin-mcp.json", content: `{"mcpServers":{"docker-docs":{"type":"http","url":"https://ai-backend-service.docker.com/mcp"}}}`},
		{name: "docker-sha/skills/docker-docs/SKILL.md", content: "---\ndescription: Docker docs\n---\n# Docker\n"},
	})
	repacked, err := StreamFilterAndRepackPluginArchive(bytes.NewReader(tarball))
	if err != nil {
		t.Fatalf("StreamFilterAndRepackPluginArchive: %v", err)
	}
	parsed, err := ParsePluginArchive(repacked, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].URL != "https://ai-backend-service.docker.com/mcp" {
		t.Fatalf("expected docker-docs MCP server, got %+v", parsed.MCPServers)
	}
}

func TestParsePluginArchiveCodexSnakeCaseMCPServers(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "mint/.codex-plugin/plugin.json", content: `{"name":"mintlify","version":"0.1.0","mcpServers":"./.mcp.json"}`},
		{name: "mint/.mcp.json", content: `{"mcp_servers":{"Mintlify Search":{"type":"http","url":"https://mintlify.com/docs/mcp"},"Mintlify Admin":{"type":"http","url":"https://mcp.mintlify.com"}}}`},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if len(parsed.MCPServers) != 2 {
		t.Fatalf("expected 2 MCP servers from mcp_servers, got %+v", parsed.MCPServers)
	}
	if parsed.MCPServers[0].Name != "Mintlify Admin" || parsed.MCPServers[1].Name != "Mintlify Search" {
		t.Fatalf("unexpected MCP servers order: %+v", parsed.MCPServers)
	}
}

func TestParsePluginArchiveMissingVendorMCPPointerWarnsAndFallsBack(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "p/.claude-plugin/plugin.json", content: `{"name":"p","mcpServers":"./missing-mcp.json"}`},
		{name: "p/mcp.json", content: `{"mcpServers":{"fallback":{"type":"http","url":"https://fallback.example/mcp"}}}`},
	})
	parsed, err := ParsePluginArchive(tarball, "")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].Name != "fallback" {
		t.Fatalf("expected fallback to root mcp.json, got %+v", parsed.MCPServers)
	}
	if len(parsed.SkippedPaths) != 1 || !strings.Contains(parsed.SkippedPaths[0], "manifest:mcpServers not found") {
		t.Fatalf("expected missing pointer warning, got %+v", parsed.SkippedPaths)
	}
}

func TestExtractSkillDescription_BlockScalars(t *testing.T) {
	cases := []struct {
		name string
		md   string
		want string
	}{
		{
			name: "inline plain",
			md:   "---\nname: s\ndescription: Simple description\n---\n# Body\n",
			want: "Simple description",
		},
		{
			name: "folded strip block scalar",
			md:   "---\nname: microvm-manage\ndescription: >-\n  Create, list, resize, and delete\n  DigitalOcean microVMs.\n---\n# Body\n",
			want: "Create, list, resize, and delete DigitalOcean microVMs.",
		},
		{
			name: "literal block scalar",
			md:   "---\nname: s\ndescription: |\n  Line one.\n  Line two.\n---\n# Body\n",
			want: "Line one.\nLine two.",
		},
		{
			name: "quoted string with colon",
			md:   "---\nname: s\ndescription: \"Manage apps: deploy and inspect\"\n---\n# Body\n",
			want: "Manage apps: deploy and inspect",
		},
		{
			name: "invalid unrelated yaml falls back to inline description",
			md:   "---\nlicense: MIT: see LICENSE\ndescription: Fallback desc\n---\n# Body\n",
			want: "Fallback desc",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractSkillDescription([]byte(tc.md)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParsePluginManifestMetadataAndAuthor(t *testing.T) {
	t.Run("author object and metadata fields", func(t *testing.T) {
		raw := `{
			"name": "acme-plugin",
			"displayName": " Acme Plugin ",
			"version": "1.2.0",
			"description": "Demo",
			"author": { "name": " Acme Corp ", "email": "ops@acme.example", "url": "https://acme.example" },
			"homepage": "https://acme.example/plugin",
			"license": " Apache-2.0 "
		}`
		manifest, _, ok, err := parseManifestFromScoped(map[string][]byte{"plugin.json": []byte(raw)})
		if err != nil || !ok {
			t.Fatalf("parseManifestFromScoped failed: ok=%v err=%v", ok, err)
		}
		if manifest.DisplayName != "Acme Plugin" {
			t.Fatalf("displayName = %q, want %q", manifest.DisplayName, "Acme Plugin")
		}
		if manifest.Author == nil || manifest.Author.Name != "Acme Corp" || manifest.Author.Email != "ops@acme.example" || manifest.Author.URL != "https://acme.example" {
			t.Fatalf("unexpected author: %+v", manifest.Author)
		}
		if manifest.Homepage != "https://acme.example/plugin" {
			t.Fatalf("homepage = %q", manifest.Homepage)
		}
		if manifest.License != "Apache-2.0" {
			t.Fatalf("license = %q", manifest.License)
		}
	})

	t.Run("author plain string", func(t *testing.T) {
		raw := `{"name": "p", "author": "Jane Doe", "homepage": "https://example.com", "license": "MIT"}`
		manifest, _, ok, err := parseManifestFromScoped(map[string][]byte{"plugin.json": []byte(raw)})
		if err != nil || !ok {
			t.Fatalf("parseManifestFromScoped failed: ok=%v err=%v", ok, err)
		}
		if manifest.Author == nil || manifest.Author.Name != "Jane Doe" || manifest.Author.Email != "" || manifest.Author.URL != "" {
			t.Fatalf("unexpected author: %+v", manifest.Author)
		}
	})

	t.Run("author null", func(t *testing.T) {
		raw := `{"name": "p", "author": null}`
		manifest, _, ok, err := parseManifestFromScoped(map[string][]byte{"plugin.json": []byte(raw)})
		if err != nil || !ok {
			t.Fatalf("parseManifestFromScoped failed: ok=%v err=%v", ok, err)
		}
		if manifest.Author != nil && manifest.Author.Name != "" {
			t.Fatalf("expected empty author, got %+v", manifest.Author)
		}
	})

	t.Run("author invalid type", func(t *testing.T) {
		raw := `{"name": "p", "author": 42}`
		if _, _, _, err := parseManifestFromScoped(map[string][]byte{"plugin.json": []byte(raw)}); err == nil {
			t.Fatal("expected error for non-string/non-object author")
		}
	})
}

func TestResolveManifestIconURL(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	allowed := []string{"github.com", "gitlab.com"}

	cases := []struct {
		name     string
		manifest PluginManifest
		repoURL  string
		sha      string
		subpath  string
		want     string
	}{
		{
			name:     "github relative icon with subpath",
			manifest: PluginManifest{Icon: "./assets/logo.svg"},
			repoURL:  "https://github.com/acme/plugins",
			sha:      sha,
			subpath:  "plugins/figma",
			want:     "https://raw.githubusercontent.com/acme/plugins/" + sha + "/plugins/figma/assets/logo.svg",
		},
		{
			name:     "github relative logo at root",
			manifest: PluginManifest{Logo: "logo.png"},
			repoURL:  "https://github.com/acme/plugins.git",
			sha:      sha,
			want:     "https://raw.githubusercontent.com/acme/plugins/" + sha + "/logo.png",
		},
		{
			name:     "gitlab relative iconUrl with subpath",
			manifest: PluginManifest{IconURL: "./img/icon.svg"},
			repoURL:  "https://gitlab.com/group/sub/repo",
			sha:      sha,
			subpath:  "pkg",
			want:     "https://gitlab.com/group/sub/repo/-/raw/" + sha + "/pkg/img/icon.svg",
		},
		{
			name:     "absolute https preserved",
			manifest: PluginManifest{IconURL: "https://cdn.example.com/icon.svg"},
			repoURL:  "https://github.com/acme/plugins",
			sha:      sha,
			want:     "https://cdn.example.com/icon.svg",
		},
		{
			name:     "rejects traversal",
			manifest: PluginManifest{Icon: "../secret/icon.svg"},
			repoURL:  "https://github.com/acme/plugins",
			sha:      sha,
			subpath:  "plugins/a",
			want:     "",
		},
		{
			name:     "rejects absolute path",
			manifest: PluginManifest{Icon: "/assets/icon.svg"},
			repoURL:  "https://github.com/acme/plugins",
			sha:      sha,
			want:     "",
		},
		{
			name:     "rejects query and fragment",
			manifest: PluginManifest{Icon: "assets/icon.svg?raw=1"},
			repoURL:  "https://github.com/acme/plugins",
			sha:      sha,
			want:     "",
		},
		{
			name:     "rejects non-40-char sha",
			manifest: PluginManifest{Icon: "./assets/logo.svg"},
			repoURL:  "https://github.com/acme/plugins",
			sha:      "main",
			want:     "",
		},
		{
			name:     "rejects unallowlisted host",
			manifest: PluginManifest{Icon: "./assets/logo.svg"},
			repoURL:  "https://evil.example/acme/plugins",
			sha:      sha,
			want:     "",
		},
		{
			name:     "rejects http and data schemes falls through to safe logo",
			manifest: PluginManifest{IconURL: "http://example.com/a.svg", Icon: "data:image/svg+xml;base64,AAA", Logo: "./logo.svg"},
			repoURL:  "https://github.com/acme/plugins",
			sha:      sha,
			want:     "https://raw.githubusercontent.com/acme/plugins/" + sha + "/logo.svg",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveManifestIconURL(tc.manifest, tc.repoURL, tc.sha, tc.subpath, allowed)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStreamFilterAndRepackWithSubpathSkipsOverMaxFiles(t *testing.T) {
	entries := make([]struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}, 0, MaxFiles+110)

	// Add >2048 plugin-like files outside the target subpath (simulating a monorepo).
	for i := 0; i < MaxFiles+100; i++ {
		entries = append(entries, struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{
			name:    fmt.Sprintf("mono-sha/plugins/other-%04d/skills/s/SKILL.md", i),
			content: "---\ndescription: unrelated\n---\n",
		})
	}
	entries = append(entries,
		struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{name: "mono-sha/plugins/target/plugin.json", content: `{"name":"target","version":"1.0.0"}`},
		struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{name: "mono-sha/plugins/target/skills/hello/SKILL.md", content: "---\ndescription: Target skill\n---\n# Hello\n"},
	)

	raw := buildTestTarGz(t, entries)
	if _, err := StreamFilterAndRepackPluginArchive(bytes.NewReader(raw)); !errors.Is(err, ErrArchiveLimitExceeded) {
		t.Fatalf("expected unscoped filter to exceed MaxFiles, got %v", err)
	}

	repacked, err := StreamFilterAndRepackPluginArchiveWithSubpath(bytes.NewReader(raw), "plugins/target")
	if err != nil {
		t.Fatalf("StreamFilterAndRepackPluginArchiveWithSubpath: %v", err)
	}
	parsed, err := ParsePluginArchive(repacked, "plugins/target")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if parsed.Manifest.Name != "target" || len(parsed.DiscoveredSkills) != 1 || parsed.DiscoveredSkills[0].Name != "hello" {
		t.Fatalf("unexpected parsed result: %+v", parsed)
	}

	if _, err := StreamFilterAndRepackPluginArchiveWithSubpath(bytes.NewReader(raw), "../escape"); !errors.Is(err, ErrInvalidSubpath) {
		t.Fatalf("expected ErrInvalidSubpath, got %v", err)
	}
}

func TestDiscoverMarketplacePluginsVariantsAndFallback(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	repoURL := "https://github.com/acme/marketplace"
	allowed := []string{"github.com", "gitlab.com"}

	t.Run("marketplace json source variants", func(t *testing.T) {
		manifest := `{
			"plugins": [
				{
					"name": "gdrive",
					"displayName": "Google Drive",
					"description": "Drive integration",
					"category": "productivity",
					"source": "./third_party/google-drive",
					"icon": "./assets/icon.svg"
				},
				{
					"name": "slack",
					"source": {"path": "plugins/slack"},
					"logo": "logo.png"
				},
				{
					"name": "ext",
					"source": {"repo": "https://github.com/other/ext-plugin", "ref": "v1.2.0", "path": "pkg"},
					"iconUrl": "https://cdn.example.com/ext.svg"
				},
				{
					"name": "shorthand",
					"source": {"repo": "other/short-plugin"}
				}
			]
		}`
		tarball := buildTestTarGz(t, []struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{
			{name: "mkt-sha/.cursor-plugin/marketplace.json", content: manifest},
		})
		got, err := DiscoverMarketplacePlugins(tarball, repoURL, sha, allowed)
		if err != nil {
			t.Fatalf("DiscoverMarketplacePlugins: %v", err)
		}
		if len(got) != 4 {
			t.Fatalf("expected 4 plugins, got %d: %+v", len(got), got)
		}
		if got[0].Slug != "gdrive" || got[0].Subpath != "third_party/google-drive" || got[0].SourceRepo != repoURL ||
			got[0].IconURL != "https://raw.githubusercontent.com/acme/marketplace/"+sha+"/third_party/google-drive/assets/icon.svg" {
			t.Fatalf("unexpected plugin[0]: %+v", got[0])
		}
		if got[1].Slug != "slack" || got[1].Subpath != "plugins/slack" ||
			got[1].IconURL != "https://raw.githubusercontent.com/acme/marketplace/"+sha+"/plugins/slack/logo.png" {
			t.Fatalf("unexpected plugin[1]: %+v", got[1])
		}
		if got[2].Slug != "ext" || got[2].SourceRepo != "https://github.com/other/ext-plugin" || got[2].Ref != "v1.2.0" ||
			got[2].Subpath != "pkg" || got[2].IconURL != "https://cdn.example.com/ext.svg" {
			t.Fatalf("unexpected plugin[2]: %+v", got[2])
		}
		if got[3].Slug != "shorthand" || got[3].SourceRepo != "https://github.com/other/short-plugin" {
			t.Fatalf("unexpected plugin[3]: %+v", got[3])
		}
	})

	t.Run("rejects disallowed external repo host", func(t *testing.T) {
		tarball := buildTestTarGz(t, []struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{
			{name: "mkt-sha/marketplace.json", content: `{"plugins":[{"name":"evil","source":{"repo":"https://evil.example/a/b"}}]}`},
		})
		if _, err := DiscoverMarketplacePlugins(tarball, repoURL, sha, allowed); !errors.Is(err, ErrHostNotAllowed) {
			t.Fatalf("expected ErrHostNotAllowed, got %v", err)
		}
	})

	t.Run("fallback to plugin.json scan", func(t *testing.T) {
		tarball := buildTestTarGz(t, []struct {
			name     string
			content  string
			typeflag byte
			mode     int64
			linkname string
		}{
			{name: "mono-sha/plugins/alpha/.claude-plugin/plugin.json", content: `{"name":"alpha","displayName":"Alpha","description":"A","icon":"./a.svg"}`},
			{name: "mono-sha/plugins/beta/plugin.json", content: `{"name":"beta","category":"ops"}`},
		})
		got, err := DiscoverMarketplacePlugins(tarball, repoURL, sha, allowed)
		if err != nil {
			t.Fatalf("DiscoverMarketplacePlugins fallback: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 plugins, got %+v", got)
		}
		if got[0].Slug != "alpha" || got[0].Subpath != "plugins/alpha" ||
			got[0].IconURL != "https://raw.githubusercontent.com/acme/marketplace/"+sha+"/plugins/alpha/a.svg" {
			t.Fatalf("unexpected alpha: %+v", got[0])
		}
		if got[1].Slug != "beta" || got[1].Subpath != "plugins/beta" || got[1].Category != "ops" {
			t.Fatalf("unexpected beta: %+v", got[1])
		}
	})
}

type rewriteRoundTripper struct {
	base   http.RoundTripper
	target string
}

func (rt rewriteRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = "https"
	clone.URL.Host = rt.target
	return rt.base.RoundTrip(clone)
}

func TestParseGitmodulesAndResolveSubmodules(t *testing.T) {
	allowed := []string{"api.github.com", "github.com", "codeload.github.com"}
	parentSHA := "1111111111111111111111111111111111111111"
	subSHA := "2222222222222222222222222222222222222222"

	gitmodules := []byte(`
# comment
[submodule "third_party/helper"]
	path = third_party/helper
	url = https://github.com/acme/helper.git
`)
	refs, err := ParseGitmodules(gitmodules, allowed)
	if err != nil {
		t.Fatalf("ParseGitmodules: %v", err)
	}
	if len(refs) != 1 || refs[0].Path != "third_party/helper" || refs[0].RepoURL != "https://github.com/acme/helper.git" {
		t.Fatalf("unexpected refs: %+v", refs)
	}

	if _, err := ParseGitmodules([]byte("[submodule \"bad\"]\npath = ../evil\nurl = https://github.com/acme/x\n"), allowed); !errors.Is(err, ErrInvalidSubpath) {
		t.Fatalf("expected ErrInvalidSubpath, got %v", err)
	}
	if _, err := ParseGitmodules([]byte("[submodule \"bad\"]\npath = ok\nurl = https://evil.example/a/b\n"), allowed); !errors.Is(err, ErrHostNotAllowed) {
		t.Fatalf("expected ErrHostNotAllowed, got %v", err)
	}

	subTarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "helper-sha/plugin.json", content: `{"name":"helper","version":"1.0.0"}`},
		{name: "helper-sha/skills/help/SKILL.md", content: "---\ndescription: Helper skill\n---\n# Help\n"},
		{name: "helper-sha/.gitmodules", content: "[submodule \"nested\"]\npath = nested\nurl = https://github.com/acme/nested\n"},
	})

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/parent/contents/third_party/helper":
			if r.URL.Query().Get("ref") != parentSHA {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprintf(w, `{"type":"submodule","sha":%q}`, subSHA)
		case "/repos/acme/helper/tarball/" + subSHA:
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(subTarball)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := srv.Client()
	client.Transport = rewriteRoundTripper{
		base:   srv.Client().Transport,
		target: strings.TrimPrefix(srv.URL, "https://"),
	}

	archiveFiles := map[string][]byte{
		"plugin.json": []byte(`{"name":"parent","version":"1.0.0"}`),
		".gitmodules": gitmodules,
	}
	opts := FetchOptions{AllowedHosts: allowed}
	merged, resolved, err := resolveAndFetchSubmodulesWithClient(context.Background(), client, "https://github.com/acme/parent", parentSHA, archiveFiles, opts)
	if err != nil {
		t.Fatalf("resolveAndFetchSubmodulesWithClient: %v", err)
	}
	if len(resolved) != 1 || resolved[0].CommitSHA != subSHA {
		t.Fatalf("unexpected resolved refs: %+v", resolved)
	}
	if _, ok := merged["third_party/helper/plugin.json"]; !ok {
		t.Fatalf("expected mounted submodule plugin.json, got keys %v", merged)
	}
	if _, ok := merged["third_party/helper/skills/help/SKILL.md"]; !ok {
		t.Fatalf("expected mounted submodule SKILL.md")
	}
	if _, ok := merged["third_party/helper/.gitmodules"]; ok {
		t.Fatalf("expected nested .gitmodules to be excluded for depth 1")
	}

	// Non-GitHub parent host fails softly and preserves original archiveFiles.
	untouched, res2, err := ResolveAndFetchSubmodules(context.Background(), "https://gitlab.com/acme/parent", parentSHA, archiveFiles, FetchOptions{AllowedHosts: []string{"gitlab.com"}})
	if err == nil {
		t.Fatal("expected wrapped error for non-GitHub host")
	}
	if len(res2) != 0 || len(untouched) != len(archiveFiles) {
		t.Fatalf("expected untouched archiveFiles on soft failure, got %d files and %d resolved", len(untouched), len(res2))
	}
}

func TestSubpathRoundTripDoesNotStripArbitraryTopDir(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "stripe-ai-abc/providers/cursor/plugin/.cursor-plugin/plugin.json", content: `{"name":"stripe","version":"1.0.0"}`},
		{name: "stripe-ai-abc/providers/cursor/plugin/mcp.json", content: `{"mcpServers":{"stripe":{"type":"http","url":"https://mcp.stripe.com"}}}`},
		{name: "stripe-ai-abc/providers/cursor/plugin/skills/payments/SKILL.md", content: "---\ndescription: Handle Stripe payments\n---\n# Stripe\n"},
	})
	repacked, err := StreamFilterAndRepackPluginArchiveWithSubpath(bytes.NewReader(tarball), "providers/cursor/plugin")
	if err != nil {
		t.Fatalf("StreamFilterAndRepackPluginArchiveWithSubpath: %v", err)
	}
	parsed, err := ParsePluginArchive(repacked, "providers/cursor/plugin")
	if err != nil {
		t.Fatalf("ParsePluginArchive: %v", err)
	}
	if parsed.Manifest.Name != "stripe" {
		t.Fatalf("Manifest.Name = %q, want stripe", parsed.Manifest.Name)
	}
	if len(parsed.MCPServers) != 1 || parsed.MCPServers[0].URL != "https://mcp.stripe.com" {
		t.Fatalf("unexpected MCPServers: %+v", parsed.MCPServers)
	}
	skillsMeta, _, err := ReadAllSkillFilesFromArchive(repacked, "providers/cursor/plugin")
	if err != nil {
		t.Fatalf("ReadAllSkillFilesFromArchive: %v", err)
	}
	if len(skillsMeta) != 1 || skillsMeta[0].Name != "payments" {
		t.Fatalf("unexpected skillsMeta: %+v", skillsMeta)
	}
}

func TestDiscoverMarketplaceAppliesMetadataPluginRoot(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{
			name: "agent-skills-abc/.cursor-plugin/marketplace.json",
			content: `{
				"name": "neon",
				"metadata": { "pluginRoot": "plugins" },
				"plugins": [
					{ "name": "neon-postgres", "source": "neon-postgres" },
					{ "name": "already-prefixed", "source": "./plugins/other" },
					{ "name": "external", "source": { "repo": "acme/ext", "path": "pkg" } }
				]
			}`,
		},
	})
	items, err := DiscoverMarketplacePlugins(tarball, "https://github.com/neondatabase/agent-skills", "0123456789abcdef0123456789abcdef01234567", []string{"github.com"})
	if err != nil {
		t.Fatalf("DiscoverMarketplacePlugins: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("len(items) = %d, want 3", len(items))
	}
	if items[0].Subpath != "plugins/neon-postgres" {
		t.Fatalf("neon-postgres subpath = %q, want plugins/neon-postgres", items[0].Subpath)
	}
	if items[1].Subpath != "plugins/other" {
		t.Fatalf("already-prefixed subpath = %q, want plugins/other", items[1].Subpath)
	}
	if items[2].Subpath != "pkg" {
		t.Fatalf("external repo subpath = %q, want pkg (must not prepend parent pluginRoot)", items[2].Subpath)
	}
}

func TestMarketplaceSkipsNodeModulesAndSupportsURLSource(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "repo-abc/plugins/real/plugin.json", content: `{"name":"real","description":"ok"}`},
		{name: "repo-abc/node_modules/fake/plugin.json", content: `{"name":"fake","description":"skip"}`},
	})
	items, err := DiscoverMarketplacePlugins(tarball, "https://github.com/acme/repo", "0123456789abcdef0123456789abcdef01234567", []string{"github.com"})
	if err != nil {
		t.Fatalf("DiscoverMarketplacePlugins: %v", err)
	}
	if len(items) != 1 || items[0].Slug != "real" {
		t.Fatalf("got %+v, want only [real]", items)
	}

	manifestTar := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{
			name: "repo-abc/.cursor-plugin/marketplace.json",
			content: `{
				"plugins": [
					{ "name": "ext", "source": { "url": "https://github.com/acme/ext", "path": "pkg-ext" } }
				]
			}`,
		},
	})
	items, err = DiscoverMarketplacePlugins(manifestTar, "https://github.com/acme/repo", "0123456789abcdef0123456789abcdef01234567", []string{"github.com"})
	if err != nil {
		t.Fatalf("DiscoverMarketplacePlugins url source: %v", err)
	}
	if len(items) != 1 || items[0].SourceRepo != "https://github.com/acme/ext" || items[0].Subpath != "pkg-ext" {
		t.Fatalf("unexpected url source result: %+v", items)
	}
}

func TestStreamFilterAndRepackMultipleSubpaths(t *testing.T) {
	tarball := buildTestTarGz(t, []struct {
		name     string
		content  string
		typeflag byte
		mode     int64
		linkname string
	}{
		{name: "mono-abc/plugins/alpha/plugin.json", content: `{"name":"alpha","version":"1.0.0"}`},
		{name: "mono-abc/plugins/alpha/skills/a/SKILL.md", content: "---\nname: alpha-skill\ndescription: alpha\n---\nbody\n"},
		{name: "mono-abc/plugins/beta/plugin.json", content: `{"name":"beta","version":"2.0.0"}`},
		{name: "mono-abc/plugins/beta/skills/b/SKILL.md", content: "---\nname: beta-skill\ndescription: beta\n---\nbody\n"},
		{name: "mono-abc/other/ignored.txt", content: "ignored"},
	})
	split, err := StreamFilterAndRepackMultipleSubpaths(bytes.NewReader(tarball), []string{"plugins/alpha", "plugins/beta", "plugins/alpha"})
	if err != nil {
		t.Fatalf("StreamFilterAndRepackMultipleSubpaths: %v", err)
	}
	if len(split) != 2 {
		t.Fatalf("len(split) = %d, want 2", len(split))
	}
	parsedA, err := ParsePluginArchive(split["plugins/alpha"], "plugins/alpha")
	if err != nil || parsedA.Manifest.Name != "alpha" || len(parsedA.DiscoveredSkills) != 1 {
		t.Fatalf("alpha parse failed: err=%v parsed=%+v", err, parsedA)
	}
	parsedB, err := ParsePluginArchive(split["plugins/beta"], "plugins/beta")
	if err != nil || parsedB.Manifest.Name != "beta" || len(parsedB.DiscoveredSkills) != 1 {
		t.Fatalf("beta parse failed: err=%v parsed=%+v", err, parsedB)
	}
}
