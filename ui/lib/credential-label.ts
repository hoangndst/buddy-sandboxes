export type CredentialBinding = {
  credentialName?: string;
  credentialService?: string;
};

const serviceNames: Record<string, string> = { openai: "OpenAI", anthropic: "Anthropic" };

export function credentialLabel(binding: CredentialBinding, id?: string | null) {
  const service = binding.credentialService?.trim();
  return [binding.credentialName?.trim() || (id ? "Unnamed credential" : ""), service && (serviceNames[service] || service)]
    .filter(Boolean)
    .join(" · ");
}

export type ProviderCredential = {
  id: string;
  service: string;
  name: string;
  scope: string;
  defaultModel?: string;
};
