export type CredentialBinding = {
  credentialName?: string;
  credentialService?: string;
};



export function credentialLabel(binding: CredentialBinding, id?: string | null) {
  return binding.credentialName?.trim() || (id ? "Unnamed credential" : "");
}

export type Attribution = {
  createdBy?: string;
  createdByDisplayName?: string;
  updatedBy?: string;
  updatedByDisplayName?: string;
};

export function attributionLabel(item: Attribution | null | undefined) {
  return item?.createdByDisplayName?.trim() || item?.createdBy?.trim() || "";
}

import type { DiscoveredCapabilities } from "@/lib/api-mode-compat";

export type ProviderCredential = {
  id: string;
  service: string;
  name: string;
  scope: string;
  baseUrl?: string;
  defaultModel?: string;
  apiMode?: string;
  discoveredCapabilities?: DiscoveredCapabilities;
};
