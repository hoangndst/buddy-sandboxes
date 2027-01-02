package connectors

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

const (
	AuthBearer    = "bearer"
	AuthHeader    = "header"
	AuthQuery     = "query"
	AuthBasic     = "basic"
	AuthPathToken = "path_token"
	AuthOAuth2    = "oauth2"

	OAuthStatusPending      = "pending"
	OAuthStatusConnected    = "connected"
	OAuthStatusExpired      = "expired"
	OAuthStatusDisconnected = "disconnected"

	OAuthAADPurposeStateVerifier = "oauth_state_verifier"
	OAuthAADPurposeAccessToken   = "oauth_access_token"
	OAuthAADPurposeRefreshToken  = "oauth_refresh_token"
	OAuthAADPurposeClientSecret  = "oauth_client_secret"
	OAuthAADPurposeLaunchURL     = "oauth_launch_url"

	PathTokenPlaceholder = "{token}"

	TargetAgent   = "agent"
	TargetTask    = "task"
	TargetSandbox = "sandbox"
	TargetThread  = "thread"

	StatePending = "pending"
	StateActive  = "active"
	StateRevoked = "revoked"
	StateExpired = "expired"

	DecisionAllow = "allow"
	DecisionAsk   = "ask"
	DecisionDeny  = "deny"
	DecisionError = "error"

	EffectAllow = "allow"
	EffectAsk   = "ask"
	EffectDeny  = "deny"

	ApprovalStatusPending    = "pending"
	ApprovalStatusApproved   = "approved"
	ApprovalStatusDenied     = "denied"
	ApprovalStatusExpired    = "expired"
	ApprovalStatusCancelled  = "cancelled"
	ApprovalStatusSuperseded = "superseded"

	ApprovalDecisionAllowOnce   = "allow_once"
	ApprovalDecisionAlwaysAllow = "always_allow"
	ApprovalDecisionDeny        = "deny"

	ApprovalAttentionForeground = "foreground"
	ApprovalAttentionBackground = "background"

	GrantScopeConnectorTool = "connector_tool"
	GrantScopeAgentTool     = "agent_tool"
	GrantScopeSchedule      = "schedule"

	ApprovalRequestIDPrefix = "capr_"
	ApprovalNotifyChannel   = "connector_approval_events"

	KindHTTP = "http"
	KindMCP  = "mcp"
	KindGit  = "git"

	ToolLoadingModeAuto   = "auto"
	ToolLoadingModeDirect = "direct"
	ToolLoadingModeLazy   = "lazy"

	// DefaultLazyMCPToolThreshold switches bound "auto" MCP connectors to lazy
	// search/call mode once their combined discovered tool count exceeds this limit.
	DefaultLazyMCPToolThreshold = 30
)

var (
	ErrNotFound            = store.ErrNotFound
	ErrConflict            = store.ErrConflict
	ErrInvalidInput        = store.ErrInvalidInput
	ErrCredentialInUse     = fmt.Errorf("%w: credential is in use by a connector", store.ErrConflict)
	ErrUnauthorized        = errors.New("connector unauthorized")
	ErrAccessDenied        = errors.New("connector access denied")
	ErrInvalidPath         = errors.New("invalid connector path")
	ErrAuditUnavailable    = errors.New("connector audit write failed")
	ErrMCPSessionCollision = errors.New("mcp session collision")

	slugRegexp       = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	iconKeyRegexp    = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
	headerNameRegexp = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
	maxIconURLLen    = 2048

	forbiddenAuthHeaders = map[string]struct{}{
		"host":                    {},
		"content-length":          {},
		"transfer-encoding":       {},
		"connection":              {},
		"keep-alive":              {},
		"proxy-authenticate":      {},
		"proxy-authorization":     {},
		"proxy-connection":        {},
		"te":                      {},
		"trailer":                 {},
		"upgrade":                 {},
		"cookie":                  {},
		"set-cookie":              {},
		"forwarded":               {},
		"x-forwarded-for":         {},
		"x-forwarded-host":        {},
		"x-forwarded-proto":       {},
		"x-buddy-connector-token": {},
	}

	internalHostSuffixes = []string{
		".local",
		".internal",
		".svc",
		".cluster.local",
		".localhost",
		".arpa",
		".home.arpa",
	}

	validRuleMethods = map[string]struct{}{
		"*":       {},
		"GET":     {},
		"POST":    {},
		"PUT":     {},
		"PATCH":   {},
		"DELETE":  {},
		"HEAD":    {},
		"OPTIONS": {},
	}
)

