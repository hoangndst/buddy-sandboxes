import { isActiveStatus, statusPresentation } from "./status.ts";

export type EventData = Record<string, unknown> & {
  id?: string;
  key?: string;
  command?: string;
  text?: string;
  done?: boolean;
  final?: boolean;
  name?: string;
  status?: string;
  input?: unknown;
  output?: unknown;
  error?: string;
  message?: string;
  entries?: { content: string; status: string }[];
  path?: string;
  op?: string;
  phase?: string;
  diff?: string;
  inputTokens?: number;
  outputTokens?: number;
  cachedTokens?: number;
  contextUsed?: number;
  contextWindow?: number;
  costMicrocents?: number;
  truncated?: boolean;
  request_id?: string;
  kind?: string;
  prompt?: string;
  tool?: string;
  options?: unknown[];
  decision?: string;
  delta?: boolean;
  is_error?: boolean;
  isError?: boolean;
  action?: string;
  code?: string;
};
export type Frame = {
  seq: number;
  type: string;
  data: EventData;
  ts?: string;
  endedTs?: string;
  // Status rows only: what earlier status events said before this one replaced them.
  progress?: Progress;
};
export type Progress = {
  // The last phase before the run ended.
  stage?: string;
  outcome?: string;
  error?: string;
};
const record = (v: unknown): Record<string, unknown> =>
  v && typeof v === "object" && !Array.isArray(v)
    ? (v as Record<string, unknown>)
    : {};
const string = (...values: unknown[]) =>
  values.find((v) => typeof v === "string" && v.trim() !== "") as
    | string
    | undefined;
