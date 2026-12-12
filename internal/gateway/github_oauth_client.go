package gateway

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

const (
	githubOAuthTimeout       = 10 * time.Second
	githubOAuthRequestBudget = 30 * time.Second
	githubOAuthResponseLimit = 1 << 20
	githubOAuthProxyAddress  = "buddy-sandboxes-egress-gateway.buddy-sandboxes-system.svc.cluster.local:8080"
	githubOAuthSystemNS      = "buddy-sandboxes-system"
	githubOAuthHost          = "github.com"
	githubAPIHost            = "api.github.com"
)

type githubEgressTokenKey struct{}

var errGitHubOAuthResponse = errors.New("GitHub authorization response is invalid")

type GitHubAccount struct {
	Subject       string
	Login         string
	Email         string
	EmailVerified bool
}

// GitHubOAuthProvider exchanges an authorization code for a GitHub identity.
// The GitHub access token is used only for the /user and /user/emails requests
// and is not returned or persisted by this type.
type GitHubOAuthProvider struct {
	clientID              string
	clientSecret          string
	hmacSecret            []byte
	proxyAddress          string
	systemNamespace       string
	client                *http.Client
	proxyTransportFactory func(*url.URL, http.RoundTripper) http.RoundTripper
	tokenURL              string
	userURL               string
	emailsURL             string
	now                   func() time.Time
}

