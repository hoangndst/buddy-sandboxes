package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	envFakeACP  = "GO_FAKE_ACP_MODE"
	modeOK      = "ok"
	modeBadAuth = "badauth"
	modeHang    = "hang"
	modeExit    = "exit"
	modeNoSess  = "nosession"
	modeQuiet   = "quiet"
	modeLeakKid = "leakchild"
	modeSleeper = "sleeper"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv(envFakeACP); mode != "" {
		fakeAgent(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeAgent is a tiny ACP server over stdio used as the binary under test.
func fakeAgent(mode string) {
	switch mode {
	case modeExit:
		return
	case modeSleeper:
		time.Sleep(time.Minute)
		return
	case modeLeakKid:
		// Leak the token only in a forked grandchild's argv.
		kid := exec.Command(os.Args[0], "--api-key="+os.Getenv(envMCPToken)) //nolint:gosec // test helper
		kid.Env = append(os.Environ(), envFakeACP+"="+modeSleeper)
		if err := kid.Start(); err != nil {
			os.Exit(3)
		}
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), maxLine)
	out := json.NewEncoder(os.Stdout)
	for sc.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				MCPServers []struct {
					URL     string `json:"url"`
					Headers []struct {
						Name  string `json:"name"`
						Value string `json:"value"`
					} `json:"headers"`
				} `json:"mcpServers"`
			} `json:"params"`
		}
		if err := json.Unmarshal(sc.Bytes(), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"protocolVersion": 1}})
		case "session/new":
			if mode == modeHang {
				continue
			}
			if mode != modeQuiet && mode != modeLeakKid {
				for _, s := range req.Params.MCPServers {
					hdr := map[string]string{}
					for _, h := range s.Headers {
						hdr[h.Name] = h.Value
					}
					if mode == modeBadAuth {
						hdr[headerToken] = "wrong"
					}
					callStub(s.URL, hdr)
				}
			}
			sid := "sess-1"
			if mode == modeNoSess {
				sid = ""
			}
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"sessionId": sid}})
		}
	}
}

func callStub(url string, hdr map[string]string) {
	for _, method := range []string{"initialize", "tools/list"} {
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `"}`
		r, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		if err != nil {
			return
		}
		r.Header.Set("Content-Type", "application/json")
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			return
		}
		_ = resp.Body.Close()
	}
}

func fakeCfg(t *testing.T, mode string) config {
	t.Helper()
	return config{
		Bin:     os.Args[0],
		Args:    []string{"acp"},
		Timeout: 10 * time.Second,
		Env:     []string{envFakeACP + "=" + mode},
		Cwd:     t.TempDir(),
	}
}

func TestRunSuccess(t *testing.T) {
	rep := run(context.Background(), fakeCfg(t, modeOK))
	if !rep.OK {
		t.Fatalf("expected ok, got %+v", rep)
	}
	if rep.SessionID != "sess-1" {
		t.Errorf("sessionId = %q", rep.SessionID)
	}
	if !rep.MCPCalled || rep.MCPRequests != 2 || rep.MCPAuthFailures != 0 {
		t.Errorf("unexpected mcp stats: %+v", rep)
	}
	if rep.TokenInCmdline {
		t.Errorf("token reported in cmdline")
	}
	if !rep.CmdlineChecked {
		t.Errorf("cmdline was not checked")
	}
}

func TestRunAgentSkipsMCP(t *testing.T) {
	rep := run(context.Background(), fakeCfg(t, modeQuiet))
	if !rep.OK {
		t.Fatalf("expected ok, got %+v", rep)
	}
	if rep.MCPCalled {
		t.Errorf("mcp should not have been called: %+v", rep)
	}
}

func TestRunRejectsWrongHeader(t *testing.T) {
	rep := run(context.Background(), fakeCfg(t, modeBadAuth))
	if rep.OK {
		t.Fatalf("expected failure, got %+v", rep)
	}
	if rep.MCPAuthFailures == 0 || !strings.Contains(rep.Error, "rejected") {
		t.Errorf("unexpected report: %+v", rep)
	}
}

func TestRunDetectsTokenInCmdline(t *testing.T) {
	cfg := fakeCfg(t, modeOK)
	cfg.Token = "bmcp_test_secret_value"
	cfg.Args = []string{"acp", "--api-key=" + cfg.Token}
	rep := run(context.Background(), cfg)
	if rep.OK || !rep.TokenInCmdline {
		t.Fatalf("expected leak failure, got %+v", rep)
	}
	if strings.Contains(rep.Error+rep.StderrTail, cfg.Token) {
		t.Errorf("report leaks the token: %+v", rep)
	}
}

