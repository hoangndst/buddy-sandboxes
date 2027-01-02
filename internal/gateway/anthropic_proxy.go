package gateway

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/controlplane"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

const anthropicRequestLimit = 32 << 20
const providerEventStream = "text/event-stream"
const providerSSEDone = "[DONE]"

type AnthropicProxyConfig struct {
	HMACSecret      []byte
	ProxyAddr       string
	SystemNamespace string
	Store           *CredentialSessionStore
	SandboxState    SandboxAuthorizer
	Transport       http.RoundTripper
	BudgetEnforcer  *BudgetEnforcer
}

type anthropicProxy struct {
	store           *CredentialSessionStore
	secret          []byte
	client          *http.Client
	state           SandboxAuthorizer
	systemNamespace string
	budgetMu        sync.RWMutex
	budget          *BudgetEnforcer
}

func NewAnthropicProxy(cfg AnthropicProxyConfig) (http.Handler, error) {
	if cfg.Store == nil || cfg.SandboxState == nil {
		return nil, errors.New("credential session store and Sandbox state cache are required")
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
		cfg.Transport = &http.Transport{
			Proxy: func(r *http.Request) (*url.URL, error) {
				token, _ := r.Context().Value(egressProxyTokenContextKey{}).(string)
				if token == "" {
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
	}
	return &anthropicProxy{
		store:           cfg.Store,
		secret:          append([]byte(nil), cfg.HMACSecret...),
		client:          &http.Client{Transport: cfg.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		state:           cfg.SandboxState,
		systemNamespace: cfg.SystemNamespace,
		budget:          cfg.BudgetEnforcer,
	}, nil
}

// SetBudgetEnforcer configures the task budget enforcer used by the Anthropic proxy.
func (p *anthropicProxy) SetBudgetEnforcer(enforcer *BudgetEnforcer) {
	p.budgetMu.Lock()
	p.budget = enforcer
	p.budgetMu.Unlock()
}

func (p *anthropicProxy) budgetEnforcer() *BudgetEnforcer {
	p.budgetMu.RLock()
	b := p.budget
	p.budgetMu.RUnlock()
	return b
}

//nolint:gocyclo // Request validation, fixed-origin forwarding, and bounded streaming share one trust boundary.
func (p *anthropicProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	session, ok := credentialSessionFromContext(r.Context())
	if !ok || !p.store.isActive(session) {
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
	if !p.state.Allows(session.key.namespace, session.key.sandbox, session.key.creationID) {
		http.Error(w, "Provider service is unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodPost || r.URL.Path != providerAnthropicMessagesPath || r.URL.RawQuery != "" || r.URL.RawPath != "" || r.RequestURI != r.URL.Path {
		http.NotFound(w, r)
		return
	}
	contentTypes := r.Header.Values("Content-Type")
	if len(contentTypes) != 1 || contentTypes[0] != "application/json" {
		slog.Warn("anthropic proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "unsupported_content_type")
		http.Error(w, "Unsupported Content-Type", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, anthropicRequestLimit+1))
	if err != nil || len(body) == 0 || len(body) > anthropicRequestLimit {
		slog.Warn("anthropic proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "invalid_body_size")
		http.Error(w, "Invalid or oversized provider request body", http.StatusBadRequest)
		return
	}
	if !json.Valid(body) {
		slog.Warn("anthropic proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "invalid_json")
		http.Error(w, "Invalid provider request JSON", http.StatusBadRequest)
		return
	}
	if validateJSONNoDuplicateKeys(body) != nil {
		slog.Warn("anthropic proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "duplicate_json_keys")
		http.Error(w, "Duplicate JSON keys are not allowed", http.StatusBadRequest)
		return
	}
	var input struct {
		Model     string `json:"model"`
		MaxTokens int64  `json:"max_tokens"`
	}
	if json.Unmarshal(body, &input) != nil {
		slog.Warn("anthropic proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "invalid_json_object")
		http.Error(w, "Invalid provider request JSON object", http.StatusBadRequest)
		return
	}
	if input.Model == "" || credentials.ValidateModelName(input.Model) != nil {
		slog.Warn("anthropic proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "invalid_model")
		http.Error(w, "Invalid or missing model name", http.StatusBadRequest)
		return
	}
	if input.MaxTokens < 1 || input.MaxTokens > maxProviderOutputTokens {
		slog.Warn("anthropic proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "invalid_max_tokens")
		http.Error(w, "Invalid max_tokens value", http.StatusBadRequest)
		return
	}
	mediaReserve := estimateMediaReferenceTokens(body)
	inputReserve := addTokenEstimate(int64(len(body)), mediaReserve)
	reserved := addTokenEstimate(inputReserve, input.MaxTokens)
	if reserved == math.MaxInt64 {
		w.Header().Set("X-Buddy-Rate-Limited", "true")
		http.Error(w, "Provider request exceeds session budget", http.StatusTooManyRequests)
		return
	}
	reservationID, ok := p.store.reserve(session, reserved)
	if !ok {
		w.Header().Set("X-Buddy-Rate-Limited", "true")
		http.Error(w, "Provider session is busy or its quota is exhausted", http.StatusTooManyRequests)
		return
	}
	defer p.store.finishRequest(session)

	budgetRes, budgetStatus, budgetErrMsg := p.budgetEnforcer().Reserve(
		r.Context(), session.taskID, session.executionID, "anthropic", input.Model, inputReserve, input.MaxTokens,
	)
	if budgetStatus != 0 {
		p.store.reconcileReservation(session, reservationID, reserved, 0)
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
	ctx, cancel := context.WithTimeout(r.Context(), providerRequestTimeout)
	defer cancel()
	proxyToken, err := egressgateway.GenerateToken(egressgateway.Claims{Sub: "buddy-api", Ns: p.systemNamespace, Domains: []string{"api.anthropic.com"}, Exp: time.Now().Add(providerRequestTimeout + 30*time.Second).Unix()}, p.secret)
	if err != nil {
		http.Error(w, "Provider service unavailable", http.StatusServiceUnavailable)
		return
	}
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "Provider service unavailable", http.StatusServiceUnavailable)
		return
	}
	if cred.AuthType == "bearer" {
		upstream.Header.Set("Authorization", "Bearer "+cred.Key)
	} else {
		upstream.Header.Set("x-api-key", cred.Key)
	}
	upstream.Header.Set("anthropic-version", "2023-06-01")
	upstream.Header.Set("Content-Type", "application/json")
	accept := r.Header.Get("Accept")
	if accept != providerEventStream {
		accept = "application/json"
	}
	upstream.Header.Set("Accept", accept)
	if values := r.Header.Values("anthropic-beta"); len(values) == 1 && len(values[0]) <= 1024 && !strings.ContainsAny(values[0], "\r\n") {
		upstream.Header.Set("anthropic-beta", values[0])
	}
	if values := r.Header.Values("User-Agent"); len(values) == 1 && !strings.ContainsAny(values[0], "\r\n") {
		upstream.Header.Set("User-Agent", values[0])
	}
	upstream.ContentLength = int64(len(body))
	llmStart := time.Now()
	llmCtx, llmSpan := otel.Tracer("buddy-api").Start(upstream.Context(), telemetry.SpanGenAIChat,
		trace.WithAttributes(genAIChatSpanAttrs("anthropic", input.Model, session)...),
	)
	upstream = upstream.WithContext(context.WithValue(llmCtx, egressProxyTokenContextKey{}, proxyToken))
	response, err := p.client.Do(upstream)
	defer func() {
		llmDur := time.Since(llmStart)
		if finalUsage.Known {
			llmSpan.SetAttributes(
				attribute.Int64("gen_ai.usage.input_tokens", finalUsage.InputTokens),
				attribute.Int64("gen_ai.usage.output_tokens", finalUsage.OutputTokens),
				attribute.Int64("gen_ai.usage.cache_read_input_tokens", finalUsage.CacheReadTokens),
			)
			telemetry.RecordGenAITokenUsage("anthropic", input.Model, "input", finalUsage.InputTokens)
			telemetry.RecordGenAITokenUsage("anthropic", input.Model, "output", finalUsage.OutputTokens)
			telemetry.RecordGenAITokenUsage("anthropic", input.Model, "cache_read", finalUsage.CacheReadTokens)
		}
		llmSpan.End()
		metricModel := input.Model
		if upstreamStatusCode < 200 || upstreamStatusCode >= 300 || metricModel == "" {
			slog.Warn("upstream llm request failed",
				"provider", "anthropic",
				"model", input.Model,
				"status_code", upstreamStatusCode,
				"namespace", session.key.namespace,
				"sandbox", session.key.sandbox,
				"duration_ms", llmDur.Milliseconds(),
			)
			metricModel = "invalid"
		}
		telemetry.RecordGenAIOperation("anthropic", metricModel, strings.Contains(r.Header.Get("Accept"), providerEventStream), upstreamStatusCode, llmDur)
		telemetry.RecordSandboxLLMDuration(session.key.namespace, session.key.sandbox, llmDur)
	}()
	if err != nil {
		http.Error(w, "Provider request failed", http.StatusBadGateway)
		return
	}
	upstreamStatusCode = response.StatusCode
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 300 && response.StatusCode < 400 {
		p.store.reconcileReservation(session, reservationID, reserved, 0)
		http.Error(w, "Provider redirects are not supported", http.StatusBadGateway)
		return
	}
	if response.StatusCode >= http.StatusBadRequest {
		p.store.reconcileReservation(session, reservationID, reserved, 0)
	}
	for _, name := range []string{"Content-Type", "Cache-Control", "Request-Id"} {
		if v := response.Header.Get(name); v != "" && !strings.ContainsAny(v, "\r\n") {
			w.Header().Set(name, v)
		}
	}
	w.WriteHeader(response.StatusCode)
	flusher, _ := w.(http.Flusher)
	remaining := int64(maxProviderResponse)
	buf := make([]byte, 32<<10)
	isEventStream := strings.HasPrefix(strings.ToLower(response.Header.Get("Content-Type")), providerEventStream)
	scanner := newAnthropicUsageScanner(isEventStream)
	idle := time.AfterFunc(time.Minute, cancel)
	defer idle.Stop()
	reconcileStream := func(eof bool) {
		usage, complete := scanner.Finish()
		if response.StatusCode >= http.StatusBadRequest {
			return
		}
		if eof && complete {
			p.store.reconcileReservation(session, reservationID, reserved, usage.InputTokens+usage.OutputTokens)
			finalUsage = usage
			finalTurns = 1
			return
		}
		if !eof {
			p.store.reconcileReservation(session, reservationID, reserved, reserved)
		}
	}
	for remaining > 0 {
		size := int64(len(buf))
		if size > remaining {
			size = remaining
		}
		n, readErr := response.Body.Read(buf[:size])
		if n > 0 {
			idle.Reset(time.Minute)
			scanner.Feed(buf[:n])
			if _, err := w.Write(buf[:n]); err != nil {
				reconcileStream(false)
				return
			}
			remaining -= int64(n)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			reconcileStream(errors.Is(readErr, io.EOF))
			return
		}
	}
	reconcileStream(true)
}

type anthropicUsageScanner struct {
	isEventStream  bool
	lineBuf        []byte
	jsonBuf        []byte
	truncated      bool
	input          int64
	output         int64
	cacheRead      int64
	cacheCreation  int64
	hasInput       bool
	hasOutput      bool
	messageStopped bool
}

func newAnthropicUsageScanner(isEventStream bool) *anthropicUsageScanner {
	return &anthropicUsageScanner{isEventStream: isEventStream}
}

func (s *anthropicUsageScanner) Feed(chunk []byte) {
	if len(chunk) == 0 {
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

func (s *anthropicUsageScanner) appendLineBytes(part []byte) {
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

func (s *anthropicUsageScanner) processLine() {
	if s.truncated {
		s.truncated = false
		s.lineBuf = s.lineBuf[:0]
		return
	}
	line := strings.TrimSpace(string(s.lineBuf))
	s.lineBuf = s.lineBuf[:0]
	if !strings.HasPrefix(line, "data:") {
		return
	}
	payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
	if payload == "" || payload == providerSSEDone {
		return
	}
	var frame struct {
		Type    string `json:"type"`
		Message struct {
			Usage map[string]any `json:"usage"`
		} `json:"message"`
		Usage map[string]any `json:"usage"`
	}
	if json.Unmarshal([]byte(payload), &frame) != nil {
		return
	}
	switch frame.Type {
	case "message_start":
		s.applyUsageFields(frame.Message.Usage)
	case "message_delta":
		s.applyUsageFields(frame.Usage)
	case "message_stop":
		s.messageStopped = true
	}
}

func (s *anthropicUsageScanner) applyUsageFields(usage map[string]any) {
	if usage == nil {
		return
	}
	if value, ok := numericJSONField(usage["input_tokens"]); ok {
		s.input, s.hasInput = value, true
	}
	if value, ok := numericJSONField(usage["output_tokens"]); ok {
		// Keep the greatest cumulative count instead of summing repeated deltas.
		if !s.hasOutput || value > s.output {
			s.output = value
		}
		s.hasOutput = true
	}
	if value, ok := numericJSONField(usage["cache_read_input_tokens"]); ok && value > s.cacheRead {
		s.cacheRead = value
	}
	if value, ok := numericJSONField(usage["cache_creation_input_tokens"]); ok && value > s.cacheCreation {
		s.cacheCreation = value
	}
}

func (s *anthropicUsageScanner) Finish() (TokenUsage, bool) {
	if !s.isEventStream {
		usage, ok := parseAnthropicUsageDetails(s.jsonBuf, false)
		return usage, ok
	}
	if len(s.lineBuf) > 0 || s.truncated {
		s.processLine()
	}
	known := s.hasInput || s.hasOutput || s.cacheRead > 0 || s.cacheCreation > 0
	complete := s.messageStopped && s.hasInput && s.hasOutput
	return TokenUsage{
		InputTokens:         s.input,
		OutputTokens:        s.output,
		CacheReadTokens:     s.cacheRead,
		CacheCreationTokens: s.cacheCreation,
		Known:               known,
	}, complete
}

func parseAnthropicUsageDetails(body []byte, eventStream bool) (TokenUsage, bool) {
	if !eventStream {
		var response struct {
			Usage map[string]any `json:"usage"`
		}
		if json.Unmarshal(body, &response) != nil || response.Usage == nil {
			return TokenUsage{}, false
		}
		input, inputOK := numericJSONField(response.Usage["input_tokens"])
		output, outputOK := numericJSONField(response.Usage["output_tokens"])
		cacheRead, _ := numericJSONField(response.Usage["cache_read_input_tokens"])
		cacheCreation, _ := numericJSONField(response.Usage["cache_creation_input_tokens"])
		if !inputOK || !outputOK {
			return TokenUsage{}, false
		}
		return TokenUsage{
			InputTokens:         input,
			OutputTokens:        output,
			CacheReadTokens:     cacheRead,
			CacheCreationTokens: cacheCreation,
			Known:               true,
		}, true
	}

	scanner := newAnthropicUsageScanner(true)
	scanner.Feed(body)
	return scanner.Finish()
}
