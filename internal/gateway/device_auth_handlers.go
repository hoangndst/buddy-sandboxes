package gateway

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/hoangndst/buddy-sandboxes/internal/identity"
)

type deviceAuthorizationStore interface {
	AllowDeviceAuthorizationRequest(context.Context, string) (bool, error)
	CreateDeviceAuthorization(context.Context, string) (identity.DeviceAuthorization, error)
	InspectDeviceAuthorization(context.Context, string) (string, time.Time, time.Time, error)
	ApproveDeviceAuthorization(context.Context, string, string) error
	DenyDeviceAuthorization(context.Context, string) error
	PollDeviceAuthorization(context.Context, string) (identity.DevicePollResult, error)
}

const (
	httpScheme  = "http"
	httpsScheme = "https"
)

type DeviceAuthHandlers struct {
	store           deviceAuthorizationStore
	verificationURL *url.URL
	trustedProxies  []*net.IPNet
}

func NewDeviceAuthHandlers(store deviceAuthorizationStore, verificationURL string, trustedProxyCIDRs []string) *DeviceAuthHandlers {
	h := &DeviceAuthHandlers{store: store, trustedProxies: parseTrustedProxyCIDRs(trustedProxyCIDRs)}
	parsed, err := url.Parse(verificationURL)
	if err != nil || parsed == nil {
		return h
	}
	secureScheme := parsed.Scheme == httpsScheme || (parsed.Scheme == httpScheme && isLoopbackVerificationHost(parsed.Hostname()))
	if secureScheme && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == "" {
		h.verificationURL = parsed
	}
	return h
}

func parseTrustedProxyCIDRs(cidrs []string) []*net.IPNet {
	trusted, _ := ParseTrustedProxyCIDRs(cidrs)
	return trusted
}

// ParseTrustedProxyCIDRs parses non-empty CIDR strings and returns an error on any invalid entry.
func ParseTrustedProxyCIDRs(cidrs []string) ([]*net.IPNet, error) {
	trusted := make([]*net.IPNet, 0, len(cidrs))
	for _, raw := range cidrs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		_, network, err := net.ParseCIDR(trimmed)
		if err != nil {
			return nil, err
		}
		trusted = append(trusted, network)
	}
	return trusted, nil
}

func isLoopbackVerificationHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (h *DeviceAuthHandlers) Create(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	if h.store == nil || h.verificationURL == nil {
		http.Error(w, "CLI device authorization is unavailable", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		ClientLabel string `json:"clientLabel"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.ClientLabel) == "" || len(req.ClientLabel) > 120 || strings.IndexFunc(req.ClientLabel, unicode.IsControl) >= 0 {
		http.Error(w, "Invalid client label", http.StatusBadRequest)
		return
	}
	grant, err := h.store.CreateDeviceAuthorization(r.Context(), req.ClientLabel)
	if err != nil {
		http.Error(w, "Unable to start CLI device authorization", http.StatusInternalServerError)
		return
	}
	verification := *h.verificationURL
	verification.RawQuery = "user_code=" + url.QueryEscape(grant.UserCode)
	writeOAuthSecretJSON(w, http.StatusCreated, map[string]any{
		"deviceCode": grant.DeviceCode, "userCode": grant.UserCode,
		"verificationUri": verification.String(), "expiresAt": grant.ExpiresAt,
		"interval": int(grant.Interval.Seconds()),
	})
}

func (h *DeviceAuthHandlers) Poll(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	if h.store == nil {
		http.Error(w, "CLI device authorization is unavailable", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		DeviceCode string `json:"deviceCode"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	result, err := h.store.PollDeviceAuthorization(r.Context(), req.DeviceCode)
	if err != nil {
		if err == identity.ErrUnauthorized {
			http.Error(w, "Invalid device authorization", http.StatusBadRequest)
			return
		}
		http.Error(w, "Unable to check CLI device authorization", http.StatusInternalServerError)
		return
	}
	response := map[string]any{"status": result.Status, "expiresAt": result.ExpiresAt, "interval": int(result.Interval.Seconds())}
	if result.Token != nil {
		response["token"] = result.Token.Value
		response["tokenExpiresAt"] = result.Token.ExpiresAt
	}
	writeOAuthSecretJSON(w, http.StatusOK, response)
}

func (h *DeviceAuthHandlers) allowRequest(w http.ResponseWriter, r *http.Request) bool {
	if h.store == nil {
		http.Error(w, "CLI device authorization is unavailable", http.StatusServiceUnavailable)
		return false
	}
	source, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		source = r.RemoteAddr
	}
	source = deviceRequestSource(source, r.Header.Get("X-Forwarded-For"), h.trustedProxies)
	if source == "" {
		http.Error(w, "Unable to identify request source", http.StatusBadRequest)
		return false
	}
	allowed, err := h.store.AllowDeviceAuthorizationRequest(r.Context(), source)
	if err != nil {
		http.Error(w, "CLI device authorization is unavailable", http.StatusServiceUnavailable)
		return false
	}
	if !allowed {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Too many CLI device authorization requests", http.StatusTooManyRequests)
		return false
	}
	return true
}

func deviceRequestSource(remote, forwardedFor string, trusted []*net.IPNet) string {
	remoteIP := net.ParseIP(remote)
	if remoteIP == nil || !isTrustedProxy(remoteIP, trusted) {
		return remote
	}
	current := remoteIP
	forwarded := strings.Split(forwardedFor, ",")
	for index := len(forwarded) - 1; index >= 0; index-- {
		if !isTrustedProxy(current, trusted) {
			return current.String()
		}
		clientIP := net.ParseIP(strings.TrimSpace(forwarded[index]))
		if clientIP == nil {
			return remoteIP.String()
		}
		current = clientIP
	}
	return current.String()
}

func isTrustedProxy(ip net.IP, trusted []*net.IPNet) bool {
	for _, network := range trusted {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func (h *DeviceAuthHandlers) Approve(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	p, ok := PrincipalFromContext(r.Context())
	if !ok || p.TokenKind != identity.TokenKindSession {
		http.Error(w, "Browser session authentication required", http.StatusForbidden)
		return
	}
	var req struct {
		UserCode string `json:"userCode"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	if err := h.store.ApproveDeviceAuthorization(r.Context(), strings.TrimSpace(req.UserCode), p.ID); err != nil {
		if err == identity.ErrDeviceAuthorization {
			http.Error(w, "Device authorization is invalid or expired", http.StatusNotFound)
			return
		}
		http.Error(w, "Unable to approve CLI device authorization", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *DeviceAuthHandlers) Inspect(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	p, ok := PrincipalFromContext(r.Context())
	if !ok || p.TokenKind != identity.TokenKindSession {
		http.Error(w, "Browser session authentication required", http.StatusForbidden)
		return
	}
	var req struct {
		UserCode string `json:"userCode"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	label, createdAt, expiresAt, err := h.store.InspectDeviceAuthorization(r.Context(), req.UserCode)
	if err != nil {
		if err == identity.ErrDeviceAuthorization {
			http.Error(w, "Device authorization is invalid or expired", http.StatusNotFound)
			return
		}
		http.Error(w, "Unable to inspect CLI device authorization", http.StatusInternalServerError)
		return
	}
	writeOAuthSecretJSON(w, http.StatusOK, map[string]any{
		"clientLabel": label, "clientLabelVerified": false, "requestedAt": createdAt,
		"expiresAt": expiresAt, "credentialKind": identity.TokenKindCLI,
		"credentialLifetimeSeconds": int(identity.CLITokenLifetime.Seconds()),
		"account":                   map[string]any{"id": p.ID, "displayName": p.DisplayName, "role": p.Role, "namespace": p.Namespace},
		"permissions":               deviceCredentialPermissions(p), "providerCredentialsIncluded": false,
	})
}

func deviceCredentialPermissions(p identity.Principal) []string {
	if p.Role == identity.RoleAdmin {
		return []string{"Buddy administrator API access", "Cross-tenant sandbox administration"}
	}
	return []string{"Buddy user API access", "Personal namespace sandbox access"}
}

func (h *DeviceAuthHandlers) Deny(w http.ResponseWriter, r *http.Request) {
	if !h.allowRequest(w, r) {
		return
	}
	p, ok := PrincipalFromContext(r.Context())
	if !ok || p.TokenKind != identity.TokenKindSession {
		http.Error(w, "Browser session authentication required", http.StatusForbidden)
		return
	}
	var req struct {
		UserCode string `json:"userCode"`
	}
	if !decodeIdentityRequest(w, r, &req) {
		return
	}
	if err := h.store.DenyDeviceAuthorization(r.Context(), strings.TrimSpace(req.UserCode)); err != nil {
		if err == identity.ErrDeviceAuthorization {
			http.Error(w, "Device authorization is invalid or expired", http.StatusNotFound)
			return
		}
		http.Error(w, "Unable to deny CLI device authorization", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
