"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowsClockwiseIcon, CaretDownIcon, CodeIcon, MagnifyingGlassIcon, TrashIcon } from "@phosphor-icons/react";
import { AddToolRule, EffectBadge, RuleList, RulesEditor, SelectAllTools, ToolRuleList, toolEffectOptions } from "@/components/connector-policy";
import { OptionSelect } from "@/components/connector-controls";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { IdentifierWrap } from "@/components/slash-wrap";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";
import { apiSend, errorMessage } from "@/lib/api-client";
import {
  applyDiscoverDefaults,
  followToolSuggestions,
  includeTools,
  policyOf,
  policyTooLarge,
  ruleError,
  setToolEffect,
  setToolsEffect,
  suggestedToolEffect,
  toolEffect,
  toolIncluded,
  toolNameError,
  type Connector,
  type ConnectorCatalogItem,
  type DiscoveredTool,
  type ToolRule,
} from "@/lib/connector-types";

function hints(tool: DiscoveredTool) {
  const a = tool.annotations ?? {};
  return [
    a.readOnlyHint && "Read only",
    a.destructiveHint && "Destructive",
    a.idempotentHint && "Idempotent",
    a.openWorldHint && "Open world",
  ].filter((value): value is string => Boolean(value));
}

export function ConnectorPolicyTab({
  connector,
  template,
  canManage,
  autoDiscover,
  discoveryBlocked,
  onSaved,
}: {
  connector: Connector;
  template?: ConnectorCatalogItem;
  canManage: boolean;
  autoDiscover?: boolean;
  discoveryBlocked?: boolean;
  onSaved: (connector: Connector) => void;
}) {
  const mcp = connector.kind === "mcp";
  const saved = useMemo(() => policyOf(connector), [connector]);
  const [rules, setRules] = useState(saved.rules);
  const [tools, setTools] = useState<ToolRule[]>(saved.allowedTools);
  const [discovered, setDiscovered] = useState<DiscoveredTool[]>();
  const [previous, setPrevious] = useState<Record<string, string>>({});
  const [discovering, setDiscovering] = useState(false);
  const [saving, setSaving] = useState(false);
  const [query, setQuery] = useState("");
  const started = useRef(false);

  const path = `connectors/${encodeURIComponent(connector.slug)}`;
  const dirty = mcp ? JSON.stringify(tools) !== JSON.stringify(saved.allowedTools) : JSON.stringify(rules) !== JSON.stringify(saved.rules);
  const tooLarge = dirty && policyTooLarge(mcp ? { allowedTools: tools } : { rules });
  const invalid = tooLarge || (!mcp && rules.some((rule) => ruleError(rule)));

  async function discover() {
    setDiscovering(true);
    try {
      const body = await apiSend<{ tools: DiscoveredTool[] | null }>(`${path}/discover-tools`, "POST");
      if (discovered) setPrevious(Object.fromEntries(discovered.map((tool) => [tool.name, tool.schemaDigest])));
      const next = body?.tools ?? [];
      setDiscovered(next);
      setTools(applyDiscoverDefaults(saved.allowedTools, next));
    } catch (cause) {
      toast.add({ title: "Could not discover tools", description: errorMessage(cause), type: "error" });
    } finally {
      setDiscovering(false);
    }
  }

  useEffect(() => {
    if (!autoDiscover || !canManage || !mcp || discoveryBlocked || started.current) return;
    started.current = true;
    void Promise.resolve().then(() => discover());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [autoDiscover, canManage, mcp, discoveryBlocked]);

  async function save() {
    setSaving(true);
    try {
      const next = await apiSend<Connector>(path, "PATCH", mcp ? { allowedTools: tools } : { rules });
      if (next) {
        const fresh = policyOf(next);
        setRules(fresh.rules);
        setTools(fresh.allowedTools);
        onSaved(next);
      }
      toast.add({ title: "Policy saved", type: "success" });
    } catch (cause) {
      toast.add({ title: "Could not save policy", description: errorMessage(cause), type: "error" });
    } finally {
      setSaving(false);
    }
  }

  const suggestedTools = template?.suggestedAllowedTools ?? [];
  const suggestedRules = template?.suggestedRules ?? [];
  const suggestedNames = new Set(suggestedTools.filter((rule) => rule.effect === "allow").map((rule) => rule.name));
  const discoveredNames = new Set((discovered ?? []).map((tool) => tool.name));
  const otherRules = tools.filter((rule) => !discoveredNames.has(rule.name) || rule.effect === "deny");
  const needle = query.trim().toLowerCase();
  const visible = (discovered ?? []).filter((tool) => !needle || `${tool.name} ${tool.description ?? ""}`.toLowerCase().includes(needle));
  const selectable = visible.map((tool) => tool.name).filter((name) => !toolNameError(name) && !name.includes("*"));
  const allowCount = (discovered ?? []).filter((tool) => toolEffect(tools, tool.name) === "allow").length;
  const askCount = (discovered ?? []).filter((tool) => toolEffect(tools, tool.name) === "ask").length;
  const selectedNames = (discovered ?? []).map((tool) => tool.name).filter((name) => toolIncluded(tools, name));

  const hasSuggestions = canManage && (mcp ? suggestedTools.length > 0 : suggestedRules.length > 0);

  return (
    <Card>
      <CardHeader>
        <CardTitle className="min-w-0 self-center wrap-anywhere">{mcp ? "Allowed tools" : "Request rules"}</CardTitle>
        {mcp && canManage && (
          <CardAction>
            <Button type="button" variant="outline" size="sm" disabled={discovering || discoveryBlocked} onClick={() => void discover()}>
              {discovering ? <Spinner data-icon="inline-start" /> : <ArrowsClockwiseIcon data-icon="inline-start" aria-hidden="true" />}
              {discovered ? "Refresh" : "Discover tools"}
            </Button>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="flex min-w-0 flex-col gap-4">
        {hasSuggestions && (
          <Collapsible className="min-w-0 rounded-lg border [overflow:var(--panel-overflow)]">
            <CollapsibleTrigger render={<Button type="button" variant="ghost" className="group h-auto w-full justify-between px-3 py-2" />}>
              <span className="flex min-w-0 items-center gap-2">Suggested by template <span className="font-mono font-normal tabular-nums text-muted-foreground">{mcp ? suggestedTools.length : suggestedRules.length}</span></span>
              <CaretDownIcon data-icon="inline-end" className="transition-transform group-data-panel-open:rotate-180" aria-hidden="true" />
            </CollapsibleTrigger>
            <CollapsibleContent data-static className="flex flex-col gap-3 border-t p-3">
              <div className="max-h-48 overflow-y-auto">{mcp ? <ToolRuleList rules={suggestedTools} /> : <RuleList rules={suggestedRules} />}</div>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="self-start"
                disabled={saving}
                onClick={() => {
                  if (mcp) setTools((current) => [...current, ...suggestedTools.filter((rule) => !current.some((item) => item.name === rule.name))]);
                  else setRules((current) => [...current, ...suggestedRules.filter((rule) => !current.some((item) => JSON.stringify(item) === JSON.stringify(rule)))]);
                }}
              >
                Add suggestions
              </Button>
            </CollapsibleContent>
          </Collapsible>
        )}

        {mcp && <FieldDescription>Deny wins over ask, and ask wins over allow. Tools with no matching rule stay denied. Ask tools stay listed for the agent and wait for approval.</FieldDescription>}
        {!mcp ? (
          <RulesEditor rules={rules} onChange={setRules} disabled={saving} readOnly={!canManage} git={connector.kind === "git"} empty />
        ) : !canManage ? (
          tools.length ? <ToolRuleList rules={tools} /> : (
            <Empty><EmptyHeader><EmptyTitle>No tools allowed</EmptyTitle></EmptyHeader></Empty>
          )
        ) : (
          <>
            {discoveryBlocked && <FieldDescription>Connect OAuth to discover tools.</FieldDescription>}
            {discovered === undefined && tools.length === 0 && !discovering && !discoveryBlocked && (
              <Empty><EmptyHeader><EmptyTitle>No tools allowed</EmptyTitle></EmptyHeader></Empty>
            )}
            {discovering && discovered === undefined && (
              <p className="flex items-center gap-2 text-muted-foreground"><Spinner />Discovering tools</p>
            )}
            {discovered !== undefined && discovered.length === 0 && (
              <Empty><EmptyHeader><EmptyTitle>No tools found</EmptyTitle></EmptyHeader></Empty>
            )}
            {discovered !== undefined && discovered.length > 0 && (
              <div className="flex min-w-0 flex-col gap-3">
                <InputGroup className="w-full sm:max-w-xs">
                  <InputGroupAddon><MagnifyingGlassIcon aria-hidden="true" /></InputGroupAddon>
                  <InputGroupInput type="search" aria-label="Search tools" placeholder="Search tools" value={query} onChange={(event) => setQuery(event.target.value)} />
                </InputGroup>
                <div className="min-w-0 rounded-lg border [overflow:var(--panel-overflow)]">
                  <SelectAllTools
                    selected={selectable.filter((name) => toolIncluded(tools, name)).length}
                    total={selectable.length}
                    filtered={Boolean(needle)}
                    disabled={saving}
                    onChange={(checked) => setTools((current) => checked ? includeTools(current, visible) : setToolsEffect(current, selectable, "deny"))}
                  >
                    <span className="shrink-0 font-mono tabular-nums text-muted-foreground">{allowCount} allow, {askCount} ask</span>
                  </SelectAllTools>
                  <div className="flex flex-wrap gap-2 border-b px-3 py-2">
                    <Button type="button" variant="outline" size="sm" disabled={saving || selectedNames.length === 0} onClick={() => setTools((current) => followToolSuggestions(current, selectedNames, discovered ?? []))}>Follow suggestions</Button>
                    <Button type="button" variant="outline" size="sm" disabled={saving || selectedNames.length === 0} onClick={() => setTools((current) => setToolsEffect(current, selectedNames, "allow"))}>Allow all</Button>
                    <Button type="button" variant="outline" size="sm" disabled={saving || selectedNames.length === 0} onClick={() => setTools((current) => setToolsEffect(current, selectedNames, "ask"))}>Ask all</Button>
                    <Button type="button" variant="outline" size="sm" disabled={saving || selectedNames.length === 0} onClick={() => setTools((current) => setToolsEffect(current, selectedNames, "deny"))}>Deny all</Button>
                  </div>
                  <ul className="flex max-h-[32rem] flex-col divide-y overflow-y-auto">
                    {visible.map((tool) => {
                      const id = `tool-${tool.name}`;
                      const changed = Boolean(previous[tool.name] && previous[tool.name] !== tool.schemaDigest);
                      const labels = hints(tool);
                      const effect = toolEffect(tools, tool.name);
                      const suggested = tool.suggestedEffect === "allow" || tool.suggestedEffect === "ask" ? tool.suggestedEffect : "";
                      return (
                        <li key={tool.name} className="min-w-0 px-3 py-2.5">
                          <Collapsible className="flex min-w-0 flex-col gap-2">
                            <div className="flex min-w-0 flex-wrap items-start gap-2">
                              <Field orientation="horizontal" className="min-w-0 flex-1">
                                <Checkbox id={id} checked={toolIncluded(tools, tool.name)} disabled={saving} onCheckedChange={(checked) => setTools((current) => setToolEffect(current, tool.name, checked === true ? suggestedToolEffect(tool.suggestedEffect) ?? "allow" : "deny"))} />
                                <FieldContent className="min-w-0">
                                  <div className="flex flex-wrap items-center gap-2">
                                    <FieldLabel htmlFor={id} className="font-mono"><IdentifierWrap value={tool.name} /></FieldLabel>
                                    {suggestedNames.has(tool.name) && <Badge variant="secondary">Suggested</Badge>}
                                    {suggested && <Badge variant={suggested === "ask" ? "warning" : "success"}>{suggested === "ask" ? "Suggests ask" : "Suggests allow"}</Badge>}
                                    {effect === "ask" && <Badge variant="warning">Ask</Badge>}
                                    {changed && <Badge variant="warning">Schema changed</Badge>}
                                  </div>
                                  {tool.description && <FieldDescription className="line-clamp-2 wrap-anywhere">{tool.description}</FieldDescription>}
                                  {labels.length > 0 && <span className="text-muted-foreground" title="Server-reported hints">{labels.join(", ")}</span>}
                                </FieldContent>
                              </Field>
                              <OptionSelect className="w-24 shrink-0" label={`Effect for ${tool.name}`} value={effect} options={toolEffectOptions} disabled={saving} onChange={(next) => setTools((current) => setToolEffect(current, tool.name, next === "ask" || next === "deny" ? next : "allow"))} />
                              <CollapsibleTrigger render={<Button type="button" variant="ghost" size="icon-sm" className="-my-1 -mr-1 shrink-0" aria-label={`Schema for ${tool.name}`} title="Schema" />}>
                                <CodeIcon aria-hidden="true" />
                              </CollapsibleTrigger>
                            </div>
                            <CollapsibleContent className="flex min-w-0 flex-col gap-2 pl-6">
                              <p className="truncate font-mono text-muted-foreground" title={tool.schemaDigest}>SHA-256 {tool.schemaDigest}</p>
                              {tool.inputSchema && <CodeBlock size="sm"><CodeBlockContent className="max-h-64">{JSON.stringify(tool.inputSchema, null, 2)}</CodeBlockContent></CodeBlock>}
                            </CollapsibleContent>
                          </Collapsible>
                        </li>
                      );
                    })}
                    {visible.length === 0 && <li className="p-3 text-muted-foreground">No matching tools</li>}
                  </ul>
                </div>
              </div>
            )}
            {otherRules.length > 0 && (
              <div className="flex flex-col gap-2">
                {discovered && <p className="font-medium">Other rules</p>}
                <ul className="flex max-h-80 flex-col divide-y overflow-y-auto rounded-lg border">
                  {otherRules.map((rule, index) => (
                    <li key={`${rule.name}-${index}`} className="flex items-center gap-2 px-3 py-1.5">
                      <EffectBadge effect={rule.effect} />
                      <span className="min-w-0 flex-1 font-mono"><IdentifierWrap value={rule.name} /></span>
                      <Button type="button" variant="ghost" size="icon-sm" aria-label={`Remove ${rule.name}`} disabled={saving} onClick={() => setTools((current) => current.filter((item) => item !== rule))}>
                        <TrashIcon aria-hidden="true" />
                      </Button>
                    </li>
                  ))}
                </ul>
              </div>
            )}
            <AddToolRule disabled={saving} onAdd={(rule) => setTools((current) => [...current.filter((item) => item.name !== rule.name), rule])} />
          </>
        )}
      </CardContent>
      {canManage && (
        <CardFooter className="flex-wrap justify-end gap-2">
          {tooLarge && <p className="mr-auto text-destructive" role="alert">Policy is over 256 KB. Select fewer {mcp ? "tools" : "rules"}.</p>}
          {dirty && <Button type="button" variant="outline" disabled={saving} onClick={() => { setRules(saved.rules); setTools(saved.allowedTools); }}>Discard</Button>}
          <Button type="button" disabled={!dirty || saving || invalid} onClick={() => void save()}>
            {saving && <Spinner data-icon="inline-start" />}
            Save policy
          </Button>
        </CardFooter>
      )}
    </Card>
  );
}
