package agents

import (
	"strings"
	"testing"
)

const validDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestValidateCustomImage(t *testing.T) {
	allowlist := []string{"ghcr.io/buddy-org", "gcr.io"}

	valid := []string{
		"ghcr.io/buddy-org/agent@" + validDigest,
		"ghcr.io/buddy-org/sub/agent:v1.2.3@" + validDigest,
		"gcr.io/my-proj/runner@" + validDigest,
	}
	for _, img := range valid {
		if err := ValidateCustomImage(img, allowlist); err != nil {
			t.Errorf("ValidateCustomImage(%q) unexpected error: %v", img, err)
		}
	}

	invalid := []struct {
		name      string
		image     string
		allowlist []string
	}{
		{"empty allowlist", "ghcr.io/buddy-org/agent@" + validDigest, nil},
		{"empty image", "", allowlist},
		{"leading space", " ghcr.io/buddy-org/agent@" + validDigest, allowlist},
		{"missing digest", "ghcr.io/buddy-org/agent:v1", allowlist},
		{"uppercase digest", "ghcr.io/buddy-org/agent@sha256:" + strings.Repeat("A", 64), allowlist},
		{"short digest", "ghcr.io/buddy-org/agent@sha256:abcd", allowlist},
		{"no registry host", "buddy-org/agent@" + validDigest, allowlist},
		{"uppercase host", "GHCR.IO/buddy-org/agent@" + validDigest, allowlist},
		{"non-ascii lookalike", "ghcr.io/buddy-org/аgent@" + validDigest, allowlist},
		{"unlisted registry", "docker.io/library/ubuntu@" + validDigest, allowlist},
		{"unlisted org prefix", "ghcr.io/other-org/agent@" + validDigest, allowlist},
		{"path traversal", "ghcr.io/buddy-org/../evil/agent@" + validDigest, allowlist},
		{"extra at sign", "ghcr.io/buddy-org/agent@" + validDigest + "@extra", allowlist},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateCustomImage(tc.image, tc.allowlist); err == nil {
				t.Fatalf("ValidateCustomImage(%q) = nil, want error", tc.image)
			}
		})
	}
}

func TestValidateEntrypoint(t *testing.T) {
	valid := []string{
		"/etc/buddy/agent/run.sh",
		"/usr/local/bin/my-agent",
	}
	for _, ep := range valid {
		if err := ValidateEntrypoint(ep); err != nil {
			t.Errorf("ValidateEntrypoint(%q) unexpected error: %v", ep, err)
		}
	}

	invalid := []string{
		"",
		"/",
		"relative/run.sh",
		"/etc/buddy/agent/run.sh ",
		"/etc/buddy/../run.sh",
		"/etc/buddy//run.sh",
		"/etc/buddy/run.sh;rm -rf /",
		"/etc/buddy/run.sh|cat",
		"/etc/buddy/run\n.sh",
	}
	for _, ep := range invalid {
		if err := ValidateEntrypoint(ep); err == nil {
			t.Errorf("ValidateEntrypoint(%q) = nil, want error", ep)
		}
	}
}

func TestValidateName(t *testing.T) {
	for _, name := range []string{"my-harness", "a1", "custom-agent-v2"} {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) unexpected error: %v", name, err)
		}
	}
	for _, name := range []string{"", "a", "-bad", "bad-", "BadName", "bad_name", strings.Repeat("a", 64)} {
		if err := ValidateName(name); err == nil {
			t.Errorf("ValidateName(%q) = nil, want error", name)
		}
	}
}

func TestValidateNamespaces(t *testing.T) {
	if err := ValidateNamespaces(nil); err != nil {
		t.Fatalf("ValidateNamespaces(nil) unexpected error: %v", err)
	}
	if err := ValidateNamespaces([]string{"default", "team-a"}); err != nil {
		t.Fatalf("ValidateNamespaces valid unexpected error: %v", err)
	}
	for _, bad := range [][]string{
		{""},
		{"*"},
		{"Team-A"},
		{"ns-1", "ns-1"},
	} {
		if err := ValidateNamespaces(bad); err == nil {
			t.Errorf("ValidateNamespaces(%v) = nil, want error", bad)
		}
	}
}
