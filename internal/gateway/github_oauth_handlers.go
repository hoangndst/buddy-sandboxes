package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/identity"
	"github.com/hoangndst/buddy-sandboxes/internal/provisioning"
	"github.com/jackc/pgx/v5"
)

const (
	githubOAuthIssuer       = "https://github.com"
	githubOAuthLifetime     = 10 * time.Minute
	githubHandoffLifetime   = 2 * time.Minute
	githubLoginAttemptLimit = 10 * time.Minute
	provisioningPending     = "pending"
)

type githubOAuthTransactionStore interface {
	AllowGitHubOAuthRequest(context.Context, string) (bool, error)
	CreateOAuthTransaction(context.Context, provisioning.OAuthTransaction, string) error
	ConsumeOAuthTransaction(context.Context, string) (provisioning.OAuthTransaction, error)
	GetExternalIdentity(context.Context, string, string) (provisioning.ExternalIdentity, error)
	LinkExternalIdentity(context.Context, string, string, string, string) error
	Reserve(context.Context, provisioning.ReservationRequest, provisioning.AdmissionConfig) (provisioning.Operation, bool, error)
	CreateBrowserHandoff(context.Context, provisioning.BrowserHandoff, string) error
	ConsumeBrowserHandoff(context.Context, string, string) (provisioning.BrowserHandoff, error)
	CreateLoginAttempt(context.Context, string, string, string, time.Time) error
	GetLoginAttempt(context.Context, string, string) (provisioning.LoginAttempt, error)
	GetOperation(context.Context, string) (provisioning.Operation, error)
}

type githubLoginCompleter interface {
	CompleteGitHubLoginAttempt(context.Context, string, string) (identity.IssuedToken, time.Time, error)
}

type githubIdentityProvider interface {
	ExchangeCode(context.Context, string, string, string) (GitHubAccount, error)
}

type uiCallbackMatcher struct {
	exact       string
	scheme      string
	port        string
	path        string
	labels      []string
	labelPrefix string
	labelSuffix string
}

type GitHubOAuthHandlers struct {
	store              githubOAuthTransactionStore
	identities         IdentityDataStore
	keys               *credentials.KeySet
	provider           githubIdentityProvider
	admission          provisioning.AdmissionConfig
	clientID           string
	apiCallbackURL     string
	uiCallbackURL      *url.URL
	uiCallbackMatchers []uiCallbackMatcher
	verifier           PrincipalAuthenticator
	loginCompleter     githubLoginCompleter
	trustedProxies     []*net.IPNet
}

func NewGitHubOAuthHandlers(store githubOAuthTransactionStore, identities IdentityDataStore, keys *credentials.KeySet, provider githubIdentityProvider, admission provisioning.AdmissionConfig, clientID, apiCallbackURL, uiCallbackURL string, auth Authenticator, trustedProxyCIDRs []string) (*GitHubOAuthHandlers, error) {
	if store == nil || identities == nil || keys == nil || provider == nil || clientID == "" {
		return nil, errors.New("GitHub sign-in dependencies are incomplete")
	}
	apiURL, err := validOAuthCallback(apiCallbackURL)
	if err != nil {
		return nil, fmt.Errorf("invalid GitHub API callback URL: %w", err)
	}
	uiURL, err := validOAuthCallback(uiCallbackURL)
	if err != nil {
		return nil, fmt.Errorf("invalid GitHub UI callback URL: %w", err)
	}
	principalVerifier, _ := auth.(PrincipalAuthenticator)
	loginCompleter, _ := identities.(githubLoginCompleter)
	if loginCompleter == nil {
		return nil, errors.New("GitHub login completion store is unavailable")
	}
	return &GitHubOAuthHandlers{store: store, identities: identities, keys: keys, provider: provider, admission: admission, clientID: clientID, apiCallbackURL: apiURL.String(), uiCallbackURL: uiURL, verifier: principalVerifier, loginCompleter: loginCompleter, trustedProxies: parseTrustedProxyCIDRs(trustedProxyCIDRs)}, nil
}

