package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCacheDirEnv configures the local disk cache root directory.
	DefaultCacheDirEnv = "BUDDY_PLUGIN_CACHE_DIR"
	// DefaultCacheDir is used when BUDDY_PLUGIN_CACHE_DIR is unset.
	DefaultCacheDir = "/var/cache/buddy-plugins"
	// DefaultFetchFailureBackoff controls how long a digest mismatch is cached in memory
	// to avoid re-fetching the same broken archive on every task turn.
	DefaultFetchFailureBackoff = 5 * time.Minute
)

type fetchFailureEntry struct {
	err       error
	expiresAt time.Time
}

var (
	fetchFailureMu    sync.Mutex
	fetchFailureCache = map[string]fetchFailureEntry{}
	fetchFailureTTL   = DefaultFetchFailureBackoff
	fetchFailureNow   = time.Now
)

// ResetFetchFailureCache clears the in-memory plugin fetch failure backoff cache.
func ResetFetchFailureCache() {
	fetchFailureMu.Lock()
	defer fetchFailureMu.Unlock()
	clear(fetchFailureCache)
}

func getRecentFetchFailure(key string) error {
	fetchFailureMu.Lock()
	defer fetchFailureMu.Unlock()
	entry, ok := fetchFailureCache[key]
	if !ok {
		return nil
	}
	if !fetchFailureNow().Before(entry.expiresAt) {
		delete(fetchFailureCache, key)
		return nil
	}
	return entry.err
}

func recordFetchFailure(key string, err error) {
	if err == nil {
		return
	}
	fetchFailureMu.Lock()
	defer fetchFailureMu.Unlock()
	if fetchFailureTTL <= 0 {
		return
	}
	now := fetchFailureNow()
	for k, entry := range fetchFailureCache {
		if !now.Before(entry.expiresAt) {
			delete(fetchFailureCache, k)
		}
	}
	fetchFailureCache[key] = fetchFailureEntry{
		err:       err,
		expiresAt: now.Add(fetchFailureTTL),
	}
}

func clearFetchFailure(key string) {
	fetchFailureMu.Lock()
	defer fetchFailureMu.Unlock()
	delete(fetchFailureCache, key)
}

var (
	// ErrArchiveTooLarge is returned when an archive exceeds the compressed size limit.
	ErrArchiveTooLarge = errors.New("archive exceeds maximum allowed size")
	// ErrDigestMismatch is returned when a cached archive does not match its recorded SHA-256 digest.
	ErrDigestMismatch = errors.New("archive sha256 digest mismatch")
	// ErrInvalidCacheKey is returned when a cache key contains traversal or invalid characters.
	ErrInvalidCacheKey = errors.New("invalid archive cache key")
)

// ArchiveCache stores immutable plugin archives keyed by repository hash and commit SHA.
// Implementations can be backed by local disk today or object storage (S3/GCS/OCI) later.
type ArchiveCache interface {
	// Get returns a reader for the cached archive or os.ErrNotExist.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Put atomically stores the archive bytes and returns its lowercase hex SHA-256 digest.
	Put(ctx context.Context, key string, r io.Reader, maxBytes int64) (sha256Hex string, err error)
}

// ArchiveKey returns the canonical cache key for a repository URL and 40-char commit SHA.
func ArchiveKey(repoURL, commitSHA string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(strings.TrimSuffix(repoURL, ".git"))))
	repoHash := hex.EncodeToString(sum[:16])
	return repoHash + "/" + strings.ToLower(strings.TrimSpace(commitSHA)) + ".tar.gz"
}

// ArchiveKeyWithSubpath returns the canonical cache key for a repository URL, 40-char commit SHA,
// and optional plugin subpath. When normalized subpath is empty, it returns ArchiveKey.
func ArchiveKeyWithSubpath(repoURL, commitSHA, subpath string) string {
	sub, err := ValidateSubpath(subpath)
	if err != nil {
		sub = strings.TrimSpace(subpath)
	}
	if sub == "" {
		return ArchiveKey(repoURL, commitSHA)
	}
	repoSum := sha256.Sum256([]byte(strings.TrimSpace(strings.TrimSuffix(repoURL, ".git"))))
	subSum := sha256.Sum256([]byte(sub))
	return hex.EncodeToString(repoSum[:16]) + "/" + strings.ToLower(strings.TrimSpace(commitSHA)) + "-" + hex.EncodeToString(subSum[:8]) + ".tar.gz"
}

// DiskCache stores plugin archives on the local filesystem using atomic temp-file renames.
type DiskCache struct {
	root string
}

// NewDiskCache creates a DiskCache rooted at dir. If dir is empty, DefaultCacheDir is used.
func NewDiskCache(dir string) (*DiskCache, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = strings.TrimSpace(os.Getenv(DefaultCacheDirEnv))
	}
	if dir == "" {
		dir = DefaultCacheDir
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve plugin cache dir: %w", err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("create plugin cache dir: %w", err)
	}
	return &DiskCache{root: abs}, nil
}

// Root returns the absolute cache directory path.
func (c *DiskCache) Root() string {
	return c.root
}

