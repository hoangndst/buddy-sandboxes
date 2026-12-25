package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"

	apiv1 "github.com/hoangndst/buddy-sandboxes/pkg/api/v1"
)

// CreateSchedule creates a namespace-scoped schedule.
func (c *Client) CreateSchedule(
	ctx context.Context,
	req *apiv1.CreateScheduleRequest,
) (*apiv1.ScheduleResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules", c.endpoint)
	return doScheduleJSON[apiv1.ScheduleResponse](
		ctx, c, http.MethodPost, endpoint, req, "create schedule",
		http.StatusCreated, http.StatusOK,
	)
}

// ListSchedules retrieves all schedules in the active namespace.
func (c *Client) ListSchedules(ctx context.Context) (*apiv1.ListSchedulesResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules", c.endpoint)
	return getJSONResource[apiv1.ListSchedulesResponse](ctx, c, endpoint, "list schedules")
}

// GetSchedule retrieves a schedule by ID in the active namespace.
func (c *Client) GetSchedule(ctx context.Context, id string) (*apiv1.ScheduleResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules/%s", c.endpoint, url.PathEscape(id))
	return getJSONResource[apiv1.ScheduleResponse](ctx, c, endpoint, "get schedule")
}

// UpdateSchedule partially updates an existing schedule by ID.
func (c *Client) UpdateSchedule(
	ctx context.Context,
	id string,
	req *apiv1.UpdateScheduleRequest,
) (*apiv1.ScheduleResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules/%s", c.endpoint, url.PathEscape(id))
	return doJSONRequest[apiv1.ScheduleResponse](ctx, c, http.MethodPatch, endpoint, req, http.StatusOK, "update schedule")
}

// DeleteSchedule deletes a schedule by ID in the active namespace.
func (c *Client) DeleteSchedule(ctx context.Context, id string) error {
	endpoint := fmt.Sprintf("%s/api/v1/schedules/%s", c.endpoint, url.PathEscape(id))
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
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("delete schedule failed (status %d): %s", resp.StatusCode, string(respBody))
	}
	return nil
}

// TriggerSchedule triggers an immediate run of a schedule by ID.
func (c *Client) TriggerSchedule(ctx context.Context, id string) (*apiv1.TaskResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules/%s/trigger", c.endpoint, url.PathEscape(id))
	return doScheduleJSON[apiv1.TaskResponse](
		ctx, c, http.MethodPost, endpoint, nil, "trigger schedule",
		http.StatusOK, http.StatusCreated, http.StatusAccepted,
	)
}

func doScheduleJSON[T any](
	ctx context.Context,
	c *Client,
	method, endpoint string,
	payload any,
	actionName string,
	wantStatuses ...int,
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

	matched := false
	for _, status := range wantStatuses {
		if resp.StatusCode == status {
			matched = true
			break
		}
	}
	if !matched {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("%s failed (status %d): %s", actionName, resp.StatusCode, string(respBody))
	}

	var result T
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode %s response: %w", actionName, err)
	}
	return &result, nil
}
