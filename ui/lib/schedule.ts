export type Schedule = {
  id: string;
  namespace: string;
  userId?: string | null;
  name: string;
  cronExpr: string;
  timezone: string;
  agentId: string;
  threadId?: string | null;
  workspaceName?: string;
  prompt: string;
  concurrencyPolicy: string;
  startingDeadlineSeconds?: number | null;
  preWakeSeconds: number;
  suspended: boolean;
  nextRunAt: string;
  preWakeAt?: string | null;
  preWokenForRunAt?: string | null;
  lastRunAt?: string | null;
  lastTaskId?: string | null;
  createdAt: string;
  updatedAt: string;
};

export const SCHEDULE_PRESETS = [
  { id: "hourly", label: "Hourly", cron: "0 * * * *" },
  { id: "daily", label: "Daily 9am", cron: "0 9 * * *" },
  { id: "weekdays", label: "Weekdays", cron: "0 9 * * 1-5" },
] as const;

export type SchedulePresetId = (typeof SCHEDULE_PRESETS)[number]["id"] | "custom";

export function presetForCron(expr: string): SchedulePresetId {
  const trimmed = expr.trim();
  return SCHEDULE_PRESETS.find((preset) => preset.cron === trimmed)?.id ?? "custom";
}

function padTime(value: string) {
  return value.padStart(2, "0");
}

export function describeCron(expr: string): string {
  const trimmed = expr.trim();
  const preset = SCHEDULE_PRESETS.find((item) => item.cron === trimmed);
  if (preset?.id === "hourly") return "Hourly";
  if (preset?.id === "daily") return "Daily at 09:00";
  if (preset?.id === "weekdays") return "Weekdays at 09:00";
  const parts = trimmed.split(/\s+/);
  if (parts.length !== 5) return trimmed;
  const [minute, hour, dayOfMonth, month, dayOfWeek] = parts;
  const clock =
    /^\d+$/.test(minute) && /^\d+$/.test(hour)
      ? `${padTime(hour)}:${padTime(minute)}`
      : null;
  if (clock && dayOfMonth === "*" && month === "*" && dayOfWeek === "*") {
    return `Daily at ${clock}`;
  }
  if (clock && dayOfMonth === "*" && month === "*" && dayOfWeek === "1-5") {
    return `Weekdays at ${clock}`;
  }
  if (clock && dayOfMonth === "1" && month === "*" && dayOfWeek === "*") {
    return `Monthly on day 1 at ${clock}`;
  }
  if (minute === "0" && hour === "*" && dayOfMonth === "*" && month === "*" && dayOfWeek === "*") {
    return "Hourly";
  }
  return trimmed;
}

export function timezoneItems() {
  const zones =
    typeof Intl !== "undefined" && "supportedValuesOf" in Intl
      ? Intl.supportedValuesOf("timeZone")
      : ["UTC"];
  const values = Array.from(new Set(["UTC", ...zones]));
  return values.map((value) => ({ value, label: value }));
}

export function concurrencyLabel(policy: string) {
  if (policy === "Allow" || policy === "Forbid" || policy === "Replace") return policy;
  return policy || "Forbid";
}

export type ScheduleRun = {
  id: string;
  status: string;
  prompt: string;
  scheduleId?: string | null;
  threadId?: string | null;
  agentId?: string | null;
  agentName?: string | null;
  workspaceName?: string;
  createdAt: string;
  updatedAt?: string;
  completedAt?: string | null;
  usedTurns?: number;
  usedInputTokens?: number;
  usedOutputTokens?: number;
  usedCachedTokens?: number;
  usedCostCents?: number;
};

const chicagoDateTime = new Intl.DateTimeFormat("en-US", {
  timeZone: "America/Chicago",
  month: "short",
  day: "numeric",
  year: "numeric",
  hour: "numeric",
  minute: "2-digit",
  second: "2-digit",
  timeZoneName: "short",
});

export function formatChicagoDateTime(iso: string | null | undefined): string {
  if (!iso) return "";
  const time = Date.parse(iso);
  if (!Number.isFinite(time)) return "";
  return chicagoDateTime.format(time);
}

export function formatRunDuration(startedAt: string, completedAt?: string | null): string {
  const start = Date.parse(startedAt);
  if (!Number.isFinite(start)) return "";
  if (!completedAt) return "In progress";
  const end = Date.parse(completedAt);
  if (!Number.isFinite(end) || end < start) return "";
  const ms = end - start;
  if (ms < 1000) return "<1s";
  const seconds = Math.max(0, Math.round(ms / 1000));
  if (seconds < 60) return `${seconds}s`;
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  const rest = seconds % 60;
  const parts: string[] = [];
  if (hours) parts.push(`${hours}h`);
  if (minutes) parts.push(`${minutes}m`);
  if (rest || parts.length === 0) parts.push(`${rest}s`);
  return parts.join(" ");
}
