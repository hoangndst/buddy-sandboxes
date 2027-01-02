package connectors

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	maxMCPSessionIDLen = 256
	maxMCPLastEventLen = 256
	mcpHeaderSessionID = "Mcp-Session-Id"
	mcpHeaderProtocol  = "Mcp-Protocol-Version"
	mcpHeaderLastEvtID = "Last-Event-ID"
	// minMCPSessionTTL must stay strictly above mcpSessionCacheTTL (10m)
	// in internal/gateway/platform_mcp_mcp_tools.go.
	minMCPSessionTTL = 11 * time.Minute
)

var mcpAllowedOutboundHeaders = []string{
	"Accept",
	"Content-Type",
	"User-Agent",
	"If-None-Match",
	"If-Modified-Since",
	"X-Request-Id",
	mcpHeaderProtocol,
}

func (b *Broker) handleMCPConnector(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	requestID := r.Header.Get("X-Request-Id")

	slug, err := ParseMCPRequestPath(r)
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
		Path:          "/",
		RequestID:     requestID,
	}

	if r.Method != http.MethodPost && r.Method != http.MethodGet && r.Method != http.MethodDelete {
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	conn, binding, upstreamURL, secret, authType, secretsToScrub, ok := b.authorizeAndResolveMCP(r, w, capRow, &event, start)
	if !ok {
		return
	}

	executionKey := mcpExecutionKey(capRow)

	switch r.Method {
	case http.MethodPost:
		b.handleMCPPost(w, r, capRow, conn, binding, upstreamURL, secret, authType, secretsToScrub, executionKey, &event, start)
	case http.MethodGet:
		b.handleMCPGet(w, r, capRow, conn, upstreamURL, secret, secretsToScrub, executionKey, &event, start)
	case http.MethodDelete:
		b.handleMCPDelete(w, r, conn, upstreamURL, secret, secretsToScrub, executionKey, &event, start)
	}
}

func (b *Broker) authorizeAndResolveMCP(
	r *http.Request,
	w http.ResponseWriter,
	capRow Capability,
	event *AuditEvent,
	start time.Time,
) (Connector, Binding, *url.URL, *CredentialSecret, string, []string, bool) {
	if b.allowsSandbox != nil && !b.allowsSandbox(r.Context(), capRow) {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonSandboxNotAllowed
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, Binding{}, nil, nil, "", nil, false
	}

	if b.resolver == nil {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonResolverUnavailable
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, Binding{}, nil, nil, "", nil, false
	}

	conn, binding, err := b.resolver.ResolveConnectorAndBinding(r.Context(), capRow.Namespace, event.ConnectorSlug, capRow)
	if err != nil {
		if errors.Is(err, ErrAccessDenied) || errors.Is(err, ErrNotFound) {
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusForbidden
			event.Reason = reasonUnboundOrDisabled
			event.LatencyMS = int(time.Since(start).Milliseconds())
			b.writeDeniedOrUnavailable(r.Context(), w, *event)
			return Connector{}, Binding{}, nil, nil, "", nil, false
		}
		b.logger.Error("connector lookup error", "slug", event.ConnectorSlug, "error", err)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonConnectorLookupFailed
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return Connector{}, Binding{}, nil, nil, "", nil, false
		}
		writeJSONError(w, http.StatusBadGateway, "upstream error")
		return Connector{}, Binding{}, nil, nil, "", nil, false
	}

	event.ConnectorID = conn.ID
	if !conn.Enabled || !binding.Enabled {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonConnectorBindingDisabled
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, Binding{}, nil, nil, "", nil, false
	}

	kind := conn.Kind
	if kind == "" {
		kind = KindHTTP
	}
	if kind != KindMCP {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonConnectorKindMismatch
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, Binding{}, nil, nil, "", nil, false
	}

	limitRPS := conn.RateLimitRPS
	if limitRPS <= 0 {
		limitRPS = b.defaultRateLimit
	}
	if !b.allowRate(mcpExecutionKey(capRow)+":"+conn.ID, limitRPS, time.Now()) {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusTooManyRequests
		event.Reason = reasonRateLimited
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return Connector{}, Binding{}, nil, nil, "", nil, false
		}
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return Connector{}, Binding{}, nil, nil, "", nil, false
	}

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
				return Connector{}, Binding{}, nil, nil, "", nil, false
			}
			writeJSONError(w, http.StatusBadGateway, "credential unavailable")
			return Connector{}, Binding{}, nil, nil, "", nil, false
		}
		resolved, secErr := b.secrets.ResolveSecret(r.Context(), event.Namespace, conn.CredentialID)
		if secErr != nil {
			b.logger.Error("connector secret resolution failed", "connector_id", conn.ID, "error", secErr)
			event.Decision = DecisionError
			event.StatusCode = http.StatusBadGateway
			event.Reason = reasonSecretResolutionFailed
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, *event) {
				return Connector{}, Binding{}, nil, nil, "", nil, false
			}
			writeJSONError(w, http.StatusBadGateway, "credential unavailable")
			return Connector{}, Binding{}, nil, nil, "", nil, false
		}
		secret = &resolved
		authType = resolved.AuthType
		if resolved.Value != "" {
			secretsToScrub = append(secretsToScrub, resolved.Value)
		}
	}

	upstreamURL, err := ValidateUpstreamURLForAuth(conn.UpstreamURL, authType)
	if err != nil {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamURL
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return Connector{}, Binding{}, nil, nil, "", nil, false
		}
		writeJSONError(w, http.StatusBadGateway, "invalid upstream configuration")
		return Connector{}, Binding{}, nil, nil, "", nil, false
	}

	return conn, binding, upstreamURL, secret, authType, secretsToScrub, true
}

