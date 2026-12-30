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

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

func getJSONResource[T any](ctx context.Context, c *Client, endpoint, actionName string) (*T, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("%s failed (status %d): %s", actionName, resp.StatusCode, string(respBody))
	}

	var result T
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode %s response: %w", actionName, err)
	}
	return &result, nil
}

// CreateTask submits an autonomous task with client idempotency key.
func (c *Client) CreateTask(
	ctx context.Context,
	idempotencyKey string,
	req *apiv1.CreateTaskRequest,
) (*apiv1.TaskResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal create task request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/api/v1/tasks", c.endpoint)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		httpReq.Header.Set("Idempotency-Key", idempotencyKey)
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("create task failed (status %d): %s", resp.StatusCode, string(respBody))
	}

	var taskResp apiv1.TaskResponse
	if err := json.NewDecoder(resp.Body).Decode(&taskResp); err != nil {
		return nil, fmt.Errorf("decode create task response: %w", err)
	}
	return &taskResp, nil
}

// GetTask retrieves task details by ID.
func (c *Client) GetTask(ctx context.Context, taskID string) (*apiv1.TaskResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/tasks/%s", c.endpoint, url.PathEscape(taskID))
	return getJSONResource[apiv1.TaskResponse](ctx, c, endpoint, "get task")
}

// TaskListOptions defines query and pagination options when listing tasks.
type TaskListOptions struct {
	Namespace string
	Workspace string
	Status    string
	Limit     int
	Offset    int
}

// ListTasksWithOptions retrieves a single page of tasks matching the specified options.
func (c *Client) ListTasksWithOptions(ctx context.Context, opts TaskListOptions) (*apiv1.ListTasksResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/tasks", c.endpoint)
	params := url.Values{}
	if opts.Namespace != "" {
		params.Set("namespace", opts.Namespace)
	}
	if opts.Workspace != "" {
		params.Set("workspace", opts.Workspace)
	}
	if opts.Status != "" {
		params.Set("status", opts.Status)
	}
	if opts.Limit > 0 {
		params.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Offset > 0 {
		params.Set("offset", strconv.Itoa(opts.Offset))
	}
	if len(params) > 0 {
		endpoint = fmt.Sprintf("%s?%s", endpoint, params.Encode())
	}
	return getJSONResource[apiv1.ListTasksResponse](ctx, c, endpoint, "list tasks")
}

// ListTasks lists tasks with optional query filters, automatically retrieving subsequent pages
// to return all matching tasks.
func (c *Client) ListTasks(ctx context.Context, namespace, workspace, status string) (*apiv1.ListTasksResponse, error) {
	return c.ListAllTasks(ctx, TaskListOptions{
		Namespace: namespace,
		Workspace: workspace,
		Status:    status,
	})
}

// ListAllTasks retrieves all tasks matching the specified options by paginating through subsequent pages.
func (c *Client) ListAllTasks(ctx context.Context, opts TaskListOptions) (*apiv1.ListTasksResponse, error) {
	pageSize := opts.Limit
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 50
	}
	opts.Limit = pageSize
	opts.Offset = 0

	var allTasks []apiv1.TaskResponse
	for {
		resp, err := c.ListTasksWithOptions(ctx, opts)
		if err != nil {
			return nil, err
		}
		allTasks = append(allTasks, resp.Tasks...)
		if len(resp.Tasks) < pageSize {
			break
		}
		opts.Offset += len(resp.Tasks)
	}

	return &apiv1.ListTasksResponse{Tasks: allTasks}, nil
}

// CancelTask cancels an active task.
func (c *Client) CancelTask(ctx context.Context, taskID string) error {
	endpoint := fmt.Sprintf("%s/api/v1/tasks/%s/cancel", c.endpoint, url.PathEscape(taskID))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return err
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("cancel task failed (status %d): %s", resp.StatusCode, string(respBody))
	}
	return nil
}

// GetExecution retrieves execution attempt details.
func (c *Client) GetExecution(ctx context.Context, executionID string) (*apiv1.ExecutionResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/executions/%s", c.endpoint, url.PathEscape(executionID))
	return getJSONResource[apiv1.ExecutionResponse](ctx, c, endpoint, "get execution")
}

// ListExecutions lists execution attempts for a task.
func (c *Client) ListExecutions(ctx context.Context, taskID string) (*apiv1.ListExecutionsResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/tasks/%s/executions", c.endpoint, url.PathEscape(taskID))
	return getJSONResource[apiv1.ListExecutionsResponse](ctx, c, endpoint, "list executions")
}

// GetExecutionLogs retrieves the execution logs as text.
func (c *Client) GetExecutionLogs(ctx context.Context, executionID string) (string, error) {
	endpoint := fmt.Sprintf("%s/api/v1/executions/%s/logs", c.endpoint, url.PathEscape(executionID))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("get execution logs failed (status %d): %s", resp.StatusCode, string(respBody))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read execution logs: %w", err)
	}
	return string(body), nil
}

func doJSONRequest[T any](
	ctx context.Context, c *Client, method, endpoint string, payload any, wantStatus int, actionName string,
) (*T, error) {
	var bodyReader io.Reader
	if payload != nil {
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal %s request: %w", actionName, err)
		}
		bodyReader = bytes.NewReader(body)
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != wantStatus {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("%s failed (status %d): %s", actionName, resp.StatusCode, string(respBody))
	}

	var result T
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode %s response: %w", actionName, err)
	}
	return &result, nil
}

// CreateAgent registers an agent configuration.
func (c *Client) CreateAgent(ctx context.Context, req *apiv1.CreateAgentRequest) (*apiv1.AgentResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/agents", c.endpoint)
	return doJSONRequest[apiv1.AgentResponse](ctx, c, http.MethodPost, endpoint, req, http.StatusCreated, "create agent")
}

// GetAgent retrieves an agent by ID.
func (c *Client) GetAgent(ctx context.Context, agentID string) (*apiv1.AgentResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/agents/%s", c.endpoint, url.PathEscape(agentID))
	return getJSONResource[apiv1.AgentResponse](ctx, c, endpoint, "get agent")
}

// ListAgents retrieves all visible agents.
func (c *Client) ListAgents(ctx context.Context) (*apiv1.ListAgentsResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/agents", c.endpoint)
	return getJSONResource[apiv1.ListAgentsResponse](ctx, c, endpoint, "list agents")
}

// UpdateAgent partially updates an existing agent.
func (c *Client) UpdateAgent(
	ctx context.Context, agentID string, req *apiv1.UpdateAgentRequest,
) (*apiv1.AgentResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/agents/%s", c.endpoint, url.PathEscape(agentID))
	return doJSONRequest[apiv1.AgentResponse](ctx, c, http.MethodPatch, endpoint, req, http.StatusOK, "update agent")
}

// DeleteAgent deletes an unreferenced agent or soft-disables a referenced agent.
func (c *Client) DeleteAgent(ctx context.Context, agentID string) error {
	endpoint := fmt.Sprintf("%s/api/v1/agents/%s", c.endpoint, url.PathEscape(agentID))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, endpoint, nil)
	if err != nil {
		return err
	}
	c.setHeaders(httpReq)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("delete agent failed (status %d): %s", resp.StatusCode, string(respBody))
	}
	return nil
}
