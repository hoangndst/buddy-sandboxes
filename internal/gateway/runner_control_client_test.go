package gateway

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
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

func newTestMTLSServer(t *testing.T, handler http.Handler) (*httptest.Server, *tls.Config) {
	t.Helper()
	ca, err := NewRunnerCA()
	if err != nil {
		t.Fatalf("NewRunnerCA: %v", err)
	}
	bundleJSON, clientTLSCfg, err := ca.IssueServerBundle("127.0.0.1")
	if err != nil {
		t.Fatalf("IssueServerBundle: %v", err)
	}
	var bundle RunnerMTLSBundle
	if err := json.Unmarshal(bundleJSON, &bundle); err != nil {
		t.Fatalf("unmarshal bundle: %v", err)
	}
	serverCert, err := tls.X509KeyPair([]byte(bundle.ServerCertPEM), []byte(bundle.ServerKeyPEM))
	if err != nil {
		t.Fatalf("load server key pair: %v", err)
	}
	caPool := x509.NewCertPool()
	if !caPool.AppendCertsFromPEM([]byte(bundle.CACertPEM)) {
		t.Fatalf("append CA cert failed")
	}

	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS13,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    caPool,
		Certificates: []tls.Certificate{serverCert},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, clientTLSCfg
}

func TestRunnerControlClientMTLS(t *testing.T) {
	srv, clientTLSCfg := newTestMTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

	client := NewRunnerControlClient(clientTLSCfg)
	ctx := t.Context()

	if err := client.WriteFiles(ctx, srv.URL, []RunnerControlFile{
		{Path: "/run/buddy/task.json", Content: []byte(`{}`)},
	}); err != nil {
		t.Fatalf("WriteFiles: %v", err)
	}

	snap, err := client.FinishSnapshot(ctx, srv.URL, "/run/buddy/result.json", "/workspace", true)
	if err != nil {
		t.Fatalf("FinishSnapshot: %v", err)
	}
	if snap.HasResult == nil || !*snap.HasResult || !strings.Contains(snap.DiffStat, "a.txt") {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	if err := client.Stop(ctx, srv.URL, "harness-1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code, err := client.ExecStream(ctx, srv.URL, []string{"echo", "hi"}, "/workspace", nil, &stdout, &stderr)
	if err != nil || code != 0 {
		t.Fatalf("ExecStream: code=%d err=%v", code, err)
	}
	if stdout.String() != "hi" || stderr.String() != "note" {
		t.Fatalf("unexpected streams: out=%q err=%q", stdout.String(), stderr.String())
	}

	// Missing client cert must be rejected by TLS 1.3 mTLS server.
	noCertTLS := &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs:    clientTLSCfg.RootCAs,
		ServerName: "127.0.0.1",
	}
	noCertClient := NewRunnerControlClient(noCertTLS)
	if err := noCertClient.Stop(ctx, srv.URL, "harness-1"); err == nil {
		t.Fatalf("expected TLS error when client cert is missing")
	}
	if _, err := noCertClient.ExecStream(ctx, srv.URL, []string{"echo", "hi"}, "/workspace", nil, &stdout, &stderr); !errors.Is(err, errRunnerExecNotStarted) {
		t.Fatalf("expected errRunnerExecNotStarted when client cert is missing, got %v", err)
	}

	// Client cert signed by an untrusted CA must be rejected.
	otherCA, err := NewRunnerCA()
	if err != nil {
		t.Fatalf("NewRunnerCA (other): %v", err)
	}
	wrongCertTLS := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{otherCA.clientCert},
		RootCAs:      clientTLSCfg.RootCAs,
		ServerName:   "127.0.0.1",
	}
	wrongCertClient := NewRunnerControlClient(wrongCertTLS)
	if err := wrongCertClient.Stop(ctx, srv.URL, "harness-1"); err == nil {
		t.Fatalf("expected TLS error when client cert is from untrusted CA")
	}

	// Pre-start HTTP error returns errRunnerExecNotStarted.
	errSrv, errTLSCfg := newTestMTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	}))
	errClient := NewRunnerControlClient(errTLSCfg)
	if _, err := errClient.ExecStream(ctx, errSrv.URL, []string{"echo", "hi"}, "/workspace", nil, &stdout, &stderr); !errors.Is(err, errRunnerExecNotStarted) {
		t.Fatalf("expected errRunnerExecNotStarted on HTTP 500, got %v", err)
	}

	// Mid-stream disconnect returns a started error (not errRunnerExecNotStarted).
	dropSrv, dropTLSCfg := newTestMTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		chunk := base64.StdEncoding.EncodeToString([]byte("partial"))
		_, _ = w.Write([]byte(`{"type":"stdout","data":"` + chunk + `"}` + "\n"))
	}))
	dropClient := NewRunnerControlClient(dropTLSCfg)

	var partial bytes.Buffer
	if _, err := dropClient.ExecStream(ctx, dropSrv.URL, []string{"echo", "hi"}, "/workspace", nil, &partial, nil); err == nil || errors.Is(err, errRunnerExecNotStarted) {
		t.Fatalf("expected started stream error (not errRunnerExecNotStarted), got %v", err)
	}
	if partial.String() != "partial" {
		t.Fatalf("expected partial stdout before disconnect, got %q", partial.String())
	}
}

func TestRunnerControlClientInteractiveStdin(t *testing.T) {
	var stdinMu sync.Mutex
	var gotStdin bytes.Buffer
	stdinClosed := make(chan struct{}, 1)

	srv, clientTLSCfg := newTestMTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

	client := NewRunnerControlClient(clientTLSCfg)
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write([]byte("ping "))
		_, _ = pw.Write([]byte("pong"))
		_ = pw.Close()
	}()

	var out bytes.Buffer
	code, err := client.ExecStreamWithStdin(t.Context(), srv.URL, "exec-1", []string{"cat"}, "/workspace", pr, &out, nil)
	if err != nil || code != 0 {
		t.Fatalf("ExecStreamWithStdin: code=%d err=%v", code, err)
	}
	if out.String() != "ping pong" {
		t.Fatalf("expected echoed interactive stdin 'ping pong', got %q", out.String())
	}
}
