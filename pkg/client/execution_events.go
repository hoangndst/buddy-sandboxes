package client

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ExecutionEvent represents a single structured event streamed over SSE from an execution.
type ExecutionEvent struct {
	Seq  int             `json:"seq"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
	TS   string          `json:"ts,omitempty"`
}

// ExecutionInputRequest submits a user decision or elicitation answers for a waiting execution.
type ExecutionInputRequest struct {
	RequestID string         `json:"request_id"`
	Decision  string         `json:"decision,omitempty"`
	Answers   map[string]any `json:"answers,omitempty"`
	Message   string         `json:"message,omitempty"`
}

// ExecutionInputResponse describes how the gateway accepted the input response.
type ExecutionInputResponse struct {
	ExecutionID string `json:"execution_id"`
	RequestID   string `json:"request_id"`
	Status      string `json:"status"`
	Mode        string `json:"mode"`
}

// SubmitExecutionInput sends a decision or answers to POST /api/v1/executions/{id}/input.
func (c *Client) SubmitExecutionInput(
	ctx context.Context,
	executionID string,
	req ExecutionInputRequest,
) (*ExecutionInputResponse, error) {
	endpoint := fmt.Sprintf("%s/api/v1/executions/%s/input", c.endpoint, url.PathEscape(executionID))
	return doJSONRequest[ExecutionInputResponse](
		ctx, c, http.MethodPost, endpoint, req, http.StatusAccepted, "submit execution input",
	)
}

// StreamExecutionEvents streams structured events from GET /api/v1/executions/{id}/events via SSE.
func (c *Client) StreamExecutionEvents(
	ctx context.Context,
	executionID string,
	lastSeq int,
	onEvent func(ExecutionEvent) error,
) error {
	endpoint := fmt.Sprintf("%s/api/v1/executions/%s/events", c.endpoint, url.PathEscape(executionID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	c.setHeaders(req)
	req.Header.Set("Accept", "text/event-stream")
	if lastSeq > 0 {
		req.Header.Set("Last-Event-ID", strconv.Itoa(lastSeq))
	}

	httpClient := &http.Client{Transport: c.httpClient.Transport}
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("stream execution events failed (status %d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return readSSEStream(resp.Body, onEvent)
}

func readSSEStream(r io.Reader, onEvent func(ExecutionEvent) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	var eventID int
	var eventType string
	var dataLines []string

	dispatch := func() error {
		if len(dataLines) == 0 {
			eventType = ""
			return nil
		}
		payload := strings.Join(dataLines, "\n")
		dataLines = nil
		ev := ExecutionEvent{
			Seq:  eventID,
			Type: eventType,
			Data: json.RawMessage(payload),
		}
		var envelope struct {
			Seq  int             `json:"seq"`
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
			TS   string          `json:"ts"`
		}
		if json.Unmarshal([]byte(payload), &envelope) == nil && len(envelope.Data) > 0 && envelope.Type != "" {
			if envelope.Seq > 0 {
				ev.Seq = envelope.Seq
			}
			ev.Type = envelope.Type
			ev.Data = envelope.Data
			ev.TS = envelope.TS
		}
		eventType = ""
		if onEvent != nil {
			return onEvent(ev)
		}
		return nil
	}

	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if derr := dispatch(); derr != nil {
					return derr
				}
			case strings.HasPrefix(line, ":"):
			case strings.HasPrefix(line, "id:"):
				if n, convErr := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "id:"))); convErr == nil {
					eventID = n
				}
			case strings.HasPrefix(line, "event:"):
				eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				dataLines = append(dataLines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			}
		}
		if err != nil {
			if err == io.EOF {
				return dispatch()
			}
			return err
		}
	}
}
