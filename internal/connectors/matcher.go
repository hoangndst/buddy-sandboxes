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
	gitPathPrefix       = "/git/"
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

const (
	gitServiceUploadPack  = "git-upload-pack"
	gitServiceReceivePack = "git-receive-pack"
)

// GitRequest holds the parsed and validated components of a /git/<slug>/<repo-path> request.
type GitRequest struct {
	Slug        string
	RepoBase    string
	RepoPath    string
	Service     string
	ServicePath string
}

// ParseGitRequestPath strictly validates a Git smart-HTTP request against /git/<slug>/<repo-path>.
// Only the following endpoints are permitted:
//   - GET  /<repo>/info/refs?service=git-upload-pack|git-receive-pack
//   - POST /<repo>/git-upload-pack
//   - POST /<repo>/git-receive-pack
func ParseGitRequestPath(r *http.Request) (GitRequest, error) {
	if r == nil || r.URL == nil {
		return GitRequest{}, fmt.Errorf("%w: missing request URL", ErrInvalidPath)
	}
	if r.URL.RawPath != "" {
		return GitRequest{}, fmt.Errorf("%w: encoded path is forbidden", ErrInvalidPath)
	}
	if r.URL.Fragment != "" || r.URL.RawFragment != "" {
		return GitRequest{}, fmt.Errorf("%w: fragment is forbidden", ErrInvalidPath)
	}
	if r.RequestURI != "" {
		rawURI := r.RequestURI
		if strings.Contains(rawURI, "#") {
			return GitRequest{}, fmt.Errorf("%w: fragment is forbidden", ErrInvalidPath)
		}
		rawPathPart := rawURI
		if idx := strings.IndexByte(rawURI, '?'); idx >= 0 {
			rawPathPart = rawURI[:idx]
		}
		if err := validateRawRequestPath(rawPathPart); err != nil {
			return GitRequest{}, err
		}
	}
	if err := validateCleanPathString(r.URL.Path); err != nil {
		return GitRequest{}, err
	}
	if !strings.HasPrefix(r.URL.Path, gitPathPrefix) {
		return GitRequest{}, fmt.Errorf("%w: path must start with %s", ErrInvalidPath, gitPathPrefix)
	}
	rest := strings.TrimPrefix(r.URL.Path, gitPathPrefix)
	slashIdx := strings.IndexByte(rest, '/')
	if slashIdx <= 0 {
		return GitRequest{}, fmt.Errorf("%w: missing git repository path", ErrInvalidPath)
	}
	slug := rest[:slashIdx]
	repoPath := rest[slashIdx:]
	if err := ValidateSlug(slug); err != nil {
		return GitRequest{}, fmt.Errorf("%w: %v", ErrInvalidPath, err)
	}

	switch r.Method {
	case http.MethodGet:
		const infoRefsSuffix = "/info/refs"
		if !strings.HasSuffix(repoPath, infoRefsSuffix) {
			return GitRequest{}, fmt.Errorf("%w: unsupported git GET endpoint", ErrInvalidPath)
		}
		repoBase := strings.TrimSuffix(repoPath, infoRefsSuffix)
		if len(repoBase) <= 1 {
			return GitRequest{}, fmt.Errorf("%w: missing repository name", ErrInvalidPath)
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return GitRequest{}, fmt.Errorf("%w: invalid query string", ErrInvalidPath)
		}
		services, ok := query["service"]
		if !ok || len(query) != 1 || len(services) != 1 {
			return GitRequest{}, fmt.Errorf("%w: exact service query parameter is required", ErrInvalidPath)
		}
		service := services[0]
		if service != gitServiceUploadPack && service != gitServiceReceivePack {
			return GitRequest{}, fmt.Errorf("%w: unsupported git service %q", ErrInvalidPath, service)
		}
		return GitRequest{
			Slug:        slug,
			RepoBase:    repoBase,
			RepoPath:    repoPath,
			Service:     service,
			ServicePath: repoBase + "/" + service,
		}, nil

	case http.MethodPost:
		if r.URL.RawQuery != "" {
			return GitRequest{}, fmt.Errorf("%w: query string is forbidden on git POST endpoint", ErrInvalidPath)
		}
		for _, service := range []string{gitServiceUploadPack, gitServiceReceivePack} {
			suffix := "/" + service
			if strings.HasSuffix(repoPath, suffix) {
				repoBase := strings.TrimSuffix(repoPath, suffix)
				if len(repoBase) <= 1 {
					return GitRequest{}, fmt.Errorf("%w: missing repository name", ErrInvalidPath)
				}
				return GitRequest{
					Slug:        slug,
					RepoBase:    repoBase,
					RepoPath:    repoPath,
					Service:     service,
					ServicePath: repoPath,
				}, nil
			}
		}
		return GitRequest{}, fmt.Errorf("%w: unsupported git POST endpoint", ErrInvalidPath)

	default:
		return GitRequest{}, fmt.Errorf("%w: unsupported git HTTP method", ErrInvalidPath)
	}
}

// EvaluateToolPolicy returns true only when both connector and binding tool rules explicitly allow toolName.
func EvaluateToolPolicy(connectorRules, bindingRules []ToolRule, toolName string) bool {
	return EvaluateToolPolicyDecision(connectorRules, bindingRules, toolName) == EffectAllow
}

// ToolVisibleInList reports whether a tool should remain visible in tools/list and search_tools.
// Both allow and ask tools stay visible; denied/unmatched tools are hidden.
func ToolVisibleInList(connectorRules, bindingRules []ToolRule, toolName string) bool {
	decision := EvaluateToolPolicyDecision(connectorRules, bindingRules, toolName)
	return decision == EffectAllow || decision == EffectAsk
}

// EvaluateToolPolicyDecision evaluates connector and binding tool rules with precedence deny > ask > allow.
// Unmatched tools default to deny.
func EvaluateToolPolicyDecision(connectorRules, bindingRules []ToolRule, toolName string) string {
	connDecision := EvaluateToolRulesDecision(connectorRules, toolName)
	bindDecision := EvaluateToolRulesDecision(bindingRules, toolName)
	switch {
	case connDecision == EffectDeny || bindDecision == EffectDeny:
		return EffectDeny
	case connDecision == EffectAsk || bindDecision == EffectAsk:
		return EffectAsk
	case connDecision == EffectAllow && bindDecision == EffectAllow:
		return EffectAllow
	default:
		return EffectDeny
	}
}

// EvaluateToolRules evaluates a single tool rule set against toolName and returns true only for allow.
// Default-deny: explicit deny wins over ask and allow, and unmatched tools are denied.
func EvaluateToolRules(rules []ToolRule, toolName string) bool {
	return EvaluateToolRulesDecision(rules, toolName) == EffectAllow
}

// EvaluateToolRulesDecision evaluates a single tool rule set against toolName with precedence deny > ask > allow.
// Unmatched tools default to deny.
func EvaluateToolRulesDecision(rules []ToolRule, toolName string) string {
	if toolName == "" {
		return EffectDeny
	}
	ask := false
	allowed := false
	for _, rule := range rules {
		if !matchToolRuleName(rule.Name, toolName) {
			continue
		}
		switch rule.Effect {
		case EffectDeny:
			return EffectDeny
		case EffectAsk:
			ask = true
		case EffectAllow:
			allowed = true
		}
	}
	if ask {
		return EffectAsk
	}
	if allowed {
		return EffectAllow
	}
	return EffectDeny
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
