package agents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

const envRequirePinnedDigests = "BUDDY_REQUIRE_PINNED_DIGESTS"

// ImageDigestResolver resolves an image reference to its immutable sha256 digest.
type ImageDigestResolver interface {
	ResolveDigest(ctx context.Context, imageRef string) (string, error)
}

// RegistryDigestResolver queries OCI registries using go-containerregistry.
type RegistryDigestResolver struct{}

// NewRegistryDigestResolver constructs a RegistryDigestResolver.
func NewRegistryDigestResolver() *RegistryDigestResolver {
	return &RegistryDigestResolver{}
}

// ResolveDigest resolves a tagged or untagged OCI image reference to a sha256:<64-hex> digest.
func (r *RegistryDigestResolver) ResolveDigest(ctx context.Context, imageRef string) (string, error) {
	ref, err := name.ParseReference(imageRef)
	if err != nil {
		return "", fmt.Errorf("parse image reference %q: %w", imageRef, err)
	}
	if digestRef, ok := ref.(name.Digest); ok {
		return digestRef.DigestStr(), nil
	}

	desc, err := remote.Head(ref, remote.WithContext(ctx))
	if err != nil {
		getDesc, getErr := remote.Get(ref, remote.WithContext(ctx))
		if getErr != nil {
			return "", fmt.Errorf("resolve image digest for %q: %w", imageRef, err)
		}
		return getDesc.Digest.String(), nil
	}
	return desc.Digest.String(), nil
}

// RequirePinnedDigestsEnabled reports whether unpinned images must be rejected.
// Defaults to true unless BUDDY_REQUIRE_PINNED_DIGESTS is explicitly set to "false" or "0".
func RequirePinnedDigestsEnabled() bool {
	raw := strings.TrimSpace(os.Getenv(envRequirePinnedDigests))
	if raw == "" {
		return true
	}
	return !strings.EqualFold(raw, "false") && raw != "0"
}

// IsLocalDevImage reports whether image refers to a local development :local build.
func IsLocalDevImage(image string) bool {
	trimmed := strings.TrimSpace(image)
	return strings.HasSuffix(trimmed, ":local") && !strings.ContainsRune(trimmed, '@')
}

// HasPinnedDigest reports whether image carries a valid @sha256:<64-hex> digest.
func HasPinnedDigest(image string) bool {
	trimmed := strings.TrimSpace(image)
	if trimmed == "" || !isPrintableASCII(trimmed) {
		return false
	}
	parts := strings.Split(trimmed, "@")
	if len(parts) != 2 {
		return false
	}
	digestPart := parts[1]
	if !strings.HasPrefix(digestPart, "sha256:") || !sha256HexPattern.MatchString(strings.TrimPrefix(digestPart, "sha256:")) {
		return false
	}
	ref, err := name.ParseReference(trimmed)
	if err != nil {
		return false
	}
	_, ok := ref.(name.Digest)
	return ok
}

// ValidatePinnedImage enforces digest pinning when requirePinned is true.
func ValidatePinnedImage(image string, requirePinned bool) error {
	if !requirePinned {
		return nil
	}
	if HasPinnedDigest(image) {
		return nil
	}
	return fmt.Errorf("image %q must be pinned to an immutable @sha256 digest", image)
}

// ResolveAndPinImage resolves a public image tag to a canonical repo@sha256:<hex> reference.
// Local dev (:local) images and already-pinned references are returned as-is.
func ResolveAndPinImage(ctx context.Context, resolver ImageDigestResolver, image string) (string, error) {
	trimmed := strings.TrimSpace(image)
	if trimmed == "" {
		return "", errors.New("image is required")
	}
	if !isPrintableASCII(trimmed) {
		return "", errors.New("image must contain only printable ASCII characters without whitespace")
	}
	if HasPinnedDigest(trimmed) || IsLocalDevImage(trimmed) {
		return trimmed, nil
	}
	if resolver == nil {
		return "", errors.New("image digest resolver is not configured")
	}

	ref, err := name.ParseReference(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid image reference %q: %w", trimmed, err)
	}

	digest, err := resolver.ResolveDigest(ctx, ref.Name())
	if err != nil {
		return "", err
	}
	digest = strings.TrimSpace(digest)
	if !strings.HasPrefix(digest, "sha256:") || !sha256HexPattern.MatchString(strings.TrimPrefix(digest, "sha256:")) {
		return "", fmt.Errorf("resolved digest %q for %q is not a valid sha256 digest", digest, trimmed)
	}

	repoName := ref.Context().Name()
	if strings.HasPrefix(repoName, "index.docker.io/") {
		repoName = "docker.io/" + strings.TrimPrefix(repoName, "index.docker.io/")
	}
	return fmt.Sprintf("%s@%s", repoName, digest), nil
}
