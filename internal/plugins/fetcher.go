package plugins

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
)

const (
	// AllowedHostsEnv overrides the default plugin fetch host allowlist (comma-separated).
	AllowedHostsEnv = "BUDDY_PLUGIN_ALLOWED_HOSTS"
	// DefaultAllowedHosts is the locked default host allowlist for plugin metadata and tarballs.
	DefaultAllowedHosts = "api.github.com,github.com,codeload.github.com,gitlab.com"
	// MaxRedirects is the maximum number of HTTP redirects followed when fetching archives or refs.
	MaxRedirects = 3
	// FetchTimeout bounds outbound plugin HTTP requests.
	FetchTimeout = 30 * time.Second
	// MaxRefResponseBytes bounds GitHub ref resolution JSON responses.
	MaxRefResponseBytes = 1 << 20 // 1 MiB
)

var (
	// CommitSHAPattern matches lowercase 40-character hexadecimal Git SHA-1 hashes.
	CommitSHAPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

	// ErrInvalidRepoURL is returned when a repository URL violates HTTPS, host allowlist, or SSRF rules.
	ErrInvalidRepoURL = errors.New("invalid plugin repository URL")
	// ErrInvalidCommitSHA is returned when a commit SHA is not a lowercase 40-char hex SHA-1.
	ErrInvalidCommitSHA = errors.New("commitSha must be a lowercase 40-character hex SHA-1")
	// ErrHostNotAllowed is returned when a URL host is not in BUDDY_PLUGIN_ALLOWED_HOSTS.
	ErrHostNotAllowed = errors.New("host is not in plugin allowed hosts")
	// ErrTooManyRedirects is returned when outbound fetches exceed MaxRedirects.
	ErrTooManyRedirects = errors.New("too many redirects")
)

// FetchOptions configures outbound Git ref resolution and archive fetching.
type FetchOptions struct {
	AllowedHosts []string
	GitHubToken  string
	Resolver     *net.Resolver
	Timeout      time.Duration
	MaxBytes     int64
	// DialContext optionally overrides egressgateway.DialPinnedIP for unit tests.
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

// ResolveResult captures the result of resolving a Git branch/tag ref to a full 40-char commit SHA.
type ResolveResult struct {
	CommitSHA   string
	ETag        string
	NotModified bool
}

// AllowedHostsFromEnv parses BUDDY_PLUGIN_ALLOWED_HOSTS, falling back to DefaultAllowedHosts.
func AllowedHostsFromEnv() []string {
	raw := strings.TrimSpace(os.Getenv(AllowedHostsEnv))
	if raw == "" {
		raw = DefaultAllowedHosts
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		h := strings.ToLower(strings.TrimSpace(p))
		if h != "" {
			out = append(out, h)
		}
	}
	return out
}

func effectiveAllowedHosts(opts FetchOptions) []string {
	if len(opts.AllowedHosts) > 0 {
		out := make([]string, 0, len(opts.AllowedHosts))
		for _, h := range opts.AllowedHosts {
			h = strings.ToLower(strings.TrimSpace(h))
			if h != "" {
				out = append(out, h)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return AllowedHostsFromEnv()
}

func hostAllowed(host string, allowlist []string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	for _, allowed := range allowlist {
		if h == allowed {
			return true
		}
	}
	return false
}

// ValidateFetchURL enforces HTTPS-443, no embedded userinfo/fragments, no raw IP literals,
// and membership in the host allowlist.
func ValidateFetchURL(rawURL string, allowedHosts []string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRepoURL, err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("%w: only https:// URLs are allowed", ErrInvalidRepoURL)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: embedded credentials are forbidden", ErrInvalidRepoURL)
	}
	if u.Fragment != "" {
		return nil, fmt.Errorf("%w: URL fragments are forbidden", ErrInvalidRepoURL)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("%w: missing hostname", ErrInvalidRepoURL)
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("%w: only port 443 is allowed", ErrInvalidRepoURL)
	}
	if net.ParseIP(host) != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidRepoURL, egressgateway.ErrRawIPNotAllowed)
	}
	if !hostAllowed(host, allowedHosts) {
		return nil, fmt.Errorf("%w: %s", ErrHostNotAllowed, host)
	}
	return u, nil
}

// ValidateRepoURL validates a plugin Git repository URL and returns its parsed form.
func ValidateRepoURL(rawURL string, allowedHosts []string) (*url.URL, error) {
	u, err := ValidateFetchURL(rawURL, allowedHosts)
	if err != nil {
		return nil, err
	}
	if strings.Trim(u.Path, "/") == "" {
		return nil, fmt.Errorf("%w: repository path is required", ErrInvalidRepoURL)
	}
	return u, nil
}

func newPinnedHTTPClient(opts FetchOptions, allowedHosts []string) *http.Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = FetchTimeout
	}
	dialFn := opts.DialContext
	if dialFn == nil {
		dialFn = func(ctx context.Context, _ string, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid target address: %w", err)
			}
			if port == "" {
				port = "443"
			}
			if port != "443" {
				return nil, fmt.Errorf("%w: only port 443 is allowed", ErrInvalidRepoURL)
			}
			if !hostAllowed(host, allowedHosts) {
				return nil, fmt.Errorf("%w: %s", ErrHostNotAllowed, host)
			}
			return egressgateway.DialPinnedIP(ctx, host, port, opts.Resolver)
		}
	}
	transport := &http.Transport{
		DialContext:           dialFn,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= MaxRedirects {
				return ErrTooManyRedirects
			}
			if _, err := ValidateFetchURL(req.URL.String(), allowedHosts); err != nil {
				return err
			}
			return nil
		},
	}
}

