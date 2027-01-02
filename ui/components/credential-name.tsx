import Image from "next/image";
import type { CredentialBinding } from "@/lib/credential-label";

export function CredentialName({ binding, id, fallback = "", truncate = false }: { binding: CredentialBinding; id?: string | null; fallback?: string; truncate?: boolean }) {
  const service = binding.credentialService?.trim().toLowerCase();
  const name = binding.credentialName?.trim() || (id ? "Unnamed credential" : fallback);
  if (!name) return null;
  const logo = service === "openai" ? "/openai.svg" : service === "anthropic" ? "/claude.svg" : null;
  return <span className="inline-flex max-w-full min-w-0 items-center gap-2 align-middle" title={name}>
    {logo ? <Image src={logo} alt="" width={16} height={16} unoptimized className={`shrink-0 ${service === "openai" ? "dark:invert" : ""}`}/> : null}
    <span className={truncate ? "min-w-0 truncate" : "min-w-0 wrap-anywhere"}>{name}</span>
  </span>;
}
