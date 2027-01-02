//go:build unix

package drivers

import (
	"bufio"
	"context"
	"errors"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func waitPIDDead(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		err := syscall.Kill(pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("grandchild pid %d still alive after shutdown", pid)
}

func TestStartProcessGroupKillsChildrenOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	proc, err := StartProcessGroup(ctx, "sh", []string{"-c", "sleep 60 & echo $!; wait"}, "", nil)
	if err != nil {
		t.Fatalf("StartProcessGroup: %v", err)
	}
	line, err := bufio.NewReader(proc.Stdout()).ReadString('\n')
	if err != nil {
		cancel()
		t.Fatalf("read child pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		cancel()
		t.Fatalf("parse child pid %q: %v", line, err)
	}
	cancel()
	_ = proc.Wait()
	waitPIDDead(t, childPID)
}

func TestStartProcessGroupKillsOrphansOnWait(t *testing.T) {
	proc, err := StartProcessGroup(context.Background(), "sh", []string{"-c", "sleep 60 & echo $!"}, "", nil)
	if err != nil {
		t.Fatalf("StartProcessGroup: %v", err)
	}
	line, err := bufio.NewReader(proc.Stdout()).ReadString('\n')
	if err != nil {
		t.Fatalf("read child pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("parse child pid %q: %v", line, err)
	}
	_ = proc.Wait()
	waitPIDDead(t, childPID)
}
