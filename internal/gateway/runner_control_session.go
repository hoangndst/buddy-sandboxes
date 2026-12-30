package gateway

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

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
	baseURL string
	token   string
	podUID  string
}

type runnerControlCache struct {
	mu      sync.RWMutex
	entries map[string]runnerControlEndpoint
}

func (c *runnerControlCache) get(key, podUID string) (runnerControlEndpoint, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.entries == nil {
		return runnerControlEndpoint{}, false
	}
	ep, ok := c.entries[key]
	if !ok || (podUID != "" && ep.podUID != podUID) {
		return runnerControlEndpoint{}, false
	}
	return ep, true
}

func (c *runnerControlCache) set(key string, ep runnerControlEndpoint) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]runnerControlEndpoint)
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
		if err == nil || ctx.Err() != nil {
			return code, err
		}
		d.controlCache.delete(runner.Namespace() + "/" + runner.PodName())
	}
	return d.executor.StreamExec(ctx, runner.Namespace(), runner.PodName(), cmd, false, nil, stdout, stderr, nil)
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

	rawToken := make([]byte, 32)
	if _, err := rand.Read(rawToken); err != nil {
		return runnerControlEndpoint{}, false
	}
	token := hex.EncodeToString(rawToken)
	baseURL := fmt.Sprintf("http://%s:%d", pod.Status.PodIP, DefaultRunnerControlPort)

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
		return runnerControlEndpoint{}, false
	}

	ep := runnerControlEndpoint{baseURL: baseURL, token: token, podUID: podUID}
	d.controlCache.set(key, ep)
	return ep, true
}
