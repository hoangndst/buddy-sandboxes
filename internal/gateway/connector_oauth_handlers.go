package gateway

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/connectors"
)

const (
	headerCacheControl   = "Cache-Control"
	headerReferrerPolicy = "Referrer-Policy"
	cacheControlNoStore  = "no-store"
	referrerNoReferrer   = "no-referrer"
	oauthBindingCookie   = "buddy_oauth_binding"
)

// ConnectorOAuthStore defines the persistence operations required for OAuth 2.1 + PKCE flows.
type ConnectorOAuthStore interface {
	CreateOAuthState(ctx context.Context, in connectors.OAuthStateInput) error
	ConsumeOAuthState(ctx context.Context, stateHash []byte) (*connectors.OAuthStateRecord, error)
	SaveConnectedOAuthToken(ctx context.Context, in connectors.OAuthConnectedTokenInput) error
	DisconnectOAuthToken(ctx context.Context, namespace, credentialID string) error
}

// OAuthLaunchTicketStore is implemented by OAuth stores that support single-use
// first-party launch tickets so browser-binding cookies are set on top-level
// gateway navigations.
type OAuthLaunchTicketStore interface {
	ConsumeOAuthLaunchTicket(ctx context.Context, ticketHash, bindingCookieHash []byte) (string, error)
}

// StartConnectorOAuthRequest is the optional payload for POST /api/v1/connectors/{slug}/oauth/start.
type StartConnectorOAuthRequest struct {
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	Scope        string `json:"scope,omitempty"`
	ReturnTo     string `json:"returnTo,omitempty"`
}

// StartConnectorOAuthResponse is returned by POST /api/v1/connectors/{slug}/oauth/start.
type StartConnectorOAuthResponse struct {
	AuthorizationURL string    `json:"authorizationUrl"`
	State            string    `json:"state"`
	ExpiresAt        time.Time `json:"expiresAt"`
}

// DisconnectConnectorOAuthResponse is returned by POST /api/v1/connector-credentials/{id}/oauth/disconnect.
type DisconnectConnectorOAuthResponse struct {
	Status string `json:"status"`
}

// SetOAuthStore configures persistence for connector OAuth 2.1 state and tokens.
func (h *ConnectorHandlers) SetOAuthStore(s ConnectorOAuthStore) {
	if h != nil {
		h.oauthStore = s
	}
}

// SetOAuthConfig configures the callback URL and UI redirect base URL for connector OAuth 2.1 flows.
func (h *ConnectorHandlers) SetOAuthConfig(callbackURL, uiRedirectURL string) {
	if h != nil {
		h.oauthCallbackURL = strings.TrimSpace(callbackURL)
		h.oauthUIRedirectURL = strings.TrimRight(strings.TrimSpace(uiRedirectURL), "/")
	}
}

// SetOAuthUIRedirectAllowlist configures allowed UI origins (exact or single-wildcard host)
// for post-OAuth redirects when starting a flow from multiple UI deployments.
func (h *ConnectorHandlers) SetOAuthUIRedirectAllowlist(origins []string) {
	if h == nil {
		return
	}
	cleaned := make([]string, 0, len(origins))
	for _, o := range origins {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o != "" {
			cleaned = append(cleaned, o)
		}
	}
	h.oauthUIRedirectAllowlist = cleaned
}

func isAllowedOAuthUIOrigin(origin string, allowlist []string) bool {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" || len(allowlist) == 0 {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != httpScheme && u.Scheme != httpsScheme) || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	originScheme := strings.ToLower(u.Scheme)
	originHost := strings.ToLower(u.Hostname())
	originPort := u.Port()
	normalized := originScheme + "://" + strings.ToLower(u.Host)
	for _, pattern := range allowlist {
		pattern = strings.ToLower(strings.TrimRight(strings.TrimSpace(pattern), "/"))
		if normalized == pattern {
			return true
		}
		if strings.Contains(pattern, "*") {
			pu, pErr := url.Parse(pattern)
			if pErr != nil || pu.Scheme != originScheme || pu.Port() != originPort || pu.Path != "" || pu.RawQuery != "" || pu.Fragment != "" {
				continue
			}
			if matchSingleLabelWildcard(strings.ToLower(pu.Hostname()), originHost) {
				return true
			}
		}
	}
	return false
}

