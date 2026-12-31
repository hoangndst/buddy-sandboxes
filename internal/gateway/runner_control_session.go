package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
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
	baseURL   string
	token     string
	podUID    string
	expiresAt time.Time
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]runnerControlEndpoint)
	}
	for k, v := range c.entries {
		if now.After(v.expiresAt) {
			delete(c.entries, k)
		}
	}
	c.entries[key] = ep
}

func (c *runnerControlCache) delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (d *TaskDispatcher) getRunnerControlClient() *RunnerControlClient {
	d.controlInitOnce.Do(func() {
		if d.controlClient == nil {
			d.controlClient = NewRunnerControlClient()
		}
	})
	return d.controlClient
}

func (d *TaskDispatcher) streamHarnessNoInput(
	ctx context.Context,
	runner RunnerInstance,
	cmd []string,
	stdout, stderr io.Writer,
) (int, error) {
	if ep, ok := d.ensureRunnerControl(ctx, runner); ok {
		code, err := d.getRunnerControlClient().ExecStream(ctx, ep.baseURL, ep.token, cmd, "", nil, stdout, stderr)
		if err == nil || ctx.Err() != nil || !errors.Is(err, errRunnerExecNotStarted) {
			return code, err
		}
		d.controlCache.delete(runner.Namespace() + "/" + runner.PodName())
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
	if ep, ok := d.ensureRunnerControl(ctx, runner); ok {
		code, err := d.getRunnerControlClient().ExecStreamWithStdin(ctx, ep.baseURL, ep.token, execID, cmd, "", stdinR, stdout, stderr)
		if err == nil || ctx.Err() != nil || !errors.Is(err, errRunnerExecNotStarted) {
			return code, err
		}
		d.controlCache.delete(runner.Namespace() + "/" + runner.PodName())
	}
	return d.executor.StreamExec(ctx, runner.Namespace(), runner.PodName(), cmd, false, stdinR, stdout, stderr, nil)
}

func (d *TaskDispatcher) ensureRunnerControl(ctx context.Context, runner RunnerInstance) (runnerControlEndpoint, bool) {
	if d.client == nil || d.executor == nil || runner == nil {
		return runnerControlEndpoint{}, false
	}
	ns := runner.Namespace()
	podName := runner.PodName()
	if ns == "" || podName == "" {
		return runnerControlEndpoint{}, false
	}
	key := ns + "/" + podName

	var pod corev1.Pod
	getCtx, getCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	err := d.client.Get(getCtx, client.ObjectKey{Namespace: ns, Name: podName}, &pod)
	getCancel()
	if err != nil || strings.TrimSpace(pod.Status.PodIP) == "" {
		return runnerControlEndpoint{}, false
	}
	podUID := string(pod.UID)
	if ep, ok := d.controlCache.get(key, podUID); ok {
		return ep, true
	}

	v, err, _ := d.controlCache.flight.Do(key+"/"+podUID, func() (any, error) {
		if ep, ok := d.controlCache.get(key, podUID); ok {
			return ep, nil
		}
		rawToken := make([]byte, 32)
		if _, randErr := rand.Read(rawToken); randErr != nil {
			return runnerControlEndpoint{}, randErr
		}
		token := hex.EncodeToString(rawToken)
		baseURL := "http://" + net.JoinHostPort(strings.TrimSpace(pod.Status.PodIP), strconv.Itoa(DefaultRunnerControlPort))

		bootCtx, bootCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer bootCancel()
		code, bootErr := d.executor.StreamExec(
			bootCtx,
			ns,
			podName,
			[]string{buddyRunnerBinary, "control-token"},
			false,
			strings.NewReader(token+"\n"),
			io.Discard,
			io.Discard,
			nil,
		)
		if bootErr != nil || code != 0 {
			if bootErr == nil {
				bootErr = errors.New("control-token exited non-zero")
			}
			return runnerControlEndpoint{}, bootErr
		}

		ep := runnerControlEndpoint{baseURL: baseURL, token: token, podUID: podUID}
		d.controlCache.set(key, ep)
		return ep, nil
	})
	if err != nil {
		return runnerControlEndpoint{}, false
	}
	ep, ok := v.(runnerControlEndpoint)
	return ep, ok
}
