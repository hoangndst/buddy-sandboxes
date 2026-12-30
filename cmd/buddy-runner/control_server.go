package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
)

const (
	controlAddrEnv   = "BUDDY_RUNNER_CONTROL_ADDR"
	controlTokenEnv  = "BUDDY_RUNNER_CONTROL_TOKEN"
	controlTokenHdr  = "X-Buddy-Runner-Token"
	maxControlBodySz = 16 << 20 // 16 MiB
)

type controlFileItem struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	Mode    string `json:"mode,omitempty"`
}

type controlFilesRequest struct {
	Files []controlFileItem `json:"files"`
}

type controlSnapshotRequest struct {
	ResultFile  string `json:"resultFile,omitempty"`
	WorkDir     string `json:"workDir,omitempty"`
	IncludeDiff bool   `json:"includeDiff"`
}

type controlExecRequest struct {
	Command []string `json:"command"`
	Stdin   []byte   `json:"stdin,omitempty"`
	WorkDir string   `json:"workDir,omitempty"`
}

type controlExecEvent struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Code int    `json:"code,omitempty"`
	Err  string `json:"err,omitempty"`
}

type controlStopRequest struct {
	SessionID string `json:"sessionId"`
}

func newControlHandler(token string) http.Handler {
	tokenBytes := []byte(token)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeControlJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /v1/files", requireControlAuth(tokenBytes, handleControlFiles))
	mux.HandleFunc("POST /v1/finish-snapshot", requireControlAuth(tokenBytes, handleControlFinishSnapshot))
	mux.HandleFunc("POST /v1/exec", requireControlAuth(tokenBytes, handleControlExec))
	mux.HandleFunc("POST /v1/stop", requireControlAuth(tokenBytes, handleControlStop))
	return mux
}

func requireControlAuth(expected []byte, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get(controlTokenHdr))
		if len(expected) == 0 || subtle.ConstantTimeCompare(got, expected) != 1 {
			writeControlJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func writeControlJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func handleControlFiles(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxControlBodySz)
	var req controlFilesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	for _, f := range req.Files {
		mode := os.FileMode(0o600)
		if strings.TrimSpace(f.Mode) != "" {
			parsed, err := strconv.ParseUint(strings.TrimSpace(f.Mode), 8, 32)
			if err != nil {
				writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": fmt.Sprintf("invalid mode %q", f.Mode)})
				return
			}
			mode = os.FileMode(parsed)
		}
		if err := writeFileSafe(f.Path, f.Content, mode); err != nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	writeControlJSON(w, http.StatusOK, map[string]int{"written": len(req.Files)})
}

func handleControlFinishSnapshot(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxControlBodySz)
	var req controlSnapshotRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	resultFile := strings.TrimSpace(req.ResultFile)
	if resultFile == "" {
		resultFile = agents.DefaultResultFile
	}
	workDir := strings.TrimSpace(req.WorkDir)
	if workDir == "" {
		workDir = "/workspace"
	}
	snap := collectFinishSnapshot(resultFile, workDir, req.IncludeDiff)
	writeControlJSON(w, http.StatusOK, snap)
}

func sanitizedChildEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "BUDDY_RUNNER_CONTROL_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func handleControlExec(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxControlBodySz)
	var req controlExecRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if len(req.Command) == 0 || strings.TrimSpace(req.Command[0]) == "" {
		writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": "command is required"})
		return
	}

	ctx := r.Context()
	cmd := exec.CommandContext(ctx, req.Command[0], req.Command[1:]...)
	cmd.Env = sanitizedChildEnv()
	if wd := strings.TrimSpace(req.WorkDir); wd != "" {
		cmd.Dir = wd
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if len(req.Stdin) > 0 {
		cmd.Stdin = strings.NewReader(string(req.Stdin))
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		writeControlJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		writeControlJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := cmd.Start(); err != nil {
		writeControlJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)

	var writeMu sync.Mutex
	emit := func(ev controlExecEvent) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = json.NewEncoder(w).Encode(ev)
		if flusher != nil {
			flusher.Flush()
		}
	}

	var wg sync.WaitGroup
	streamPipe := func(stream string, src io.Reader) {
		defer wg.Done()
		buf := make([]byte, 16*1024)
		for {
			n, readErr := src.Read(buf)
			if n > 0 {
				emit(controlExecEvent{Type: stream, Data: string(buf[:n])})
			}
			if readErr != nil {
				return
			}
		}
	}
	wg.Add(2)
	go streamPipe("stdout", stdoutPipe)
	go streamPipe("stderr", stderrPipe)
	wg.Wait()

	waitErr := cmd.Wait()
	code := 0
	errMsg := ""
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = 1
			errMsg = waitErr.Error()
		}
	}
	emit(controlExecEvent{Type: "exit", Code: code, Err: errMsg})
}

func handleControlStop(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxControlBodySz)
	var req controlStopRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": "sessionId is required"})
		return
	}
	if err := runStop([]string{sid}); err != nil {
		writeControlJSON(w, http.StatusOK, map[string]any{"stopped": false, "error": err.Error()})
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"stopped": true})
}

func startControlServerFromEnv() func() {
	addr := strings.TrimSpace(os.Getenv(controlAddrEnv))
	token := strings.TrimSpace(os.Getenv(controlTokenEnv))
	_ = os.Unsetenv(controlAddrEnv)
	_ = os.Unsetenv(controlTokenEnv)
	if addr == "" || token == "" {
		return func() {}
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Control server listen error on %q: %v\n", addr, err)
		return func() {}
	}
	srv := &http.Server{
		Handler:           newControlHandler(token),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			fmt.Fprintf(os.Stderr, "Control server error: %v\n", serveErr)
		}
	}()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}
