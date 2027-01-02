export type StatusKind =
  "success" | "running" | "waiting" | "error" | "paused" | "neutral";
export type StatusPresentation = {
  label: string;
  kind: StatusKind;
  tone: "success" | "warning" | "destructive" | "muted";
};
const states: Record<string, [string, StatusKind]> = {
  succeeded: ["Succeeded", "success"],
  success: ["Success", "success"],
  completed: ["Completed", "success"],
  done: ["Completed", "success"],
  passed: ["Passed", "success"],
  connected: ["Connected", "success"],
  ready: ["Ready", "success"],
  enabled: ["Enabled", "success"],
  active: ["Active", "success"],
  approved: ["Approved", "success"],
  approve: ["Approved", "success"],
  submitted: ["Submitted", "success"],
  accepted: ["Accepted", "success"],
  running: ["Running", "running"],
  verifying: ["Verifying", "running"],
  waking: ["Waking", "running"],
  resuming: ["Waking", "running"],
  inprogress: ["In progress", "running"],
  runningturn: ["Running", "running"],
  inputavailable: ["Running", "running"],
  pending: ["Pending", "waiting"],
  queued: ["Queued", "waiting"],
  starting: ["Starting", "waiting"],
  scheduled: ["Scheduled", "waiting"],
  creating: ["Creating", "waiting"],
  connecting: ["Connecting", "waiting"],
  waitingforinput: ["Waiting for input", "waiting"],
  awaitingapproval: ["Awaiting approval", "waiting"],
  approvalrequested: ["Awaiting approval", "waiting"],
  inputstreaming: ["Pending", "waiting"],
  suspending: ["Suspending", "waiting"],
  failed: ["Failed", "error"],
  error: ["Error", "error"],
  canceled: ["Canceled", "error"],
  cancelled: ["Canceled", "error"],
  terminated: ["Terminated", "error"],
  disconnected: ["Disconnected", "error"],
  budgetexceeded: ["Budget exceeded", "error"],
  testtamperingdetected: ["Tampering detected", "error"],
  deny: ["Denied", "error"],
  denied: ["Denied", "error"],
  expired: ["Expired", "paused"],
  superseded: ["Superseded", "neutral"],
  outputerror: ["Error", "error"],
  outputdenied: ["Denied", "error"],
  suspended: ["Sleeping", "paused"],
  sleeping: ["Sleeping", "paused"],
  idlecold: ["Sleeping", "paused"],
  waitingforinputdetached: ["Parked ($0), wakes on reply", "paused"],
  idlewarm: ["Warm", "success"],
  outputavailable: ["Completed", "success"],
  approvalresponded: ["Responded", "success"],
  none: ["Ready", "neutral"],
  archived: ["Archived", "neutral"],
  paused: ["Paused", "paused"],
  disabled: ["Disabled", "neutral"],
  skipped: ["Skipped", "neutral"],
  finished: ["Ended", "neutral"],
  unknown: ["Unknown", "neutral"],
};
export function statusPresentation(value?: string | null): StatusPresentation {
  const raw = value?.trim() || "Unknown";
  const key = raw.toLowerCase().replace(/[\s_-]+/g, "");
  const [label, kind] = states[key] ?? [
    raw.replace(/([a-z])([A-Z])/g, "$1 $2").replace(/[_-]+/g, " "),
    "neutral",
  ];
  return {
    label,
    kind,
    tone:
      kind === "error"
        ? "destructive"
        : kind === "waiting"
          ? "warning"
          : kind === "success" || kind === "running"
            ? "success"
            : "muted",
  };
}
export function traceStatus(value?: string | null) {
  const kind = statusPresentation(value).kind;
  return kind === "error"
    ? ("error" as const)
    : kind === "running"
      ? ("running" as const)
      : kind === "waiting"
        ? ("pending" as const)
        : undefined;
}

export function isActiveStatus(value?: string | null) {
  const kind = statusPresentation(value).kind;
  return (
    kind === "running" ||
    kind === "waiting" ||
    value?.trim().toLowerCase() === "waiting_for_input_detached"
  );
}
