package gateway

import (
	"bytes"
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
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/egressgateway"
	"github.com/klauspost/compress/zstd"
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
	providerResponseHeaderLimit = 60 * time.Second
	providerJSONContentType     = "application/json"
	errInvalidProviderRequest   = "Invalid provider request"
	openAIResponsesSubpath      = "/responses"
	openAIChatSubpath           = "/chat/completions"
	openAICompletionsSubpath    = "/completions"
	openAIEmbeddingsSubpath     = "/embeddings"
	openAIModerationsSubpath    = "/moderations"
)

// OpenAIProxyConfig configures the fixed-origin provider broker.
type OpenAIProxyConfig struct {
	HMACSecret   []byte
	ProxyAddr    string
	Store        *CredentialSessionStore
	SandboxState SandboxAuthorizer
	Transport    http.RoundTripper
}

// SandboxAuthorizer binds a credential session to the current Kubernetes Sandbox state.
type SandboxAuthorizer interface {
	Allows(namespace, name, creationID string) bool
	Ready() bool
}

type openAIProxy struct {
	store        *CredentialSessionStore
	secret       []byte
	client       *http.Client
	sandboxState SandboxAuthorizer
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
	if cfg.ProxyAddr == "" {
		cfg.ProxyAddr = "buddy-sandboxes-egress-gateway.buddy-sandboxes-system.svc.cluster.local:8080"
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
		store:        cfg.Store,
		secret:       append([]byte(nil), cfg.HMACSecret...),
		client:       &http.Client{Transport: cfg.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		sandboxState: cfg.SandboxState,
	}, nil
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
	body, accept, reserve, hasBody, status, errMsg := prepareOpenAIRequest(r, relPath, cred.DefaultModel)
	if status != 0 {
		if status == http.StatusTooManyRequests {
			w.Header().Set("X-Buddy-Rate-Limited", "true")
		}
		http.Error(w, errMsg, status)
		return
	}
	reservationID, ok := p.store.reserve(session, reserve)
	if !ok {
		w.Header().Set("X-Buddy-Rate-Limited", "true")
		http.Error(w, "Provider session is busy or its quota is exhausted", http.StatusTooManyRequests)
		return
	}
	defer p.store.finishRequest(session)

	upstreamURL, targetHost, err := buildOpenAIUpstreamURL(cred.BaseURL, r.URL.Query(), relPath)
	if err != nil {
		http.Error(w, "Invalid provider base URL", http.StatusBadGateway)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), providerRequestTimeout)
	defer cancel()
	sub := "buddy-api"
	ns := "buddy-sandboxes-system"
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
	var reqBody io.Reader
	if hasBody {
		reqBody = bytes.NewReader(body)
	}
	upstreamReq, err := http.NewRequestWithContext(ctx, r.Method, upstreamURL.String(), reqBody)
	if err != nil {
		http.Error(w, "Provider service unavailable", http.StatusServiceUnavailable)
		return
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
	upstreamReq = upstreamReq.WithContext(context.WithValue(upstreamReq.Context(), egressProxyTokenContextKey{}, proxyToken))
	response, err := p.client.Do(upstreamReq)
	if err != nil {
		http.Error(w, fmt.Sprintf("Provider request failed: %v", err), http.StatusBadGateway)
		return
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= http.StatusBadRequest {
		p.store.reconcileReservation(session, reservationID, reserve, 0)
	}
	if response.StatusCode >= http.StatusMultipleChoices && response.StatusCode < http.StatusBadRequest {
		http.Error(w, "Provider redirects are not supported", http.StatusBadGateway)
		return
	}
	for _, name := range []string{"Content-Type", "Cache-Control", "X-Request-ID"} {
		if value := response.Header.Get(name); value != "" && !strings.ContainsAny(value, "\r\n") {
			w.Header().Set(name, value)
		}
	}
	w.WriteHeader(response.StatusCode)
	flusher, _ := w.(http.Flusher)
	remaining := int64(maxProviderResponse)
	buffer := make([]byte, 32<<10)
	usageBody := make([]byte, 0, 16<<10)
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
			if len(usageBody)+n <= maxProviderResponse {
				usageBody = append(usageBody, buffer[:n]...)
			}
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				return
			}
			remaining -= int64(n)
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				return
			}
			mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
			if mediaType == providerJSONContentType || mediaType == "text/event-stream" {
				if used, ok := parseUsage(usageBody); ok {
					p.store.reconcileReservation(session, reservationID, reserve, used)
				}
			}
			return
		}
	}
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
		if strings.HasSuffix(basePath, "/v1") {
			upstreamURL.Path = path.Clean(basePath + relPath)
		} else {
			upstreamURL.Path = path.Clean(basePath + "/v1" + relPath)
		}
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
	if len(acceptValues) > 1 {
		return "", fmt.Errorf("multiple Accept headers")
	}
	accept := r.Header.Get("Accept")
	if accept == "" {
		accept = providerJSONContentType
	}
	if accept != providerJSONContentType && accept != "text/event-stream" {
		return "", fmt.Errorf("unsupported Accept header")
	}
	return accept, nil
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