func (c *DiskCache) resolvePath(key string) (string, error) {
	clean := strings.TrimSpace(key)
	if clean == "" || strings.HasPrefix(clean, "/") || strings.ContainsAny(clean, "\\\x00") {
		return "", ErrInvalidCacheKey
	}
	parts := strings.Split(clean, "/")
	for _, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", ErrInvalidCacheKey
		}
	}
	full := filepath.Join(c.root, filepath.FromSlash(clean))
	rel, err := filepath.Rel(c.root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ErrInvalidCacheKey
	}
	return full, nil
}

// Get opens the cached archive for reading, returning os.ErrNotExist if absent.
func (c *DiskCache) Get(_ context.Context, key string) (io.ReadCloser, error) {
	full, err := c.resolvePath(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Put writes r atomically into the cache up to maxBytes and returns the lowercase hex SHA-256.
func (c *DiskCache) Put(_ context.Context, key string, r io.Reader, maxBytes int64) (string, error) {
	if maxBytes <= 0 {
		maxBytes = MaxCompressedBytes
	}
	full, err := c.resolvePath(key)
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("create cache subdirectory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".plugin-archive-*")
	if err != nil {
		return "", fmt.Errorf("create temp archive file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	limited := io.LimitReader(r, maxBytes+1)
	written, err := io.Copy(io.MultiWriter(tmp, hasher), limited)
	if err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write archive to cache: %w", err)
	}
	if written > maxBytes {
		_ = tmp.Close()
		return "", ErrArchiveTooLarge
	}
	if err := tmp.Chmod(0o640); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("chmod temp archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temp archive: %w", err)
	}
	if err := os.Rename(tmpPath, full); err != nil {
		return "", fmt.Errorf("commit archive to cache: %w", err)
	}
	cleanup = false
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// VerifyAndReadArchive loads key from cache, enforces maxBytes, and verifies its SHA-256 digest
// when expectedSHA256 is non-empty.
func VerifyAndReadArchive(ctx context.Context, cache ArchiveCache, key, expectedSHA256 string, maxBytes int64) ([]byte, error) {
	if cache == nil {
		return nil, os.ErrNotExist
	}
	if maxBytes <= 0 {
		maxBytes = MaxCompressedBytes
	}
	rc, err := cache.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read cached archive: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrArchiveTooLarge
	}
	if expected := strings.ToLower(strings.TrimSpace(expectedSHA256)); expected != "" {
		sum := sha256.Sum256(data)
		actual := hex.EncodeToString(sum[:])
		if !bytes.Equal([]byte(actual), []byte(expected)) {
			return nil, fmt.Errorf("%w: expected %s, got %s", ErrDigestMismatch, expected, actual)
		}
	}
	return data, nil
}

// ReadOrFetchVerifiedArchive reads a pinned plugin archive from cache, and on os.ErrNotExist
// re-fetches the exact commitSHA, verifies its SHA-256 digest when expectedSHA256 is non-empty,
// and repopulates cache best-effort.
func ReadOrFetchVerifiedArchive(
	ctx context.Context,
	cache ArchiveCache,
	repoURL, commitSHA, expectedSHA256 string,
	maxBytes int64,
	fetchOpts FetchOptions,
) ([]byte, error) {
	return ReadOrFetchVerifiedArchiveWithSubpath(ctx, cache, repoURL, commitSHA, "", expectedSHA256, maxBytes, fetchOpts)
}

// ReadOrFetchVerifiedArchiveWithSubpath reads a pinned subpath-scoped plugin archive from cache,
// and on os.ErrNotExist re-fetches the exact commitSHA filtered by subpath, verifies its SHA-256
// digest when expectedSHA256 is non-empty, and repopulates cache best-effort.
func ReadOrFetchVerifiedArchiveWithSubpath(
	ctx context.Context,
	cache ArchiveCache,
	repoURL, commitSHA, subpath, expectedSHA256 string,
	maxBytes int64,
	fetchOpts FetchOptions,
) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = MaxCompressedBytes
	}
	key := ArchiveKeyWithSubpath(repoURL, commitSHA, subpath)
	data, err := VerifyAndReadArchive(ctx, cache, key, expectedSHA256, maxBytes)
	if err == nil {
		return data, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	expected := strings.ToLower(strings.TrimSpace(expectedSHA256))
	failureKey := key + "|" + expected
	if recentErr := getRecentFetchFailure(failureKey); recentErr != nil {
		return nil, recentErr
	}

	fetched, fetchErr := FetchAndRepackPluginArchiveWithSubpath(ctx, repoURL, commitSHA, subpath, fetchOpts)
	if fetchErr != nil {
		return nil, fetchErr
	}
	if int64(len(fetched)) > maxBytes {
		return nil, ErrArchiveTooLarge
	}
	if expected != "" {
		sum := sha256.Sum256(fetched)
		actual := hex.EncodeToString(sum[:])
		if !bytes.Equal([]byte(actual), []byte(expected)) {
			mismatchErr := fmt.Errorf("%w: expected %s, got %s", ErrDigestMismatch, expected, actual)
			recordFetchFailure(failureKey, mismatchErr)
			return nil, mismatchErr
		}
	}
	clearFetchFailure(failureKey)
	if cache != nil {
		_, _ = cache.Put(ctx, key, bytes.NewReader(fetched), maxBytes)
	}
	return fetched, nil
}