// Rule defines an allow or deny policy rule for a connector or binding.
type Rule struct {
	Methods     []string `json:"methods"`
	PathPattern string   `json:"pathPattern"`
	Effect      string   `json:"effect"`
}

// ToolRule defines an allow or deny policy rule for an MCP tool name.
type ToolRule struct {
	Name   string `json:"name"`
	Effect string `json:"effect"`
}

// Credential stores metadata for an encrypted connector credential.
// Secret values and ciphertext are never serialized in JSON responses.
type Credential struct {
	ID             string     `json:"id"`
	Namespace      string     `json:"namespace"`
	Name           string     `json:"name"`
	AuthType       string     `json:"authType"`
	HeaderName     string     `json:"headerName,omitempty"`
	QueryParam     string     `json:"queryParam,omitempty"`
	Username       string     `json:"username,omitempty"`
	KeyVersion     int        `json:"-"`
	Ciphertext     []byte     `json:"-"`
	OAuthStatus    string     `json:"oauthStatus,omitempty"`
	OAuthExpiresAt *time.Time `json:"oauthExpiresAt,omitempty"`
	OAuthScope     string     `json:"oauthScope,omitempty"`
	LastUsedAt     *time.Time `json:"lastUsedAt,omitempty"`
	CreatedBy      string     `json:"createdBy,omitempty"`
	UpdatedBy      string     `json:"updatedBy,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// CredentialSecret holds a decrypted credential value for outbound injection.
type CredentialSecret struct {
	ID         string
	Namespace  string
	AuthType   string
	HeaderName string
	QueryParam string
	Username   string
	Value      string
}

// Connector defines a declarative outbound API connector within a namespace.
type Connector struct {
	ID                string     `json:"id"`
	Namespace         string     `json:"namespace"`
	Slug              string     `json:"slug"`
	DisplayName       string     `json:"displayName"`
	Description       string     `json:"description,omitempty"`
	IconKey           string     `json:"iconKey,omitempty"`
	IconURL           string     `json:"iconUrl,omitempty"`
	UpstreamURL       string     `json:"upstreamUrl"`
	CredentialID      string     `json:"credentialId,omitempty"`
	CatalogSlug       string     `json:"catalogSlug,omitempty"`
	Enabled           bool       `json:"enabled"`
	Kind              string     `json:"kind"`
	ToolLoadingMode   string     `json:"toolLoadingMode"`
	ToolsCount        int        `json:"toolsCount"`
	ToolsDiscoveredAt *time.Time `json:"toolsDiscoveredAt,omitempty"`
	Rules             []Rule     `json:"rules"`
	AllowedTools      []ToolRule `json:"allowedTools"`
	RateLimitRPS      int        `json:"rateLimitRps"`
	CreatedBy         string     `json:"createdBy,omitempty"`
	UpdatedBy         string     `json:"updatedBy,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
}

// StoredDiscoveredTool represents a cached MCP tool definition persisted in Postgres.
type StoredDiscoveredTool struct {
	ConnectorID  string                     `json:"connectorId"`
	Namespace    string                     `json:"namespace"`
	Name         string                     `json:"name"`
	Description  string                     `json:"description,omitempty"`
	InputSchema  map[string]any             `json:"inputSchema,omitempty"`
	Annotations  *DiscoveredToolAnnotations `json:"annotations,omitempty"`
	SchemaDigest string                     `json:"schemaDigest"`
	DiscoveredAt time.Time                  `json:"discoveredAt"`
}