func validOAuthCallback(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || (u.Scheme != httpsScheme && !(u.Scheme == httpScheme && isLoopbackVerificationHost(u.Hostname()))) {
		return nil, errors.New("callback must be an HTTPS URL, or loopback HTTP for development")
	}
	return u, nil
}

// ParseUICallbackAllowlist parses and validates comma-separated UI callback URL
// patterns. Wildcard '*' is allowed at most once in the leftmost DNS label of
// an HTTPS URL with a non-empty literal prefix or suffix.
func ParseUICallbackAllowlist(patterns []string) ([]uiCallbackMatcher, error) {
	matchers := make([]uiCallbackMatcher, 0, len(patterns))
	for _, raw := range patterns {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if !strings.Contains(trimmed, "*") {
			u, err := validOAuthCallback(trimmed)
			if err != nil {
				return nil, fmt.Errorf("invalid UI callback allowlist entry %q: %w", trimmed, err)
			}
			matchers = append(matchers, uiCallbackMatcher{exact: u.String()})
			continue
		}
		u, err := url.Parse(trimmed)
		if err != nil || u == nil || u.Scheme != httpsScheme || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("wildcard UI callback allowlist entry %q must be an HTTPS URL without userinfo, query, or fragment", trimmed)
		}
		host := strings.ToLower(u.Hostname())
		if strings.Count(u.Host, "*") != 1 || strings.Count(host, "*") != 1 {
			return nil, fmt.Errorf("wildcard UI callback allowlist entry %q must contain exactly one '*' in the hostname", trimmed)
		}
		labels := strings.Split(host, ".")
		if len(labels) < 3 || !strings.Contains(labels[0], "*") {
			return nil, fmt.Errorf("wildcard UI callback allowlist entry %q must scope '*' to the leftmost DNS label", trimmed)
		}
		prefix, suffix, ok := strings.Cut(labels[0], "*")
		if !ok || (len(prefix) < 3 && len(suffix) < 3) {
			return nil, fmt.Errorf("wildcard UI callback allowlist entry %q must include at least 3 literal characters around '*'", trimmed)
		}
		matchers = append(matchers, uiCallbackMatcher{
			scheme:      u.Scheme,
			port:        u.Port(),
			path:        u.Path,
			labels:      labels,
			labelPrefix: prefix,
			labelSuffix: suffix,
		})
	}
	return matchers, nil
}

// SetUICallbackAllowlist configures additional allowed UI callback URLs or scoped patterns.
func (h *GitHubOAuthHandlers) SetUICallbackAllowlist(patterns []string) error {
	matchers, err := ParseUICallbackAllowlist(patterns)
	if err != nil {
		return err
	}
	h.uiCallbackMatchers = matchers
	return nil
}

func (h *GitHubOAuthHandlers) resolveUICallback(requested string) (string, error) {
	trimmed := strings.TrimSpace(requested)
	if trimmed == "" {
		return h.uiCallbackURL.String(), nil
	}
	u, err := validOAuthCallback(trimmed)
	if err != nil {
		return "", err
	}
	if u.String() == h.uiCallbackURL.String() {
		return u.String(), nil
	}
	for _, m := range h.uiCallbackMatchers {
		if m.matches(u) {
			return u.String(), nil
		}
	}
	return "", errors.New("GitHub UI callback URL is not allowlisted")
}

func (m uiCallbackMatcher) matches(u *url.URL) bool {
	if m.exact != "" {
		return u.String() == m.exact
	}
	if u.Scheme != m.scheme || u.Port() != m.port || u.Path != m.path {
		return false
	}
	labels := strings.Split(strings.ToLower(u.Hostname()), ".")
	if len(labels) != len(m.labels) {
		return false
	}
	for i := 1; i < len(labels); i++ {
		if labels[i] != m.labels[i] {
			return false
		}
	}
	first := labels[0]
	return len(first) >= len(m.labelPrefix)+len(m.labelSuffix) &&
		strings.HasPrefix(first, m.labelPrefix) &&
		strings.HasSuffix(first, m.labelSuffix)
}

