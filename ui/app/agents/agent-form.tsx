"use client";

import { ControlSkeleton } from "@/components/loading-content";
import { useEffect, useState } from "react";
import Link from "next/link";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { CaretDown } from "@phosphor-icons/react";
import type { Agent } from "@/app/agents/agent-types";
import type { Harness } from "@/app/agents/harnesses-console";
import { HarnessIcon } from "@/app/agents/harness-icon";
import { harnessNames } from "@/app/agents/harness-names";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { MarkdownContent } from "@/components/markdown-content";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { toast } from "@/components/ui/toast";

type ProviderCredential = { id: string; service: string; name: string; scope: string; defaultModel?: string };

export function AgentForm({ agent, canManage = false, namespace = "", namespaceRole = "member", sharedNamespace = false }: { agent?: Agent; canManage?: boolean; namespace?: string; namespaceRole?: string; sharedNamespace?: boolean }) {
  const [harnesses, setHarnesses] = useState<Harness[]>();
  const [credentials, setCredentials] = useState<ProviderCredential[]>();
  const [harnessId, setHarnessId] = useState(agent?.harnessId ?? (canManage ? "" : "codex"));
  const [credentialId, setCredentialId] = useState(agent?.credentialId ?? "");
  const [ownerKind, setOwnerKind] = useState(agent?.ownerKind ?? (canManage ? "platform" : "user"));
  const [enabled, setEnabled] = useState(agent?.enabled !== false);
  const [description, setDescription] = useState(agent?.description ?? "");
  const [systemPrompt, setSystemPrompt] = useState(agent?.systemPrompt ?? "");
  const [descriptionMode, setDescriptionMode] = useState("edit");
  const [systemPromptMode, setSystemPromptMode] = useState("edit");
  const [busy, setBusy] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  useEffect(() => {
    if (!canManage) return;
    gatewayClientFetch("/api/gateway/admin/harnesses", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ items?: Harness[] }>;
    }).then(({ items = [] }) => { setHarnesses(items); setHarnessId((current) => current || items.find((item) => item.enabled)?.id || ""); }).catch((cause: unknown) => { setHarnesses([]); toast.add({ title: "Could not load harnesses", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
  }, [canManage]);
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
      window.location.assign(agent ? `/agents/${encodeURIComponent(agent.id)}` : "/agents");
    } catch (cause) { toast.add({ title: "Could not save agent", description: cause instanceof Error ? cause.message : undefined, type: "error" }); setBusy(false); }
  }
  const choices = canManage ? (harnesses ?? []).filter((item) => item.enabled).map((item) => [item.id, item.name || harnessNames[item.id] || item.id] as const) : Object.entries(harnessNames).filter(([id]) => id !== "claude");
  const harnessKey = harnessId.toLowerCase();
  const credentialService = harnessKey.includes("claude") ? "anthropic" : harnessKey.includes("opencode") || harnessKey.includes("hermes") ? "" : "openai";
  const compatibleCredentials = (credentials ?? []).filter((item) => ownerKind !== "platform" && ["openai", "anthropic"].includes(item.service) && (!credentialService || item.service === credentialService) && (ownerKind === "namespace" ? item.scope === "namespace" : item.scope !== "sandbox"));
  const canChooseNamespaceOwner = !agent && sharedNamespace && (namespaceRole === "owner" || namespaceRole === "admin");
  const ownerChoices = canChooseNamespaceOwner ? (canManage ? ["platform", "user", "namespace"] : ["user", "namespace"]) : [];
  return <form className="grid gap-8" onSubmit={save}>
    <FieldGroup>
      <FieldSet><FieldLegend>Agent</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="agent-name">Name</FieldLabel><Input id="agent-name" name="name" defaultValue={agent?.name} required/></Field>{agent && <Field orientation="horizontal" className="min-h-9 items-center justify-between sm:translate-y-3 sm:self-center"><FieldLabel htmlFor="agent-enabled">Enabled</FieldLabel><Switch id="agent-enabled" checked={enabled} onCheckedChange={setEnabled}/></Field>}{!agent && <Field><FieldLabel htmlFor="agent-id">ID (optional)</FieldLabel><Input id="agent-id" name="id"/></Field>}</div></FieldSet>
      <FieldSet><FieldLegend>Runtime</FieldLegend><div className="grid gap-4 sm:grid-cols-2"><Field><FieldLabel htmlFor="agent-harness">Harness</FieldLabel>{canManage && harnesses === undefined ? <ControlSkeleton label="Loading harnesses" /> : <><Select value={harnessId} onValueChange={(value) => { if (value) { setHarnessId(value); setCredentialId(""); } }}><SelectTrigger id="agent-harness" className="w-full"><SelectValue placeholder="Choose a harness">{harnessId && <><HarnessIcon id={harnessId}/>{choices.find(([id]) => id === harnessId)?.[1] || harnessNames[harnessId] || harnessId}</>}</SelectValue></SelectTrigger><SelectContent><SelectGroup>{choices.map(([id, name]) => <SelectItem key={id} value={id}><HarnessIcon id={id}/>{name}</SelectItem>)}</SelectGroup></SelectContent></Select></>}</Field><Field><FieldLabel htmlFor="agent-model">Model name</FieldLabel><Input id="agent-model" name="modelName" defaultValue={agent?.modelName} required/></Field>
        {ownerKind !== "platform" && <Field><FieldLabel htmlFor="agent-credential">Provider credential (optional)</FieldLabel>{credentials === undefined ? <ControlSkeleton label="Loading credentials" /> : <><Select value={credentialId || "__none__"} onValueChange={(value) => setCredentialId(value === "__none__" ? "" : value ?? "")}><SelectTrigger id="agent-credential" className="w-full"><SelectValue placeholder="No credential assigned"/></SelectTrigger><SelectContent><SelectGroup><SelectItem value="__none__">No credential assigned</SelectItem>{compatibleCredentials.map((item) => <SelectItem key={item.id} value={item.id}>{item.name} · {item.service}{item.defaultModel ? ` · ${item.defaultModel}` : ""}</SelectItem>)}</SelectGroup></SelectContent></Select></>}<FieldDescription>{ownerKind === "namespace" ? "Choose a namespace credential, or leave it for the task to supply." : "Tasks can use this credential or choose an override."}</FieldDescription></Field>}
        {ownerChoices.length > 0 && <Field><FieldLabel htmlFor="agent-owner-kind">Agent ownership</FieldLabel><Select value={ownerKind} onValueChange={(value) => { if (value) { setOwnerKind(value); setCredentialId(""); } }}><SelectTrigger id="agent-owner-kind" className="w-full"><SelectValue/></SelectTrigger><SelectContent><SelectGroup>{ownerChoices.map((kind) => <SelectItem key={kind} value={kind}>{kind === "platform" ? "Platform" : kind === "namespace" ? "Namespace" : "Personal"}</SelectItem>)}</SelectGroup></SelectContent></Select><FieldDescription>{ownerKind === "namespace" ? "Namespace members can use this agent." : ownerKind === "user" ? "This agent belongs to your account in the active namespace." : "Available across the platform."}</FieldDescription></Field>}
      </div></FieldSet>
      <FieldSet><FieldLegend>Instructions</FieldLegend>
        <Field><FieldLabel htmlFor="agent-description">Description</FieldLabel><ToggleGroup aria-label="Description view" value={[descriptionMode]} onValueChange={(value) => { if (value[0]) setDescriptionMode(value[0]); }} variant="outline" size="sm" spacing={0}><ToggleGroupItem value="edit">Edit</ToggleGroupItem><ToggleGroupItem value="preview">Preview</ToggleGroupItem></ToggleGroup><div hidden={descriptionMode !== "edit"}><Textarea id="agent-description" value={description} onChange={(event) => setDescription(event.target.value)} rows={2} className="field-sizing-fixed resize-y font-sans text-sm md:text-sm leading-6"/></div><div hidden={descriptionMode !== "preview"}><Card className="max-h-64 min-h-20 overflow-y-auto"><CardContent className="py-3"><MarkdownContent content={description}/></CardContent></Card></div></Field>
        <Field><FieldLabel htmlFor="agent-system-prompt">System prompt</FieldLabel><ToggleGroup aria-label="System prompt view" value={[systemPromptMode]} onValueChange={(value) => { if (value[0]) setSystemPromptMode(value[0]); }} variant="outline" size="sm" spacing={0}><ToggleGroupItem value="edit">Edit</ToggleGroupItem><ToggleGroupItem value="preview">Preview</ToggleGroupItem></ToggleGroup><div hidden={systemPromptMode !== "edit"}><Textarea id="agent-system-prompt" value={systemPrompt} onChange={(event) => setSystemPrompt(event.target.value)} rows={4} className="field-sizing-fixed resize-y font-sans text-sm md:text-sm leading-6"/></div><div hidden={systemPromptMode !== "preview"}><Card className="max-h-96 min-h-36 overflow-y-auto"><CardContent className="py-3"><MarkdownContent content={systemPrompt}/></CardContent></Card></div></Field>
      </FieldSet>
      <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
        <CollapsibleTrigger render={<Button type="button" variant="ghost" className="w-full justify-between px-0" aria-expanded={advancedOpen}/>}>Advanced options <CaretDown aria-hidden="true"/></CollapsibleTrigger>
        <CollapsibleContent className="mt-5 border-t pt-5">
          <FieldSet><FieldLegend>Execution</FieldLegend><Field><FieldLabel htmlFor="agent-verification">Verification command</FieldLabel><Input id="agent-verification" name="verificationCommand" defaultValue={agent?.verificationCommand}/></Field><div className="grid gap-4 sm:grid-cols-3">{([ ["maxSteps", "Max steps"], ["timeoutSeconds", "Timeout (sec)"], ["verificationTimeoutSeconds", "Verify timeout (sec)"] ] as const).map(([key, label]) => <Field key={key}><FieldLabel htmlFor={`agent-${key}`}>{label}</FieldLabel><Input id={`agent-${key}`} name={key} type="number" min="1" defaultValue={agent?.[key]}/></Field>)}</div></FieldSet>
        </CollapsibleContent>
      </Collapsible>
    </FieldGroup>
    <div className="flex justify-end gap-2 border-t pt-4"><Button type="button" variant="outline" nativeButton={false} render={<Link href={agent ? `/agents/${encodeURIComponent(agent.id)}` : "/agents"}/>}>Cancel</Button><Button type="submit" disabled={busy || (canManage && (!harnesses || !harnessId)) || (ownerKind !== "platform" && !credentials)}>{busy ? "Saving…" : agent ? "Save changes" : "Create agent"}</Button></div>
  </form>;
}
