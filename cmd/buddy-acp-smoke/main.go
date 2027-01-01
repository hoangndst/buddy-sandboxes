// Command buddy-acp-smoke checks that an ACP agent binary starts, completes
// the initialize and session/new handshake over stdio, authenticates to an MCP
// server with the platform header, and does not expose the MCP token on its
// command line.
//
// It is meant to run inside an agent image (for example from CI) without a
// cluster or network access. A stub MCP server is started on loopback and its
// URL and a random token are handed to the agent through the same environment
// variables the runner uses.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultBin     = "/usr/local/bin/buddy-harness"
	defaultTimeout = 15 * time.Second

	envMCPURL   = "BUDDY_PLATFORM_MCP_URL"
	envMCPToken = "BUDDY_PLATFORM_MCP_TOKEN"
	headerToken = "X-Buddy-Platform-MCP-Token"
	serverName  = "buddy-platform"

	methodInitialize = "initialize"
	methodSessionNew = "session/new"
	methodToolsList  = "tools/list"

	maxLine    = 4 << 20
	stderrTail = 2048
)

// config holds the resolved settings for one smoke run.
type config struct {
	Bin     string
	Args    []string
	Timeout time.Duration
	// Token overrides the random MCP token. Tests use it to know the secret.
	Token string
	// Env is appended to the child environment after the MCP variables.
	Env []string
	// Cwd is the working directory sent in session/new and used by the child.
	Cwd string
}

// runtimeSpec is the optional file passed with --runtime-spec.
type runtimeSpec struct {
	Env map[string]string `json:"env,omitempty"`
	Cwd string            `json:"cwd,omitempty"`
}

// report is the JSON document printed on stdout.
type report struct {
	OK              bool   `json:"ok"`
	Error           string `json:"error,omitempty"`
	Bin             string `json:"bin"`
	SessionID       string `json:"sessionId,omitempty"`
	HandshakeMillis int64  `json:"handshakeMs"`
	MCPCalled       bool   `json:"mcpCalled"`
	MCPRequests     int    `json:"mcpRequests"`
	MCPAuthFailures int    `json:"mcpAuthFailures"`
	// CmdlineChecked is false when /proc is unavailable.
	CmdlineChecked bool   `json:"cmdlineChecked"`
	TokenInCmdline bool   `json:"tokenInCmdline"`
	StderrTail     string `json:"stderrTail,omitempty"`
}

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

func realMain(argv []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("buddy-acp-smoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	bin := fs.String("bin", defaultBin, "agent binary to launch")
	args := fs.String("args", "acp", "space separated arguments for the agent binary")
	timeout := fs.Duration("timeout", defaultTimeout, "overall deadline for the handshake")
	specPath := fs.String("runtime-spec", "", "optional JSON file with extra env and cwd")
	if err := fs.Parse(argv); err != nil {
		return 2
	}
	cfg := config{
		Bin:     *bin,
		Args:    strings.Fields(*args),
		Timeout: *timeout,
	}
	if *specPath != "" {
		spec, err := loadRuntimeSpec(*specPath)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "runtime-spec: %v\n", err)
			return 2
		}
		for k, v := range spec.Env {
			cfg.Env = append(cfg.Env, k+"="+v)
		}
		cfg.Cwd = spec.Cwd
	}

	rep := run(context.Background(), cfg)
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		_, _ = fmt.Fprintf(stderr, "encode report: %v\n", err)
		return 2
	}
	if !rep.OK {
		return 1
	}
	return 0
}

func loadRuntimeSpec(path string) (runtimeSpec, error) {
	var spec runtimeSpec
	raw, err := os.ReadFile(path)
	if err != nil {
		return spec, err
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		return spec, fmt.Errorf("parse %s: %w", path, err)
	}
	return spec, nil
}

func randomToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "bmcp_" + hex.EncodeToString(b), nil
}

// stubMCP is a minimal streamable HTTP MCP server that enforces the token header.
type stubMCP struct {
	token string

	mu           sync.Mutex
	requests     int
	authFailures int
}

func (s *stubMCP) stats() (requests, authFailures int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests, s.authFailures
}