func (b *Broker) handleMCPPost(
	w http.ResponseWriter,
	r *http.Request,
	capRow Capability,
	conn Connector,
	binding Binding,
	upstreamURL *url.URL,
	secret *CredentialSecret,
	authType string,
	secretsToScrub []string,
	executionKey string,
	event *AuditEvent,
	start time.Time,
) {
	parsed, ok := b.readAndParseMCPPost(w, r, event, start)
	if !ok {
		return
	}
	filterToolsList, ok := b.authorizeMCPMethod(w, r, capRow, conn, binding, parsed, event, start)
	if !ok {
		return
	}

	sessionID := r.Header.Get(mcpHeaderSessionID)
	if sessionID != "" {
		if !b.verifyInboundMCPSession(r.Context(), w, capRow.Namespace, conn.ID, sessionID, executionKey, event, start) {
			return
		}
	}

	totalCtx, totalCancel := context.WithTimeout(r.Context(), MCPSSETotalTimeout)
	defer totalCancel()
	idleCtx, resetIdle, stopIdle := newIdleTimeoutContext(totalCtx, RequestTimeout)
	defer stopIdle()

	outReq, err := buildMCPOutboundRequest(idleCtx, http.MethodPost, upstreamURL, r.URL.RawQuery, r.Header, bytes.NewReader(parsed.RemarshaledBody), secret, sessionID, "")
	if err != nil {
		b.logger.Error("build mcp upstream request failed", "error", scrubError(err, secretsToScrub))
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamRequest
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request error")
		return
	}

	resp, err := b.mcpHTTPClient(upstreamURL.Host).Do(outReq)
	if err != nil {
		scrubbed := scrubError(err, secretsToScrub)
		b.logger.Warn("mcp upstream request failed", "connector_id", conn.ID, "slug", event.ConnectorSlug, "error", scrubbed)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonUpstreamError
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if !b.checkMCPResponseContentEncoding(r.Context(), w, resp, event, start) {
		return
	}

	if !b.captureUpstreamMCPSession(r.Context(), w, capRow, conn.ID, executionKey, resp.Header.Get(mcpHeaderSessionID), event, start) {
		return
	}

	b.writeMCPPostResponse(w, r, resp, parsed, filterToolsList, conn, binding, authType, secretsToScrub, resetIdle, event, start)
}

func (b *Broker) readAndParseMCPPost(w http.ResponseWriter, r *http.Request, event *AuditEvent, start time.Time) (parsedMCPRequest, bool) {
	if ce := strings.TrimSpace(r.Header.Get("Content-Encoding")); ce != "" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "content encoding is not supported")
		return parsedMCPRequest{}, false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(mediaType, "application/json") {
		writeJSONError(w, http.StatusUnsupportedMediaType, "content-type must be application/json")
		return parsedMCPRequest{}, false
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, MaxMCPRequestBodyBytes+1))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return parsedMCPRequest{}, false
	}
	if int64(len(bodyBytes)) > MaxMCPRequestBodyBytes {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusRequestEntityTooLarge
		event.Reason = reasonRequestBodyTooLarge
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return parsedMCPRequest{}, false
		}
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return parsedMCPRequest{}, false
	}
	event.BytesIn = int64(len(bodyBytes))

	parsed, err := parseAndRemarshalMCPRequest(bodyBytes)
	if err != nil {
		switch {
		case errors.Is(err, errBatchNotSupported):
			writeJSONError(w, http.StatusBadRequest, errBatchNotSupported.Error())
		case errors.Is(err, errDuplicateJSONKey):
			writeJSONError(w, http.StatusBadRequest, errDuplicateJSONKey.Error())
		default:
			writeJSONError(w, http.StatusBadRequest, "invalid JSON-RPC request")
		}
		return parsedMCPRequest{}, false
	}
	return parsed, true
}

