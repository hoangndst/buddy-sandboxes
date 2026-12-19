import { stringify } from "yaml";
import type { Agent } from "@/app/(console)/agents/agent-types";
export function resourceYaml(
  kind: "Agent" | "Skill",
  name: string,
  spec: Record<string, unknown>,
) {
  return stringify(
    {
      apiVersion: "buddy.io/v1alpha1",
      kind,
      metadata: { name },
      spec: Object.fromEntries(
        Object.entries(spec).filter(
          ([, value]) => value !== undefined && value !== null && value !== "",
        ),
      ),
    },
    { lineWidth: 0, blockQuote: "literal" },
  );
}
export function agentYaml(agent: Agent) {
  const spec: Record<string, unknown> = {};
  for (const key of [
    "description",
    "harnessId",
    "modelName",
    "credentialId",
    "systemPrompt",
    "verificationCommand",
    "maxSteps",
    "timeoutSeconds",
    "verificationTimeoutSeconds",
    "enabled",
  ] as const) {
    const value = agent[key];
    if (typeof value === "number" && value <= 0) continue;
    spec[key] = value;
  }
  return resourceYaml("Agent", agent.name, spec);
}
