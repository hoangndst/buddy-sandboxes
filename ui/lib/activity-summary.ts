import type { Frame } from "./execution-events.ts";

export function formatActivityDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return "";
  if (seconds < 1) return "<1s";
  const rounded = Math.max(1, Math.round(seconds));
  if (rounded < 60) return `${rounded}s`;
  const hours = Math.floor(rounded / 3600);
  const minutes = Math.floor((rounded % 3600) / 60);
  const rest = rounded % 60;
  const parts: string[] = [];
  if (hours) parts.push(`${hours}h`);
  if (minutes) parts.push(`${minutes}m`);
  if (rest || parts.length === 0) parts.push(`${rest}s`);
  return parts.join(" ");
}

function parseTime(value: unknown): number | undefined {
  if (typeof value !== "string" || !value.trim()) return undefined;
  const ms = Date.parse(value);
  return Number.isFinite(ms) ? ms : undefined;
}

function numberField(value: unknown): number | undefined {
  if (typeof value === "number" && Number.isFinite(value)) return value;
  if (typeof value === "string" && value.trim() !== "") {
    const parsed = Number(value);
    if (Number.isFinite(parsed)) return parsed;
  }
  return undefined;
}

export function frameDurationSeconds(frame: Frame): number | undefined {
  const data = frame.data;
  const explicitSeconds =
    numberField(data.durationSeconds) ?? numberField(data.duration_seconds);
  if (explicitSeconds != null && explicitSeconds >= 0) return explicitSeconds;
  const explicitMs =
    numberField(data.durationMs) ??
    numberField(data.duration_ms) ??
    numberField(data.elapsedMs) ??
    numberField(data.elapsed_ms);
  if (explicitMs != null && explicitMs >= 0) return explicitMs / 1000;
  const duration = numberField(data.duration);
  if (duration != null && duration >= 0)
    return duration >= 1000 ? duration / 1000 : duration;
  const start =
    parseTime(frame.ts) ??
    parseTime(data.startedAt) ??
    parseTime(data.started_at);
  const end =
    parseTime(frame.endedTs) ??
    parseTime(data.endedAt) ??
    parseTime(data.ended_at) ??
    parseTime(data.completedAt);
  if (start == null || end == null || end < start) return undefined;
  return (end - start) / 1000;
}

export function turnDurationSeconds(frames: Frame[]): number | undefined {
  let start: number | undefined;
  let end: number | undefined;
  for (const frame of frames) {
    const frameStart = parseTime(frame.ts);
    const frameEnd = parseTime(frame.endedTs) ?? frameStart;
    if (frameStart != null)
      start = start == null ? frameStart : Math.min(start, frameStart);
    if (frameEnd != null) end = end == null ? frameEnd : Math.max(end, frameEnd);
    const duration = frameDurationSeconds(frame);
    if (duration != null && frameStart != null) {
      const derivedEnd = frameStart + duration * 1000;
      end = end == null ? derivedEnd : Math.max(end, derivedEnd);
    }
  }
  if (start == null || end == null || end < start) return undefined;
  return (end - start) / 1000;
}

export function activitySummaryTitle({
  running,
  stepCount,
  durationSeconds,
  failedCount = 0,
}: {
  running: boolean;
  stepCount: number;
  durationSeconds?: number;
  failedCount?: number;
}): string {
  const steps = `${stepCount} ${stepCount === 1 ? "step" : "steps"}`;
  if (running) return stepCount > 0 ? `Working, ${steps}` : "Working";
  const duration =
    durationSeconds != null ? formatActivityDuration(durationSeconds) : "";
  const parts: string[] = [];
  if (duration) parts.push(`Worked for ${duration}`);
  parts.push(steps);
  if (failedCount > 0) parts.push(`${failedCount} failed`);
  return parts.join(", ");
}

export function isTurnActivityType(type: string) {
  return type === "reasoning" || type === "tool_call";
}

export type ActivityRunGroup<T> =
  | { kind: "activity"; items: T[] }
  | { kind: "item"; item: T };

export function groupActivityRuns<T>(
  items: readonly T[],
  isActivity: (item: T) => boolean,
  isHidden: (item: T) => boolean = () => false,
): ActivityRunGroup<T>[] {
  const groups: ActivityRunGroup<T>[] = [];
  let run: T[] = [];
  const flush = () => {
    if (!run.length) return;
    groups.push({ kind: "activity", items: run });
    run = [];
  };
  for (const item of items) {
    if (isHidden(item)) continue;
    if (isActivity(item)) {
      run.push(item);
      continue;
    }
    flush();
    groups.push({ kind: "item", item });
  }
  flush();
  return groups;
}
