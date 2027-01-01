//go:build unix

package drivers

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
)

type pgProcess struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser
}

func (p *pgProcess) Stdin() io.WriteCloser { return p.stdin }
func (p *pgProcess) Stdout() io.ReadCloser { return p.stdout }
func (p *pgProcess) Stderr() io.ReadCloser { return p.stderr }
func (p *pgProcess) Wait() error {
	err := p.cmd.Wait()
	_ = KillProcessGroup(p.cmd)
	return err
}
func (p *pgProcess) Kill() error { return KillProcessGroup(p.cmd) }

// StartProcessGroup starts a subprocess in its own process group so Kill
// terminates the entire child process tree.
func StartProcessGroup(
	ctx context.Context,
	binary string,
	args []string,
	workDir string,
	env []string,
) (Process, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = workDir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return KillProcessGroup(cmd) }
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
	go func() { _, _ = io.Copy(os.Stderr, stderr) }()
	return &pgProcess{cmd: cmd, stdin: stdin, stdout: stdout, stderr: stderr}, nil
}

// KillProcessGroup sends SIGKILL to the subprocess group, falling back to the
// direct process PID when group signaling fails. Exited processes return nil.
func KillProcessGroup(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if pid > 0 {
		err := syscall.Kill(-pid, syscall.SIGKILL)
		if err == nil || errors.Is(err, syscall.ESRCH) {
			return nil
		}
	}
	err := cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		return nil
	}
	return err
}
