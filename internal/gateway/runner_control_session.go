package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const runnerControlCacheTTL = 15 * time.Minute

type staticRunnerRef struct {
	namespace string
	podName   string
}

func (r *staticRunnerRef) PodName() string     { return r.podName }
func (r *staticRunnerRef) SandboxName() string { return "" }
func (r *staticRunnerRef) Namespace() string   { return r.namespace }
func (r *staticRunnerRef) Release(context.Context, int, int, bool) error {
	return nil
}

type runnerControlEndpoint struct {
	baseURL    string
	podUID     string
	httpClient *http.Client
	expiresAt  time.Time
}

func (ep runnerControlEndpoint) client() *RunnerControlClient {
	return &RunnerControlClient{httpClient: ep.httpClient}
}

func (ep runnerControlEndpoint) closeIdle() {
	if ep.httpClient == nil {
		return
	}
	if tr, ok := ep.httpClient.Transport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
}

type runnerControlCache struct {
	mu      sync.RWMutex
	entries map[string]runnerControlEndpoint
	flight  singleflight.Group
}

func (c *runnerControlCache) get(key, podUID string) (runnerControlEndpoint, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.entries == nil {
		return runnerControlEndpoint{}, false
	}
	ep, ok := c.entries[key]
	if !ok || (podUID != "" && ep.podUID != podUID) || time.Now().After(ep.expiresAt) {
		return runnerControlEndpoint{}, false
	}
	return ep, true
}

func (c *runnerControlCache) set(key string, ep runnerControlEndpoint) {
	now := time.Now()
	ep.expiresAt = now.Add(runnerControlCacheTTL)
	var stale []runnerControlEndpoint
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]runnerControlEndpoint)
	}
	for k, v := range c.entries {
		if now.After(v.expiresAt) {
			stale = append(stale, v)
			delete(c.entries, k)
		}
	}
	if prev, ok := c.entries[key]; ok {
		stale = append(stale, prev)
	}
	c.entries[key] = ep
	c.mu.Unlock()
	for _, s := range stale {
		s.closeIdle()
	}
}

func (c *runnerControlCache) deleteIfMatch(key string, target runnerControlEndpoint) {
	c.mu.Lock()
	ep, ok := c.entries[key]
	if !ok || ep.podUID != target.podUID || ep.httpClient != target.httpClient {
		c.mu.Unlock()
		return
	}
	delete(c.entries, key)
	c.mu.Unlock()
	ep.closeIdle()
}

