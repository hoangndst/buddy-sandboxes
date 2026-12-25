package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// CreateScheduleRequest defines the payload for POST /api/v1/schedules.
type CreateScheduleRequest struct {
	Name                    string  `json:"name"`
	CronExpr                string  `json:"cronExpr"`
	Timezone                string  `json:"timezone,omitempty"`
	AgentID                 string  `json:"agentId"`
	ThreadID                *string `json:"threadId,omitempty"`
	WorkspaceName           string  `json:"workspaceName,omitempty"`
	Prompt                  string  `json:"prompt"`
	ConcurrencyPolicy       string  `json:"concurrencyPolicy,omitempty"`
	StartingDeadlineSeconds *int    `json:"startingDeadlineSeconds,omitempty"`
	PreWakeSeconds          *int    `json:"preWakeSeconds,omitempty"`
	Suspended               *bool   `json:"suspended,omitempty"`
}

// UpdateScheduleRequest defines the payload for PATCH /api/v1/schedules/{id}.
type UpdateScheduleRequest struct {
	Name                    *string `json:"name,omitempty"`
	CronExpr                *string `json:"cronExpr,omitempty"`
	Timezone                *string `json:"timezone,omitempty"`
	AgentID                 *string `json:"agentId,omitempty"`
	ThreadID                *string `json:"threadId,omitempty"`
	WorkspaceName           *string `json:"workspaceName,omitempty"`
	Prompt                  *string `json:"prompt,omitempty"`
	ConcurrencyPolicy       *string `json:"concurrencyPolicy,omitempty"`
	StartingDeadlineSeconds *int    `json:"startingDeadlineSeconds,omitempty"`
	PreWakeSeconds          *int    `json:"preWakeSeconds,omitempty"`
	Suspended               *bool   `json:"suspended,omitempty"`
}

// Schedule represents a scheduled cron task resource returned by /api/v1/schedules.
type Schedule struct {
	ID                      string     `json:"id"`
	Namespace               string     `json:"namespace"`
	UserID                  *string    `json:"userId,omitempty"`
	Name                    string     `json:"name"`
	CronExpr                string     `json:"cronExpr"`
	Timezone                string     `json:"timezone"`
	AgentID                 string     `json:"agentId"`
	ThreadID                *string    `json:"threadId,omitempty"`
	WorkspaceName           string     `json:"workspaceName,omitempty"`
	Prompt                  string     `json:"prompt"`
	ConcurrencyPolicy       string     `json:"concurrencyPolicy"`
	StartingDeadlineSeconds *int       `json:"startingDeadlineSeconds,omitempty"`
	PreWakeSeconds          int        `json:"preWakeSeconds"`
	Suspended               bool       `json:"suspended"`
	NextRunAt               time.Time  `json:"nextRunAt"`
	PreWakeAt               *time.Time `json:"preWakeAt,omitempty"`
	LastRunAt               *time.Time `json:"lastRunAt,omitempty"`
	LastTaskID              *string    `json:"lastTaskId,omitempty"`
	CreatedAt               time.Time  `json:"createdAt"`
	UpdatedAt               time.Time  `json:"updatedAt"`
}

// ListSchedulesResponse represents the response from GET /api/v1/schedules.
type ListSchedulesResponse struct {
	Items []Schedule `json:"items"`
}

// TriggerScheduleResponse represents the response from POST /api/v1/schedules/{id}/trigger.
type TriggerScheduleResponse struct {
	ID         string `json:"id,omitempty"`
	TaskID     string `json:"taskId,omitempty"`
	ScheduleID string `json:"scheduleId,omitempty"`
	Status     string `json:"status,omitempty"`
}

// CreateSchedule creates a namespace-scoped schedule.
func (c *Client) CreateSchedule(ctx context.Context, req *CreateScheduleRequest) (*Schedule, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules", c.endpoint)
	return doScheduleJSON[Schedule](
		ctx, c, http.MethodPost, endpoint, req, "create schedule",
		http.StatusCreated, http.StatusOK,
	)
}

// ListSchedules retrieves all schedules in the active namespace.
func (c *Client) ListSchedules(ctx context.Context) (*ListSchedulesResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules", c.endpoint)
	return getJSONResource[ListSchedulesResponse](ctx, c, endpoint, "list schedules")
}

// GetSchedule retrieves a schedule by ID in the active namespace.
func (c *Client) GetSchedule(ctx context.Context, id string) (*Schedule, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules/%s", c.endpoint, url.PathEscape(id))
	return getJSONResource[Schedule](ctx, c, endpoint, "get schedule")
}

// UpdateSchedule partially updates an existing schedule by ID.
func (c *Client) UpdateSchedule(ctx context.Context, id string, req *UpdateScheduleRequest) (*Schedule, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules/%s", c.endpoint, url.PathEscape(id))
	return doJSONRequest[Schedule](ctx, c, http.MethodPatch, endpoint, req, http.StatusOK, "update schedule")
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
func (c *Client) TriggerSchedule(ctx context.Context, id string) (*TriggerScheduleResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/schedules/%s/trigger", c.endpoint, url.PathEscape(id))
	return doScheduleJSON[TriggerScheduleResponse](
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
