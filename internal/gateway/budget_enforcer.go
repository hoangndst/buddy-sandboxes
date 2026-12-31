package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/hoangndst/buddy-sandboxes/internal/store"
	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const (
	// HeaderBudgetExceeded is set on HTTP 429 responses triggered by task budget exhaustion.
	HeaderBudgetExceeded = "Buddy-Budget-Exceeded"
	// BudgetExceededRetryAfterSeconds is the Retry-After value returned when a task budget is exhausted.
	BudgetExceededRetryAfterSeconds = "86400"

	budgetReconcileTimeout = 5 * time.Second
)

// TaskBudgetStore defines the atomic persistence operations required for task budget enforcement.
type TaskBudgetStore interface {
	ReserveTaskBudget(ctx context.Context, taskID string, reserveTokens, reserveCostMicrocents int64, priceKnown bool) (*store.Task, error)
	ReconcileTaskBudget(ctx context.Context, taskID string, rec store.TaskBudgetReconciliation) (*store.Task, error)
	MarkTaskBudgetExceeded(ctx context.Context, taskID, reason string) (*store.Task, error)
}

// BudgetEnforcerConfig configures atomic task budget enforcement and OTel GenAI token metrics.
type BudgetEnforcerConfig struct {
	Store            TaskBudgetStore
	OnBudgetExceeded func(taskID, execID, reason string)
	Meter            metric.Meter
}

// TokenUsage captures provider-reported token counts for a single LLM call.
type TokenUsage struct {
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	Known               bool
}

// BudgetEnforcer enforces per-task token, cost, and turn budgets across LLM proxy requests.
type BudgetEnforcer struct {
	store            TaskBudgetStore
	onBudgetExceeded func(taskID, execID, reason string)
	tokenUsageHist   metric.Int64Histogram
}

// NewBudgetEnforcer creates a BudgetEnforcer with OTel GenAI token usage instrumentation.
func NewBudgetEnforcer(cfg BudgetEnforcerConfig) *BudgetEnforcer {
	meter := cfg.Meter
	if meter == nil {
		meter = otel.Meter("github.com/hoangndst/buddy-sandboxes/internal/gateway")
	}
	hist, err := meter.Int64Histogram(
		telemetry.MetricGenAITokenUsage,
		metric.WithDescription("Number of input and output tokens used by GenAI client requests"),
		metric.WithUnit("{token}"),
	)
	if err != nil {
		slog.Warn("failed to initialize gen_ai.client.token.usage histogram", "error", err)
	}
	return &BudgetEnforcer{
		store:            cfg.Store,
		onBudgetExceeded: cfg.OnBudgetExceeded,
		tokenUsageHist:   hist,
	}
}

type budgetReservation struct {
	enforcer               *BudgetEnforcer
	taskID                 string
	execID                 string
	provider               string
	model                  string
	reservedTokens         int64
	reservedCostMicrocents int64
	reconciled             bool
}

// Reserve atomically reserves estimated tokens and cost for a task-scoped request.
// Returns (nil, 0, "") when no task budget store or taskID is bound.
// Fails closed with 503 on DB errors and 429 on ErrBudgetExceeded.
func (e *BudgetEnforcer) Reserve(
	ctx context.Context,
	taskID, execID, provider, model string,
	reserveInputTokens, reserveOutputTokens int64,
) (*budgetReservation, int, string) {
	if e == nil || e.store == nil || taskID == "" {
		return nil, 0, ""
	}

	inEst := clampNonNegative(reserveInputTokens)
	outEst := clampNonNegative(reserveOutputTokens)
	reserveTokens := addTokenEstimate(inEst, outEst)

	var reserveCostMicrocents int64
	price, priceKnown := LookupModelPrice(model)
	if priceKnown {
		reserveCostMicrocents = CalculateCostMicrocents(price, inEst, outEst, 0, 0)
	}

	if _, err := e.store.ReserveTaskBudget(ctx, taskID, reserveTokens, reserveCostMicrocents, priceKnown); err != nil {
		if errors.Is(err, store.ErrBudgetExceeded) {
			e.markExceeded(ctx, taskID, execID, "task budget exceeded before request")
			return nil, http.StatusTooManyRequests, "Task budget exceeded"
		}
		if errors.Is(err, store.ErrUnknownModelPrice) {
			return nil, http.StatusBadRequest, fmt.Sprintf("Model %q has no configured price for cost-budgeted task", model)
		}
		slog.Error("failed to reserve task budget; failing closed", "task_id", taskID, "execution_id", execID, "error", err)
		return nil, http.StatusServiceUnavailable, "Task budget service unavailable"
	}

	return &budgetReservation{
		enforcer:               e,
		taskID:                 taskID,
		execID:                 execID,
		provider:               provider,
		model:                  model,
		reservedTokens:         reserveTokens,
		reservedCostMicrocents: reserveCostMicrocents,
	}, 0, ""
}