func (b *Broker) authorizeMCPMethod(
	w http.ResponseWriter,
	r *http.Request,
	capRow Capability,
	conn Connector,
	binding Binding,
	parsed parsedMCPRequest,
	event *AuditEvent,
	start time.Time,
) (bool, bool) {
	if !isAllowedMCPMethod(parsed.Method) {
		event.Method = "MCP " + sanitizeAuditPathSegment(parsed.Method)
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusOK
		event.Reason = "mcp_method_denied"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return false, false
		}
		writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorMethodNotAllowed, "method not allowed"))
		return false, false
	}

	if parsed.Method == mcpMethodToolsCall {
		event.Method = "MCP " + mcpMethodToolsCall
		event.Path = "/tools/" + sanitizeAuditPathSegment(parsed.ToolName)
		decision := EvaluateToolPolicyDecision(conn.AllowedTools, binding.AllowedTools, parsed.ToolName)
		switch decision {
		case EffectAllow:
			return false, true
		case EffectAsk:
			return false, b.awaitToolApproval(w, r, capRow, conn, parsed, event, start)
		default:
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusOK
			event.Reason = "tool_denied"
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, *event) {
				return false, false
			}
			writeJSONRPCPayload(w, jsonRPCErrorPayload(parsed.ID, jsonRPCErrorToolDenied, "tool access denied"))
			return false, false
		}
	}

	event.Method = "MCP " + parsed.Method
	return parsed.Method == mcpMethodToolsList, true
}

func (b *Broker) writeMCPPostResponse(
	w http.ResponseWriter,
	r *http.Request,
	resp *http.Response,
	parsed parsedMCPRequest,
	filterToolsList bool,
	conn Connector,
	binding Binding,
	authType string,
	secretsToScrub []string,
	resetIdle func(time.Duration),
	event *AuditEvent,
	start time.Time,
) {
	respMediaType, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mediaErr != nil {
		respMediaType = ""
	}
	isJSON := strings.EqualFold(respMediaType, "application/json")
	isSSE := strings.EqualFold(respMediaType, "text/event-stream")

	if filterToolsList && !isJSON && !isSSE {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = "unexpected_content_type"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "unexpected upstream content type")
		return
	}

	if isSSE {
		event.Decision = DecisionAllow
		event.StatusCode = resp.StatusCode
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		resetIdle(MCPSSEIdleTimeout)
		b.streamMCPSSE(w, resp, filterToolsList, conn.AllowedTools, binding.AllowedTools, secretsToScrub, func() {
			resetIdle(MCPSSEIdleTimeout)
		})
		return
	}

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxMCPJSONResponseBytes+1))
	if readErr != nil {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = "upstream_read_failed"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	if int64(len(respBody)) > MaxMCPJSONResponseBytes {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = "response_too_large"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream response too large")
		return
	}

	if filterToolsList && isJSON && resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		filtered, _, filterErr := filterToolsListJSON(respBody, parsed.CanonicalID, conn.AllowedTools, binding.AllowedTools)
		if filterErr != nil {
			event.Decision = DecisionError
			event.StatusCode = http.StatusBadGateway
			event.Reason = "response_filter_failed"
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, *event) {
				return
			}
			writeJSONError(w, http.StatusBadGateway, "upstream response error")
			return
		}
		respBody = filtered
	}

	if resp.StatusCode >= http.StatusBadRequest && len(secretsToScrub) > 0 && (authType == AuthPathToken || authType == AuthQuery || containsAnySecret(string(respBody), secretsToScrub)) {
		respBody = []byte(ScrubSecrets(string(respBody), secretsToScrub))
	}

	event.Decision = DecisionAllow
	event.StatusCode = resp.StatusCode
	event.LatencyMS = int(time.Since(start).Milliseconds())
	if !b.recordAuditFailClosed(r.Context(), w, *event) {
		return
	}

	copyResponseHeaders(w.Header(), resp.Header, secretsToScrub)
	w.Header().Del("Content-Length")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

