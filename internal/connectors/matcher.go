package connectors

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const (
	connectorPathPrefix = "/c/"
	mcpPathPrefix       = "/mcp/"
)

// DefaultPolicyEvaluator evaluates connector and binding rules with AND semantics.
type DefaultPolicyEvaluator struct{}

// Evaluate returns true only when both connectorRules and bindingRules allow the method and path.
func (DefaultPolicyEvaluator) Evaluate(connectorRules, bindingRules []Rule, method, path string) bool {
	return EvaluateRules(connectorRules, method, path) && EvaluateRules(bindingRules, method, path)
}

// EvaluateRules evaluates a rule set against a method and path (excluding query).
// Default-deny: explicit deny wins over allow, and unmatched requests are denied.
func EvaluateRules(rules []Rule, method, path string) bool {
	allowed := false
	for _, rule := range rules {
		if !MatchRule(rule, method, path) {
			continue
		}
		if rule.Effect == EffectDeny {
			return false
		}
		if rule.Effect == EffectAllow {
			allowed = true
		}
	}
	return allowed
}

// MatchRule reports whether a single rule matches the HTTP method and path.
func MatchRule(rule Rule, method, path string) bool {
	if !methodMatches(rule.Methods, method) {
		return false
	}
	return MatchPathPattern(rule.PathPattern, path)
}

func methodMatches(allowed []string, method string) bool {
	upper := strings.ToUpper(method)
	for _, m := range allowed {
		candidate := strings.ToUpper(m)
		if candidate == "*" || candidate == upper {
			return true
		}
	}
	return false
}

// MatchPathPattern matches a case-sensitive anchored segment-glob pattern against a path.
// "*" matches a single segment; "**" matches zero or more remaining segments.
func MatchPathPattern(pattern, path string) bool {
	if !strings.HasPrefix(pattern, "/") || !strings.HasPrefix(path, "/") {
		return false
	}
	patSegs := splitPathSegments(pattern)
	pathSegs := splitPathSegments(path)
	return matchSegments(patSegs, pathSegs)
}