// Reconcile releases the reserved budget and records actual usage and cost.
// When an upstream 2xx response completes or aborts without reported usage, it charges the
// conservative reserved estimate rather than zeroing out a potentially billable call.
// It is safe to call multiple times (e.g. from defer); only the first call executes.
func (r *budgetReservation) Reconcile(usage TokenUsage, turns, upstreamStatusCode int) {
	if r == nil || r.reconciled {
		return
	}
	r.reconciled = true

	if r.enforcer == nil {
		return
	}
	if usage.Known {
		r.enforcer.RecordTokenUsage(r.provider, r.model, usage)
	}
	if r.enforcer.store == nil || r.taskID == "" {
		return
	}

	inTokens := clampNonNegative(usage.InputTokens)
	outTokens := clampNonNegative(usage.OutputTokens)
	cacheRead := clampNonNegative(usage.CacheReadTokens)
	cacheCreate := clampNonNegative(usage.CacheCreationTokens)
	if turns < 0 {
		turns = 0
	}

	var actualCost int64
	if usage.Known {
		if price, ok := LookupModelPrice(r.model); ok {
			actualCost = CalculateCostMicrocents(price, inTokens, outTokens, cacheRead, cacheCreate)
		}
	}

	billable := upstreamStatusCode >= http.StatusOK && upstreamStatusCode < http.StatusMultipleChoices
	if billable && (!usage.Known || turns == 0) {
		if turns == 0 {
			turns = 1
		}
		if !usage.Known {
			inTokens = r.reservedTokens
			outTokens = 0
			cacheRead = 0
			cacheCreate = 0
			actualCost = r.reservedCostMicrocents
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), budgetReconcileTimeout)
	defer cancel()

	task, err := r.enforcer.store.ReconcileTaskBudget(ctx, r.taskID, store.TaskBudgetReconciliation{
		ExecutionID:            r.execID,
		InputTokens:            inTokens,
		OutputTokens:           outTokens,
		CachedTokens:           cacheRead + cacheCreate,
		Turns:                  turns,
		CostMicrocents:         actualCost,
		ReleasedTokens:         r.reservedTokens,
		ReleasedTurns:          1,
		ReleasedCostMicrocents: r.reservedCostMicrocents,
	})
	if err != nil {
		slog.Error("failed to reconcile task budget", "task_id", r.taskID, "execution_id", r.execID, "error", err)
		return
	}

	if reason, exceeded := checkTaskBudgetOvershoot(task); exceeded {
		r.enforcer.markExceeded(ctx, r.taskID, r.execID, reason)
	}
}

// RecordTokenUsage emits OTel GenAI token usage metrics for a completed call.
func (e *BudgetEnforcer) RecordTokenUsage(provider, model string, usage TokenUsage) {
	if e == nil || e.tokenUsageHist == nil || !usage.Known {
		return
	}
	ctx := context.Background()
	record := func(tokenType string, count int64) {
		if count <= 0 {
			return
		}
		e.tokenUsageHist.Record(ctx, count, metric.WithAttributes(
			attribute.String(telemetry.AttrGenAIProviderName, provider),
			attribute.String(telemetry.AttrGenAIRequestModel, model),
			attribute.String(telemetry.AttrGenAITokenType, tokenType),
		))
	}
	record("input", usage.InputTokens)
	record("output", usage.OutputTokens)
	record("cache_read", usage.CacheReadTokens)
	record("cache_creation", usage.CacheCreationTokens)
}

func (e *BudgetEnforcer) markExceeded(ctx context.Context, taskID, execID, reason string) {
	markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budgetReconcileTimeout)
	defer cancel()

	if _, err := e.store.MarkTaskBudgetExceeded(markCtx, taskID, reason); err != nil {
		slog.Error("failed to mark task budget exceeded", "task_id", taskID, "execution_id", execID, "error", err)
	}
	if e.onBudgetExceeded != nil {
		e.onBudgetExceeded(taskID, execID, reason)
	}
}

func checkTaskBudgetOvershoot(task *store.Task) (string, bool) {
	if task == nil {
		return "", false
	}
	totalTokens := task.UsedInputTokens + task.UsedOutputTokens + task.UsedCachedTokens
	if task.MaxTotalTokens != nil && totalTokens > *task.MaxTotalTokens {
		return fmt.Sprintf("task token budget exceeded (%d > %d)", totalTokens, *task.MaxTotalTokens), true
	}
	if task.MaxCostMicrocents != nil && task.UsedCostMicrocents > *task.MaxCostMicrocents {
		return fmt.Sprintf("task cost budget exceeded (%d > %d microcents)", task.UsedCostMicrocents, *task.MaxCostMicrocents), true
	}
	if task.MaxTurns != nil && task.UsedTurns > *task.MaxTurns {
		return fmt.Sprintf("task turn budget exceeded (%d > %d)", task.UsedTurns, *task.MaxTurns), true
	}
	return "", false
}

func writeBudgetExceededError(w http.ResponseWriter, msg string) {
	w.Header().Set(HeaderBudgetExceeded, "true")
	w.Header().Set("Retry-After", BudgetExceededRetryAfterSeconds)
	http.Error(w, msg, http.StatusTooManyRequests)
}