// matchSingleLabelWildcard matches a host pattern containing a single '*' against host,
// requiring the wildcard capture to be non-empty and contain no '.' (single DNS label).
func matchSingleLabelWildcard(patternHost, host string) bool {
	prefix, suffix, ok := strings.Cut(patternHost, "*")
	if !ok || strings.Contains(suffix, "*") {
		return false
	}
	if !strings.HasPrefix(host, prefix) || !strings.HasSuffix(host, suffix) || len(host) <= len(prefix)+len(suffix) {
		return false
	}
	captured := host[len(prefix) : len(host)-len(suffix)]
	return !strings.Contains(captured, ".")
}

// SetOAuthClientOptions overrides the outbound SSRF-pinned HTTP client options (primarily for tests).
func (h *ConnectorHandlers) SetOAuthClientOptions(opts connectors.OAuthClientOptions) {
	if h != nil {
		h.oauthClientOpts = opts
	}
}

// StartConnectorOAuthHandler handles POST /api/v1/connectors/{slug}/oauth/start.
// It initiates an OAuth 2.1 + PKCE (S256) authorization flow for an enabled remote MCP connector.
func (h *ConnectorHandlers) StartConnectorOAuthHandler(w http.ResponseWriter, r *http.Request, slug string) {
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	cs, ok := h.storeOrError(w)
	if !ok {
		return
	}
	if h.oauthStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "OAuth store unavailable")
		return
	}
	if h.oauthCallbackURL == "" {
		writeJSONError(w, http.StatusServiceUnavailable, "OAuth callback URL is not configured")
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	slug = strings.TrimSpace(slug)
	if err := connectors.ValidateSlug(slug); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req StartConnectorOAuthRequest
	if r.Body != nil && r.ContentLength != 0 {
		if !decodeConnectorJSON(w, r, &req) {
			return
		}
	}
	returnTo, err := connectors.ValidateOAuthReturnTo(strings.TrimSpace(req.ReturnTo))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	conn, err := cs.GetConnectorBySlug(r.Context(), actor.namespace, slug)
	if err != nil {
		writeConnectorStoreError(w, err, msgConnectorNotFound, "")
		return
	}
	if conn.Kind != connectors.KindMCP {
		writeJSONError(w, http.StatusBadRequest, "OAuth is supported only for MCP connectors")
		return
	}
	if !conn.Enabled {
		writeJSONError(w, http.StatusBadRequest, "Connector must be enabled to start OAuth")
		return
	}
	if conn.CredentialID == "" {
		writeJSONError(w, http.StatusBadRequest, "Connector has no oauth2 credential attached")
		return
	}

	creds, err := cs.ListConnectorCredentials(r.Context(), actor.namespace)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	var cred *ConnectorCredentialRecord
	for i := range creds {
		if creds[i].ID == conn.CredentialID {
			cred = &creds[i]
			break
		}
	}
	if cred == nil {
		writeJSONError(w, http.StatusNotFound, msgConnectorCredNotFound)
		return
	}
	if cred.AuthType != connectors.AuthOAuth2 {
		writeJSONError(w, http.StatusBadRequest, "Connector credential must have authType oauth2")
		return
	}

	discovery, err := connectors.DiscoverOAuthMetadata(r.Context(), conn.UpstreamURL, h.oauthClientOpts)
	if err != nil {
		if errors.Is(err, connectors.ErrOAuthPKCERequired) {
			writeJSONError(w, http.StatusBadGateway, "Authorization server must support S256 PKCE")
			return
		}
		writeJSONError(w, http.StatusBadGateway, "OAuth metadata discovery failed")
		return
	}

	clientID, clientSecret, scope, statusCode, errMsg := h.resolveOAuthClientCredentials(r.Context(), req, conn.CatalogSlug, conn.UpstreamURL, discovery)
	if statusCode != 0 {
		writeJSONError(w, statusCode, errMsg)
		return
	}

	rawState, stateHash, err := connectors.GenerateOAuthState()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	codeVerifier, codeChallenge, err := connectors.GeneratePKCEVerifier()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}

	authURL, err := connectors.BuildOAuthAuthorizationURL(
		discovery.AuthorizationEndpoint,
		clientID,
		h.oauthCallbackURL,
		rawState,
		codeChallenge,
		scope,
		discovery.Resource,
	)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "Failed to build authorization URL")
		return
	}

	storedReturnTo := h.resolveOAuthReturnTo(r, returnTo)

	expiresAt := time.Now().UTC().Add(connectors.OAuthStateTTL)
	stateIn := connectors.OAuthStateInput{
		StateHash:             stateHash,
		Namespace:             actor.namespace,
		UserID:                actor.principalID,
		ConnectorID:           conn.ID,
		CredentialID:          cred.ID,
		CodeVerifier:          codeVerifier,
		AuthorizationEndpoint: discovery.AuthorizationEndpoint,
		TokenEndpoint:         discovery.TokenEndpoint,
		Resource:              discovery.Resource,
		ClientID:              clientID,
		ClientSecret:          clientSecret,
		RedirectURI:           h.oauthCallbackURL,
		Scope:                 scope,
		ReturnTo:              storedReturnTo,
		ExpiresAt:             expiresAt,
	}

	clientAuthURL := authURL
	if _, supportsLaunch := h.oauthStore.(OAuthLaunchTicketStore); supportsLaunch {
		launchTicketBytes := make([]byte, 32)
		if _, err := rand.Read(launchTicketBytes); err != nil {
			writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
			return
		}
		rawTicket := hex.EncodeToString(launchTicketBytes)
		launchURL, err := h.buildOAuthLaunchURL(rawTicket)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
			return
		}
		stateIn.LaunchTicketHash = connectors.HashOAuthState(rawTicket)
		stateIn.AuthorizationURL = authURL
		clientAuthURL = launchURL
	}

	if err := h.oauthStore.CreateOAuthState(r.Context(), stateIn); err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}

	SetAuditResource(r.Context(), conn.ID, conn.Slug)
	writeJSON(w, http.StatusOK, StartConnectorOAuthResponse{
		AuthorizationURL: clientAuthURL,
		State:            rawState,
		ExpiresAt:        expiresAt,
	})
}

