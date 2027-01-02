"use client";

import { useEffect, useRef, useState } from "react";
import { MagnifyingGlassIcon } from "@phosphor-icons/react";
import { inWorkspace, type Agent } from "@/app/(console)/agents/agent-types";
import { OptionSelect } from "@/components/connector-controls";
import { RuleList, SelectAllTools, ToolRuleList } from "@/components/connector-policy";
import { LoadError } from "@/components/load-error";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { apiGet, apiSend, errorMessage } from "@/lib/api-client";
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
      return `/agents/${value}?tab=connectors`;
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

const targetLoaders: Record<string, (namespace: string) => Promise<TargetOption[]>> = {
  agent: async (namespace) => ((await apiGet<{ agents?: Agent[] | null }>("agents")).agents ?? [])
    .filter((agent) => !namespace || inWorkspace(agent, namespace)).map((agent) => ({ id: agent.id, label: agent.name })),
  thread: async () => ((await apiGet<{ threads?: { id: string; title?: string }[] | null }>("threads")).threads ?? [])
    .map((thread) => ({ id: thread.id, label: thread.title || thread.id })),
  task: async () => ((await apiGet<{ tasks?: { id: string; prompt?: string }[] | null }>("tasks?limit=50")).tasks ?? [])
    .map((task) => ({ id: task.id, label: task.prompt?.slice(0, 60) || task.id })),
  sandbox: async () => ((await apiGet<{ items?: { name: string }[] | null }>("sandboxes")).items ?? [])
    .map((item) => ({ id: item.name, label: item.name })),
};

// Loads each kind of target once, and only when something asks for it. Failures are not kept,
// so asking again later retries.
function useTargetLoader(namespace: string, types: string[]) {
  const [targets, setTargets] = useState<TargetMap>({});
  const [failed, setFailed] = useState<Partial<Record<string, string>>>({});
  const [attempt, setAttempt] = useState(0);
  const requested = useRef(new Set<string>());
  const wanted = [...new Set(types)].sort().join(",");
  useEffect(() => {
    for (const type of wanted.split(",")) {
      const load = targetLoaders[type];
      if (!load || requested.current.has(type)) continue;
      requested.current.add(type);
      void load(namespace).then(
        (options) => {
          setTargets((current) => ({ ...current, [type]: options }));
          setFailed((current) => ({ ...current, [type]: undefined }));
        },
        (cause) => {
          requested.current.delete(type);
          setFailed((current) => ({ ...current, [type]: errorMessage(cause) }));
        },
      );
    }
  }, [namespace, wanted, attempt]);
  const retry = (type: string) => {
    setFailed((current) => ({ ...current, [type]: undefined }));
    setAttempt((count) => count + 1);
  };
  return { targets, failed, retry };
}

export function useBindingTargets(namespace: string, types: string[]) {
  return useTargetLoader(namespace, types).targets;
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
  targets: loadedTargets,
  namespace = "",
  existing,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  connectors: Connector[];
  fixedConnector?: Connector;
  fixedTarget?: { type: BindingTargetType; id: string };
  targets?: TargetMap;
  namespace?: string;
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

  const ownTargets = useTargetLoader(namespace, fixedTarget || loadedTargets?.[type] ? [] : [type]);
  const targets = loadedTargets?.[type] ? loadedTargets : ownTargets.targets;
  const targetsError = !fixedTarget && !targets[type] ? ownTargets.failed[type] : undefined;
  const loadingTargets = !fixedTarget && !targets[type] && !targetsError;
  const plural = type === "sandbox" ? "sandboxes" : `${type}s`;

  const available = connectors.filter((item) => !fixedTarget || !existing.some((binding) => binding.connectorId === item.id));
  const connector = fixedConnector ?? available.find((item) => item.slug === slug);
  const options = (targets?.[type] ?? []).filter((item) => !existing.some((binding) => binding.connectorId === connector?.id && binding.targetType === type && binding.targetId === item.id));
  const policy = connector ? policyOf(connector) : { rules: [], allowedTools: [] };
  const kind = connector?.kind ?? "http";
  const entries = kind === "mcp"
    ? policy.allowedTools.map((rule) => ({ label: rule.effect === "ask" ? `${rule.name} · ask` : rule.name, effect: rule.effect }))
    : policy.rules.map((rule) => ({ label: `${rule.methods.join(", ")} ${rule.pathPattern}`, effect: rule.effect }));
  const usable = (effect: string) => effect === "allow" || effect === "ask";
  const hasAllow = kind === "mcp" ? policy.allowedTools.some((rule) => usable(rule.effect)) : allowCount(kind, policy) > 0;
  const chosen = mode === "copy" ? policy : narrowed(kind, policy, picked);
  const chosenUsable = kind === "mcp" ? chosen.allowedTools.some((rule) => usable(rule.effect)) : allowCount(kind, chosen) > 0;
  const allowed = entries.flatMap((entry, index) => usable(entry.effect) ? [{ ...entry, index }] : []);
  const needle = query.trim().toLowerCase();
  const visible = allowed.filter((entry) => !needle || entry.label.toLowerCase().includes(needle));
  const visibleIndexes = visible.map((entry) => entry.index);
  const body = connector ? { connectorSlug: connector.slug, targetType: type, targetId, ...bindingPolicyBody(kind, chosen) } : undefined;
  const tooLarge = Boolean(body && policyTooLarge(body));
  const ready = Boolean(connector && targetId && hasAllow && chosenUsable && !tooLarge);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!connector || !ready) return;
    setBusy(true);
    try {
      await apiSend("connector-bindings", "POST", body);
      toast.add({ title: "Binding added", type: "success" });
      await onCreated();
      onOpenChange(false);
    } catch (cause) {
      toast.add({ title: "Could not add binding", description: errorMessage(cause), type: "error" });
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
                    placeholder={loadingTargets ? "Loading…" : targetsError ? "Unavailable" : options.length ? `Choose ${type === "agent" ? "an" : "a"} ${type}` : `No available ${plural}`}
                    disabled={busy || options.length === 0}
                    options={options.map((item) => ({ value: item.id, label: item.label }))}
                    onChange={setTargetId}
                  />
                </Field>
                {targetsError && <LoadError className="col-span-full" title={`Could not load ${plural}`} message={targetsError} onRetry={() => ownTargets.retry(type)} />}
              </div>
            )}
            {connector && !hasAllow && (
              <Alert variant="warning">
                <AlertDescription>
                  Save an allow or ask rule in this connector&apos;s policy first.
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
                    <div className="min-w-0 overflow-hidden rounded-lg border">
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
