package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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
			_ = json.NewEncoder(w).Encode(runnerFinishSnapshot{
				HasResult: true,
				Result:    json.RawMessage(`{"status":"succeeded","exitCode":0}`),
				DiffStat:  "a.txt | 1 +",
			})
		case "/v1/stop":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"stopped":true}`))
		case "/v1/exec":
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = w.Write([]byte(
				`{"type":"stdout","data":"hi"}` + "\n" +
					`{"type":"stderr","data":"note"}` + "\n" +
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
	if !snap.HasResult || !strings.Contains(snap.DiffStat, "a.txt") {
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
}
