package agents

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type stubDigestResolver struct {
	digests map[string]string
	err     error
}

func (s stubDigestResolver) ResolveDigest(_ context.Context, imageRef string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	if d, ok := s.digests[imageRef]; ok {
		return d, nil
	}
	return "", errors.New("not found")
}

func TestRequirePinnedDigestsEnabled(t *testing.T) {
	t.Setenv(envRequirePinnedDigests, "")
	if !RequirePinnedDigestsEnabled() {
		t.Fatal("expected RequirePinnedDigestsEnabled to default to true")
	}

	t.Setenv(envRequirePinnedDigests, "false")
	if RequirePinnedDigestsEnabled() {
		t.Fatal("expected RequirePinnedDigestsEnabled to be false when set to false")
	}

	t.Setenv(envRequirePinnedDigests, "0")
	if RequirePinnedDigestsEnabled() {
		t.Fatal("expected RequirePinnedDigestsEnabled to be false when set to 0")
	}

	t.Setenv(envRequirePinnedDigests, "true")
	if !RequirePinnedDigestsEnabled() {
		t.Fatal("expected RequirePinnedDigestsEnabled to be true when set to true")
	}
}

func TestHasPinnedDigestAndValidatePinnedImage(t *testing.T) {
	const pinned = "ghcr.io/hoangndst/buddy-sandboxes-codex@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if !HasPinnedDigest(pinned) {
		t.Fatalf("expected %q to be recognized as pinned", pinned)
	}
	if HasPinnedDigest("ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0") {
		t.Fatal("expected tagged image without digest not to be considered pinned")
	}
	if HasPinnedDigest("buddy-sandboxes-codex:local") {
		t.Fatal("expected :local image not to be considered pinned")
	}

	if err := ValidatePinnedImage(pinned, true); err != nil {
		t.Fatalf("expected pinned image to pass validation, got: %v", err)
	}
	if err := ValidatePinnedImage("buddy-sandboxes-codex:local", true); err == nil {
		t.Fatal("expected :local image to fail validation when pinning is required")
	}
	if err := ValidatePinnedImage("buddy-sandboxes-codex:local", false); err != nil {
		t.Fatalf("expected :local image to pass when pinning is disabled, got: %v", err)
	}
}

func TestResolveAndPinImage(t *testing.T) {
	const digest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	resolver := stubDigestResolver{
		digests: map[string]string{
			"ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0": digest,
		},
	}

	got, err := ResolveAndPinImage(context.Background(), resolver, "ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0")
	if err != nil {
		t.Fatalf("ResolveAndPinImage failed: %v", err)
	}
	want := "ghcr.io/hoangndst/buddy-sandboxes-codex@" + digest
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Already pinned image is returned unchanged without querying resolver.
	gotPinned, err := ResolveAndPinImage(context.Background(), stubDigestResolver{err: errors.New("should not be called")}, want)
	if err != nil {
		t.Fatalf("expected already-pinned image to pass without lookup, got: %v", err)
	}
	if gotPinned != want {
		t.Fatalf("got %q, want %q", gotPinned, want)
	}

	// Local dev image is preserved without querying resolver.
	gotLocal, err := ResolveAndPinImage(context.Background(), stubDigestResolver{err: errors.New("should not be called")}, "buddy-sandboxes-codex:local")
	if err != nil {
		t.Fatalf("expected :local image to pass without lookup, got: %v", err)
	}
	if gotLocal != "buddy-sandboxes-codex:local" {
		t.Fatalf("got %q, want buddy-sandboxes-codex:local", gotLocal)
	}

	// Invalid digest from resolver is rejected.
	badResolver := stubDigestResolver{
		digests: map[string]string{
			"ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0": "sha256:not-hex",
		},
	}
	if _, err := ResolveAndPinImage(context.Background(), badResolver, "ghcr.io/hoangndst/buddy-sandboxes-codex:0.173.0"); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("expected invalid digest error, got: %v", err)
	}

	// Docker Hub references normalize index.docker.io back to docker.io and match docker.io allowlist entries.
	dockerHubResolver := stubDigestResolver{
		digests: map[string]string{
			"index.docker.io/my-org/agent:v1": digest,
		},
	}
	dockerHubPinned, err := ResolveAndPinImage(context.Background(), dockerHubResolver, "docker.io/my-org/agent:v1")
	if err != nil {
		t.Fatalf("ResolveAndPinImage docker.io failed: %v", err)
	}
	wantDockerHub := "docker.io/my-org/agent@" + digest
	if dockerHubPinned != wantDockerHub {
		t.Fatalf("got %q, want %q", dockerHubPinned, wantDockerHub)
	}
	if err := ValidateCustomImage(dockerHubPinned, []string{"docker.io/my-org"}); err != nil {
		t.Fatalf("expected docker.io allowlist to accept %q: %v", dockerHubPinned, err)
	}
	if err := ValidateCustomImage(dockerHubPinned, []string{"index.docker.io/my-org"}); err != nil {
		t.Fatalf("expected index.docker.io allowlist to accept %q: %v", dockerHubPinned, err)
	}
}
