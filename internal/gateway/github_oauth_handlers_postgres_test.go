package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
)

type testGitHubIdentityProvider struct {
	subject, login, email string
}

const testOAuthRemoteAddress = "192.0.2.14:41000"

func (p testGitHubIdentityProvider) ExchangeCode(_ context.Context, code, callback, verifier string) (GitHubAccount, error) {
	if code != "github-one-time-code" || callback != "https://api.example.test/api/v1/auth/github/callback" || verifier == "" {
		return GitHubAccount{}, fmt.Errorf("unexpected GitHub code exchange inputs")
	}
	email := p.email
	if email == "" {
		email = fmt.Sprintf("gh-%s@example.com", p.subject)
	}
	return GitHubAccount{Subject: p.subject, Login: p.login, Email: email, EmailVerified: true}, nil
}

//nolint:gocyclo // Exercise the full persisted OAuth, provisioning, and session lifecycle in one scenario.
func TestGitHubOAuthCompletesSignupAndIssuesSessionAfterProvisioningPostgres(t *testing.T) {
	dsn := os.Getenv("BUDDY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BUDDY_TEST_POSTGRES_DSN is required for PostgreSQL integration tests")
	}
	db, err := store.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	lock, err := db.Pool.Acquire(t.Context())
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err := lock.Exec(t.Context(), `SELECT pg_advisory_lock(901225771)`); err != nil {
		lock.Release()
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	t.Cleanup(func() {
		_, _ = lock.Exec(context.Background(), `SELECT pg_advisory_unlock(901225771)`)
		lock.Release()
	})

	identityStore := identity.NewStore(db.Pool)
	provisioner := provisioning.NewStore(db.Pool)
	keysPath := filepath.Join(t.TempDir(), "keys.json")
	key := make([]byte, 32)
	for index := range key {
		key[index] = byte(index + 1)
	}
	keyData, err := json.Marshal(map[string]string{"1": base64.StdEncoding.EncodeToString(key)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keysPath, keyData, 0o600); err != nil {
		t.Fatal(err)
	}
	keySet, err := credentials.LoadKeySet(keysPath, 1)
	if err != nil {
		t.Fatal(err)
	}
	subject := fmt.Sprintf("%d", time.Now().UnixNano())
	oauthTransactionID := ""
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = db.Pool.Exec(ctx, `DELETE FROM login_attempts WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE subject=$1)`, subject)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM browser_handoffs WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE subject=$1)`, subject)
		if oauthTransactionID != "" {
			_, _ = db.Pool.Exec(ctx, `DELETE FROM github_oauth_transactions WHERE id=$1`, oauthTransactionID)
		}
		_, _ = db.Pool.Exec(ctx, `DELETE FROM external_identities WHERE issuer=$1 AND subject=$2`, githubOAuthIssuer, subject)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM provisioning_idempotency WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE subject=$1)`, subject)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM personal_tenant_slots WHERE operation_id IN (SELECT id FROM personal_tenant_operations WHERE subject=$1)`, subject)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM audit_events WHERE target IN (SELECT id FROM personal_tenant_operations WHERE subject=$1)`, subject)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM users WHERE id IN (SELECT user_id FROM personal_tenant_operations WHERE subject=$1)`, subject)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM namespace_registry WHERE name IN (SELECT namespace FROM personal_tenant_operations WHERE subject=$1)`, subject)
		_, _ = db.Pool.Exec(ctx, `DELETE FROM personal_tenant_operations WHERE subject=$1`, subject)
		_, _ = db.Pool.Exec(ctx, `UPDATE personal_tenant_capacity SET enabled=false,tenant_limit=0,concurrent_limit=0 WHERE id=true`)
	})
	state := "state_" + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("github-state-%d", time.Now().UnixNano())))
	uiVerifier := "ui-verifier-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ_abcdefghijklmnopqrstuvwxyz"
	uiVerifierHash := sha256.Sum256([]byte(uiVerifier))
	uiChallenge := base64.RawURLEncoding.EncodeToString(uiVerifierHash[:])
	provider := testGitHubIdentityProvider{subject: subject, login: "octocat"}
	tenantPolicy := provisioning.TenantPolicy{
		ResourceQuota:   map[string]string{"pods": "10", "requests.cpu": "4", "requests.memory": "8Gi", "limits.cpu": "8", "limits.memory": "16Gi", "persistentvolumeclaims": "5", "requests.storage": "50Gi"},
		DefaultRequests: map[string]string{"cpu": "100m", "memory": "256Mi"},
		DefaultLimits:   map[string]string{"cpu": "1", "memory": "1Gi"},
	}
	admission := provisioning.AdmissionConfig{Enabled: true, TenantLimit: 10, ConcurrentLimit: 2, PolicyVersion: "test-v1", Policy: tenantPolicy}
	handlers, err := NewGitHubOAuthHandlers(provisioner, identityStore, keySet, provider,
		admission,
		"github-client", "https://api.example.test/api/v1/auth/github/callback", "https://ui.example.test/auth/callback",
		NewDatabaseTokenAuthenticator(identityStore), nil)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(Config{
		Auth: NewDatabaseTokenAuthenticator(identityStore), IdentityStore: identityStore,
		UserProvisioner: provisioner, PersonalTenantAdmission: admission,
		GitHubOAuthHandlers: handlers, TaskStore: newMemTaskStore(),
	})

	startBody, _ := json.Marshal(map[string]string{"intent": "login", "state": state, "handoffChallenge": uiChallenge})
	startRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/github/transactions", bytesReader(startBody))
	startRequest.RemoteAddr = testOAuthRemoteAddress
	startResponse := httptest.NewRecorder()
	server.router.ServeHTTP(startResponse, startRequest)
	if startResponse.Code != http.StatusCreated {
		t.Fatalf("OAuth start status=%d body=%s", startResponse.Code, startResponse.Body.String())
	}
	var startResult struct {
		TransactionID    string `json:"transactionId"`
		AuthorizationURL string `json:"authorizationUrl"`
	}
	if err := json.Unmarshal(startResponse.Body.Bytes(), &startResult); err != nil {
		t.Fatal(err)
	}
	oauthTransactionID = startResult.TransactionID
	authorizationURL, err := url.Parse(startResult.AuthorizationURL)
	if err != nil {
		t.Fatal(err)
	}
	query := authorizationURL.Query()
	if authorizationURL.Host != "github.com" || authorizationURL.Path != "/login/oauth/authorize" || query.Get("state") != state || query.Get("scope") != "user:email" || query.Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected GitHub authorization URL: %s", authorizationURL.Redacted())
	}

	callbackRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/github/callback?code=github-one-time-code&state="+url.QueryEscape(state), nil)
	callbackRequest.RemoteAddr = testOAuthRemoteAddress
	callbackResponse := httptest.NewRecorder()
	server.router.ServeHTTP(callbackResponse, callbackRequest)
	if callbackResponse.Code != http.StatusSeeOther {
		t.Fatalf("OAuth callback status=%d body=%s", callbackResponse.Code, callbackResponse.Body.String())
	}
	location, err := url.Parse(callbackResponse.Header().Get("Location"))
	if err != nil || location.Host != "ui.example.test" || location.Query().Get("state") != state || location.Query().Get("handoff_code") == "" {
		t.Fatalf("unexpected UI redirect: %v", err)
	}
	handoffBody, _ := json.Marshal(map[string]string{"code": location.Query().Get("handoff_code"), "verifier": uiVerifier})
	handoffRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/handoffs/exchange", bytesReader(handoffBody))
	handoffRequest.RemoteAddr = testOAuthRemoteAddress
	handoffResponse := httptest.NewRecorder()
	server.router.ServeHTTP(handoffResponse, handoffRequest)
	if handoffResponse.Code != http.StatusAccepted {
		t.Fatalf("handoff status=%d body=%s", handoffResponse.Code, handoffResponse.Body.String())
	}
	var attempt struct {
		Status       string `json:"status"`
		AttemptID    string `json:"attemptId"`
		AttemptToken string `json:"attemptToken"`
	}
	if err := json.Unmarshal(handoffResponse.Body.Bytes(), &attempt); err != nil {
		t.Fatal(err)
	}
	if attempt.Status != "provisioning" || attempt.AttemptID == "" || attempt.AttemptToken == "" {
		t.Fatalf("incomplete provisioning response: %+v", attempt)
	}

	claim, err := provisioner.Claim(t.Context(), "test-worker")
	if err != nil || claim == nil {
		t.Fatalf("provisioning claim=%+v err=%v", claim, err)
	}
	expiry := time.Now().Add(time.Minute)
	claim.TenantUID = "tenant-uid"
	claim.NamespaceUID = "namespace-uid"
	claim.VerifiedUntil = &expiry
	if _, err := db.Pool.Exec(t.Context(), "UPDATE personal_tenant_operations SET tenant_uid=$1 WHERE id=$2", claim.TenantUID, claim.ID); err != nil {
		t.Fatal(err)
	}
	operation, err := provisioner.Complete(t.Context(), *claim)
	if err != nil {
		t.Fatal(err)
	}
	statusRequest := httptest.NewRequest(http.MethodGet, "/api/v1/auth/login-attempts/"+attempt.AttemptID, nil)
	statusRequest.Header.Set("Authorization", "Bearer "+attempt.AttemptToken)
	statusRequest.RemoteAddr = testOAuthRemoteAddress
	statusResponse := httptest.NewRecorder()
	server.router.ServeHTTP(statusResponse, statusRequest)
	if statusResponse.Code != http.StatusOK || !strings.Contains(statusResponse.Body.String(), `"status":"ready"`) {
		t.Fatalf("login attempt status=%d body=%s", statusResponse.Code, statusResponse.Body.String())
	}
	completeRequest := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login-attempts/"+attempt.AttemptID+"/complete", nil)
	completeRequest.Header.Set("Authorization", "Bearer "+attempt.AttemptToken)
	completeRequest.RemoteAddr = testOAuthRemoteAddress
	completeResponse := httptest.NewRecorder()
	server.router.ServeHTTP(completeResponse, completeRequest)
	if completeResponse.Code != http.StatusOK {
		t.Fatalf("login completion status=%d body=%s", completeResponse.Code, completeResponse.Body.String())
	}
	var session struct {
		Status string `json:"status"`
		Token  string `json:"token"`
	}
	if err := json.Unmarshal(completeResponse.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	principal, err := identityStore.Authenticate(t.Context(), session.Token)
	if err != nil || session.Status != "authenticated" || principal.Namespace != operation.Namespace || principal.TokenKind != identity.TokenKindSession {
		t.Fatalf("new GitHub session principal=%+v status=%q err=%v", principal, session.Status, err)
	}
	if second := httptest.NewRecorder(); func() int {
		replay := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login-attempts/"+attempt.AttemptID+"/complete", nil)
		replay.Header.Set("Authorization", "Bearer "+attempt.AttemptToken)
		replay.RemoteAddr = testOAuthRemoteAddress
		server.router.ServeHTTP(second, replay)
		return second.Code
	}() != http.StatusConflict {
		t.Fatalf("replayed login completion status=%d", second.Code)
	}

}

func bytesReader(data []byte) *bytes.Reader { return bytes.NewReader(data) }
