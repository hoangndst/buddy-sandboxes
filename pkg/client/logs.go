package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// LogOptions configures log retrieval.
type LogOptions struct {
	Follow     bool
	Previous   bool
	TailLines  int
	Timestamps bool
	Container  string
}

// StreamLogs streams or fetches logs from the sandbox container.
func (c *Client) StreamLogs(ctx context.Context, id string, opts LogOptions, out io.Writer) error {
	q := url.Values{}
	q.Set("follow", strconv.FormatBool(opts.Follow))
	if opts.Previous {
		q.Set("previous", "true")
	}
	if opts.TailLines > 0 {
		q.Set("tailLines", strconv.Itoa(opts.TailLines))
	}
	if opts.Timestamps {
		q.Set("timestamps", "true")
	}
	if opts.Container != "" {
		q.Set("container", opts.Container)
	}

	logPath := fmt.Sprintf("/api/v1/sandboxes/%s/logs?%s", url.PathEscape(id), q.Encode())
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+logPath, nil)
	if err != nil {
		return fmt.Errorf("failed to create logs request: %w", err)
	}
	c.setHeaders(httpReq)

	clientToUse := c.httpClient
	if opts.Follow {
		clientToUse = c.streamClient
	}

	resp, err := clientToUse.Do(httpReq)
	if err != nil {
		return fmt.Errorf("logs request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("logs request failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	_, err = io.Copy(out, resp.Body)
	return err
}

// GetSandboxDiagnostics retrieves container runtime states and recent pod events for a sandbox.
func (c *Client) GetSandboxDiagnostics(
	ctx context.Context, namespace, name string,
) (*apiv1.SandboxDiagnosticsResponse, error) {
	reqURL := fmt.Sprintf("%s/api/v1/sandboxes/%s/diagnostics", c.endpoint, url.PathEscape(name))
	if namespace != "" {
		q := url.Values{}
		q.Set("namespace", namespace)
		reqURL += "?" + q.Encode()
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create diagnostics request: %w", err)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("diagnostics request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("diagnostics request failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	var diag apiv1.SandboxDiagnosticsResponse
	if err := json.NewDecoder(resp.Body).Decode(&diag); err != nil {
		return nil, fmt.Errorf("failed to decode diagnostics response: %w", err)
	}
	return &diag, nil
}
