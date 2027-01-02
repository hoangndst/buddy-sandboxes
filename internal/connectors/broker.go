package connectors

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	MaxRequestBodyBytes   = 10 << 20 // 10 MiB
	MaxResponseBodyBytes  = 20 << 20 // 20 MiB
	DialTimeout           = 5 * time.Second
	ResponseHeaderTimeout = 30 * time.Second
	RequestTimeout        = 60 * time.Second
	MCPSSEIdleTimeout     = 5 * time.Minute
	MCPSSETotalTimeout    = 30 * time.Minute
	DefaultRateLimitRPS   = 20
	defaultLimiterIdleTTL = 10 * time.Minute
	maxLimiterEntries     = 4096

	accessDeniedMsg                = "connector access denied"
	scrubbedMarker                 = "[REDACTED]"
	reasonUpstreamError            = "upstream_error"
	reasonInvalidUpstreamURL       = "invalid_upstream_url"
	reasonInvalidUpstreamRequest   = "invalid_upstream_request"
	reasonConnectorKindMismatch    = "connector_kind_mismatch"
	reasonSessionNotOwned          = "session_not_owned"
	reasonSandboxNotAllowed        = "sandbox_not_allowed"
	reasonResolverUnavailable      = "resolver_unavailable"
	reasonUnboundOrDisabled        = "unbound_or_disabled"
	reasonConnectorLookupFailed    = "connector_lookup_failed"
	reasonConnectorBindingDisabled = "connector_or_binding_disabled"
	reasonPolicyDenied             = "policy_denied"
	reasonRateLimited              = "rate_limited"
	reasonSecretProviderUnavail    = "secret_provider_unavailable"
	reasonSecretResolutionFailed   = "secret_resolution_failed"
	reasonRequestBodyTooLarge      = "request_body_too_large"
	mcpMethodInitialize            = "initialize"
	mcpMethodToolsCall             = "tools/call"
	mcpMethodToolsList             = "tools/list"
)

var allowedOutboundHeaders = []string{
	"Accept",
	"Accept-Encoding",
	"Content-Type",
	"User-Agent",
	"If-None-Match",
	"If-Modified-Since",
	"X-Request-Id",
}

// BrokerConfig configures the standalone connector gateway HTTP handler.
type BrokerConfig struct {
	Authenticator    Authenticator
	Resolver         ConnectorResolver
	Secrets          SecretProvider
	Policy           PolicyEvaluator
	Audit            AuditWriter
	MCPSessions      MCPSessionStore
	Approvals        ApprovalStore
	ApprovalNotifier *ApprovalNotifier
	AllowsSandbox    func(ctx context.Context, cap Capability) bool
	TransportFactory func(host string) http.RoundTripper
	ResolverDNS      *net.Resolver
	DefaultRateLimit int
	Logger           *slog.Logger
}

// Broker is a standalone http.Handler serving /c/<slug>/<upstream-path>.
// It does not use chi CleanPath so raw canonical path checks remain intact.
type Broker struct {
	auth             Authenticator
	resolver         ConnectorResolver
	secrets          SecretProvider
	policy           PolicyEvaluator
	audit            AuditWriter
	mcpSessions      MCPSessionStore
	approvals        ApprovalStore
	approvalNotifier *ApprovalNotifier
	allowsSandbox    func(ctx context.Context, cap Capability) bool
	transportFactory func(host string) http.RoundTripper
	dnsResolver      *net.Resolver
	defaultRateLimit int
	logger           *slog.Logger

	transportsMu sync.Mutex
	transports   map[string]*brokerTransportEntry

	limiterMu sync.Mutex
	limiters  map[string]*tokenBucket

	mcpGet405Mu    sync.Mutex
	mcpGet405Cache map[string]*mcpGet405Entry
}

type brokerTransportEntry struct {
	rt       http.RoundTripper
	lastUsed time.Time
}

type mcpGet405Entry struct {
	expiresAt time.Time
	lastUsed  time.Time
}

const (
	maxCachedTransports = 256
	maxCachedMCPGet405  = 256
	mcpGet405CacheTTL   = 15 * time.Minute
)

