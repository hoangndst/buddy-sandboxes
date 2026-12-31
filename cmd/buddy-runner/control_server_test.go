package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestControlServerAuthAndEndpoints(t *testing.T) {
	origPrefix := allowedWritePrefix
	tmpDir := t.TempDir()
	allowedWritePrefix = tmpDir
	t.Cleanup(func() { allowedWritePrefix = origPrefix })

	const token = "test-control-token"
	srv := httptest.NewServer(newControlHandler(newControlTokenStore(token)))
	t.Cleanup(srv.Close)

	t.Run("healthz is open", func(t *testing.T) {
		resp, err := http.Get(srv.URL + "/healthz")
		if err != nil {
			t.Fatalf("GET /healthz: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
	})

	t.Run("rejects missing or wrong token", func(t *testing.T) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/finish-snapshot", bytes.NewReader([]byte(`{}`)))
		req.Header.Set(controlTokenHdr, "wrong")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /v1/finish-snapshot: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d", resp.StatusCode)
		}
	})

	t.Run("writes batch files and reads finish snapshot", func(t *testing.T) {
		resultPath := filepath.Join(tmpDir, "result.json")
		body, _ := json.Marshal(controlFilesRequest{
			Files: []controlFileItem{
				{Path: resultPath, Content: []byte(`{"specVersion":"1","status":"succeeded","exitCode":0,"summary":"ok"}`)},
			},
		})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/files", bytes.NewReader(body))
		req.Header.Set(controlTokenHdr, token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /v1/files: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 from /v1/files, got %d", resp.StatusCode)
		}

		snapBody, _ := json.Marshal(controlSnapshotRequest{ResultFile: resultPath, WorkDir: tmpDir})
		snapReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/finish-snapshot", bytes.NewReader(snapBody))
		snapReq.Header.Set(controlTokenHdr, token)
		snapResp, err := http.DefaultClient.Do(snapReq)
		if err != nil {
			t.Fatalf("POST /v1/finish-snapshot: %v", err)
		}
		defer func() { _ = snapResp.Body.Close() }()
		var snap finishSnapshot
		if err := json.NewDecoder(snapResp.Body).Decode(&snap); err != nil {
			t.Fatalf("decode snapshot: %v", err)
		}
		if !snap.HasResult || !strings.Contains(string(snap.Result), `"summary":"ok"`) {
			t.Fatalf("unexpected snapshot: %+v", snap)
		}
	})

	t.Run("exec streams ndjson and strips control env vars", func(t *testing.T) {
		t.Setenv(controlTokenEnv, "must-not-leak")
		execBody, _ := json.Marshal(controlExecRequest{
			Command: []string{"sh", "-c", "printf 'hello'; printf 'warn' >&2; printf ':%s' \"$BUDDY_RUNNER_CONTROL_TOKEN\""},
		})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/exec", bytes.NewReader(execBody))
		req.Header.Set(controlTokenHdr, token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /v1/exec: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 from /v1/exec, got %d", resp.StatusCode)
		}

		var stdout, stderr strings.Builder
		gotExit := false
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			var ev controlExecEvent
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				t.Fatalf("decode ndjson event: %v", err)
			}
			switch ev.Type {
			case "stdout":
				stdout.Write(ev.Data)
			case "stderr":
				stderr.Write(ev.Data)
			case "exit":
				gotExit = true
				if ev.Code != 0 {
					t.Fatalf("expected exit code 0, got %d (%s)", ev.Code, ev.Err)
				}
			}
		}
		if !gotExit || stdout.String() != "hello:" || stderr.String() != "warn" {
			t.Fatalf("unexpected exec stream: exit=%v stdout=%q stderr=%q", gotExit, stdout.String(), stderr.String())
		}
	})

	t.Run("files endpoint rejects path traversal", func(t *testing.T) {
		outside := filepath.Join(filepath.Dir(tmpDir), "escape.txt")
		body, _ := json.Marshal(controlFilesRequest{
			Files: []controlFileItem{{Path: outside, Content: []byte("bad")}},
		})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/files", bytes.NewReader(body))
		req.Header.Set(controlTokenHdr, token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST /v1/files: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 on traversal, got %d", resp.StatusCode)
		}
		if _, statErr := os.Stat(outside); statErr == nil {
			t.Fatalf("traversal file should not exist")
		}
	})
}

