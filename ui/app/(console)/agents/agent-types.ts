import type { Attribution, CredentialBinding } from "@/lib/credential-label";

export type Agent = Attribution & CredentialBinding & { id: string; name: string; harnessId: string; ownerKind?: string; ownerNamespace?: string; credentialId?: string | null; enabled?: boolean; modelName?: string; description?: string; maxSteps?: number; timeoutSeconds?: number; identity?: string; systemPrompt?: string; verificationCommand?: string; verificationTimeoutSeconds?: number; threadCount?: number; taskCount?: number; lastActiveAt?: string | null; updatedAt?: string };

export function inWorkspace(agent: Pick<Agent, "ownerKind" | "ownerNamespace">, namespace: string) {
  return agent.ownerNamespace ? agent.ownerNamespace === namespace : agent.ownerKind === "platform";
}
