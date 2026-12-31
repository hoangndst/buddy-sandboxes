package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testMTLSFixtures struct {
	caCertPEM     string
	caPool        *x509.CertPool
	serverCertPEM string
	serverKeyPEM  string
	clientCert    tls.Certificate
	bundleJSON    []byte
}

func generateTestMTLSFixtures(t *testing.T) testMTLSFixtures {
	t.Helper()
	const serverIP = "127.0.0.1"
	now := time.Now().UTC()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-runner-ca"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}
	caCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caPool := x509.NewCertPool()
	if !caPool.AppendCertsFromPEM(caCertPEM) {
		t.Fatalf("append CA cert to pool")
	}

	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate server key: %v", err)
	}
	serverTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: serverIP},
		IPAddresses:  []net.IP{net.ParseIP(serverIP)},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTmpl, caCert, &serverKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create server cert: %v", err)
	}
	serverKeyDER, err := x509.MarshalECPrivateKey(serverKey)
	if err != nil {
		t.Fatalf("marshal server key: %v", err)
	}
	serverCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})
	serverKeyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: serverKeyDER})

	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}
	clientTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3),
		Subject:      pkix.Name{CommonName: "test-buddy-api"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTmpl, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create client cert: %v", err)
	}
	clientKeyDER, err := x509.MarshalECPrivateKey(clientKey)
	if err != nil {
		t.Fatalf("marshal client key: %v", err)
	}
	clientCert, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: clientKeyDER}),
	)
	if err != nil {
		t.Fatalf("load client keypair: %v", err)
	}

	bundleJSON, err := json.Marshal(controlMTLSBundle{
		ServerCertPEM: string(serverCertPEM),
		ServerKeyPEM:  string(serverKeyPEM),
		CACertPEM:     string(caCertPEM),
	})
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}

	return testMTLSFixtures{
		caCertPEM:     string(caCertPEM),
		caPool:        caPool,
		serverCertPEM: string(serverCertPEM),
		serverKeyPEM:  string(serverKeyPEM),
		clientCert:    clientCert,
		bundleJSON:    bundleJSON,
	}
}

func startTestControlMTLSServer(t *testing.T) (baseURL string, sockPath string) {
	t.Helper()
	store := newControlTLSStore()
	sockPath = filepath.Join(t.TempDir(), "control.sock")
	closeSock := startControlTokenSocketAt(sockPath, store)
	t.Cleanup(closeSock)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	tlsLn := newControlTLSListener(ln, store)
	srv := &http.Server{
		Handler:           newControlHandler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = srv.Serve(tlsLn) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return "https://" + ln.Addr().String(), sockPath
}

func newMTLSClient(cfg *tls.Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: cfg,
		},
		Timeout: 5 * time.Second,
	}
}

func TestControlMTLSHandshake(t *testing.T) {
	fix := generateTestMTLSFixtures(t)
	untrustedFix := generateTestMTLSFixtures(t)
	baseURL, sockPath := startTestControlMTLSServer(t)

	validClient := newMTLSClient(&tls.Config{
		MinVersion:   tls.VersionTLS13,
		RootCAs:      fix.caPool,
		Certificates: []tls.Certificate{fix.clientCert},
		ServerName:   "127.0.0.1",
	})

	t.Run("fails closed before bootstrap", func(t *testing.T) {
		resp, err := validClient.Get(baseURL + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("expected TLS handshake failure before bootstrap")
		}
		plainURL := strings.Replace(baseURL, "https://", "http://", 1)
		plainResp, plainErr := http.Get(plainURL + "/healthz")
		if plainErr == nil {
			_ = plainResp.Body.Close()
			if plainResp.StatusCode != http.StatusBadRequest {
				t.Fatalf("expected plaintext HTTP rejection before bootstrap, got %d", plainResp.StatusCode)
			}
		}
	})

	t.Run("bootstraps via unix socket with pretty-printed JSON", func(t *testing.T) {
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, fix.bundleJSON, "", "  "); err != nil {
			t.Fatalf("indent bundle json: %v", err)
		}
		if err := runControlTokenToSocket(&pretty, sockPath); err != nil {
			t.Fatalf("runControlTokenToSocket: %v", err)
		}
	})

	t.Run("healthz requires TLS 1.3 mTLS", func(t *testing.T) {
		resp, err := validClient.Get(baseURL + "/healthz")
		if err != nil {
			t.Fatalf("GET /healthz: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		if resp.TLS == nil || resp.TLS.Version != tls.VersionTLS13 {
			t.Fatalf("expected TLS 1.3 connection, got %+v", resp.TLS)
		}
	})

	t.Run("rejects missing client cert", func(t *testing.T) {
		noCertClient := newMTLSClient(&tls.Config{
			MinVersion: tls.VersionTLS13,
			RootCAs:    fix.caPool,
			ServerName: "127.0.0.1",
		})
		resp, err := noCertClient.Get(baseURL + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("expected handshake failure without client cert")
		}
	})

	t.Run("rejects untrusted client cert", func(t *testing.T) {
		badClient := newMTLSClient(&tls.Config{
			MinVersion:   tls.VersionTLS13,
			RootCAs:      fix.caPool,
			Certificates: []tls.Certificate{untrustedFix.clientCert},
			ServerName:   "127.0.0.1",
		})
		resp, err := badClient.Get(baseURL + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			t.Fatalf("expected handshake failure with untrusted client cert")
		}
	})

	t.Run("rejects plaintext HTTP after bootstrap", func(t *testing.T) {
		plainURL := strings.Replace(baseURL, "https://", "http://", 1)
		resp, err := http.Get(plainURL + "/healthz")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("expected plaintext HTTP rejection after bootstrap, got %d", resp.StatusCode)
			}
		}
	})
}

