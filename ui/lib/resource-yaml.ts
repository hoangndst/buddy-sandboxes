import type { Agent } from "@/app/(console)/agents/agent-types";
// JSON-quoted scalars are valid YAML and preserve Markdown and multiline prompts.
export function resourceYaml(
  kind: "Agent" | "Skill",
  name: string,
  spec: Record<string, unknown>,
) {
  return (
    `apiVersion: buddy.io/v1alpha1\nkind: ${kind}\nmetadata:\n  name: ${JSON.stringify(name)}\nspec:\n` +
    Object.entries(spec)
      .filter(
        ([, value]) => value !== undefined && value !== null && value !== "",
      )
      .map(([key, value]) => `  ${key}: ${JSON.stringify(value)}\n`)
      .join("")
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
