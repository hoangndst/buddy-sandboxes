package connectors

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
)

const (
	OAuthHTTPTimeout             = 12 * time.Second
	OAuthMaxResponseBytes        = 64 << 10 // 64 KiB
	OAuthStateTTL                = 10 * time.Minute
	OAuthRefreshSkew             = 60 * time.Second
	oauthRandomBytes             = 32
	oauthDefaultClientName       = "Buddy Sandboxes"
	OAuthWellKnownClientMetadata = "/.well-known/oauth-client-metadata.json"
	oauthWellKnownPRM            = "/.well-known/oauth-protected-resource"
	oauthWellKnownAS             = "/.well-known/oauth-authorization-server"
	oauthCodeChallengeS256       = "S256"
	oauthRefreshRejectedMsg      = "refresh_rejected"
)

var (
	// ErrOAuthDiscovery indicates OAuth metadata discovery failed or violated security constraints.
	ErrOAuthDiscovery = errors.New("oauth discovery failed")
	// ErrOAuthPKCERequired indicates the authorization server does not advertise S256 PKCE support.
	ErrOAuthPKCERequired = fmt.Errorf("%w: authorization server must support S256 PKCE", ErrOAuthDiscovery)
	// ErrOAuthStateInvalid indicates a missing, expired, or already-consumed OAuth state.
	ErrOAuthStateInvalid = errors.New("invalid or expired oauth state")
)

// OAuthClientOptions configures the SSRF-pinned HTTP client used for OAuth discovery,
// dynamic client registration, code exchange, and token refresh.
type OAuthClientOptions struct {
	Resolver    *net.Resolver
	Timeout     time.Duration
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	transport   http.RoundTripper // unexported: unit tests only
}

// OAuthProtectedResourceMetadata models the relevant fields of RFC 9728 metadata.
type OAuthProtectedResourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

// OAuthAuthorizationServerMetadata models the relevant fields of RFC 8414 metadata.
type OAuthAuthorizationServerMetadata struct {
	Issuer                            string   `json:"issuer"`
	AuthorizationEndpoint             string   `json:"authorization_endpoint"`
	TokenEndpoint                     string   `json:"token_endpoint"`
	RegistrationEndpoint              string   `json:"registration_endpoint"`
	ClientIDMetadataDocumentSupported bool     `json:"client_id_metadata_document_supported"`
	CodeChallengeMethodsSupported     []string `json:"code_challenge_methods_supported"`
	ScopesSupported                   []string `json:"scopes_supported"`
}

// OAuthDiscoveryResult contains validated OAuth 2.1 endpoints discovered for an upstream MCP server.
type OAuthDiscoveryResult struct {
	Resource                          string
	Issuer                            string
	AuthorizationEndpoint             string
	TokenEndpoint                     string
	RegistrationEndpoint              string
	ClientIDMetadataDocumentSupported bool
	ScopesSupported                   []string
}

// OAuthClientMetadata models an MCP Client ID Metadata Document (CIMD).
type OAuthClientMetadata struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// BuildOAuthClientMetadata constructs the CIMD JSON payload derived from the gateway callback URL.
func BuildOAuthClientMetadata(callbackURL string) (*OAuthClientMetadata, error) {
	callbackURL = strings.TrimSpace(callbackURL)
	parsed, err := url.Parse(callbackURL)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" {
		return nil, fmt.Errorf("oauth callback URL must be a valid https URL")
	}
	clientID := "https://" + parsed.Host + OAuthWellKnownClientMetadata
	return &OAuthClientMetadata{
		ClientID:                clientID,
		ClientName:              oauthDefaultClientName,
		RedirectURIs:            []string{callbackURL},
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
	}, nil
}

// OAuthClientMetadataURL returns the HTTPS CIMD client_id URL derived from callbackURL.
func OAuthClientMetadataURL(callbackURL string) (string, error) {
	meta, err := BuildOAuthClientMetadata(callbackURL)
	if err != nil {
		return "", err
	}
	return meta.ClientID, nil
}

// OAuthClientRegistration holds the client credentials obtained from RFC 7591 DCR.
type OAuthClientRegistration struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
}

// OAuthTokenResponse models an OAuth 2.1 token endpoint response.
type OAuthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// OAuthTokenError represents an error returned by an OAuth token endpoint.
type OAuthTokenError struct {
	StatusCode int
	Code       string
	Permanent  bool
}

