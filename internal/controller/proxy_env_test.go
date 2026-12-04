package controller

import (
	"net/url"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
)

func TestProxyEnvVarsCapsTokenExpiryAtSevenDays(t *testing.T) {
	const httpsProxyEnv = "HTTPS_PROXY"
	secret := []byte("0123456789abcdef0123456789abcdef")
	reconciler := &SandboxReconciler{
		HMACSecret: secret,
	}

	maxDur := sandboxesv1alpha1.MaxActiveDeadlineSeconds
	sbx := &sandboxesv1alpha1.Sandbox{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "sb-max-ttl",
			Namespace: "default",
		},
		Spec: sandboxesv1alpha1.SandboxSpec{
			MaxDurationSeconds: &maxDur,
			Network: sandboxesv1alpha1.NetworkSpec{
				AllowInternetWeb: ptrBool(true),
				AllowedDomains:   []string{"github.com"},
			},
		},
	}

	before := time.Now()
	envs := reconciler.proxyEnvVars(sbx)
	after := time.Now()

	var proxyVal string
	for _, env := range envs {
		if env.Name == httpsProxyEnv {
			proxyVal = env.Value
			break
		}
	}
	if proxyVal == "" {
		t.Fatalf("expected %s env var, got %+v", httpsProxyEnv, envs)
	}

	parsed, err := url.Parse(proxyVal)
	if err != nil {
		t.Fatalf("failed to parse proxy URL %q: %v", proxyVal, err)
	}
	token, ok := parsed.User.Password()
	if !ok || token == "" {
		t.Fatalf("expected password token in proxy URL %q", proxyVal)
	}

	claims, err := egressgateway.VerifyToken(token, secret)
	if err != nil {
		t.Fatalf("VerifyToken() error = %v", err)
	}

	maxAllowed := after.Add(7*24*time.Hour).Unix() + 1
	minExpected := before.Add(7*24*time.Hour).Unix() - 1
	if claims.Exp > maxAllowed || claims.Exp < minExpected {
		t.Fatalf("claims.Exp = %d, want in [%d, %d]", claims.Exp, minExpected, maxAllowed)
	}

	// Verify shorter MaxDurationSeconds uses duration + 1h rather than 7d.
	shortDur := int64(600)
	sbx.Spec.MaxDurationSeconds = &shortDur
	beforeShort := time.Now()
	shortEnvs := reconciler.proxyEnvVars(sbx)
	afterShort := time.Now()

	var shortProxyVal string
	for _, env := range shortEnvs {
		if env.Name == httpsProxyEnv {
			shortProxyVal = env.Value
			break
		}
	}
	shortParsed, err := url.Parse(shortProxyVal)
	if err != nil {
		t.Fatalf("failed to parse short proxy URL %q: %v", shortProxyVal, err)
	}
	shortToken, _ := shortParsed.User.Password()
	shortClaims, err := egressgateway.VerifyToken(shortToken, secret)
	if err != nil {
		t.Fatalf("VerifyToken() short error = %v", err)
	}
	if shortClaims.Exp < beforeShort.Add(600*time.Second+time.Hour).Unix()-1 ||
		shortClaims.Exp > afterShort.Add(600*time.Second+time.Hour).Unix()+1 {
		t.Fatalf("short claims.Exp = %d, expected ~1h10m from now", shortClaims.Exp)
	}
}
