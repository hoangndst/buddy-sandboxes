package gateway

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
)

const (
	githubOAuthTimeout       = 10 * time.Second
	githubOAuthRequestBudget = 30 * time.Second
	githubOAuthResponseLimit = 1 << 20
	githubOAuthProxyAddress  = "buddy-sandboxes-egress-gateway.buddy-sandboxes-system.svc.cluster.local:8080"
	githubOAuthHost          = "github.com"
	githubAPIHost            = "api.github.com"
)

var errGitHubOAuthResponse = errors.New("GitHub authorization response is invalid")

// GitHubOAuthProvider exchanges an authorization code for a GitHub identity.
// The GitHub access token is used only for the /user request and is not returned
// or persisted by this type.
type GitHubOAuthProvider struct {
	clientID              string
	clientSecret          string
	hmacSecret            []byte
	proxyAddress          string
	client                *http.Client
	proxyTransportFactory func(*url.URL, http.RoundTripper) http.RoundTripper
	tokenURL              string
	userURL               string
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
		Proxy:           http.ProxyURL(egressProxyURL(githubOAuthProxyAddress, "")),
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
	}
	// The token is injected per request below. A redirect can move the OAuth
	// code or GitHub credential to an unapproved host, so redirects are rejected.
	client := &http.Client{Transport: transport, Timeout: githubOAuthTimeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return &GitHubOAuthProvider{
		clientID: clientID, clientSecret: clientSecret, hmacSecret: append([]byte(nil), hmacSecret...),
		proxyAddress: githubOAuthProxyAddress, client: client,
		tokenURL: "https://github.com/login/oauth/access_token", userURL: "https://api.github.com/user", now: time.Now,
	}, nil
}

// ExchangeCode consumes a GitHub authorization code and returns the immutable
// numeric account ID and current login. The caller must use the numeric ID as
// the identity subject and treat login only as display metadata.
func (p *GitHubOAuthProvider) ExchangeCode(ctx context.Context, code, callbackURL, verifier string) (string, string, error) {
	if p == nil || p.client == nil || code == "" || callbackURL == "" || verifier == "" {
		return "", "", errGitHubOAuthResponse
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
		return "", "", err
	}
	accessToken, err := parseGitHubAccessToken(tokenData)
	if err != nil {
		return "", "", err
	}
	defer func() { accessToken = "" }()
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := p.doGitHubRequest(ctx, http.MethodGet, p.userURL, nil, "", "application/vnd.github+json", &user, accessToken); err != nil {
		return "", "", err
	}
	if user.ID <= 0 || strings.TrimSpace(user.Login) == "" || len(user.Login) > 100 || strings.IndexFunc(user.Login, unicode.IsControl) >= 0 {
		return "", "", errGitHubOAuthResponse
	}
	return strconv.FormatInt(user.ID, 10), user.Login, nil
}

func parseGitHubAccessToken(data []byte) (string, error) {
	var response struct {
		AccessToken string `json:"access_token"`
		Scope       string `json:"scope"`
		Error       string `json:"error"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.AccessToken == "" || len(response.AccessToken) > 8192 || strings.IndexFunc(response.AccessToken, unicode.IsControl) >= 0 || response.Error != "" || strings.TrimSpace(response.Scope) != "" {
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
	token, err := egressgateway.GenerateToken(egressgateway.Claims{
		Sub: "buddy-api", Ns: "buddy-sandboxes-system", Domains: []string{u.Host}, Exp: p.now().Add(2 * time.Minute).Unix(),
	}, p.hmacSecret)
	if err != nil {
		return fmt.Errorf("authorize GitHub egress: %w", err)
	}
	proxyURL := egressProxyURL(p.proxyAddress, token)
	requestClient := *p.client
	var requestTransport http.RoundTripper
	if p.proxyTransportFactory != nil {
		requestTransport = p.proxyTransportFactory(proxyURL, p.client.Transport)
	} else {
		transport, ok := p.client.Transport.(*http.Transport)
		if !ok || transport == nil {
			return errors.New("GitHub OAuth transport is unavailable")
		}
		requestTransport = transport.Clone()
		requestTransport.(*http.Transport).Proxy = http.ProxyURL(proxyURL)
	}
	if requestTransport == nil {
		return errors.New("GitHub OAuth transport is unavailable")
	}
	requestClient.Transport = requestTransport
	resp, err := requestClient.Do(req)
	if transport, ok := requestTransport.(interface{ CloseIdleConnections() }); ok {
		defer transport.CloseIdleConnections()
	}
	if err != nil {
		return errors.New("GitHub authorization request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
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
