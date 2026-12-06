package agents

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

var (
	nameLabelPattern   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	hostLabelPattern   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
	repoSegmentPattern = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)
	imageTagPattern    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	sha256HexPattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const forbiddenEntrypointChars = ";&|$`()<>\\'\"*?[]{}~!"

// ValidateCustomImage validates a digest-pinned custom harness image against a strict registry allowlist.
func ValidateCustomImage(image string, allowlist []string) error {
	return validateCustomImageRef(image, allowlist, true)
}

// ValidateCustomImageAllowlist validates image syntax and registry allowlist before digest resolution.
func ValidateCustomImageAllowlist(image string, allowlist []string) error {
	return validateCustomImageRef(image, allowlist, false)
}

func validateCustomImageRef(image string, allowlist []string, requireDigest bool) error {
	if len(allowlist) == 0 {
		return errors.New("custom harness registry allowlist is required")
	}
	if image == "" {
		return errors.New("image is required")
	}
	if !isPrintableASCII(image) {
		return errors.New("image must contain only printable ASCII characters without whitespace")
	}

	namePart := image
	if strings.ContainsRune(image, '@') {
		parts := strings.Split(image, "@")
		if len(parts) != 2 {
			return errors.New("image must include a single @sha256 digest")
		}
		namePart = parts[0]
		digestPart := parts[1]
		if !strings.HasPrefix(digestPart, "sha256:") || !sha256HexPattern.MatchString(strings.TrimPrefix(digestPart, "sha256:")) {
			return errors.New("image digest must be a lowercase sha256:<64-hex> digest")
		}
	} else if requireDigest {
		return errors.New("image must include a single @sha256 digest")
	}

	slashIdx := strings.IndexByte(namePart, '/')
	if slashIdx <= 0 || slashIdx == len(namePart)-1 {
		return errors.New("image must include an explicit registry host and repository path")
	}
	host := namePart[:slashIdx]
	repoAndTag := namePart[slashIdx+1:]

	if err := validateRegistryHost(host); err != nil {
		return err
	}

	repo := repoAndTag
	if colonIdx := strings.IndexByte(repoAndTag, ':'); colonIdx >= 0 {
		repo = repoAndTag[:colonIdx]
		tag := repoAndTag[colonIdx+1:]
		if strings.ContainsRune(tag, ':') || !imageTagPattern.MatchString(tag) {
			return fmt.Errorf("invalid image tag %q", tag)
		}
	}

	if err := validateRepoPath(repo); err != nil {
		return err
	}

	fullRepo := host + "/" + repo
	if !matchesRegistryAllowlist(host, fullRepo, allowlist) {
		return fmt.Errorf("image %q is not in allowed registries", image)
	}
	return nil
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func validateRegistryHost(host string) error {
	if host != strings.ToLower(host) {
		return fmt.Errorf("registry host %q must be lowercase", host)
	}
	if strings.ContainsAny(host, "?#\\") || strings.Contains(host, "..") {
		return fmt.Errorf("invalid registry host %q", host)
	}

	hostname := host
	if colonIdx := strings.IndexByte(host, ':'); colonIdx >= 0 {
		hostname = host[:colonIdx]
		portStr := host[colonIdx+1:]
		if portStr == "" || strings.ContainsRune(portStr, ':') {
			return fmt.Errorf("invalid registry port in %q", host)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("invalid registry port in %q", host)
		}
	}

	if hostname == "" || (!strings.ContainsRune(hostname, '.') && hostname != "localhost" && !strings.ContainsRune(host, ':')) {
		return fmt.Errorf("image must specify an explicit registry host, got %q", host)
	}

	for _, label := range strings.Split(hostname, ".") {
		if !hostLabelPattern.MatchString(label) {
			return fmt.Errorf("invalid registry host %q", host)
		}
	}
	return nil
}

func validateRepoPath(repo string) error {
	if repo == "" || strings.HasPrefix(repo, "/") || strings.HasSuffix(repo, "/") || strings.Contains(repo, "//") || strings.Contains(repo, "..") {
		return fmt.Errorf("invalid repository path %q", repo)
	}
	for _, seg := range strings.Split(repo, "/") {
		if !repoSegmentPattern.MatchString(seg) {
			return fmt.Errorf("invalid repository segment %q", seg)
		}
	}
	return nil
}

func normalizeRegistryHost(host string) string {
	if host == "index.docker.io" {
		return "docker.io"
	}
	return host
}

func matchesRegistryAllowlist(host, fullRepo string, allowlist []string) bool {
	normHost := normalizeRegistryHost(host)
	normRepo := normHost + strings.TrimPrefix(fullRepo, host)
	for _, raw := range allowlist {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry == "" {
			continue
		}
		if strings.HasPrefix(entry, "index.docker.io/") || entry == "index.docker.io" {
			entry = "docker.io" + strings.TrimPrefix(entry, "index.docker.io")
		}
		if strings.ContainsRune(entry, '/') {
			if normRepo == entry || strings.HasPrefix(normRepo, entry+"/") {
				return true
			}
			continue
		}
		if normHost == entry {
			return true
		}
	}
	return false
}

// ValidateEntrypoint validates a custom harness container entrypoint path.
func ValidateEntrypoint(entrypoint string) error {
	if entrypoint == "" {
		return errors.New("entrypoint is required")
	}
	if len(entrypoint) > 512 {
		return errors.New("entrypoint exceeds 512 characters")
	}
	if !isPrintableASCII(entrypoint) {
		return errors.New("entrypoint must contain only printable ASCII characters without whitespace")
	}
	if !strings.HasPrefix(entrypoint, "/") || entrypoint == "/" {
		return errors.New("entrypoint must be an absolute executable path")
	}
	if path.Clean(entrypoint) != entrypoint {
		return errors.New("entrypoint must be a clean canonical path")
	}
	if strings.ContainsAny(entrypoint, forbiddenEntrypointChars) {
		return errors.New("entrypoint contains forbidden shell metacharacters")
	}
	return nil
}

// ValidateName validates a custom harness name as a lowercase DNS label (2-63 chars).
func ValidateName(name string) error {
	if len(name) < 2 || len(name) > 63 {
		return errors.New("name must be between 2 and 63 characters")
	}
	if !nameLabelPattern.MatchString(name) {
		return errors.New("name must consist of lowercase alphanumeric characters or '-' and start/end with an alphanumeric character")
	}
	return nil
}

// ValidateNamespaces validates a list of Kubernetes namespace names.
func ValidateNamespaces(namespaces []string) error {
	seen := make(map[string]struct{}, len(namespaces))
	for _, ns := range namespaces {
		if len(ns) < 1 || len(ns) > 63 || !nameLabelPattern.MatchString(ns) {
			return fmt.Errorf("invalid namespace %q", ns)
		}
		if _, dup := seen[ns]; dup {
			return fmt.Errorf("duplicate namespace %q", ns)
		}
		seen[ns] = struct{}{}
	}
	return nil
}
