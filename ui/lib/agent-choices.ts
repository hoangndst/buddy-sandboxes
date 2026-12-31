import { inWorkspace, type Agent } from "@/app/(console)/agents/agent-types";

// Agents that can start new work here. The API refuses disabled agents and agents of other namespaces.
// `keepId` stays in the list, so an existing schedule still shows the agent it uses.
export function agentChoices<T extends Pick<Agent, "id" | "ownerKind" | "ownerNamespace" | "enabled">>(agents: T[], namespace: string, keepId = "") {
  return agents.filter((agent) => agent.id === keepId || (inWorkspace(agent, namespace) && agent.enabled !== false));
}
