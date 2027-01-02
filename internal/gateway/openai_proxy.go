package gateway

import (
	"bytes"
	"container/list"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/controlplane"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	"github.com/klauspost/compress/zstd"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const (
	maxCompressedProviderBody   = 512 << 10
	maxProviderBody             = 32 << 20
	maxProviderResponse         = 16 << 20
	defaultReservedOutputTokens = 8192
	maxProviderOutputTokens     = 1_000_000
	mediaImageRefTokenEstimate  = int64(16_384)
	mediaFileRefTokenEstimate   = int64(65_536)
	providerRequestTimeout      = 15 * time.Minute
	providerProbeTimeout        = 4 * time.Second
	providerResponseHeaderLimit = 60 * time.Second
	buddyAPISubject             = "buddy-api"
	providerAuthTypeBearer      = "bearer"
	providerJSONContentType     = "application/json"
	providerStatusUnknown       = "unknown"
	providerStatusAccepted      = "accepted"
	providerStatusSupported     = "supported"
	errInvalidProviderRequest   = "Invalid provider request"
	openAIResponsesSubpath      = "/responses"
	openAIChatSubpath           = "/chat/completions"
	openAICompletionsSubpath    = "/completions"
	openAIEmbeddingsSubpath     = "/embeddings"
	openAIModerationsSubpath    = "/moderations"
	chatTokenCacheTTL           = 15 * time.Minute
	chatTokenCacheMaxEntries    = 1024
	maxChatErrorProbeBytes      = 64 << 10
)

// OpenAIProxyConfig configures the fixed-origin provider broker.
type OpenAIProxyConfig struct {
	HMACSecret      []byte
	ProxyAddr       string
	SystemNamespace string
	Store           *CredentialSessionStore
	SandboxState    SandboxAuthorizer
	Transport       http.RoundTripper
	BudgetEnforcer  *BudgetEnforcer
}

// ProviderConnectionResult reports which OpenAI-compatible endpoints responded to a credential probe.
type ProviderConnectionResult struct {
	Connection         string `json:"connection"`
	Authentication     string `json:"authentication"`
	ChatCompletions    string `json:"chatCompletions"`
	ResponsesAPI       string `json:"responsesApi"`
	RecommendedAPIMode string `json:"recommendedApiMode,omitempty"`
}

// SandboxAuthorizer binds a credential session to the current Kubernetes Sandbox state.
type SandboxAuthorizer interface {
	Allows(namespace, name, creationID string) bool
	Ready() bool
}

type openAIProxy struct {
	store           *CredentialSessionStore
	secret          []byte
	systemNamespace string
	client          *http.Client
	sandboxState    SandboxAuthorizer
	chatTokenCache  *chatTokenParamCache
	budgetMu        sync.RWMutex
	budget          *BudgetEnforcer
}

// NewOpenAIProxy creates a provider handler that forwards OpenAI-compatible endpoints.
func NewOpenAIProxy(cfg OpenAIProxyConfig) (http.Handler, error) {
	if cfg.Store == nil {
		return nil, errors.New("credential session store is required")
	}
	if cfg.SandboxState == nil {
		return nil, errors.New("Sandbox state cache is required")
	}
	if len(cfg.HMACSecret) < 32 {
		return nil, errors.New("egress gateway HMAC secret must contain at least 32 bytes")
	}
	cpCfg := controlplane.LoadFromEnv()
	cfg.SystemNamespace = strings.TrimSpace(cfg.SystemNamespace)
	if cfg.SystemNamespace == "" {
		cfg.SystemNamespace = cpCfg.SystemNamespace
	}
	cfg.ProxyAddr = strings.TrimSpace(cfg.ProxyAddr)
	if cfg.ProxyAddr == "" {
		cfg.ProxyAddr = cpCfg.EgressGatewayAddr
	}
	if cfg.Transport == nil {
		transport := &http.Transport{
			Proxy: func(r *http.Request) (*url.URL, error) {
				token, ok := r.Context().Value(egressProxyTokenContextKey{}).(string)
				if !ok || token == "" {
					return nil, errors.New("egress gateway token is missing")
				}
				return egressProxyURL(cfg.ProxyAddr, token), nil
			},
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: providerResponseHeaderLimit,
			DisableCompression:    true,
		}
		cfg.Transport = transport
	}
	return &openAIProxy{
		store:           cfg.Store,
		secret:          append([]byte(nil), cfg.HMACSecret...),
		systemNamespace: strings.TrimSpace(cfg.SystemNamespace),
		client:          &http.Client{Transport: cfg.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		sandboxState:    cfg.SandboxState,
		chatTokenCache:  newChatTokenParamCache(chatTokenCacheTTL, chatTokenCacheMaxEntries),
		budget:          cfg.BudgetEnforcer,
	}, nil
}

// SetBudgetEnforcer configures the task budget enforcer used by the OpenAI proxy.
func (p *openAIProxy) SetBudgetEnforcer(enforcer *BudgetEnforcer) {
	p.budgetMu.Lock()
	p.budget = enforcer
	p.budgetMu.Unlock()
}

// TestProviderConnection checks the models, chat completions, and Responses routes without generating a model response.
func (p *openAIProxy) TestProviderConnection(ctx context.Context, cred credentials.Record) (ProviderConnectionResult, error) {
	result := ProviderConnectionResult{
		Connection:      "unreachable",
		Authentication:  providerStatusUnknown,
		ChatCompletions: providerStatusUnknown,
		ResponsesAPI:    providerStatusUnknown,
	}
	probes := []struct {
		method string
		path   string
		apply  func(int)
	}{
		{http.MethodGet, "/models", func(status int) { updateProviderAuthentication(&result, status) }},
		{http.MethodPost, openAIChatSubpath, func(status int) {
			result.ChatCompletions = classifyProviderEndpointStatus(status)
			updateProviderAuthentication(&result, status)
		}},
		{http.MethodPost, openAIResponsesSubpath, func(status int) {
			result.ResponsesAPI = classifyProviderEndpointStatus(status)
			updateProviderAuthentication(&result, status)
		}},
	}
	for _, probe := range probes {
		probeCtx, cancel := context.WithTimeout(ctx, providerProbeTimeout)
		status, err := p.probeProviderEndpoint(probeCtx, probe.method, probe.path, cred)
		cancel()
		if err != nil {
			continue
		}
		result.Connection = "reachable"
		probe.apply(status)
	}
	if result.ResponsesAPI == providerStatusSupported {
		result.RecommendedAPIMode = credentials.APIModeResponses
	} else if result.ChatCompletions == providerStatusSupported {
		result.RecommendedAPIMode = credentials.APIModeChatCompletions
	}
	return result, nil
}

func updateProviderAuthentication(result *ProviderConnectionResult, status int) {
	if result.Authentication == providerStatusAccepted {
		return
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		result.Authentication = "rejected"
	case status >= http.StatusOK && status < http.StatusMultipleChoices,
		status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		if result.Authentication == providerStatusUnknown {
			result.Authentication = providerStatusAccepted
		}
	}
}

func (p *openAIProxy) probeProviderEndpoint(ctx context.Context, method, relPath string, cred credentials.Record) (int, error) {
	upstreamURL, targetHost, err := buildOpenAIUpstreamURL(cred.BaseURL, nil, relPath)
	if err != nil {
		return 0, err
	}
	proxyToken, err := egressgateway.GenerateToken(egressgateway.Claims{
		Sub: buddyAPISubject, Ns: p.systemNamespace, Domains: []string{targetHost},
		Exp: time.Now().Add(15 * time.Second).Unix(),
	}, p.secret)
	if err != nil {
		return 0, err
	}
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(`{}`)
	}
	request, err := http.NewRequestWithContext(ctx, method, upstreamURL.String(), body)
	if err != nil {
		return 0, err
	}
	request.Host = upstreamURL.Host
	useAPIKey := cred.AuthType == "api-key" || (cred.AuthType != providerAuthTypeBearer && (strings.HasSuffix(targetHost, ".openai.azure.com") || strings.HasSuffix(targetHost, ".cognitiveservices.azure.com") || strings.HasSuffix(targetHost, ".azure.com")))
	if useAPIKey {
		request.Header.Set("api-key", cred.Key)
	} else {
		request.Header.Set("Authorization", "Bearer "+cred.Key)
	}
	if method == http.MethodPost {
		request.Header.Set("Content-Type", providerJSONContentType)
	}
	request = request.WithContext(context.WithValue(request.Context(), egressProxyTokenContextKey{}, proxyToken))
	response, err := p.client.Do(request)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 8<<10))
	_ = response.Body.Close()
	return response.StatusCode, nil
}