func compactJSON(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func (d *TaskDispatcher) getRunnerCA() (*RunnerCA, error) {
	d.runnerCAInitOnce.Do(func() {
		if d.runnerCA == nil {
			d.runnerCA, d.runnerCAErr = NewRunnerCA()
		}
	})
	return d.runnerCA, d.runnerCAErr
}

func (d *TaskDispatcher) streamHarnessNoInput(
	ctx context.Context,
	runner RunnerInstance,
	cmd []string,
	stdout, stderr io.Writer,
) (int, error) {
	ep, ok, err := d.ensureRunnerControl(ctx, runner)
	if err != nil {
		return 1, err
	}
	if ok {
		code, execErr := ep.client().ExecStream(ctx, ep.baseURL, cmd, "", nil, stdout, stderr)
		if execErr != nil && errors.Is(execErr, errRunnerExecNotStarted) && isRunnerControlTransportError(execErr) {
			d.controlCache.deleteIfMatch(runner.Namespace()+"/"+runner.PodName(), ep)
		}
		return code, execErr
	}
	return d.executor.StreamExec(ctx, runner.Namespace(), runner.PodName(), cmd, false, nil, stdout, stderr, nil)
}

func (d *TaskDispatcher) streamHarnessWithInput(
	ctx context.Context,
	runner RunnerInstance,
	execID string,
	cmd []string,
	stdinR io.Reader,
	stdout, stderr io.Writer,
) (int, error) {
	ep, ok, err := d.ensureRunnerControl(ctx, runner)
	if err != nil {
		return 1, err
	}
	if ok {
		code, execErr := ep.client().ExecStreamWithStdin(ctx, ep.baseURL, execID, cmd, "", stdinR, stdout, stderr)
		if execErr != nil && errors.Is(execErr, errRunnerExecNotStarted) && isRunnerControlTransportError(execErr) {
			d.controlCache.deleteIfMatch(runner.Namespace()+"/"+runner.PodName(), ep)
		}
		return code, execErr
	}
	return d.executor.StreamExec(ctx, runner.Namespace(), runner.PodName(), cmd, false, stdinR, stdout, stderr, nil)
}

// ensureRunnerControl resolves or bootstraps the mTLS control endpoint for a runner pod.
// It returns (zero, false, nil) only when d.client or pod.Status.PodIP is unavailable so
// unit tests using a mock StreamExec without a real PodIP continue to work.
// When a real pod with PodIP fails mTLS CA init or bootstrap, it returns a non-nil error.
func (d *TaskDispatcher) ensureRunnerControl(ctx context.Context, runner RunnerInstance) (runnerControlEndpoint, bool, error) {
	if d.client == nil || d.executor == nil || runner == nil {
		return runnerControlEndpoint{}, false, nil
	}
	ns := runner.Namespace()
	podName := runner.PodName()
	if ns == "" || podName == "" {
		return runnerControlEndpoint{}, false, nil
	}
	key := ns + "/" + podName

	var pod corev1.Pod
	getCtx, getCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	err := d.client.Get(getCtx, client.ObjectKey{Namespace: ns, Name: podName}, &pod)
	getCancel()
	podIP := strings.TrimSpace(pod.Status.PodIP)
	if err != nil || podIP == "" {
		return runnerControlEndpoint{}, false, nil
	}
	podUID := string(pod.UID)
	if ep, ok := d.controlCache.get(key, podUID); ok {
		return ep, true, nil
	}

	v, err, _ := d.controlCache.flight.Do(key+"/"+podUID, func() (any, error) {
		if ep, ok := d.controlCache.get(key, podUID); ok {
			return ep, nil
		}
		ca, caErr := d.getRunnerCA()
		if caErr != nil {
			return runnerControlEndpoint{}, fmt.Errorf("init runner CA: %w", caErr)
		}
		bundleJSON, tlsCfg, issueErr := ca.IssueServerBundle(podIP)
		if issueErr != nil {
			return runnerControlEndpoint{}, fmt.Errorf("issue runner server bundle: %w", issueErr)
		}
		bootPayload, compactErr := compactJSON(bundleJSON)
		if compactErr != nil {
			return runnerControlEndpoint{}, fmt.Errorf("compact runner mTLS bundle: %w", compactErr)
		}

		baseURL := "https://" + net.JoinHostPort(podIP, strconv.Itoa(DefaultRunnerControlPort))

		bootCtx, bootCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer bootCancel()
		var bootStderr bytes.Buffer
		code, bootErr := d.executor.StreamExec(
			bootCtx,
			ns,
			podName,
			[]string{buddyRunnerBinary, "control-token"},
			false,
			bytes.NewReader(bootPayload),
			io.Discard,
			&bootStderr,
			nil,
		)
		if bootErr != nil || code != 0 {
			detail := strings.TrimSpace(bootStderr.String())
			if bootErr == nil {
				bootErr = fmt.Errorf("control-token exited with code %d", code)
			}
			if detail != "" {
				return runnerControlEndpoint{}, fmt.Errorf("bootstrap runner mTLS: %w: %s", bootErr, detail)
			}
			return runnerControlEndpoint{}, fmt.Errorf("bootstrap runner mTLS: %w", bootErr)
		}

		ep := runnerControlEndpoint{
			baseURL:    baseURL,
			podUID:     podUID,
			httpClient: newRunnerControlHTTPClient(tlsCfg),
		}
		d.controlCache.set(key, ep)
		return ep, nil
	})
	if err != nil {
		return runnerControlEndpoint{}, false, err
	}
	ep, ok := v.(runnerControlEndpoint)
	if !ok {
		return runnerControlEndpoint{}, false, errors.New("unexpected runner control endpoint type")
	}
	return ep, true, nil
}
