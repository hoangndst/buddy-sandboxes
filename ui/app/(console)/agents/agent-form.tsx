"use client";

import { CredentialSelect } from "@/components/credential-select";
import type { ProviderCredential } from "@/lib/credential-label";
import { ControlSkeleton } from "@/components/loading-content";
import { useEffect, useMemo, useReducer, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { resolveHarnessProvider } from "@/lib/harness-provider";
import { resolveApiModeCompatibility } from "@/lib/api-mode-compat";
import { readGatewayError } from "@/lib/gateway-error";
import { CaretDown, Warning } from "@phosphor-icons/react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { HarnessIcon } from "@/app/(console)/agents/harness-icon";
import { harnessNames } from "@/app/(console)/agents/harness-names";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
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

type AgentFormProps = { agent?: Agent; canManage?: boolean; namespace?: string; namespaceRole?: string; sharedNamespace?: boolean };

// Cache Components keep the page mounted after navigation. A new key empties the form for the next agent.
export function AgentForm(props: AgentFormProps) {
  const [formKey, clearForm] = useReducer((key: number) => key + 1, 0);
  return <AgentFields key={formKey} {...props} onCreated={clearForm} />;
}

function AgentFields({ agent, canManage = false, namespace = "", onCreated }: AgentFormProps & { onCreated: () => void }) {
  const router = useRouter();
  const [harnesses, setHarnesses] = useState<HarnessSummary[]>();
  const [credentials, setCredentials] = useState<ProviderCredential[]>();
  const [harnessId, setHarnessId] = useState(agent?.harnessId ?? "");
  const [credentialId, setCredentialId] = useState(agent?.credentialId ?? "");
  const [ownerKind, setOwnerKind] = useState(agent?.ownerKind ?? (namespace ? "namespace" : "platform"));
  const [enabled, setEnabled] = useState(agent?.enabled !== false);
  const [name, setName] = useState(agent?.name ?? "");
  const [modelName, setModelName] = useState(agent?.modelName ?? "");
  const [description, setDescription] = useState(agent?.description ?? "");
  const [systemPrompt, setSystemPrompt] = useState(agent?.systemPrompt ?? "");
  // The advanced inputs unmount when their panel closes, so their values live here.
  const [advanced, setAdvanced] = useState({
    verificationCommand: agent?.verificationCommand ?? "",
    maxSteps: String(agent?.maxSteps ?? ""),
    timeoutSeconds: String(agent?.timeoutSeconds ?? ""),
    verificationTimeoutSeconds: String(agent?.verificationTimeoutSeconds ?? ""),
  });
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
      systemPrompt: systemPrompt.trim(), verificationCommand: advanced.verificationCommand.trim(), enabled,
      ...(advanced.maxSteps ? { maxSteps: Number(advanced.maxSteps) } : {}), ...(advanced.timeoutSeconds ? { timeoutSeconds: Number(advanced.timeoutSeconds) } : {}),
      ...(advanced.verificationTimeoutSeconds ? { verificationTimeoutSeconds: Number(advanced.verificationTimeoutSeconds) } : {}),
    };
    try {
      const response = await fetch(agent ? `/api/gateway/agents/${encodeURIComponent(agent.id)}` : "/api/gateway/agents", { method: agent ? "PATCH" : "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(payload) });
      if (!response.ok) throw new Error(await readGatewayError(response));
      toast.add({ title: agent ? "Agent updated" : "Agent created", type: "success" });
      if (agent) setBusy(false);
      else onCreated();
      router.push(agent ? `/agents/${encodeURIComponent(agent.id)}` : "/agents");
      router.refresh();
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
  const ownerChoices = !agent && canManage && namespace ? ["namespace", "platform"] : [];
  const runtimeLabel = harnessId ? choices.find(([id]) => id === harnessId)?.[1] || harnessNames[harnessId] || harnessId : "Not selected";
  const summaryRows: [string, string][] = [
    ["Runtime", runtimeLabel],
    ["Model", modelName.trim() || "Runtime default"],
    ["Credential", ownerKind === "platform" ? "None" : selectedCredential?.name ?? "Chosen per task"],
    ["Access", ownerKind === "platform" ? "Platform" : "Namespace"],
    ...(agent ? [["Status", enabled ? "Enabled" : "Disabled"] as [string, string]] : []),
  ];
  const cancelHref = agent ? `/agents/${encodeURIComponent(agent.id)}` : "/agents";

  return (
    <form onSubmit={save} className="grid min-w-0 gap-8 pb-[calc(5rem+env(safe-area-inset-bottom))] xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start xl:pb-0">
      <FieldGroup className="min-w-0">
        <FieldSet data-section="" className="min-w-0">
          <FieldLegend>Identity</FieldLegend>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="agent-name">Name</FieldLabel>
              <Input id="agent-name" name="name" autoComplete="off" value={name} onChange={(event) => setName(event.target.value)} placeholder="Code reviewer" required/>
            </Field>
            {!agent && (
              <Field>
                <FieldLabel htmlFor="agent-id">ID (optional)</FieldLabel>
                <Input id="agent-id" name="id" autoComplete="off" className="font-mono" placeholder="code-reviewer"/>
              </Field>
            )}
          </div>
          {agent && (
            <Field orientation="horizontal">
              <FieldContent>
                <FieldLabel htmlFor="agent-enabled">Enabled</FieldLabel>
                <FieldDescription>Disabled agents can&apos;t start new tasks.</FieldDescription>
              </FieldContent>
              <Switch id="agent-enabled" checked={enabled} onCheckedChange={setEnabled}/>
            </Field>
          )}
        </FieldSet>

        <Separator />

        <FieldSet data-section="" className="min-w-0">
          <FieldLegend>Runtime</FieldLegend>
          {harnesses === undefined ? <ControlSkeleton label="Loading runtimes" /> : (
            <ToggleGroup
              aria-label="Runtime"
              value={harnessId ? [harnessId] : []}
              onValueChange={(values) => { const next = values[0]; if (!next) return; setHarnessId(next); setCredentialId(""); }}
              orientation="horizontal"
              variant="outline"
              spacing={2}
              className="grid w-full grid-cols-2 gap-2 sm:grid-cols-3"
            >
              {choices.map(([id, label]) => {
                const harness = harnesses.find((item) => item.id === id);
                return (
                  <ToggleGroupItem key={id} value={id} disabled={!harness} className="h-14 justify-start gap-3 px-3">
                    <HarnessIcon id={id}/>
                    <span className="flex min-w-0 flex-col items-start">
                      <span className="truncate">{label}</span>
                      <span className="truncate text-muted-foreground">{harness ? harness.builtin ? "Built-in" : "Custom" : "Unavailable"}</span>
                    </span>
                  </ToggleGroupItem>
                );
              })}
            </ToggleGroup>
          )}
          <Field>
            <FieldLabel htmlFor="agent-model">Model name (optional)</FieldLabel>
            <Input id="agent-model" name="modelName" autoComplete="off" className="font-mono sm:max-w-sm" value={modelName} onChange={(event) => setModelName(event.target.value)} placeholder="Runtime default"/>
          </Field>
        </FieldSet>

        <Separator />

        <FieldSet data-section="" className="min-w-0">
          <FieldLegend>Access</FieldLegend>
          {ownerChoices.length > 0 && (
            <Field>
              <FieldLabel>Ownership</FieldLabel>
              <ToggleGroup
                aria-label="Ownership"
                value={[ownerKind]}
                onValueChange={(values) => { const next = values[0]; if (!next) return; setOwnerKind(next); setCredentialId(""); }}
                variant="outline"
                size="sm"
                spacing={0}
              >
                {ownerChoices.map((kind) => <ToggleGroupItem key={kind} value={kind}>{kind === "platform" ? "Platform" : "Namespace"}</ToggleGroupItem>)}
              </ToggleGroup>
              <FieldDescription>{ownerKind === "namespace" ? "Namespace members can use this agent." : "Available across the platform."}</FieldDescription>
            </Field>
          )}
          {ownerKind !== "platform" && (
            <Field>
              <FieldLabel htmlFor="agent-credential">Provider credential (optional)</FieldLabel>
              {credentials === undefined ? <ControlSkeleton id="agent-credential" label="Loading credentials" /> : (
                <CredentialSelect
                  id="agent-credential"
                  value={credentialId}
                  onChange={setCredentialId}
                  credentials={compatibleCredentials}
                  defaultLabel="No credential assigned"
                  binding={agent}
                  className="w-full sm:max-w-sm"
                />
              )}
              <FieldDescription>If blank, pick one when starting a task.</FieldDescription>
            </Field>
          )}
          {apiModeCompat?.status === "incompatible" && (
            <Alert variant="warning">
              <Warning aria-hidden="true"/>
              <AlertDescription>{apiModeCompat.reason}</AlertDescription>
            </Alert>
          )}
        </FieldSet>

        <Separator />

        <FieldSet data-section="" className="min-w-0">
          <FieldLegend>Instructions</FieldLegend>
          <FieldDescription>Supports Markdown.</FieldDescription>
          <MarkdownField id="agent-description" label="Description" value={description} onChange={setDescription} rows={2} />
          <MarkdownField id="agent-system-prompt" label="System prompt" value={systemPrompt} onChange={setSystemPrompt} rows={6} />
        </FieldSet>

        <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
          <CollapsibleTrigger render={<Button type="button" variant="ghost" className="w-full justify-between px-0" aria-expanded={advancedOpen}/>}>Advanced options <CaretDown data-icon="inline-end" aria-hidden="true"/></CollapsibleTrigger>
          <CollapsibleContent className="mt-5 flex flex-col gap-5">
            <Separator />
            <FieldSet className="min-w-0">
              <FieldLegend>Execution</FieldLegend>
              <Field>
                <FieldLabel htmlFor="agent-verification">Verification command</FieldLabel>
                <Input id="agent-verification" className="font-mono" value={advanced.verificationCommand} onChange={(event) => setAdvanced({ ...advanced, verificationCommand: event.target.value })} placeholder="npm test"/>
              </Field>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
                {([["maxSteps", "Max steps"], ["timeoutSeconds", "Timeout (sec)"], ["verificationTimeoutSeconds", "Verify timeout (sec)"]] as const).map(([key, label]) => (
                  <Field key={key}>
                    <FieldLabel htmlFor={`agent-${key}`}>{label}</FieldLabel>
                    <Input id={`agent-${key}`} type="number" min="1" value={advanced[key]} onChange={(event) => setAdvanced({ ...advanced, [key]: event.target.value })}/>
                  </Field>
                ))}
              </div>
            </FieldSet>
          </CollapsibleContent>
        </Collapsible>
      </FieldGroup>

      <div className="flex min-w-0 flex-col gap-2 xl:sticky xl:top-18">
        <Card className="max-xl:has-data-[slot=card-footer]:pb-4">
          <CardHeader>
            <CardTitle>Summary</CardTitle>
            <CardAction className="max-w-32 truncate text-xs text-muted-foreground">{name.trim() || "Unnamed"}</CardAction>
          </CardHeader>
          <CardContent>
            <dl className="flex flex-col gap-3 text-xs">
              {summaryRows.map(([label, value]) => (
                <div key={label} className="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 wrap-anywhere sm:text-right" title={value}>{value}</dd>
                </div>
              ))}
            </dl>
          </CardContent>
          <CardFooter className="hidden flex-col gap-2 xl:flex">
            <Button type="submit" className="w-full" disabled={busy || !harnesses || !harnessId || (ownerKind !== "platform" && !credentials)}>
              {busy && <Spinner data-icon="inline-start" />}
              {busy ? "Saving…" : agent ? "Save changes" : "Create agent"}
            </Button>
            <Button className="w-full" variant="outline" nativeButton={false} render={<Link href={cancelHref}/>}>Cancel</Button>
          </CardFooter>
        </Card>
        {namespace && ownerKind !== "platform" && <p className="truncate text-center text-xs text-muted-foreground">{agent ? "Owned by" : "Creates in"} {agent?.ownerNamespace || namespace}</p>}
      </div>
      <div className="sticky bottom-0 z-20 col-span-full -mx-4 border-t bg-background/95 px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] backdrop-blur-sm lg:-mx-8 lg:px-8 xl:hidden">
        <div className="flex gap-2">
          <Button type="submit" className="flex-1" disabled={busy || !harnesses || !harnessId || (ownerKind !== "platform" && !credentials)}>
            {busy && <Spinner data-icon="inline-start" />}
            {busy ? "Saving…" : agent ? "Save changes" : "Create agent"}
          </Button>
          <Button variant="outline" nativeButton={false} render={<Link href={cancelHref}/>}>Cancel</Button>
        </div>
      </div>
    </form>
  );
}