func prepareOpenAIRequest(r *http.Request, relPath, defaultModel string) ([]byte, string, int64, bool, int, string) {
	accept, err := parseProviderAcceptHeader(r)
	if err != nil {
		slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "invalid_accept_header")
		return nil, "", 0, false, http.StatusBadRequest, errInvalidProviderRequest
	}
	if r.Method == http.MethodGet || r.Method == http.MethodDelete {
		if !isBodyEmpty(r) {
			slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "unexpected_request_body")
			return nil, "", 0, false, http.StatusBadRequest, errInvalidProviderRequest
		}
		return nil, accept, 0, false, 0, ""
	}
	if r.Header.Get("Content-Type") == "" && isBodyEmpty(r) && !requiresOpenAIJSONBody(relPath) {
		return nil, accept, 0, false, 0, ""
	}
	body, _, err := decodeProviderRequest(r)
	if err != nil {
		slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", err.Error())
		return nil, "", 0, false, http.StatusBadRequest, errInvalidProviderRequest
	}
	if err := validateJSONNoDuplicateKeys(body); err != nil {
		slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", "duplicate_json_keys")
		return nil, "", 0, false, http.StatusBadRequest, "Duplicate JSON keys are not allowed"
	}
	body, reserve, status, errMsg, reason := validateAndCapOpenAIJSON(body, relPath, defaultModel)
	if status != 0 {
		slog.Warn("openai proxy validation failed", "method", r.Method, "path", r.URL.Path, "reason", reason)
		return nil, "", 0, false, status, errMsg
	}
	return body, accept, reserve, true, 0, ""
}

func validateAndCapOpenAIJSON(body []byte, relPath, defaultModel string) ([]byte, int64, int, string, string) {
	var envelope struct {
		Model               string `json:"model"`
		MaxOutputTokens     int64  `json:"max_output_tokens"`
		MaxCompletionTokens int64  `json:"max_completion_tokens"`
		MaxTokens           int64  `json:"max_tokens"`
		N                   *int64 `json:"n"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, 0, http.StatusBadRequest, "Invalid provider request JSON", "invalid_json_envelope"
	}
	if (relPath == openAIChatSubpath || relPath == openAICompletionsSubpath) && envelope.N != nil && *envelope.N != 1 {
		return nil, 0, http.StatusBadRequest, "Unsupported choice count: n must be 1", "unsupported_choice_count"
	}
	var requestFields map[string]json.RawMessage
	if err := json.Unmarshal(body, &requestFields); err != nil {
		return nil, 0, http.StatusBadRequest, "Invalid provider request JSON object", "invalid_json_object"
	}
	if requestFields == nil {
		return nil, 0, http.StatusBadRequest, "Invalid provider request JSON object", "invalid_json_object"
	}

	bodyModified, ok := validateOpenAIModelField(requestFields, relPath, envelope.Model, defaultModel)
	if !ok {
		return nil, 0, http.StatusBadRequest, "Invalid or missing model name", "invalid_model"
	}
	outputBudget, capModified, ok := validateOpenAIEndpointTokens(
		requestFields, relPath, envelope.MaxOutputTokens, envelope.MaxCompletionTokens, envelope.MaxTokens,
	)
	if !ok {
		return nil, 0, http.StatusBadRequest, "Invalid output token limit", "invalid_output_tokens"
	}
	if bodyModified || capModified {
		var err error
		body, err = json.Marshal(requestFields)
		if err != nil {
			return nil, 0, http.StatusBadRequest, "Failed to encode provider request", "marshal_error"
		}
	}
	mediaReserve := estimateMediaReferenceTokens(body)
	reserve := addTokenEstimate(int64(len(body)), mediaReserve)
	reserve = addTokenEstimate(reserve, outputBudget)
	if reserve == math.MaxInt64 {
		return nil, 0, http.StatusTooManyRequests, "Provider request exceeds session budget", "session_budget_overflow"
	}
	return body, reserve, 0, "", ""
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

func parseUsage(body []byte) (int64, bool) {
	lines := strings.Split(string(body), "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "data:")
		line = strings.TrimSpace(line)
		if line == "" || line == "[DONE]" {
			continue
		}
		var value any
		if json.Unmarshal([]byte(line), &value) != nil {
			continue
		}
		if input, output, ok := findUsage(value); ok {
			return input + output, true
		}
	}
	return 0, false
}

func findUsage(value any) (int64, int64, bool) {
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
				return input, output, true
			}
			if total, totalOK := numericJSONField(raw["total_tokens"]); totalOK {
				return total, 0, true
			}
		}
		for _, child := range node {
			if input, output, ok := findUsage(child); ok {
				return input, output, true
			}
		}
	case []any:
		for _, child := range node {
			if input, output, ok := findUsage(child); ok {
				return input, output, true
			}
		}
	}
	return 0, 0, false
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
