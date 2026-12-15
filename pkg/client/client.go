package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// Config configures the SDK Client.
type Config struct {
	Endpoint   string
	Token      string
	Namespace  string
	HTTPClient *http.Client
	WSDialer   *websocket.Dialer
}

// Client provides an API client for Buddy Sandboxes Gateway.
type Client struct {
	endpoint     string
	token        string
	namespace    string
	httpClient   *http.Client
	streamClient *http.Client
	wsDialer     *websocket.Dialer
}

// Namespace returns the active namespace configured on the client, if any.
func (c *Client) Namespace() string {
	return c.namespace
}

// NewClient creates a new Client instance.
func NewClient(cfg Config) (*Client, error) {
	if cfg.Endpoint == "" {
		return nil, fmt.Errorf("endpoint is required")
	}

	endpoint := strings.TrimRight(cfg.Endpoint, "/")
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "http://" + endpoint
	}
	if err := validateGatewayEndpoint(endpoint); err != nil {
		return nil, err
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: 30 * time.Second,
		}
	}

	streamClient := &http.Client{
		Transport: httpClient.Transport,
		Timeout:   0,
	}

	wsDialer := cfg.WSDialer
	if wsDialer == nil {
		var tlsConfig *tls.Config
		if transport, ok := httpClient.Transport.(*http.Transport); ok {
			tlsConfig = transport.TLSClientConfig
		}
		wsDialer = &websocket.Dialer{
			Proxy:            http.ProxyFromEnvironment,
			HandshakeTimeout: 45 * time.Second,
			TLSClientConfig:  tlsConfig,
		}
	}

	return &Client{
		endpoint:     endpoint,
		token:        cfg.Token,
		namespace:    strings.TrimSpace(cfg.Namespace),
		httpClient:   httpClient,
		streamClient: streamClient,
		wsDialer:     wsDialer,
	}, nil
}