// NewBroker constructs a Broker handler.
func NewBroker(cfg BrokerConfig) *Broker {
	policy := cfg.Policy
	if policy == nil {
		policy = DefaultPolicyEvaluator{}
	}
	rateLimit := cfg.DefaultRateLimit
	if rateLimit <= 0 {
		rateLimit = DefaultRateLimitRPS
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Broker{
		auth:             cfg.Authenticator,
		resolver:         cfg.Resolver,
		secrets:          cfg.Secrets,
		policy:           policy,
		audit:            cfg.Audit,
		mcpSessions:      cfg.MCPSessions,
		approvals:        cfg.Approvals,
		approvalNotifier: cfg.ApprovalNotifier,
		allowsSandbox:    cfg.AllowsSandbox,
		transportFactory: cfg.TransportFactory,
		dnsResolver:      cfg.ResolverDNS,
		defaultRateLimit: rateLimit,
		logger:           logger,
		transports:       make(map[string]*brokerTransportEntry),
		limiters:         make(map[string]*tokenBucket),
		mcpGet405Cache:   make(map[string]*mcpGet405Entry),
	}
}

// ServeHTTP routes /c/<slug>/<upstream-path> to the REST handler, /mcp/<slug> to the MCP handler,
// and /git/<slug>/<repo-path> to the Smart-HTTP Git handler.
func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if hasDuplicateFramingHeaders(r) {
		writeJSONError(w, http.StatusBadRequest, "duplicate framing headers are forbidden")
		return
	}
	switch {
	case strings.HasPrefix(r.URL.Path, mcpPathPrefix):
		b.handleMCPConnector(w, r)
	case strings.HasPrefix(r.URL.Path, gitPathPrefix):
		b.handleGitConnector(w, r)
	case strings.HasPrefix(r.URL.Path, connectorPathPrefix):
		b.handleHTTPConnector(w, r)
	default:
		writeJSONError(w, http.StatusBadRequest, "invalid connector path")
	}
}