func parseGitHubOwnerRepo(u *url.URL) (owner, repo string, ok bool) {
	host := strings.ToLower(u.Hostname())
	if host != "github.com" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return "", "", false
	}
	owner = parts[0]
	repo = strings.TrimSuffix(parts[1], ".git")
	if owner == "" || repo == "" {
		return "", "", false
	}
	return owner, repo, true
}

func buildTarballURL(u *url.URL, commitSHA string) (string, error) {
	if owner, repo, ok := parseGitHubOwnerRepo(u); ok {
		return fmt.Sprintf("https://api.github.com/repos/%s/%s/tarball/%s",
			url.PathEscape(owner), url.PathEscape(repo), commitSHA), nil
	}
	if strings.EqualFold(u.Hostname(), "gitlab.com") {
		repoPath := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
		parts := strings.Split(repoPath, "/")
		if len(parts) < 2 {
			return "", fmt.Errorf("%w: invalid gitlab repository path", ErrInvalidRepoURL)
		}
		repoName := parts[len(parts)-1]
		return fmt.Sprintf("https://gitlab.com/%s/-/archive/%s/%s-%s.tar.gz",
			repoPath, commitSHA, url.PathEscape(repoName), commitSHA), nil
	}
	return "", fmt.Errorf("%w: unsupported archive host %s", ErrInvalidRepoURL, u.Hostname())
}

// ResolveCommitSHA resolves a branch or tag ref to a full lowercase 40-char commit SHA.
// If etag is supplied and the remote responds 304 Not Modified, NotModified is true.
func ResolveCommitSHA(ctx context.Context, rawRepoURL, ref, etag string, opts FetchOptions) (ResolveResult, error) {
	allowedHosts := effectiveAllowedHosts(opts)
	u, err := ValidateRepoURL(rawRepoURL, allowedHosts)
	if err != nil {
		return ResolveResult{}, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ResolveResult{}, fmt.Errorf("ref is required")
	}
	if CommitSHAPattern.MatchString(strings.ToLower(ref)) {
		return ResolveResult{CommitSHA: strings.ToLower(ref)}, nil
	}

	owner, repo, ok := parseGitHubOwnerRepo(u)
	if !ok {
		return ResolveResult{}, fmt.Errorf("automatic ref resolution currently supports github.com repositories; supply an explicit 40-char commitSha")
	}

	token := strings.TrimSpace(opts.GitHubToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	}

	candidates := refCandidates(ref)
	client := newPinnedHTTPClient(opts, allowedHosts)

	var lastErr error
	for _, candidate := range candidates {
		apiURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/git/ref/%s",
			url.PathEscape(owner), url.PathEscape(repo), candidate)
		if _, err := ValidateFetchURL(apiURL, allowedHosts); err != nil {
			return ResolveResult{}, err
		}
		res, status, err := fetchGitHubRef(ctx, client, apiURL, token, etag)
		if err != nil {
			lastErr = err
			continue
		}
		if status == http.StatusNotFound {
			lastErr = fmt.Errorf("ref %q not found", ref)
			continue
		}
		if res.NotModified {
			return ResolveResult{ETag: res.ETag, NotModified: true}, nil
		}
		if res.ObjectType == "tag" && res.ObjectURL != "" {
			if _, err := ValidateFetchURL(res.ObjectURL, allowedHosts); err != nil {
				return ResolveResult{}, err
			}
			derefSHA, err := dereferenceGitHubTag(ctx, client, res.ObjectURL, token)
			if err != nil {
				return ResolveResult{}, err
			}
			return ResolveResult{CommitSHA: derefSHA, ETag: res.ETag}, nil
		}
		if !CommitSHAPattern.MatchString(res.CommitSHA) {
			return ResolveResult{}, fmt.Errorf("%w: resolved SHA %q is invalid", ErrInvalidCommitSHA, res.CommitSHA)
		}
		return ResolveResult{CommitSHA: res.CommitSHA, ETag: res.ETag}, nil
	}
	if lastErr != nil {
		return ResolveResult{}, lastErr
	}
	return ResolveResult{}, fmt.Errorf("ref %q not found", ref)
}

