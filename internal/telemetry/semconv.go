package telemetry

// Shared OpenTelemetry attribute, span, and metric names used across
// control-plane and gateway packages. High-cardinality identifiers
// (task, execution, sandbox, pod, user) belong on spans and logs only,
// never on metric labels.
const (
	// Resource / span correlation attributes.
	AttrNamespace   = "buddy.namespace"
	AttrSandboxName = "buddy.sandbox.name"
	AttrTaskID      = "buddy.task.id"
	AttrExecutionID = "buddy.execution.id"
	AttrAgentID     = "buddy.agent.id"
	AttrErrorType   = "error.type"

	// OpenTelemetry GenAI attributes.
	AttrGenAIOperationName  = "gen_ai.operation.name"
	AttrGenAIAgentName      = "gen_ai.agent.name"
	AttrGenAIAgentID        = "gen_ai.agent.id"
	AttrGenAIConversationID = "gen_ai.conversation.id"
	AttrGenAIProviderName   = "gen_ai.provider.name"
	AttrGenAIRequestModel   = "gen_ai.request.model"
	AttrGenAITokenType      = "gen_ai.token.type"

	// Standard span operation names.
	SpanTaskExecute     = "buddy.task.execute"
	SpanSandboxAcquire  = "buddy.sandbox.acquire"
	SpanRunnerControl   = "buddy.runner.control"
	SpanGenAIChat       = "gen_ai.chat"
	SpanToolExecute     = "gen_ai.execute_tool"
	SpanSandboxReap     = "buddy.sandbox.reap"
	SpanSandboxShutdown = "buddy.sandbox.release"

	// Standard metric names (low-cardinality labels only).
	MetricGenAITokenUsage        = "gen_ai.client.token.usage"
	MetricGenAIOperationDuration = "gen_ai.client.operation.duration"
	MetricGenAIInferenceDuration = "gen_ai.client.inference.duration"
	MetricGenAIInvokeDuration    = "gen_ai.invoke_agent.duration"
	MetricGenAIToolDuration      = "gen_ai.execute_tool.duration"
	MetricSandboxAcquireDuration = "buddy.sandbox.acquire.duration"
	MetricSandboxTerminations    = "buddy.sandbox.terminations"
	MetricSandboxReaperActions   = "buddy.sandbox.reaper.actions"
)
