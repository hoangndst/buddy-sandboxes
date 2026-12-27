package connectors

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	MaxGitRequestBodyBytes     = 32 << 20 // 32 MiB
	MaxGitResponseBodyBytes    = 64 << 20 // 64 MiB
	GitRequestTimeout          = 5 * time.Minute
	reasonResponseBodyTooLarge = "response_body_too_large"
)

var gitAllowedOutboundHeaders = []string{
	"Content-Type",
	"Accept",
	"Accept-Encoding",
	"Git-Protocol",
	"User-Agent",
}

func (b *Broker) handleGitConnector(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	requestID := r.Header.Get("X-Request-Id")

	gitReq, err := ParseGitRequestPath(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid git connector path")
		return
	}

	rawToken := extractConnectorToken(r)
	if b.auth == nil {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	capRow, err := b.auth.AuthenticateToken(r.Context(), rawToken)
	if err != nil {
		b.logger.Warn("connector authentication failed", "slug", gitReq.Slug, "method", r.Method, "request_id", requestID)
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	event := AuditEvent{
		Namespace:     capRow.Namespace,
		ConnectorSlug: gitReq.Slug,
		CapabilityID:  capRow.ID,
		TaskID:        capRow.TaskID,
		ExecutionID:   capRow.ExecutionID,
		SandboxName:   capRow.SandboxName,
		Method:        r.Method,
		Path:          gitReq.RepoPath,
		RequestID:     requestID,
	}

	conn, ok := b.authorizeAndResolveGit(r, w, capRow, gitReq, &event, start)
	if !ok {
		return
	}

	outReq, upstreamURL, secretsToScrub, ok := b.buildGitOutboundRequest(r, w, conn, gitReq, &event, start)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), GitRequestTimeout)
	defer cancel()
	outReq = outReq.WithContext(ctx)

	client := &http.Client{
		Transport: b.transportForHost(upstreamURL.Host),
		Timeout:   GitRequestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	resp, err := client.Do(outReq)
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusRequestEntityTooLarge
			event.Reason = reasonRequestBodyTooLarge
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, event) {
				return
			}
			writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		scrubbed := scrubError(err, secretsToScrub)
		b.logger.Warn("git connector upstream request failed", "connector_id", conn.ID, "slug", gitReq.Slug, "error", scrubbed)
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

	if resp.ContentLength > MaxGitResponseBodyBytes {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonResponseBodyTooLarge
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, event) {
			return
		}
		writeJSONError(w, http.StatusBadGateway, "upstream response too large")
		return
	}

	event.Decision = DecisionAllow
	event.StatusCode = resp.StatusCode
	event.LatencyMS = int(time.Since(start).Milliseconds())
	if !b.recordAuditFailClosed(r.Context(), w, event) {
		return
	}

	copyResponseHeaders(w.Header(), resp.Header, secretsToScrub)
	if shouldScrubGitErrorResponse(resp.StatusCode, secretsToScrub) {
		if hasUnsupportedContentEncoding(resp.Header) {
			w.Header().Del("Content-Encoding")
			w.Header().Del("Content-Length")
			writeJSONError(w, resp.StatusCode, "upstream error")
			return
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, MaxGitResponseBodyBytes))
		scrubbedBody := []byte(ScrubSecrets(string(body), secretsToScrub))
		w.Header().Del("Content-Length")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(scrubbedBody)
		return
	}
	w.Header().Del("Content-Length")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, MaxGitResponseBodyBytes))
}

func (b *Broker) authorizeAndResolveGit(
	r *http.Request,
	w http.ResponseWriter,
	capRow Capability,
	gitReq GitRequest,
	event *AuditEvent,
	start time.Time,
) (Connector, bool) {
	if b.allowsSandbox != nil && !b.allowsSandbox(r.Context(), capRow) {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonSandboxNotAllowed
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, false
	}

	if b.resolver == nil {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonResolverUnavailable
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, false
	}

	conn, binding, err := b.resolver.ResolveConnectorAndBinding(r.Context(), capRow.Namespace, gitReq.Slug, capRow)
	if err != nil {
		if errors.Is(err, ErrAccessDenied) || errors.Is(err, ErrNotFound) {
			event.Decision = DecisionDeny
			event.StatusCode = http.StatusForbidden
			event.Reason = reasonUnboundOrDisabled
			event.LatencyMS = int(time.Since(start).Milliseconds())
			b.writeDeniedOrUnavailable(r.Context(), w, *event)
			return Connector{}, false
		}
		b.logger.Error("connector lookup error", "slug", gitReq.Slug, "error", err)
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonConnectorLookupFailed
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return Connector{}, false
		}
		writeJSONError(w, http.StatusBadGateway, "upstream error")
		return Connector{}, false
	}

	event.ConnectorID = conn.ID
	if !conn.Enabled || !binding.Enabled {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonConnectorBindingDisabled
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, false
	}

	kind := conn.Kind
	if kind == "" {
		kind = KindHTTP
	}
	if kind != KindGit {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonConnectorKindMismatch
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, false
	}

	// Enforce policy on both the request path and the normalized Git service path.
	// This ensures read-only rules that allow GET /repo/info/refs and POST /repo/git-upload-pack
	// block pushes on GET /repo/info/refs?service=git-receive-pack as well as POST /repo/git-receive-pack.
	if !b.policy.Evaluate(conn.Rules, binding.Rules, r.Method, gitReq.RepoPath) {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonPolicyDenied
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, false
	}
	if gitReq.ServicePath != gitReq.RepoPath && !b.policy.Evaluate(conn.Rules, binding.Rules, http.MethodPost, gitReq.ServicePath) {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusForbidden
		event.Reason = reasonPolicyDenied
		event.LatencyMS = int(time.Since(start).Milliseconds())
		b.writeDeniedOrUnavailable(r.Context(), w, *event)
		return Connector{}, false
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
			return Connector{}, false
		}
		writeJSONError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return Connector{}, false
	}

	if _, err := ValidateUpstreamURL(conn.UpstreamURL); err != nil {
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamURL
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return Connector{}, false
		}
		writeJSONError(w, http.StatusBadGateway, "invalid upstream configuration")
		return Connector{}, false
	}

	return conn, true
}