func (s *stubMCP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	got := r.Header.Get(headerToken)
	s.mu.Lock()
	s.requests++
	okAuth := subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) == 1
	if !okAuth {
		s.authFailures++
	}
	s.mu.Unlock()
	if !okAuth {
		http.Error(w, "invalid platform token", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req rpcMessage
	if err := json.NewDecoder(io.LimitReader(r.Body, maxLine)).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var result any
	switch req.Method {
	case methodInitialize:
		result = map[string]any{
			"protocolVersion": "2025-03-26",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "buddy-acp-smoke-stub", "version": "1.0"},
		}
	case methodToolsList:
		result = map[string]any{"tools": []any{map[string]any{
			"name":        "buddy_smoke_ping",
			"description": "Returns pong.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		}}}
	case "ping":
		result = map[string]any{}
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"error":   map[string]any{"code": -32601, "message": "method not found"},
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
}

// rpcMessage is a JSON-RPC 2.0 envelope covering requests, responses and notifications.
type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// lockedBuffer is a goroutine-safe bounded capture of child stderr.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.buf.Len() < 1<<20 {
		b.buf.Write(p)
	}
	return len(p), nil
}

func (b *lockedBuffer) tail(n int, secret string) string {
	b.mu.Lock()
	s := b.buf.String()
	b.mu.Unlock()
	if secret != "" {
		s = strings.ReplaceAll(s, secret, "[redacted]")
	}
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = s[len(s)-n:]
	}
	return s
}

// client speaks newline-delimited JSON-RPC to the child.
type client struct {
	stdin  io.Writer
	msgs   chan rpcMessage
	readEr chan error
	nextID int
}

func newClient(stdin io.Writer, stdout io.Reader) *client {
	c := &client{stdin: stdin, msgs: make(chan rpcMessage, 64), readEr: make(chan error, 1)}
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), maxLine)
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 || line[0] != '{' {
				continue
			}
			var m rpcMessage
			if err := json.Unmarshal(line, &m); err != nil {
				continue
			}
			c.msgs <- m
		}
		err := sc.Err()
		if err == nil {
			err = io.EOF
		}
		c.readEr <- err
		close(c.msgs)
	}()
	return c
}

func (c *client) send(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = c.stdin.Write(append(raw, '\n'))
	return err
}

// call sends a request and waits for the matching response. Notifications are
// dropped and agent-initiated requests are answered with method-not-found.
func (c *client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID
	if err := c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, fmt.Errorf("write %s: %w", method, err)
	}
	want := strconv.Itoa(id)
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%s: %w", method, ctx.Err())
		case m, ok := <-c.msgs:
			if !ok {
				return nil, fmt.Errorf("%s: agent closed stdout", method)
			}
			if m.Method != "" {
				if len(m.ID) > 0 {
					_ = c.send(map[string]any{
						"jsonrpc": "2.0",
						"id":      m.ID,
						"error":   map[string]any{"code": -32601, "message": "method not found"},
					})
				}
				continue
			}
			if string(m.ID) != want {
				continue
			}
			if m.Error != nil {
				return nil, fmt.Errorf("%s: rpc error %d: %s", method, m.Error.Code, m.Error.Message)
			}
			return m.Result, nil
		}
	}
}