func (h *GitHubOAuthHandlers) Routes(r chi.Router, limiter *RateLimiter) {
	r.With(func(next http.Handler) http.Handler { return RateLimitMiddleware(limiter, next) }).Post("/api/v1/auth/github/transactions", h.Start)
	r.With(func(next http.Handler) http.Handler { return RateLimitMiddleware(limiter, next) }).Get("/api/v1/auth/github/callback", h.Callback)
	r.With(func(next http.Handler) http.Handler { return RateLimitMiddleware(limiter, next) }).Post("/api/v1/auth/handoffs/exchange", h.ExchangeHandoff)
	r.With(func(next http.Handler) http.Handler { return RateLimitMiddleware(limiter, next) }).Get("/api/v1/auth/login-attempts/{attemptID}", h.GetLoginAttempt)
	r.With(func(next http.Handler) http.Handler { return RateLimitMiddleware(limiter, next) }).Post("/api/v1/auth/login-attempts/{attemptID}/complete", h.CompleteLoginAttempt)
}

func (h *GitHubOAuthHandlers) Start(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	var req struct {
		Intent           string `json:"intent"`
		State            string `json:"state"`
		HandoffChallenge string `json:"handoffChallenge"`
		UICallback       string `json:"uiCallback"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	if (req.Intent != provisioning.OAuthIntentLogin && req.Intent != provisioning.OAuthIntentLink) || !validOAuthNonce(req.State) || !validPKCEChallenge(req.HandoffChallenge) {
		http.Error(w, "Invalid GitHub authorization request", http.StatusBadRequest)
		return
	}
	uiCallback, err := h.resolveUICallback(req.UICallback)
	if err != nil {
		http.Error(w, "Invalid GitHub UI callback URL", http.StatusBadRequest)
		return
	}
	linkUserID := ""
	if req.Intent == provisioning.OAuthIntentLink {
		if h.verifier == nil {
			http.Error(w, "Account linking is unavailable", http.StatusServiceUnavailable)
			return
		}
		principal, err := h.verifier.AuthenticatePrincipal(r)
		if err != nil || principal.TokenKind != identity.TokenKindSession {
			http.Error(w, "Buddy authentication required", http.StatusUnauthorized)
			return
		}
		linkUserID = principal.ID
	}
	verifier, err := randomOAuthSecret()
	if err != nil {
		http.Error(w, "Unable to start GitHub authorization", http.StatusInternalServerError)
		return
	}
	encryptedVerifier, keyVersion, err := h.keys.Encrypt([]byte(verifier))
	if err != nil {
		http.Error(w, "Unable to start GitHub authorization", http.StatusInternalServerError)
		return
	}
	transactionID, err := randomOAuthSecret()
	if err != nil {
		http.Error(w, "Unable to start GitHub authorization", http.StatusInternalServerError)
		return
	}
	expiresAt := time.Now().Add(githubOAuthLifetime)
	tx := provisioning.OAuthTransaction{
		ID: "oauth_" + transactionID[:20], PKCEVerifierCiphertext: encryptedVerifier, PKCEKeyVersion: keyVersion,
		HandoffChallenge: req.HandoffChallenge, Intent: req.Intent, LinkUserID: linkUserID,
		UICallback: uiCallback, ExpiresAt: expiresAt,
	}
	if err := h.store.CreateOAuthTransaction(r.Context(), tx, req.State); err != nil {
		http.Error(w, "Unable to start GitHub authorization", http.StatusServiceUnavailable)
		return
	}
	challenge := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id":             {h.clientID},
		"redirect_uri":          {h.apiCallbackURL},
		"state":                 {req.State},
		"scope":                 {"user:email"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	writeOAuthSecretJSON(w, http.StatusCreated, map[string]any{
		"transactionId": tx.ID, "authorizationUrl": "https://github.com/login/oauth/authorize?" + query.Encode(), "expiresAt": expiresAt,
	})
}

func (h *GitHubOAuthHandlers) Callback(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if !validOAuthNonce(state) {
		h.redirectOAuthResult(w, r, "authorization_failed", state, "")
		return
	}
	tx, err := h.store.ConsumeOAuthTransaction(r.Context(), state)
	if err != nil {
		if h.uiCallbackURL != nil {
			h.redirectOAuthResult(w, r, "authorization_failed", state, "")
			return
		}
		if errors.Is(err, provisioning.ErrOAuthTransaction) {
			http.Error(w, "GitHub authorization transaction is invalid or expired", http.StatusBadRequest)
		} else {
			http.Error(w, "GitHub sign-in is temporarily unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	if code == "" || len(code) > 4096 || r.URL.Query().Get("error") != "" {
		slog.Error("github oauth callback rejected",
			"provider_error", r.URL.Query().Get("error"),
			"has_code", code != "",
			"code_len", len(code),
		)
		h.redirectOAuthResult(w, r, "authorization_failed", state, tx.UICallback)
		return
	}
	verifierBytes, err := h.keys.Decrypt(tx.PKCEKeyVersion, tx.PKCEVerifierCiphertext)
	if err != nil {
		slog.Error("github oauth pkce decrypt failed", "key_version", tx.PKCEKeyVersion, "error", err)
		h.redirectOAuthResult(w, r, "authorization_failed", state, tx.UICallback)
		return
	}
	verifier := string(verifierBytes)
	for i := range verifierBytes {
		verifierBytes[i] = 0
	}
	account, err := h.provider.ExchangeCode(r.Context(), code, h.apiCallbackURL, verifier)
	if err != nil {
		slog.Error("github oauth code exchange failed", "error", err)
		h.redirectOAuthResult(w, r, "authorization_failed", state, tx.UICallback)
		return
	}
	userID, operationID, err := h.resolveGitHubIdentity(r, tx, account)
	if err != nil {
		status := "authorization_failed"
		if errors.Is(err, provisioning.ErrCapacity) {
			status = "capacity_exhausted"
		} else if errors.Is(err, provisioning.ErrEmailConflict) {
			status = "email_conflict"
		}
		slog.Error("github oauth identity resolution failed", "status", status, "error", err)
		h.redirectOAuthResult(w, r, status, state, tx.UICallback)
		return
	}
	handoffCode, err := randomOAuthSecret()
	if err != nil {
		h.redirectOAuthResult(w, r, "authorization_failed", state, tx.UICallback)
		return
	}
	handoffID, err := randomOAuthSecret()
	if err != nil {
		h.redirectOAuthResult(w, r, "authorization_failed", state, tx.UICallback)
		return
	}
	handoff := provisioning.BrowserHandoff{
		ID: "handoff_" + handoffID[:20], VerifierProof: tx.HandoffChallenge, UserID: userID,
		OperationID: operationID, Intent: tx.Intent, ExpiresAt: time.Now().Add(githubHandoffLifetime),
	}
	if tx.Intent == provisioning.OAuthIntentLink {
		handoff.LinkIssuer = githubOAuthIssuer
		handoff.LinkSubject = account.Subject
		handoff.LinkProviderLogin = account.Login
	}
	if err := h.store.CreateBrowserHandoff(r.Context(), handoff, handoffCode); err != nil {
		h.redirectOAuthResult(w, r, "authorization_failed", state, tx.UICallback)
		return
	}
	h.redirectOAuthResult(w, r, "", state, tx.UICallback, handoffCode)
}

func (h *GitHubOAuthHandlers) resolveGitHubIdentity(r *http.Request, tx provisioning.OAuthTransaction, account GitHubAccount) (string, string, error) {
	if tx.Intent == provisioning.OAuthIntentLink {
		return tx.LinkUserID, "", nil
	}
	linked, err := h.store.GetExternalIdentity(r.Context(), githubOAuthIssuer, account.Subject)
	if err == nil {
		return h.resolveLinkedIdentity(r.Context(), linked)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	request := provisioning.ReservationRequest{
		Source: provisioning.ReservationSourceGitHub, Action: "github_login",
		Email: account.Email, EmailVerified: account.EmailVerified, DisplayName: account.Login,
		Issuer: githubOAuthIssuer, Subject: account.Subject, ProviderLogin: account.Login,
		IdempotencyKey: tx.ID,
	}
	operation, _, err := h.store.Reserve(r.Context(), request, h.admission)
	if err != nil {
		if errors.Is(err, provisioning.ErrIdempotency) {
			if linked, lookupErr := h.store.GetExternalIdentity(r.Context(), githubOAuthIssuer, account.Subject); lookupErr == nil {
				return h.resolveLinkedIdentity(r.Context(), linked)
			}
		}
		return "", "", err
	}
	return "", operation.ID, nil
}

func (h *GitHubOAuthHandlers) resolveLinkedIdentity(ctx context.Context, linked provisioning.ExternalIdentity) (string, string, error) {
	switch linked.Status {
	case "active":
		user, err := h.identities.GetUser(ctx, linked.UserID)
		if err != nil || user.Disabled {
			return "", "", errors.New("GitHub identity is unavailable")
		}
		return linked.UserID, "", nil
	case provisioningPending:
		return "", linked.OperationID, nil
	default:
		return "", "", errors.New("GitHub identity is unavailable")
	}
}

func (h *GitHubOAuthHandlers) ExchangeHandoff(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	var req struct {
		Code     string `json:"code"`
		Verifier string `json:"verifier"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	handoff, err := h.store.ConsumeBrowserHandoff(r.Context(), req.Code, req.Verifier)
	if err != nil {
		if errors.Is(err, provisioning.ErrBrowserHandoff) {
			http.Error(w, "Browser handoff is invalid or expired", http.StatusBadRequest)
		} else {
			http.Error(w, "Browser sign-in is temporarily unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	if handoff.Intent == provisioning.OAuthIntentLink {
		if handoff.LinkIssuer == "" || handoff.LinkSubject == "" || handoff.UserID == "" {
			http.Error(w, "GitHub identity link is invalid", http.StatusBadRequest)
			return
		}
		if err := h.store.LinkExternalIdentity(r.Context(), handoff.LinkIssuer, handoff.LinkSubject, handoff.UserID, handoff.LinkProviderLogin); err != nil {
			http.Error(w, "Unable to link GitHub identity", http.StatusConflict)
			return
		}
		writeOAuthSecretJSON(w, http.StatusOK, map[string]any{"status": "linked"})
		return
	}
	if handoff.UserID == "" {
		operation, err := h.store.GetOperation(r.Context(), handoff.OperationID)
		if err != nil {
			http.Error(w, "Unable to check account readiness", http.StatusServiceUnavailable)
			return
		}
		if operation.Status != "ready" {
			attemptID, err := randomOAuthSecret()
			if err != nil {
				http.Error(w, "Unable to start account readiness check", http.StatusInternalServerError)
				return
			}
			capability, err := randomOAuthSecret()
			if err != nil {
				http.Error(w, "Unable to start account readiness check", http.StatusInternalServerError)
				return
			}
			expiresAt := time.Now().Add(githubLoginAttemptLimit)
			if err := h.store.CreateLoginAttempt(r.Context(), "attempt_"+attemptID[:20], capability, operation.ID, expiresAt); err != nil {
				http.Error(w, "Unable to start account readiness check", http.StatusServiceUnavailable)
				return
			}
			writeOAuthSecretJSON(w, http.StatusAccepted, map[string]any{"status": "provisioning", "attemptId": "attempt_" + attemptID[:20], "attemptToken": capability, "expiresAt": expiresAt})
			return
		}
		handoff.UserID = operation.UserID
	}
	issued, absoluteExpiry, err := h.identities.IssueSession(r.Context(), handoff.UserID)
	if err != nil {
		http.Error(w, "Buddy account is not ready", http.StatusForbidden)
		return
	}
	writeOAuthSecretJSON(w, http.StatusOK, map[string]any{"status": "authenticated", "token": issued.Value, "expiresAt": issued.ExpiresAt, "absoluteExpiresAt": absoluteExpiry})
}

func (h *GitHubOAuthHandlers) GetLoginAttempt(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	id, capability := chi.URLParam(r, "attemptID"), bearerToken(r)
	attempt, err := h.store.GetLoginAttempt(r.Context(), id, capability)
	if err != nil {
		if errors.Is(err, provisioning.ErrBrowserHandoff) {
			http.Error(w, "Login attempt is invalid or expired", http.StatusUnauthorized)
		} else {
			http.Error(w, "Login attempt is temporarily unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	writeOAuthSecretJSON(w, http.StatusOK, map[string]any{"status": attempt.Status, "failureCode": attempt.FailureCode, "retryAt": attempt.RetryAt, "expiresAt": attempt.ExpiresAt})
}

func (h *GitHubOAuthHandlers) CompleteLoginAttempt(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	if h.loginCompleter == nil {
		http.Error(w, "Login completion is unavailable", http.StatusServiceUnavailable)
		return
	}
	id, capability := chi.URLParam(r, "attemptID"), bearerToken(r)
	issued, absoluteExpiry, err := h.loginCompleter.CompleteGitHubLoginAttempt(r.Context(), id, capability)
	if err != nil {
		if errors.Is(err, identity.ErrUnauthorized) {
			http.Error(w, "Login attempt is invalid or not ready", http.StatusConflict)
			return
		}
		http.Error(w, "Unable to complete login attempt", http.StatusServiceUnavailable)
		return
	}
	writeOAuthSecretJSON(w, http.StatusOK, map[string]any{"status": "authenticated", "token": issued.Value, "expiresAt": issued.ExpiresAt, "absoluteExpiresAt": absoluteExpiry})
}

func writeOAuthSecretJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	writeJSON(w, status, body)
}

func (h *GitHubOAuthHandlers) allowRequest(w http.ResponseWriter, r *http.Request) bool {
	source, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		source = r.RemoteAddr
	}
	source = deviceRequestSource(source, r.Header.Get("X-Forwarded-For"), h.trustedProxies)
	if source == "" {
		http.Error(w, "Unable to identify request source", http.StatusBadRequest)
		return false
	}
	allowed, err := h.store.AllowGitHubOAuthRequest(r.Context(), source)
	if err != nil {
		http.Error(w, "GitHub sign-in is unavailable", http.StatusServiceUnavailable)
		return false
	}
	if !allowed {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many GitHub authorization requests", http.StatusTooManyRequests)
		return false
	}
	return true
}

func (h *GitHubOAuthHandlers) redirectOAuthResult(w http.ResponseWriter, r *http.Request, result, state, callback string, handoffCode ...string) {
	resolved, err := h.resolveUICallback(callback)
	if err != nil {
		http.Error(w, "GitHub authorization failed", http.StatusBadRequest)
		return
	}
	u, err := url.Parse(resolved)
	if err != nil || u == nil {
		http.Error(w, "GitHub authorization failed", http.StatusBadRequest)
		return
	}
	query := u.Query()
	if validOAuthNonce(state) {
		query.Set("state", state)
	}
	if result != "" {
		query.Set("error", result)
	}
	if len(handoffCode) > 0 && handoffCode[0] != "" {
		query.Set("handoff_code", handoffCode[0])
	}
	u.RawQuery = query.Encode()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func randomOAuthSecret() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func validOAuthNonce(value string) bool {
	if len(value) < 32 || len(value) > 200 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func validPKCEChallenge(value string) bool {
	if len(value) != 43 {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}
