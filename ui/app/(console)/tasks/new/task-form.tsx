"use client";

import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { CaretDown } from "@phosphor-icons/react";
import { inWorkspace } from "@/app/(console)/agents/agent-types";
import { CredentialSelect } from "@/components/credential-select";
import { ControlSkeleton } from "@/components/loading-content";
import { MarkdownField } from "@/components/markdown-field";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { credentialLabel, type CredentialBinding, type ProviderCredential } from "@/lib/credential-label";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { resolveHarnessProvider } from "@/lib/harness-provider";

type Agent = CredentialBinding & { id: string; name: string; harnessId?: string; credentialId?: string | null; ownerKind?: string; ownerNamespace?: string; enabled?: boolean };
type ProviderConnectionResult = { connection: string; authentication: string; chatCompletions: string; responsesApi: string };
type CreatedTask = { id: string };

function SectionLegend({ step, title }: { step: number; title: string }) {
  return (
    <FieldLegend className="flex items-center gap-2.5">
      <span data-step="" className="flex size-6 shrink-0 items-center justify-center rounded-full bg-accent text-xs font-semibold tabular-nums text-primary">{step}</span>
      {title}
    </FieldLegend>
  );
}

export function TaskForm({ namespace, canManageNamespace = false }: { namespace: string; canManageNamespace?: boolean }) {
  const router = useRouter();
  const [agents, setAgents] = useState<Agent[]>();
  const [credentials, setCredentials] = useState<ProviderCredential[]>();
  const [workspaceName, setWorkspaceName] = useState("");
  const [prompt, setPrompt] = useState("");
  const [agentId, setAgentId] = useState("");
  const [credentialId, setCredentialId] = useState("");
  const [modelName, setModelName] = useState("");
  const [targetBranch, setTargetBranch] = useState("");
  const [maxAttempts, setMaxAttempts] = useState("");
  const [maxTotalTokens, setMaxTotalTokens] = useState("");
  const [maxCostCents, setMaxCostCents] = useState("");
  const [maxTurns, setMaxTurns] = useState("");
  const [testOracle, setTestOracle] = useState("");
  const [busy, setBusy] = useState(false);
  const [checkingProvider, setCheckingProvider] = useState(false);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const submissionRef = useRef<{ payload: string; key: string } | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    gatewayClientFetch("/api/gateway/credentials", { cache: "no-store", signal: controller.signal }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ items?: ProviderCredential[] }>;
    }).then((data) => { if (!controller.signal.aborted) setCredentials(data.items ?? []); }).catch((cause: unknown) => {
      if (controller.signal.aborted) return;
      setCredentials([]);
      toast.add({ title: "Could not load provider credentials", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
    gatewayClientFetch("/api/gateway/agents", { cache: "no-store", signal: controller.signal }).then(async (response) => {
      if (!response.ok) throw new Error(await readGatewayError(response));
      return response.json() as Promise<{ agents?: Agent[]; items?: Agent[] }>;
    }).then((data) => {
      if (controller.signal.aborted) return;
      const items = (data.agents ?? data.items ?? []).filter((agent) => inWorkspace(agent, namespace));
      setAgents(items);
      setAgentId((id) => id || items.find((agent) => agent.enabled !== false)?.id || "");
    }).catch((cause: unknown) => {
      if (controller.signal.aborted) return;
      setAgents([]);
      toast.add({ title: "Could not load agents", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
    return () => controller.abort();
  }, [namespace]);

  const selectedAgent = agents?.find((agent) => agent.id === agentId);
  const selectedHarnessId = selectedAgent?.harnessId ?? "";
  const selectedHarness = selectedHarnessId.toLowerCase();
  const agentProvider = resolveHarnessProvider(selectedHarnessId);
  const inherited = selectedAgent?.credentialId
    ? credentials?.find((item) => item.id === selectedAgent.credentialId)
    : undefined;
  const agentCredentialLabel = selectedAgent?.credentialId
    ? ["Use agent credential", credentialLabel({
        credentialName: selectedAgent.credentialName || inherited?.name,
        credentialService: selectedAgent.credentialService || inherited?.service,
      })].filter(Boolean).join(": ")
    : undefined;
  const taskCredentials = (credentials ?? []).filter((item) => item.id !== selectedAgent?.credentialId && ["openai", "anthropic"].includes(item.service) && item.scope !== "sandbox" && (!agentProvider || item.service === agentProvider));
  const knownProviderHarness = ["codex", "claude", "claude-code", "opencode", "hermes", "antigravity", "agy"].includes(selectedHarness);
  const needsCredential = Boolean(selectedAgent && !selectedAgent.credentialId && knownProviderHarness);
  const effectiveCredentialId = credentialId || selectedAgent?.credentialId || "";
  const enabledAgents = (agents ?? []).filter((agent) => agent.enabled !== false);
  const canSubmit = Boolean(prompt.trim() && agentId && enabledAgents.length && !(needsCredential && !credentialId));

  async function checkProviderCompatibility() {
    if (!effectiveCredentialId || checkingProvider) return;
    setCheckingProvider(true);
    try {
      const response = await gatewayClientFetch("/api/gateway/credentials/test-connection", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ credentialId: effectiveCredentialId }),
      });
      if (!response.ok) throw new Error(await readGatewayError(response));
      const result = await response.json() as ProviderConnectionResult;
      if (result.responsesApi === "supported") {
        toast.add({ title: "Codex provider check passed", type: "success" });
      } else if (result.responsesApi === "unsupported") {
        toast.add({ title: "This provider does not support Codex", description: "Codex requires the Responses API.", type: "warning" });
      } else {
        toast.add({ title: "Could not confirm Codex support", description: "Check the credential and try again.", type: "warning" });
      }
    } catch (cause) {
      toast.add({ title: "Provider check failed", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setCheckingProvider(false);
    }
  }

  async function create(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!prompt.trim()) { toast.add({ title: "Prompt is required", type: "warning" }); return; }
    setBusy(true);
    try {
      const parsedOracle = testOracle
        .split(/[\n,]/)
        .map((item) => item.trim())
        .filter(Boolean);
      const payload = JSON.stringify({
        workspaceName: workspaceName.trim(),
        prompt,
        agentId,
        ...(credentialId ? { credentialId } : {}),
        ...(modelName.trim() ? { modelName: modelName.trim() } : {}),
        ...(targetBranch ? { targetBranch } : {}),
        ...(namespace ? { namespace } : {}),
        ...(maxAttempts ? { maxAttempts: Number(maxAttempts) } : {}),
        ...(maxTotalTokens ? { maxTotalTokens: Number(maxTotalTokens) } : {}),
        ...(maxCostCents ? { maxCostCents: Number(maxCostCents) } : {}),
        ...(maxTurns ? { maxTurns: Number(maxTurns) } : {}),
        ...(parsedOracle.length ? { testOracle: parsedOracle } : {}),
      });
      const key = submissionRef.current?.payload === payload ? submissionRef.current.key : crypto.randomUUID();
      submissionRef.current = { payload, key };
      const response = await fetch("/api/gateway/tasks", { method: "POST", headers: { "content-type": "application/json", "idempotency-key": key }, body: payload });
      if (!response.ok) throw new Error((await response.text()) || `Submit failed (${response.status})`);
      const created = await response.json() as CreatedTask;
      submissionRef.current = null;
      toast.add({ title: "Task submitted", type: "success" });
      router.push(`/tasks/${encodeURIComponent(created.id)}`);
      router.refresh();
    } catch (cause) {
      toast.add({ title: "Could not submit task", description: cause instanceof Error ? cause.message : undefined, type: "error" });
      setBusy(false);
    }
  }

  const summaryRows: [string, string][] = [
    ["Agent", selectedAgent?.name || "None"],
    ["Workspace", workspaceName.trim() || "Scratch"],
    ["Credential", credentialId ? credentials?.find((item) => item.id === credentialId)?.name || credentialId : selectedAgent?.credentialId ? "Agent default" : "None"],
    ["Model", modelName.trim() || "Agent default"],
    ["Attempts", maxAttempts || "1"],
  ];

  return (
    <form className="grid min-w-0 gap-6 pb-[calc(5rem+env(safe-area-inset-bottom))] xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start xl:pb-0" onSubmit={create}>
      <FieldGroup>
        <FieldSet className="min-w-0">
          <SectionLegend step={1} title="Prompt" />
          <MarkdownField id="task-prompt" label="Prompt" value={prompt} onChange={setPrompt} rows={8} required />
        </FieldSet>

        <Separator />

        <FieldSet className="min-w-0">
          <SectionLegend step={2} title="Agent" />
          <Field>
            <FieldLabel htmlFor="task-agent">Agent</FieldLabel>
            {agents === undefined ? <ControlSkeleton id="task-agent" label="Loading agents" /> : (
              <Select value={agentId} onValueChange={(value) => { if (value) { setAgentId(value); setCredentialId(""); } }}>
                <SelectTrigger id="task-agent" className="w-full">
                  <SelectValue placeholder="Choose an agent">{(value) => (value ? selectedAgent?.name || "Unavailable agent" : "Choose an agent")}</SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {enabledAgents.map((agent) => <SelectItem key={agent.id} value={agent.id}>{agent.name}</SelectItem>)}
                  </SelectGroup>
                </SelectContent>
              </Select>
            )}
            {agents && !enabledAgents.length && <FieldDescription>Create an agent before submitting a task.</FieldDescription>}
          </Field>
        </FieldSet>

        <Separator />

        <FieldSet className="min-w-0">
          <SectionLegend step={3} title="Workspace" />
          <Field>
            <FieldLabel htmlFor="task-workspace">Workspace name</FieldLabel>
            <Input id="task-workspace" value={workspaceName} onChange={(event) => setWorkspaceName(event.target.value)} placeholder="Scratch" autoComplete="off" />
            <FieldDescription>Leave blank for a scratch workspace.</FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="task-branch">Target branch</FieldLabel>
            <Input id="task-branch" value={targetBranch} onChange={(event) => setTargetBranch(event.target.value)} autoComplete="off" />
          </Field>
        </FieldSet>

        <Separator />

        <FieldSet className="min-w-0">
          <SectionLegend step={4} title="Access" />
          {selectedAgent && (selectedHarness !== "shell" || selectedAgent.credentialId) && (
            <Field>
              <FieldLabel htmlFor="task-credential">Provider credential{needsCredential ? "" : " override"}</FieldLabel>
              {credentials === undefined ? <ControlSkeleton id="task-credential" label="Loading credentials" /> : (
                <CredentialSelect
                  id="task-credential"
                  value={credentialId}
                  onChange={setCredentialId}
                  credentials={taskCredentials}
                  defaultLabel={agentCredentialLabel}
                  defaultBinding={selectedAgent?.credentialId ? selectedAgent : undefined}
                />
              )}
              {needsCredential && !taskCredentials.length && <FieldDescription>Add a compatible provider credential under Credentials.</FieldDescription>}
            </Field>
          )}
          {canManageNamespace && selectedHarness === "codex" && effectiveCredentialId && (
            <Button className="w-fit" type="button" size="sm" variant="outline" disabled={checkingProvider} onClick={() => void checkProviderCompatibility()}>
              {checkingProvider && <Spinner data-icon="inline-start" />}
              {checkingProvider ? "Checking" : "Check provider support"}
            </Button>
          )}
          <Field>
            <FieldLabel htmlFor="task-model">Model override</FieldLabel>
            <Input id="task-model" value={modelName} onChange={(event) => setModelName(event.target.value)} placeholder="Agent or credential default" autoComplete="off" className="font-mono sm:max-w-sm" />
          </Field>
        </FieldSet>

        <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
          <CollapsibleTrigger render={<Button type="button" variant="ghost" className="w-full justify-between px-0" aria-expanded={advancedOpen} />}>
            Advanced options
            <CaretDown data-icon="inline-end" aria-hidden="true" />
          </CollapsibleTrigger>
          <CollapsibleContent className="mt-5 flex flex-col gap-5">
            <Separator />
            <FieldSet className="min-w-0">
              <FieldLegend>Limits</FieldLegend>
              <Field>
                <FieldLabel htmlFor="task-attempts">Maximum attempts</FieldLabel>
                <Input id="task-attempts" type="number" min="1" value={maxAttempts} onChange={(event) => setMaxAttempts(event.target.value)} className="sm:max-w-sm" />
              </Field>
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
                <Field>
                  <FieldLabel htmlFor="task-max-tokens">Max tokens</FieldLabel>
                  <Input id="task-max-tokens" type="number" min="1" value={maxTotalTokens} onChange={(event) => setMaxTotalTokens(event.target.value)} placeholder="Unlimited" />
                </Field>
                <Field>
                  <FieldLabel htmlFor="task-max-cost">Max cost (cents)</FieldLabel>
                  <Input id="task-max-cost" type="number" min="1" value={maxCostCents} onChange={(event) => setMaxCostCents(event.target.value)} placeholder="Unlimited" />
                </Field>
                <Field>
                  <FieldLabel htmlFor="task-max-turns">Max turns</FieldLabel>
                  <Input id="task-max-turns" type="number" min="1" value={maxTurns} onChange={(event) => setMaxTurns(event.target.value)} placeholder="Unlimited" />
                </Field>
              </div>
              <Field>
                <FieldLabel htmlFor="task-test-oracle">Test oracle patterns</FieldLabel>
                <Input id="task-test-oracle" value={testOracle} onChange={(event) => setTestOracle(event.target.value)} placeholder="tests/, *_test.go" className="font-mono" />
              </Field>
            </FieldSet>
          </CollapsibleContent>
        </Collapsible>
      </FieldGroup>

      <div className="flex min-w-0 flex-col gap-2 xl:sticky xl:top-18">
        <Card className="max-xl:has-data-[slot=card-footer]:pb-4">
          <CardHeader>
            <CardTitle>Summary</CardTitle>
            <CardAction className="max-w-32 truncate text-xs text-muted-foreground">{selectedAgent?.name || "No agent"}</CardAction>
          </CardHeader>
          <CardContent>
            <dl className="flex flex-col gap-3 text-xs">
              {summaryRows.map(([label, value]) => (
                <div key={label} className="flex flex-col gap-1 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
                  <dt className="shrink-0 text-muted-foreground">{label}</dt>
                  <dd className="min-w-0 wrap-anywhere font-mono sm:text-right" title={value}>{value}</dd>
                </div>
              ))}
            </dl>
          </CardContent>
          <CardFooter className="hidden flex-col gap-2 xl:flex">
            <Button type="submit" className="w-full" disabled={busy || !canSubmit || agents === undefined}>
              {busy && <Spinner data-icon="inline-start" />}
              {busy ? "Submitting" : "Submit task"}
            </Button>
            <Button className="w-full" variant="outline" nativeButton={false} render={<Link href="/tasks" />}>Cancel</Button>
          </CardFooter>
        </Card>
        {namespace && <p className="truncate text-center font-mono text-xs text-muted-foreground">Runs in {namespace}</p>}
      </div>
      <div className="sticky bottom-0 z-20 col-span-full -mx-4 border-t bg-background/95 px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] backdrop-blur-sm lg:-mx-8 lg:px-8 xl:hidden">
        <div className="flex gap-2">
          <Button type="submit" className="flex-1" disabled={busy || !canSubmit || agents === undefined}>
            {busy && <Spinner data-icon="inline-start" />}
            {busy ? "Submitting" : "Submit task"}
          </Button>
          <Button variant="outline" nativeButton={false} render={<Link href="/tasks" />}>Cancel</Button>
        </div>
      </div>
    </form>
  );
}
