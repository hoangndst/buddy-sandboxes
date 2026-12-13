export type CredentialBinding = {
  credentialName?: string;
  credentialService?: string;
};

const serviceNames: Record<string, string> = { openai: "OpenAI", anthropic: "Anthropic" };

export function credentialLabel(binding: CredentialBinding, id?: string | null) {
  const service = binding.credentialService?.trim();
  return [binding.credentialName?.trim() || id, service && (serviceNames[service] || service)]
    .filter(Boolean)
    .join(" · ");
}
