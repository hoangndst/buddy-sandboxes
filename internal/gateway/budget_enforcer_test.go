package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	sandboxesv1alpha1 "github.com/hoangndst/buddy-sandboxes/api/v1alpha1"
	"github.com/hoangndst/buddy-sandboxes/internal/credentials"
	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type mockBudgetStore struct {
	mu           sync.Mutex
	reserveErr   error
	reconcileErr error
	markErr      error
	task         *store.Task
	reserves     []struct {
		taskID string
		tokens int64
		cost   int64
	}
	reconciles []struct {
		taskID string
		rec    store.TaskBudgetReconciliation
	}
	marks []struct {
		taskID string
		reason string
	}
}

func (m *mockBudgetStore) ReserveTaskBudget(_ context.Context, taskID string, reserveTokens, reserveCostMicrocents int64, _ bool) (*store.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reserves = append(m.reserves, struct {
		taskID string
		tokens int64
		cost   int64
	}{taskID: taskID, tokens: reserveTokens, cost: reserveCostMicrocents})
	if m.reserveErr != nil {
		return nil, m.reserveErr
	}
	if m.task != nil {
		cp := *m.task
		return &cp, nil
	}
	return &store.Task{ID: taskID, Status: "running"}, nil
}

func (m *mockBudgetStore) ReconcileTaskBudget(_ context.Context, taskID string, rec store.TaskBudgetReconciliation) (*store.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reconciles = append(m.reconciles, struct {
		taskID string
		rec    store.TaskBudgetReconciliation
	}{taskID: taskID, rec: rec})
	if m.reconcileErr != nil {
		return nil, m.reconcileErr
	}
	if m.task != nil {
		m.task.UsedInputTokens += rec.InputTokens
		m.task.UsedOutputTokens += rec.OutputTokens
		m.task.UsedCachedTokens += rec.CachedTokens
		m.task.UsedTurns += rec.Turns
		m.task.UsedCostMicrocents += rec.CostMicrocents
		cp := *m.task
		return &cp, nil
	}
	return &store.Task{
		ID:                 taskID,
		Status:             "running",
		UsedInputTokens:    rec.InputTokens,
		UsedOutputTokens:   rec.OutputTokens,
		UsedCachedTokens:   rec.CachedTokens,
		UsedTurns:          rec.Turns,
		UsedCostMicrocents: rec.CostMicrocents,
	}, nil
}

func (m *mockBudgetStore) MarkTaskBudgetExceeded(_ context.Context, taskID, reason string) (*store.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.marks = append(m.marks, struct {
		taskID string
		reason string
	}{taskID: taskID, reason: reason})
	if m.markErr != nil {
		return nil, m.markErr
	}
	return &store.Task{ID: taskID, Status: "BudgetExceeded"}, nil
}

type failingReader struct {
	chunks [][]byte
	err    error
	idx    int
}

func (r *failingReader) Read(p []byte) (int, error) {
	if r.idx < len(r.chunks) {
		n := copy(p, r.chunks[r.idx])
		r.idx++
		return n, nil
	}
	return 0, r.err
}

func (r *failingReader) Close() error { return nil }

type mockMeter struct {
	noop.Meter
	mu      sync.Mutex
	records map[string]int64
}

type mockHistogram struct {
	noop.Int64Histogram
	meter *mockMeter
	name  string
}

func newMockMeter() *mockMeter {
	return &mockMeter{records: make(map[string]int64)}
}

func (m *mockMeter) Int64Histogram(name string, _ ...metric.Int64HistogramOption) (metric.Int64Histogram, error) {
	return &mockHistogram{meter: m, name: name}, nil
}

func (h *mockHistogram) Record(_ context.Context, incr int64, opts ...metric.RecordOption) {
	if h.name != "gen_ai.client.token.usage" {
		return
	}
	cfg := metric.NewRecordConfig(opts)
	set := cfg.Attributes()
	provider, _ := set.Value(attribute.Key("gen_ai.provider.name"))
	model, _ := set.Value(attribute.Key("gen_ai.request.model"))
	tokenType, _ := set.Value(attribute.Key("gen_ai.token.type"))
	key := provider.AsString() + "|" + model.AsString() + "|" + tokenType.AsString()
	h.meter.mu.Lock()
	h.meter.records[key] += incr
	h.meter.mu.Unlock()
}

