"use client";

import { useEffect, useState } from "react";
import { MagnifyingGlassIcon } from "@phosphor-icons/react";
import { inWorkspace, type Agent } from "@/app/(console)/agents/agent-types";
import { OptionSelect } from "@/components/connector-controls";
import { RuleList, SelectAllTools, ToolRuleList } from "@/components/connector-policy";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { connectorGet, connectorSend, errorMessage } from "@/lib/connector-client";
import {
  allowCount,
  bindingPolicyBody,
  bindingTargetTypes,
  connectorOptionLabel,
  policyOf,
  policyTooLarge,
  targetTypeLabel,
  type BindingTargetType,
  type Connector,
  type ConnectorBinding,
  type ConnectorPolicy,
} from "@/lib/connector-types";

export type TargetOption = { id: string; label: string };
export type TargetMap = Partial<Record<BindingTargetType, TargetOption[]>>;

export function targetHref(type: string, id: string) {
  const value = encodeURIComponent(id);
  switch (type) {
    case "agent":
      return `/agents/${value}`;
    case "thread":
      return `/threads/${value}`;
    case "task":
      return `/tasks/${value}`;
    case "sandbox":
      return `/sandboxes/${value}`;
    default:
      return undefined;
  }
}

export function useBindingTargets(namespace: string, enabled = true) {
  const [targets, setTargets] = useState<TargetMap>({});
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    const signal = controller.signal;
    void Promise.all([
      connectorGet<{ agents?: Agent[] | null }>("agents", signal).catch(() => ({ agents: [] })),
      connectorGet<{ threads?: { id: string; title?: string }[] | null }>("threads", signal).catch(() => ({ threads: [] })),
      connectorGet<{ tasks?: { id: string; prompt?: string }[] | null }>("tasks?limit=50", signal).catch(() => ({ tasks: [] })),
      connectorGet<{ items?: { name: string }[] | null }>("sandboxes", signal).catch(() => ({ items: [] })),
    ]).then(([agents, threads, tasks, sandboxes]) => {
      if (signal.aborted) return;
      setTargets({
        agent: (agents.agents ?? []).filter((agent) => !namespace || inWorkspace(agent, namespace)).map((agent) => ({ id: agent.id, label: agent.name })),
        thread: (threads.threads ?? []).map((thread) => ({ id: thread.id, label: thread.title || thread.id })),
        task: (tasks.tasks ?? []).map((task) => ({ id: task.id, label: task.prompt?.slice(0, 60) || task.id })),
        sandbox: (sandboxes.items ?? []).map((item) => ({ id: item.name, label: item.name })),
      });
    });
    return () => controller.abort();
  }, [namespace, enabled]);
  return targets;
}

export function targetLabel(targets: TargetMap, binding: Pick<ConnectorBinding, "targetType" | "targetId">) {
  return targets[binding.targetType as BindingTargetType]?.find((item) => item.id === binding.targetId)?.label ?? binding.targetId;
}

function narrowed(kind: string, policy: ConnectorPolicy, picked: number[]): ConnectorPolicy {
  const keep = <T extends { effect: string }>(list: T[]) => list.filter((rule, index) => rule.effect === "deny" || picked.includes(index));
  return kind === "mcp" ? { rules: [], allowedTools: keep(policy.allowedTools) } : { rules: keep(policy.rules), allowedTools: [] };
}