func refCandidates(ref string) []string {
	switch {
	case strings.HasPrefix(ref, "refs/heads/"):
		return []string{"heads/" + escapeRefPath(strings.TrimPrefix(ref, "refs/heads/"))}
	case strings.HasPrefix(ref, "refs/tags/"):
		return []string{"tags/" + escapeRefPath(strings.TrimPrefix(ref, "refs/tags/"))}
	case strings.HasPrefix(ref, "heads/"):
		return []string{"heads/" + escapeRefPath(strings.TrimPrefix(ref, "heads/"))}
	case strings.HasPrefix(ref, "tags/"):
		return []string{"tags/" + escapeRefPath(strings.TrimPrefix(ref, "tags/"))}
	default:
		esc := escapeRefPath(ref)
		return []string{"heads/" + esc, "tags/" + esc}
	}
}

func escapeRefPath(ref string) string {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

type githubRefResult struct {
	CommitSHA   string
	ObjectType  string
	ObjectURL   string
	ETag        string
	NotModified bool
}

func fetchGitHubRef(ctx context.Context, client *http.Client, apiURL, token, etag string) (githubRefResult, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return githubRefResult{}, 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "buddy-sandboxes-plugin-importer")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return githubRefResult{}, 0, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return githubRefResult{ETag: resp.Header.Get("ETag"), NotModified: true}, resp.StatusCode, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return githubRefResult{}, resp.StatusCode, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return githubRefResult{}, resp.StatusCode, fmt.Errorf("resolve ref failed with status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxRefResponseBytes+1))
	if err != nil {
		return githubRefResult{}, resp.StatusCode, fmt.Errorf("read ref response: %w", err)
	}
	if len(body) > MaxRefResponseBytes {
		return githubRefResult{}, resp.StatusCode, fmt.Errorf("ref response exceeds %d bytes", MaxRefResponseBytes)
	}
	var payload struct {
		Object struct {
			SHA  string `json:"sha"`
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"object"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return githubRefResult{}, resp.StatusCode, fmt.Errorf("decode ref response: %w", err)
	}
	return githubRefResult{
		CommitSHA:  strings.ToLower(strings.TrimSpace(payload.Object.SHA)),
		ObjectType: strings.ToLower(strings.TrimSpace(payload.Object.Type)),
		ObjectURL:  strings.TrimSpace(payload.Object.URL),
		ETag:       resp.Header.Get("ETag"),
	}, resp.StatusCode, nil
}

func dereferenceGitHubTag(ctx context.Context, client *http.Client, tagURL, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tagURL, nil)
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
		return "", fmt.Errorf("dereference tag failed with status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxRefResponseBytes+1))
	if err != nil {
		return "", fmt.Errorf("read tag response: %w", err)
	}
	if int64(len(body)) > MaxRefResponseBytes {
		return "", fmt.Errorf("tag response exceeds %d bytes", MaxRefResponseBytes)
	}
	var payload struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("decode tag response: %w", err)
	}
	sha := strings.ToLower(strings.TrimSpace(payload.Object.SHA))
	if !CommitSHAPattern.MatchString(sha) {
		return "", fmt.Errorf("%w: dereferenced tag SHA %q is invalid", ErrInvalidCommitSHA, sha)
	}
	return sha, nil
}

// FetchArchive downloads the tarball strictly by its full 40-char commitSHA.
// The caller is responsible for closing the returned ReadCloser.
func FetchArchive(ctx context.Context, rawRepoURL, commitSHA string, opts FetchOptions) (io.ReadCloser, error) {
	allowedHosts := effectiveAllowedHosts(opts)
	client := newPinnedHTTPClient(opts, allowedHosts)
	return fetchArchiveWithClient(ctx, client, rawRepoURL, commitSHA, opts)
}

func fetchArchiveWithClient(ctx context.Context, client *http.Client, rawRepoURL, commitSHA string, opts FetchOptions) (io.ReadCloser, error) {
	allowedHosts := effectiveAllowedHosts(opts)
	u, err := ValidateRepoURL(rawRepoURL, allowedHosts)
	if err != nil {
		return nil, err
	}
	sha := strings.ToLower(strings.TrimSpace(commitSHA))
	if !CommitSHAPattern.MatchString(sha) {
		return nil, ErrInvalidCommitSHA
	}
	tarballURL, err := buildTarballURL(u, sha)
	if err != nil {
		return nil, err
	}
	if _, err := ValidateFetchURL(tarballURL, allowedHosts); err != nil {
		return nil, err
	}
	token := strings.TrimSpace(opts.GitHubToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = MaxDownloadCompressedBytes
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tarballURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "buddy-sandboxes-plugin-importer")
	if token != "" && strings.EqualFold(u.Hostname(), "github.com") {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("download archive failed with status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		_ = resp.Body.Close()
		return nil, ErrArchiveTooLarge
	}
	return &limitedReadCloser{
		r:        io.LimitReader(resp.Body, maxBytes+1),
		closer:   resp.Body,
		maxBytes: maxBytes,
	}, nil
}

type limitedReadCloser struct {
	r        io.Reader
	closer   io.Closer
	maxBytes int64
	read     int64
}

func (l *limitedReadCloser) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.read += int64(n)
	if l.read > l.maxBytes {
		return n, ErrArchiveTooLarge
	}
	return n, err
}

func (l *limitedReadCloser) Close() error {
	return l.closer.Close()
}
