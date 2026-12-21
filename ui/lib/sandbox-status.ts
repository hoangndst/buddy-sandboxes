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

export function sandboxIsSleeping(sandbox: {
  suspensionPhase?: string | null;
}): boolean {
  return sandbox.suspensionPhase?.trim().toLowerCase() === "suspended";
}