func (b *Broker) handleMCPGet(
	w http.ResponseWriter,
	r *http.Request,
	capRow Capability,
	conn Connector,
	upstreamURL *url.URL,
	secret *CredentialSecret,
	secretsToScrub []string,
	executionKey string,
	event *AuditEvent,
	start time.Time,
) {
	sessionID := r.Header.Get(mcpHeaderSessionID)
	if sessionID != "" {
		if !b.verifyInboundMCPSession(r.Context(), w, capRow.Namespace, conn.ID, sessionID, executionKey, event, start) {
			return
		}
	}

	lastEventID := r.Header.Get(mcpHeaderLastEvtID)
	if !isValidMCPHeaderToken(lastEventID, maxMCPLastEventLen) {
		lastEventID = ""
	}

	cacheKey := mcpGet405CacheKey(conn.ID, upstreamURL)
	if b.isMCPGet405Cached(cacheKey, time.Now()) {
		event.Decision = DecisionAllow
		event.StatusCode = http.StatusMethodNotAllowed
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		w.Header().Set("Allow", "POST, DELETE")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	totalCtx, totalCancel := context.WithTimeout(r.Context(), MCPSSETotalTimeout)
	defer totalCancel()
	idleCtx, resetIdle, stopIdle := newIdleTimeoutContext(totalCtx, MCPSSEIdleTimeout)
	defer stopIdle()

	outReq, err := buildMCPOutboundRequest(idleCtx, http.MethodGet, upstreamURL, r.URL.RawQuery, r.Header, nil, secret, sessionID, lastEventID)
	if err != nil {
		b.logger.Error("build mcp get request failed", "error", scrubError(err, secretsToScrub))
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamRequest
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request error")
		return
	}

	resp, err := b.mcpHTTPClient(upstreamURL.Host).Do(outReq)
	if err != nil {
		scrubbed := scrubError(err, secretsToScrub)
		b.logger.Warn("mcp upstream get failed", "connector_id", conn.ID, "slug", event.ConnectorSlug, "error", scrubbed)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonUpstreamError
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if !b.checkMCPResponseContentEncoding(r.Context(), w, resp, event, start) {
		return
	}

	if !b.captureUpstreamMCPSession(r.Context(), w, capRow, conn.ID, executionKey, resp.Header.Get(mcpHeaderSessionID), event, start) {
		return
	}

	if resp.StatusCode == http.StatusMethodNotAllowed {
		b.cacheMCPGet405(cacheKey, time.Now())
	}

	if resp.StatusCode >= http.StatusBadRequest {
		b.writeMCPBufferedErrorResponse(r.Context(), w, resp, secretsToScrub, event, start)
		return
	}

	event.Decision = DecisionAllow
	event.StatusCode = resp.StatusCode
	event.LatencyMS = int(time.Since(start).Milliseconds())
	if !b.recordAuditFailClosed(r.Context(), w, *event) {
		return
	}

	resetIdle(MCPSSEIdleTimeout)
	b.streamMCPSSE(w, resp, false, nil, nil, secretsToScrub, func() {
		resetIdle(MCPSSEIdleTimeout)
	})
}

func (b *Broker) handleMCPDelete(
	w http.ResponseWriter,
	r *http.Request,
	conn Connector,
	upstreamURL *url.URL,
	secret *CredentialSecret,
	secretsToScrub []string,
	executionKey string,
	event *AuditEvent,
	start time.Time,
) {
	sessionID := r.Header.Get(mcpHeaderSessionID)
	if sessionID == "" {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonSessionNotOwned
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return
	}
	if !b.verifyInboundMCPSession(r.Context(), w, event.Namespace, conn.ID, sessionID, executionKey, event, start) {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), RequestTimeout)
	defer cancel()

	outReq, err := buildMCPOutboundRequest(ctx, http.MethodDelete, upstreamURL, r.URL.RawQuery, r.Header, nil, secret, sessionID, "")
	if err != nil {
		b.logger.Error("build mcp delete request failed", "error", scrubError(err, secretsToScrub))
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamRequest
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request error")
		return
	}

	resp, err := b.mcpHTTPClient(upstreamURL.Host).Do(outReq)
	if err != nil {
		scrubbed := scrubError(err, secretsToScrub)
		b.logger.Warn("mcp upstream delete failed", "connector_id", conn.ID, "slug", event.ConnectorSlug, "error", scrubbed)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonUpstreamError
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if !b.checkMCPResponseContentEncoding(r.Context(), w, resp, event, start) {
		return
	}

	if b.mcpSessions != nil {
		if revErr := b.mcpSessions.RevokeMCPSession(r.Context(), event.Namespace, conn.ID, sessionID, executionKey); revErr != nil {
			b.logger.Error("mcp session revoke failed", "connector_id", conn.ID, "error", revErr)
		}
	}

	if resp.StatusCode >= http.StatusBadRequest {
		b.writeMCPBufferedErrorResponse(r.Context(), w, resp, secretsToScrub, event, start)
		return
	}

	event.Decision = DecisionAllow
	event.StatusCode = resp.StatusCode
	event.LatencyMS = int(time.Since(start).Milliseconds())
	if !b.recordAuditFailClosed(r.Context(), w, *event) {
		return
	}

	copyResponseHeaders(w.Header(), resp.Header, secretsToScrub)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, MaxMCPJSONResponseBytes))
}

