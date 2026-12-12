package sbx

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRunDeviceLoginPollsUntilCredentialIsApproved(t *testing.T) {
	polls := 0
	expires := time.Now().Add(10 * time.Minute).UTC()
	tokenExpires := time.Now().Add(90 * 24 * time.Hour).UTC()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/device/authorizations":
			_, _ = fmt.Fprintf(w,
				`{"deviceCode":"secret-device-code","userCode":"ABCD-EFGH-JKLM",`+
					`"verificationUri":"https://buddy.example/device?user_code=ABCD-EFGH-JKLM","expiresAt":%q,"interval":1}`,
				expires.Format(time.RFC3339))
		case "/api/v1/auth/device/token":
			polls++
			if polls == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			if polls == 2 {
				_, _ = w.Write([]byte(`{"status":"pending","interval":1}`))
				return
			}
			payload := fmt.Sprintf(`{"status":"approved","token":"cli-secret","tokenExpiresAt":%q}`,
				tokenExpires.Format(time.RFC3339))
			_, _ = w.Write([]byte(payload))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	var output strings.Builder
	token, expiry, err := runDeviceLogin(context.Background(), server.URL, "workstation", &output)
	if err != nil {
		t.Fatal(err)
	}
	if token != "cli-secret" || expiry.Unix() != tokenExpires.Unix() {
		t.Fatalf("credential=%q expiry=%s", token, expiry)
	}
	printedCode := strings.Contains(output.String(), "ABCD-EFGH-JKLM")
	printedURL := strings.Contains(output.String(), "https://buddy.example/device?user_code=")
	if polls != 3 || !printedCode || !printedURL {
		t.Fatalf("unexpected device login output/polls: %q, %d", output.String(), polls)
	}
}

func TestValidateDeviceVerificationURI(t *testing.T) {
	for _, raw := range []string{
		"http://buddy.example/device?user_code=ABCD-EFGH-JKLM",
		"https://buddy.example/device?user_code=OTHER-CODE-1234",
		"https://buddy.example/device?user_code=ABCD-EFGH-JKLM&redirect=https://evil.example",
		"https://user@buddy.example/device?user_code=ABCD-EFGH-JKLM",
		"https://buddy.example/device?user_code=ABCD-EFGH-JKLM#fragment",
	} {
		if _, err := validateDeviceVerificationURI(raw, "ABCD-EFGH-JKLM"); err == nil {
			t.Errorf("accepted invalid verification URL %q", raw)
		}
	}
	for _, raw := range []string{
		"https://buddy.example/device?user_code=ABCD-EFGH-JKLM",
		"http://localhost:3000/device?user_code=ABCD-EFGH-JKLM",
	} {
		if _, err := validateDeviceVerificationURI(raw, "ABCD-EFGH-JKLM"); err != nil {
			t.Errorf("rejected valid verification URL %q: %v", raw, err)
		}
	}
}

func TestDevicePollIntervalIsBounded(t *testing.T) {
	if got := devicePollInterval(0); got != minimumDevicePollInterval {
		t.Fatalf("nonpositive interval=%s", got)
	}
	if got := devicePollInterval(int(^uint(0) >> 1)); got != maximumDevicePollInterval {
		t.Fatalf("large interval=%s", got)
	}
}

func TestRunDeviceLoginRejectsInsecureRemoteEndpoint(t *testing.T) {
	_, _, err := runDeviceLogin(context.Background(), "http://gateway.example.com", "workstation", &strings.Builder{})
	if err == nil || !strings.Contains(err.Error(), "invalid gateway endpoint") {
		t.Fatalf("insecure remote endpoint error=%v", err)
	}
}