func splitPathSegments(p string) []string {
	trimmed := strings.TrimPrefix(p, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func matchSegments(pat, path []string) bool {
	if len(pat) == 0 {
		return len(path) == 0
	}
	if pat[0] == "**" {
		if matchSegments(pat[1:], path) {
			return true
		}
		if len(path) > 0 {
			return matchSegments(pat, path[1:])
		}
		return false
	}
	if len(path) == 0 {
		return false
	}
	if pat[0] == "*" {
		if path[0] == "" {
			return false
		}
		return matchSegments(pat[1:], path[1:])
	}
	if pat[0] != path[0] {
		return false
	}
	return matchSegments(pat[1:], path[1:])
}

// ParseConnectorRequestPath strictly validates a /c/<slug>/<upstream-path> request
// and returns the connector slug and canonical upstream path (preserving trailing slash).
func ParseConnectorRequestPath(r *http.Request) (string, string, error) {
	if r == nil || r.URL == nil {
		return "", "", fmt.Errorf("%w: missing request URL", ErrInvalidPath)
	}
	if r.URL.RawPath != "" {
		return "", "", fmt.Errorf("%w: encoded path is forbidden", ErrInvalidPath)
	}
	if r.URL.Fragment != "" || r.URL.RawFragment != "" {
		return "", "", fmt.Errorf("%w: fragment is forbidden", ErrInvalidPath)
	}
	if r.RequestURI != "" {
		rawURI := r.RequestURI
		if strings.Contains(rawURI, "#") {
			return "", "", fmt.Errorf("%w: fragment is forbidden", ErrInvalidPath)
		}
		rawPathPart := rawURI
		if idx := strings.IndexByte(rawURI, '?'); idx >= 0 {
			rawPathPart = rawURI[:idx]
		}
		if err := validateRawRequestPath(rawPathPart); err != nil {
			return "", "", err
		}
	}
	if err := validateCleanPathString(r.URL.Path); err != nil {
		return "", "", err
	}
	if !strings.HasPrefix(r.URL.Path, connectorPathPrefix) {
		return "", "", fmt.Errorf("%w: path must start with %s", ErrInvalidPath, connectorPathPrefix)
	}
	rest := strings.TrimPrefix(r.URL.Path, connectorPathPrefix)
	if rest == "" {
		return "", "", fmt.Errorf("%w: missing connector slug", ErrInvalidPath)
	}
	var slug, upstreamPath string
	if idx := strings.IndexByte(rest, '/'); idx >= 0 {
		slug = rest[:idx]
		upstreamPath = rest[idx:]
	} else {
		slug = rest
		upstreamPath = "/"
	}
	if err := ValidateSlug(slug); err != nil {
		return "", "", fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	return slug, upstreamPath, nil
}

// ParseMCPRequestPath strictly validates a /mcp/<slug> request and returns the slug.
// No trailing slash or extra path segments are permitted.
func ParseMCPRequestPath(r *http.Request) (string, error) {
	if r == nil || r.URL == nil {
		return "", fmt.Errorf("%w: missing request URL", ErrInvalidPath)
	}
	if r.URL.RawPath != "" {
		return "", fmt.Errorf("%w: encoded path is forbidden", ErrInvalidPath)
	}
	if r.URL.Fragment != "" || r.URL.RawFragment != "" {
		return "", fmt.Errorf("%w: fragment is forbidden", ErrInvalidPath)
	}
	if r.RequestURI != "" {
		rawURI := r.RequestURI
		if strings.Contains(rawURI, "#") {
			return "", fmt.Errorf("%w: fragment is forbidden", ErrInvalidPath)
		}
		rawPathPart := rawURI
		if idx := strings.IndexByte(rawURI, '?'); idx >= 0 {
			rawPathPart = rawURI[:idx]
		}
		if err := validateRawRequestPath(rawPathPart); err != nil {
			return "", err
		}
	}
	if err := validateCleanPathString(r.URL.Path); err != nil {
		return "", err
	}
	if !strings.HasPrefix(r.URL.Path, mcpPathPrefix) {
		return "", fmt.Errorf("%w: path must start with %s", ErrInvalidPath, mcpPathPrefix)
	}
	slug := strings.TrimPrefix(r.URL.Path, mcpPathPrefix)
	if slug == "" || strings.ContainsRune(slug, '/') {
		return "", fmt.Errorf("%w: invalid mcp path", ErrInvalidPath)
	}
	if err := ValidateSlug(slug); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}
	return slug, nil
}

// EvaluateToolPolicy returns true only when both connector and binding tool rules permit toolName.
func EvaluateToolPolicy(connectorRules, bindingRules []ToolRule, toolName string) bool {
	return EvaluateToolRules(connectorRules, toolName) && EvaluateToolRules(bindingRules, toolName)
}

// EvaluateToolRules evaluates a single tool rule set against toolName.
// Default-deny: explicit deny wins over allow, and unmatched tools are denied.
func EvaluateToolRules(rules []ToolRule, toolName string) bool {
	if toolName == "" {
		return false
	}
	allowed := false
	for _, rule := range rules {
		if !matchToolRuleName(rule.Name, toolName) {
			continue
		}
		if rule.Effect == EffectDeny {
			return false
		}
		if rule.Effect == EffectAllow {
			allowed = true
		}
	}
	return allowed
}

func matchToolRuleName(pattern, name string) bool {
	if pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(name, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == name
}

func validateRawRequestPath(rawPath string) error {
	if err := validateCleanPathString(rawPath); err != nil {
		return err
	}
	lower := strings.ToLower(rawPath)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return fmt.Errorf("%w: encoded slash is forbidden", ErrInvalidPath)
	}
	return nil
}

func validateCleanPathString(p string) error {
	if !strings.HasPrefix(p, "/") {
		return fmt.Errorf("%w: path must start with /", ErrInvalidPath)
	}
	for i := 0; i < len(p); i++ {
		b := p[i]
		if b < 0x20 || b == 0x7f {
			return fmt.Errorf("%w: control character is forbidden", ErrInvalidPath)
		}
		if b == '\\' {
			return fmt.Errorf("%w: backslash is forbidden", ErrInvalidPath)
		}
		if b == '?' || b == '#' {
			return fmt.Errorf("%w: query or fragment in path is forbidden", ErrInvalidPath)
		}
	}
	if strings.Contains(p, "//") {
		return fmt.Errorf("%w: double slash is forbidden", ErrInvalidPath)
	}
	if containsPathTokenPlaceholder(p) {
		return fmt.Errorf("%w: %s placeholder is forbidden in path", ErrInvalidPath, PathTokenPlaceholder)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return fmt.Errorf("%w: dot segment is forbidden", ErrInvalidPath)
		}
	}
	return nil
}

// JoinUpstreamURL joins a validated upstream base URL with the request suffix
// (preserving trailing slash) and forwards the raw query string verbatim.
func JoinUpstreamURL(upstream *url.URL, suffix, rawQuery string) string {
	trimmedSuffix := strings.TrimPrefix(suffix, "/")
	joinedPath := strings.TrimRight(upstream.Path, "/") + "/" + trimmedSuffix
	target := url.URL{
		Scheme:   upstream.Scheme,
		Host:     upstream.Host,
		Path:     joinedPath,
		RawQuery: rawQuery,
	}
	return target.String()
}

// JoinUpstreamURLWithPathToken joins a validated upstream base URL containing a single
// {token} placeholder with the request suffix, substituting url.PathEscape(tokenValue)
// strictly on the returned URL without double-escaping.
func JoinUpstreamURLWithPathToken(upstream *url.URL, suffix, rawQuery, tokenValue string) string {
	trimmedSuffix := strings.TrimPrefix(suffix, "/")
	escapedBase := strings.TrimRight(upstream.EscapedPath(), "/") + "/" + (&url.URL{Path: trimmedSuffix}).EscapedPath()
	escapedToken := url.PathEscape(tokenValue)
	escapedPath := strings.Replace(escapedBase, "%7Btoken%7D", escapedToken, 1)
	if escapedPath == escapedBase {
		escapedPath = strings.Replace(escapedBase, PathTokenPlaceholder, escapedToken, 1)
	}
	var b strings.Builder
	b.WriteString(upstream.Scheme)
	b.WriteString("://")
	b.WriteString(upstream.Host)
	b.WriteString(escapedPath)
	if rawQuery != "" {
		b.WriteByte('?')
		b.WriteString(rawQuery)
	}
	return b.String()
}