func (b *Broker) streamMCPSSE(
	w http.ResponseWriter,
	resp *http.Response,
	filterToolsList bool,
	connRules, bindingRules []ToolRule,
	secretsToScrub []string,
	onRead func(),
) {
	copyResponseHeaders(w.Header(), resp.Header, secretsToScrub)
	w.Header().Del("Content-Length")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(resp.StatusCode)

	flusher, canFlush := w.(http.Flusher)
	if canFlush {
		flusher.Flush()
	}

	br := bufio.NewReaderSize(resp.Body, 64*1024)
	for {
		ev, trailingEOF, err := readSSEEvent(br, MaxMCPSSEEventBytes, onRead)
		if err != nil {
			if errors.Is(err, errSSEEventTooLarge) {
				b.logger.Warn("mcp sse event exceeded max size")
			} else if !errors.Is(err, io.EOF) {
				b.logger.Warn("mcp sse read failed", "error", scrubError(err, secretsToScrub))
			}
			return
		}

		var out []byte
		if filterToolsList && ev.hasData {
			joined := strings.Join(ev.dataLines, "\n")
			filtered, _, filterErr := filterToolsListJSON([]byte(joined), "", connRules, bindingRules)
			if filterErr != nil {
				b.logger.Warn("mcp sse tools/list filter failed closed", "error", filterErr)
				return
			}
			out = formatSSEEvent(ev.metaLines, string(filtered))
		} else {
			out = formatRawSSEEvent(ev.rawLines)
		}

		if _, wErr := w.Write(out); wErr != nil {
			return
		}
		if canFlush {
			flusher.Flush()
		}
		if trailingEOF {
			return
		}
	}
}

func (b *Broker) checkMCPResponseContentEncoding(
	ctx context.Context,
	w http.ResponseWriter,
	resp *http.Response,
	event *AuditEvent,
	start time.Time,
) bool {
	if hasUnsupportedContentEncoding(resp.Header) {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = "unsupported_content_encoding"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(ctx, w, *event) {
			return false
		}
		writeJSONError(w, http.StatusBadGateway, "unsupported upstream content encoding")
		return false
	}
	return true
}

func hasUnsupportedContentEncoding(h http.Header) bool {
	for _, v := range h.Values("Content-Encoding") {
		for _, part := range strings.Split(v, ",") {
			ce := strings.TrimSpace(part)
			if ce != "" && !strings.EqualFold(ce, "identity") {
				return true
			}
		}
	}
	return false
}

