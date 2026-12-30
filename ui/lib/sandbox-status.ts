export function sandboxDisplayStatus(sandbox: {
  phase?: string | null;
  suspensionPhase?: string | null;
  suspend?: boolean | null;
}): string {
  const suspension = sandbox.suspensionPhase?.trim().toLowerCase();
  if (suspension === "suspended") return "Sleeping";
  if (suspension === "suspending") return "Suspending";
  if (suspension === "resuming") return "Waking";
  if (!sandbox.suspensionPhase && sandbox.suspend) return "Suspending";
  return sandbox.phase?.trim() || "Unknown";
}

// True while the controller still has work to do, so the status changes without another action here.
export function sandboxIsChanging(sandbox: Parameters<typeof sandboxDisplayStatus>[0]): boolean {
  if (["succeeded", "failed"].includes(sandbox.phase?.trim().toLowerCase() ?? "")) return false;
  // The controller reports the old phase until it sees a new suspend or resume request.
  if (typeof sandbox.suspend === "boolean" && sandbox.suspend !== sandboxIsSleeping(sandbox)) return true;
  return ["pending", "suspending", "waking"].includes(sandboxDisplayStatus(sandbox).toLowerCase());
}

export function sandboxIsSleeping(sandbox: {
  suspensionPhase?: string | null;
}): boolean {
  return sandbox.suspensionPhase?.trim().toLowerCase() === "suspended";
}