func (h *ConnectorHandlers) buildOAuthLaunchURL(rawTicket string) (string, error) {
	parsed, err := url.Parse(h.oauthCallbackURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("invalid oauth callback url")
	}
	parsed.Path = "/api/v1/connectors/oauth/launch"
	q := url.Values{}
	q.Set("ticket", rawTicket)
	parsed.RawQuery = q.Encode()
	parsed.Fragment = ""
	return parsed.String(), nil
}

// OAuthLaunchHandler handles GET /api/v1/connectors/oauth/launch?ticket=<opaque> (unauthenticated).
// On a top-level browser navigation it atomically consumes the single-use launch ticket,
// sets a first-party HttpOnly/SameSite=Lax binding cookie scoped to /oauth/callback,
// and redirects to the upstream authorization URL.
func (h *ConnectorHandlers) OAuthLaunchHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	w.Header().Set(headerReferrerPolicy, referrerNoReferrer)

	if h == nil || h.oauthStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "OAuth store unavailable")
		return
	}
	launchStore, ok := h.oauthStore.(OAuthLaunchTicketStore)
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "OAuth launch tickets unavailable")
		return
	}
	rawTicket := strings.TrimSpace(r.URL.Query().Get("ticket"))
	if rawTicket == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing oauth launch ticket")
		return
	}

	bindingNonceBytes := make([]byte, 32)
	if _, err := rand.Read(bindingNonceBytes); err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	bindingNonce := hex.EncodeToString(bindingNonceBytes)
	bindingCookieHash := connectors.HashOAuthState(bindingNonce)

	authURL, err := launchStore.ConsumeOAuthLaunchTicket(r.Context(), connectors.HashOAuthState(rawTicket), bindingCookieHash)
	if err != nil {
		if errors.Is(err, connectors.ErrOAuthStateInvalid) {
			writeJSONError(w, http.StatusBadRequest, "Invalid or expired oauth launch ticket")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	parsedAuthURL, parseErr := url.Parse(authURL)
	if parseErr != nil || parsedAuthURL.Scheme != httpsScheme || parsedAuthURL.Host == "" {
		writeJSONError(w, http.StatusBadGateway, "Invalid authorization URL")
		return
	}
	baseAuthURL := *parsedAuthURL
	baseAuthURL.RawQuery = ""
	baseAuthURL.Fragment = ""
	if _, err := connectors.ValidateUpstreamURL(baseAuthURL.String()); err != nil {
		writeJSONError(w, http.StatusBadGateway, "Invalid authorization URL")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     oauthBindingCookie,
		Value:    bindingNonce,
		Path:     "/api/v1/connectors/oauth/callback",
		MaxAge:   int(connectors.OAuthStateTTL.Seconds()),
		HttpOnly: true,
		Secure:   strings.HasPrefix(strings.ToLower(h.oauthCallbackURL), "https://"),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, authURL, http.StatusFound)
}

// OAuthCallbackHandler handles GET /api/v1/connectors/oauth/callback (unauthenticated).
// It never reads namespace, credential_id, or redirect_uri from query parameters;
// all flow context is loaded exclusively from the atomically consumed state row.
func (h *ConnectorHandlers) OAuthCallbackHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	w.Header().Set(headerReferrerPolicy, referrerNoReferrer)

	if h == nil || h.oauthStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "OAuth store unavailable")
		return
	}

	q := r.URL.Query()
	rawState := strings.TrimSpace(q.Get("state"))
	if rawState == "" {
		writeJSONError(w, http.StatusBadRequest, "Missing oauth state parameter")
		return
	}
	stateHash := connectors.HashOAuthState(rawState)

	// Atomically consume state (single-use, unexpired).
	stateRec, err := h.oauthStore.ConsumeOAuthState(r.Context(), stateHash)
	if err != nil {
		if errors.Is(err, connectors.ErrOAuthStateInvalid) {
			writeJSONError(w, http.StatusBadRequest, "Invalid or expired oauth state")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}

	// Clear binding cookie on every callback attempt.
	http.SetCookie(w, &http.Cookie{
		Name:     oauthBindingCookie,
		Value:    "",
		Path:     "/api/v1/connectors/oauth/callback",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   strings.HasPrefix(strings.ToLower(h.oauthCallbackURL), "https://"),
		SameSite: http.SameSiteLaxMode,
	})

	if len(stateRec.LaunchTicketHash) > 0 && stateRec.LaunchConsumedAt == nil {
		writeJSONError(w, http.StatusBadRequest, "OAuth flow must be started via launch URL")
		return
	}

	if len(stateRec.BindingCookieHash) > 0 {
		cookie, cErr := r.Cookie(oauthBindingCookie)
		if cErr != nil || strings.TrimSpace(cookie.Value) == "" {
			writeJSONError(w, http.StatusBadRequest, "Missing oauth browser binding cookie")
			return
		}
		gotHash := connectors.HashOAuthState(strings.TrimSpace(cookie.Value))
		if subtle.ConstantTimeCompare(gotHash, stateRec.BindingCookieHash) != 1 {
			writeJSONError(w, http.StatusBadRequest, "Invalid oauth browser binding cookie")
			return
		}
	}

	if providerErr := strings.TrimSpace(q.Get("error")); providerErr != "" {
		h.redirectOAuthResult(w, r, stateRec.ReturnTo, "error", "access_denied")
		return
	}

	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		h.redirectOAuthResult(w, r, stateRec.ReturnTo, "error", "missing_code")
		return
	}

	tokResp, err := connectors.ExchangeOAuthCode(r.Context(), connectors.ExchangeOAuthCodeInput{
		TokenEndpoint: stateRec.TokenEndpoint,
		Code:          code,
		CodeVerifier:  stateRec.CodeVerifier,
		RedirectURI:   stateRec.RedirectURI,
		ClientID:      stateRec.ClientID,
		ClientSecret:  stateRec.ClientSecret,
		Resource:      stateRec.Resource,
	}, h.oauthClientOpts)
	if err != nil {
		h.redirectOAuthResult(w, r, stateRec.ReturnTo, "error", "token_exchange_failed")
		return
	}

	var expiresAt *time.Time
	if tokResp.ExpiresIn > 0 {
		exp := time.Now().UTC().Add(time.Duration(tokResp.ExpiresIn) * time.Second)
		expiresAt = &exp
	}
	scope := tokResp.Scope
	if scope == "" {
		scope = stateRec.Scope
	}
	if err := h.oauthStore.SaveConnectedOAuthToken(r.Context(), connectors.OAuthConnectedTokenInput{
		Namespace:     stateRec.Namespace,
		CredentialID:  stateRec.CredentialID,
		TokenEndpoint: stateRec.TokenEndpoint,
		ClientID:      stateRec.ClientID,
		ClientSecret:  stateRec.ClientSecret,
		AccessToken:   tokResp.AccessToken,
		RefreshToken:  tokResp.RefreshToken,
		TokenType:     tokResp.TokenType,
		Scope:         scope,
		ExpiresAt:     expiresAt,
	}); err != nil {
		h.redirectOAuthResult(w, r, stateRec.ReturnTo, "error", "token_save_failed")
		return
	}

	// Best-effort async discovery to warm connector_discovered_tools after OAuth connect/reconnect.
	h.triggerMCPDiscoveryForCredential(r.Context(), stateRec.Namespace, stateRec.CredentialID)

	h.redirectOAuthResult(w, r, stateRec.ReturnTo, "connected", "")
}

