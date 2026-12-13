import type { CredentialBinding } from "@/lib/credential-label";

export type Agent = CredentialBinding & { id: string; name: string; harnessId: string; ownerKind?: string; ownerNamespace?: string; credentialId?: string | null; enabled?: boolean; modelName: string; description?: string; maxSteps?: number; timeoutSeconds?: number; systemPrompt?: string; verificationCommand?: string; verificationTimeoutSeconds?: number };