// run executes the smoke test and always returns a populated report.
func run(parent context.Context, cfg config) (rep report) {
	rep.Bin = cfg.Bin
	fail := func(err error) report {
		rep.OK = false
		rep.Error = err.Error()
		return rep
	}

	token := cfg.Token
	if token == "" {
		t, err := randomToken()
		if err != nil {
			return fail(fmt.Errorf("generate token: %w", err))
		}
		token = t
	}
	stub := &stubMCP{token: token}
	srv := httptest.NewServer(stub)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(parent, cfg.Timeout)
	defer cancel()

	cwd := cfg.Cwd
	if cwd == "" {
		wd, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		cwd = wd
	}

	cmd := exec.Command(cfg.Bin, cfg.Args...) //nolint:gosec // the binary under test is chosen by the operator
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), envMCPURL+"="+srv.URL+"/mcp", envMCPToken+"="+token)
	cmd.Env = append(cmd.Env, cfg.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stderrBuf := &lockedBuffer{}
	cmd.Stderr = stderrBuf
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fail(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fail(err)
	}
	if err := cmd.Start(); err != nil {
		return fail(fmt.Errorf("start %s: %w", cfg.Bin, err))
	}
	exited := make(chan struct{})
	go func() {
		// Kill the whole process group when the deadline passes or the run ends.
		select {
		case <-ctx.Done():
		case <-exited:
			return
		}
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}()
	defer func() {
		cancel()
		_ = stdin.Close()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		_ = cmd.Wait()
		close(exited)
		rep.StderrTail = stderrBuf.tail(stderrTail, token)
		rep.MCPRequests, rep.MCPAuthFailures = stub.stats()
		rep.MCPCalled = rep.MCPRequests > 0
	}()

	cl := newClient(stdin, stdout)
	started := time.Now()
	if _, err := cl.call(ctx, methodInitialize, map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "buddy-acp-smoke", "version": "1.0"},
	}); err != nil {
		return fail(fmt.Errorf("acp initialize: %w", err))
	}
	res, err := cl.call(ctx, methodSessionNew, map[string]any{
		"cwd": cwd,
		"mcpServers": []any{map[string]any{
			"type":    "http",
			"name":    serverName,
			"url":     srv.URL + "/mcp",
			"headers": []map[string]string{{"name": headerToken, "value": token}},
		}},
	})
	if err != nil {
		return fail(fmt.Errorf("acp session/new: %w", err))
	}
	rep.HandshakeMillis = time.Since(started).Milliseconds()
	var sn struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(res, &sn); err != nil || sn.SessionID == "" {
		return fail(errors.New("acp session/new returned no sessionId"))
	}
	rep.SessionID = sn.SessionID

	// Give an agent that connects to MCP servers lazily a moment to finish.
	settle(ctx, stub)

	leaked, checked, err := tokenInCmdline(cmd.Process.Pid, token)
	if err != nil {
		return fail(err)
	}
	rep.CmdlineChecked = checked
	rep.TokenInCmdline = leaked
	if leaked {
		return fail(errors.New("mcp token found in the command line of the agent or one of its child processes"))
	}
	if _, failures := stub.stats(); failures > 0 {
		return fail(fmt.Errorf("mcp server rejected %d request(s): header %s did not match", failures, headerToken))
	}
	rep.OK = true
	return rep
}

// settle waits briefly for in-flight MCP traffic to quiesce.
func settle(ctx context.Context, stub *stubMCP) {
	deadline := time.NewTimer(500 * time.Millisecond)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	last, _ := stub.stats()
	stable := 0
	for stable < 3 {
		select {
		case <-ctx.Done():
			return
		case <-deadline.C:
			return
		case <-tick.C:
			cur, _ := stub.stats()
			if cur == last {
				stable++
			} else {
				stable = 0
				last = cur
			}
		}
	}
}

// tokenInCmdline scans the command line of the child and of every process in
// its process group (wrappers, init shims and forked agents). checked is false
// when /proc is missing.
func tokenInCmdline(pid int, token string) (leaked, checked bool, err error) {
	if _, statErr := os.Stat("/proc/self"); statErr != nil {
		return false, false, nil
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// An agent that dies right after the handshake is a failure.
			return false, false, errors.New("agent exited before the command line check")
		}
		return false, false, fmt.Errorf("read cmdline: %w", err)
	}
	needle := []byte(token)
	if bytes.Contains(raw, needle) {
		return true, true, nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false, false, fmt.Errorf("read /proc: %w", err)
	}
	for _, e := range entries {
		other, convErr := strconv.Atoi(e.Name())
		if convErr != nil || other == pid {
			continue
		}
		if pgid, ok := processGroup(other); !ok || pgid != pid {
			continue
		}
		// Processes may exit while scanning, so read errors are ignored.
		if b, readErr := os.ReadFile("/proc/" + e.Name() + "/cmdline"); readErr == nil && bytes.Contains(b, needle) {
			return true, true, nil
		}
	}
	return false, true, nil
}

// processGroup returns the process group id from /proc/<pid>/stat.
func processGroup(pid int) (int, bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	// The command name is parenthesised and may contain spaces or parentheses.
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return 0, false
	}
	fields := strings.Fields(string(raw[end+1:]))
	// fields: state ppid pgrp ...
	if len(fields) < 3 {
		return 0, false
	}
	pgid, err := strconv.Atoi(fields[2])
	if err != nil {
		return 0, false
	}
	return pgid, true
}