export function normalizeRequestID(value: unknown): string | undefined {
  if (typeof value === "string") {
    const trimmed = value.trim();
    return trimmed || undefined;
  }
  if (typeof value === "number" && Number.isFinite(value)) {
    return String(value);
  }
  return undefined;
}
const lower = (value?: string | null) => (value ?? "").trim().toLowerCase();
export function isTerminalPhase(phase?: string | null): boolean {
  return ["completed", "finished", "succeeded", "failed", "cancelled"].includes(lower(phase));
}
export function isCancelledOutcome(outcome?: string | null) {
  return ["cancelled", "canceled"].includes(lower(outcome));
}
export function isFailedOutcome(outcome?: string | null) {
  return statusPresentation(outcome).kind === "error" && !isCancelledOutcome(outcome);
}
// How a run ended. "finished" only closes the event stream, so it never counts as an outcome.
// The execution's own status wins once it has settled. Before that, the events decide.
export function executionOutcome(status?: string | null, progress?: Progress): string {
  const own = (status ?? "").trim();
  if (own && !isActiveStatus(own) && !isWaitingPhase(own)) return own;
  return progress?.outcome ?? "";
}
export function isWaitingPhase(phase?: string | null): boolean {
  const normalized = (phase ?? "").trim().toLowerCase();
  return (
    normalized === "waiting_for_input" ||
    normalized === "waiting_for_input_detached"
  );
}
export function inputTargetLabel(data: EventData): string {
  const toolCall = record(data.toolCall);
  const rawInput = record(toolCall.rawInput);
  const inputObj = record(data.input);
  return (
    string(
      data.command,
      rawInput.command,
      rawInput.filepath,
      rawInput.filePath,
      rawInput.path,
      inputObj.command,
      typeof data.input === "string" ? data.input : undefined,
      toolCall.title,
      data.tool,
      data.reason,
      data.prompt,
    ) ?? ""
  );
}
export function lastInputResponseSeqs(rows: [string, Frame][]): Map<string, number> {
  const out = new Map<string, number>();
  for (const [, f] of rows) {
    if (f.type !== "input_response") continue;
    const reqID = normalizeRequestID(f.data.request_id ?? f.data.requestId);
    if (!reqID) continue;
    const prev = out.get(reqID) ?? -1;
    if (f.seq > prev) out.set(reqID, f.seq);
  }
  return out;
}
export function isInputAnswered(
  frame: Frame,
  responseSeqs: Map<string, number>,
): boolean {
  const reqID = normalizeRequestID(
    frame.data.request_id ?? frame.data.requestId,
  );
  if (!reqID) return false;
  const respSeq = responseSeqs.get(reqID);
  return respSeq !== undefined && respSeq > frame.seq;
}
export function answeredInputIDs(rows: [string, Frame][]): Set<string> {
  const out = new Set<string>();
  const responseSeqs = lastInputResponseSeqs(rows);
  for (const [id] of responseSeqs) out.add(id);
  return out;
}
export function eventText(value: unknown): string {
  if (typeof value === "string") return value;
  if (Array.isArray(value)) return value.map(eventText).join("\n");
  const v = record(value);
  if (typeof v.text === "string") return v.text;
  return v.content ? eventText(v.content) : (JSON.stringify(value, null, 2) ?? "");
}
export function normalizeEvent(frame: Frame): Frame {
  const d = frame.data;
  const item = record(d.item);
  const usage = Object.keys(record(d.usage)).length ? record(d.usage) : d;
  const content = record(d.content);
  const steps = d.entries ?? d.plan ?? d.steps;
  const normalized: EventData = {
    ...d,
    id: string(
      d.id,
      d.tool_call_id,
      d.tool_use_id,
      d.toolCallId,
      d.itemId,
      d.call_id,
      item.id,
    ),
    name: string(d.name, d.title, d.tool, item.name, d.command),
    text: ["message", "reasoning"].includes(frame.type)
      ? ([
          d.text,
          typeof d.delta === "string" ? d.delta : undefined,
          content.text,
        ].find((v) => typeof v === "string") as string | undefined)
      : string(
          d.text,
          typeof d.delta === "string" ? d.delta : undefined,
          content.text,
        ),
    input: d.input ?? d.rawInput ?? item.input ?? d.command,
    output:
      d.output ??
      d.rawOutput ??
      d.aggregatedOutput ??
      (frame.type === "tool_result" ? (d.content ?? d.text) : undefined),
    inputTokens:
      usage.inputTokens != null || usage.input_tokens != null
        ? Number(usage.inputTokens ?? usage.input_tokens)
        : undefined,
    outputTokens:
      usage.outputTokens != null || usage.output_tokens != null
        ? Number(usage.outputTokens ?? usage.output_tokens)
        : undefined,
    cachedTokens:
      usage.cachedTokens != null ||
      usage.cache_read_input_tokens != null ||
      usage.cached_input_tokens != null ||
      record(usage.inputTokenDetails).cachedTokens != null
        ? Number(
            usage.cachedTokens ??
              usage.cache_read_input_tokens ??
              usage.cached_input_tokens ??
              record(usage.inputTokenDetails).cachedTokens,
          )
        : undefined,
    costMicrocents:
      d.costMicrocents ??
      (typeof usage.cost === "number" ? usage.cost * 1e8 : undefined),
    entries: Array.isArray(steps)
      ? steps.map((v) => {
          const step = record(v);
          return {
            content: String(step.content ?? step.step ?? step.title ?? ""),
            status: String(step.status ?? "pending"),
          };
        })
      : undefined,
    tool: string(d.tool, d.tool_name, record(d.toolCall).title, d.command),
    prompt: string(d.prompt, d.question, d.message, d.reason, d.title),
    request_id: normalizeRequestID(d.request_id ?? d.requestId),
    command: string(
      d.command,
      record(record(d.toolCall).rawInput).command,
      record(record(d.toolCall).rawInput).filepath,
      record(record(d.toolCall).rawInput).filePath,
      record(record(d.toolCall).rawInput).path,
    ),
  };
  if (
    !normalized.text &&
    ["message", "reasoning"].includes(frame.type) &&
    d.content
  )
    normalized.text = eventText(d.content);
  if (
    frame.type === "tool_result" &&
    normalized.output === undefined &&
    typeof d.delta === "string"
  )
    normalized.output = d.delta;
  if (frame.type === "tool_call" || frame.type === "tool_result") {
    const result = record(d.result);
    normalized.is_error =
      d.is_error === true ||
      d.isError === true ||
      result.is_error === true ||
      result.isError === true ||
      d.status === "failed" ||
      (typeof d.exitCode === "number" && d.exitCode !== 0);
  }
  if (typeof d.delta === "string") normalized.delta = true;
  return { ...frame, data: normalized };
}
function stampFrame(previous: Frame | undefined, next: Frame): Frame {
  return {
    ...next,
    ts: previous?.ts ?? next.ts,
    endedTs: next.ts ?? previous?.endedTs ?? next.endedTs,
  };
}
// Text of an error that may be a string or an object with a message.
export function errorText(value: unknown): string | undefined {
  if (typeof value === "string") return string(value);
  const v = record(value);
  return string(v.message, v.text, v.error);
}
function nextProgress(previous: Progress = {}, data: EventData): Progress {
  const phase = lower(data.phase ?? data.status);
  const error = errorText(data.error) ?? previous.error;
  // The gateway closes every stream with "finished", whatever happened.
  if (phase === "finished") return { ...previous, error };
  if (isTerminalPhase(phase)) return { ...previous, outcome: phase, error };
  // The gateway verifies after the agent reports its result.
  if (phase === "verifying") return { ...previous, stage: phase, error };
  return { stage: phase || previous.stage };
}
export function foldEvent(rows: Map<string, Frame>, raw: Frame) {
  const frame = normalizeEvent(raw);
  const { seq, type, data } = frame;
  const tool = type === "tool_call" || type === "tool_result";
  const lastVisibleText = [...rows.entries()]
    .reverse()
    .find(
      ([, f]) => f.type !== "log" && f.type !== "status" && f.type !== "usage",
    );
  const textPart = ["message", "reasoning"].includes(type);
  const lastInputResponse = Math.max(
    0,
    ...[...rows.values()]
      .filter((f) => f.type === "input_response")
      .map((f) => f.seq),
  );
  const finalSnapshot =
    textPart && data.final && !data.id
      ? [...rows.entries()]
          .reverse()
          .find(
            ([, f]) =>
              f.type === type &&
              !f.data.final &&
              f.seq > lastInputResponse,
          )
      : undefined;
  const key =
    typeof data.key === "string" && data.key
      ? data.key
      : tool && data.id
        ? "tool:" + data.id
        : type === "file_change" && (data.path || data.id)
          ? "file:" + (data.path || data.id)
          : type === "subagent" && data.id
            ? "subagent:" + data.id
            : type === "input_required" && data.request_id
              ? "input:" + data.request_id
              : finalSnapshot
            ? finalSnapshot[0]
            : textPart && data.id
              ? type + ":" + data.id
              : textPart &&
                  lastVisibleText?.[1].type === type &&
                  !lastVisibleText[1].data.id &&
                  !lastVisibleText[1].data.final
                ? lastVisibleText[0]
                : ["plan", "usage", "status"].includes(type)
                  ? type
                  : String(seq);
  const previousFrame = rows.get(key);
  const previous = previousFrame?.data;
  if (previous && tool) {
    const merged = { ...previous };
    for (const [k, value] of Object.entries(data))
      if (value !== undefined) merged[k] = value;
    if (type === "tool_result") {
      merged.output =
        data.delta === true
          ? eventText(previous.output ?? "") + eventText(data.output ?? "")
          : (data.output ?? previous.output);
      merged.is_error = previous.is_error || data.is_error;
      merged.status = merged.is_error
        ? "failed"
        : (typeof data.status === "string" && data.status.trim()) ||
          (data.delta ? "running" : "completed");
    }
    rows.set(
      key,
      stampFrame(previousFrame, {
        ...frame,
        seq: previousFrame ? previousFrame.seq : frame.seq,
        type: "tool_call",
        data: merged,
      }),
    );
  } else if (type === "status") {
    const progress = nextProgress(previousFrame?.progress, data);
    const phase = lower(data.phase) === "finished" && progress.outcome ? progress.outcome : data.phase;
    rows.set(key, stampFrame(undefined, { ...frame, data: { ...data, phase }, progress }));
  } else if (previous && type === "subagent") {
    const merged = { ...previous };
    for (const [k, value] of Object.entries(data))
      if (value !== undefined) merged[k] = value;
    rows.set(key, stampFrame(previousFrame, { ...frame, data: merged }));
  } else if (previous && textPart) {
    rows.set(
      key,
      stampFrame(previousFrame, {
        ...frame,
        data: {
          ...previous,
          ...data,
          text: data.final
            ? data.text || previous.text
            : (previous.text ?? "") + (data.text ?? ""),
        },
      }),
    );
  } else
    rows.set(
      key,
      stampFrame(
        undefined,
        tool
          ? {
              ...frame,
              type: "tool_call",
              data: {
                ...data,
                status:
                  type === "tool_result"
                    ? data.delta
                      ? "running"
                      : data.is_error
                        ? "failed"
                        : "completed"
                    : data.status,
              },
            }
          : frame,
      ),
    );
}
