"use client";

import { useId, useState } from "react";
import { PlusIcon, TrashIcon } from "@phosphor-icons/react";
import { OptionSelect } from "@/components/connector-controls";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { IdentifierWrap } from "@/components/slash-wrap";
import { gitReadOnlyRules, httpMethods, ruleError, toolNameError, type ConnectorRule, type ToolRule } from "@/lib/connector-types";

const effectOptions = [{ value: "allow", label: "Allow" }, { value: "deny", label: "Deny" }];
export const toolEffectOptions = [{ value: "allow", label: "Allow" }, { value: "ask", label: "Ask" }, { value: "deny", label: "Deny" }];

export function EffectBadge({ effect }: { effect: string }) {
  const ask = effect === "ask";
  const allow = effect === "allow";
  return <Badge className="w-12" variant={allow ? "success" : ask ? "warning" : "destructive"}>{allow ? "Allow" : ask ? "Ask" : "Deny"}</Badge>;
}

export function SelectAllTools({ selected, total, filtered, disabled, onChange, children }: {
  selected: number;
  total: number;
  filtered?: boolean;
  disabled?: boolean;
  onChange: (checked: boolean) => void;
  children?: React.ReactNode;
}) {
  const id = useId();
  const all = total > 0 && selected === total;
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-b bg-muted/40 px-3 py-2">
      <Field orientation="horizontal" className="w-auto min-w-0">
        <Checkbox id={id} checked={all} indeterminate={selected > 0 && !all} disabled={disabled || total === 0} onCheckedChange={() => onChange(!all)} />
        <FieldLabel htmlFor={id}>{filtered ? "Select all matching" : "Select all"}</FieldLabel>
      </Field>
      {children}
    </div>
  );
}

export function RuleList({ rules }: { rules: ConnectorRule[] }) {
  return (
    <ul className="flex flex-col divide-y rounded-lg border">
      {rules.map((rule, index) => (
        <li key={index} className="flex flex-wrap items-center gap-2 px-3 py-2 text-xs">
          <EffectBadge effect={rule.effect} />
          <span className="font-mono text-muted-foreground">{(rule.methods ?? []).join(", ")}</span>
          <span className="min-w-0 wrap-anywhere font-mono">{rule.pathPattern}</span>
        </li>
      ))}
    </ul>
  );
}

export function ToolRuleList({ rules }: { rules: ToolRule[] }) {
  return (
    <ul className="flex flex-col divide-y rounded-lg border">
      {rules.map((rule, index) => (
        <li key={`${rule.name}-${index}`} className="flex items-center gap-2 px-3 py-2 text-xs">
          <EffectBadge effect={rule.effect} />
          <span className="min-w-0 font-mono"><IdentifierWrap value={rule.name} /></span>
        </li>
      ))}
    </ul>
  );
}

export function RulesEditor({
  rules,
  onChange,
  disabled,
  readOnly,
  git,
  empty,
}: {
  rules: ConnectorRule[];
  onChange: (rules: ConnectorRule[]) => void;
  disabled?: boolean;
  readOnly?: boolean;
  git?: boolean;
  empty?: boolean;
}) {
  const id = useId();
  const [repo, setRepo] = useState("");
  const update = (index: number, patch: Partial<ConnectorRule>) => onChange(rules.map((rule, i) => (i === index ? { ...rule, ...patch } : rule)));
  function addRepo() {
    if (!repo.trim()) return;
    onChange([...rules, ...gitReadOnlyRules(repo.trim())]);
    setRepo("");
  }

  if (readOnly) {
    return rules.length ? <RuleList rules={rules} /> : (
      <Empty><EmptyHeader><EmptyTitle>No rules</EmptyTitle></EmptyHeader></Empty>
    );
  }

  return (
    <div className="@container flex min-w-0 flex-col gap-3">
      {git && (
        <Field>
          <FieldLabel htmlFor={`${id}-repo`}>Read-only repository</FieldLabel>
          <div className="flex flex-col gap-2 sm:flex-row">
            <Input
              id={`${id}-repo`}
              className="min-w-0 flex-1 font-mono"
              value={repo}
              disabled={disabled}
              placeholder="owner/repo.git"
              onChange={(event) => setRepo(event.target.value)}
              onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); addRepo(); } }}
            />
            <Button type="button" variant="outline" disabled={disabled || !repo.trim()} onClick={addRepo}>Add repository</Button>
          </div>
        </Field>
      )}
      {rules.length === 0 && empty && (
        <Empty><EmptyHeader><EmptyTitle>No rules</EmptyTitle></EmptyHeader></Empty>
      )}
      {rules.map((rule, index) => {
        const error = ruleError(rule);
        return (
          <div key={index} className="flex min-w-0 flex-col gap-2 rounded-lg border p-3">
            <div className="grid min-w-0 gap-2 @sm:grid-cols-[minmax(0,1fr)_7rem_auto]">
              <Input
                aria-label={`Rule ${index + 1} path pattern`}
                aria-invalid={error ? true : undefined}
                className="font-mono"
                value={rule.pathPattern}
                disabled={disabled}
                placeholder="/zones/**"
                onChange={(event) => update(index, { pathPattern: event.target.value })}
              />
              <div className="flex gap-2 @sm:contents">
                <OptionSelect label={`Rule ${index + 1} effect`} value={rule.effect} options={effectOptions} disabled={disabled} onChange={(effect) => update(index, { effect })} />
                <Button type="button" variant="ghost" size="icon" aria-label={`Remove rule ${index + 1}`} disabled={disabled} onClick={() => onChange(rules.filter((_, i) => i !== index))}>
                  <TrashIcon aria-hidden="true" />
                </Button>
              </div>
            </div>
            <ToggleGroup
              multiple
              aria-label={`Rule ${index + 1} methods`}
              variant="outline"
              size="sm"
              spacing={1}
              className="max-w-full flex-wrap"
              disabled={disabled}
              value={rule.methods ?? []}
              onValueChange={(values) => {
                const next = values as string[];
                const previous = rule.methods ?? [];
                if (next.includes("*") && !previous.includes("*")) update(index, { methods: ["*"] });
                else update(index, { methods: next.length > 1 ? next.filter((method) => method !== "*") : next });
              }}
            >
              {httpMethods.map((method) => (
                <ToggleGroupItem key={method} value={method} className="px-2 font-mono aria-pressed:border-primary aria-pressed:bg-primary aria-pressed:text-primary-foreground">{method === "*" ? "Any" : method}</ToggleGroupItem>
              ))}
            </ToggleGroup>
            {error && <FieldError>{error}</FieldError>}
          </div>
        );
      })}
      <Button type="button" variant="outline" size="sm" className="self-start" disabled={disabled} onClick={() => onChange([...rules, { methods: ["GET"], pathPattern: "/", effect: "allow" }])}>
        <PlusIcon data-icon="inline-start" aria-hidden="true" />
        Add rule
      </Button>
    </div>
  );
}