func (b *Broker) handleHTTPConnector(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	requestID := r.Header.Get("X-Request-Id")

	slug, upstreamPath, err := ParseConnectorRequestPath(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid connector path")
		return
	}

	rawToken := extractConnectorToken(r)
	if b.auth == nil {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	capRow, err := b.auth.AuthenticateToken(r.Context(), rawToken)
	if err != nil {
		// 401: logs/metrics only, no DB audit row.
		b.logger.Warn("connector authentication failed", "slug", slug, "method", r.Method, "request_id", requestID)
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	event := AuditEvent{
		Namespace:     capRow.Namespace,
		ConnectorSlug: slug,
		CapabilityID:  capRow.ID,
		TaskID:        capRow.TaskID,
		ExecutionID:   capRow.ExecutionID,
		SandboxName:   capRow.SandboxName,
		Method:        r.Method,
		Path:          upstreamPath,
		RequestID:     requestID,
	}
	toolCtx, toolSpan := otel.Tracer("buddy-connector-gateway").Start(r.Context(), telemetry.SpanToolExecute,
		trace.WithAttributes(
			attribute.String(telemetry.AttrGenAIOperationName, "execute_tool"),
			attribute.String("gen_ai.tool.name", slug),
			attribute.String(telemetry.AttrNamespace, capRow.Namespace),
			attribute.String(telemetry.AttrSandboxName, capRow.SandboxName),
		),
	)
	r = r.WithContext(toolCtx)
	defer func() {
		var toolErr error
		if event.Decision != "" && event.Decision != DecisionAllow {
			toolErr = errors.New(event.Reason)
		}
		toolSpan.End()
		toolDur := time.Since(start)
		telemetry.RecordToolExecution("connector", slug, toolDur, toolErr)
		telemetry.RecordExecutionToolDuration(capRow.ExecutionID, toolDur)
	}()

	conn, upstreamURL, ok := b.authorizeAndResolve(r, w, capRow, &event, start)
	if !ok {
		return
	}

	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(RequestTimeout))
	outReq, authType, secretsToScrub, ok := b.buildOutboundRequest(r, w, conn, &event, start)
	if !ok {
		return
	}

	client := &http.Client{
		Transport: b.transportForHost(upstreamURL.Host),
		Timeout:   RequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	ctx, cancel := context.WithTimeout(r.Context(), RequestTimeout)
	defer cancel()
	outReq = outReq.WithContext(ctx)

	resp, err := client.Do(outReq)
	if err != nil {
		scrubbed := scrubError(err, secretsToScrub)
		b.logger.Warn("connector upstream request failed", "connector_id", conn.ID, "slug", slug, "error", scrubbed)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonUpstreamError
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	event.Decision = DecisionAllow
	event.StatusCode = resp.StatusCode
	// BytesOut stays 0 in v1 because fail-closed audit writes execute before streaming the response body.
	event.LatencyMS = int(time.Since(start).Milliseconds())
	if !b.recordAuditFailClosed(r.Context(), w, event) {
		return
	}

	copyResponseHeaders(w.Header(), resp.Header, secretsToScrub)
	if shouldScrubErrorResponse(resp.StatusCode, authType, secretsToScrub) {
		if ce := strings.TrimSpace(resp.Header.Get("Content-Encoding")); ce != "" && !strings.EqualFold(ce, "identity") {
			w.Header().Del("Content-Encoding")
			w.Header().Del("Content-Length")
			writeJSONError(w, resp.StatusCode, "upstream error")
			return
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBodyBytes))
		scrubbedBody := []byte(ScrubSecrets(string(body), secretsToScrub))
		w.Header().Del("Content-Length")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(scrubbedBody)
		return
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, MaxResponseBodyBytes))
}

func (b *Broker) authorizeAndResolve(r *http.Request, w http.ResponseWriter, capRow Capability, event *AuditEvent, start time.Time) (Connector, *url.URL, bool) {
	if b.allowsSandbox != nil && !b.allowsSandbox(r.Context(), capRow) {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonSandboxNotAllowed
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, nil, false
	}

	if b.resolver == nil {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonResolverUnavailable
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, nil, false
	}

	conn, binding, err := b.resolver.ResolveConnectorAndBinding(r.Context(), capRow.Namespace, event.ConnectorSlug, capRow)
	if err != nil {
		if errors.Is(err, ErrAccessDenied) || errors.Is(err, ErrNotFound) {
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusForbidden
			event.Reason = reasonUnboundOrDisabled
			event.LatencyMS = int(time.Since(start).Milliseconds())
			b.writeDeniedOrUnavailable(r.Context(), w, *event)
			return Connector{}, nil, false
		}
		b.logger.Error("connector lookup error", "slug", event.ConnectorSlug, "error", err)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonConnectorLookupFailed
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return Connector{}, nil, false
		}
		writeJSONError(w, http.StatusBadGateway, "upstream error")
		return Connector{}, nil, false
	}

	event.ConnectorID = conn.ID
	if !conn.Enabled || !binding.Enabled {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonConnectorBindingDisabled
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, nil, false
	}

	kind := conn.Kind
	if kind == "" {
		kind = KindHTTP
	}
	if kind != KindHTTP {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonConnectorKindMismatch
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, nil, false
	}

	if !b.policy.Evaluate(conn.Rules, binding.Rules, r.Method, event.Path) {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonPolicyDenied
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, nil, false
	}

	limitRPS := conn.RateLimitRPS
	if limitRPS <= 0 {
		limitRPS = b.defaultRateLimit
	}
	limiterKey := capRow.ExecutionID
	if limiterKey == "" {
		limiterKey = capRow.ID
	}
	if !b.allowRate(limiterKey+":"+conn.ID, limitRPS, time.Now()) {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusTooManyRequests
		event.Reason = reasonRateLimited
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return Connector{}, nil, false
		}
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return Connector{}, nil, false
	}

	upstreamURL, err := ValidateUpstreamURL(conn.UpstreamURL)
	if err != nil {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamURL
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return Connector{}, nil, false
		}
		writeJSONError(w, http.StatusBadGateway, "invalid upstream configuration")
		return Connector{}, nil, false
	}

	return conn, upstreamURL, true
}