func TestControlMTLSEndpoints(t *testing.T) {
	origPrefix := allowedWritePrefix
	tmpDir := t.TempDir()
	allowedWritePrefix = tmpDir
	t.Cleanup(func() { allowedWritePrefix = origPrefix })

	fix := generateTestMTLSFixtures(t)
	baseURL, sockPath := startTestControlMTLSServer(t)
	if err := runControlTokenToSocket(bytes.NewReader(fix.bundleJSON), sockPath); err != nil {
		t.Fatalf("runControlTokenToSocket: %v", err)
	}
	validClient := newMTLSClient(&tls.Config{
		MinVersion:   tls.VersionTLS13,
		RootCAs:      fix.caPool,
		Certificates: []tls.Certificate{fix.clientCert},
		ServerName:   "127.0.0.1",
	})

	t.Run("writes batch files and reads finish snapshot", func(t *testing.T) {
		resultPath := filepath.Join(tmpDir, "result.json")
		body, _ := json.Marshal(controlFilesRequest{
			Files: []controlFileItem{
				{Path: resultPath, Content: []byte(`{"specVersion":"1","status":"succeeded","exitCode":0,"summary":"ok"}`)},
			},
		})
		resp, err := validClient.Post(baseURL+"/v1/files", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("POST /v1/files: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 from /v1/files, got %d", resp.StatusCode)
		}

		snapBody, _ := json.Marshal(controlSnapshotRequest{ResultFile: resultPath, WorkDir: tmpDir})
		snapResp, err := validClient.Post(baseURL+"/v1/finish-snapshot", "application/json", bytes.NewReader(snapBody))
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
		t.Setenv("BUDDY_RUNNER_CONTROL_SECRET", "must-not-leak")
		execBody, _ := json.Marshal(controlExecRequest{
			Command: []string{"sh", "-c", "printf 'hello'; printf 'warn' >&2; printf ':%s' \"$BUDDY_RUNNER_CONTROL_SECRET\""},
		})
		resp, err := validClient.Post(baseURL+"/v1/exec", "application/json", bytes.NewReader(execBody))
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
		resp, err := validClient.Post(baseURL+"/v1/files", "application/json", bytes.NewReader(body))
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

	t.Run("stop endpoint rejects missing sessionId over mTLS", func(t *testing.T) {
		resp, err := validClient.Post(baseURL+"/v1/stop", "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("POST /v1/stop: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected 400 from /v1/stop, got %d", resp.StatusCode)
		}
	})
}

func TestControlTLSStoreValidation(t *testing.T) {
	store := newControlTLSStore()
	if cfg, err := store.GetConfigForClient(nil); err == nil || cfg != nil {
		t.Fatalf("expected unbootstrapped store to fail closed")
	}

	fix := generateTestMTLSFixtures(t)
	invalidCases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"invalid json", "{bad"},
		{"missing ca", mustMarshal(t, controlMTLSBundle{ServerCertPEM: fix.serverCertPEM, ServerKeyPEM: fix.serverKeyPEM})},
		{
			"bad ca",
			mustMarshal(t, controlMTLSBundle{
				ServerCertPEM: fix.serverCertPEM,
				ServerKeyPEM:  fix.serverKeyPEM,
				CACertPEM:     "not-pem",
			}),
		},
		{
			"bad keypair",
			mustMarshal(t, controlMTLSBundle{
				ServerCertPEM: fix.serverCertPEM,
				ServerKeyPEM:  "not-key",
				CACertPEM:     fix.caCertPEM,
			}),
		},
	}
	for _, tc := range invalidCases {
		if err := store.SetBundle([]byte(tc.raw)); err == nil {
			t.Fatalf("%s: expected SetBundle error", tc.name)
		}
	}

	if err := store.SetBundle(fix.bundleJSON); err != nil {
		t.Fatalf("SetBundle valid: %v", err)
	}
	cfg, err := store.GetConfigForClient(nil)
	if err != nil || cfg == nil {
		t.Fatalf("GetConfigForClient after SetBundle: cfg=%v err=%v", cfg, err)
	}
	if cfg.MinVersion != tls.VersionTLS13 || cfg.ClientAuth != tls.RequireAndVerifyClientCert {
		t.Fatalf("unexpected tls config: min=%x auth=%v", cfg.MinVersion, cfg.ClientAuth)
	}
}

func mustMarshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func TestControlExecInteractiveStdinOverMTLS(t *testing.T) {
	fix := generateTestMTLSFixtures(t)
	baseURL, sockPath := startTestControlMTLSServer(t)
	if err := runControlTokenToSocket(bytes.NewReader(fix.bundleJSON), sockPath); err != nil {
		t.Fatalf("bootstrap socket: %v", err)
	}
	client := newMTLSClient(&tls.Config{
		MinVersion:   tls.VersionTLS13,
		RootCAs:      fix.caPool,
		Certificates: []tls.Certificate{fix.clientCert},
		ServerName:   "127.0.0.1",
	})

	execBody, _ := json.Marshal(controlExecRequest{
		Command:     []string{"cat"},
		ExecID:      "exec-interactive-1",
		Interactive: true,
	})
	execResp, err := client.Post(baseURL+"/v1/exec", "application/json", bytes.NewReader(execBody))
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
		resp, doErr := client.Post(baseURL+"/v1/stdin", "application/json", bytes.NewReader(b))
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
