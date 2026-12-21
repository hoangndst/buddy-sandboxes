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
};
export type Frame = { seq: number; type: string; data: EventData };
const record = (v: unknown): Record<string, unknown> =>
  v && typeof v === "object" && !Array.isArray(v)
    ? (v as Record<string, unknown>)
    : {};
const string = (...values: unknown[]) =>
  values.find((v) => typeof v === "string") as string | undefined;
export function eventText(value: unknown): string {
  if (typeof value === "string") return value;
  if (Array.isArray(value)) return value.map(eventText).join("\n");
  const v = record(value);
  return (
    string(v.text) ??
    (v.content ? eventText(v.content) : (JSON.stringify(value, null, 2) ?? ""))
  );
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
    text: string(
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
    is_error:
      d.is_error === true ||
      d.isError === true ||
      d.status === "failed" ||
      (typeof d.exitCode === "number" && d.exitCode !== 0),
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
    prompt: string(d.prompt, d.question, d.message, d.title),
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
  if (typeof d.delta === "string") normalized.delta = true;
  return { ...frame, data: normalized };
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
      merged.status = data.status ?? (data.delta ? "running" : "completed");
      merged.is_error = previous.is_error || data.is_error;
    }
    rows.set(key, {
      ...frame,
      seq: previousFrame ? previousFrame.seq : frame.seq,
      type: "tool_call",
      data: merged,
    });
  } else if (previous && type === "subagent") {
    const merged = { ...previous };
    for (const [k, value] of Object.entries(data))
      if (value !== undefined) merged[k] = value;
    rows.set(key, { ...frame, data: merged });
  } else if (previous && textPart) {
    rows.set(key, {
      ...frame,
      data: {
        ...previous,
        ...data,
        text: data.final
          ? data.text
          : (previous.text ?? "") + (data.text ?? ""),
      },
    });
  } else
    rows.set(
      key,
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
                    : "completed"
                  : data.status,
            },
          }
        : frame,
    );
}