func classifyProviderEndpointStatus(status int) string {
	switch status {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return "unsupported"
	case http.StatusUnauthorized, http.StatusForbidden:
		return providerStatusUnknown
	default:
		if status >= http.StatusOK && status < http.StatusMultipleChoices || status == http.StatusBadRequest || status == http.StatusUnprocessableEntity {
			return providerStatusSupported
		}
		return providerStatusUnknown
	}
}

func (p *openAIProxy) budgetEnforcer() *BudgetEnforcer {
	p.budgetMu.RLock()
	b := p.budget
	p.budgetMu.RUnlock()
	return b
}

func isOpenAIInferenceRequest(method, relPath string) bool {
	if method != http.MethodPost {
		return false
	}
	switch relPath {
	case openAIResponsesSubpath, openAIChatSubpath, openAICompletionsSubpath:
		return true
	default:
		return false
	}
}

func genAIChatSpanAttrs(provider, model string, session *credentialSession) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String(telemetry.AttrGenAIOperationName, "chat"),
		attribute.String(telemetry.AttrGenAIProviderName, provider),
		attribute.String(telemetry.AttrGenAIRequestModel, model),
	}
	if session == nil {
		return attrs
	}
	if session.key.namespace != "" {
		attrs = append(attrs, attribute.String(telemetry.AttrNamespace, session.key.namespace))
	}
	if session.key.sandbox != "" {
		attrs = append(attrs, attribute.String(telemetry.AttrSandboxName, session.key.sandbox))
	}
	if session.taskID != "" {
		attrs = append(attrs, attribute.String(telemetry.AttrTaskID, session.taskID))
	}
	if session.executionID != "" {
		attrs = append(attrs, attribute.String(telemetry.AttrExecutionID, session.executionID))
	}
	return attrs
}

