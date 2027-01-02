//go:build unix

package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// stopStaleHermesGateway stops any detached Hermes gateway daemon left over from
// an earlier turn so the next ACP turn starts one with the rotated env credentials.
func stopStaleHermesGateway(ctx context.Context) {
	pids := findHermesGatewayPIDs(os.Getpid())
	if len(pids) == 0 {
		return
	}
	for _, pid := range pids {
		_ = syscall.Kill(pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if len(findHermesGatewayPIDs(os.Getpid())) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, pid := range findHermesGatewayPIDs(os.Getpid()) {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func findHermesGatewayPIDs(selfPID int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 || pid == selfPID {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		cmdline := strings.ReplaceAll(string(raw), "\x00", " ")
		if strings.Contains(cmdline, "hermes_cli.main") && strings.Contains(cmdline, "gateway run") {
			pids = append(pids, pid)
		}
	}
	return pids
}
