package main

import (
	"bufio"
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
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/agents"
)

const (
	controlAddrEnv     = "BUDDY_RUNNER_CONTROL_ADDR"
	controlTokenEnv    = "BUDDY_RUNNER_CONTROL_TOKEN"
	controlTokenHdr    = "X-Buddy-Runner-Token"
	controlTokenSocket = "/tmp/buddy/control.sock"
	minControlTokenLen = 16
	maxControlBodySz   = 16 << 20 // 16 MiB
)

type controlTokenStore struct {
	ptr atomic.Pointer[[]byte]
}

func newControlTokenStore(initial string) *controlTokenStore {
	s := &controlTokenStore{}
	if trimmed := strings.TrimSpace(initial); trimmed != "" {
		b := []byte(trimmed)
		s.ptr.Store(&b)
	}
	return s
}

func (s *controlTokenStore) Set(token string) error {
	trimmed := strings.TrimSpace(token)
	if len(trimmed) < minControlTokenLen {
		return fmt.Errorf("control token must be at least %d bytes", minControlTokenLen)
	}
	b := []byte(trimmed)
	s.ptr.Store(&b)
	return nil
}

func (s *controlTokenStore) Match(got string) bool {
	if s == nil {
		return false
	}
	exp := s.ptr.Load()
	if exp == nil || len(*exp) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), *exp) == 1
}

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
	Command     []string `json:"command"`
	Stdin       []byte   `json:"stdin,omitempty"`
	WorkDir     string   `json:"workDir,omitempty"`
	ExecID      string   `json:"execId,omitempty"`
	Interactive bool     `json:"interactive,omitempty"`
}

type controlStdinRequest struct {
	ExecID string `json:"execId"`
	Data   []byte `json:"data,omitempty"`
	Close  bool   `json:"close,omitempty"`
}

var (
	errExecStdinNotFound = errors.New("exec stdin not found")
	errExecStdinExists   = errors.New("exec id already active")
	errExecStdinClosed   = errors.New("exec stdin closed")
)

type execStdinPipe struct {
	mu     sync.Mutex
	w      io.WriteCloser
	closed bool
}

type execStdinRegistry struct {
	mu    sync.Mutex
	pipes map[string]*execStdinPipe
}

func newExecStdinRegistry() *execStdinRegistry {
	return &execStdinRegistry{pipes: make(map[string]*execStdinPipe)}
}

func (r *execStdinRegistry) register(execID string, w io.WriteCloser) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.pipes[execID]; exists {
		return errExecStdinExists
	}
	r.pipes[execID] = &execStdinPipe{w: w}
	return nil
}

func (r *execStdinRegistry) write(execID string, data []byte, closeAfter bool) error {
	r.mu.Lock()
	p, ok := r.pipes[execID]
	r.mu.Unlock()
	if !ok {
		return errExecStdinNotFound
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errExecStdinClosed
	}
	if len(data) > 0 {
		if _, err := p.w.Write(data); err != nil {
			return err
		}
	}
	if closeAfter {
		p.closed = true
		return p.w.Close()
	}
	return nil
}

func (r *execStdinRegistry) unregister(execID string) {
	r.mu.Lock()
	p, ok := r.pipes[execID]
	if ok {
		delete(r.pipes, execID)
	}
	r.mu.Unlock()
	if !ok {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		_ = p.w.Close()
	}
}

type controlExecEvent struct {
	Type string `json:"type"`
	Data []byte `json:"data,omitempty"`
	Code int    `json:"code,omitempty"`
	Err  string `json:"err,omitempty"`
}

type controlStopRequest struct {
	SessionID string `json:"sessionId"`
}

func newControlHandler(store *controlTokenStore) http.Handler {
	stdinReg := newExecStdinRegistry()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeControlJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /v1/files", requireControlAuth(store, handleControlFiles))
	mux.HandleFunc("POST /v1/finish-snapshot", requireControlAuth(store, handleControlFinishSnapshot))
	mux.HandleFunc("POST /v1/exec", requireControlAuth(store, makeHandleControlExec(stdinReg)))
	mux.HandleFunc("POST /v1/stdin", requireControlAuth(store, makeHandleControlStdin(stdinReg)))
	mux.HandleFunc("POST /v1/stop", requireControlAuth(store, handleControlStop))
	return mux
}

func requireControlAuth(store *controlTokenStore, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !store.Match(r.Header.Get(controlTokenHdr)) {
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

func makeHandleControlStdin(stdinReg *execStdinRegistry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxControlBodySz)
		var req controlStdinRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		execID := strings.TrimSpace(req.ExecID)
		if execID == "" {
			writeControlJSON(w, http.StatusBadRequest, map[string]string{"error": "execId is required"})
			return
		}
		if err := stdinReg.write(execID, req.Data, req.Close); err != nil {
			switch {
			case errors.Is(err, errExecStdinNotFound):
				writeControlJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
			case errors.Is(err, errExecStdinClosed):
				writeControlJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			default:
				writeControlJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			}
			return
		}
		writeControlJSON(w, http.StatusOK, map[string]any{"written": len(req.Data), "closed": req.Close})
	}
}

func makeHandleControlExec(stdinReg *execStdinRegistry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handleControlExec(w, r, stdinReg)
	}
}

