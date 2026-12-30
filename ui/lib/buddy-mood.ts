import { sandboxDisplayStatus } from "./sandbox-status.ts";
import { statusPresentation } from "./status.ts";

export type BuddyMood = "sleeping" | "idle" | "waiting" | "working" | "busy" | "happy" | "worried" | "lost" | "shy";

export type SystemSnapshot = {
  sandboxes: number;
  running: number;
  pending: number;
  activeTasks: number;
  // Names of recent sandboxes that failed, newest first.
  failed: string[];
};

export type SystemStatus = { mood: BuddyMood; title: string; detail: string; href: string; action?: string };

type OverviewSandbox = { name: string; phase?: string; suspensionPhase?: string; suspend?: boolean };
type OverviewCounts = {
  sandboxesTotal?: number;
  sandboxesRunning?: number;
  tasksActive?: number;
  recentSandboxes?: OverviewSandbox[];
};

const busyFrom = 5;

const plural = (value: number, one: string, many: string) => `${value.toLocaleString("en")} ${value === 1 ? one : many}`;

export function systemSnapshot(overview: OverviewCounts): SystemSnapshot {
  const recent = (overview.recentSandboxes ?? []).map((sandbox) => ({
    name: sandbox.name,
    kind: statusPresentation(sandboxDisplayStatus(sandbox)).kind,
  }));
  const sandboxes = overview.sandboxesTotal ?? recent.length;
  // When every sandbox is in the recent list, count there, because it knows about sleeping ones.
  const running =
    sandboxes <= recent.length ? recent.filter((item) => item.kind === "running").length : (overview.sandboxesRunning ?? 0);
  return {
    sandboxes,
    running,
    pending: recent.filter((item) => item.kind === "waiting").length,
    activeTasks: overview.tasksActive ?? 0,
    failed: recent.filter((item) => item.kind === "error").map((item) => item.name),
  };
}

// One place decides what the system looks like, so Buddy's face and the text next to it never disagree.
export function systemStatus(system: SystemSnapshot | null): SystemStatus {
  if (!system) {
    return { mood: "lost", title: "Buddy API is unreachable", detail: "Retrying in the background", href: "/" };
  }
  const detail = system.sandboxes
    ? `${system.running} of ${plural(system.sandboxes, "sandbox", "sandboxes")} running`
    : "No sandboxes yet";
  const sandboxes = { href: "/sandboxes", action: "View sandboxes" };
  if (system.failed.length === 1) {
    const [name] = system.failed;
    return { mood: "worried", title: `${name} failed`, detail, href: `/sandboxes/${encodeURIComponent(name)}`, action: "View sandbox" };
  }
  if (system.failed.length > 1) return { mood: "worried", title: `${system.failed.length} sandboxes failed`, detail, ...sandboxes };
  if (system.activeTasks > 0) {
    return {
      mood: system.activeTasks >= busyFrom ? "busy" : "working",
      title: `${plural(system.activeTasks, "task", "tasks")} in progress`,
      detail,
      href: "/tasks",
      action: "View tasks",
    };
  }
  if (system.pending > 0) return { mood: "waiting", title: `${plural(system.pending, "sandbox", "sandboxes")} starting`, detail, ...sandboxes };
  if (system.running > 0) return { mood: "idle", title: "All systems normal", detail, ...sandboxes };
  return { mood: "sleeping", title: "Nothing running", detail, ...sandboxes };
}