// Binding grants a target (agent, task, sandbox, or thread) access to a connector.
type Binding struct {
	ID           string     `json:"id"`
	Namespace    string     `json:"namespace"`
	ConnectorID  string     `json:"connectorId"`
	TargetType   string     `json:"targetType"`
	TargetID     string     `json:"targetId"`
	Enabled      bool       `json:"enabled"`
	Rules        []Rule     `json:"rules"`
	AllowedTools []ToolRule `json:"allowedTools"`
	CreatedBy    string     `json:"createdBy,omitempty"`
	UpdatedBy    string     `json:"updatedBy,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// Capability represents an issued connector gateway token bound to a sandbox execution.
type Capability struct {
	ID           string     `json:"id"`
	TokenHash    []byte     `json:"-"`
	Namespace    string     `json:"namespace"`
	SandboxName  string     `json:"sandboxName"`
	SandboxUID   string     `json:"sandboxUid,omitempty"`
	CreationID   string     `json:"creationId"`
	TaskID       string     `json:"taskId,omitempty"`
	ExecutionID  string     `json:"executionId,omitempty"`
	AgentID      string     `json:"agentId,omitempty"`
	ThreadID     string     `json:"threadId,omitempty"`
	State        string     `json:"state"`
	ConnectorIDs []string   `json:"connectorIds,omitempty"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	RevokedAt    *time.Time `json:"revokedAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// AuditEvent records a single connector gateway decision.
type AuditEvent struct {
	ID            int64     `json:"-"`
	EventID       string    `json:"eventId"`
	Namespace     string    `json:"namespace"`
	ConnectorID   string    `json:"connectorId,omitempty"`
	ConnectorSlug string    `json:"connectorSlug,omitempty"`
	CapabilityID  string    `json:"capabilityId,omitempty"`
	TaskID        string    `json:"taskId,omitempty"`
	ExecutionID   string    `json:"executionId,omitempty"`
	SandboxName   string    `json:"sandboxName,omitempty"`
	Method        string    `json:"method"`
	Path          string    `json:"path"`
	Decision      string    `json:"decision"`
	StatusCode    int       `json:"statusCode"`
	Reason        string    `json:"reason,omitempty"`
	LatencyMS     int       `json:"latencyMs"`
	BytesIn       int64     `json:"bytesIn"`
	BytesOut      int64     `json:"bytesOut"`
	RequestID     string    `json:"requestId,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
}

// Authenticator validates a raw connector capability token.
type Authenticator interface {
	AuthenticateToken(ctx context.Context, rawToken string) (Capability, error)
}

// SecretProvider decrypts and returns a connector credential secret.
type SecretProvider interface {
	ResolveSecret(ctx context.Context, namespace, credentialID string) (CredentialSecret, error)
}

// PolicyEvaluator evaluates connector and binding rules for a request.
type PolicyEvaluator interface {
	Evaluate(connectorRules, bindingRules []Rule, method, path string) bool
}

// UpstreamTransport executes an outbound HTTP request to an upstream connector.
type UpstreamTransport interface {
	RoundTrip(req *http.Request) (*http.Response, error)
}

// ConnectorResolver resolves an enabled connector and matching binding for a capability.
type ConnectorResolver interface {
	ResolveConnectorAndBinding(ctx context.Context, namespace, slug string, cap Capability) (Connector, Binding, error)
}

// AuditWriter persists a connector audit event.
type AuditWriter interface {
	WriteAuditEvent(ctx context.Context, event AuditEvent) error
}

// MCPSessionStore persists multi-replica MCP session ownership hashed by SHA-256.
type MCPSessionStore interface {
	UpsertMCPSession(ctx context.Context, namespace, connectorID, sessionID, executionKey string, expiresAt time.Time) error
	VerifyMCPSession(ctx context.Context, namespace, connectorID, sessionID, executionKey string) (bool, error)
	RevokeMCPSession(ctx context.Context, namespace, connectorID, sessionID, executionKey string) error
	SweepExpiredMCPSessions(ctx context.Context) (int64, error)
}