export function BindingDialog({
  open,
  onOpenChange,
  connectors,
  fixedConnector,
  fixedTarget,
  targets,
  existing,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  connectors: Connector[];
  fixedConnector?: Connector;
  fixedTarget?: { type: BindingTargetType; id: string };
  targets?: TargetMap;
  existing: ConnectorBinding[];
  onCreated: () => void | Promise<void>;
}) {
  const [slug, setSlug] = useState(fixedConnector?.slug ?? "");
  const [type, setType] = useState<BindingTargetType>(fixedTarget?.type ?? "agent");
  const [targetId, setTargetId] = useState(fixedTarget?.id ?? "");
  const [mode, setMode] = useState<"copy" | "subset">("copy");
  const [picked, setPicked] = useState<number[]>([]);
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const available = connectors.filter((item) => !fixedTarget || !existing.some((binding) => binding.connectorId === item.id));
  const connector = fixedConnector ?? available.find((item) => item.slug === slug);
  const options = (targets?.[type] ?? []).filter((item) => !existing.some((binding) => binding.connectorId === connector?.id && binding.targetType === type && binding.targetId === item.id));
  const policy = connector ? policyOf(connector) : { rules: [], allowedTools: [] };
  const kind = connector?.kind ?? "http";
  const entries = kind === "mcp"
    ? policy.allowedTools.map((rule) => ({ label: rule.name, effect: rule.effect }))
    : policy.rules.map((rule) => ({ label: `${rule.methods.join(", ")} ${rule.pathPattern}`, effect: rule.effect }));
  const hasAllow = allowCount(kind, policy) > 0;
  const chosen = mode === "copy" ? policy : narrowed(kind, policy, picked);
  const allowed = entries.flatMap((entry, index) => entry.effect === "allow" ? [{ ...entry, index }] : []);
  const needle = query.trim().toLowerCase();
  const visible = allowed.filter((entry) => !needle || entry.label.toLowerCase().includes(needle));
  const visibleIndexes = visible.map((entry) => entry.index);
  const body = connector ? { connectorSlug: connector.slug, targetType: type, targetId, ...bindingPolicyBody(kind, chosen) } : undefined;
  const tooLarge = Boolean(body && policyTooLarge(body));
  const ready = Boolean(connector && targetId && hasAllow && allowCount(kind, chosen) > 0 && !tooLarge);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!connector || !ready) return;
    setBusy(true);
    setError("");
    try {
      await connectorSend("connector-bindings", "POST", body);
      toast.add({ title: "Binding added", type: "success" });
      await onCreated();
      onOpenChange(false);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
      <DialogContent className="max-h-[90dvh] grid-cols-[minmax(0,1fr)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{fixedTarget ? "Add connector" : "Add binding"}</DialogTitle>
        </DialogHeader>
        <form onSubmit={(event) => void submit(event)} className="flex min-w-0 flex-col gap-4">
          <FieldGroup>
            {!fixedConnector && (
              <Field>
                <FieldLabel htmlFor="binding-connector">Connector</FieldLabel>
                <OptionSelect
                  id="binding-connector"
                  value={slug}
                  placeholder={available.length ? "Choose a connector" : "No connectors available"}
                  disabled={busy || available.length === 0}
                  options={available.map((item) => ({ value: item.slug, label: connectorOptionLabel(item) }))}
                  onChange={(next) => { setSlug(next); setPicked([]); setQuery(""); }}
                />
              </Field>
            )}
            {!fixedTarget && (
              <div className="grid min-w-0 gap-4 sm:grid-cols-[8rem_minmax(0,1fr)]">
                <Field>
                  <FieldLabel htmlFor="binding-type">Target type</FieldLabel>
                  <OptionSelect
                    id="binding-type"
                    value={type}
                    disabled={busy}
                    options={bindingTargetTypes.map((value) => ({ value, label: targetTypeLabel(value) }))}
                    onChange={(next) => { setType(next as BindingTargetType); setTargetId(""); }}
                  />
                </Field>
                <Field className="min-w-0">
                  <FieldLabel htmlFor="binding-target">{targetTypeLabel(type)}</FieldLabel>
                  <OptionSelect
                    id="binding-target"
                    value={targetId}
                    placeholder={options.length ? `Choose ${type === "agent" ? "an" : "a"} ${type}` : `No available ${type === "sandbox" ? "sandboxes" : `${type}s`}`}
                    disabled={busy || options.length === 0}
                    options={options.map((item) => ({ value: item.id, label: item.label }))}
                    onChange={setTargetId}
                  />
                </Field>
              </div>
            )}
            {connector && !hasAllow && (
              <Alert variant="warning">
                <AlertDescription>
                  Save an allow rule in this connector&apos;s policy first.
                </AlertDescription>
              </Alert>
            )}
            {connector && hasAllow && (
              <Field>
                <FieldLabel>Access</FieldLabel>
                <ToggleGroup
                  aria-label="Binding access"
                  variant="outline"
                  size="sm"
                  spacing={0}
                  className="max-w-full"
                  value={[mode]}
                  onValueChange={(values) => { const next = values[0]; if (next === "copy" || next === "subset") setMode(next); }}
                >
                  <ToggleGroupItem value="copy">Full policy</ToggleGroupItem>
                  <ToggleGroupItem value="subset">Subset</ToggleGroupItem>
                </ToggleGroup>
                {mode === "copy" ? (
                  <div className="max-h-64 overflow-y-auto">
                    {kind === "mcp" ? <ToolRuleList rules={policy.allowedTools} /> : <RuleList rules={policy.rules} />}
                  </div>
                ) : (
                  <div className="flex min-w-0 flex-col gap-2">
                    {allowed.length > 8 && (
                      <InputGroup>
                        <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
                        <InputGroupInput type="search" aria-label={kind === "mcp" ? "Search tools" : "Search rules"} placeholder={kind === "mcp" ? "Search tools" : "Search rules"} value={query} disabled={busy} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") event.preventDefault(); }} />
                      </InputGroup>
                    )}
                    <div className="min-w-0 border">
                      <SelectAllTools
                        selected={visibleIndexes.filter((index) => picked.includes(index)).length}
                        total={visibleIndexes.length}
                        filtered={Boolean(needle)}
                        disabled={busy}
                        onChange={(checked) => setPicked((current) => {
                          const rest = current.filter((index) => !visibleIndexes.includes(index));
                          return checked ? [...rest, ...visibleIndexes] : rest;
                        })}
                      >
                        <span className="shrink-0 font-mono tabular-nums text-muted-foreground">{picked.length}/{allowed.length} selected</span>
                      </SelectAllTools>
                      <div className="flex max-h-64 flex-col divide-y overflow-y-auto">
                        {visible.map(({ label, index }) => (
                          <Field key={index} orientation="horizontal" className="px-3 py-2">
                            <Checkbox
                              id={`binding-rule-${index}`}
                              checked={picked.includes(index)}
                              disabled={busy}
                              onCheckedChange={(checked) => setPicked((current) => checked === true ? [...current, index] : current.filter((item) => item !== index))}
                            />
                            <FieldContent className="min-w-0">
                              <FieldLabel htmlFor={`binding-rule-${index}`} className="wrap-anywhere font-mono">{label}</FieldLabel>
                            </FieldContent>
                          </Field>
                        ))}
                        {visible.length === 0 && <p className="px-3 py-2 text-muted-foreground">No matches</p>}
                      </div>
                    </div>
                  </div>
                )}
                <FieldDescription>Later policy additions aren&apos;t included.</FieldDescription>
              </Field>
            )}
            {tooLarge && <Alert variant="destructive"><AlertDescription>Policy is over 256 KB. Select fewer {kind === "mcp" ? "tools" : "rules"}.</AlertDescription></Alert>}
            {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
          </FieldGroup>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>Cancel</Button>
            <Button type="submit" disabled={busy || !ready}>
              {busy && <Spinner data-icon="inline-start" />}
              {fixedTarget ? "Add connector" : "Add binding"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
