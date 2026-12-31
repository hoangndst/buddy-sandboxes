package gateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// DefaultRunnerControlPort is the default TCP port for buddy-runner's direct mTLS control server.
const DefaultRunnerControlPort = 9095

// RunnerControlFile represents a single file written via POST /v1/files.
type RunnerControlFile struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	Mode    string `json:"mode,omitempty"`
}

// errRunnerExecNotStarted marks ExecStream failures that happened before the remote command started.
var errRunnerExecNotStarted = errors.New("runner exec not started")

type runnerControlHTTPError struct {
	path   string
	status int
	body   string
}

func (e *runnerControlHTTPError) Error() string {
	return fmt.Sprintf("runner control %s returned HTTP %d: %s", e.path, e.status, e.body)
}

func isRunnerControlTransportError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var httpErr *runnerControlHTTPError
	return !errors.As(err, &httpErr)
}

type runnerControlExecEvent struct {
	Type string `json:"type"`
	Data []byte `json:"data,omitempty"`
	Code int    `json:"code,omitempty"`
	Err  string `json:"err,omitempty"`
}

// RunnerControlClient calls buddy-runner's direct mTLS HTTP/NDJSON control server over keep-alive connections.
type RunnerControlClient struct {
	httpClient *http.Client
}

func newRunnerControlHTTPClient(tlsCfg *tls.Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: tlsCfg,
			DialContext: (&net.Dialer{
				Timeout:   2 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			MaxIdleConns:        128,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
		},
	}
}

// NewRunnerControlClient constructs a RunnerControlClient with a keep-alive mTLS transport.
func NewRunnerControlClient(tlsCfg *tls.Config) *RunnerControlClient {
	return &RunnerControlClient{
		httpClient: newRunnerControlHTTPClient(tlsCfg),
	}
}

func (c *RunnerControlClient) doJSON(ctx context.Context, baseURL, path string, reqBody, respBody any) (retErr error) {
	start := time.Now()
	defer func() {
		telemetry.RecordRunnerControl(path, time.Since(start), retErr)
	}()
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	url := strings.TrimRight(baseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &runnerControlHTTPError{path: path, status: resp.StatusCode, body: strings.TrimSpace(string(msg))}
	}
	if respBody != nil {
		if err := json.NewDecoder(resp.Body).Decode(respBody); err != nil && !errors.Is(err, io.EOF) {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}

// WriteFiles writes one or more files atomically under /run/buddy in a single HTTP request.
func (c *RunnerControlClient) WriteFiles(ctx context.Context, baseURL string, files []RunnerControlFile) error {
	return c.doJSON(ctx, baseURL, "/v1/files", map[string]any{"files": files}, nil)
}

// FinishSnapshot collects result.json and optional git diff stat/patch in a single HTTP request.
func (c *RunnerControlClient) FinishSnapshot(
	ctx context.Context,
	baseURL, resultFile, workDir string,
	includeDiff bool,
) (runnerFinishSnapshot, error) {
	var snap runnerFinishSnapshot
	payload := map[string]any{
		"resultFile":  resultFile,
		"workDir":     workDir,
		"includeDiff": includeDiff,
	}
	if err := c.doJSON(ctx, baseURL, "/v1/finish-snapshot", payload, &snap); err != nil {
		return runnerFinishSnapshot{}, err
	}
	return snap, nil
}

// Stop sends a stop request for a running buddy-runner session ID.
func (c *RunnerControlClient) Stop(ctx context.Context, baseURL, sessionID string) error {
	return c.doJSON(ctx, baseURL, "/v1/stop", map[string]string{"sessionId": sessionID}, nil)
}

// WriteStdin writes bytes to an active interactive exec session's stdin pipe via POST /v1/stdin.
func (c *RunnerControlClient) WriteStdin(ctx context.Context, baseURL, execID string, data []byte, closeStdin bool) error {
	payload := map[string]any{
		"execId": execID,
		"data":   data,
		"close":  closeStdin,
	}
	return c.doJSON(ctx, baseURL, "/v1/stdin", payload, nil)
}

// ExecStream executes a command via POST /v1/exec and streams NDJSON stdout/stderr frames until exit.
func (c *RunnerControlClient) ExecStream(
	ctx context.Context,
	baseURL string,
	command []string,
	workDir string,
	stdin []byte,
	stdout, stderr io.Writer,
) (int, error) {
	return c.execStreamRequest(ctx, baseURL, map[string]any{
		"command": command,
		"workDir": workDir,
		"stdin":   stdin,
	}, "", nil, stdout, stderr)
}

// ExecStreamWithStdin executes an interactive command via POST /v1/exec and forwards stdinR chunks via POST /v1/stdin.
func (c *RunnerControlClient) ExecStreamWithStdin(
	ctx context.Context,
	baseURL, execID string,
	command []string,
	workDir string,
	stdinR io.Reader,
	stdout, stderr io.Writer,
) (int, error) {
	return c.execStreamRequest(ctx, baseURL, map[string]any{
		"command":     command,
		"workDir":     workDir,
		"execId":      execID,
		"interactive": stdinR != nil && execID != "",
	}, execID, stdinR, stdout, stderr)
}

func (c *RunnerControlClient) execStreamRequest(
	ctx context.Context,
	baseURL string,
	body map[string]any,
	execID string,
	stdinR io.Reader,
	stdout, stderr io.Writer,
) (exitCode int, retErr error) {
	start := time.Now()
	defer func() {
		telemetry.RecordRunnerControl("/v1/exec", time.Since(start), retErr)
	}()
	raw, err := json.Marshal(body)
	if err != nil {
		return 1, fmt.Errorf("%w: marshal exec request: %w", errRunnerExecNotStarted, err)
	}
	url := strings.TrimRight(baseURL, "/") + "/v1/exec"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return 1, fmt.Errorf("%w: %w", errRunnerExecNotStarted, err)
	}
	req.Header.Set("Content-Type", "application/json")
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(req.Header))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 1, fmt.Errorf("%w: %w", errRunnerExecNotStarted, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return 1, fmt.Errorf("%w: %w", errRunnerExecNotStarted, &runnerControlHTTPError{
			path:   "/v1/exec",
			status: resp.StatusCode,
			body:   strings.TrimSpace(string(msg)),
		})
	}

	forwardCtx, cancelForward := context.WithCancel(ctx)
	defer cancelForward()
	if stdinR != nil && execID != "" {
		go c.forwardStdin(forwardCtx, baseURL, execID, stdinR)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		var ev runnerControlExecEvent
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			return 1, fmt.Errorf("decode exec event: %w", err)
		}
		switch ev.Type {
		case "stdout":
			if stdout != nil && len(ev.Data) > 0 {
				_, _ = stdout.Write(ev.Data)
			}
		case "stderr":
			if stderr != nil && len(ev.Data) > 0 {
				_, _ = stderr.Write(ev.Data)
			}
		case "exit":
			if ev.Err != "" {
				return ev.Code, errors.New(ev.Err)
			}
			return ev.Code, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return 1, err
	}
	return 1, errors.New("runner control stream closed before exit event")
}

func (c *RunnerControlClient) forwardStdin(ctx context.Context, baseURL, execID string, src io.Reader) {
	buf := make([]byte, 32*1024)
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			if err := c.WriteStdin(ctx, baseURL, execID, chunk, false); err != nil {
				return
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) && ctx.Err() == nil {
				_ = c.WriteStdin(ctx, baseURL, execID, nil, true)
			}
			return
		}
	}
}