func (m *mockMeter) snapshot() map[string]int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]int64, len(m.records))
	for k, v := range m.records {
		out[k] = v
	}
	return out
}

func TestBudgetEnforcerOpenAIChatStreamingAndOTelMetrics(t *testing.T) {
	meter := newMockMeter()
	budgetStore := &mockBudgetStore{}
	enforcer := NewBudgetEnforcer(BudgetEnforcerConfig{
		Store: budgetStore,
		Meter: meter,
	})

	sessStore := NewCredentialSessionStore()
	session := &credentialSession{
		key:         credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(1)},
		expiresAt:   time.Now().Add(time.Hour),
		taskID:      "task-1",
		executionID: "exec-1",
	}
	sessStore.byKey[session.key] = session

	var capturedBody []byte
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:     []byte("0123456789abcdef0123456789abcdef"),
		Store:          sessStore,
		SandboxState:   staticSandboxAuthorizer{allowed: true},
		BudgetEnforcer: enforcer,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			capturedBody, _ = io.ReadAll(r.Body)
			sse := strings.Join([]string{
				`data: {"id":"1","choices":[{"delta":{"content":"hi"}}]}`,
				``,
				`data: {"id":"2","choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120,"prompt_tokens_details":{"cached_tokens":40}}}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, providerOpenAIBasePrefix+"chat/completions", strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req = withTestProviderContext(req, session, "sk-test")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}

	var sent map[string]any
	if err := json.Unmarshal(capturedBody, &sent); err != nil {
		t.Fatalf("unmarshal upstream body: %v", err)
	}
	opts, ok := sent["stream_options"].(map[string]any)
	if !ok || opts["include_usage"] != true {
		t.Fatalf("expected stream_options.include_usage=true, got %#v", sent["stream_options"])
	}

	budgetStore.mu.Lock()
	defer budgetStore.mu.Unlock()
	if len(budgetStore.reserves) != 1 || budgetStore.reserves[0].tokens <= 0 || budgetStore.reserves[0].cost <= 0 {
		t.Fatalf("unexpected reserves: %+v", budgetStore.reserves)
	}
	if len(budgetStore.reconciles) != 1 {
		t.Fatalf("expected 1 reconcile, got %d", len(budgetStore.reconciles))
	}
	got := budgetStore.reconciles[0].rec
	if got.ExecutionID != "exec-1" || got.InputTokens != 60 || got.OutputTokens != 20 || got.CachedTokens != 40 || got.Turns != 1 {
		t.Fatalf("unexpected reconciliation: %+v", got)
	}
	if got.ReleasedTokens != budgetStore.reserves[0].tokens || got.ReleasedCostMicrocents != budgetStore.reserves[0].cost {
		t.Fatalf("expected full reservation release, got %+v vs reserve %+v", got, budgetStore.reserves[0])
	}
	price, _ := LookupModelPrice("gpt-4o")
	wantCost := CalculateCostMicrocents(price, 60, 20, 40, 0)
	if got.CostMicrocents != wantCost {
		t.Fatalf("cost=%d want=%d", got.CostMicrocents, wantCost)
	}

	metrics := meter.snapshot()
	if metrics["openai|gpt-4o|input"] != 60 || metrics["openai|gpt-4o|output"] != 20 || metrics["openai|gpt-4o|cache_read"] != 40 {
		t.Fatalf("unexpected OTel metrics: %+v", metrics)
	}
}

func TestOpenAIProxyStreamOptionsPreservedAndIncrementalResponsesSSE(t *testing.T) {
	sessStore := NewCredentialSessionStore()
	session := &credentialSession{
		key:       credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(2)},
		expiresAt: time.Now().Add(time.Hour),
	}
	sessStore.byKey[session.key] = session

	var bodies [][]byte
	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:   []byte("0123456789abcdef0123456789abcdef"),
		Store:        sessStore,
		SandboxState: staticSandboxAuthorizer{allowed: true},
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(r.Body)
			bodies = append(bodies, b)
			if strings.HasSuffix(r.URL.Path, "/responses") {
				sse := strings.Join([]string{
					`data: {"type":"response.created","response":{"usage":{"input_tokens":10,"output_tokens":1}}}`,
					`data: {"type":"response.completed","response":{"usage":{"input_tokens":50,"output_tokens":15,"input_tokens_details":{"cached_tokens":20}}}}`,
					`data: [DONE]`,
					``,
				}, "\n")
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       io.NopCloser(strings.NewReader(sse)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"usage":{"prompt_tokens":5,"completion_tokens":2}}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Explicit include_usage: false is preserved.
	req1 := httptest.NewRequest(http.MethodPost, providerOpenAIBasePrefix+"chat/completions", strings.NewReader(`{"model":"gpt-4o","stream":true,"stream_options":{"include_usage":false},"messages":[{"role":"user","content":"hi"}]}`))
	req1.Header.Set("Content-Type", "application/json")
	req1 = withTestProviderContext(req1, session, "sk-test")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK {
		t.Fatalf("status=%d", rec1.Code)
	}
	var sent1 map[string]any
	_ = json.Unmarshal(bodies[0], &sent1)
	if opts := sent1["stream_options"].(map[string]any); opts["include_usage"] != false {
		t.Fatalf("expected explicit include_usage=false preserved, got %#v", opts)
	}

	// Responses SSE retains latest usage (50 + 15 = 65).
	req2 := httptest.NewRequest(http.MethodPost, providerResponsesPath, strings.NewReader(`{"model":"gpt-4o","stream":true,"input":"hi"}`))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("Accept", "text/event-stream")
	req2 = withTestProviderContext(req2, session, "sk-test")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("status=%d", rec2.Code)
	}
	sessStore.mu.Lock()
	defer sessStore.mu.Unlock()
	if session.reservedTokens != 7+65 {
		t.Fatalf("expected session reservedTokens=72, got %d", session.reservedTokens)
	}
}

func TestBudgetEnforcerAnthropicCachedTokensAndMetrics(t *testing.T) {
	meter := newMockMeter()
	budgetStore := &mockBudgetStore{}
	enforcer := NewBudgetEnforcer(BudgetEnforcerConfig{
		Store: budgetStore,
		Meter: meter,
	})

	sessStore := NewCredentialSessionStore()
	session := &credentialSession{
		key:         credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(3)},
		expiresAt:   time.Now().Add(time.Hour),
		taskID:      "task-anth",
		executionID: "exec-anth",
	}
	sessStore.byKey[session.key] = session

	handler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret:     []byte("0123456789abcdef0123456789abcdef"),
		Store:          sessStore,
		SandboxState:   staticSandboxAuthorizer{allowed: true},
		BudgetEnforcer: enforcer,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			sse := strings.Join([]string{
				`event: message_start`,
				`data: {"type":"message_start","message":{"usage":{"input_tokens":30,"cache_read_input_tokens":100,"cache_creation_input_tokens":25}}}`,
				``,
				`event: message_delta`,
				`data: {"type":"message_delta","usage":{"output_tokens":15}}`,
				``,
				`event: message_stop`,
				`data: {"type":"message_stop"}`,
				``,
			}, "\n")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(sse)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req = withTestProviderContext(req, session, "sk-ant")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}

	budgetStore.mu.Lock()
	defer budgetStore.mu.Unlock()
	if len(budgetStore.reconciles) != 1 {
		t.Fatalf("expected 1 reconcile, got %d", len(budgetStore.reconciles))
	}
	got := budgetStore.reconciles[0].rec
	if got.InputTokens != 30 || got.OutputTokens != 15 || got.CachedTokens != 125 || got.Turns != 1 {
		t.Fatalf("unexpected anthropic reconciliation: %+v", got)
	}
	price, _ := LookupModelPrice("claude-sonnet-4-5")
	wantCost := CalculateCostMicrocents(price, 30, 15, 100, 25)
	if got.CostMicrocents != wantCost {
		t.Fatalf("cost=%d want=%d", got.CostMicrocents, wantCost)
	}

	metrics := meter.snapshot()
	if metrics["anthropic|claude-sonnet-4-5|input"] != 30 ||
		metrics["anthropic|claude-sonnet-4-5|output"] != 15 ||
		metrics["anthropic|claude-sonnet-4-5|cache_read"] != 100 ||
		metrics["anthropic|claude-sonnet-4-5|cache_creation"] != 25 {
		t.Fatalf("unexpected OTel metrics: %+v", metrics)
	}
}

func TestBudgetEnforcerPreFlightExceededAndFailClosed503(t *testing.T) {
	sessStore := NewCredentialSessionStore()
	session := &credentialSession{
		key:         credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(4)},
		expiresAt:   time.Now().Add(time.Hour),
		taskID:      "task-limit",
		executionID: "exec-limit",
	}
	sessStore.byKey[session.key] = session

	var callbackTask, callbackExec, callbackReason string
	budgetStore := &mockBudgetStore{reserveErr: store.ErrBudgetExceeded}
	enforcer := NewBudgetEnforcer(BudgetEnforcerConfig{
		Store: budgetStore,
		OnBudgetExceeded: func(taskID, execID, reason string) {
			callbackTask, callbackExec, callbackReason = taskID, execID, reason
		},
	})

	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:     []byte("0123456789abcdef0123456789abcdef"),
		Store:          sessStore,
		SandboxState:   staticSandboxAuthorizer{allowed: true},
		BudgetEnforcer: enforcer,
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("upstream should not be called on pre-flight budget error")
			return nil, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, providerOpenAIBasePrefix+"chat/completions", strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req = withTestProviderContext(req, session, "sk-test")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", rec.Code)
	}
	if rec.Header().Get(HeaderBudgetExceeded) != queryTrue || rec.Header().Get("Retry-After") != "86400" {
		t.Fatalf("missing budget headers: %v", rec.Header())
	}
	if callbackTask != "task-limit" || callbackExec != "exec-limit" || callbackReason == "" {
		t.Fatalf("unexpected callback args: %q %q %q", callbackTask, callbackExec, callbackReason)
	}
	if len(budgetStore.marks) != 1 || budgetStore.marks[0].taskID != "task-limit" {
		t.Fatalf("expected MarkTaskBudgetExceeded call, got %+v", budgetStore.marks)
	}

	// DB failure fails closed with 503.
	budgetStore.reserveErr = errors.New("postgres unavailable")
	req2 := httptest.NewRequest(http.MethodPost, providerOpenAIBasePrefix+"chat/completions", strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	req2.Header.Set("Content-Type", "application/json")
	req2 = withTestProviderContext(req2, session, "sk-test")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 fail-closed, got %d", rec2.Code)
	}

	sessStore.mu.Lock()
	defer sessStore.mu.Unlock()
	if session.reservedTokens != 0 || session.inFlight != 0 {
		t.Fatalf("expected session reservation released, got reserved=%d inFlight=%d", session.reservedTokens, session.inFlight)
	}
}

func TestBudgetEnforcerAlwaysReconcilesOn400AbortedAndOvershoot(t *testing.T) {
	sessStore := NewCredentialSessionStore()
	session := &credentialSession{
		key:         credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(5)},
		expiresAt:   time.Now().Add(time.Hour),
		taskID:      "task-reconcile",
		executionID: "exec-reconcile",
	}
	sessStore.byKey[session.key] = session

	maxTokens := int64(200)
	budgetStore := &mockBudgetStore{
		task: &store.Task{ID: "task-reconcile", Status: "running", MaxTotalTokens: &maxTokens},
	}
	var exceededCount int
	enforcer := NewBudgetEnforcer(BudgetEnforcerConfig{
		Store: budgetStore,
		OnBudgetExceeded: func(string, string, string) {
			exceededCount++
		},
	})

	mode := "400"
	anthHandler, err := NewAnthropicProxy(AnthropicProxyConfig{
		HMACSecret:     []byte("0123456789abcdef0123456789abcdef"),
		Store:          sessStore,
		SandboxState:   staticSandboxAuthorizer{allowed: true},
		BudgetEnforcer: enforcer,
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			switch mode {
			case "400":
				return &http.Response{
					StatusCode: http.StatusBadRequest,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"error":"bad"}`)),
				}, nil
			case "abort":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
					Body:       &failingReader{chunks: [][]byte{[]byte("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":5}}}\n")}, err: io.ErrUnexpectedEOF},
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":120,"output_tokens":100}}`)),
				}, nil
			}
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	send := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, providerAnthropicMessagesPath, strings.NewReader(`{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req = withTestProviderContext(req, session, "sk-ant")
		rec := httptest.NewRecorder()
		anthHandler.ServeHTTP(rec, req)
		return rec
	}

	if rec := send(); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	mode = "abort"
	_ = send()
	mode = "overshoot"
	if rec := send(); rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	budgetStore.mu.Lock()
	defer budgetStore.mu.Unlock()
	if len(budgetStore.reconciles) != 3 {
		t.Fatalf("expected 3 reconciles (400, abort, overshoot), got %d", len(budgetStore.reconciles))
	}
	if budgetStore.reconciles[0].rec.Turns != 0 || budgetStore.reconciles[0].rec.ReleasedTokens == 0 {
		t.Fatalf("expected 400 to release reservation with 0 turns: %+v", budgetStore.reconciles[0].rec)
	}
	if budgetStore.reconciles[1].rec.Turns != 1 || budgetStore.reconciles[1].rec.ReleasedTokens == 0 ||
		budgetStore.reconciles[1].rec.InputTokens != budgetStore.reconciles[1].rec.ReleasedTokens ||
		budgetStore.reconciles[1].rec.CostMicrocents <= 0 {
		t.Fatalf("expected aborted 2xx stream to charge conservative reserve and 1 turn: %+v", budgetStore.reconciles[1].rec)
	}
	if exceededCount != 1 || len(budgetStore.marks) != 1 {
		t.Fatalf("expected post-stream overshoot to trigger mark & callback once, got exceededCount=%d marks=%d", exceededCount, len(budgetStore.marks))
	}
}

type mockTaskAwareCaps struct {
	gotTaskID string
	gotExecID string
}

func (m *mockTaskAwareCaps) IssuePending(context.Context, string, string, string, string, string, string, time.Time, []string) (string, []byte, error) {
	return "tok", []byte("hash"), nil
}

func (m *mockTaskAwareCaps) IssuePendingWithTask(_ context.Context, _, _, _, _, _, _ string, _ time.Time, _ []string, taskID, executionID string) (string, []byte, error) {
	m.gotTaskID = taskID
	m.gotExecID = executionID
	return "tok-task", []byte("hash-task"), nil
}

func (m *mockTaskAwareCaps) Activate(context.Context, []byte, string) error              { return nil }
func (m *mockTaskAwareCaps) Revoke(context.Context, []byte) error                        { return nil }
func (m *mockTaskAwareCaps) RevokeSandbox(context.Context, string, string, string) error { return nil }

type mockStaticCredPolicy struct{}

func (mockStaticCredPolicy) HasForSandbox(context.Context, string, string, string, string) (bool, error) {
	return true, nil
}
func (mockStaticCredPolicy) GetRecordForSandbox(context.Context, string, string, string, string) (credentials.Record, error) {
	return credentials.Record{Key: "sk-test"}, nil
}

func TestProviderBindingThreadsTaskAndExecutionID(t *testing.T) {
	caps := &mockTaskAwareCaps{}
	sbx := &sandboxesv1alpha1.Sandbox{ObjectMeta: metav1.ObjectMeta{Name: "sbx", Namespace: "ns"}}
	hash, err := BuildProviderBinding(context.Background(), mockStaticCredPolicy{}, caps, ProviderBindingParams{
		UserID:      "u1",
		Namespace:   "ns",
		SandboxName: "sbx",
		CreationID:  "c1",
		Provider:    credentials.ServiceOpenAI,
		TaskID:      "task-42",
		ExecutionID: "exec-42",
	}, sbx)
	if err != nil {
		t.Fatalf("BuildProviderBinding: %v", err)
	}
	if string(hash) != "hash-task" || caps.gotTaskID != "task-42" || caps.gotExecID != "exec-42" {
		t.Fatalf("unexpected task binding: hash=%q task=%q exec=%q", string(hash), caps.gotTaskID, caps.gotExecID)
	}
}

func TestBudgetEnforcerUnknownPriceFailsClosed(t *testing.T) {
	budgetStore := &mockBudgetStore{reserveErr: store.ErrUnknownModelPrice}
	enforcer := NewBudgetEnforcer(BudgetEnforcerConfig{Store: budgetStore})

	res, status, msg := enforcer.Reserve(context.Background(), "task-cost", "exec-1", "openai", "gpt-unpriced-custom", 100, 50)
	if res != nil || status != http.StatusBadRequest || !strings.Contains(msg, "gpt-unpriced-custom") {
		t.Fatalf("expected 400 fail-closed for unknown model price, got res=%v status=%d msg=%q", res, status, msg)
	}
}

func TestBudgetEnforcerChargesReserveOn2xxMissingUsage(t *testing.T) {
	budgetStore := &mockBudgetStore{}
	enforcer := NewBudgetEnforcer(BudgetEnforcerConfig{Store: budgetStore})

	res, status, _ := enforcer.Reserve(context.Background(), "task-2xx", "exec-2", "openai", "gpt-4o", 500, 100)
	if res == nil || status != 0 {
		t.Fatalf("expected reservation to succeed, got status=%d", status)
	}
	res.Reconcile(TokenUsage{Known: false}, 0, http.StatusOK)

	budgetStore.mu.Lock()
	defer budgetStore.mu.Unlock()
	if len(budgetStore.reconciles) != 1 {
		t.Fatalf("expected 1 reconcile, got %d", len(budgetStore.reconciles))
	}
	rec := budgetStore.reconciles[0].rec
	if rec.Turns != 1 || rec.InputTokens != 600 || rec.CostMicrocents <= 0 || rec.ReleasedTurns != 1 {
		t.Fatalf("expected conservative charge on 200 without usage, got %+v", rec)
	}
}

func TestBudgetEnforcerSkipsNonInferenceOpenAIMethods(t *testing.T) {
	budgetStore := &mockBudgetStore{reserveErr: store.ErrUnknownModelPrice}
	enforcer := NewBudgetEnforcer(BudgetEnforcerConfig{Store: budgetStore})

	sessStore := NewCredentialSessionStore()
	session := &credentialSession{
		key:         credentialSessionKey{namespace: "tenant-a", sandbox: "work", creationID: encodedToken(2)},
		expiresAt:   time.Now().Add(time.Hour),
		taskID:      "task-meta",
		executionID: "exec-meta",
	}
	sessStore.byKey[session.key] = session

	handler, err := NewOpenAIProxy(OpenAIProxyConfig{
		HMACSecret:     []byte("0123456789abcdef0123456789abcdef"),
		Store:          sessStore,
		SandboxState:   staticSandboxAuthorizer{allowed: true},
		BudgetEnforcer: enforcer,
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"data":[]}`)),
			}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, providerOpenAIBasePrefix + "models"},
		{http.MethodDelete, providerOpenAIBasePrefix + "responses/resp_123"},
	} {
		req := withTestProviderContext(httptest.NewRequest(tc.method, tc.path, nil), session, "sk-test")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s expected 200 without budget admission, got %d: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if len(budgetStore.reserves) != 0 || len(budgetStore.reconciles) != 0 {
		t.Fatalf("expected zero budget reserve/reconcile calls for non-inference methods, got reserves=%d reconciles=%d", len(budgetStore.reserves), len(budgetStore.reconciles))
	}
}