func NewGitHubOAuthProvider(clientID, clientSecret string, hmacSecret []byte) (*GitHubOAuthProvider, error) {
	if strings.TrimSpace(clientID) == "" || strings.TrimSpace(clientSecret) == "" {
		return nil, errors.New("GitHub OAuth client ID and secret are required")
	}
	if len(hmacSecret) < 32 {
		return nil, errors.New("egress gateway HMAC secret must contain at least 32 bytes")
	}
	transport := &http.Transport{
		Proxy:           http.ProxyURL(&url.URL{Scheme: httpScheme, Host: githubOAuthProxyAddress}),
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
		GetProxyConnectHeader: func(ctx context.Context, _ *url.URL, _ string) (http.Header, error) {
			token, _ := ctx.Value(githubEgressTokenKey{}).(string)
			if token == "" {
				return nil, nil
			}
			encoded := base64.StdEncoding.EncodeToString([]byte("buddy:" + token))
			return http.Header{"Proxy-Authorization": {"Basic " + encoded}}, nil
		},
	}
	// The token is injected per request below. A redirect can move the OAuth
	// code or GitHub credential to an unapproved host, so redirects are rejected.
	client := &http.Client{Transport: transport, Timeout: githubOAuthTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return &GitHubOAuthProvider{
		clientID: clientID, clientSecret: clientSecret, hmacSecret: append([]byte(nil), hmacSecret...),
		proxyAddress: githubOAuthProxyAddress, systemNamespace: githubOAuthSystemNS, client: client,
		tokenURL: "https://github.com/login/oauth/access_token", userURL: "https://api.github.com/user", emailsURL: "https://api.github.com/user/emails", now: time.Now,
	}, nil
}

// SetProxyConfig overrides the default egress gateway address and namespace.
func (p *GitHubOAuthProvider) SetProxyConfig(proxyAddress, systemNamespace string) {
	if strings.TrimSpace(proxyAddress) != "" {
		p.proxyAddress = strings.TrimSpace(proxyAddress)
		if t, ok := p.client.Transport.(*http.Transport); ok && t != nil {
			t.Proxy = http.ProxyURL(&url.URL{Scheme: httpScheme, Host: p.proxyAddress})
		}
	}
	if strings.TrimSpace(systemNamespace) != "" {
		p.systemNamespace = strings.TrimSpace(systemNamespace)
	}
}

// ExchangeCode consumes a GitHub authorization code and returns the immutable
// numeric account ID, current login, and primary verified email.
func (p *GitHubOAuthProvider) ExchangeCode(ctx context.Context, code, callbackURL, verifier string) (GitHubAccount, error) {
	if p == nil || p.client == nil || code == "" || callbackURL == "" || verifier == "" {
		return GitHubAccount{}, errGitHubOAuthResponse
	}
	ctx, cancel := context.WithTimeout(ctx, githubOAuthRequestBudget)
	defer cancel()
	form := url.Values{
		"client_id":     {p.clientID},
		"client_secret": {p.clientSecret},
		"code":          {code},
		"redirect_uri":  {callbackURL},
		"code_verifier": {verifier},
	}
	var tokenData json.RawMessage
	if err := p.doGitHubRequest(ctx, http.MethodPost, p.tokenURL, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", "application/json", &tokenData); err != nil {
		return GitHubAccount{}, err
	}
	accessToken, err := parseGitHubAccessToken(tokenData)
	if err != nil {
		return GitHubAccount{}, err
	}
	defer func() { accessToken = "" }()
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Email string `json:"email"`
	}
	if err := p.doGitHubRequest(ctx, http.MethodGet, p.userURL, nil, "", "application/vnd.github+json", &user, accessToken); err != nil {
		return GitHubAccount{}, err
	}
	if user.ID <= 0 || strings.TrimSpace(user.Login) == "" || len(user.Login) > 100 || strings.IndexFunc(user.Login, unicode.IsControl) >= 0 {
		return GitHubAccount{}, errGitHubOAuthResponse
	}
	emailsEndpoint := p.emailsURL
	if emailsEndpoint == "" {
		emailsEndpoint = "https://api.github.com/user/emails"
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := p.doGitHubRequest(ctx, http.MethodGet, emailsEndpoint, nil, "", "application/vnd.github+json", &emails, accessToken); err != nil {
		return GitHubAccount{}, err
	}
	selectedEmail, verified := selectVerifiedGitHubEmail(emails)
	if !verified || selectedEmail == "" {
		slog.Error("github oauth account has no verified email")
		return GitHubAccount{}, errGitHubOAuthResponse
	}
	return GitHubAccount{
		Subject:       strconv.FormatInt(user.ID, 10),
		Login:         user.Login,
		Email:         selectedEmail,
		EmailVerified: true,
	}, nil
}

func selectVerifiedGitHubEmail(emails []struct {
	Email    string `json:"email"`
	Primary  bool   `json:"primary"`
	Verified bool   `json:"verified"`
}) (string, bool) {
	fallback := ""
	for _, entry := range emails {
		if !entry.Verified {
			continue
		}
		normalized, err := identity.NormalizeAndValidateEmail(entry.Email)
		if err != nil {
			continue
		}
		if entry.Primary {
			return normalized, true
		}
		if fallback == "" {
			fallback = normalized
		}
	}
	if fallback != "" {
		return fallback, true
	}
	return "", false
}

func parseGitHubAccessToken(data []byte) (string, error) {
	var response struct {
		AccessToken string `json:"access_token"`
		Scope       string `json:"scope"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		slog.Error("github oauth token json invalid", "error", err)
		return "", errGitHubOAuthResponse
	}
	if response.Error != "" {
		slog.Error("github oauth token endpoint returned error", "github_error", response.Error)
		return "", errGitHubOAuthResponse
	}
	trimmedScope := strings.TrimSpace(response.Scope)
	if trimmedScope != "" && trimmedScope != "user:email" {
		slog.Error("github oauth token returned unexpected scope", "scope", response.Scope)
		return "", errGitHubOAuthResponse
	}
	if response.AccessToken == "" || len(response.AccessToken) > 8192 || strings.IndexFunc(response.AccessToken, unicode.IsControl) >= 0 {
		slog.Error("github oauth access token missing or invalid")
		return "", errGitHubOAuthResponse
	}
	return response.AccessToken, nil
}

func (p *GitHubOAuthProvider) doGitHubRequest(ctx context.Context, method, endpoint string, body io.Reader, contentType, accept string, result any, bearer ...string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != httpsScheme || (u.Host != githubOAuthHost && u.Host != githubAPIHost) || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errGitHubOAuthResponse
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return fmt.Errorf("create GitHub authorization request: %w", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if len(bearer) > 0 {
		req.Header.Set("Authorization", "Bearer "+bearer[0])
	}
	systemNS := p.systemNamespace
	if systemNS == "" {
		systemNS = githubOAuthSystemNS
	}
	token, err := egressgateway.GenerateToken(egressgateway.Claims{
		Sub: "buddy-api", Ns: systemNS, Domains: []string{u.Host}, Exp: p.now().Add(2 * time.Minute).Unix(),
	}, p.hmacSecret)
	if err != nil {
		return fmt.Errorf("authorize GitHub egress: %w", err)
	}
	var resp *http.Response
	if p.proxyTransportFactory != nil {
		proxyURL := egressProxyURL(p.proxyAddress, token)
		requestTransport := p.proxyTransportFactory(proxyURL, p.client.Transport)
		if requestTransport == nil {
			return errors.New("GitHub OAuth transport is unavailable")
		}
		requestClient := *p.client
		requestClient.Transport = requestTransport
		resp, err = requestClient.Do(req)
	} else {
		req = req.WithContext(context.WithValue(req.Context(), githubEgressTokenKey{}, token))
		resp, err = p.client.Do(req)
	}
	if err != nil {
		slog.Error("github oauth http request failed", "host", u.Host, "proxy", p.proxyAddress, "error", err)
		return errors.New("GitHub authorization request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		slog.Error("github oauth http status error", "host", u.Host, "status", resp.StatusCode)
		return errGitHubOAuthResponse
	}
	limited := io.LimitReader(resp.Body, githubOAuthResponseLimit+1)
	data, err := io.ReadAll(limited)
	if err != nil || len(data) > githubOAuthResponseLimit {
		return errGitHubOAuthResponse
	}
	if err := json.Unmarshal(data, result); err != nil {
		return errGitHubOAuthResponse
	}
	return nil
}