func (b *Broker) buildOutboundRequest(r *http.Request, w http.ResponseWriter, conn Connector, event *AuditEvent, start time.Time) (*http.Request, string, []string, bool) {
	var secretsToScrub []string
	var secret *CredentialSecret
	authType := ""
	if conn.CredentialID != "" {
		if b.secrets == nil {
			event.Decision = DecisionError
			event.StatusCode = http.StatusBadGateway
			event.Reason = reasonSecretProviderUnavail
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, *event) {
				return nil, "", nil, false
			}
			writeJSONError(w, http.StatusBadGateway, "credential unavailable")
			return nil, "", nil, false
		}
		resolved, secErr := b.secrets.ResolveSecret(r.Context(), event.Namespace, conn.CredentialID)
		if secErr != nil {
			b.logger.Error("connector secret resolution failed", "connector_id", conn.ID, "error", secErr)
			event.Decision = DecisionError
			event.StatusCode = http.StatusBadGateway
			event.Reason = reasonSecretResolutionFailed
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, *event) {
				return nil, "", nil, false
			}
			writeJSONError(w, http.StatusBadGateway, "credential unavailable")
			return nil, "", nil, false
		}
		secret = &resolved
		authType = resolved.AuthType
		if resolved.Value != "" {
			secretsToScrub = append(secretsToScrub, resolved.Value)
		}
	}

	upstreamURL, urlErr := ValidateUpstreamURLForAuth(conn.UpstreamURL, authType)
	if urlErr != nil {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamURL
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return nil, "", nil, false
		}
		writeJSONError(w, http.StatusBadGateway, "invalid upstream configuration")
		return nil, "", nil, false
	}

	if containsAnySecret(event.Path, secretsToScrub) {
		event.Path = ScrubSecrets(event.Path, secretsToScrub)
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusBadRequest
		event.Reason = "invalid_path"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return nil, "", nil, false
		}
		writeJSONError(w, http.StatusBadRequest, "invalid connector path")
		return nil, "", nil, false
	}

	var reqBody io.Reader
	if r.Body != nil && r.Body != http.NoBody {
		data, readErr := io.ReadAll(io.LimitReader(r.Body, MaxRequestBodyBytes+1))
		if readErr != nil {
			writeJSONError(w, http.StatusBadRequest, "failed to read request body")
			return nil, "", nil, false
		}
		if int64(len(data)) > MaxRequestBodyBytes {
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusRequestEntityTooLarge
			event.Reason = reasonRequestBodyTooLarge
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, *event) {
				return nil, "", nil, false
			}
			writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return nil, "", nil, false
		}
		event.BytesIn = int64(len(data))
		reqBody = bytes.NewReader(data)
	}

	var targetURL string
	if secret != nil && secret.AuthType == AuthPathToken {
		targetURL = JoinUpstreamURLWithPathToken(upstreamURL, event.Path, r.URL.RawQuery, secret.Value)
	} else {
		targetURL = JoinUpstreamURL(upstreamURL, event.Path, r.URL.RawQuery)
	}
	if secret != nil && secret.AuthType == AuthQuery {
		targetURL = appendQueryParam(targetURL, secret.QueryParam, secret.Value)
	}

	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, reqBody)
	if err != nil {
		b.logger.Error("build upstream request failed", "error", scrubError(err, secretsToScrub))
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamRequest
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return nil, "", nil, false
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request error")
		return nil, "", nil, false
	}

	copyAllowedHeaders(outReq.Header, r.Header)
	if authType == AuthPathToken || authType == AuthQuery {
		outReq.Header.Set("Accept-Encoding", "identity")
	}
	outReq.Host = upstreamURL.Host
	if secret != nil {
		injectAuthHeader(outReq, *secret)
	}
	return outReq, authType, secretsToScrub, true
}

func (b *Broker) writeDeniedOrUnavailable(ctx context.Context, w http.ResponseWriter, event AuditEvent) {
	if !b.recordAuditFailClosed(ctx, w, event) {
		return
	}
	writeJSONError(w, http.StatusForbidden, accessDeniedMsg)
}

