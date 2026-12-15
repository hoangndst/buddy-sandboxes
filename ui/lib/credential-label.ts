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

export type ProviderCredential = {
  id: string;
  service: string;
  name: string;
  scope: string;
  defaultModel?: string;
};