//nolint:gocyclo // Validation, quota reservation, fixed-origin forwarding, and bounded streaming form one request boundary.
func (p *openAIProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	session, ok := credentialSessionFromContext(r.Context())
	if !ok {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if !p.store.isActive(session) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	cred, ok := providerRecordFromContext(r.Context())
	if !ok {
		providerKey, keyOK := providerKeyFromContext(r.Context())
		if !keyOK {
			http.Error(w, "Provider credential is unavailable", http.StatusUnauthorized)
			return
		}
		cred = credentials.Record{Key: providerKey}
	}
	if !p.sandboxState.Allows(session.key.namespace, session.key.sandbox, session.key.creationID) {
		http.Error(w, "Provider session is unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodDelete {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	relPath, ok := extractOpenAIRelativePath(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	reqInfo, accept, reserve, hasBody, status, errMsg := prepareOpenAIRequestInfo(r, relPath, cred.DefaultModel)
	if status != 0 {
		if status == http.StatusTooManyRequests {
			w.Header().Set("X-Buddy-Rate-Limited", "true")
		}
		http.Error(w, errMsg, status)
		return
	}
	body := reqInfo.body
	reservationID, ok := p.store.reserve(session, reserve)
	if !ok {
		w.Header().Set("X-Buddy-Rate-Limited", "true")
		http.Error(w, "Provider session is busy or its quota is exhausted", http.StatusTooManyRequests)
		return
	}
	defer p.store.finishRequest(session)

	var (
		budgetRes    *budgetReservation
		budgetStatus int
		budgetErrMsg string
	)
	if r.Method == http.MethodPost {
		budgetRes, budgetStatus, budgetErrMsg = p.budgetEnforcer().Reserve(
			r.Context(), session.taskID, session.executionID, "openai", reqInfo.model, reqInfo.inputReserve, reqInfo.outputReserve,
		)
	}
	if budgetStatus != 0 {
		p.store.reconcileReservation(session, reservationID, reserve, 0)
		if budgetStatus == http.StatusTooManyRequests {
			writeBudgetExceededError(w, budgetErrMsg)
			return
		}
		http.Error(w, budgetErrMsg, budgetStatus)
		return
	}
	var (
		finalUsage         TokenUsage
		finalTurns         int
		upstreamStatusCode int
	)
	defer func() {
		budgetRes.Reconcile(finalUsage, finalTurns, upstreamStatusCode)
	}()

	upstreamURL, targetHost, err := buildOpenAIUpstreamURL(cred.BaseURL, r.URL.Query(), relPath)
	if err != nil {
		http.Error(w, "Invalid provider base URL", http.StatusBadGateway)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), providerRequestTimeout)
	defer cancel()
	sub := buddyAPISubject
	ns := p.systemNamespace
	if session.key.sandbox != "" {
		sub = session.key.sandbox
		ns = session.key.namespace
	}
	proxyToken, err := egressgateway.GenerateToken(egressgateway.Claims{
		Sub: sub, Ns: ns, Domains: []string{targetHost},
		Exp: time.Now().Add(providerRequestTimeout + 30*time.Second).Unix(),
	}, p.secret)
	if err != nil {
		http.Error(w, "Provider service unavailable", http.StatusServiceUnavailable)
		return
	}
	body, chatState := p.prepareChatTokenParams(relPath, r.Method, hasBody, targetHost, body)
	upstreamReq, err := buildOpenAIUpstreamRequest(ctx, r, upstreamURL, targetHost, proxyToken, cred, accept, body, hasBody)
	if err != nil {
		http.Error(w, "Provider service unavailable", http.StatusServiceUnavailable)
		return
	}
	var (
		llmStart time.Time
		llmSpan  trace.Span
	)
	recordGenAI := isOpenAIInferenceRequest(r.Method, relPath)
	if recordGenAI {
		llmStart = time.Now()
		var llmCtx context.Context
		llmCtx, llmSpan = otel.Tracer("buddy-api").Start(upstreamReq.Context(), telemetry.SpanGenAIChat,
			trace.WithAttributes(genAIChatSpanAttrs("openai", reqInfo.model, session)...),
		)
		upstreamReq = upstreamReq.WithContext(llmCtx)
		defer func() {
			llmDur := time.Since(llmStart)
			if finalUsage.Known {
				llmSpan.SetAttributes(
					attribute.Int64("gen_ai.usage.input_tokens", finalUsage.InputTokens),
					attribute.Int64("gen_ai.usage.output_tokens", finalUsage.OutputTokens),
					attribute.Int64("gen_ai.usage.cache_read_input_tokens", finalUsage.CacheReadTokens),
				)
				telemetry.RecordGenAITokenUsage("openai", reqInfo.model, "input", finalUsage.InputTokens)
				telemetry.RecordGenAITokenUsage("openai", reqInfo.model, "output", finalUsage.OutputTokens)
				telemetry.RecordGenAITokenUsage("openai", reqInfo.model, "cache_read", finalUsage.CacheReadTokens)
			}
			llmSpan.End()
			metricModel := reqInfo.model
			if upstreamStatusCode < 200 || upstreamStatusCode >= 300 || metricModel == "" {
				slog.Warn("upstream llm request failed",
					"provider", "openai",
					"model", reqInfo.model,
					"status_code", upstreamStatusCode,
					"namespace", session.key.namespace,
					"sandbox", session.key.sandbox,
					"duration_ms", llmDur.Milliseconds(),
				)
				metricModel = "invalid"
			}
			telemetry.RecordGenAIOperation("openai", metricModel, strings.Contains(accept, providerEventStream), upstreamStatusCode, llmDur)
			telemetry.RecordSandboxLLMDuration(session.key.namespace, session.key.sandbox, llmDur)
		}()
	}
	response, err := p.client.Do(upstreamReq)
	if err != nil {
		http.Error(w, fmt.Sprintf("Provider request failed: %v", err), http.StatusBadGateway)
		return
	}
	upstreamStatusCode = response.StatusCode
	var probedBody []byte
	var probeErr error
	compatRewrite := ""
	isChatCompletionPost := relPath == openAIChatSubpath && r.Method == http.MethodPost && hasBody
	didTokenRewrite := false
	didEffortRewrite := false
	for isChatCompletionPost && response.StatusCode == http.StatusBadRequest {
		probedBody, probeErr = readProbeWithIdleTimeout(response.Body, maxChatErrorProbeBytes, cancel)
		if probeErr != nil {
			break
		}
		var retryBody []byte
		rewritten := false
		if !didTokenRewrite && chatState.eligible {
			if targetPref := detectChatTokenParamMismatch(probedBody, chatState.sentParam); targetPref != chatTokenParamUnknown && targetPref != chatState.sentParam {
				if rb, ok := rewriteChatTokenParam(body, chatState.sentParam.keyName(), targetPref.keyName()); ok {
					retryBody, rewritten, didTokenRewrite = rb, true, true
					p.chatTokenCache.set(targetHost, chatState.model, targetPref)
				}
			}
		}
		if !rewritten && !didEffortRewrite && detectReasoningEffortToolsMismatch(probedBody, body) {
			if rb, ok := rewriteReasoningEffortNone(body); ok {
				retryBody, rewritten, didEffortRewrite = rb, true, true
				compatRewrite = "reasoning_effort=none"
				slog.Warn("rewriting reasoning_effort to none for chat completions tools compatibility",
					"host", targetHost, "model", chatState.model)
			}
		}
		if !rewritten {
			break
		}
		_ = response.Body.Close()
		body = retryBody
		retryReq, reqErr := buildOpenAIUpstreamRequest(ctx, r, upstreamURL, targetHost, proxyToken, cred, accept, body, hasBody)
		if reqErr != nil {
			http.Error(w, "Provider service unavailable", http.StatusServiceUnavailable)
			return
		}
		response, err = p.client.Do(retryReq)
		if err != nil {
			upstreamStatusCode = 0
			http.Error(w, fmt.Sprintf("Provider request failed: %v", err), http.StatusBadGateway)
			return
		}
		upstreamStatusCode = response.StatusCode
		probedBody = nil
		probeErr = nil
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= http.StatusBadRequest {
		p.store.reconcileReservation(session, reservationID, reserve, 0)
	}
	if response.StatusCode >= http.StatusMultipleChoices && response.StatusCode < http.StatusBadRequest {
		http.Error(w, "Provider redirects are not supported", http.StatusBadGateway)
		return
	}
	if compatRewrite != "" {
		w.Header().Set("X-Buddy-Compat-Rewrite", compatRewrite)
	}
	for _, name := range []string{"Content-Type", "Cache-Control", "X-Request-ID"} {
		if value := response.Header.Get(name); value != "" && !strings.ContainsAny(value, "\r\n") {
			w.Header().Set(name, value)
		}
	}
	w.WriteHeader(response.StatusCode)
	finalUsage, finalTurns = p.streamOpenAIResponse(w, response, probedBody, probeErr, cancel, session, reservationID, reserve)
}

func buildOpenAIUpstreamRequest(
	ctx context.Context,
	r *http.Request,
	upstreamURL *url.URL,
	targetHost, proxyToken string,
	cred credentials.Record,
	accept string,
	body []byte,
	hasBody bool,
) (*http.Request, error) {
	var reqBody io.Reader
	if hasBody {
		reqBody = bytes.NewReader(body)
	}
	upstreamReq, err := http.NewRequestWithContext(ctx, r.Method, upstreamURL.String(), reqBody)
	if err != nil {
		return nil, err
	}
	upstreamReq.Host = upstreamURL.Host
	useAPIKey := false
	switch cred.AuthType {
	case "bearer":
		useAPIKey = false
	case "api-key":
		useAPIKey = true
	default:
		useAPIKey = strings.HasSuffix(targetHost, ".openai.azure.com") ||
			strings.HasSuffix(targetHost, ".cognitiveservices.azure.com") ||
			strings.HasSuffix(targetHost, ".azure.com")
	}
	if useAPIKey {
		upstreamReq.Header.Set("api-key", cred.Key)
	} else {
		upstreamReq.Header.Set("Authorization", "Bearer "+cred.Key)
	}
	if hasBody {
		upstreamReq.Header.Set("Content-Type", providerJSONContentType)
		upstreamReq.ContentLength = int64(len(body))
	}
	upstreamReq.Header.Set("Accept", accept)
	for _, name := range []string{"User-Agent", "originator", "x-client-request-id", "session-id", "thread-id", "x-openai-subagent", "x-codex-beta-features", "x-codex-turn-state", "x-codex-routing-hint"} {
		if value := r.Header.Values(name); len(value) == 1 && !strings.ContainsAny(value[0], "\r\n") {
			upstreamReq.Header.Set(name, value[0])
		}
	}
	return upstreamReq.WithContext(context.WithValue(upstreamReq.Context(), egressProxyTokenContextKey{}, proxyToken)), nil
}

func readProbeWithIdleTimeout(body io.Reader, limit int, cancel context.CancelFunc) ([]byte, error) {
	idleTimer := time.AfterFunc(time.Minute, cancel)
	defer idleTimer.Stop()

	probed := make([]byte, 0, min(limit, 4<<10))
	buf := make([]byte, min(limit, 32<<10))
	for len(probed) < limit {
		readSize := len(buf)
		if remaining := limit - len(probed); readSize > remaining {
			readSize = remaining
		}
		n, err := body.Read(buf[:readSize])
		if n > 0 {
			idleTimer.Reset(time.Minute)
			probed = append(probed, buf[:n]...)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return probed, nil
			}
			return probed, err
		}
	}
	return probed, nil
}

func (p *openAIProxy) streamOpenAIResponse(
	w http.ResponseWriter,
	response *http.Response,
	probedBody []byte,
	probeErr error,
	cancel context.CancelFunc,
	session *credentialSession,
	reservationID uint64,
	reserve int64,
) (TokenUsage, int) {
	flusher, _ := w.(http.Flusher)
	remaining := int64(maxProviderResponse)
	scanner := newOpenAIUsageScanner(response.Header.Get("Content-Type"))
	if len(probedBody) > 0 {
		if int64(len(probedBody)) > remaining {
			probedBody = probedBody[:remaining]
		}
		scanner.Feed(probedBody)
		if _, writeErr := w.Write(probedBody); writeErr != nil {
			usage := scanner.Finish()
			if response.StatusCode < http.StatusBadRequest {
				if usage.Known {
					p.store.reconcileReservation(session, reservationID, reserve, usage.InputTokens+usage.CacheReadTokens+usage.OutputTokens)
					return usage, 1
				}
				p.store.reconcileReservation(session, reservationID, reserve, reserve)
			}
			return TokenUsage{}, 0
		}
		remaining -= int64(len(probedBody))
		if flusher != nil {
			flusher.Flush()
		}
	}
	if probeErr != nil {
		return TokenUsage{}, 0
	}
	buffer := make([]byte, 32<<10)
	idleTimer := time.AfterFunc(time.Minute, cancel)
	defer idleTimer.Stop()
	for remaining > 0 {
		readSize := int64(len(buffer))
		if readSize > remaining {
			readSize = remaining
		}
		n, readErr := response.Body.Read(buffer[:readSize])
		if n > 0 {
			idleTimer.Reset(time.Minute)
			scanner.Feed(buffer[:n])
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				usage := scanner.Finish()
				if response.StatusCode < http.StatusBadRequest && usage.Known {
					p.store.reconcileReservation(session, reservationID, reserve, usage.InputTokens+usage.CacheReadTokens+usage.OutputTokens)
					return usage, 1
				}
				return TokenUsage{}, 0
			}
			remaining -= int64(n)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			usage := scanner.Finish()
			if response.StatusCode < http.StatusBadRequest {
				if usage.Known {
					p.store.reconcileReservation(session, reservationID, reserve, usage.InputTokens+usage.CacheReadTokens+usage.OutputTokens)
					return usage, 1
				}
				p.store.reconcileReservation(session, reservationID, reserve, reserve)
			}
			return TokenUsage{}, 0
		}
	}
	usage := scanner.Finish()
	if response.StatusCode < http.StatusBadRequest {
		if usage.Known {
			p.store.reconcileReservation(session, reservationID, reserve, usage.InputTokens+usage.CacheReadTokens+usage.OutputTokens)
			return usage, 1
		}
		p.store.reconcileReservation(session, reservationID, reserve, reserve)
	}
	return TokenUsage{}, 0
}

func extractOpenAIRelativePath(r *http.Request) (string, bool) {
	if r.URL.RawPath != "" {
		return "", false
	}
	basePrefix := strings.TrimSuffix(providerOpenAIBasePrefix, "/")
	relPath := strings.TrimPrefix(r.URL.Path, basePrefix)
	if relPath == r.URL.Path || relPath == "" || !strings.HasPrefix(relPath, "/") || len(relPath) <= 1 {
		return "", false
	}
	if strings.Contains(relPath, "..") || strings.Contains(relPath, "//") || strings.Contains(relPath, "\\") || path.Clean(relPath) != relPath {
		return "", false
	}
	return relPath, true
}

func buildOpenAIUpstreamURL(baseURL string, clientQuery url.Values, relPath string) (*url.URL, string, error) {
	targetHost := "api.openai.com"
	upstreamURL := &url.URL{Scheme: "https", Host: targetHost, Path: path.Clean("/v1" + relPath)}
	if baseURL != "" {
		parsed, err := url.Parse(baseURL)
		if err != nil || parsed.Host == "" {
			return nil, "", fmt.Errorf("invalid provider base URL")
		}
		targetHost = parsed.Hostname()
		basePath := strings.TrimSuffix(parsed.Path, "/")
		if basePath == "" {
			basePath = "/v1"
		}
		upstreamURL.Path = path.Clean(basePath + relPath)
		upstreamURL.Scheme = parsed.Scheme
		upstreamURL.Host = parsed.Host
		merged := cloneURLValues(clientQuery)
		for k, vals := range parsed.Query() {
			merged[k] = append([]string(nil), vals...)
		}
		upstreamURL.RawQuery = merged.Encode()
		return upstreamURL, targetHost, nil
	}
	if len(clientQuery) > 0 {
		upstreamURL.RawQuery = clientQuery.Encode()
	}
	return upstreamURL, targetHost, nil
}

func cloneURLValues(src url.Values) url.Values {
	dst := make(url.Values, len(src))
	for k, vals := range src {
		dst[k] = append([]string(nil), vals...)
	}
	return dst
}

func parseProviderAcceptHeader(r *http.Request) (string, error) {
	acceptValues := r.Header.Values("Accept")
	if len(acceptValues) == 0 {
		return providerJSONContentType, nil
	}
	var firstExplicit string
	var hasWildcard bool
	var sawAny bool
	for _, raw := range acceptValues {
		for _, part := range strings.Split(raw, ",") {
			mediaType := strings.TrimSpace(part)
			if semi := strings.IndexByte(mediaType, ';'); semi >= 0 {
				mediaType = strings.TrimSpace(mediaType[:semi])
			}
			mediaType = strings.ToLower(mediaType)
			if mediaType == "" {
				continue
			}
			sawAny = true
			switch mediaType {
			case providerJSONContentType, "text/event-stream":
				if firstExplicit == "" {
					firstExplicit = mediaType
				}
			case "*/*", "application/*", "text/*":
				hasWildcard = true
			}
		}
	}
	if !sawAny {
		return providerJSONContentType, nil
	}
	if firstExplicit != "" {
		return firstExplicit, nil
	}
	if hasWildcard {
		return "*/*", nil
	}
	return "", fmt.Errorf("unsupported Accept header")
}

func isBodyEmpty(r *http.Request) bool {
	if r.ContentLength > 0 {
		return false
	}
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	var buf [1]byte
	n, err := r.Body.Read(buf[:])
	return n == 0 && errors.Is(err, io.EOF)
}

type openAIRequestInfo struct {
	body          []byte
	model         string
	inputReserve  int64
	outputReserve int64
}

func prepareOpenAIRequestInfo(r *http.Request, relPath, defaultModel string) (openAIRequestInfo, string, int64, bool, int, string) {
	accept, err := parseProviderAcceptHeader(r)
	if err != nil {
		slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "invalid_accept_header")
		return openAIRequestInfo{}, "", 0, false, http.StatusBadRequest, errInvalidProviderRequest
	}
	if r.Method == http.MethodGet || r.Method == http.MethodDelete {
		if !isBodyEmpty(r) {
			slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "unexpected_request_body")
			return openAIRequestInfo{}, "", 0, false, http.StatusBadRequest, errInvalidProviderRequest
		}
		return openAIRequestInfo{}, accept, 0, false, 0, ""
	}
	if r.Header.Get("Content-Type") == "" && isBodyEmpty(r) && !requiresOpenAIJSONBody(relPath) {
		return openAIRequestInfo{}, accept, 0, false, 0, ""
	}
	body, _, err := decodeProviderRequest(r)
	if err != nil {
		slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", err.Error())
		return openAIRequestInfo{}, "", 0, false, http.StatusBadRequest, errInvalidProviderRequest
	}
	if err := validateJSONNoDuplicateKeys(body); err != nil {
		slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "duplicate_json_keys")
		return openAIRequestInfo{}, "", 0, false, http.StatusBadRequest, "Duplicate JSON keys are not allowed"
	}
	info, reserve, status, errMsg, reason := validateAndCapOpenAIJSONInfo(body, relPath, defaultModel)
	if status != 0 {
		slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", reason)
		return openAIRequestInfo{}, "", 0, false, status, errMsg
	}
	return info, accept, reserve, true, 0, ""
}