func (b *Broker) recordAuditFailClosed(ctx context.Context, w http.ResponseWriter, event AuditEvent) bool {
	if b.audit == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "audit service unavailable")
		return false
	}
	if err := b.audit.WriteAuditEvent(ctx, event); err != nil {
		b.logger.Error("connector audit write failed", "slug", event.ConnectorSlug, "error", err)
		writeJSONError(w, http.StatusServiceUnavailable, "audit service unavailable")
		return false
	}
	return true
}

func (b *Broker) transportForHost(host string) http.RoundTripper {
	now := time.Now()
	b.transportsMu.Lock()
	defer b.transportsMu.Unlock()
	if entry, ok := b.transports[host]; ok {
		entry.lastUsed = now
		return entry.rt
	}
	if len(b.transports) >= maxCachedTransports {
		var oldestHost string
		var oldestTime time.Time
		first := true
		for h, e := range b.transports {
			if first || e.lastUsed.Before(oldestTime) {
				oldestHost = h
				oldestTime = e.lastUsed
				first = false
			}
		}
		if oldestHost != "" {
			if ht, ok := b.transports[oldestHost].rt.(*http.Transport); ok {
				ht.CloseIdleConnections()
			}
			delete(b.transports, oldestHost)
		}
	}
	var tr http.RoundTripper
	if b.transportFactory != nil {
		tr = b.transportFactory(host)
	} else {
		resolver := b.dnsResolver
		tr = &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				targetHost, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				return egressgateway.DialPinnedIP(ctx, targetHost, port, resolver)
			},
			TLSHandshakeTimeout:   DialTimeout,
			ResponseHeaderTimeout: ResponseHeaderTimeout,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       60 * time.Second,
			ForceAttemptHTTP2:     false,
			// Disable HTTP/2 to avoid cross-connector connection coalescing.
			TLSNextProto: make(map[string]func(string, *tls.Conn) http.RoundTripper),
		}
	}
	b.transports[host] = &brokerTransportEntry{rt: tr, lastUsed: now}
	return tr
}

func (b *Broker) allowRate(key string, rps int, now time.Time) bool {
	if rps <= 0 {
		return true
	}
	b.limiterMu.Lock()
	defer b.limiterMu.Unlock()
	bucket, ok := b.limiters[key]
	if !ok {
		b.pruneLimitersLocked(now)
		bucket = &tokenBucket{
			tokens:     float64(rps),
			capacity:   float64(rps),
			refillRate: float64(rps),
			lastRefill: now,
			lastSeen:   now,
		}
		b.limiters[key] = bucket
	} else {
		bucket.lastSeen = now
	}
	return bucket.allow(now)
}

func (b *Broker) pruneLimitersLocked(now time.Time) {
	cutoff := now.Add(-defaultLimiterIdleTTL)
	for k, tb := range b.limiters {
		if tb.lastSeen.Before(cutoff) {
			delete(b.limiters, k)
		}
	}
	for len(b.limiters) >= maxLimiterEntries {
		var oldestKey string
		var oldestTime time.Time
		first := true
		for k, tb := range b.limiters {
			if first || tb.lastSeen.Before(oldestTime) {
				oldestKey = k
				oldestTime = tb.lastSeen
				first = false
			}
		}
		delete(b.limiters, oldestKey)
	}
}

type tokenBucket struct {
	tokens     float64
	capacity   float64
	refillRate float64
	lastRefill time.Time
	lastSeen   time.Time
}

func (tb *tokenBucket) allow(now time.Time) bool {
	elapsed := now.Sub(tb.lastRefill).Seconds()
	if elapsed > 0 {
		tb.tokens += elapsed * tb.refillRate
		if tb.tokens > tb.capacity {
			tb.tokens = tb.capacity
		}
		tb.lastRefill = now
	}
	if tb.tokens < 1 {
		return false
	}
	tb.tokens -= 1
	return true
}

func hasDuplicateFramingHeaders(r *http.Request) bool {
	if len(r.Header.Values("Content-Length")) > 1 {
		return true
	}
	if len(r.Header.Values("Transfer-Encoding")) > 1 {
		return true
	}
	if len(r.TransferEncoding) > 1 {
		return true
	}
	return false
}

func extractConnectorToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			return strings.TrimSpace(auth[7:])
		}
	}
	return strings.TrimSpace(r.Header.Get("X-Buddy-Connector-Token"))
}

func copyAllowedHeaders(dst, src http.Header) {
	for _, name := range allowedOutboundHeaders {
		for _, val := range src.Values(name) {
			dst.Add(name, val)
		}
	}
}

func copyResponseHeaders(dst, src http.Header, secretsToScrub []string) {
	for k, vals := range src {
		lower := strings.ToLower(k)
		switch lower {
		case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization",
			"te", "trailer", "transfer-encoding", "upgrade":
			continue
		}
		for _, v := range vals {
			if len(secretsToScrub) > 0 {
				v = ScrubSecrets(v, secretsToScrub)
			}
			dst.Add(k, v)
		}
	}
}

func injectAuthHeader(req *http.Request, secret CredentialSecret) {
	switch secret.AuthType {
	case AuthBearer, AuthOAuth2:
		req.Header.Set("Authorization", "Bearer "+secret.Value)
	case AuthHeader:
		req.Header.Set(secret.HeaderName, secret.Value)
	case AuthBasic:
		req.SetBasicAuth(secret.Username, secret.Value)
	case AuthQuery, AuthPathToken:
		// Applied directly to target URL before request creation.
	}
}

func appendQueryParam(rawURL, key, value string) string {
	base, rawQuery, hasQuery := strings.Cut(rawURL, "?")
	kept := make([]string, 0, 4)
	if hasQuery && rawQuery != "" {
		for _, pair := range strings.Split(rawQuery, "&") {
			if pair == "" {
				continue
			}
			rawKey, _, _ := strings.Cut(pair, "=")
			decodedKey, err := url.QueryUnescape(rawKey)
			if err != nil {
				decodedKey = rawKey
			}
			if decodedKey == key {
				continue
			}
			kept = append(kept, pair)
		}
	}
	kept = append(kept, url.QueryEscape(key)+"="+url.QueryEscape(value))
	return base + "?" + strings.Join(kept, "&")
}

// ScrubSecrets replaces any exact occurrence of raw or URL-escaped secret values with [REDACTED].
func ScrubSecrets(input string, secrets []string) string {
	candidates := expandSecretsForScrub(secrets)
	out := input
	for _, candidate := range candidates {
		out = strings.ReplaceAll(out, candidate, scrubbedMarker)
	}
	return out
}

func scrubError(err error, secrets []string) string {
	if err == nil {
		return ""
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		scrubbedURL := ScrubSecrets(urlErr.URL, secrets)
		scrubbedInner := ""
		if urlErr.Err != nil {
			scrubbedInner = ScrubSecrets(urlErr.Err.Error(), secrets)
		}
		return urlErr.Op + " " + scrubbedURL + ": " + scrubbedInner
	}
	return ScrubSecrets(err.Error(), secrets)
}

func shouldScrubErrorResponse(statusCode int, authType string, secrets []string) bool {
	if statusCode < http.StatusBadRequest || len(secrets) == 0 {
		return false
	}
	return authType == AuthPathToken || authType == AuthQuery
}

func containsAnySecret(input string, secrets []string) bool {
	for _, candidate := range expandSecretsForScrub(secrets) {
		if strings.Contains(input, candidate) {
			return true
		}
	}
	return false
}

func expandSecretsForScrub(secrets []string) []string {
	seen := make(map[string]struct{}, len(secrets)*3)
	out := make([]string, 0, len(secrets)*3)
	add := func(s string) {
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		add(secret)
		pathEsc := url.PathEscape(secret)
		add(pathEsc)
		add(strings.ToLower(pathEsc))
		queryEsc := url.QueryEscape(secret)
		add(queryEsc)
		add(strings.ToLower(queryEsc))
	}
	sort.Slice(out, func(i, j int) bool {
		return len(out[i]) > len(out[j])
	})
	return out
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
