package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

type deviceAuthorizationStoreStub struct {
	grant    identity.DeviceAuthorization
	result   identity.DevicePollResult
	label    string
	created  time.Time
	expires  time.Time
	approved string
	denied   string
}

func (s *deviceAuthorizationStoreStub) CreateDeviceAuthorization(_ context.Context, label string) (identity.DeviceAuthorization, error) {
	s.label = label
	return s.grant, nil
}
func (s *deviceAuthorizationStoreStub) AllowDeviceAuthorizationRequest(context.Context, string) (bool, error) {
	return true, nil
}
func (s *deviceAuthorizationStoreStub) InspectDeviceAuthorization(context.Context, string) (string, time.Time, time.Time, error) {
	return s.label, s.created, s.expires, nil
}
func (s *deviceAuthorizationStoreStub) ApproveDeviceAuthorization(_ context.Context, code, userID string) error {
	s.approved = code + ":" + userID
	return nil
}
func (s *deviceAuthorizationStoreStub) DenyDeviceAuthorization(_ context.Context, code string) error {
	s.denied = code
	return nil
}
func (s *deviceAuthorizationStoreStub) PollDeviceAuthorization(context.Context, string) (identity.DevicePollResult, error) {
	return s.result, nil
}

func TestDeviceAuthorizationIssuePollAndSessionApproval(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	issued := &identity.IssuedToken{Value: "cli-bearer-once", ExpiresAt: now.Add(identity.CLITokenLifetime)}
	store := &deviceAuthorizationStoreStub{
		grant:  identity.DeviceAuthorization{ID: "device-1", DeviceCode: "device-secret", UserCode: "ABCD-EFGH-JKLM", ExpiresAt: now.Add(10 * time.Minute), Interval: 5 * time.Second},
		result: identity.DevicePollResult{Status: "approved", Token: issued, ExpiresAt: issued.ExpiresAt},
		label:  "workstation", created: now, expires: now.Add(10 * time.Minute),
	}
	handlers := NewDeviceAuthHandlers(store, "https://buddy.example/device", nil)

	create := httptest.NewRequest(http.MethodPost, "/api/v1/auth/device/authorizations", strings.NewReader(`{"clientLabel":"workstation"}`))
	created := httptest.NewRecorder()
	handlers.Create(created, create)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), "device-secret") || !strings.Contains(created.Body.String(), "user_code=ABCD-EFGH-JKLM") {
		t.Fatalf("device authorization response status=%d body=%s", created.Code, created.Body.String())
	}

	apiApprove := httptest.NewRequest(http.MethodPost, "/api/v1/auth/device/authorizations/approve", strings.NewReader(`{"userCode":"ABCD-EFGH-JKLM"}`))
	apiApprove = apiApprove.WithContext(WithPrincipal(apiApprove.Context(), identity.Principal{ID: "user-1", TokenKind: identity.TokenKindAPI}))
	apiResponse := httptest.NewRecorder()
	handlers.Approve(apiResponse, apiApprove)
	if apiResponse.Code != http.StatusForbidden {
		t.Fatalf("API token approval status=%d, want 403", apiResponse.Code)
	}

	approve := httptest.NewRequest(http.MethodPost, "/api/v1/auth/device/authorizations/approve", strings.NewReader(`{"userCode":"ABCD-EFGH-JKLM"}`))
	approve = approve.WithContext(WithPrincipal(approve.Context(), identity.Principal{ID: "user-1", TokenKind: identity.TokenKindSession}))
	approved := httptest.NewRecorder()
	handlers.Approve(approved, approve)
	if approved.Code != http.StatusNoContent || store.approved != "ABCD-EFGH-JKLM:user-1" {
		t.Fatalf("session approval status=%d store=%q", approved.Code, store.approved)
	}

	poll := httptest.NewRequest(http.MethodPost, "/api/v1/auth/device/token", strings.NewReader(`{"deviceCode":"device-secret"}`))
	pollResult := httptest.NewRecorder()
	handlers.Poll(pollResult, poll)
	var response map[string]any
	if err := json.Unmarshal(pollResult.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if pollResult.Code != http.StatusOK || response["token"] != issued.Value || response["status"] != "approved" {
		t.Fatalf("device poll status=%d response=%v", pollResult.Code, response)
	}
}

func TestDeviceAuthorizationInspectionDoesNotReturnDeviceSecret(t *testing.T) {
	store := &deviceAuthorizationStoreStub{label: "unverified workstation", created: time.Now().UTC(), expires: time.Now().Add(time.Minute)}
	handlers := NewDeviceAuthHandlers(store, "https://buddy.example/device", nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/device/authorizations/inspect", strings.NewReader(`{"userCode":"ABCD-EFGH-JKLM"}`))
	req = req.WithContext(WithPrincipal(req.Context(), identity.Principal{ID: "user-1", TokenKind: identity.TokenKindSession}))
	resp := httptest.NewRecorder()
	handlers.Inspect(resp, req)
	if resp.Code != http.StatusOK || strings.Contains(resp.Body.String(), "device-secret") || strings.Contains(resp.Body.String(), "deviceCode") {
		t.Fatalf("inspection response status=%d body=%s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), `"clientLabelVerified":false`) || !strings.Contains(resp.Body.String(), `"credentialKind":"cli"`) {
		t.Fatalf("inspection omitted consent details: %s", resp.Body.String())
	}
}

func TestDeviceAuthorizationRejectsInsecureRemoteVerificationURL(t *testing.T) {
	store := &deviceAuthorizationStoreStub{grant: identity.DeviceAuthorization{DeviceCode: "secret", UserCode: "ABCD-EFGH-JKLM"}}
	handlers := NewDeviceAuthHandlers(store, "http://buddy.example/device", nil)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/device/authorizations", strings.NewReader(`{"clientLabel":"workstation"}`))
	resp := httptest.NewRecorder()
	handlers.Create(resp, req)
	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("insecure verification URL status=%d, want 503", resp.Code)
	}
}

func TestDeviceRequestSourceTrustsOnlyConfiguredProxyChain(t *testing.T) {
	trusted := parseTrustedProxyCIDRs([]string{"10.0.0.0/8"})
	if got := deviceRequestSource("10.0.0.5", "198.51.100.7, 10.1.0.4", trusted); got != "198.51.100.7" {
		t.Fatalf("trusted proxy source=%q, want client IP", got)
	}
	if got := deviceRequestSource("203.0.113.9", "198.51.100.7", trusted); got != "203.0.113.9" {
		t.Fatalf("untrusted peer source=%q, want remote address", got)
	}
}
