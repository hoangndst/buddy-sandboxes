"use client";

import { Field, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { PolicyDraft } from "@/lib/tenant-policy";

const quotaFields: { key: keyof PolicyDraft; id: string; label: string }[] = [
  { key: "pods", id: "pods", label: "Pods" },
  { key: "persistentvolumeclaims", id: "pvcs", label: "Persistent volume claims" },
  { key: "requestsStorage", id: "storage", label: "Storage requests" },
  { key: "requestsCpu", id: "cpu-requests", label: "CPU requests" },
  { key: "requestsMemory", id: "memory-requests", label: "Memory requests" },
  { key: "limitsCpu", id: "cpu-limits", label: "CPU limits" },
  { key: "limitsMemory", id: "memory-limits", label: "Memory limits" },
];

export function TenantPolicyFields({
  idPrefix,
  draft,
  onChange,
  disabled = false,
}: {
  idPrefix: string;
  draft: PolicyDraft;
  onChange: (next: PolicyDraft) => void;
  disabled?: boolean;
}) {
  function set<K extends keyof PolicyDraft>(key: K, value: string) {
    onChange({ ...draft, [key]: value });
  }

  return (
    <div className="flex flex-col gap-6">
      <FieldSet>
        <FieldLegend>Resource quota</FieldLegend>
        <FieldGroup className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          {quotaFields.map((field) => (
            <Field key={field.key}>
              <FieldLabel htmlFor={`${idPrefix}-${field.id}`}>{field.label}</FieldLabel>
              <Input
                id={`${idPrefix}-${field.id}`}
                value={draft[field.key]}
                disabled={disabled}
                onChange={(event) => set(field.key, event.target.value)}
              />
            </Field>
          ))}
        </FieldGroup>
      </FieldSet>
      <div className="grid gap-6 sm:grid-cols-2">
        <FieldSet>
          <FieldLegend>Default requests</FieldLegend>
          <FieldGroup className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor={`${idPrefix}-default-request-cpu`}>CPU</FieldLabel>
              <Input
                id={`${idPrefix}-default-request-cpu`}
                value={draft.defaultRequestCpu}
                disabled={disabled}
                onChange={(event) => set("defaultRequestCpu", event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor={`${idPrefix}-default-request-memory`}>Memory</FieldLabel>
              <Input
                id={`${idPrefix}-default-request-memory`}
                value={draft.defaultRequestMemory}
                disabled={disabled}
                onChange={(event) => set("defaultRequestMemory", event.target.value)}
              />
            </Field>
          </FieldGroup>
        </FieldSet>
        <FieldSet>
          <FieldLegend>Default limits</FieldLegend>
          <FieldGroup className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor={`${idPrefix}-default-limit-cpu`}>CPU</FieldLabel>
              <Input
                id={`${idPrefix}-default-limit-cpu`}
                value={draft.defaultLimitCpu}
                disabled={disabled}
                onChange={(event) => set("defaultLimitCpu", event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor={`${idPrefix}-default-limit-memory`}>Memory</FieldLabel>
              <Input
                id={`${idPrefix}-default-limit-memory`}
                value={draft.defaultLimitMemory}
                disabled={disabled}
                onChange={(event) => set("defaultLimitMemory", event.target.value)}
              />
            </Field>
          </FieldGroup>
        </FieldSet>
      </div>
    </div>
  );
}