func (h *ConnectorHandlers) triggerMCPDiscoveryForCredential(ctx context.Context, namespace, credentialID string) {
	if h == nil || h.store == nil || strings.TrimSpace(credentialID) == "" {
		return
	}
	bgCtx := context.WithoutCancel(ctx)
	go func() {
		dCtx, cancel := context.WithTimeout(bgCtx, 20*time.Second)
		defer cancel()
		conns, err := h.store.ListConnectors(dCtx, namespace)
		if err != nil {
			return
		}
		for i := range conns {
			c := &conns[i]
			if c.Kind == connectors.KindMCP && c.Enabled && c.CredentialID == credentialID {
				_, _ = h.discoverAndCacheConnector(dCtx, c)
			}
		}
	}()
}

// DisconnectConnectorOAuthHandler handles POST /api/v1/connector-credentials/{id}/oauth/disconnect.
func (h *ConnectorHandlers) DisconnectConnectorOAuthHandler(w http.ResponseWriter, r *http.Request, id string) {
	w.Header().Set(headerCacheControl, cacheControlNoStore)
	if h == nil || h.oauthStore == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "OAuth store unavailable")
		return
	}
	actor, ok := requireConnectorManager(w, r)
	if !ok {
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		writeJSONError(w, http.StatusBadRequest, "Credential id is required")
		return
	}
	if err := h.oauthStore.DisconnectOAuthToken(r.Context(), actor.namespace, id); err != nil {
		writeConnectorStoreError(w, err, msgConnectorCredNotFound, "")
		return
	}
	SetAuditResource(r.Context(), id, "oauth_disconnect")
	writeJSON(w, http.StatusOK, DisconnectConnectorOAuthResponse{Status: connectors.OAuthStatusDisconnected})
}