func (e *OAuthTokenError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("oauth token endpoint returned %d (%s)", e.StatusCode, e.Code)
	}
	return fmt.Sprintf("oauth token endpoint returned %d", e.StatusCode)
}

// BuildOAuthAAD builds a domain-separated, length-prefixed AAD binding OAuth secrets to their
// purpose, namespace, and entity ID (credential_id or state hash hex):
// "v1" || uint32(len(purpose)) || purpose || uint32(len(namespace)) || namespace || uint32(len(id)) || id.
func BuildOAuthAAD(purpose, namespace, id string) []byte {
	buf := make([]byte, 2+4+len(purpose)+4+len(namespace)+4+len(id))
	copy(buf[0:2], "v1")
	off := 2
	binary.BigEndian.PutUint32(buf[off:off+4], uint32(len(purpose)))
	off += 4
	copy(buf[off:off+len(purpose)], purpose)
	off += len(purpose)
	binary.BigEndian.PutUint32(buf[off:off+4], uint32(len(namespace)))
	off += 4
	copy(buf[off:off+len(namespace)], namespace)
	off += len(namespace)
	binary.BigEndian.PutUint32(buf[off:off+4], uint32(len(id)))
	off += 4
	copy(buf[off:], id)
	return buf
}

// GenerateOAuthState generates a cryptographically random 32-byte OAuth state value
// (base64url without padding) and its SHA-256 hash.
func GenerateOAuthState() (string, []byte, error) {
	raw := make([]byte, oauthRandomBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("generate oauth state: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(encoded))
	return encoded, sum[:], nil
}

// HashOAuthState returns the SHA-256 digest of a raw OAuth state parameter.
func HashOAuthState(state string) []byte {
	sum := sha256.Sum256([]byte(state))
	return sum[:]
}

// GeneratePKCEVerifier generates a cryptographically random 32-byte PKCE verifier
// and its corresponding S256 code_challenge (both base64url without padding).
func GeneratePKCEVerifier() (string, string, error) {
	raw := make([]byte, oauthRandomBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate pkce verifier: %w", err)
	}
	verifier := base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

// ValidateOAuthReturnTo ensures an optional post-OAuth redirect path is a safe relative path.
// It rejects scheme-relative URLs ("//"), backslashes, control characters, and absolute URLs.
func ValidateOAuthReturnTo(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "", fmt.Errorf("%w: returnTo must be a relative path starting with a single '/'", ErrInvalidInput)
	}
	if strings.Contains(raw, "\\") {
		return "", fmt.Errorf("%w: returnTo must not contain backslashes", ErrInvalidInput)
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return "", fmt.Errorf("%w: returnTo must not contain control characters", ErrInvalidInput)
		}
	}
	return raw, nil
}

// NewOAuthHTTPClient creates an SSRF-pinned HTTP/1.1 client enforcing TLS 1.2+,
// no redirects, and a bounded timeout.
func NewOAuthHTTPClient(opts OAuthClientOptions) *http.Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = OAuthHTTPTimeout
	}
	dialFn := opts.DialContext
	if dialFn == nil {
		dialFn = func(dialCtx context.Context, _ string, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid oauth upstream address: %w", err)
			}
			if port == "" {
				port = "443"
			}
			if port != "443" {
				return nil, fmt.Errorf("%w: oauth upstream port must be 443", ErrInvalidInput)
			}
			return egressgateway.DialPinnedIP(dialCtx, host, port, opts.Resolver)
		}
	}
	if opts.transport != nil {
		return &http.Client{
			Timeout:   timeout,
			Transport: opts.transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialFn,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			DisableCompression:    true,
			ForceAttemptHTTP2:     false,
			TLSNextProto:          make(map[string]func(string, *tls.Conn) http.RoundTripper),
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			IdleConnTimeout:       30 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// DiscoverOAuthMetadata performs RFC 9728 Protected Resource Metadata discovery
// followed by RFC 8414 Authorization Server Metadata discovery.
// Every discovered URL is validated with ValidateUpstreamURL, and S256 PKCE is required.
func DiscoverOAuthMetadata(ctx context.Context, upstreamURL string, opts OAuthClientOptions) (*OAuthDiscoveryResult, error) {
	parsedUpstream, err := ValidateUpstreamURL(upstreamURL)
	if err != nil {
		return nil, err
	}
	client := NewOAuthHTTPClient(opts)

	origin := "https://" + parsedUpstream.Hostname()
	trimmedPath := strings.TrimSuffix(parsedUpstream.Path, "/")
	prmCandidates := make([]string, 0, 2)
	if trimmedPath != "" {
		prmCandidates = append(prmCandidates, origin+oauthWellKnownPRM+trimmedPath)
	}
	prmCandidates = append(prmCandidates, origin+oauthWellKnownPRM)

	var prm *OAuthProtectedResourceMetadata
	var lastErr error
	for _, candidate := range prmCandidates {
		var doc OAuthProtectedResourceMetadata
		if fetchErr := fetchOAuthJSON(ctx, client, candidate, &doc); fetchErr != nil {
			lastErr = fetchErr
			continue
		}
		if len(doc.AuthorizationServers) > 0 {
			prm = &doc
			break
		}
		lastErr = fmt.Errorf("%w: protected resource metadata missing authorization_servers", ErrOAuthDiscovery)
	}

	// RFC 9728 fallback: probe upstreamURL for a 401 WWW-Authenticate resource_metadata hint.
	if prm == nil {
		if hintURL := probeResourceMetadataHeader(ctx, client, parsedUpstream.String()); hintURL != "" {
			if _, vErr := ValidateUpstreamURL(hintURL); vErr == nil {
				var doc OAuthProtectedResourceMetadata
				if fetchErr := fetchOAuthJSON(ctx, client, hintURL, &doc); fetchErr != nil {
					lastErr = fetchErr
				} else if len(doc.AuthorizationServers) > 0 {
					prm = &doc
				} else {
					lastErr = fmt.Errorf("%w: protected resource metadata missing authorization_servers", ErrOAuthDiscovery)
				}
			}
		}
	}

	var issuerURL *url.URL
	var resource string
	var scopes []string
	if prm != nil {
		issuerURL, err = ValidateUpstreamURL(prm.AuthorizationServers[0])
		if err != nil {
			return nil, fmt.Errorf("%w: invalid authorization server URL: %v", ErrOAuthDiscovery, err)
		}
		if prm.Resource != "" {
			if _, rErr := ValidateUpstreamURL(prm.Resource); rErr != nil {
				return nil, fmt.Errorf("%w: invalid resource URL: %v", ErrOAuthDiscovery, rErr)
			}
			resource = prm.Resource
		} else {
			resource = parsedUpstream.String()
		}
		scopes = prm.ScopesSupported
	} else if lastErr != nil {
		return nil, fmt.Errorf("%w: %v", ErrOAuthDiscovery, lastErr)
	}

	issuerOrigin := "https://" + issuerURL.Hostname()
	issuerPath := strings.TrimSuffix(issuerURL.Path, "/")
	asCandidates := make([]string, 0, 2)
	if issuerPath != "" {
		asCandidates = append(asCandidates, issuerOrigin+oauthWellKnownAS+issuerPath)
	}
	asCandidates = append(asCandidates, issuerOrigin+oauthWellKnownAS)

	var asMeta *OAuthAuthorizationServerMetadata
	for _, candidate := range asCandidates {
		var doc OAuthAuthorizationServerMetadata
		if fetchErr := fetchOAuthJSON(ctx, client, candidate, &doc); fetchErr != nil {
			lastErr = fetchErr
			continue
		}
		asMeta = &doc
		break
	}
	if asMeta == nil {
		return nil, fmt.Errorf("%w: failed to fetch authorization server metadata: %v", ErrOAuthDiscovery, lastErr)
	}

	if err := validateOAuthIssuerMatch(prm.AuthorizationServers[0], asMeta.Issuer); err != nil {
		return nil, err
	}

	if !supportsPKCES256(asMeta.CodeChallengeMethodsSupported) {
		return nil, ErrOAuthPKCERequired
	}

	if _, err := ValidateUpstreamURL(asMeta.AuthorizationEndpoint); err != nil {
		return nil, fmt.Errorf("%w: invalid authorization_endpoint: %v", ErrOAuthDiscovery, err)
	}
	if _, err := ValidateUpstreamURL(asMeta.TokenEndpoint); err != nil {
		return nil, fmt.Errorf("%w: invalid token_endpoint: %v", ErrOAuthDiscovery, err)
	}
	if asMeta.RegistrationEndpoint != "" {
		if _, err := ValidateUpstreamURL(asMeta.RegistrationEndpoint); err != nil {
			return nil, fmt.Errorf("%w: invalid registration_endpoint: %v", ErrOAuthDiscovery, err)
		}
	}
	if len(scopes) == 0 {
		scopes = asMeta.ScopesSupported
	}

	return &OAuthDiscoveryResult{
		Resource:                          resource,
		Issuer:                            asMeta.Issuer,
		AuthorizationEndpoint:             asMeta.AuthorizationEndpoint,
		TokenEndpoint:                     asMeta.TokenEndpoint,
		RegistrationEndpoint:              asMeta.RegistrationEndpoint,
		ClientIDMetadataDocumentSupported: asMeta.ClientIDMetadataDocumentSupported,
		ScopesSupported:                   scopes,
	}, nil
}

// RegisterOAuthClient performs optional RFC 7591 dynamic client registration.
func RegisterOAuthClient(ctx context.Context, registrationEndpoint, redirectURI string, opts OAuthClientOptions) (*OAuthClientRegistration, error) {
	if _, err := ValidateUpstreamURL(registrationEndpoint); err != nil {
		return nil, fmt.Errorf("%w: invalid registration_endpoint: %v", ErrOAuthDiscovery, err)
	}
	payload, err := json.Marshal(map[string]any{
		"client_name":                oauthDefaultClientName,
		"redirect_uris":              []string{redirectURI},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	if err != nil {
		return nil, fmt.Errorf("marshal client registration request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, registrationEndpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("build client registration request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")

	client := NewOAuthHTTPClient(opts)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: client registration request failed: %v", ErrOAuthDiscovery, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, OAuthMaxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read client registration response: %v", ErrOAuthDiscovery, err)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("%w: client registration returned status %d", ErrOAuthDiscovery, resp.StatusCode)
	}
	var reg OAuthClientRegistration
	if err := json.Unmarshal(body, &reg); err != nil {
		return nil, fmt.Errorf("%w: decode client registration response: %v", ErrOAuthDiscovery, err)
	}
	if strings.TrimSpace(reg.ClientID) == "" {
		return nil, fmt.Errorf("%w: client registration response missing client_id", ErrOAuthDiscovery)
	}
	return &reg, nil
}

// ExchangeOAuthCodeInput contains parameters for exchanging an authorization code for tokens.
type ExchangeOAuthCodeInput struct {
	TokenEndpoint string
	Code          string
	CodeVerifier  string
	RedirectURI   string
	ClientID      string
	ClientSecret  string
	Resource      string
}

// ExchangeOAuthCode performs an OAuth 2.1 authorization_code + PKCE token exchange over SSRF-pinned HTTPS.
func ExchangeOAuthCode(ctx context.Context, in ExchangeOAuthCodeInput, opts OAuthClientOptions) (*OAuthTokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", in.Code)
	form.Set("code_verifier", in.CodeVerifier)
	form.Set("redirect_uri", in.RedirectURI)
	form.Set("client_id", in.ClientID)
	if in.ClientSecret != "" {
		form.Set("client_secret", in.ClientSecret)
	}
	if in.Resource != "" {
		form.Set("resource", in.Resource)
	}
	return postOAuthTokenForm(ctx, in.TokenEndpoint, form, opts)
}

// RefreshOAuthTokenInput contains parameters for refreshing an OAuth 2.1 access token.
type RefreshOAuthTokenInput struct {
	TokenEndpoint string
	RefreshToken  string
	ClientID      string
	ClientSecret  string
}

// RefreshOAuthToken executes a refresh_token grant against the token endpoint over SSRF-pinned HTTPS.
func RefreshOAuthToken(ctx context.Context, in RefreshOAuthTokenInput, opts OAuthClientOptions) (*OAuthTokenResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", in.RefreshToken)
	form.Set("client_id", in.ClientID)
	if in.ClientSecret != "" {
		form.Set("client_secret", in.ClientSecret)
	}
	return postOAuthTokenForm(ctx, in.TokenEndpoint, form, opts)
}

func postOAuthTokenForm(ctx context.Context, tokenEndpoint string, form url.Values, opts OAuthClientOptions) (*OAuthTokenResponse, error) {
	if _, err := ValidateUpstreamURL(tokenEndpoint); err != nil {
		return nil, fmt.Errorf("%w: invalid token_endpoint: %v", ErrInvalidInput, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("build oauth token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")

	client := NewOAuthHTTPClient(opts)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("oauth token request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, OAuthMaxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("read oauth token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var errDoc struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &errDoc)
		permanent := resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized
		return nil, &OAuthTokenError{
			StatusCode: resp.StatusCode,
			Code:       strings.TrimSpace(errDoc.Error),
			Permanent:  permanent,
		}
	}

	var tok OAuthTokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return nil, fmt.Errorf("decode oauth token response: %w", err)
	}
	if strings.TrimSpace(tok.AccessToken) == "" {
		return nil, fmt.Errorf("oauth token response missing access_token")
	}
	if tok.TokenType == "" {
		tok.TokenType = "Bearer"
	}
	return &tok, nil
}

func fetchOAuthJSON(ctx context.Context, client *http.Client, targetURL string, dst any) error {
	if _, err := ValidateUpstreamURL(targetURL); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, OAuthMaxResponseBytes))
	if err != nil {
		return err
	}
	return json.Unmarshal(body, dst)
}

func supportsPKCES256(methods []string) bool {
	for _, m := range methods {
		if m == oauthCodeChallengeS256 {
			return true
		}
	}
	return false
}

func validateOAuthIssuerMatch(expected, actual string) error {
	normExpected, err := normalizeOAuthIssuer(expected)
	if err != nil {
		return fmt.Errorf("%w: invalid expected issuer: %v", ErrOAuthDiscovery, err)
	}
	normActual, err := normalizeOAuthIssuer(actual)
	if err != nil {
		return fmt.Errorf("%w: invalid metadata issuer: %v", ErrOAuthDiscovery, err)
	}
	if normExpected != normActual {
		return fmt.Errorf("%w: authorization server issuer mismatch", ErrOAuthDiscovery)
	}
	return nil
}

// ExtractResourceMetadataURL extracts the RFC 9728 resource_metadata URL from
// HTTP WWW-Authenticate response headers (case-insensitive parameter matching).
func ExtractResourceMetadataURL(hdr http.Header) string {
	for _, raw := range hdr.Values("WWW-Authenticate") {
		parts := strings.Split(raw, ",")
		for _, part := range parts {
			p := strings.TrimSpace(part)
			// Handle "Bearer resource_metadata=..." prefix on the first segment.
			if idx := strings.Index(strings.ToLower(p), "resource_metadata="); idx >= 0 {
				val := strings.TrimSpace(p[idx+len("resource_metadata="):])
				if strings.HasPrefix(val, `"`) {
					val = strings.TrimPrefix(val, `"`)
					if end := strings.Index(val, `"`); end >= 0 {
						return strings.TrimSpace(val[:end])
					}
					return ""
				}
				if sp := strings.IndexAny(val, " \t;"); sp >= 0 {
					val = val[:sp]
				}
				return strings.TrimSpace(val)
			}
		}
	}
	return ""
}

func probeResourceMetadataHeader(ctx context.Context, client *http.Client, upstreamURL string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstreamURL, nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	status := resp.StatusCode
	hint := ExtractResourceMetadataURL(resp.Header)
	_ = resp.Body.Close()
	if status == http.StatusUnauthorized {
		return hint
	}
	if status != http.StatusMethodNotAllowed {
		return ""
	}
	// Some Streamable HTTP MCP servers return 405 on GET and emit the OAuth challenge on POST.
	postReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		upstreamURL,
		strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`),
	)
	if err != nil {
		return ""
	}
	postReq.Header.Set("Content-Type", "application/json")
	postReq.Header.Set("Accept", "application/json, text/event-stream")
	postResp, err := client.Do(postReq)
	if err != nil {
		return ""
	}
	defer func() { _ = postResp.Body.Close() }()
	if postResp.StatusCode != http.StatusUnauthorized {
		return ""
	}
	return ExtractResourceMetadataURL(postResp.Header)
}

func normalizeOAuthIssuer(raw string) (string, error) {
	u, err := ValidateUpstreamURL(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Hostname())
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u.String(), nil
}

// BuildOAuthAuthorizationURL constructs the authorization redirect URL with PKCE S256 parameters.
func BuildOAuthAuthorizationURL(authEndpoint, clientID, redirectURI, state, codeChallenge, scope, resource string) (string, error) {
	parsed, err := ValidateUpstreamURL(authEndpoint)
	if err != nil {
		return "", err
	}
	q := parsed.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", oauthCodeChallengeS256)
	if strings.TrimSpace(scope) != "" {
		q.Set("scope", strings.TrimSpace(scope))
	}
	if strings.TrimSpace(resource) != "" {
		q.Set("resource", strings.TrimSpace(resource))
	}
	// Google only returns a refresh_token when offline access and consent are requested.
	if strings.EqualFold(parsed.Hostname(), "accounts.google.com") {
		if q.Get("access_type") == "" {
			q.Set("access_type", "offline")
		}
		if q.Get("prompt") == "" {
			q.Set("prompt", "consent")
		}
	}
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}
