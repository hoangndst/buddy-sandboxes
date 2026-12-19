package shell

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"sync"

	"github.com/hoangndst/buddy-sandboxes/cmd/buddy-runner/drivers"
)

// Driver streams plain stdout/stderr log lines for non-agent shell tasks.
type Driver struct {
	starter      drivers.ProcessStarter
	proc         drivers.Process
	stdin        io.WriteCloser
	events       chan drivers.Event
	done         chan struct{}
	doneOnce     sync.Once
	eventsOnce   sync.Once
	mu           sync.Mutex
	started      bool
	closed       bool
	eventsClosed bool
	cancelFn     context.CancelFunc
	wg           sync.WaitGroup
}

// New constructs a plain shell fallback driver.
func New(starter drivers.ProcessStarter) *Driver {
	if starter == nil {
		starter = startOSProcess
	}
	return &Driver{
		starter: starter,
		events:  make(chan drivers.Event, 64),
		done:    make(chan struct{}),
	}
}

func (d *Driver) Start(ctx context.Context, cfg drivers.RunConfig) error {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return fmt.Errorf("shell driver already started")
	}
	d.started = true
	d.mu.Unlock()

	bin := cfg.Binary
	if bin == "" {
		bin = "/bin/sh"
	}
	runCtx, cancel := context.WithCancel(ctx)
	proc, err := d.starter(runCtx, bin, cfg.Args, cfg.WorkDir, cfg.Env)
	if err != nil {
		cancel()
		return err
	}
	d.mu.Lock()
	d.proc = proc
	d.stdin = proc.Stdin()
	d.cancelFn = cancel
	d.mu.Unlock()

	d.wg.Add(3)
	streamWG := &sync.WaitGroup{}
	streamWG.Add(2)
	go d.streamLines("stdout", proc.Stdout(), streamWG)
	go d.streamLines("stderr", proc.Stderr(), streamWG)
	go func() {
		defer d.wg.Done()
		streamWG.Wait()
		d.emit(drivers.Event{
			Type: drivers.EventStatus,
			Data: map[string]any{"phase": "completed"},
		})
		d.closeEvents()
	}()
	return nil
}

func (d *Driver) SendPrompt(_ context.Context, prompt string) error {
	d.mu.Lock()
	stdin := d.stdin
	d.mu.Unlock()
	if stdin == nil {
		return fmt.Errorf("shell stdin is closed")
	}
	_, err := io.WriteString(stdin, prompt+"\n")
	return err
}

func (d *Driver) RespondInput(_ context.Context, _ drivers.InputResponse) error {
	return fmt.Errorf("shell driver does not support structured input responses")
}

func (d *Driver) Cancel(_ context.Context) error {
	d.mu.Lock()
	proc := d.proc
	d.mu.Unlock()
	if proc != nil {
		return proc.Kill()
	}
	return nil
}

func (d *Driver) Events() <-chan drivers.Event { return d.events }
func (d *Driver) SessionID() string            { return "" }

func (d *Driver) closeDone() {
	d.doneOnce.Do(func() { close(d.done) })
}

func (d *Driver) closeEvents() {
	d.eventsOnce.Do(func() {
		d.mu.Lock()
		d.eventsClosed = true
		d.mu.Unlock()
		close(d.events)
	})
}

func (d *Driver) emit(ev drivers.Event) {
	d.mu.Lock()
	closed := d.eventsClosed
	d.mu.Unlock()
	if closed {
		return
	}
	select {
	case d.events <- ev:
	case <-d.done:
	}
}

func (d *Driver) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	cancel := d.cancelFn
	stdin := d.stdin
	proc := d.proc
	d.mu.Unlock()

	d.closeDone()
	if stdin != nil {
		_ = stdin.Close()
	}
	if cancel != nil {
		cancel()
	}
	var err error
	if proc != nil {
		err = proc.Wait()
	}
	d.wg.Wait()
	d.closeEvents()
	return err
}

func (d *Driver) streamLines(stream string, r io.Reader, streamWG *sync.WaitGroup) {
	defer d.wg.Done()
	defer streamWG.Done()
	_ = drivers.ForEachLine(r, func(line []byte) {
		d.emit(drivers.Event{
			Type: drivers.EventLog,
			Data: map[string]any{"stream": stream, "text": string(line)},
		})
	})
}

type osProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
}

func (p *osProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *osProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *osProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *osProcess) Wait() error           { return p.cmd.Wait() }
func (p *osProcess) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func startOSProcess(
	ctx context.Context,
	binary string,
	args []string,
	workDir string,
	env []string,
) (drivers.Process, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = workDir
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &osProcess{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr}, nil
}
