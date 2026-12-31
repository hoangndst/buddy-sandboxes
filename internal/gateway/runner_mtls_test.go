package gateway

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func parseCertPEM(t *testing.T, certPEM string) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		t.Fatalf("failed to decode PEM block")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	return cert
}

func newMTLSServer(t *testing.T, bundleJSON []byte) *httptest.Server {
	t.Helper()
	var bundle RunnerMTLSBundle
	if err := json.Unmarshal(bundleJSON, &bundle); err != nil {
		t.Fatalf("unmarshal bundle: %v", err)
	}
	serverCert, err := tls.X509KeyPair([]byte(bundle.ServerCertPEM), []byte(bundle.ServerKeyPEM))
	if err != nil {
		t.Fatalf("load server key pair: %v", err)
	}
	clientCAPool := x509.NewCertPool()
	if !clientCAPool.AppendCertsFromPEM([]byte(bundle.CACertPEM)) {
		t.Fatalf("append CA cert to pool failed")
	}

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    clientCAPool,
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestRunnerCA_NewAndCertProperties(t *testing.T) {
	ca, err := NewRunnerCA()
	if err != nil {
		t.Fatalf("NewRunnerCA: %v", err)
	}

	if ca.caCert.Subject.CommonName != runnerCACommonName {
		t.Fatalf("CA CN = %q, want %q", ca.caCert.Subject.CommonName, runnerCACommonName)
	}
	if !ca.caCert.IsCA {
		t.Fatalf("expected CA cert IsCA=true")
	}
	if ca.caCert.KeyUsage&x509.KeyUsageCertSign == 0 || ca.caCert.KeyUsage&x509.KeyUsageCRLSign == 0 {
		t.Fatalf("unexpected CA KeyUsage: %v", ca.caCert.KeyUsage)
	}
	caTTL := ca.caCert.NotAfter.Sub(ca.caCert.NotBefore)
	if caTTL < 364*24*time.Hour || caTTL > 366*24*time.Hour {
		t.Fatalf("unexpected CA validity duration: %v", caTTL)
	}

	clientCert, err := x509.ParseCertificate(ca.clientCert.Certificate[0])
	if err != nil {
		t.Fatalf("parse client cert: %v", err)
	}
	if clientCert.Subject.CommonName != runnerClientCommonName {
		t.Fatalf("client CN = %q, want %q", clientCert.Subject.CommonName, runnerClientCommonName)
	}
	if clientCert.KeyUsage != x509.KeyUsageDigitalSignature {
		t.Fatalf("unexpected client KeyUsage: %v", clientCert.KeyUsage)
	}
	if len(clientCert.ExtKeyUsage) != 1 || clientCert.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		t.Fatalf("unexpected client ExtKeyUsage: %v", clientCert.ExtKeyUsage)
	}
}

func TestRunnerCA_IssueServerBundle_IPv4AndIPv6(t *testing.T) {
	ca, err := NewRunnerCA()
	if err != nil {
		t.Fatalf("NewRunnerCA: %v", err)
	}

	cases := []struct {
		name  string
		podIP string
		want  string
	}{
		{name: "ipv4", podIP: "10.244.1.42", want: "10.244.1.42"},
		{name: "ipv6", podIP: "fd00::1234", want: "fd00::1234"},
		{name: "ipv4 loopback", podIP: "127.0.0.1", want: "127.0.0.1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bundleJSON, tlsCfg, err := ca.IssueServerBundle(tc.podIP)
			if err != nil {
				t.Fatalf("IssueServerBundle(%q): %v", tc.podIP, err)
			}

			var bundle RunnerMTLSBundle
			if err := json.Unmarshal(bundleJSON, &bundle); err != nil {
				t.Fatalf("unmarshal bundle: %v", err)
			}
			if bundle.ServerCertPEM == "" || bundle.ServerKeyPEM == "" || bundle.CACertPEM == "" {
				t.Fatalf("bundle has empty field: %+v", bundle)
			}

			serverCert := parseCertPEM(t, bundle.ServerCertPEM)
			if len(serverCert.IPAddresses) != 1 || !serverCert.IPAddresses[0].Equal(net.ParseIP(tc.want)) {
				t.Fatalf("server IPAddresses = %v, want [%s]", serverCert.IPAddresses, tc.want)
			}
			if serverCert.KeyUsage != x509.KeyUsageDigitalSignature {
				t.Fatalf("unexpected server KeyUsage: %v", serverCert.KeyUsage)
			}
			if len(serverCert.ExtKeyUsage) != 1 || serverCert.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth {
				t.Fatalf("unexpected server ExtKeyUsage: %v", serverCert.ExtKeyUsage)
			}
			serverTTL := serverCert.NotAfter.Sub(serverCert.NotBefore)
			if serverTTL < 23*time.Hour || serverTTL > 25*time.Hour {
				t.Fatalf("unexpected server validity duration: %v", serverTTL)
			}

			if tlsCfg.MinVersion != tls.VersionTLS13 {
				t.Fatalf("MinVersion = %x, want TLS 1.3 (%x)", tlsCfg.MinVersion, tls.VersionTLS13)
			}
			if tlsCfg.ServerName != tc.want {
				t.Fatalf("ServerName = %q, want %q", tlsCfg.ServerName, tc.want)
			}
			if len(tlsCfg.Certificates) != 1 {
				t.Fatalf("expected 1 client cert, got %d", len(tlsCfg.Certificates))
			}
			if tlsCfg.RootCAs == nil {
				t.Fatalf("expected RootCAs to be populated")
			}
		})
	}
}