func handleControlExec(w http.ResponseWriter, r *http.Request, stdinReg *execStdinRegistry) {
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

	execID := strings.TrimSpace(req.ExecID)
	if req.Interactive && execID != "" {
		stdinPipe, err := cmd.StdinPipe()
		if err != nil {
			writeControlJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if err := stdinReg.register(execID, stdinPipe); err != nil {
			_ = stdinPipe.Close()
			writeControlJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		defer stdinReg.unregister(execID)
		if len(req.Stdin) > 0 {
			if err := stdinReg.write(execID, req.Stdin, false); err != nil {
				writeControlJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
	} else if len(req.Stdin) > 0 {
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
	if flusher != nil {
		flusher.Flush()
	}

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
				chunk := make([]byte, n)
				copy(chunk, buf[:n])
				emit(controlExecEvent{Type: stream, Data: chunk})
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
		writeControlJSON(w, http.StatusInternalServerError, map[string]any{"stopped": false, "error": err.Error()})
		return
	}
	writeControlJSON(w, http.StatusOK, map[string]any{"stopped": true})
}

func runControlToken(stdin io.Reader) error {
	return runControlTokenToSocket(stdin, controlTokenSocket)
}

func runServeControl(args []string) error {
	addr := strings.TrimSpace(os.Getenv(controlAddrEnv))
	_ = os.Unsetenv(controlAddrEnv)
	token := strings.TrimSpace(os.Getenv(controlTokenEnv))
	_ = os.Unsetenv(controlTokenEnv)
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "--addr=") {
			addr = strings.TrimSpace(strings.TrimPrefix(args[i], "--addr="))
		} else if args[i] == "--addr" && i+1 < len(args) {
			addr = strings.TrimSpace(args[i+1])
			i++
		}
	}
	if addr == "" {
		addr = ":9095"
	}
	shutdown, err := startControlServer(addr, token)
	if err != nil {
		return err
	}
	defer shutdown()
	sigCh := make(chan os.Signal, 2)
	signalNotify(sigCh)
	<-sigCh
	return nil
}

func signalNotify(ch chan<- os.Signal) {
	signal.Notify(ch, syscall.SIGTERM, syscall.SIGINT)
}

func ensureControlDaemonRunning(socketPath string) {
	if _, err := os.Stat(socketPath); err == nil {
		return
	}
	addr := strings.TrimSpace(os.Getenv(controlAddrEnv))
	if addr == "" {
		return
	}
	self, err := os.Executable()
	if err != nil || self == "" {
		self = "/opt/buddy/bin/buddy-runner"
	}
	cmd := exec.Command(self, "serve", "--addr="+addr)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil {
		cmd.Stdin = devNull
		cmd.Stdout = devNull
		cmd.Stderr = devNull
		defer func() { _ = devNull.Close() }()
	}
	if err := cmd.Start(); err != nil {
		return
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c, dialErr := net.DialTimeout("unix", socketPath, 100*time.Millisecond); dialErr == nil {
			_ = c.Close()
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func runControlTokenToSocket(stdin io.Reader, socketPath string) error {
	raw, err := io.ReadAll(io.LimitReader(stdin, 4096))
	if err != nil {
		return fmt.Errorf("read control token: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	if len(token) < minControlTokenLen {
		return fmt.Errorf("control token must be at least %d bytes", minControlTokenLen)
	}
	conn, err := net.DialTimeout("unix", socketPath, 1*time.Second)
	if err != nil {
		if socketPath == controlTokenSocket {
			ensureControlDaemonRunning(socketPath)
			conn, err = net.DialTimeout("unix", socketPath, 2*time.Second)
		}
		if err != nil {
			return fmt.Errorf("dial control token socket: %w", err)
		}
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(conn, token+"\n"); err != nil {
		return fmt.Errorf("send control token: %w", err)
	}
	if uc, ok := conn.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
	}
	reply, err := bufio.NewReader(io.LimitReader(conn, 64)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read control token reply: %w", err)
	}
	if strings.TrimSpace(reply) != "ok" {
		return fmt.Errorf("control server rejected token")
	}
	return nil
}

func startControlTokenSocket(store *controlTokenStore) func() {
	return startControlTokenSocketAt(controlTokenSocket, store)
}

func startControlTokenSocketAt(socketPath string, store *controlTokenStore) func() {
	dir := socketDir
	if idx := strings.LastIndex(socketPath, "/"); idx > 0 {
		dir = socketPath[:idx]
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "Control socket dir error: %v\n", err)
		return func() {}
	}
	_ = os.Remove(socketPath)
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Control socket listen error: %v\n", err)
		return func() {}
	}
	_ = os.Chmod(socketPath, 0o600)
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			handleControlTokenConn(conn, store)
		}
	}()
	return func() {
		_ = ln.Close()
		_ = os.Remove(socketPath)
	}
}

func handleControlTokenConn(conn net.Conn, store *controlTokenStore) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(conn, 4096)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		_, _ = io.WriteString(conn, "err\n")
		return
	}
	if err := store.Set(line); err != nil {
		_, _ = io.WriteString(conn, "err\n")
		return
	}
	_, _ = io.WriteString(conn, "ok\n")
}

func startControlServer(addr, token string) (func(), error) {
	store := newControlTokenStore(token)
	closeSock := startControlTokenSocket(store)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		closeSock()
		return nil, fmt.Errorf("control server listen on %q: %w", addr, err)
	}
	srv := &http.Server{
		Handler:           newControlHandler(store),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			fmt.Fprintf(os.Stderr, "Control server error: %v\n", serveErr)
		}
	}()
	return func() {
		closeSock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}, nil
}

func startControlServerFromEnv() func() {
	addr := strings.TrimSpace(os.Getenv(controlAddrEnv))
	token := strings.TrimSpace(os.Getenv(controlTokenEnv))
	_ = os.Unsetenv(controlAddrEnv)
	_ = os.Unsetenv(controlTokenEnv)
	if addr == "" {
		return func() {}
	}
	shutdown, err := startControlServer(addr, token)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return func() {}
	}
	return shutdown
}