func (b *Broker) buildGitOutboundRequest(
	r *http.Request,
	w http.ResponseWriter,
	conn Connector,
	gitReq GitRequest,
	event *AuditEvent,
	start time.Time,
) (*http.Request, *url.URL, []string, bool) {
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
				return nil, nil, nil, false
			}
			writeJSONError(w, http.StatusBadGateway, "credential unavailable")
			return nil, nil, nil, false
		}
		resolved, secErr := b.secrets.ResolveSecret(r.Context(), event.Namespace, conn.CredentialID)
		if secErr != nil {
			b.logger.Error("connector secret resolution failed", "connector_id", conn.ID, "error", secErr)
			event.Decision = DecisionError
			event.StatusCode = http.StatusBadGateway
			event.Reason = reasonSecretResolutionFailed
			event.LatencyMS = int(time.Since(start).Milliseconds())
			if !b.recordAuditFailClosed(r.Context(), w, *event) {
				return nil, nil, nil, false
			}
			writeJSONError(w, http.StatusBadGateway, "credential unavailable")
			return nil, nil, nil, false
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
			return nil, nil, nil, false
		}
		writeJSONError(w, http.StatusBadGateway, "invalid upstream configuration")
		return nil, nil, nil, false
	}

	if containsAnySecret(event.Path, secretsToScrub) {
		event.Path = ScrubSecrets(event.Path, secretsToScrub)
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusBadRequest
		event.Reason = "invalid_path"
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return nil, nil, nil, false
		}
		writeJSONError(w, http.StatusBadRequest, "invalid git connector path")
		return nil, nil, nil, false
	}

	if r.ContentLength > MaxGitRequestBodyBytes {
		event.Decision = DecisionDeny
		event.StatusCode = http.StatusRequestEntityTooLarge
		event.Reason = reasonRequestBodyTooLarge
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return nil, nil, nil, false
		}
		writeJSONError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return nil, nil, nil, false
	}

	var reqBody io.Reader
	if r.Body != nil && r.Body != http.NoBody {
		reqBody = http.MaxBytesReader(w, r.Body, MaxGitRequestBodyBytes)
		if r.ContentLength > 0 {
			event.BytesIn = r.ContentLength
		}
	}

	var targetURL string
	if secret != nil && secret.AuthType == AuthPathToken {
		targetURL = JoinUpstreamURLWithPathToken(upstreamURL, gitReq.RepoPath, r.URL.RawQuery, secret.Value)
	} else {
		targetURL = JoinUpstreamURL(upstreamURL, gitReq.RepoPath, r.URL.RawQuery)
	}
	if secret != nil && secret.AuthType == AuthQuery {
		targetURL = appendQueryParam(targetURL, secret.QueryParam, secret.Value)
	}

	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, reqBody)
	if err != nil {
		b.logger.Error("build git upstream request failed", "error", scrubError(err, secretsToScrub))
		event.Decision = DecisionError
		event.StatusCode = http.StatusBadGateway
		event.Reason = reasonInvalidUpstreamRequest
		event.LatencyMS = int(time.Since(start).Milliseconds())
		if !b.recordAuditFailClosed(r.Context(), w, *event) {
			return nil, nil, nil, false
		}
		writeJSONError(w, http.StatusBadGateway, "upstream request error")
		return nil, nil, nil, false
	}

	copyGitAllowedHeaders(outReq.Header, r.Header)
	if r.Method == http.MethodPost {
		for _, v := range r.Header.Values("Content-Encoding") {
			ce := strings.TrimSpace(v)
			if strings.EqualFold(ce, "gzip") || strings.EqualFold(ce, "identity") {
				outReq.Header.Add("Content-Encoding", ce)
			}
		}
	}
	if authType == AuthPathToken || authType == AuthQuery {
		outReq.Header.Set("Accept-Encoding", "identity")
	}
	outReq.Host = upstreamURL.Host
	if secret != nil {
		injectAuthHeader(outReq, *secret)
	}
	return outReq, upstreamURL, secretsToScrub, true
}

func copyGitAllowedHeaders(dst, src http.Header) {
	for _, name := range gitAllowedOutboundHeaders {
		for _, val := range src.Values(name) {
			dst.Add(name, val)
		}
	}
}

func shouldScrubGitErrorResponse(statusCode int, secrets []string) bool {
	return statusCode >= http.StatusBadRequest && len(secrets) > 0
}
