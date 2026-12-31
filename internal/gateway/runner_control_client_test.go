package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestRunnerControlClient(t *testing.T) {
	const token = "runner-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(runnerControlTokenHeader) != token {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		switch r.URL.Path {
		case "/v1/files":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"written":1}`))
		case "/v1/finish-snapshot":
			w.Header().Set("Content-Type", "application/json")
			hasRes := true
			_ = json.NewEncoder(w).Encode(runnerFinishSnapshot{
				HasResult: &hasRes,
				Result:    json.RawMessage(`{"status":"succeeded","exitCode":0}`),
				DiffStat:  "a.txt | 1 +",
			})
		case "/v1/stop":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"stopped":true}`))
		case "/v1/exec":
			w.Header().Set("Content-Type", "application/x-ndjson")
			hi := base64.StdEncoding.EncodeToString([]byte("hi"))
			note := base64.StdEncoding.EncodeToString([]byte("note"))
			_, _ = w.Write([]byte(
				`{"type":"stdout","data":"` + hi + `"}` + "\n" +
					`{"type":"stderr","data":"` + note + `"}` + "\n" +
					`{"type":"exit","code":0}` + "\n",
			))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := NewRunnerControlClient()
	ctx := t.Context()

	if err := client.WriteFiles(ctx, srv.URL, token, []RunnerControlFile{
		{Path: "/run/buddy/task.json", Content: []byte(`{}`)},
	}); err != nil {
		t.Fatalf("WriteFiles: %v", err)
	}

	snap, err := client.FinishSnapshot(ctx, srv.URL, token, "/run/buddy/result.json", "/workspace", true)
	if err != nil {
		t.Fatalf("FinishSnapshot: %v", err)
	}
	if snap.HasResult == nil || !*snap.HasResult || !strings.Contains(snap.DiffStat, "a.txt") {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	if err := client.Stop(ctx, srv.URL, token, "harness-1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code, err := client.ExecStream(ctx, srv.URL, token, []string{"echo", "hi"}, "/workspace", nil, &stdout, &stderr)
	if err != nil || code != 0 {
		t.Fatalf("ExecStream: code=%d err=%v", code, err)
	}
	if stdout.String() != "hi" || stderr.String() != "note" {
		t.Fatalf("unexpected streams: out=%q err=%q", stdout.String(), stderr.String())
	}

	if err := client.Stop(ctx, srv.URL, "wrong", "harness-1"); err == nil {
		t.Fatalf("expected error on unauthorized request")
	}

	if _, err := client.ExecStream(ctx, srv.URL, "wrong", []string{"echo", "hi"}, "/workspace", nil, &stdout, &stderr); !errors.Is(err, errRunnerExecNotStarted) {
		t.Fatalf("expected errRunnerExecNotStarted on HTTP 401, got %v", err)
	}

	dropSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		chunk := base64.StdEncoding.EncodeToString([]byte("partial"))
		_, _ = w.Write([]byte(`{"type":"stdout","data":"` + chunk + `"}` + "\n"))
	}))
	t.Cleanup(dropSrv.Close)

	var partial bytes.Buffer
	if _, err := client.ExecStream(ctx, dropSrv.URL, token, []string{"echo", "hi"}, "/workspace", nil, &partial, nil); err == nil || errors.Is(err, errRunnerExecNotStarted) {
		t.Fatalf("expected started stream error (not errRunnerExecNotStarted), got %v", err)
	}
	if partial.String() != "partial" {
		t.Fatalf("expected partial stdout before disconnect, got %q", partial.String())
	}
}

func TestRunnerControlClientInteractiveStdin(t *testing.T) {
	const token = "runner-secret"
	var stdinMu sync.Mutex
	var gotStdin bytes.Buffer
	stdinClosed := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(runnerControlTokenHeader) != token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/exec":
			w.Header().Set("Content-Type", "application/x-ndjson")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-stdinClosed
			stdinMu.Lock()
			chunk := base64.StdEncoding.EncodeToString(gotStdin.Bytes())
			stdinMu.Unlock()
			_, _ = w.Write([]byte(`{"type":"stdout","data":"` + chunk + `"}` + "\n" + `{"type":"exit","code":0}` + "\n"))
		case "/v1/stdin":
			var req struct {
				ExecID string `json:"execId"`
				Data   []byte `json:"data"`
				Close  bool   `json:"close"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			stdinMu.Lock()
			gotStdin.Write(req.Data)
			stdinMu.Unlock()
			if req.Close {
				select {
				case stdinClosed <- struct{}{}:
				default:
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"written":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := NewRunnerControlClient()
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("ping "))
		_, _ = pw.Write([]byte("pong"))
		_ = pw.Close()
	}()

	var out bytes.Buffer
	code, err := client.ExecStreamWithStdin(t.Context(), srv.URL, token, "exec-1", []string{"cat"}, "/workspace", pr, &out, nil)
	if err != nil || code != 0 {
		t.Fatalf("ExecStreamWithStdin: code=%d err=%v", code, err)
	}
	if out.String() != "ping pong" {
		t.Fatalf("expected echoed interactive stdin 'ping pong', got %q", out.String())
	}
}
