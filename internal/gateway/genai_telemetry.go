package gateway

import (
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/hoangndst/buddy-sandboxes/internal/telemetry"
)

// recordGenAIResult finalizes the LLM span, emits token and latency metrics,
// and logs a structured warning on non-2xx or empty-model responses.
func recordGenAIResult(
	provider, model string,
	stream bool,
	statusCode int,
	dur time.Duration,
	usage TokenUsage,
	namespace, sandbox string,
	span trace.Span,
) {
	if usage.Known {
		span.SetAttributes(
			attribute.Int64("gen_ai.usage.input_tokens", usage.InputTokens),
			attribute.Int64("gen_ai.usage.output_tokens", usage.OutputTokens),
			attribute.Int64("gen_ai.usage.cache_read_input_tokens", usage.CacheReadTokens),
		)
		telemetry.RecordGenAITokenUsage(provider, model, "input", usage.InputTokens)
		telemetry.RecordGenAITokenUsage(provider, model, "output", usage.OutputTokens)
		telemetry.RecordGenAITokenUsage(provider, model, "cache_read", usage.CacheReadTokens)
	}
	span.End()
	metricModel := model
	if statusCode < 200 || statusCode >= 300 || metricModel == "" {
		slog.Warn("upstream llm request failed",
			"provider", provider,
			"model", model,
			"status_code", statusCode,
			"namespace", namespace,
			"sandbox", sandbox,
			"duration_ms", dur.Milliseconds(),
		)
		metricModel = "invalid"
	}
	telemetry.RecordGenAIOperation(provider, metricModel, stream, statusCode, dur)
	telemetry.RecordSandboxLLMDuration(namespace, sandbox, dur)
}