// OAuthClientMetadataHandler handles GET /.well-known/oauth-client-metadata.json (unauthenticated).
// It serves the MCP Client ID Metadata Document derived from OAUTH_CALLBACK_URL so authorization
// servers that support client_id_metadata_document_supported can authenticate Buddy without DCR.
func (h *ConnectorHandlers) OAuthClientMetadataHandler(w http.ResponseWriter, r *http.Request) {
	if h == nil {
		writeJSONError(w, http.StatusNotFound, "OAuth client metadata is not configured")
		return
	}
	meta, err := connectors.BuildOAuthClientMetadata(h.oauthCallbackURL)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "OAuth client metadata is not configured")
		return
	}
	w.Header().Set(headerCacheControl, "public, max-age=3600")
	writeJSON(w, http.StatusOK, meta)
}

func (h *ConnectorHandlers) resolveOAuthClientCredentials(
	ctx context.Context,
	req StartConnectorOAuthRequest,
	catalogSlug string,
	upstreamURL string,
	discovery *connectors.OAuthDiscoveryResult,
) (string, string, string, int, string) {
	clientID := strings.TrimSpace(req.ClientID)
	clientSecret := req.ClientSecret
	scope := strings.TrimSpace(req.Scope)
	if clientID == "" && catalogSlug != "" && h.catalogStore != nil {
		if tmpl, tmplErr := h.catalogStore.GetConnectorCatalogBySlug(ctx, catalogSlug, true); tmplErr == nil &&
			tmpl != nil && tmpl.DefaultUpstreamURL != "" && sameCatalogUpstreamURL(upstreamURL, tmpl.DefaultUpstreamURL) {
			if catOAuth, ok := h.oauthStore.(CatalogOAuthClientStore); ok {
				defID, defSecret, defScope, defErr := catOAuth.GetCatalogOAuthClient(ctx, catalogSlug)
				if defErr != nil {
					return "", "", "", http.StatusInternalServerError, msgInternalServerError
				}
				if scope == "" && defScope != "" {
					scope = defScope
				}
				if defID != "" {
					clientID = defID
					clientSecret = defSecret
				}
			}
		}
	}
	if clientID == "" && discovery.ClientIDMetadataDocumentSupported {
		if cimdURL, cimdErr := connectors.OAuthClientMetadataURL(h.oauthCallbackURL); cimdErr == nil {
			clientID = cimdURL
			clientSecret = ""
		}
	}
	if clientID == "" {
		if discovery.RegistrationEndpoint == "" {
			return "", "", "", http.StatusBadRequest, "clientId is required when authorization server does not support dynamic client registration"
		}
		reg, regErr := connectors.RegisterOAuthClient(ctx, discovery.RegistrationEndpoint, h.oauthCallbackURL, h.oauthClientOpts)
		if regErr != nil {
			return "", "", "", http.StatusBadGateway, "Dynamic client registration failed"
		}
		clientID = reg.ClientID
		clientSecret = reg.ClientSecret
	}
	if scope == "" && len(discovery.ScopesSupported) > 0 {
		scope = strings.Join(discovery.ScopesSupported, " ")
	}
	return clientID, clientSecret, scope, 0, ""
}

