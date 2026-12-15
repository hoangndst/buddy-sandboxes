package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func (c *Client) doJSONRequest(
	ctx context.Context,
	method, endpoint string,
	reqBody, out any,
	wantStatus int,
	actionName string,
) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal %s request: %w", actionName, err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return err
	}
	if reqBody != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != wantStatus {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s failed (status %d): %s", actionName, resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode %s response: %w", actionName, err)
		}
	}
	return nil
}

// CreateThread creates a persistent multi-turn agent thread.
func (c *Client) CreateThread(ctx context.Context, req *apiv1.CreateThreadRequest) (*apiv1.ThreadResponse, error) {
	var out apiv1.ThreadResponse
	endpoint := fmt.Sprintf("%s/api/v1/threads", c.endpoint)
	err := c.doJSONRequest(ctx, http.MethodPost, endpoint, req, &out, http.StatusCreated, "create thread")
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ListThreads lists threads in the active namespace.
func (c *Client) ListThreads(
	ctx context.Context,
	agentID, workspace, status string,
	limit, offset int,
) (*apiv1.ListThreadsResponse, error) {
	params := url.Values{}
	if agentID != "" {
		params.Set("agentId", agentID)
	}
	if workspace != "" {
		params.Set("workspace", workspace)
	}
	if status != "" {
		params.Set("status", status)
	}
	if limit > 0 {
		params.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		params.Set("offset", strconv.Itoa(offset))
	}
	endpoint := fmt.Sprintf("%s/api/v1/threads", c.endpoint)
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	return getJSONResource[apiv1.ListThreadsResponse](ctx, c, endpoint, "list threads")
}

// GetThread retrieves a thread and its ordered turns.
func (c *Client) GetThread(ctx context.Context, id string) (*apiv1.GetThreadResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/threads/%s", c.endpoint, url.PathEscape(id))
	return getJSONResource[apiv1.GetThreadResponse](ctx, c, endpoint, "get thread")
}

// UpdateThread updates a thread's title or status.
func (c *Client) UpdateThread(
	ctx context.Context,
	id string,
	req *apiv1.UpdateThreadRequest,
) (*apiv1.ThreadResponse, error) {
	var out apiv1.ThreadResponse
	endpoint := fmt.Sprintf("%s/api/v1/threads/%s", c.endpoint, url.PathEscape(id))
	if err := c.doJSONRequest(ctx, http.MethodPatch, endpoint, req, &out, http.StatusOK, "update thread"); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteThread deletes a thread.
func (c *Client) DeleteThread(ctx context.Context, id string) error {
	endpoint := fmt.Sprintf("%s/api/v1/threads/%s", c.endpoint, url.PathEscape(id))
	return c.doJSONRequest(ctx, http.MethodDelete, endpoint, nil, nil, http.StatusNoContent, "delete thread")
}

// ListAgentMemories lists persistent Agent Home memories for an agent.
func (c *Client) ListAgentMemories(
	ctx context.Context,
	agentID, workspace string,
	globalOnly bool,
) (*apiv1.ListAgentMemoriesResponse, error) {
	params := url.Values{}
	if workspace != "" {
		params.Set("workspace", workspace)
	}
	if globalOnly {
		params.Set("global", "true")
	}
	endpoint := fmt.Sprintf("%s/api/v1/agents/%s/memories", c.endpoint, url.PathEscape(agentID))
	if encoded := params.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	return getJSONResource[apiv1.ListAgentMemoriesResponse](ctx, c, endpoint, "list agent memories")
}

// PutAgentMemory upserts a persistent Agent Home memory key for an agent.
func (c *Client) PutAgentMemory(
	ctx context.Context,
	agentID string,
	req *apiv1.PutAgentMemoryRequest,
) (*apiv1.AgentMemoryResponse, error) {
	var out apiv1.AgentMemoryResponse
	endpoint := fmt.Sprintf("%s/api/v1/agents/%s/memories", c.endpoint, url.PathEscape(agentID))
	if err := c.doJSONRequest(ctx, http.MethodPut, endpoint, req, &out, http.StatusOK, "put agent memory"); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteAgentMemory removes a persistent Agent Home memory key.
func (c *Client) DeleteAgentMemory(ctx context.Context, agentID, key, workspace string) error {
	endpoint := fmt.Sprintf("%s/api/v1/agents/%s/memories/%s", c.endpoint, url.PathEscape(agentID), url.PathEscape(key))
	if workspace != "" {
		endpoint += "?workspace=" + url.QueryEscape(workspace)
	}
	return c.doJSONRequest(ctx, http.MethodDelete, endpoint, nil, nil, http.StatusNoContent, "delete agent memory")
}