export function ToolRulesEditor({ rules, onChange, disabled }: { rules: ToolRule[]; onChange: (rules: ToolRule[]) => void; disabled?: boolean }) {
  const update = (index: number, patch: Partial<ToolRule>) => onChange(rules.map((rule, i) => (i === index ? { ...rule, ...patch } : rule)));
  return (
    <div className="flex min-w-0 flex-col gap-3">
      {rules.map((rule, index) => {
        const error = toolNameError(rule.name);
        return (
          <div key={index} className="flex flex-col gap-1">
            <div className="flex min-w-0 gap-2">
              <Input aria-label={`Tool rule ${index + 1} name`} aria-invalid={error ? true : undefined} className="min-w-0 flex-1 font-mono" value={rule.name} disabled={disabled} placeholder="list_projects" onChange={(event) => update(index, { name: event.target.value })} />
              <OptionSelect className="w-24 shrink-0" label={`Tool rule ${index + 1} effect`} value={rule.effect} options={toolEffectOptions} disabled={disabled} onChange={(effect) => update(index, { effect })} />
              <Button type="button" variant="ghost" size="icon" aria-label={`Remove tool rule ${index + 1}`} disabled={disabled} onClick={() => onChange(rules.filter((_, i) => i !== index))}>
                <TrashIcon aria-hidden="true" />
              </Button>
            </div>
            {error && <FieldError>{error}</FieldError>}
          </div>
        );
      })}
      <Button type="button" variant="outline" size="sm" className="self-start" disabled={disabled} onClick={() => onChange([...rules, { name: "", effect: "allow" }])}>
        <PlusIcon data-icon="inline-start" aria-hidden="true" />
        Add tool rule
      </Button>
    </div>
  );
}

export function AddToolRule({ onAdd, disabled }: { onAdd: (rule: ToolRule) => void; disabled?: boolean }) {
  const id = useId();
  const [name, setName] = useState("");
  const [effect, setEffect] = useState("allow");
  const value = name.trim();
  const error = value ? toolNameError(value) : "";
  function add() {
    if (!value || error) return;
    onAdd({ name: value, effect });
    setName("");
  }
  return (
    <Field className="@container" data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor={`${id}-tool`}>Tool rule</FieldLabel>
      <div className="flex flex-wrap gap-2 @sm:flex-nowrap">
        <Input
          id={`${id}-tool`}
          className="w-full min-w-0 font-mono @sm:flex-1"
          value={name}
          disabled={disabled}
          placeholder="list_*"
          aria-invalid={error ? true : undefined}
          onChange={(event) => setName(event.target.value)}
          onKeyDown={(event) => { if (event.key === "Enter") { event.preventDefault(); add(); } }}
        />
        <OptionSelect className="min-w-0 flex-1 @sm:w-24 @sm:flex-none" label="New tool rule effect" value={effect} options={toolEffectOptions} disabled={disabled} onChange={setEffect} />
        <Button type="button" variant="outline" disabled={disabled || !value || Boolean(error)} onClick={add}>Add</Button>
      </div>
      {error && <FieldError>{error}</FieldError>}
    </Field>
  );
}