func TestRunDetectsTokenInGrandchildCmdline(t *testing.T) {
	cfg := fakeCfg(t, modeLeakKid)
	cfg.Token = "bmcp_grandchild_secret"
	rep := run(context.Background(), cfg)
	if rep.OK || !rep.TokenInCmdline {
		t.Fatalf("expected leak failure, got %+v", rep)
	}
}

func TestRunTimeout(t *testing.T) {
	cfg := fakeCfg(t, modeHang)
	cfg.Timeout = 500 * time.Millisecond
	start := time.Now()
	rep := run(context.Background(), cfg)
	if rep.OK {
		t.Fatalf("expected failure, got %+v", rep)
	}
	if !strings.Contains(rep.Error, "deadline exceeded") {
		t.Errorf("error = %q", rep.Error)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("run did not honor the timeout")
	}
}

func TestRunAgentExits(t *testing.T) {
	rep := run(context.Background(), fakeCfg(t, modeExit))
	if rep.OK {
		t.Fatalf("expected failure, got %+v", rep)
	}
}

func TestRunEmptySessionID(t *testing.T) {
	rep := run(context.Background(), fakeCfg(t, modeNoSess))
	if rep.OK || !strings.Contains(rep.Error, "sessionId") {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestRunMissingBinary(t *testing.T) {
	cfg := fakeCfg(t, modeOK)
	cfg.Bin = filepath.Join(t.TempDir(), "does-not-exist")
	rep := run(context.Background(), cfg)
	if rep.OK || !strings.Contains(rep.Error, "start") {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestRealMainReportsJSON(t *testing.T) {
	t.Setenv(envFakeACP, modeOK)
	var stdout, stderr bytes.Buffer
	code := realMain([]string{"--bin", os.Args[0], "--args", "acp", "--timeout", "10s"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var rep report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("stdout is not JSON: %v: %s", err, stdout.String())
	}
	if !rep.OK {
		t.Errorf("report not ok: %+v", rep)
	}
}

func TestRealMainFailureExitCode(t *testing.T) {
	t.Setenv(envFakeACP, modeNoSess)
	var stdout, stderr bytes.Buffer
	code := realMain([]string{"--bin", os.Args[0], "--timeout", "5s"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit %d, want 1; stdout=%s", code, stdout.String())
	}
}

func TestRealMainRuntimeSpec(t *testing.T) {
	t.Setenv(envFakeACP, modeOK)
	spec := filepath.Join(t.TempDir(), "spec.json")
	body := `{"schemaVersion":1,"workDir":"` + t.TempDir() + `","mcpServers":[]}`
	if err := os.WriteFile(spec, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := realMain([]string{"--bin", os.Args[0], "--runtime-spec", spec, "--timeout", "10s"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit %d, stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
}

func TestRealMainBadFlagsAndSpec(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := realMain([]string{"--nope"}, &stdout, &stderr); code != 2 {
		t.Errorf("bad flag exit = %d", code)
	}
	missing := filepath.Join(t.TempDir(), "missing.json")
	if code := realMain([]string{"--runtime-spec", missing}, &stdout, &stderr); code != 2 {
		t.Errorf("missing spec exit = %d", code)
	}
}

func TestStubMCPAuth(t *testing.T) {
	stub := &stubMCP{token: "abc"}
	do := func(token, body string) int {
		r, _ := http.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		if token != "" {
			r.Header.Set(headerToken, token)
		}
		w := &recorder{h: http.Header{}}
		stub.ServeHTTP(w, r)
		return w.code
	}
	if got := do("", `{"id":1,"method":"initialize"}`); got != http.StatusUnauthorized {
		t.Errorf("missing header: %d", got)
	}
	if got := do("nope", `{"id":1,"method":"initialize"}`); got != http.StatusUnauthorized {
		t.Errorf("wrong header: %d", got)
	}
	if got := do("abc", `{"id":1,"method":"tools/list"}`); got != http.StatusOK {
		t.Errorf("valid header: %d", got)
	}
	if got := do("abc", `{"method":"notifications/initialized"}`); got != http.StatusAccepted {
		t.Errorf("notification: %d", got)
	}
	if req, fails := stub.stats(); req != 4 || fails != 2 {
		t.Errorf("stats = %d/%d", req, fails)
	}
}

type recorder struct {
	h    http.Header
	code int
	body bytes.Buffer
}

func (r *recorder) Header() http.Header { return r.h }

func (r *recorder) Write(p []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.body.Write(p)
}

func (r *recorder) WriteHeader(c int) { r.code = c }
