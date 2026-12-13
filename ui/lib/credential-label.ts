export type CredentialBinding = {
  credentialName?: string;
  credentialService?: string;
};



export function credentialLabel(binding: CredentialBinding, id?: string | null) {
  return binding.credentialName?.trim() || (id ? "Unnamed credential" : "");
}

export type ProviderCredential = {
  id: string;
  service: string;
  name: string;
  scope: string;
  defaultModel?: string;
};
