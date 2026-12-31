import { sandboxDisplayStatus } from "./sandbox-status.ts";
import { statusPresentation } from "./status.ts";

export type BuddyMood = "sleeping" | "idle" | "waiting" | "working" | "busy" | "happy" | "worried" | "lost";

export type ActivityPoint = { timestamp: string; tasks: number; tokens: number };
export type OverviewSandbox = { name: string; phase?: string; suspensionPhase?: string; suspend?: boolean; image?: string; createdAt?: string };
export type OverviewData = {
  namespace?: string;
  sandboxesTotal?: number;
  sandboxesRunning?: number;
  tasksTotal?: number;
  tasksActive?: number;
  agentsTotal?: number;
  credentialsTotal?: number;
  series24h?: ActivityPoint[];
  recentSandboxes?: OverviewSandbox[];
};

export type WorkspaceStatus = { mood: Exclude<BuddyMood, "happy">; title: string; href: string };

const busyFrom = 5;
const count = (value: number, one: string, many: string) => `${value.toLocaleString("en")} ${value === 1 ? one : many}`;

export function sandboxCounts(overview: OverviewData) {
  const recent = overview.recentSandboxes ?? [];
  const total = overview.sandboxesTotal ?? recent.length;
  // The recent list knows about sleeping sandboxes, so count there when it holds all of them.
  const running = total <= recent.length
    ? recent.filter((sandbox) => sandboxDisplayStatus(sandbox).toLowerCase() === "running").length
    : (overview.sandboxesRunning ?? 0);
  return { total, running };
}

function startingSandboxes(overview: OverviewData) {
  return (overview.recentSandboxes ?? []).map((sandbox) => sandboxDisplayStatus(sandbox).toLowerCase())
    .filter((status) => status === "waking" || (status !== "suspending" && statusPresentation(status).kind === "waiting")).length;
}

// One source for Buddy's mood and the status text, so the two always agree.
export function workspaceStatus(overview: OverviewData | null): WorkspaceStatus {
  if (!overview) return { mood: "lost", title: "Workspace status unavailable", href: "/" };
  // Work in progress outranks a failed sandbox, which can linger for days.
  const active = overview.tasksActive ?? 0;
  if (active > 0) return { mood: active >= busyFrom ? "busy" : "working", title: `${count(active, "task", "tasks")} in progress`, href: "/tasks" };

  const recent = (overview.recentSandboxes ?? []).map((sandbox) => ({ name: sandbox.name, status: sandboxDisplayStatus(sandbox).toLowerCase() }));
  const failed = recent.filter((item) => item.status === "failed" || item.status === "error");
  if (failed.length === 1) return { mood: "worried", title: `${failed[0].name} failed`, href: `/sandboxes/${encodeURIComponent(failed[0].name)}` };
  if (failed.length > 1) return { mood: "worried", title: `${failed.length} sandboxes failed`, href: "/sandboxes" };

  const starting = startingSandboxes(overview);
  if (starting > 0) return { mood: "waiting", title: `${count(starting, "sandbox", "sandboxes")} starting`, href: "/sandboxes" };

  const { total, running } = sandboxCounts(overview);
  if (running > 0) return { mood: "idle", title: "No active tasks", href: "/sandboxes" };
  return { mood: "sleeping", title: total ? "Nothing running" : "No sandboxes yet", href: "/sandboxes" };
}

const busyEvery = 30_000;
const quietEvery = 120_000;
const slowestRetry = 300_000;

// Polls quickly only while something is changing, and backs off after failed reads.
export function overviewPollInterval(overview: OverviewData | null | undefined, failures: number) {
  if (failures > 0) return Math.min(busyEvery * 2 ** (failures - 1), slowestRetry);
  if (!overview) return quietEvery;
  const changing = (overview.tasksActive ?? 0) > 0 || startingSandboxes(overview) > 0;
  return changing ? busyEvery : quietEvery;
}