func (h *ConnectorHandlers) resolveOAuthReturnTo(r *http.Request, returnTo string) string {
	if origin := strings.TrimSpace(r.Header.Get("Origin")); isAllowedOAuthUIOrigin(origin, h.oauthUIRedirectAllowlist) {
		return strings.TrimRight(origin, "/") + returnTo
	}
	return returnTo
}

func (h *ConnectorHandlers) redirectOAuthResult(w http.ResponseWriter, r *http.Request, returnTo, status, reason string) {
	target := ""
	if strings.HasPrefix(returnTo, "http://") || strings.HasPrefix(returnTo, "https://") {
		if u, err := url.Parse(returnTo); err == nil && u.User == nil && u.Fragment == "" {
			origin := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
			if isAllowedOAuthUIOrigin(origin, h.oauthUIRedirectAllowlist) {
				rel := u.Path
				if u.RawQuery != "" {
					rel += "?" + u.RawQuery
				}
				if safePath, pErr := connectors.ValidateOAuthReturnTo(rel); pErr == nil {
					target = origin + safePath
				}
			}
		}
	}
	if target == "" {
		if h.oauthUIRedirectURL == "" {
			if status == "connected" {
				writeJSON(w, http.StatusOK, map[string]string{"oauth": status})
				return
			}
			writeJSONError(w, http.StatusBadGateway, reason)
			return
		}
		target = h.oauthUIRedirectURL
		if safe, err := connectors.ValidateOAuthReturnTo(returnTo); err == nil && safe != "" {
			target += safe
		}
	}
	parsed, err := url.Parse(target)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, msgInternalServerError)
		return
	}
	q := parsed.Query()
	q.Set("oauth", status)
	if reason != "" {
		q.Set("reason", reason)
	}
	parsed.RawQuery = q.Encode()
	http.Redirect(w, r, parsed.String(), http.StatusFound)
}