func validateAndCapOpenAIJSONInfo(body []byte, relPath, defaultModel string) (openAIRequestInfo, int64, int, string, string) {
	var envelope struct {
		Model               string `json:"model"`
		Stream              bool   `json:"stream"`
		MaxOutputTokens     int64  `json:"max_output_tokens"`
		MaxCompletionTokens int64  `json:"max_completion_tokens"`
		MaxTokens           int64  `json:"max_tokens"`
		N                   *int64 `json:"n"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return openAIRequestInfo{}, 0, http.StatusBadRequest, "Invalid provider request JSON", "invalid_json_envelope"
	}
	if (relPath == openAIChatSubpath || relPath == openAICompletionsSubpath) && envelope.N != nil && *envelope.N != 1 {
		return openAIRequestInfo{}, 0, http.StatusBadRequest, "Unsupported choice count: n must be 1", "unsupported_choice_count"
	}
	var requestFields map[string]json.RawMessage
	if err := json.Unmarshal(body, &requestFields); err != nil {
		return openAIRequestInfo{}, 0, http.StatusBadRequest, "Invalid provider request JSON object", "invalid_json_object"
	}
	if requestFields == nil {
		return openAIRequestInfo{}, 0, http.StatusBadRequest, "Invalid provider request JSON object", "invalid_json_object"
	}

	bodyModified, ok := validateOpenAIModelField(requestFields, relPath, envelope.Model, defaultModel)
	if !ok {
		return openAIRequestInfo{}, 0, http.StatusBadRequest, "Invalid or missing model name", "invalid_model"
	}
	outputBudget, capModified, ok := validateOpenAIEndpointTokens(
		requestFields, relPath, envelope.MaxOutputTokens, envelope.MaxCompletionTokens, envelope.MaxTokens,
	)
	if !ok {
		return openAIRequestInfo{}, 0, http.StatusBadRequest, "Invalid output token limit", "invalid_output_tokens"
	}
	streamOptsModified := injectOpenAIStreamOptions(requestFields, relPath, envelope.Stream)
	if bodyModified || capModified || streamOptsModified {
		var err error
		body, err = json.Marshal(requestFields)
		if err != nil {
			return openAIRequestInfo{}, 0, http.StatusBadRequest, "Failed to encode provider request", "marshal_error"
		}
	}
	mediaReserve := estimateMediaReferenceTokens(body)
	inputReserve := addTokenEstimate(int64(len(body)), mediaReserve)
	reserve := addTokenEstimate(inputReserve, outputBudget)
	if reserve == math.MaxInt64 {
		return openAIRequestInfo{}, 0, http.StatusTooManyRequests, "Provider request exceeds session budget", "session_budget_overflow"
	}
	resolvedModel := envelope.Model
	if resolvedModel == "" {
		resolvedModel = defaultModel
	}
	return openAIRequestInfo{
		body:          body,
		model:         resolvedModel,
		inputReserve:  inputReserve,
		outputReserve: outputBudget,
	}, reserve, 0, "", ""
}

// injectOpenAIStreamOptions ensures streaming /chat/completions requests include
// stream_options.include_usage=true when absent.
func injectOpenAIStreamOptions(fields map[string]json.RawMessage, relPath string, stream bool) bool {
	if relPath != openAIChatSubpath || !stream {
		return false
	}
	rawOpts, exists := fields["stream_options"]
	trimmed := bytes.TrimSpace(rawOpts)
	if !exists || len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		fields["stream_options"] = json.RawMessage(`{"include_usage":true}`)
		return true
	}
	var opts map[string]json.RawMessage
	if json.Unmarshal(trimmed, &opts) != nil || opts == nil {
		return false
	}
	if _, hasIncludeUsage := opts["include_usage"]; hasIncludeUsage {
		return false
	}
	opts["include_usage"] = json.RawMessage(`true`)
	encoded, err := json.Marshal(opts)
	if err != nil {
		return false
	}
	fields["stream_options"] = encoded
	return true
}

func validateOpenAIModelField(fields map[string]json.RawMessage, relPath, model, defaultModel string) (bool, bool) {
	if !requiresOpenAIModel(relPath) {
		if model == "" {
			return false, true
		}
		return false, credentials.ValidateModelName(model) == nil
	}
	modified := false
	if model == "" && defaultModel != "" {
		model = defaultModel
		fields["model"], _ = json.Marshal(model)
		modified = true
	}
	if err := credentials.ValidateModelName(model); err != nil || model == "" {
		return false, false
	}
	return modified, true
}

func validateOpenAIEndpointTokens(fields map[string]json.RawMessage, relPath string, maxOut, maxCompletion, maxTok int64) (int64, bool, bool) {
	switch relPath {
	case openAIResponsesSubpath:
		return validateOutputTokenField(fields, "max_output_tokens", maxOut, true)
	case openAICompletionsSubpath:
		return validateOutputTokenField(fields, "max_tokens", maxTok, true)
	case openAIChatSubpath:
		if _, hasCompletion := fields["max_completion_tokens"]; hasCompletion {
			return validateOutputTokenField(fields, "max_completion_tokens", maxCompletion, false)
		}
		if _, hasMaxTokens := fields["max_tokens"]; hasMaxTokens {
			return validateOutputTokenField(fields, "max_tokens", maxTok, false)
		}
		return defaultReservedOutputTokens, false, true
	default:
		return 0, false, true
	}
}

func requiresOpenAIJSONBody(relPath string) bool {
	switch relPath {
	case openAIResponsesSubpath, openAIChatSubpath, openAICompletionsSubpath, openAIEmbeddingsSubpath, openAIModerationsSubpath:
		return true
	default:
		return false
	}
}

func requiresOpenAIModel(relPath string) bool {
	switch relPath {
	case openAIResponsesSubpath, openAIChatSubpath, openAICompletionsSubpath, openAIEmbeddingsSubpath:
		return true
	default:
		return false
	}
}

func validateOutputTokenField(fields map[string]json.RawMessage, key string, val int64, injectIfMissing bool) (int64, bool, bool) {
	if _, exists := fields[key]; !exists {
		if !injectIfMissing {
			return defaultReservedOutputTokens, false, true
		}
		fields[key], _ = json.Marshal(defaultReservedOutputTokens)
		return defaultReservedOutputTokens, true, true
	}
	if val < 1 || val > maxProviderOutputTokens {
		return 0, false, false
	}
	return val, false, true
}

func decodeProviderRequest(r *http.Request) ([]byte, string, error) {
	contentTypes := r.Header.Values("Content-Type")
	if len(contentTypes) != 1 || contentTypes[0] != providerJSONContentType {
		return nil, "", fmt.Errorf("unsupported Content-Type")
	}
	accept, err := parseProviderAcceptHeader(r)
	if err != nil {
		return nil, "", err
	}
	encodings := r.Header.Values("Content-Encoding")
	if len(encodings) > 1 {
		return nil, "", fmt.Errorf("multiple Content-Encoding headers")
	}
	encoding := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding")))
	if encoding != "" && encoding != "identity" && encoding != "zstd" {
		return nil, "", fmt.Errorf("unsupported Content-Encoding")
	}
	var body []byte
	if encoding == "zstd" {
		compressed, err := io.ReadAll(io.LimitReader(r.Body, maxCompressedProviderBody+1))
		if err != nil || len(compressed) > maxCompressedProviderBody {
			return nil, "", fmt.Errorf("provider request too large")
		}
		decoder, err := zstd.NewReader(bytes.NewReader(compressed), zstd.WithDecoderMaxMemory(maxProviderBody), zstd.WithDecoderMaxWindow(maxProviderBody))
		if err != nil {
			return nil, "", fmt.Errorf("invalid zstd body")
		}
		decompressed, err := io.ReadAll(io.LimitReader(decoder, maxProviderBody+1))
		decoder.Close()
		if err != nil || len(decompressed) > maxProviderBody {
			return nil, "", fmt.Errorf("provider request too large")
		}
		body = decompressed
	} else {
		var err error
		body, err = io.ReadAll(io.LimitReader(r.Body, maxProviderBody+1))
		if err != nil || len(body) > maxProviderBody {
			return nil, "", fmt.Errorf("provider request too large")
		}
	}
	if len(body) == 0 || len(body) > maxProviderBody || !json.Valid(body) {
		return nil, "", fmt.Errorf("invalid provider JSON")
	}
	return body, accept, nil
}

const maxSSELineBytes = 1 << 20

type openAIStreamUsageScanner struct {
	isEventStream bool
	lineBuf       []byte
	jsonBuf       []byte
	latest        TokenUsage
	truncated     bool
}

func newOpenAIUsageScanner(contentType string) *openAIStreamUsageScanner {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch mediaType {
	case "text/event-stream":
		return &openAIStreamUsageScanner{isEventStream: true}
	case providerJSONContentType:
		return &openAIStreamUsageScanner{isEventStream: false}
	default:
		return nil
	}
}

func (s *openAIStreamUsageScanner) Feed(chunk []byte) {
	if s == nil || len(chunk) == 0 {
		return
	}
	if !s.isEventStream {
		if len(s.jsonBuf) < maxProviderResponse {
			rem := maxProviderResponse - len(s.jsonBuf)
			if len(chunk) > rem {
				chunk = chunk[:rem]
			}
			s.jsonBuf = append(s.jsonBuf, chunk...)
		}
		return
	}
	for len(chunk) > 0 {
		idx := bytes.IndexByte(chunk, '\n')
		if idx < 0 {
			s.appendLineBytes(chunk)
			return
		}
		s.appendLineBytes(chunk[:idx])
		s.processLine()
		chunk = chunk[idx+1:]
	}
}

func (s *openAIStreamUsageScanner) appendLineBytes(part []byte) {
	if s.truncated {
		return
	}
	if len(s.lineBuf)+len(part) > maxSSELineBytes {
		s.truncated = true
		s.lineBuf = s.lineBuf[:0]
		return
	}
	s.lineBuf = append(s.lineBuf, part...)
}

func (s *openAIStreamUsageScanner) processLine() {
	if s.truncated {
		s.truncated = false
		s.lineBuf = s.lineBuf[:0]
		return
	}
	line := strings.TrimSpace(string(s.lineBuf))
	s.lineBuf = s.lineBuf[:0]
	if line == "" || !strings.HasPrefix(line, "data:") {
		return
	}
	payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if payload == "" || payload == providerSSEDone {
		return
	}
	var value any
	if json.Unmarshal([]byte(payload), &value) != nil {
		return
	}
	if usage, ok := findOpenAIUsage(value); ok {
		s.latest = usage
	}
}

func (s *openAIStreamUsageScanner) Finish() TokenUsage {
	if s == nil {
		return TokenUsage{}
	}
	if !s.isEventStream {
		if len(s.jsonBuf) == 0 {
			return TokenUsage{}
		}
		var value any
		if json.Unmarshal(s.jsonBuf, &value) == nil {
			if usage, ok := findOpenAIUsage(value); ok {
				return usage
			}
		}
		return TokenUsage{}
	}
	if len(s.lineBuf) > 0 || s.truncated {
		s.processLine()
	}
	return s.latest
}

func parseUsage(body []byte) (int64, bool) {
	lines := strings.Split(string(body), "\n")
	var latest TokenUsage
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "data:")
		line = strings.TrimSpace(line)
		if line == "" || line == providerSSEDone {
			continue
		}
		var value any
		if json.Unmarshal([]byte(line), &value) != nil {
			continue
		}
		if usage, ok := findOpenAIUsage(value); ok {
			latest = usage
		}
	}
	if !latest.Known {
		return 0, false
	}
	return latest.InputTokens + latest.CacheReadTokens + latest.OutputTokens, true
}

func findOpenAIUsage(value any) (TokenUsage, bool) {
	switch node := value.(type) {
	case map[string]any:
		if raw, ok := node["usage"].(map[string]any); ok {
			input, inputOK := numericJSONField(raw["input_tokens"])
			if !inputOK {
				input, inputOK = numericJSONField(raw["prompt_tokens"])
			}
			output, outputOK := numericJSONField(raw["output_tokens"])
			if !outputOK {
				output, outputOK = numericJSONField(raw["completion_tokens"])
			}
			if inputOK && outputOK {
				cached := extractOpenAICachedTokens(raw)
				uncachedInput := input - cached
				if uncachedInput < 0 {
					uncachedInput = 0
				}
				return TokenUsage{
					InputTokens:     uncachedInput,
					OutputTokens:    output,
					CacheReadTokens: cached,
					Known:           true,
				}, true
			}
			if total, totalOK := numericJSONField(raw["total_tokens"]); totalOK {
				return TokenUsage{InputTokens: total, Known: true}, true
			}
		}
		for _, child := range node {
			if usage, ok := findOpenAIUsage(child); ok {
				return usage, true
			}
		}
	case []any:
		for _, child := range node {
			if usage, ok := findOpenAIUsage(child); ok {
				return usage, true
			}
		}
	}
	return TokenUsage{}, false
}

func extractOpenAICachedTokens(raw map[string]any) int64 {
	for _, detailsKey := range []string{"prompt_tokens_details", "input_tokens_details"} {
		if details, ok := raw[detailsKey].(map[string]any); ok {
			if cached, ok := numericJSONField(details["cached_tokens"]); ok {
				return cached
			}
		}
	}
	return 0
}

func numericJSONField(value any) (int64, bool) {
	number, ok := value.(float64)
	return int64(number), ok && number >= 0 && float64(int64(number)) == number
}

type egressProxyTokenContextKey struct{}

func egressProxyURL(address, token string) *url.URL {
	return &url.URL{Scheme: "http", Host: address, User: url.UserPassword("buddy-api", token)}
}

// estimateMediaReferenceTokens returns a conservative token reservation for
// external or file-referenced media (URLs, file IDs) whose cost is not
// reflected by JSON byte length alone.
func estimateMediaReferenceTokens(body []byte) int64 {
	var parsed any
	if json.Unmarshal(body, &parsed) != nil {
		return 0
	}
	return walkMediaReferenceTokens(parsed)
}

func addTokenEstimate(total, delta int64) int64 {
	if delta <= 0 {
		return total
	}
	if total > math.MaxInt64-delta {
		return math.MaxInt64
	}
	return total + delta
}

func walkMediaReferenceTokens(node any) int64 {
	switch v := node.(type) {
	case map[string]any:
		blockType, _ := v["type"].(string)
		switch blockType {
		case "input_image", "image_url":
			if hasOpenAIImageRef(v) {
				return mediaImageRefTokenEstimate
			}
		case "input_file", "file":
			if hasOpenAIFileRef(v) {
				return mediaFileRefTokenEstimate
			}
		case "image":
			if hasAnthropicMediaRef(v) {
				return mediaImageRefTokenEstimate
			}
		case "document":
			if hasAnthropicMediaRef(v) {
				return mediaFileRefTokenEstimate
			}
		}
		var total int64
		if hasUntypedImageRef(v) {
			total = addTokenEstimate(total, mediaImageRefTokenEstimate)
		}
		if hasUntypedFileRef(v) {
			total = addTokenEstimate(total, mediaFileRefTokenEstimate)
		}
		for key, child := range v {
			if key == "image_url" || key == "file_url" || key == "file_id" {
				continue
			}
			total = addTokenEstimate(total, walkMediaReferenceTokens(child))
		}
		return total
	case []any:
		var total int64
		for _, child := range v {
			total = addTokenEstimate(total, walkMediaReferenceTokens(child))
		}
		return total
	default:
		return 0
	}
}

func nonEmptyStringField(m map[string]any, key string) bool {
	s, ok := m[key].(string)
	return ok && strings.TrimSpace(s) != ""
}

func hasUntypedImageRef(m map[string]any) bool {
	if nonEmptyStringField(m, "image_url") {
		return true
	}
	if obj, ok := m["image_url"].(map[string]any); ok {
		return nonEmptyStringField(obj, "url")
	}
	return false
}

func hasUntypedFileRef(m map[string]any) bool {
	return nonEmptyStringField(m, "file_url") || nonEmptyStringField(m, "file_id")
}

func hasOpenAIImageRef(m map[string]any) bool {
	return hasUntypedImageRef(m) || nonEmptyStringField(m, "file_id")
}

func hasOpenAIFileRef(m map[string]any) bool {
	if hasUntypedFileRef(m) || nonEmptyStringField(m, "file_data") {
		return true
	}
	if nested, ok := m["file"].(map[string]any); ok {
		return hasUntypedFileRef(nested) || nonEmptyStringField(nested, "file_data")
	}
	return false
}

func hasAnthropicMediaRef(m map[string]any) bool {
	src, ok := m["source"].(map[string]any)
	if !ok {
		return false
	}
	srcType, _ := src["type"].(string)
	switch srcType {
	case "url":
		return nonEmptyStringField(src, "url")
	case "file":
		return nonEmptyStringField(src, "file_id")
	default:
		return false
	}
}

const (
	chatParamMaxTokens           = "max_tokens"
	chatParamMaxCompletionTokens = "max_completion_tokens"
)

type chatTokenParamPreference uint8

const (
	chatTokenParamUnknown chatTokenParamPreference = iota
	chatTokenParamMaxTokens
	chatTokenParamMaxCompletionTokens
)

func (p chatTokenParamPreference) keyName() string {
	switch p {
	case chatTokenParamMaxTokens:
		return chatParamMaxTokens
	case chatTokenParamMaxCompletionTokens:
		return chatParamMaxCompletionTokens
	default:
		return ""
	}
}

type chatTokenParamState struct {
	eligible  bool
	model     string
	sentParam chatTokenParamPreference
}

type chatTokenParamCacheKey struct {
	upstreamHost string
	model        string
}

type chatTokenParamCacheEntry struct {
	key       chatTokenParamCacheKey
	pref      chatTokenParamPreference
	expiresAt time.Time
}

type chatTokenParamCache struct {
	mu         sync.Mutex
	ttl        time.Duration
	maxEntries int
	now        func() time.Time
	lru        *list.List
	entries    map[chatTokenParamCacheKey]*list.Element
}

func newChatTokenParamCache(ttl time.Duration, maxEntries int) *chatTokenParamCache {
	return &chatTokenParamCache{
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        time.Now,
		lru:        list.New(),
		entries:    make(map[chatTokenParamCacheKey]*list.Element),
	}
}

func (c *chatTokenParamCache) get(host, model string) chatTokenParamPreference {
	host = strings.ToLower(strings.TrimSpace(host))
	if c == nil || host == "" || model == "" {
		return chatTokenParamUnknown
	}
	key := chatTokenParamCacheKey{upstreamHost: host, model: model}
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.entries[key]
	if !ok {
		return chatTokenParamUnknown
	}
	entry := elem.Value.(*chatTokenParamCacheEntry)
	if c.now().After(entry.expiresAt) {
		c.lru.Remove(elem)
		delete(c.entries, key)
		return chatTokenParamUnknown
	}
	c.lru.MoveToFront(elem)
	return entry.pref
}

func (c *chatTokenParamCache) set(host, model string, pref chatTokenParamPreference) {
	host = strings.ToLower(strings.TrimSpace(host))
	if c == nil || host == "" || model == "" || pref == chatTokenParamUnknown || c.maxEntries <= 0 {
		return
	}
	key := chatTokenParamCacheKey{upstreamHost: host, model: model}
	c.mu.Lock()
	defer c.mu.Unlock()
	expiresAt := c.now().Add(c.ttl)
	if elem, ok := c.entries[key]; ok {
		entry := elem.Value.(*chatTokenParamCacheEntry)
		entry.pref = pref
		entry.expiresAt = expiresAt
		c.lru.MoveToFront(elem)
		return
	}
	for len(c.entries) >= c.maxEntries {
		oldest := c.lru.Back()
		if oldest == nil {
			break
		}
		c.lru.Remove(oldest)
		delete(c.entries, oldest.Value.(*chatTokenParamCacheEntry).key)
	}
	entry := &chatTokenParamCacheEntry{key: key, pref: pref, expiresAt: expiresAt}
	c.entries[key] = c.lru.PushFront(entry)
}

func (p *openAIProxy) prepareChatTokenParams(relPath, method string, hasBody bool, targetHost string, body []byte) ([]byte, chatTokenParamState) {
	if relPath != openAIChatSubpath || method != http.MethodPost || !hasBody {
		return body, chatTokenParamState{}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return body, chatTokenParamState{}
	}
	var model string
	if rawModel, ok := fields["model"]; ok {
		_ = json.Unmarshal(rawModel, &model)
	}
	_, hasMaxTokens := fields[chatParamMaxTokens]
	_, hasMaxCompletion := fields[chatParamMaxCompletionTokens]
	if hasMaxTokens == hasMaxCompletion {
		return body, chatTokenParamState{model: model}
	}
	sentParam := chatTokenParamMaxTokens
	if hasMaxCompletion {
		sentParam = chatTokenParamMaxCompletionTokens
	}
	if cachedPref := p.chatTokenCache.get(targetHost, model); cachedPref != chatTokenParamUnknown && cachedPref != sentParam {
		if rewritten, ok := rewriteChatTokenParam(body, sentParam.keyName(), cachedPref.keyName()); ok {
			body = rewritten
			sentParam = cachedPref
		}
	}
	return body, chatTokenParamState{
		eligible:  true,
		model:     model,
		sentParam: sentParam,
	}
}

func rewriteChatTokenParam(body []byte, fromKey, toKey string) ([]byte, bool) {
	if fromKey == "" || toKey == "" || fromKey == toKey {
		return body, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return body, false
	}
	raw, hasFrom := fields[fromKey]
	if !hasFrom {
		return body, false
	}
	if _, hasTo := fields[toKey]; hasTo {
		return body, false
	}
	fields[toKey] = raw
	delete(fields, fromKey)
	rewritten, err := json.Marshal(fields)
	if err != nil {
		return body, false
	}
	return rewritten, true
}

func detectReasoningEffortToolsMismatch(errBody, reqBody []byte) bool {
	if len(errBody) == 0 || len(reqBody) == 0 {
		return false
	}
	msg := strings.ToLower(string(errBody))
	if !strings.Contains(msg, "reasoning_effort") || (!strings.Contains(msg, "tool") && !strings.Contains(msg, "function")) {
		return false
	}
	var payload map[string]any
	if err := json.Unmarshal(reqBody, &payload); err != nil {
		return false
	}
	_, hasTools := payload["tools"]
	_, hasFunctions := payload["functions"]
	if !hasTools && !hasFunctions {
		return false
	}
	effort, _ := payload["reasoning_effort"].(string)
	return !strings.EqualFold(effort, "none")
}

func rewriteReasoningEffortNone(reqBody []byte) ([]byte, bool) {
	var payload map[string]any
	if err := json.Unmarshal(reqBody, &payload); err != nil {
		return nil, false
	}
	effort, _ := payload["reasoning_effort"].(string)
	if strings.EqualFold(effort, "none") {
		return nil, false
	}
	payload["reasoning_effort"] = "none"
	out, err := json.Marshal(payload)
	if err != nil {
		return nil, false
	}
	return out, true
}

func detectChatTokenParamMismatch(body []byte, sentParam chatTokenParamPreference) chatTokenParamPreference {
	if sentParam == chatTokenParamUnknown || len(body) == 0 {
		return chatTokenParamUnknown
	}
	var errEnvelope struct {
		Error struct {
			Message string `json:"message"`
			Param   string `json:"param"`
			Code    string `json:"code"`
		} `json:"error"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
	}
	var param, code, msg string
	if json.Unmarshal(body, &errEnvelope) == nil {
		param = strings.ToLower(strings.TrimSpace(errEnvelope.Error.Param))
		code = strings.ToLower(strings.TrimSpace(errEnvelope.Error.Code))
		msg = errEnvelope.Error.Message
		if msg == "" {
			msg = errEnvelope.Message
		}
		if msg == "" {
			msg = errEnvelope.Detail
		}
	}
	if msg == "" {
		msg = string(body)
	}
	lowerMsg := strings.ToLower(msg)

	sentKey := sentParam.keyName()
	var targetPref chatTokenParamPreference
	var altKey string
	switch sentParam {
	case chatTokenParamMaxTokens:
		targetPref = chatTokenParamMaxCompletionTokens
		altKey = chatParamMaxCompletionTokens
	case chatTokenParamMaxCompletionTokens:
		targetPref = chatTokenParamMaxTokens
		altKey = chatParamMaxTokens
	default:
		return chatTokenParamUnknown
	}

	if param != "" && param != sentKey {
		return chatTokenParamUnknown
	}
	if !strings.Contains(lowerMsg, altKey) {
		return chatTokenParamUnknown
	}
	if param == "" && !strings.Contains(lowerMsg, sentKey) {
		return chatTokenParamUnknown
	}
	if isUnsupportedParamError(code, lowerMsg) {
		return targetPref
	}
	return chatTokenParamUnknown
}

func isUnsupportedParamError(code, lowerMsg string) bool {
	if code == "unsupported_parameter" || code == "unknown_parameter" {
		return true
	}
	for _, marker := range []string{
		"unsupported",
		"not supported",
		"unrecognized",
		"unknown parameter",
		"unknown field",
		"deprecated",
		"not allowed",
		"not permitted",
		"instead",
	} {
		if strings.Contains(lowerMsg, marker) {
			return true
		}
	}
	return false
}
