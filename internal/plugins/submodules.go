package plugins

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

const (
	// MaxSubmodules bounds the number of git submodules fetched per parent plugin archive.
	MaxSubmodules = 8
)

// SubmoduleRef describes a resolved git submodule declared in .gitmodules.
type SubmoduleRef struct {
	Path      string
	RepoURL   string
	CommitSHA string
}

// ParseGitmodules parses .gitmodules entries safely, validating each submodule path and URL
// against allowedHosts.
func ParseGitmodules(data []byte, allowedHosts []string) ([]SubmoduleRef, error) {
	if len(allowedHosts) == 0 {
		allowedHosts = AllowedHostsFromEnv()
	}
	var refs []SubmoduleRef
	var current *SubmoduleRef

	flush := func() error {
		if current == nil {
			return nil
		}
		subPath, err := ValidateSubpath(current.Path)
		if err != nil {
			return fmt.Errorf("submodule path %q: %w", current.Path, err)
		}
		if subPath == "" {
			return fmt.Errorf("submodule path is required")
		}
		if current.RepoURL == "" {
			return fmt.Errorf("submodule %q missing url", subPath)
		}
		if _, err := ValidateRepoURL(current.RepoURL, allowedHosts); err != nil {
			return fmt.Errorf("submodule %q url: %w", subPath, err)
		}
		refs = append(refs, SubmoduleRef{
			Path:    subPath,
			RepoURL: current.RepoURL,
		})
		current = nil
		return nil
	}

	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			if err := flush(); err != nil {
				return nil, err
			}
			header := strings.TrimSpace(line[1 : len(line)-1])
			if strings.HasPrefix(strings.ToLower(header), "submodule") {
				current = &SubmoduleRef{}
			}
			continue
		}
		if current == nil {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.TrimSpace(val)
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			val = val[1 : len(val)-1]
		}
		switch key {
		case "path":
			current.Path = val
		case "url":
			current.RepoURL = val
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read .gitmodules: %w", err)
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return refs, nil
}