func TestControlTokenStoreRotation(t *testing.T) {
	store := newControlTokenStore("")
	if store.Match("anything") {
		t.Fatalf("empty store must reject tokens")
	}
	if err := store.Set("short"); err == nil {
		t.Fatalf("expected error for short token")
	}
	const tok = "0123456789abcdef0123456789abcdef"
	if err := store.Set(tok); err != nil {
		t.Fatalf("Set valid token: %v", err)
	}
	if !store.Match(tok) || store.Match("wrong-token-value-123456") {
		t.Fatalf("unexpected Match results after Set")
	}
}

func TestControlTokenSocketEndToEnd(t *testing.T) {
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "control.sock")
	store := newControlTokenStore("")
	closeSock := startControlTokenSocketAt(sockPath, store)
	t.Cleanup(closeSock)

	const tok = "0123456789abcdef0123456789abcdef"
	if err := runControlTokenToSocket(strings.NewReader(tok+"\n"), sockPath); err != nil {
		t.Fatalf("runControlTokenToSocket: %v", err)
	}
	if !store.Match(tok) {
		t.Fatalf("expected token store to match bootstrapped token")
	}
}

func TestControlExecInteractiveStdin(t *testing.T) {
	const token = "test-control-token"
	srv := httptest.NewServer(newControlHandler(newControlTokenStore(token)))
	t.Cleanup(srv.Close)

	execBody, _ := json.Marshal(controlExecRequest{
		Command:     []string{"cat"},
		ExecID:      "exec-interactive-1",
		Interactive: true,
	})
	execReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/exec", bytes.NewReader(execBody))
	execReq.Header.Set(controlTokenHdr, token)
	execResp, err := http.DefaultClient.Do(execReq)
	if err != nil {
		t.Fatalf("POST /v1/exec: %v", err)
	}
	defer func() { _ = execResp.Body.Close() }()
	if execResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /v1/exec, got %d", execResp.StatusCode)
	}

	sendStdin := func(data string, closeAfter bool) int {
		t.Helper()
		b, _ := json.Marshal(controlStdinRequest{
			ExecID: "exec-interactive-1",
			Data:   []byte(data),
			Close:  closeAfter,
		})
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/stdin", bytes.NewReader(b))
		req.Header.Set(controlTokenHdr, token)
		resp, doErr := http.DefaultClient.Do(req)
		if doErr != nil {
			t.Fatalf("POST /v1/stdin: %v", doErr)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	if code := sendStdin("hello ", false); code != http.StatusOK {
		t.Fatalf("expected 200 for first stdin chunk, got %d", code)
	}
	if code := sendStdin("world", true); code != http.StatusOK {
		t.Fatalf("expected 200 for closing stdin chunk, got %d", code)
	}

	var stdout strings.Builder
	gotExit := false
	scanner := bufio.NewScanner(execResp.Body)
	for scanner.Scan() {
		var ev controlExecEvent
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			t.Fatalf("decode event: %v", err)
		}
		switch ev.Type {
		case "stdout":
			_, _ = stdout.Write(ev.Data)
		case "exit":
			gotExit = true
			if ev.Code != 0 {
				t.Fatalf("expected exit 0, got %d (%s)", ev.Code, ev.Err)
			}
		}
	}
	if !gotExit || stdout.String() != "hello world" {
		t.Fatalf("unexpected interactive output: exit=%v stdout=%q", gotExit, stdout.String())
	}

	if code := sendStdin("late", false); code != http.StatusNotFound && code != http.StatusConflict {
		t.Fatalf("expected 404 or 409 after exec finished, got %d", code)
	}
}
