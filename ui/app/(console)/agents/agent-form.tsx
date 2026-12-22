"use client";

import { CredentialSelect } from "@/components/credential-select";
import type { ProviderCredential } from "@/lib/credential-label";
import { ControlSkeleton } from "@/components/loading-content";
import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { resolveHarnessProvider } from "@/lib/harness-provider";
import { resolveApiModeCompatibility } from "@/lib/api-mode-compat";
import { readGatewayError } from "@/lib/gateway-error";
import { CaretDown } from "@phosphor-icons/react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { MarkdownField } from "@/components/markdown-field";
import { toast } from "@/components/ui/toast";

type HarnessSummary = {
  id: string;
  name: string;
  provider?: string;
  requiresWorkspace: boolean;
  builtin: boolean;
  supportedApiModes: string[];
  preferredApiMode?: string;
};

export function AgentForm({ agent, canManage = false, namespace = "" }: { agent?: Agent; canManage?: boolean; namespace?: string; namespaceRole?: string; sharedNamespace?: boolean }) {
  const router = useRouter();
  const [harnesses, setHarnesses] = useState<HarnessSummary[]>();
  const [credentials, setCredentials] = useState<ProviderCredential[]>();
  const [harnessId, setHarnessId] = useState(agent?.harnessId ?? "");
  const [credentialId, setCredentialId] = useState(agent?.credentialId ?? "");
  const [ownerKind, setOwnerKind] = useState(agent?.ownerKind ?? (namespace ? "namespace" : "platform"));
  const [enabled, setEnabled] = useState(agent?.enabled !== false);
  const [description, setDescription] = useState(agent?.description ?? "");
  const [systemPrompt, setSystemPrompt] = useState(agent?.systemPrompt ?? "");
  const [busy, setBusy] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  useEffect(() => {
    const controller = new AbortController();
    const query = namespace ? `?namespace=${encodeURIComponent(namespace)}` : "";
    gatewayClientFetch(`/api/gateway/harnesses${query}`, { cache: "no-store", signal: controller.signal }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ items?: HarnessSummary[] }>;
    }).then(({ items = [] }) => {
      if (controller.signal.aborted) return;
      setHarnesses(items);
      setHarnessId((current) => current || items[0]?.id || "");
    }).catch((cause: unknown) => {
      if (controller.signal.aborted) return;
      setHarnesses([]);
      toast.add({ title: "Could not load runtimes", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
    return () => controller.abort();
  }, [namespace]);
  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/credentials", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ items?: ProviderCredential[] }>;
    }).then((data) => { if (current) setCredentials(data.items ?? []); }).catch((cause: unknown) => {
      if (!current) return; setCredentials([]); toast.add({ title: "Could not load provider credentials", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
    return () => { current = false; };
  }, []);
  async function save(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); setBusy(true);
    const form = new FormData(event.currentTarget);
    const value = (key: string) => String(form.get(key) ?? "").trim();
    const payload = {
      ...(!agent && value("id") ? { id: value("id") } : {}), name: value("name"), harnessId,
      ...(!agent ? { ownerKind, ...(ownerKind !== "platform" && namespace ? { ownerNamespace: namespace } : {}) } : {}),
      credentialId,
      modelName: value("modelName"), description: description.trim(),
      systemPrompt: systemPrompt.trim(), verificationCommand: value("verificationCommand"), enabled,
      ...(value("maxSteps") ? { maxSteps: Number(value("maxSteps")) } : {}), ...(value("timeoutSeconds") ? { timeoutSeconds: Number(value("timeoutSeconds")) } : {}),
      ...(value("verificationTimeoutSeconds") ? { verificationTimeoutSeconds: Number(value("verificationTimeoutSeconds")) } : {}),
    };
    try {
      const response = await fetch(agent ? `/api/gateway/agents/${encodeURIComponent(agent.id)}` : "/api/gateway/agents", { method: agent ? "PATCH" : "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(payload) });
      if (!response.ok) throw new Error((await response.text()) || `Could not ${agent ? "save" : "create"} agent (${response.status})`);
      toast.add({ title: agent ? "Agent updated" : "Agent created", type: "success" });
      router.push(agent ? `/agents/${encodeURIComponent(agent.id)}` : "/agents");
    } catch (cause) { toast.add({ title: "Could not save agent", description: cause instanceof Error ? cause.message : undefined, type: "error" }); setBusy(false); }
  }
  const choices = useMemo(() => {
    const out: Array<readonly [string, string]> = (harnesses ?? []).map((item) => [
      item.id,
      harnessNames[item.id] || item.name || item.id,
    ]);
    if (agent && !out.some(([id]) => id === agent.harnessId)) {
      out.push([agent.harnessId, harnessNames[agent.harnessId] || agent.harnessId]);
    }
    return out;
  }, [harnesses, agent]);
  const credentialService = resolveHarnessProvider(harnessId, harnesses);
  const compatibleCredentials = useMemo(
    () =>
      (credentials ?? []).filter(
        (item) =>
          ownerKind !== "platform" &&
          ["openai", "anthropic"].includes(item.service) &&
          (!credentialService || item.service === credentialService) &&
          item.scope === "namespace",
      ),
    [credentials, ownerKind, credentialService],
  );
  const selectedHarness = harnesses?.find((item) => item.id === harnessId);
  const selectedCredential = credentials?.find((item) => item.id === credentialId);
  const apiModeCompat = useMemo(
    () =>
      selectedCredential?.service === "openai"
        ? resolveApiModeCompatibility({
            harnessSupported: selectedHarness?.supportedApiModes,
            harnessPreferred: selectedHarness?.preferredApiMode,
            credentialApiMode: selectedCredential.apiMode,
            credentialDiscovered: selectedCredential.discoveredCapabilities?.supportedApiModes,
            credentialBaseUrl: selectedCredential.baseUrl,
          })
        : null,
    [selectedCredential, selectedHarness],
  );
  const ownerChoices = !agent && canManage && namespace ? ["platform", "namespace"] : [];
  return <form className="grid grid-cols-1 gap-8" onSubmit={save}>
    <FieldGroup>
      <FieldSet className="min-w-0"><FieldLegend>Agent</FieldLegend><div className="grid grid-cols-1 gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="agent-name">Name</FieldLabel><Input id="agent-name" name="name" defaultValue={agent?.name} required/></Field>{agent && <Field orientation="horizontal" className="min-h-9 items-center justify-between sm:translate-y-3 sm:self-center"><FieldLabel htmlFor="agent-enabled">Enabled</FieldLabel><Switch id="agent-enabled" checked={enabled} onCheckedChange={setEnabled}/></Field>}{!agent && <Field><FieldLabel htmlFor="agent-id">ID (optional)</FieldLabel><Input id="agent-id" name="id"/></Field>}</div></FieldSet>
      <FieldSet className="min-w-0"><FieldLegend>Runtime</FieldLegend><div className="grid grid-cols-1 gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="agent-harness">Runtime</FieldLabel>{harnesses === undefined ? <ControlSkeleton label="Loading runtimes" /> : <><Select value={harnessId} onValueChange={(value) => { if (value) { setHarnessId(value); setCredentialId(""); } }}><SelectTrigger id="agent-harness" className="w-full"><SelectValue placeholder="Choose a runtime">{harnessId && <><HarnessIcon id={harnessId}/>{choices.find(([id]) => id === harnessId)?.[1] || harnessNames[harnessId] || harnessId}</>}</SelectValue></SelectTrigger><SelectContent><SelectGroup>{choices.map(([id, name]) => <SelectItem key={id} value={id} disabled={!harnesses.some(h => h.id === id)}><HarnessIcon id={id}/>{name}</SelectItem>)}</SelectGroup></SelectContent></Select></>}</Field><Field><FieldLabel htmlFor="agent-model">Model name (optional)</FieldLabel><Input id="agent-model" name="modelName" defaultValue={agent?.modelName} placeholder="Optional default model"/></Field>
        {ownerKind !== "platform" && <Field><FieldLabel htmlFor="agent-credential">Provider credential (optional)</FieldLabel>{credentials === undefined ? <ControlSkeleton label="Loading credentials" /> : (
          <CredentialSelect
            id="agent-credential"
            value={credentialId}
            onChange={setCredentialId}
            credentials={compatibleCredentials}
            defaultLabel="No credential assigned" binding={agent}
          />
        )}{apiModeCompat?.status === "incompatible" ? <FieldDescription className="text-amber-700 dark:text-amber-300" role="alert">{apiModeCompat.reason}</FieldDescription> : <FieldDescription>Leave blank to choose a credential when starting a task.</FieldDescription>}</Field>}
        {ownerChoices.length > 0 && <Field><FieldLabel htmlFor="agent-owner-kind">Agent ownership</FieldLabel><Select items={{ namespace: "Namespace", platform: "Platform" }} value={ownerKind} onValueChange={(value) => { if (value) { setOwnerKind(value); setCredentialId(""); } }}><SelectTrigger id="agent-owner-kind" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup>{ownerChoices.map((kind) => <SelectItem key={kind} value={kind}>{kind === "platform" ? "Platform" : "Namespace"}</SelectItem>)}</SelectGroup></SelectContent></Select><FieldDescription>{ownerKind === "namespace" ? "Namespace members can use this agent." : "Available across the platform."}</FieldDescription></Field>}
      </div></FieldSet>
      <FieldSet className="min-w-0"><FieldLegend>Instructions</FieldLegend>
        <MarkdownField id="agent-description" label="Description" value={description} onChange={setDescription} rows={2} />
        <MarkdownField id="agent-system-prompt" label="System prompt" value={systemPrompt} onChange={setSystemPrompt} rows={4} />
      </FieldSet>
      <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
        <CollapsibleTrigger render={<Button type="button" variant="ghost" className="w-full justify-between px-0" aria-expanded={advancedOpen}/>}>Advanced options <CaretDown aria-hidden="true"/></CollapsibleTrigger>
        <CollapsibleContent className="mt-5 border-t pt-5">
          <FieldSet className="min-w-0"><FieldLegend>Execution</FieldLegend><Field><FieldLabel htmlFor="agent-verification">Verification command</FieldLabel><Input id="agent-verification" name="verificationCommand" defaultValue={agent?.verificationCommand}/></Field><div className="grid grid-cols-1 gap-4 sm:grid-cols-3">{([ ["maxSteps", "Max steps"], ["timeoutSeconds", "Timeout (sec)"], ["verificationTimeoutSeconds", "Verify timeout (sec)"] ] as const).map(([key, label]) => <Field key={key}><FieldLabel htmlFor={`agent-${key}`}>{label}</FieldLabel><Input id={`agent-${key}`} name={key} type="number" min="1" defaultValue={agent?.[key]}/></Field>)}</div></FieldSet>
        </CollapsibleContent>
      </Collapsible>
    </FieldGroup>
    <div className="flex justify-end gap-2 border-t pt-4"><Button type="button" variant="outline" nativeButton={false} render={<Link href={agent ? `/agents/${encodeURIComponent(agent.id)}` : "/agents"}/>}>Cancel</Button><Button type="submit" disabled={busy || !harnesses || !harnessId || (ownerKind !== "platform" && !credentials)}>{busy ? "Saving…" : agent ? "Save changes" : "Create agent"}</Button></div>
  </form>;
}
