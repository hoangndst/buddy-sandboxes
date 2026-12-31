package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
	controlTokenSocket = "/tmp/buddy/control.sock"
	maxControlBodySz   = 16 << 20 // 16 MiB
	maxControlBundleSz = 32 << 10 // 32 KiB
)

var errControlTLSNotBootstrapped = errors.New("control tls not bootstrapped")

type controlMTLSBundle struct {
	ServerCertPEM string `json:"serverCertPEM"`
	ServerKeyPEM  string `json:"serverKeyPEM"`
	CACertPEM     string `json:"caCertPEM"`
}

type controlTLSStore struct {
	ptr atomic.Pointer[tls.Config]
}

func newControlTLSStore() *controlTLSStore {
	return &controlTLSStore{}
}

func (s *controlTLSStore) SetBundle(rawJSON []byte) error {
	trimmed := bytes.TrimSpace(rawJSON)
	if len(trimmed) == 0 {
		return errors.New("empty control mTLS bundle")
	}
	var bundle controlMTLSBundle
	if err := json.Unmarshal(trimmed, &bundle); err != nil {
		return fmt.Errorf("decode control mTLS bundle: %w", err)
	}
	if strings.TrimSpace(bundle.ServerCertPEM) == "" ||
		strings.TrimSpace(bundle.ServerKeyPEM) == "" ||
		strings.TrimSpace(bundle.CACertPEM) == "" {
		return errors.New("control mTLS bundle requires serverCertPEM, serverKeyPEM, and caCertPEM")
	}
	pair, err := tls.X509KeyPair([]byte(bundle.ServerCertPEM), []byte(bundle.ServerKeyPEM))
	if err != nil {
		return fmt.Errorf("load server keypair: %w", err)
	}
	caPool := x509.NewCertPool()
	if !caPool.AppendCertsFromPEM([]byte(bundle.CACertPEM)) {
		return errors.New("invalid caCertPEM in control mTLS bundle")
	}
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    caPool,
		Certificates: []tls.Certificate{pair},
	}
	s.ptr.Store(cfg)
	return nil
}

func (s *controlTLSStore) GetConfigForClient(_ *tls.ClientHelloInfo) (*tls.Config, error) {
	if s == nil {
		return nil, errControlTLSNotBootstrapped
	}
	cfg := s.ptr.Load()
	if cfg == nil {
		return nil, errControlTLSNotBootstrapped
	}
	return cfg, nil
}

func newControlTLSListener(ln net.Listener, store *controlTLSStore) net.Listener {
	return tls.NewListener(ln, &tls.Config{
		MinVersion:         tls.VersionTLS13,
		ClientAuth:         tls.RequireAndVerifyClientCert,
		GetConfigForClient: store.GetConfigForClient,
	})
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

func (r *execStdinRegistry) register(execID string, w io.WriteCloser) (*execStdinPipe, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.pipes[execID]; exists {
		return nil, errExecStdinExists
	}
	p := &execStdinPipe{w: w}
	r.pipes[execID] = p
	return p, nil
}

func (p *execStdinPipe) write(data []byte, closeAfter bool) error {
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

func (r *execStdinRegistry) write(execID string, data []byte, closeAfter bool) error {
	r.mu.Lock()
	p, ok := r.pipes[execID]
	r.mu.Unlock()
	if !ok {
		return errExecStdinNotFound
	}
	return p.write(data, closeAfter)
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
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	w := p.w
	p.mu.Unlock()
	_ = w.Close()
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

func newControlHandler() http.Handler {
	stdinReg := newExecStdinRegistry()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeControlJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /v1/files", handleControlFiles)
	mux.HandleFunc("POST /v1/finish-snapshot", handleControlFinishSnapshot)
	mux.HandleFunc("POST /v1/exec", makeHandleControlExec(stdinReg))
	mux.HandleFunc("POST /v1/stdin", makeHandleControlStdin(stdinReg))
	mux.HandleFunc("POST /v1/stop", handleControlStop)
	return mux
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
	var initialInteractiveStdin []byte
	var registeredStdin *execStdinPipe
	if req.Interactive && execID != "" {
		stdinPipe, err := cmd.StdinPipe()
		if err != nil {
			writeControlJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		pipeEntry, err := stdinReg.register(execID, stdinPipe)
		if err != nil {
			_ = stdinPipe.Close()
			writeControlJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		registeredStdin = pipeEntry
		defer stdinReg.unregister(execID)
		initialInteractiveStdin = req.Stdin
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
	if registeredStdin != nil && len(initialInteractiveStdin) > 0 {
		go func(p *execStdinPipe, data []byte) {
			_ = p.write(data, false)
		}(registeredStdin, initialInteractiveStdin)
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
	shutdown, err := startControlServer(addr)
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
	raw, err := io.ReadAll(io.LimitReader(stdin, maxControlBundleSz+1))
	if err != nil {
		return fmt.Errorf("read control mTLS bundle: %w", err)
	}
	if len(raw) > maxControlBundleSz {
		return fmt.Errorf("control mTLS bundle exceeds %d bytes", maxControlBundleSz)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, bytes.TrimSpace(raw)); err != nil {
		return fmt.Errorf("invalid control mTLS bundle json: %w", err)
	}
	if compact.Len() >= maxControlBundleSz {
		return fmt.Errorf("control mTLS bundle exceeds %d bytes", maxControlBundleSz)
	}
	conn, err := net.DialTimeout("unix", socketPath, 1*time.Second)
	if err != nil {
		if socketPath == controlTokenSocket {
			ensureControlDaemonRunning(socketPath)
			conn, err = net.DialTimeout("unix", socketPath, 2*time.Second)
		}
		if err != nil {
			return fmt.Errorf("dial control socket: %w", err)
		}
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	compact.WriteByte('\n')
	if _, err := conn.Write(compact.Bytes()); err != nil {
		return fmt.Errorf("send control mTLS bundle: %w", err)
	}
	if uc, ok := conn.(*net.UnixConn); ok {
		_ = uc.CloseWrite()
	}
	reply, err := bufio.NewReader(io.LimitReader(conn, 64)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read control reply: %w", err)
	}
	if strings.TrimSpace(reply) != "ok" {
		return errors.New("control server rejected mTLS bundle")
	}
	return nil
}

func startControlTokenSocket(store *controlTLSStore) func() {
	return startControlTokenSocketAt(controlTokenSocket, store)
}

func startControlTokenSocketAt(socketPath string, store *controlTLSStore) func() {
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
			go handleControlTokenConn(conn, store)
		}
	}()
	return func() {
		_ = ln.Close()
		_ = os.Remove(socketPath)
	}
}

func handleControlTokenConn(conn net.Conn, store *controlTLSStore) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(conn, maxControlBundleSz)).ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		_, _ = io.WriteString(conn, "err\n")
		return
	}
	if err := store.SetBundle(line); err != nil {
		_, _ = io.WriteString(conn, "err\n")
		return
	}
	_, _ = io.WriteString(conn, "ok\n")
}

func startControlServer(addr string) (func(), error) {
	store := newControlTLSStore()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("control server listen on %q: %w", addr, err)
	}
	closeSock := startControlTokenSocket(store)
	tlsLn := newControlTLSListener(ln, store)
	srv := &http.Server{
		Handler:           newControlHandler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if serveErr := srv.Serve(tlsLn); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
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
	_ = os.Unsetenv(controlAddrEnv)
	if addr == "" {
		return func() {}
	}
	shutdown, err := startControlServer(addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return func() {}
	}
	return shutdown
}
