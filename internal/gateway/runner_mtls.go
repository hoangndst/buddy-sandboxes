package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"time"
)

const (
	runnerCACommonName     = "buddy-runner-internal-ca"
	runnerClientCommonName = "buddy-api"
	runnerCAValidity       = 365 * 24 * time.Hour
	runnerClientValidity   = 365 * 24 * time.Hour
	runnerServerValidity   = 24 * time.Hour
	runnerNotBeforeSkew    = 5 * time.Minute
)

// RunnerMTLSBundle holds the PEM-encoded server credentials and CA certificate
// delivered to buddy-runner over stdin to its local control socket.
type RunnerMTLSBundle struct {
	ServerCertPEM string `json:"serverCertPEM"`
	ServerKeyPEM  string `json:"serverKeyPEM"`
	CACertPEM     string `json:"caCertPEM"`
}

// RunnerCA is an in-memory ECDSA P-256 certificate authority for mutual TLS
// between buddy-api and buddy-runner on the internal control channel.
// It is safe for concurrent use after construction.
type RunnerCA struct {
	caCert     *x509.Certificate
	caKey      *ecdsa.PrivateKey
	caCertPEM  []byte
	caPool     *x509.CertPool
	clientCert tls.Certificate
}

// NewRunnerCA creates an ephemeral ECDSA P-256 CA and a signed client
// certificate for buddy-api.
func NewRunnerCA() (*RunnerCA, error) {
	now := time.Now().UTC()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate runner CA key: %w", err)
	}
	caSerial, err := randomSerialNumber()
	if err != nil {
		return nil, fmt.Errorf("generate runner CA serial: %w", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: caSerial,
		Subject: pkix.Name{
			CommonName: runnerCACommonName,
		},
		NotBefore:             now.Add(-runnerNotBeforeSkew),
		NotAfter:              now.Add(runnerCAValidity),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("create runner CA cert: %w", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, fmt.Errorf("parse runner CA cert: %w", err)
	}
	caCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	caPool := x509.NewCertPool()
	caPool.AddCert(caCert)

	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate runner client key: %w", err)
	}
	clientSerial, err := randomSerialNumber()
	if err != nil {
		return nil, fmt.Errorf("generate runner client serial: %w", err)
	}
	clientTmpl := &x509.Certificate{
		SerialNumber: clientSerial,
		Subject: pkix.Name{
			CommonName: runnerClientCommonName,
		},
		NotBefore:             now.Add(-runnerNotBeforeSkew),
		NotAfter:              now.Add(runnerClientValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTmpl, caCert, &clientKey.PublicKey, caKey)
	if err != nil {
		return nil, fmt.Errorf("create runner client cert: %w", err)
	}
	clientCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: clientDER})
	clientKeyPEM, err := marshalECPrivateKeyPEM(clientKey)
	if err != nil {
		return nil, fmt.Errorf("marshal runner client key: %w", err)
	}
	clientCert, err := tls.X509KeyPair(clientCertPEM, clientKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("load runner client key pair: %w", err)
	}

	return &RunnerCA{
		caCert:     caCert,
		caKey:      caKey,
		caCertPEM:  caCertPEM,
		caPool:     caPool,
		clientCert: clientCert,
	}, nil
}

// IssueServerBundle mints a short-lived (24h) ECDSA P-256 server certificate
// scoped to podIP. It returns the JSON-encoded RunnerMTLSBundle for the runner
// and a client TLS 1.3 config for buddy-api.
func (ca *RunnerCA) IssueServerBundle(podIP string) (bundleJSON []byte, tlsCfg *tls.Config, err error) {
	if ca == nil || ca.caCert == nil || ca.caKey == nil || ca.caPool == nil {
		return nil, nil, errors.New("runner CA is not initialized")
	}

	ip := net.ParseIP(strings.TrimSpace(podIP))
	if ip == nil {
		return nil, nil, fmt.Errorf("invalid pod IP %q", podIP)
	}

	now := time.Now().UTC()
	serverKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate runner server key: %w", err)
	}
	serverSerial, err := randomSerialNumber()
	if err != nil {
		return nil, nil, fmt.Errorf("generate runner server serial: %w", err)
	}
	serverTmpl := &x509.Certificate{
		SerialNumber: serverSerial,
		Subject: pkix.Name{
			CommonName: ip.String(),
		},
		IPAddresses:           []net.IP{ip},
		NotBefore:             now.Add(-runnerNotBeforeSkew),
		NotAfter:              now.Add(runnerServerValidity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	serverDER, err := x509.CreateCertificate(rand.Reader, serverTmpl, ca.caCert, &serverKey.PublicKey, ca.caKey)
	if err != nil {
		return nil, nil, fmt.Errorf("create runner server cert: %w", err)
	}
	serverCertPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: serverDER})
	serverKeyPEM, err := marshalECPrivateKeyPEM(serverKey)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal runner server key: %w", err)
	}

	bundle := RunnerMTLSBundle{
		ServerCertPEM: string(serverCertPEM),
		ServerKeyPEM:  string(serverKeyPEM),
		CACertPEM:     string(ca.caCertPEM),
	}
	bundleJSON, err = json.Marshal(bundle)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal runner mTLS bundle: %w", err)
	}

	tlsCfg = &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{ca.clientCert},
		RootCAs:      ca.caPool,
		ServerName:   ip.String(),
	}
	return bundleJSON, tlsCfg, nil
}

func randomSerialNumber() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	return rand.Int(rand.Reader, limit)
}

func marshalECPrivateKeyPEM(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), nil
}
