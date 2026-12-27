"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { StatusBadge } from "@/components/status-badge";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger } from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
import { connectorGet, connectorSend } from "@/lib/connector-client";
import { connectorLabel, httpMethods, kindLabel, type Connector, type ConnectorBinding, type ConnectorCredential, type ConnectorRule, type DiscoveredTool, type ToolRule } from "@/lib/connector-types";
import { inWorkspace, type Agent } from "@/app/(console)/agents/agent-types";

type TargetOption = { id: string; label: string };

function hintBadges(tool: DiscoveredTool) {
  const annotations = tool.annotations ?? {};
  const badges: string[] = [];
  if (annotations.readOnlyHint) badges.push("Read only");
  if (annotations.destructiveHint) badges.push("Destructive");
  if (annotations.idempotentHint) badges.push("Idempotent");
  if (annotations.openWorldHint) badges.push("Open world");
  return badges;
}

export function ConnectorDetail({ slug, namespace, canManageNamespace }: { slug: string; namespace: string; canManageNamespace: boolean }) {
  const router = useRouter();
  const [connector, setConnector] = useState<Connector>();
  const [credentials, setCredentials] = useState<ConnectorCredential[]>([]);
  const [bindings, setBindings] = useState<ConnectorBinding[]>([]);
  const [agents, setAgents] = useState<Agent[]>([]);
  const [tasks, setTasks] = useState<TargetOption[]>([]);
  const [sandboxes, setSandboxes] = useState<TargetOption[]>([]);
  const [threads, setThreads] = useState<TargetOption[]>([]);
  const [error, setError] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [description, setDescription] = useState("");
  const [enabled, setEnabled] = useState(true);
  const [rateLimitRps, setRateLimitRps] = useState("");
  const [rules, setRules] = useState<ConnectorRule[]>([]);
  const [allowedTools, setAllowedTools] = useState<ToolRule[]>([]);
  const [saving, setSaving] = useState(false);
  const [tools, setTools] = useState<DiscoveredTool[]>();
  const [discovering, setDiscovering] = useState(false);
  const [previousDigests, setPreviousDigests] = useState<Record<string, string>>({});
  const [selectedTools, setSelectedTools] = useState<string[]>([]);
  const [targetType, setTargetType] = useState("agent");
  const [targetId, setTargetId] = useState("");
  const [selectedAgents, setSelectedAgents] = useState<string[]>([]);
  const [bindingBusy, setBindingBusy] = useState(false);

  const refresh = useCallback(async (signal?: AbortSignal) => {
    const [item, creds, binds, agentBody] = await Promise.all([
      connectorGet<Connector>(`connectors/${encodeURIComponent(slug)}`, signal),
      connectorGet<{ credentials: ConnectorCredential[] | null }>("connector-credentials", signal),
      connectorGet<{ bindings: ConnectorBinding[] | null }>("connector-bindings", signal),
      connectorGet<{ agents: Agent[] | null }>("agents", signal),
    ]);
    if (signal?.aborted) return;
    setConnector(item);
    setCredentials(creds.credentials ?? []);
    setBindings((binds.bindings ?? []).filter((binding) => binding.connectorSlug === slug || binding.connectorId === item.id));
    setAgents((agentBody.agents ?? []).filter((agent) => !namespace || inWorkspace(agent, namespace)));
    setDisplayName(item.displayName ?? "");
    setDescription(item.description ?? "");
    setEnabled(item.enabled);
    setRateLimitRps(item.rateLimitRps != null ? String(item.rateLimitRps) : "");
    setRules(item.rules ?? []);
    setAllowedTools(item.allowedTools ?? []);
    setSelectedTools((item.allowedTools ?? []).filter((rule) => rule.effect === "allow").map((rule) => rule.name));
    setError("");
  }, [slug, namespace]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(() => refresh(controller.signal))
      .catch((cause) => {
        if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause));
      });
    return () => controller.abort();
  }, [refresh]);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.all([
      connectorGet<{ tasks?: { id: string; prompt?: string }[] | null }>("tasks?limit=50", controller.signal).catch(() => ({ tasks: [] })),
      connectorGet<{ items?: { name: string }[] | null }>("sandboxes", controller.signal).catch(() => ({ items: [] })),
      connectorGet<{ threads?: { id: string; title?: string }[] | null }>("threads", controller.signal).catch(() => ({ threads: [] })),
    ]).then(([taskBody, sandboxBody, threadBody]) => {
      if (controller.signal.aborted) return;
      setTasks((taskBody.tasks ?? []).map((task) => ({ id: task.id, label: task.prompt?.slice(0, 48) || task.id })));
      setSandboxes((sandboxBody.items ?? []).map((item) => ({ id: item.name, label: item.name })));
      setThreads((threadBody.threads ?? []).map((thread) => ({ id: thread.id, label: thread.title || thread.id })));
    });
    return () => controller.abort();
  }, []);

  const credentialName = credentials.find((item) => item.id === connector?.credentialId)?.name || connector?.credentialId;
  const boundAgentIds = useMemo(() => new Set(bindings.filter((binding) => binding.targetType === "agent").map((binding) => binding.targetId)), [bindings]);

  async function saveSettings(event: React.FormEvent) {
    event.preventDefault();
    if (!canManageNamespace) return;
    setSaving(true);
    try {
      const body: Record<string, unknown> = {
        displayName: displayName.trim(),
        description: description.trim(),
        enabled,
      };
      if (rateLimitRps.trim()) body.rateLimitRps = Number(rateLimitRps);
      if (connector?.kind === "http") body.rules = rules;
      await connectorSend(`connectors/${encodeURIComponent(slug)}`, "PATCH", body);
      toast.add({ title: "Connector updated", type: "success" });
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not update connector", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setSaving(false);
    }
  }

  async function saveTools() {
    if (!canManageNamespace) return;
    setSaving(true);
    try {
      const next: ToolRule[] = selectedTools.map((name) => ({ name, effect: "allow" }));
      for (const rule of allowedTools) {
        if (rule.effect === "deny" && !next.some((item) => item.name === rule.name)) next.push(rule);
      }
      await connectorSend(`connectors/${encodeURIComponent(slug)}`, "PATCH", { allowedTools: next });
      toast.add({ title: "Allowed tools saved", type: "success" });
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not save tools", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setSaving(false);
    }
  }

  async function discoverTools() {
    if (!canManageNamespace) return;
    setDiscovering(true);
    try {
      if (tools) {
        setPreviousDigests(Object.fromEntries(tools.map((tool) => [tool.name, tool.schemaDigest])));
      }
      const body = await connectorSend<{ tools: DiscoveredTool[] | null }>(`connectors/${encodeURIComponent(slug)}/discover-tools`, "POST");
      setTools(body?.tools ?? []);
      toast.add({ title: "Tools discovered", description: "Review the list, then save allowed tools.", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not discover tools", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setDiscovering(false);
    }
  }

  async function addBinding(nextType: string, nextId: string) {
    await connectorSend("connector-bindings", "POST", { connectorSlug: slug, targetType: nextType, targetId: nextId });
  }

  async function bindSelectedAgents() {
    setBindingBusy(true);
    try {
      for (const agentId of selectedAgents) {
        if (!boundAgentIds.has(agentId)) await addBinding("agent", agentId);
      }
      setSelectedAgents([]);
      toast.add({ title: "Agents bound", type: "success" });
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not bind agents", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBindingBusy(false);
    }
  }

  async function bindTarget() {
    if (!targetId) return;
    setBindingBusy(true);
    try {
      await addBinding(targetType, targetId);
      setTargetId("");
      toast.add({ title: "Binding created", type: "success" });
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not create binding", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBindingBusy(false);
    }
  }

  async function removeBinding(id: string) {
    setBindingBusy(true);
    try {
      await connectorSend(`connector-bindings/${encodeURIComponent(id)}`, "DELETE");
      toast.add({ title: "Binding removed", type: "success" });
      await refresh();
    } catch (cause) {
      toast.add({ title: "Could not remove binding", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBindingBusy(false);
    }
  }

  async function removeConnector() {
    try {
      await connectorSend(`connectors/${encodeURIComponent(slug)}`, "DELETE");
      toast.add({ title: "Connector deleted", type: "success" });
      router.push("/connectors");
      router.refresh();
    } catch (cause) {
      toast.add({ title: "Could not delete connector", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    }
  }

  const targetOptions = targetType === "agent" ? agents.map((agent) => ({ id: agent.id, label: agent.name }))
    : targetType === "task" ? tasks
    : targetType === "sandbox" ? sandboxes
    : threads;

  if (error && !connector) {
    return <LoadError title="Could not load connector" message={error} onRetry={() => void refresh().catch((cause) => setError(cause instanceof Error ? cause.message : String(cause)))} />;
  }
  if (!connector) return <TableSkeleton label="Loading connector" />;

  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-6">
      <header className="flex flex-wrap items-end justify-between gap-4">
        <div className="flex min-w-0 flex-col gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant="outline">{kindLabel(connector.kind)}</Badge>
            <StatusBadge status={connector.enabled ? "enabled" : "disabled"} label={connector.enabled ? "Enabled" : "Disabled"} />
          </div>
          <h1 className="wrap-anywhere text-3xl font-medium tracking-tight">{connectorLabel(connector)}</h1>
          <p className="font-mono text-sm text-muted-foreground">{connector.slug}</p>
        </div>
        {canManageNamespace && (
          <AlertDialog>
            <AlertDialogTrigger render={<Button variant="destructive" />}>Delete connector</AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Delete {connectorLabel(connector)}?</AlertDialogTitle>
                <AlertDialogDescription>Bindings for this connector stop working. This cannot be undone.</AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction variant="destructive" onClick={() => void removeConnector()}>Delete connector</AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        )}
      </header>

      {!canManageNamespace && (
        <Alert>
          <AlertDescription>You can view this connector. Ask a namespace owner or admin to change policy or bindings.</AlertDescription>
        </Alert>
      )}

      <form onSubmit={(event) => void saveSettings(event)} className="grid min-w-0 gap-6 xl:grid-cols-[minmax(0,1fr)_20rem] xl:items-start">
        <div className="flex min-w-0 flex-col gap-6">
          <Card>
            <CardHeader><CardTitle>Settings</CardTitle></CardHeader>
            <CardContent>
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="detail-name">Display name</FieldLabel>
                  <Input id="detail-name" value={displayName} onChange={(event) => setDisplayName(event.target.value)} disabled={!canManageNamespace || saving} />
                </Field>
                <Field>
                  <FieldLabel htmlFor="detail-description">Description</FieldLabel>
                  <Textarea id="detail-description" value={description} onChange={(event) => setDescription(event.target.value)} disabled={!canManageNamespace || saving} />
                </Field>
                <Field>
                  <FieldLabel htmlFor="detail-rate">Rate limit (requests per second)</FieldLabel>
                  <Input id="detail-rate" type="number" min="0" value={rateLimitRps} onChange={(event) => setRateLimitRps(event.target.value)} disabled={!canManageNamespace || saving} />
                </Field>
              </FieldGroup>
            </CardContent>
            {canManageNamespace && (
              <CardFooter>
                <Button type="submit" disabled={saving}>{saving && <Spinner data-icon="inline-start" />}Save settings</Button>
              </CardFooter>
            )}
          </Card>

          {connector.kind === "http" && (
            <Card>
              <CardHeader><CardTitle>HTTP rules</CardTitle></CardHeader>
              <CardContent className="flex flex-col gap-4">
                <FieldDescription>Requests are denied unless an allow rule matches. A matching deny rule wins.</FieldDescription>
                {rules.length === 0 ? (
                  <Empty>
                    <EmptyHeader>
                      <EmptyTitle>No rules yet</EmptyTitle>
                      <EmptyDescription>Add an allow rule before agents can call this connector.</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : rules.map((rule, index) => (
                  <div key={`${rule.pathPattern}-${index}`} className="grid gap-3 border p-3 sm:grid-cols-[8rem_minmax(0,1fr)_7rem_auto]">
                    <Select items={Object.fromEntries(httpMethods.map((method) => [method, method]))} value={rule.methods[0] || "*"} onValueChange={(next) => { if (!next || !canManageNamespace) return; setRules((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, methods: [next] } : item)); }} disabled={!canManageNamespace}>
                      <SelectTrigger className="w-full" aria-label="HTTP method"><SelectValue /></SelectTrigger>
                      <SelectContent>
                        <SelectGroup>{httpMethods.map((method) => <SelectItem key={method} value={method}>{method}</SelectItem>)}</SelectGroup>
                      </SelectContent>
                    </Select>
                    <Input aria-label="Path pattern" value={rule.pathPattern} disabled={!canManageNamespace} onChange={(event) => setRules((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, pathPattern: event.target.value } : item))} />
                    <Select items={{ allow: "Allow", deny: "Deny" }} value={rule.effect} onValueChange={(next) => { if (!next || !canManageNamespace) return; setRules((current) => current.map((item, itemIndex) => itemIndex === index ? { ...item, effect: next } : item)); }} disabled={!canManageNamespace}>
                      <SelectTrigger className="w-full" aria-label="Rule effect"><SelectValue /></SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="allow">Allow</SelectItem>
                          <SelectItem value="deny">Deny</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    {canManageNamespace && <Button type="button" variant="ghost" onClick={() => setRules((current) => current.filter((_, itemIndex) => itemIndex !== index))}>Remove</Button>}
                  </div>
                ))}
                {canManageNamespace && (
                  <Button type="button" variant="outline" onClick={() => setRules((current) => [...current, { methods: ["GET"], pathPattern: "/**", effect: "allow" }])}>Add rule</Button>
                )}
              </CardContent>
            </Card>
          )}

          {connector.kind === "mcp" && (
            <Card>
              <CardHeader><CardTitle>MCP tools</CardTitle></CardHeader>
              <CardContent className="flex flex-col gap-4">
                <FieldDescription>Discovery lists tools and schema hints. It does not enable any tool. Save allowed tools after you choose them.</FieldDescription>
                {canManageNamespace && (
                  <Button type="button" variant="outline" disabled={discovering} onClick={() => void discoverTools()}>
                    {discovering && <Spinner data-icon="inline-start" />}
                    Discover tools
                  </Button>
                )}
                {tools === undefined ? (
                  allowedTools.length === 0 ? (
                    <Empty>
                      <EmptyHeader>
                        <EmptyTitle>No allowed tools</EmptyTitle>
                        <EmptyDescription>Discover tools, then save the ones this connector may call.</EmptyDescription>
                      </EmptyHeader>
                    </Empty>
                  ) : (
                    <ul className="flex flex-col gap-2">
                      {allowedTools.map((rule) => (
                        <li key={`${rule.effect}-${rule.name}`} className="flex items-center justify-between gap-2 text-sm">
                          <span className="font-mono">{rule.name}</span>
                          <Badge variant={rule.effect === "allow" ? "success" : "warning"}>{rule.effect}</Badge>
                        </li>
                      ))}
                    </ul>
                  )
                ) : tools.length === 0 ? (
                  <Empty>
                    <EmptyHeader>
                      <EmptyTitle>No tools returned</EmptyTitle>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <div className="flex flex-col gap-4">
                    {tools.map((tool) => {
                      const changed = Boolean(previousDigests[tool.name] && previousDigests[tool.name] !== tool.schemaDigest);
                      return (
                        <div key={tool.name} className="flex flex-col gap-2 border p-3">
                          <Field orientation="horizontal">
                            <Checkbox
                              id={`tool-${tool.name}`}
                              checked={selectedTools.includes(tool.name)}
                              disabled={!canManageNamespace}
                              onCheckedChange={(checked) => {
                                setSelectedTools((current) => checked === true ? [...current, tool.name] : current.filter((name) => name !== tool.name));
                              }}
                            />
                            <FieldContent>
                              <FieldLabel htmlFor={`tool-${tool.name}`} className="font-mono">{tool.name}</FieldLabel>
                            </FieldContent>
                          </Field>
                          <div className="flex flex-wrap gap-1">
                            {hintBadges(tool).map((label) => <Badge key={label} variant="outline">{label}</Badge>)}
                            {changed && <Badge variant="warning">Schema changed</Badge>}
                          </div>
                          {tool.description && <p className="whitespace-pre-wrap text-sm text-muted-foreground">{tool.description}</p>}
                          <p className="font-mono text-xs text-muted-foreground wrap-anywhere">{tool.schemaDigest}</p>
                          {tool.inputSchema && (
                            <CodeBlock>
                              <CodeBlockContent>{JSON.stringify(tool.inputSchema, null, 2)}</CodeBlockContent>
                            </CodeBlock>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </CardContent>
              {canManageNamespace && tools !== undefined && (
                <CardFooter>
                  <Button type="button" disabled={saving} onClick={() => void saveTools()}>
                    {saving && <Spinner data-icon="inline-start" />}
                    Save allowed tools
                  </Button>
                </CardFooter>
              )}
            </Card>
          )}

          <Card>
            <CardHeader><CardTitle>Bindings</CardTitle></CardHeader>
            <CardContent className="flex flex-col gap-4">
              <FieldDescription>Connectors are default-deny. Bind an agent, task, thread, or sandbox before it can use this connector.</FieldDescription>
              {bindings.length === 0 ? (
                <Empty>
                  <EmptyHeader>
                    <EmptyTitle>No bindings</EmptyTitle>
                  </EmptyHeader>
                </Empty>
              ) : (
                <div className="min-w-0 overflow-x-auto border">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Target</TableHead>
                        <TableHead>ID</TableHead>
                        {canManageNamespace && <TableHead className="w-24"><span className="sr-only">Actions</span></TableHead>}
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {bindings.map((binding) => (
                        <TableRow key={binding.id}>
                          <TableCell>{binding.targetType}</TableCell>
                          <TableCell className="font-mono text-xs wrap-anywhere">{binding.targetId}</TableCell>
                          {canManageNamespace && (
                            <TableCell>
                              <Button type="button" variant="ghost" size="sm" disabled={bindingBusy} onClick={() => void removeBinding(binding.id)}>Remove</Button>
                            </TableCell>
                          )}
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
              {canManageNamespace && (
                <>
                  <div className="flex flex-col gap-2">
                    <div className="flex flex-wrap gap-2">
                      <Button type="button" variant="outline" size="sm" onClick={() => setSelectedAgents(agents.filter((agent) => !boundAgentIds.has(agent.id)).map((agent) => agent.id))}>Select all agents</Button>
                      <Button type="button" size="sm" disabled={bindingBusy || selectedAgents.length === 0} onClick={() => void bindSelectedAgents()}>Bind selected agents</Button>
                    </div>
                    {agents.map((agent) => (
                      <Field key={agent.id} orientation="horizontal" data-disabled={boundAgentIds.has(agent.id) || undefined}>
                        <Checkbox
                          id={`bind-${agent.id}`}
                          checked={boundAgentIds.has(agent.id) || selectedAgents.includes(agent.id)}
                          disabled={boundAgentIds.has(agent.id) || bindingBusy}
                          onCheckedChange={(checked) => setSelectedAgents((current) => checked === true ? [...current, agent.id] : current.filter((id) => id !== agent.id))}
                        />
                        <FieldContent>
                          <FieldLabel htmlFor={`bind-${agent.id}`}>{agent.name}{boundAgentIds.has(agent.id) ? " (bound)" : ""}</FieldLabel>
                        </FieldContent>
                      </Field>
                    ))}
                  </div>
                  <div className="grid gap-3 sm:grid-cols-[8rem_minmax(0,1fr)_auto]">
                    <Select items={{ agent: "Agent", task: "Task", thread: "Thread", sandbox: "Sandbox" }} value={targetType} onValueChange={(next) => { if (next) { setTargetType(next); setTargetId(""); } }}>
                      <SelectTrigger className="w-full" aria-label="Binding target type"><SelectValue /></SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="agent">Agent</SelectItem>
                          <SelectItem value="task">Task</SelectItem>
                          <SelectItem value="thread">Thread</SelectItem>
                          <SelectItem value="sandbox">Sandbox</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <Select items={Object.fromEntries(targetOptions.map((item) => [item.id, item.label]))} value={targetId} onValueChange={(next) => { if (next) setTargetId(next); }}>
                      <SelectTrigger className="w-full" aria-label="Binding target"><SelectValue placeholder="Choose a target" /></SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {targetOptions.map((item) => <SelectItem key={item.id} value={item.id}>{item.label}</SelectItem>)}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <Button type="button" disabled={bindingBusy || !targetId} onClick={() => void bindTarget()}>Add binding</Button>
                  </div>
                </>
              )}
            </CardContent>
          </Card>
        </div>

        <aside className="flex min-w-0 flex-col gap-4 xl:sticky xl:top-4">
          <Card>
            <CardHeader><CardTitle>Details</CardTitle></CardHeader>
            <CardContent className="flex flex-col gap-4">
              {canManageNamespace && (
                <Field orientation="horizontal">
                  <FieldLabel htmlFor="detail-enabled">Enabled</FieldLabel>
                  <Switch id="detail-enabled" checked={enabled} disabled={saving} onCheckedChange={setEnabled} />
                </Field>
              )}
              <dl className="flex flex-col gap-3 text-xs">
                <div className="flex items-start justify-between gap-3"><dt className="text-muted-foreground">Upstream</dt><dd className="min-w-0 wrap-anywhere text-right font-mono">{connector.upstreamUrl}</dd></div>
                <div className="flex items-start justify-between gap-3"><dt className="text-muted-foreground">Credential</dt><dd className="min-w-0 wrap-anywhere text-right">{credentialName}</dd></div>
                {connector.catalogSlug && <div className="flex items-start justify-between gap-3"><dt className="text-muted-foreground">Catalog</dt><dd className="font-mono">{connector.catalogSlug}</dd></div>}
              </dl>
              <Button variant="outline" nativeButton={false} render={<Link href="/credentials" />}>Manage credentials</Button>
            </CardContent>
          </Card>
        </aside>
      </form>
    </div>
  );
}