func (b *Broker) writeMCPBufferedErrorResponse(
	ctx context.Context,
	w http.ResponseWriter,
	resp *http.Response,
	secretsToScrub []string,
	event *AuditEvent,
	start time.Time,
) {
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBodyBytes+1))
	if readErr != nil {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = "upstream_read_failed"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(ctx, w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request failed")
		return
	}
	if int64(len(body)) > MaxResponseBodyBytes {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = "response_too_large"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(ctx, w, *event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream response too large")
		return
	}
	if len(secretsToScrub) > 0 {
		body = []byte(ScrubSecrets(string(body), secretsToScrub))
	}

	event.Decision = DecisionAllow
	event.StatusCode = resp.StatusCode
	event.LatencyMS = int(time.Since(start).Milliseconds())
	if !b.recordAuditFailClosed(ctx, w, *event) {
		return
	}

	copyResponseHeaders(w.Header(), resp.Header, secretsToScrub)
	w.Header().Del("Content-Length")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}

func (b *Broker) verifyInboundMCPSession(
	ctx context.Context,
	w http.ResponseWriter,
	namespace, connectorID, sessionID, executionKey string,
	event *AuditEvent,
	start time.Time,
) bool {
	if !isValidMCPHeaderToken(sessionID, maxMCPSessionIDLen) || b.mcpSessions == nil {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonSessionNotOwned
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(ctx, w, *event)
		return false
	}
	owned, err := b.mcpSessions.VerifyMCPSession(ctx, namespace, connectorID, sessionID, executionKey)
	if err != nil {
		b.logger.Error("mcp session verify failed", "connector_id", connectorID, "error", err)
		event.Decision = DecisionError
		event.StatusCode = http.StatusServiceUnavailable
		event.Reason = "session_verify_failed"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(ctx, w, *event) {
			return false
		}
		writeJSONError(w, http.StatusServiceUnavailable, "session store unavailable")
		return false
	}
	if !owned {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonSessionNotOwned
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(ctx, w, *event)
		return false
	}
	return true
}

func (b *Broker) captureUpstreamMCPSession(
	ctx context.Context,
	w http.ResponseWriter,
	capRow Capability,
	connectorID, executionKey, sessionID string,
	event *AuditEvent,
	start time.Time,
) bool {
	if sessionID == "" {
		return true
	}
	if !isValidMCPHeaderToken(sessionID, maxMCPSessionIDLen) {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = "invalid_session_id"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(ctx, w, *event) {
			return false
		}
		writeJSONError(w, http.StatusBadGateway, "invalid upstream session header")
		return false
	}
	if b.mcpSessions == nil {
		event.Decision = DecisionError
		event.StatusCode = http.StatusServiceUnavailable
		event.Reason = "session_store_unavailable"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(ctx, w, *event) {
			return false
		}
		writeJSONError(w, http.StatusServiceUnavailable, "session store unavailable")
		return false
	}
	// Keep session ownership alive long enough for gateway session reuse even when
	// individual per-call capability tokens are short-lived (each request still
	// requires an active, unrevoked bconn_ token).
	sessionExpiresAt := capRow.ExpiresAt
	if minExpiry := time.Now().UTC().Add(minMCPSessionTTL); sessionExpiresAt.Before(minExpiry) {
		sessionExpiresAt = minExpiry
	}
	if err := b.mcpSessions.UpsertMCPSession(ctx, capRow.Namespace, connectorID, sessionID, executionKey, sessionExpiresAt); err != nil {
		reason := "session_persist_failed"
		if errors.Is(err, ErrMCPSessionCollision) {
			reason = "session_collision"
		}
		b.logger.Warn("mcp session capture failed", "connector_id", connectorID, "reason", reason, "error", err)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reason
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(ctx, w, *event) {
			return false
		}
		writeJSONError(w, http.StatusBadGateway, "upstream session rejected")
		return false
	}
	return true
}

func mcpGet405CacheKey(connectorID string, upstreamURL *url.URL) string {
	id := strings.TrimSpace(connectorID)
	normalizedURL := ""
	if upstreamURL != nil {
		normalized := *upstreamURL
		normalized.User = nil
		normalized.RawQuery = ""
		normalized.Fragment = ""
		normalizedURL = normalized.String()
	}
	if id != "" {
		if normalizedURL == "" {
			return id
		}
		return id + "\x00" + normalizedURL
	}
	return normalizedURL
}

func (b *Broker) isMCPGet405Cached(key string, now time.Time) bool {
	b.mcpGet405Mu.Lock()
	defer b.mcpGet405Mu.Unlock()
	entry, ok := b.mcpGet405Cache[key]
	if !ok {
		return false
	}
	if !now.Before(entry.expiresAt) {
		delete(b.mcpGet405Cache, key)
		return false
	}
	entry.lastUsed = now
	return true
}

func (b *Broker) cacheMCPGet405(key string, now time.Time) {
	b.mcpGet405Mu.Lock()
	defer b.mcpGet405Mu.Unlock()
	if b.mcpGet405Cache == nil {
		b.mcpGet405Cache = make(map[string]*mcpGet405Entry)
	}
	if entry, ok := b.mcpGet405Cache[key]; ok {
		entry.expiresAt = now.Add(mcpGet405CacheTTL)
		entry.lastUsed = now
		return
	}
	for k, e := range b.mcpGet405Cache {
		if !now.Before(e.expiresAt) {
			delete(b.mcpGet405Cache, k)
		}
	}
	if len(b.mcpGet405Cache) >= maxCachedMCPGet405 {
		var oldestKey string
		var oldestTime time.Time
		first := true
		for k, e := range b.mcpGet405Cache {
			if first || e.lastUsed.Before(oldestTime) {
				oldestKey = k
				oldestTime = e.lastUsed
				first = false
			}
		}
		if oldestKey != "" {
			delete(b.mcpGet405Cache, oldestKey)
		}
	}
	b.mcpGet405Cache[key] = &mcpGet405Entry{
		expiresAt: now.Add(mcpGet405CacheTTL),
		lastUsed:  now,
	}
}

func (b *Broker) mcpHTTPClient(host string) *http.Client {
	return &http.Client{
		Transport: b.transportForHost(host),
		Timeout:   0,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func buildMCPOutboundRequest(
	ctx context.Context,
	method string,
	upstreamURL *url.URL,
	rawQuery string,
	srcHeaders http.Header,
	body io.Reader,
	secret *CredentialSecret,
	verifiedSessionID string,
	validatedLastEventID string,
) (*http.Request, error) {
	var targetURL string
	if secret != nil && secret.AuthType == AuthPathToken {
		targetURL = JoinUpstreamURLWithPathToken(upstreamURL, "", rawQuery, secret.Value)
		if !strings.HasSuffix(upstreamURL.Path, "/") {
			targetURL = strings.TrimSuffix(targetURL, "/")
			if rawQuery != "" {
				base, _, _ := strings.Cut(targetURL, "?")
				targetURL = strings.TrimSuffix(base, "/") + "?" + rawQuery
			}
		}
	} else {
		target := url.URL{
			Scheme:   upstreamURL.Scheme,
			Host:     upstreamURL.Host,
			Path:     upstreamURL.Path,
			RawQuery: rawQuery,
		}
		targetURL = target.String()
	}
	if secret != nil && secret.AuthType == AuthQuery {
		targetURL = appendQueryParam(targetURL, secret.QueryParam, secret.Value)
	}

	outReq, err := http.NewRequestWithContext(ctx, method, targetURL, body)
	if err != nil {
		return nil, err
	}
	for _, name := range mcpAllowedOutboundHeaders {
		for _, val := range srcHeaders.Values(name) {
			outReq.Header.Add(name, val)
		}
	}
	outReq.Header.Set("Accept-Encoding", "identity")
	if verifiedSessionID != "" {
		outReq.Header.Set(mcpHeaderSessionID, verifiedSessionID)
	}
	if method == http.MethodGet && validatedLastEventID != "" {
		outReq.Header.Set(mcpHeaderLastEvtID, validatedLastEventID)
	}
	outReq.Host = upstreamURL.Host
	if secret != nil {
		injectAuthHeader(outReq, *secret)
	}
	return outReq, nil
}

func mcpExecutionKey(capRow Capability) string {
	if capRow.ExecutionID != "" {
		return capRow.ExecutionID
	}
	return capRow.ID
}

func isValidMCPHeaderToken(val string, maxLen int) bool {
	if val == "" || len(val) > maxLen {
		return false
	}
	for i := 0; i < len(val); i++ {
		c := val[i]
		if c <= 0x20 || c >= 0x7f {
			return false
		}
	}
	return true
}

func writeJSONRPCPayload(w http.ResponseWriter, payload []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func newIdleTimeoutContext(parent context.Context, initial time.Duration) (context.Context, func(time.Duration), func()) {
	ctx, cancel := context.WithCancel(parent)
	var mu sync.Mutex
	stopped := false
	timer := time.AfterFunc(initial, cancel)
	reset := func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		if stopped {
			return
		}
		timer.Reset(d)
	}
	stop := func() {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
		timer.Stop()
		cancel()
	}
	return ctx, reset, stop
}
