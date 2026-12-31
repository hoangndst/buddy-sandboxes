export type AgentDeleteResponse = {
  status?: "deleted" | "disabled";
  reason?: "" | "has_history";
  suspendedSchedules?: number;
  warmSandboxesDeleted?: number;
};

// "unknown" covers an older API that answers 204 without saying what happened.
export type AgentDeleteOutcome = "deleted" | "disabled" | "unknown";

export function agentDeleteOutcome(body: AgentDeleteResponse | undefined): AgentDeleteOutcome {
  return body?.status === "deleted" || body?.status === "disabled" ? body.status : "unknown";
}

export function agentDeleteMessage(body: AgentDeleteResponse | undefined) {
  const outcome = agentDeleteOutcome(body);
  if (outcome === "deleted") return { title: "Agent deleted" };
  if (outcome === "unknown") return { title: "Agent deleted or disabled" };
  const paused = body?.suspendedSchedules ?? 0;
  return {
    title: "Agent disabled",
    description: `It has task history, so it was kept.${paused > 0 ? ` ${paused} ${paused === 1 ? "schedule" : "schedules"} paused.` : ""}`,
  };
}

export function agentDeleteError(status: number, message: string) {
  if (status === 409) return "Cannot delete agent while tasks are active";
  if (status === 500) return "Internal server error";
  return message;
}

// Applies the outcome to a loaded list. A disabled agent leaves a list filtered to enabled ones.
export function applyAgentDelete<T extends { id: string; enabled?: boolean }>(agents: T[], id: string, outcome: AgentDeleteOutcome, enabledOnly = false) {
  if (outcome === "deleted" || (outcome === "disabled" && enabledOnly)) return agents.filter((agent) => agent.id !== id);
  if (outcome === "disabled") return agents.map((agent) => (agent.id === id ? { ...agent, enabled: false } : agent));
  return agents;
}