// BuildAAD builds the length-prefixed AAD binding a ciphertext to its namespace and credential ID:
// "v1" || uint32(len(namespace)) || namespace || uint32(len(credentialID)) || credentialID.
func BuildAAD(namespace, credentialID string) []byte {
	buf := make([]byte, 2+4+len(namespace)+4+len(credentialID))
	copy(buf[0:2], "v1")
	binary.BigEndian.PutUint32(buf[2:6], uint32(len(namespace)))
	copy(buf[6:6+len(namespace)], namespace)
	offset := 6 + len(namespace)
	binary.BigEndian.PutUint32(buf[offset:offset+4], uint32(len(credentialID)))
	copy(buf[offset+4:], credentialID)
	return buf
}

// ValidateSlug checks that a connector slug is lowercase alphanumeric with hyphens.
func ValidateSlug(slug string) error {
	if !slugRegexp.MatchString(slug) {
		return fmt.Errorf("%w: invalid connector slug %q", ErrInvalidInput, slug)
	}
	return nil
}

// ValidateIconKey checks that an optional icon key is empty or 1-64 lowercase
// alphanumeric, dash, or underscore characters.
func ValidateIconKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return nil
	}
	if !iconKeyRegexp.MatchString(trimmed) {
		return fmt.Errorf("%w: iconKey must be 1-64 lowercase alphanumeric, dash, or underscore characters", ErrInvalidInput)
	}
	return nil
}

// ValidateIconURL checks that an optional icon URL is empty or a valid https:// URL with a host.
// Rejects non-https schemes (http, data, javascript, etc.), userinfo, control characters,
// whitespace, backslashes, quotes, and angle brackets.
func ValidateIconURL(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > maxIconURLLen {
		return fmt.Errorf("%w: iconUrl exceeds max length %d", ErrInvalidInput, maxIconURLLen)
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("%w: iconUrl must not contain whitespace or control characters", ErrInvalidInput)
		}
	}
	if strings.ContainsAny(trimmed, `\<>"'`) {
		return fmt.Errorf("%w: iconUrl contains forbidden characters", ErrInvalidInput)
	}
	if !strings.HasPrefix(strings.ToLower(trimmed), "https://") {
		return fmt.Errorf("%w: iconUrl must use https:// scheme", ErrInvalidInput)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return fmt.Errorf("%w: invalid iconUrl: %v", ErrInvalidInput, err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("%w: iconUrl must use https:// scheme", ErrInvalidInput)
	}
	if parsed.User != nil {
		return fmt.Errorf("%w: iconUrl must not contain userinfo", ErrInvalidInput)
	}
	if strings.TrimSpace(parsed.Hostname()) == "" {
		return fmt.Errorf("%w: iconUrl host is required", ErrInvalidInput)
	}
	return nil
}

// ValidateKind checks that a connector kind is supported.
func ValidateKind(kind string) error {
	switch kind {
	case KindHTTP, KindMCP, KindGit:
		return nil
	default:
		return fmt.Errorf("%w: invalid connector kind %q", ErrInvalidInput, kind)
	}
}

// ValidateToolLoadingMode normalizes and validates a connector's MCP tool loading mode.
// Empty defaults to ToolLoadingModeAuto.
func ValidateToolLoadingMode(mode string) (string, error) {
	trimmed := strings.TrimSpace(strings.ToLower(mode))
	if trimmed == "" {
		return ToolLoadingModeAuto, nil
	}
	switch trimmed {
	case ToolLoadingModeAuto, ToolLoadingModeDirect, ToolLoadingModeLazy:
		return trimmed, nil
	default:
		return "", fmt.Errorf("%w: invalid toolLoadingMode %q (must be auto, direct, or lazy)", ErrInvalidInput, mode)
	}
}

