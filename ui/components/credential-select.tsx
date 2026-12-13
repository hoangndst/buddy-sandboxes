"use client";

import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { credentialLabel, type CredentialBinding, type ProviderCredential } from "@/lib/credential-label";

type Props = {
  id: string;
  value: string;
  onChange: (id: string) => void;
  credentials: ProviderCredential[];
  defaultLabel?: string;
  binding?: CredentialBinding;
  className?: string;
};

export function CredentialSelect({ id, value, onChange, credentials, defaultLabel, binding, className }: Props) {
  const options = credentials.map((item) => ({
    value: item.id,
    label: credentialLabel({ credentialName: item.name, credentialService: item.service }),
    model: item.defaultModel,
  }));
  const selected = options.find((item) => item.value === value);
  const label = value
    ? selected?.label || (binding && credentialLabel(binding)) || "Unavailable credential"
    : defaultLabel;

  return (
    <Select value={value || (defaultLabel ? "" : null)} onValueChange={(next) => onChange(next ?? "")}>
      <SelectTrigger
        id={id}
        className={className ?? "w-full"}
        aria-required={!defaultLabel}
        disabled={!defaultLabel && !options.length}
      >
        <SelectValue className="min-w-0" placeholder={options.length ? "Select a credential" : "No credentials available"}>
          {label && <span className="truncate" title={label}>{label}</span>}
        </SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          {defaultLabel && <SelectItem value="">{defaultLabel}</SelectItem>}
          {options.map((item) => (
            <SelectItem key={item.value} value={item.value}>
              {item.label}{item.model && <span className="text-muted-foreground"> · {item.model}</span>}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}