// CreateSandbox provisions a new sandbox.
func (c *Client) CreateSandbox(ctx context.Context, req *apiv1.CreateSandboxRequest) (*apiv1.SandboxResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/api/v1/sandboxes", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create http request: %w", err)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("create sandbox request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("create sandbox failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var sbxResp apiv1.SandboxResponse
	if err := json.NewDecoder(resp.Body).Decode(&sbxResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &sbxResp, nil
}

// GetSandbox retrieves sandbox status and metadata.
func (c *Client) GetSandbox(ctx context.Context, id string) (*apiv1.SandboxResponse, error) {
	reqURL := c.endpoint + "/api/v1/sandboxes/" + url.PathEscape(id)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create http request: %w", err)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("get sandbox request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("get sandbox failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var sbxResp apiv1.SandboxResponse
	if err := json.NewDecoder(resp.Body).Decode(&sbxResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &sbxResp, nil
}

// ListSandboxes retrieves a list of active sandboxes.
func (c *Client) ListSandboxes(ctx context.Context) (*apiv1.ListSandboxesResponse, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/api/v1/sandboxes", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create http request: %w", err)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("list sandboxes request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("list sandboxes failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var listResp apiv1.ListSandboxesResponse
	if err := json.NewDecoder(resp.Body).Decode(&listResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &listResp, nil
}

// DeleteSandbox terminates and removes a sandbox.
func (c *Client) DeleteSandbox(ctx context.Context, id string) error {
	reqURL := c.endpoint + "/api/v1/sandboxes/" + url.PathEscape(id)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, reqURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create http request: %w", err)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("delete sandbox request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("delete sandbox failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	return nil
}

// WaitForRunning polls until the sandbox is in Running phase or reaches a terminal phase.
func (c *Client) WaitForRunning(
	ctx context.Context,
	id string,
	pollInterval time.Duration,
) (*apiv1.SandboxResponse, error) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			sbx, err := c.GetSandbox(ctx, id)
			if err != nil {
				return nil, err
			}
			if sbx.Phase == "Running" {
				return sbx, nil
			}
			if sbx.Phase == "Failed" || sbx.Phase == "Succeeded" {
				if sbx.FailureReason != "" || sbx.FailureMessage != "" {
					return sbx, fmt.Errorf(
						"sandbox reached terminal phase %q before Running (%s: %s)",
						sbx.Phase, sbx.FailureReason, sbx.FailureMessage,
					)
				}
				return sbx, fmt.Errorf("sandbox reached terminal phase %q before Running", sbx.Phase)
			}
		}
	}
}

// WhoAmI retrieves the authenticated caller identity and tenant namespace.
func (c *Client) WhoAmI(ctx context.Context) (*apiv1.WhoAmIResponse, error) {
	reqURL := c.endpoint + "/api/v1/auth/whoami"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create whoami request: %w", err)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("whoami request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("whoami failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var whoamiResp apiv1.WhoAmIResponse
	if err := json.NewDecoder(resp.Body).Decode(&whoamiResp); err != nil {
		return nil, fmt.Errorf("failed to decode whoami response: %w", err)
	}
	return &whoamiResp, nil
}

// CredentialOptions configures optional custom endpoint, model, and rate limiting settings.
type CredentialOptions struct {
	Name              string
	BaseURL           string
	DefaultModel      string
	AuthType          string
	RequestsPerMinute int
	MaxConcurrent     int
	TokensPerMinute   int64
}

// SetCredential stores a provider API key without placing it in a sandbox.
func (c *Client) SetCredential(ctx context.Context, service, sandbox, value string, opts ...CredentialOptions) error {
	if err := c.validateCredentialEndpoint(); err != nil {
		return err
	}
	payload := apiv1.SetCredentialRequest{Value: value}
	if len(opts) > 0 {
		payload.Name = opts[0].Name
		payload.BaseURL = opts[0].BaseURL
		payload.DefaultModel = opts[0].DefaultModel
		payload.AuthType = opts[0].AuthType
		payload.RequestsPerMinute = opts[0].RequestsPerMinute
		payload.MaxConcurrent = opts[0].MaxConcurrent
		payload.TokensPerMinute = opts[0].TokensPerMinute
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode provider credential: %w", err)
	}
	path := c.endpoint + "/api/v1/credentials/" + url.PathEscape(service)
	if sandbox != "" {
		path += "?sandbox=" + url.QueryEscape(sandbox)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create provider credential request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	c.setHeaders(req)
	resp, err := clientWithoutRedirects(c.httpClient).Do(req)
	if err != nil {
		return fmt.Errorf("store provider credential: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("store provider credential failed with status %d", resp.StatusCode)
	}
	return nil
}

// ListCredentials returns provider credential metadata, never secret values.
func (c *Client) ListCredentials(ctx context.Context) ([]apiv1.CredentialMetadata, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/api/v1/credentials", nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("list provider credentials: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("list provider credentials failed with status %d", resp.StatusCode)
	}
	var result struct {
		Items []apiv1.CredentialMetadata `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode provider credential metadata: %w", err)
	}
	return result.Items, nil
}

// DeleteCredential removes a user or sandbox scoped provider API key.
func (c *Client) DeleteCredential(ctx context.Context, service, sandbox string, name ...string) error {
	if err := c.validateCredentialEndpoint(); err != nil {
		return err
	}
	path := c.endpoint + "/api/v1/credentials/" + url.PathEscape(service)
	query := url.Values{}
	if sandbox != "" {
		query.Set("sandbox", sandbox)
	}
	if len(name) > 0 && name[0] != "" {
		query.Set("name", name[0])
	}
	if encoded := query.Encode(); encoded != "" {
		path += "?" + encoded
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	c.setHeaders(req)
	resp, err := clientWithoutRedirects(c.httpClient).Do(req)
	if err != nil {
		return fmt.Errorf("remove provider credential: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("remove provider credential failed with status %d", resp.StatusCode)
	}
	return nil
}

// DeleteCredentialByID removes a credential by its stable ID.
func (c *Client) DeleteCredentialByID(ctx context.Context, id string) error {
	if err := c.validateCredentialEndpoint(); err != nil {
		return err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return fmt.Errorf("credential ID is required")
	}
	query := url.Values{}
	query.Set("id", trimmedID)
	path := c.endpoint + "/api/v1/credentials?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	c.setHeaders(req)
	resp, err := clientWithoutRedirects(c.httpClient).Do(req)
	if err != nil {
		return fmt.Errorf("remove credential by id: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("remove credential by id failed with status %d", resp.StatusCode)
	}
	return nil
}

// UpdateCredentialByID updates an existing provider credential by its stable ID.
func (c *Client) UpdateCredentialByID(
	ctx context.Context,
	id string,
	reqBody apiv1.UpdateCredentialRequest,
) (*apiv1.CredentialMetadata, error) {
	if err := c.validateCredentialEndpoint(); err != nil {
		return nil, err
	}
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, fmt.Errorf("credential ID is required")
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal update credential request: %w", err)
	}
	query := url.Values{}
	query.Set("id", trimmedID)
	targetURL := c.endpoint + "/api/v1/credentials?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, targetURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)
	req.Header.Set("Content-Type", "application/json")
	resp, err := clientWithoutRedirects(c.httpClient).Do(req)
	if err != nil {
		return nil, fmt.Errorf("update credential by id: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf(
			"update credential by id failed with status %d: %s",
			resp.StatusCode,
			strings.TrimSpace(string(respBody)),
		)
	}
	var updated apiv1.CredentialMetadata
	if err := json.NewDecoder(resp.Body).Decode(&updated); err != nil {
		return nil, fmt.Errorf("decode updated credential: %w", err)
	}
	return &updated, nil
}

// DeleteNamespace deletes an owner's namespace and its associated resources.
func (c *Client) DeleteNamespace(ctx context.Context, namespace string) error {
	if err := c.validateCredentialEndpoint(); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(namespace)
	if trimmed == "" {
		return fmt.Errorf("namespace is required")
	}
	targetURL := c.endpoint + "/api/v1/namespaces/" + url.PathEscape(trimmed)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, targetURL, nil)
	if err != nil {
		return err
	}
	c.setHeaders(req)
	resp, err := clientWithoutRedirects(c.httpClient).Do(req)
	if err != nil {
		return fmt.Errorf("delete namespace: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("delete namespace failed with status %d", resp.StatusCode)
	}
	return nil
}

// DeleteCurrentUser deletes the authenticated user's account and solely-owned namespaces.
func (c *Client) DeleteCurrentUser(ctx context.Context) error {
	if err := c.validateCredentialEndpoint(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.endpoint+"/api/v1/auth/me", nil)
	if err != nil {
		return err
	}
	c.setHeaders(req)
	resp, err := clientWithoutRedirects(c.httpClient).Do(req)
	if err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("delete account failed with status %d", resp.StatusCode)
	}
	return nil
}

// SetGitCredential stores a GitHub token for one exact repository.
func (c *Client) SetGitCredential(ctx context.Context, repository, sandbox, value string) error {
	if err := c.validateCredentialEndpoint(); err != nil {
		return err
	}
	body, err := json.Marshal(apiv1.SetGitCredentialRequest{Value: value})
	if err != nil {
		return fmt.Errorf("encode GitHub credential")
	}
	query := url.Values{}
	query.Set("repository", repository)
	if sandbox != "" {
		query.Set("sandbox", sandbox)
	}
	url := c.endpoint + "/api/v1/git-credentials?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create GitHub credential request")
	}
	req.Header.Set("Content-Type", "application/json")
	c.setHeaders(req)
	resp, err := clientWithoutRedirects(c.httpClient).Do(req)
	if err != nil {
		return fmt.Errorf("store GitHub credential: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("store GitHub credential failed with status %d", resp.StatusCode)
	}
	return nil
}

// DeleteGitCredential removes one repository credential at the selected scope.
func (c *Client) DeleteGitCredential(ctx context.Context, repository, sandbox string) error {
	if err := c.validateCredentialEndpoint(); err != nil {
		return err
	}
	query := url.Values{}
	query.Set("repository", repository)
	if sandbox != "" {
		query.Set("sandbox", sandbox)
	}
	url := c.endpoint + "/api/v1/git-credentials?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, url, nil)
	if err != nil {
		return fmt.Errorf("create GitHub credential removal request")
	}
	c.setHeaders(req)
	resp, err := clientWithoutRedirects(c.httpClient).Do(req)
	if err != nil {
		return fmt.Errorf("remove GitHub credential: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("remove GitHub credential failed with status %d", resp.StatusCode)
	}
	return nil
}

func (c *Client) validateCredentialEndpoint() error {
	return validateGatewayEndpoint(c.endpoint)
}

func validateGatewayEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("invalid gateway endpoint")
	}
	if u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("gateway endpoint must be an origin without user information, a query, fragment, or path prefix")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme != "http" {
		return fmt.Errorf("gateway endpoint must use HTTPS or explicit loopback HTTP")
	}
	host := strings.Trim(u.Hostname(), "[]")
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return fmt.Errorf("gateway endpoint must use HTTPS or explicit loopback HTTP")
	}
	return nil
}

func clientWithoutRedirects(source *http.Client) *http.Client {
	copy := *source
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy
}

// Upload streams a tar archive to the specified sandbox directory.
func (c *Client) Upload(ctx context.Context, id, destPath string, reader io.Reader) error {
	return c.upload(ctx, id, destPath, "", "", reader)
}

// UploadFile streams a single file to the exact destination path, renaming it when needed.
func (c *Client) UploadFile(ctx context.Context, id, destPath, archiveName string, reader io.Reader) error {
	return c.upload(ctx, id, destPath, "file", archiveName, reader)
}

// UploadDirectory streams a directory archive to the exact destination path.
func (c *Client) UploadDirectory(ctx context.Context, id, destPath, archiveName string, reader io.Reader) error {
	return c.upload(ctx, id, destPath, "directory", archiveName, reader)
}

func (c *Client) upload(ctx context.Context, id, destPath, mode, archiveName string, reader io.Reader) error {
	query := url.Values{"path": []string{destPath}}
	if mode != "" && archiveName != "" {
		query.Set(mode, archiveName)
	}
	reqURL := fmt.Sprintf(
		"%s/api/v1/sandboxes/%s/upload?%s",
		c.endpoint, url.PathEscape(id), query.Encode(),
	)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, reader)
	if err != nil {
		return fmt.Errorf("failed to create upload request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/x-tar")
	if c.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.namespace != "" {
		httpReq.Header.Set("X-Buddy-Namespace", c.namespace)
	}

	resp, err := c.streamClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("upload request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("upload failed with status %d: %s", resp.StatusCode, string(respBody))
	}
	return nil
}

// Download initiates streaming download of a tar archive from the specified sandbox directory.
func (c *Client) Download(ctx context.Context, id, srcPath string) (io.ReadCloser, error) {
	return c.download(ctx, id, srcPath, false)
}

// DownloadWorkspace streams the workspace root using root-relative archive paths.
func (c *Client) DownloadWorkspace(ctx context.Context, id string) (io.ReadCloser, error) {
	return c.download(ctx, id, "/workspace", true)
}

func (c *Client) download(ctx context.Context, id, srcPath string, workspaceRoot bool) (io.ReadCloser, error) {
	query := url.Values{"path": []string{srcPath}}
	if workspaceRoot {
		query.Set("workspaceRoot", "true")
	}
	reqURL := fmt.Sprintf(
		"%s/api/v1/sandboxes/%s/download?%s",
		c.endpoint, url.PathEscape(id), query.Encode(),
	)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create download request: %w", err)
	}
	if c.token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.namespace != "" {
		httpReq.Header.Set("X-Buddy-Namespace", c.namespace)
	}

	resp, err := c.streamClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("download request failed: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		defer func() { _ = resp.Body.Close() }()
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("download failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	return &downloadBody{ReadCloser: resp.Body, trailer: resp.Trailer}, nil
}

type downloadBody struct {
	io.ReadCloser
	trailer http.Header
	checked bool
}

func (b *downloadBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF && !b.checked {
		b.checked = true
		if streamErr := b.trailer.Get("X-Buddy-Stream-Error"); streamErr != "" {
			return n, fmt.Errorf("remote download stream failed: %s", streamErr)
		}
	}
	return n, err
}

// ListUsers returns all platform users (admin only).
func (c *Client) ListUsers(ctx context.Context) ([]apiv1.User, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/api/v1/admin/users", nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("list users failed with status %d: %s", resp.StatusCode, string(respBody))
	}
	var result struct {
		Items []apiv1.User `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode users response: %w", err)
	}
	return result.Items, nil
}

// RequestUserProvisioning asks Buddy to create a user with a generated personal namespace.
func (c *Client) RequestUserProvisioning(
	ctx context.Context, idempotencyKey, email, displayName string,
) (*apiv1.ProvisioningOperation, error) {
	payload := map[string]string{
		"email": email,
	}
	if strings.TrimSpace(displayName) != "" {
		payload["displayName"] = strings.TrimSpace(displayName)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode user provisioning request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint+"/api/v1/admin/users", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)
	req.Header.Set("Idempotency-Key", idempotencyKey)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request user provisioning: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("request user provisioning failed with status %d: %s", resp.StatusCode, string(respBody))
	}
	var operation apiv1.ProvisioningOperation
	if err := json.NewDecoder(resp.Body).Decode(&operation); err != nil {
		return nil, fmt.Errorf("decode user provisioning response: %w", err)
	}
	return &operation, nil
}

// GetProvisioning returns the current state of an administrator's user request.
func (c *Client) GetProvisioning(ctx context.Context, operationID string) (*apiv1.ProvisioningOperation, error) {
	path := c.endpoint + "/api/v1/admin/provisioning/" + url.PathEscape(operationID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get provisioning status: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("get provisioning status failed with status %d: %s", resp.StatusCode, string(respBody))
	}
	var operation apiv1.ProvisioningOperation
	if err := json.NewDecoder(resp.Body).Decode(&operation); err != nil {
		return nil, fmt.Errorf("decode provisioning status: %w", err)
	}
	return &operation, nil
}

// SetUserDisabled sets a user's disabled status (admin only).
func (c *Client) SetUserDisabled(ctx context.Context, userID string, disabled bool) error {
	body, err := json.Marshal(map[string]bool{"disabled": disabled})
	if err != nil {
		return fmt.Errorf("encode update user status: %w", err)
	}
	path := c.endpoint + "/api/v1/admin/users/" + url.PathEscape(userID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	c.setHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("update user status: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("update user status failed with status %d: %s", resp.StatusCode, string(respBody))
	}
	return nil
}

// SetUserRole updates a user's role (admin only).
func (c *Client) SetUserRole(ctx context.Context, userID, role string) error {
	body, err := json.Marshal(map[string]string{"role": role})
	if err != nil {
		return fmt.Errorf("encode update user role: %w", err)
	}
	path := c.endpoint + "/api/v1/admin/users/" + url.PathEscape(userID) + "/role"
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	c.setHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("update user role: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("update user role failed with status %d: %s", resp.StatusCode, string(respBody))
	}
	return nil
}

// IssueUserToken generates and returns a new login token for a user (admin only).
func (c *Client) IssueUserToken(ctx context.Context, userID string) (*apiv1.IssuedTokenResponse, error) {
	path := c.endpoint + "/api/v1/admin/users/" + url.PathEscape(userID) + "/tokens"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("issue user token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("issue user token failed with status %d: %s", resp.StatusCode, string(respBody))
	}
	var tokenResp apiv1.IssuedTokenResponse
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return nil, fmt.Errorf("decode issue token response: %w", err)
	}
	return &tokenResp, nil
}

// RevokeUserToken revokes an issued token for a user (admin only).
func (c *Client) RevokeUserToken(ctx context.Context, userID, tokenID string) error {
	path := c.endpoint + "/api/v1/admin/users/" + url.PathEscape(userID) + "/tokens/" + url.PathEscape(tokenID)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	c.setHeaders(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("revoke user token: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNoContent {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("revoke user token failed with status %d: %s", resp.StatusCode, string(respBody))
	}
	return nil
}

// ListUserSandboxes lists sandboxes belonging to a specific user (admin only).
func (c *Client) ListUserSandboxes(ctx context.Context, userID string) ([]apiv1.SandboxResponse, error) {
	reqURL := c.endpoint + "/api/v1/admin/users/" + url.PathEscape(userID) + "/sandboxes"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create http request: %w", err)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("list user sandboxes request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("list user sandboxes failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var result apiv1.ListSandboxesResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return result.Items, nil
}

// DeleteUserSandbox deletes a sandbox belonging to a specific user (admin only).
func (c *Client) DeleteUserSandbox(ctx context.Context, userID, sandboxName string) error {
	reqURL := c.endpoint + "/api/v1/admin/users/" + url.PathEscape(userID) + "/sandboxes/" + url.PathEscape(sandboxName)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, reqURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create http request: %w", err)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("delete user sandbox request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("delete user sandbox failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	return nil
}

func (c *Client) setHeaders(r *http.Request) {
	r.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.namespace != "" {
		r.Header.Set("X-Buddy-Namespace", c.namespace)
	}
}

func (c *Client) wsHeaders() http.Header {
	headers := http.Header{}
	if c.token != "" {
		headers.Set("Authorization", "Bearer "+c.token)
	}
	if c.namespace != "" {
		headers.Set("X-Buddy-Namespace", c.namespace)
	}
	return headers
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		body, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("failed to marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(body)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, bodyReader)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	c.setHeaders(httpReq)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s %s failed with status %d: %s", method, path, resp.StatusCode, string(respBody))
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("failed to decode response: %w", err)
		}
	}
	return nil
}

// ListNamespaces lists namespaces the authenticated user belongs to.
func (c *Client) ListNamespaces(ctx context.Context) ([]apiv1.NamespaceSummary, error) {
	var out apiv1.ListNamespacesResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/namespaces", nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// CreateNamespace reserves and provisions a new namespace owned by the authenticated user.
func (c *Client) CreateNamespace(
	ctx context.Context,
	displayName, idempotencyKey string,
) (*apiv1.NamespaceProvisioningResponse, error) {
	var out apiv1.NamespaceProvisioningResponse
	req := apiv1.CreateNamespaceRequest{
		DisplayName:    displayName,
		IdempotencyKey: idempotencyKey,
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/namespaces", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetNamespaceProvisioningStatus returns the status of a namespace provisioning operation.
func (c *Client) GetNamespaceProvisioningStatus(
	ctx context.Context,
	operationID string,
) (*apiv1.NamespaceProvisioningResponse, error) {
	var out apiv1.NamespaceProvisioningResponse
	path := "/api/v1/namespaces/provisioning/" + url.PathEscape(operationID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateNamespaceDisplayName updates a namespace display name.
func (c *Client) UpdateNamespaceDisplayName(
	ctx context.Context,
	namespace, displayName string,
) (*apiv1.NamespaceSummary, error) {
	var out apiv1.NamespaceSummary
	path := "/api/v1/namespaces/" + url.PathEscape(namespace)
	req := apiv1.UpdateNamespaceRequest{DisplayName: displayName}
	if err := c.doJSON(ctx, http.MethodPatch, path, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListNamespaceMembers lists members of a namespace.
func (c *Client) ListNamespaceMembers(ctx context.Context, namespace string) ([]apiv1.NamespaceMember, error) {
	var out apiv1.ListNamespaceMembersResponse
	path := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/members"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// UpdateNamespaceMemberRole updates a namespace member's role.
func (c *Client) UpdateNamespaceMemberRole(
	ctx context.Context,
	namespace, userID, role string,
) (*apiv1.NamespaceMember, error) {
	var out apiv1.NamespaceMember
	path := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/members/" + url.PathEscape(userID)
	req := apiv1.UpdateNamespaceMemberRoleRequest{Role: role}
	if err := c.doJSON(ctx, http.MethodPatch, path, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveNamespaceMember removes a member from a namespace.
func (c *Client) RemoveNamespaceMember(ctx context.Context, namespace, userID string) error {
	path := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/members/" + url.PathEscape(userID)
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil)
}

// CreateNamespaceInvitation creates an invitation for an email address to join a namespace.
func (c *Client) CreateNamespaceInvitation(
	ctx context.Context,
	namespace, email, role string,
) (*apiv1.CreateNamespaceInvitationResponse, error) {
	var out apiv1.CreateNamespaceInvitationResponse
	path := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/invitations"
	req := apiv1.CreateNamespaceInvitationRequest{Email: email, Role: role}
	if err := c.doJSON(ctx, http.MethodPost, path, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListNamespaceInvitations lists invitations for a namespace.
func (c *Client) ListNamespaceInvitations(ctx context.Context, namespace string) ([]apiv1.NamespaceInvitation, error) {
	var out apiv1.ListNamespaceInvitationsResponse
	path := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/invitations"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// RevokeNamespaceInvitation revokes a pending namespace invitation.
func (c *Client) RevokeNamespaceInvitation(ctx context.Context, namespace, invitationID string) error {
	path := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/invitations/" + url.PathEscape(invitationID)
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil)
}

// AcceptNamespaceInvitation accepts a namespace invitation token.
func (c *Client) AcceptNamespaceInvitation(
	ctx context.Context,
	token string,
) (*apiv1.NamespaceMembershipResponse, error) {
	var out apiv1.NamespaceMembershipResponse
	req := apiv1.AcceptNamespaceInvitationRequest{Token: token}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/invitations/accept", req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// NamespaceAuditListOptions filters namespace audit log queries.
type NamespaceAuditListOptions struct {
	Action       string
	ResourceType string
	ActorUserID  string
	Outcome      string
	Cursor       string
	Limit        int
}

// ListNamespaceAudit returns cursor-paginated audit events for a namespace.
func (c *Client) ListNamespaceAudit(
	ctx context.Context,
	namespace string,
	opts NamespaceAuditListOptions,
) (*apiv1.ListNamespaceAuditResponse, error) {
	q := url.Values{}
	if opts.Action != "" {
		q.Set("action", opts.Action)
	}
	if opts.ResourceType != "" {
		q.Set("resourceType", opts.ResourceType)
	}
	if opts.ActorUserID != "" {
		q.Set("actorUserId", opts.ActorUserID)
	}
	if opts.Outcome != "" {
		q.Set("outcome", opts.Outcome)
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	if opts.Limit > 0 {
		q.Set("limit", fmt.Sprintf("%d", opts.Limit))
	}
	path := "/api/v1/namespaces/" + url.PathEscape(namespace) + "/audit"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out apiv1.ListNamespaceAuditResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WSURL returns the WebSocket URL corresponding to an HTTP endpoint path.
func (c *Client) WSURL(path string) string {
	u := c.endpoint + path
	if strings.HasPrefix(u, "https://") {
		return "wss://" + strings.TrimPrefix(u, "https://")
	}
	return "ws://" + strings.TrimPrefix(u, "http://")
}