// ValidateToolRules validates a list of MCP tool policy rules.
func ValidateToolRules(rules []ToolRule) error {
	for i, rule := range rules {
		if rule.Name == "" || strings.TrimSpace(rule.Name) != rule.Name {
			return fmt.Errorf("%w: tool rule %d name must be non-empty without surrounding whitespace", ErrInvalidInput, i)
		}
		for j := 0; j < len(rule.Name); j++ {
			b := rule.Name[j]
			if b <= 0x20 || b == 0x7f {
				return fmt.Errorf("%w: tool rule %d name must not contain whitespace or control characters", ErrInvalidInput, i)
			}
		}
		if starIdx := strings.IndexByte(rule.Name, '*'); starIdx >= 0 && starIdx != len(rule.Name)-1 {
			return fmt.Errorf("%w: tool rule %d wildcard '*' is only permitted at the end", ErrInvalidInput, i)
		}
		if rule.Effect != EffectAllow && rule.Effect != EffectAsk && rule.Effect != EffectDeny {
			return fmt.Errorf("%w: tool rule %d effect must be %q, %q, or %q", ErrInvalidInput, i, EffectAllow, EffectAsk, EffectDeny)
		}
	}
	return nil
}

// ValidateTargetType checks that a binding target type is supported.
func ValidateTargetType(targetType string) error {
	switch targetType {
	case TargetAgent, TargetTask, TargetSandbox, TargetThread:
		return nil
	default:
		return fmt.Errorf("%w: invalid target type %q", ErrInvalidInput, targetType)
	}
}

// ValidateUpstreamURL enforces HTTPS port 443, public DNS hostnames, and no raw IPs or internal suffixes.
func ValidateUpstreamURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: upstreamUrl is required", ErrInvalidInput)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid upstreamUrl: %v", ErrInvalidInput, err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return nil, fmt.Errorf("%w: upstreamUrl must use https scheme", ErrInvalidInput)
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("%w: upstreamUrl must not contain userinfo", ErrInvalidInput)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("%w: upstreamUrl must not contain query or fragment", ErrInvalidInput)
	}
	if containsPathTokenPlaceholder(parsed.Scheme) || containsPathTokenPlaceholder(parsed.Host) {
		return nil, fmt.Errorf("%w: upstreamUrl must not contain %s outside path", ErrInvalidInput, PathTokenPlaceholder)
	}
	if strings.Contains(strings.ToLower(trimmed), "%7btoken%7d") {
		return nil, fmt.Errorf("%w: upstreamUrl path must use literal %s placeholder", ErrInvalidInput, PathTokenPlaceholder)
	}
	if strings.Count(parsed.Path, PathTokenPlaceholder) > 1 {
		return nil, fmt.Errorf("%w: upstreamUrl path must contain at most one %s placeholder", ErrInvalidInput, PathTokenPlaceholder)
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" {
		return nil, fmt.Errorf("%w: upstreamUrl host is required", ErrInvalidInput)
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return nil, fmt.Errorf("%w: upstreamUrl port must be 443", ErrInvalidInput)
	}
	if net.ParseIP(host) != nil {
		return nil, fmt.Errorf("%w: upstreamUrl must not use a raw IP literal", ErrInvalidInput)
	}
	if host == "localhost" || !strings.Contains(host, ".") {
		return nil, fmt.Errorf("%w: upstreamUrl must use a public fully qualified hostname", ErrInvalidInput)
	}
	for _, suffix := range internalHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return nil, fmt.Errorf("%w: upstreamUrl host suffix %q is forbidden", ErrInvalidInput, suffix)
		}
	}
	return parsed, nil
}