func TestRunnerCA_IssueServerBundle_InvalidIP(t *testing.T) {
	ca, err := NewRunnerCA()
	if err != nil {
		t.Fatalf("NewRunnerCA: %v", err)
	}

	invalid := []string{"", "   ", "not-an-ip", "example.com", "10.0.0.999", "10.0.0.1:9095"}
	for _, ip := range invalid {
		if _, _, err := ca.IssueServerBundle(ip); err == nil {
			t.Errorf("IssueServerBundle(%q) succeeded, want error", ip)
		}
	}

	var nilCA *RunnerCA
	if _, _, err := nilCA.IssueServerBundle("127.0.0.1"); err == nil {
		t.Errorf("nil RunnerCA.IssueServerBundle succeeded, want error")
	}
}

func TestRunnerCA_MTLSHandshake(t *testing.T) {
	ca, err := NewRunnerCA()
	if err != nil {
		t.Fatalf("NewRunnerCA: %v", err)
	}

	bundleJSON, clientTLS, err := ca.IssueServerBundle("127.0.0.1")
	if err != nil {
		t.Fatalf("IssueServerBundle: %v", err)
	}
	srv := newMTLSServer(t, bundleJSON)

	// Valid mTLS client succeeds with TLS 1.3.
	client := &http.Client{
		Transport: &http.Transport{TLSClientConfig: clientTLS},
	}
	resp, err := client.Get(srv.URL)
	if err != nil {
		t.Fatalf("mTLS GET failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if resp.TLS == nil || resp.TLS.Version != tls.VersionTLS13 {
		t.Fatalf("expected TLS 1.3 connection, got %+v", resp.TLS)
	}

	// Missing client certificate is rejected.
	noCertTLS := &tls.Config{
		MinVersion: tls.VersionTLS13,
		RootCAs:    ca.caPool,
		ServerName: "127.0.0.1",
	}
	noCertClient := &http.Client{
		Transport: &http.Transport{TLSClientConfig: noCertTLS},
	}
	if r, err := noCertClient.Get(srv.URL); err == nil {
		_ = r.Body.Close()
		t.Fatalf("expected rejection for missing client cert")
	}

	// Client certificate signed by a different CA is rejected.
	otherCA, err := NewRunnerCA()
	if err != nil {
		t.Fatalf("NewRunnerCA (other): %v", err)
	}
	untrustedTLS := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{otherCA.clientCert},
		RootCAs:      ca.caPool,
		ServerName:   "127.0.0.1",
	}
	untrustedClient := &http.Client{
		Transport: &http.Transport{TLSClientConfig: untrustedTLS},
	}
	if r, err := untrustedClient.Get(srv.URL); err == nil {
		_ = r.Body.Close()
		t.Fatalf("expected rejection for untrusted client cert")
	}
}

func TestRunnerCA_ConcurrentIssueServerBundle(t *testing.T) {
	ca, err := NewRunnerCA()
	if err != nil {
		t.Fatalf("NewRunnerCA: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ip := net.IPv4(10, 244, 0, byte(idx+1)).String()
			if _, _, err := ca.IssueServerBundle(ip); err != nil {
				t.Errorf("IssueServerBundle(%s): %v", ip, err)
			}
		}(i)
	}
	wg.Wait()
}