// FetchAndRepackPluginArchiveWithSubpath fetches a pinned repository archive, filters it
// for subpath, resolves any declared .gitmodules entries at depth 1 via the host API, and
// returns a deterministic compressed plugin archive within MaxCompressedBytes.
func FetchAndRepackPluginArchiveWithSubpath(ctx context.Context, repoURL, commitSHA, subpath string, opts FetchOptions) ([]byte, error) {
	sub, err := ValidateSubpath(subpath)
	if err != nil {
		return nil, err
	}
	rc, err := FetchArchive(ctx, repoURL, commitSHA, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	files, _, err := extractSafeFilesFromReader(rc, sub)
	if err != nil {
		return nil, err
	}
	if raw, ok := files[".gitmodules"]; ok && len(bytes.TrimSpace(raw)) > 0 {
		merged, _, subErr := ResolveAndFetchSubmodules(ctx, repoURL, commitSHA, files, opts)
		if subErr != nil {
			return nil, subErr
		}
		files = merged
	}
	repacked, err := RepackPluginArchiveDeterministic(files)
	if err != nil {
		return nil, err
	}
	if int64(len(repacked)) > MaxCompressedBytes {
		return nil, ErrArchiveTooLarge
	}
	return repacked, nil
}

// ResolveAndFetchSubmodules resolves pinned 40-char SHAs for git submodules declared in
// archiveFiles[".gitmodules"] via the GitHub Contents API, fetches each archive (depth 1,
// max 8 submodules), filters it with StreamFilterAndRepackPluginArchive, and mounts the
// resulting files under sub.Path. On non-GitHub hosts or missing metadata it returns the
// original archiveFiles along with a descriptive wrapped error.
func ResolveAndFetchSubmodules(ctx context.Context, parentRepoURL, parentCommitSHA string, archiveFiles map[string][]byte, opts FetchOptions) (map[string][]byte, []SubmoduleRef, error) {
	allowedHosts := effectiveAllowedHosts(opts)
	client := newPinnedHTTPClient(opts, allowedHosts)
	return resolveAndFetchSubmodulesWithClient(ctx, client, parentRepoURL, parentCommitSHA, archiveFiles, opts)
}

func resolveAndFetchSubmodulesWithClient(ctx context.Context, client *http.Client, parentRepoURL, parentCommitSHA string, archiveFiles map[string][]byte, opts FetchOptions) (map[string][]byte, []SubmoduleRef, error) {
	rawGitmodules, ok := archiveFiles[".gitmodules"]
	if !ok || len(bytes.TrimSpace(rawGitmodules)) == 0 {
		return archiveFiles, nil, nil
	}

	allowedHosts := effectiveAllowedHosts(opts)
	u, err := ValidateRepoURL(parentRepoURL, allowedHosts)
	if err != nil {
		return archiveFiles, nil, fmt.Errorf("resolve submodules: %w", err)
	}
	owner, repo, isGitHub := parseGitHubOwnerRepo(u)
	if !isGitHub {
		return archiveFiles, nil, fmt.Errorf("resolve submodules: unsupported non-GitHub host %q", u.Hostname())
	}
	parentSHA := strings.ToLower(strings.TrimSpace(parentCommitSHA))
	if !CommitSHAPattern.MatchString(parentSHA) {
		return archiveFiles, nil, fmt.Errorf("resolve submodules: %w", ErrInvalidCommitSHA)
	}

	refs, err := ParseGitmodules(rawGitmodules, allowedHosts)
	if err != nil {
		return archiveFiles, nil, fmt.Errorf("resolve submodules: %w", err)
	}
	if len(refs) == 0 {
		return archiveFiles, nil, nil
	}
	if len(refs) > MaxSubmodules {
		refs = refs[:MaxSubmodules]
	}

	token := strings.TrimSpace(opts.GitHubToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	}

	merged := make(map[string][]byte, len(archiveFiles))
	for k, v := range archiveFiles {
		merged[k] = v
	}

	resolved := make([]SubmoduleRef, 0, len(refs))
	for _, ref := range refs {
		apiURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/contents/%s?ref=%s",
			url.PathEscape(owner), url.PathEscape(repo), escapeRefPath(ref.Path), parentSHA)
		if _, err := ValidateFetchURL(apiURL, allowedHosts); err != nil {
			return merged, resolved, fmt.Errorf("resolve submodule %q: %w", ref.Path, err)
		}
		sha, err := fetchGitHubSubmoduleSHA(ctx, client, apiURL, token)
		if err != nil {
			return merged, resolved, fmt.Errorf("resolve submodule %q: %w", ref.Path, err)
		}
		ref.CommitSHA = sha

		rc, err := fetchArchiveWithClient(ctx, client, ref.RepoURL, ref.CommitSHA, opts)
		if err != nil {
			return merged, resolved, fmt.Errorf("fetch submodule %q: %w", ref.Path, err)
		}
		repacked, filterErr := StreamFilterAndRepackPluginArchive(rc)
		_ = rc.Close()
		if filterErr != nil {
			return merged, resolved, fmt.Errorf("filter submodule %q: %w", ref.Path, filterErr)
		}
		subFiles, _, err := extractSafeFiles(repacked, "")
		if err != nil {
			return merged, resolved, fmt.Errorf("extract submodule %q: %w", ref.Path, err)
		}
		for rel, data := range subFiles {
			// Enforce depth 1: never propagate nested .gitmodules from submodules.
			if rel == ".gitmodules" || strings.HasSuffix(rel, "/.gitmodules") {
				continue
			}
			merged[ref.Path+"/"+rel] = data
		}
		resolved = append(resolved, ref)
	}
	return merged, resolved, nil
}

func fetchGitHubSubmoduleSHA(ctx context.Context, client *http.Client, apiURL, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "buddy-sandboxes-plugin-importer")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("contents API failed with status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxRefResponseBytes+1))
	if err != nil {
		return "", fmt.Errorf("read contents response: %w", err)
	}
	if len(body) > MaxRefResponseBytes {
		return "", fmt.Errorf("contents response exceeds %d bytes", MaxRefResponseBytes)
	}
	var payload struct {
		Type string `json:"type"`
		SHA  string `json:"sha"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("decode contents response: %w", err)
	}
	if payload.Type != "" && !strings.EqualFold(payload.Type, "submodule") {
		return "", fmt.Errorf("expected submodule entry, got type %q", payload.Type)
	}
	sha := strings.ToLower(strings.TrimSpace(payload.SHA))
	if !CommitSHAPattern.MatchString(sha) {
		return "", fmt.Errorf("%w: got %q", ErrInvalidCommitSHA, sha)
	}
	return sha, nil
}