// ValidateUpstreamURLForAuth validates an upstream URL against the credential auth type.
// For path_token auth, the path must contain exactly one {token} placeholder.
// For other known auth types, {token} placeholders are forbidden.
func ValidateUpstreamURLForAuth(raw, authType string) (*url.URL, error) {
	parsed, err := ValidateUpstreamURL(raw)
	if err != nil {
		return nil, err
	}
	count := strings.Count(parsed.Path, PathTokenPlaceholder)
	if authType == AuthPathToken {
		if count != 1 {
			return nil, fmt.Errorf("%w: upstreamUrl path must contain exactly one %s placeholder for %s auth", ErrInvalidInput, PathTokenPlaceholder, AuthPathToken)
		}
		return parsed, nil
	}
	if authType != "" && count > 0 {
		return nil, fmt.Errorf("%w: upstreamUrl path must not contain %s unless authType is %s", ErrInvalidInput, PathTokenPlaceholder, AuthPathToken)
	}
	return parsed, nil
}

func containsPathTokenPlaceholder(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, PathTokenPlaceholder) || strings.Contains(lower, "%7btoken%7d")
}

// ValidateHeaderName checks that a custom auth header name is valid and not forbidden.
func ValidateHeaderName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return fmt.Errorf("%w: headerName is required", ErrInvalidInput)
	}
	if !headerNameRegexp.MatchString(trimmed) {
		return fmt.Errorf("%w: invalid headerName %q", ErrInvalidInput, trimmed)
	}
	if _, forbidden := forbiddenAuthHeaders[strings.ToLower(trimmed)]; forbidden {
		return fmt.Errorf("%w: headerName %q is forbidden", ErrInvalidInput, trimmed)
	}
	return nil
}

// ValidateCredentialInput validates credential auth type parameters.
func ValidateCredentialInput(authType, headerName, queryParam, username, secret string, requireSecret bool) error {
	switch authType {
	case AuthBearer:
		// No extra field required.
	case AuthHeader:
		if err := ValidateHeaderName(headerName); err != nil {
			return err
		}
	case AuthQuery:
		if strings.TrimSpace(queryParam) == "" {
			return fmt.Errorf("%w: queryParam is required for query auth", ErrInvalidInput)
		}
		if strings.ContainsAny(queryParam, " \t\r\n&=?#/") {
			return fmt.Errorf("%w: invalid queryParam %q", ErrInvalidInput, queryParam)
		}
	case AuthBasic:
		if strings.TrimSpace(username) == "" {
			return fmt.Errorf("%w: username is required for basic auth", ErrInvalidInput)
		}
	case AuthPathToken:
		// No extra field required; secret value is substituted into {token} in upstreamUrl path.
	case AuthOAuth2:
		// OAuth 2.1 credentials are populated via the authorization code + PKCE flow.
		return nil
	default:
		return fmt.Errorf("%w: invalid authType %q", ErrInvalidInput, authType)
	}
	if requireSecret && secret == "" {
		return fmt.Errorf("%w: secret value is required", ErrInvalidInput)
	}
	return nil
}

// ValidateRules validates a list of connector or binding policy rules.
func ValidateRules(rules []Rule) error {
	for i, rule := range rules {
		if len(rule.Methods) == 0 {
			return fmt.Errorf("%w: rule %d must specify at least one method", ErrInvalidInput, i)
		}
		for _, m := range rule.Methods {
			if _, ok := validRuleMethods[strings.ToUpper(m)]; !ok {
				return fmt.Errorf("%w: rule %d has invalid method %q", ErrInvalidInput, i, m)
			}
		}
		if rule.Effect != EffectAllow && rule.Effect != EffectDeny {
			return fmt.Errorf("%w: rule %d effect must be %q or %q", ErrInvalidInput, i, EffectAllow, EffectDeny)
		}
		if !strings.HasPrefix(rule.PathPattern, "/") {
			return fmt.Errorf("%w: rule %d pathPattern must start with /", ErrInvalidInput, i)
		}
		if err := validateCleanPathString(rule.PathPattern); err != nil {
			return fmt.Errorf("%w: rule %d invalid pathPattern: %v", ErrInvalidInput, i, err)
		}
	}
	return nil
}
