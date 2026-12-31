"use client";

import { useState } from "react";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { toast } from "@/components/ui/toast";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { parseGatewayErrorText } from "@/lib/gateway-error";
import {
  draftFromPolicy,
  draftsEqual,
  emptyPolicyDraft,
  policyFromDraft,
  type PolicyDraft,
  type TenantPolicy,
} from "@/lib/tenant-policy";
import { TenantPolicyFields } from "./tenant-policy-fields";

export function DefaultTenantPolicyCard({
  policy,
  onSaved,
}: {
  policy?: TenantPolicy | null;
  onSaved: (next: TenantPolicy | null) => void;
}) {
  const [draft, setDraft] = useState<PolicyDraft>(() => (policy ? draftFromPolicy(policy) : emptyPolicyDraft()));
  const [baseline, setBaseline] = useState<PolicyDraft>(() => (policy ? draftFromPolicy(policy) : emptyPolicyDraft()));
  const [applyToExisting, setApplyToExisting] = useState(false);
  const [confirmApply, setConfirmApply] = useState(false);
  const [busy, setBusy] = useState(false);
  const [seenPolicy, setSeenPolicy] = useState(policy);

  if (policy !== seenPolicy) {
    const next = policy ? draftFromPolicy(policy) : emptyPolicyDraft();
    setSeenPolicy(policy);
    setDraft(next);
    setBaseline(next);
    setApplyToExisting(false);
  }

  const dirty = !draftsEqual(draft, baseline);

  async function save() {
    setConfirmApply(false);
    setBusy(true);
    try {
      const response = await gatewayClientFetch("/api/gateway/admin/settings", {
        method: "PATCH",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({
          defaultTenantPolicy: policyFromDraft(draft),
          ...(applyToExisting ? { applyToExisting: true } : {}),
        }),
      });
      const text = await response.text();
      if (!response.ok) {
        if (response.status === 500 && text.includes("System settings saved")) {
          const reload = await gatewayClientFetch("/api/gateway/admin/settings", { cache: "no-store" });
          if (reload.ok) {
            const data = (await reload.json()) as { defaultTenantPolicy?: TenantPolicy | null };
            onSaved(data.defaultTenantPolicy ?? null);
          }
        }
        throw new Error(parseGatewayErrorText(text, response.status, response.headers.get("content-type")));
      }
      const updated = JSON.parse(text) as { defaultTenantPolicy?: TenantPolicy | null };
      onSaved(updated.defaultTenantPolicy ?? policyFromDraft(draft));
      toast.add({ title: "Default tenant policy updated", type: "success" });
    } catch (cause) {
      toast.add({
        title: "Could not update default policy",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  if (!policy) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>Default tenant policy</CardTitle>
        </CardHeader>
        <CardContent>
          <Empty>
            <EmptyHeader>
              <EmptyTitle>Default tenant policy is not configured</EmptyTitle>
              <EmptyDescription>The API did not return a default tenant policy.</EmptyDescription>
            </EmptyHeader>
          </Empty>
        </CardContent>
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>Default tenant policy</CardTitle>
      </CardHeader>
      <CardContent>
        <form
          id="default-tenant-policy"
          onSubmit={(event) => {
            event.preventDefault();
            if (applyToExisting) setConfirmApply(true);
            else void save();
          }}
        >
          <TenantPolicyFields idPrefix="default-policy" draft={draft} onChange={setDraft} disabled={busy} />
          <Field orientation="horizontal" className="mt-6 items-center justify-between">
            <div className="grid gap-1">
              <FieldLabel htmlFor="apply-default-policy">Apply to namespaces that inherit the default</FieldLabel>
              <FieldDescription>Custom overrides stay unchanged.</FieldDescription>
            </div>
            <Switch
              id="apply-default-policy"
              checked={applyToExisting}
              disabled={busy || !dirty}
              onCheckedChange={setApplyToExisting}
            />
          </Field>
        </form>
      </CardContent>
      <CardFooter className="justify-end">
        <Button type="submit" form="default-tenant-policy" disabled={busy || !dirty}>
          {busy && <Spinner data-icon="inline-start" />}
          {busy ? "Saving" : "Save default policy"}
        </Button>
      </CardFooter>
      <AlertDialog open={confirmApply} onOpenChange={(open) => { if (!open && !busy) setConfirmApply(false); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Apply default policy to existing namespaces?</AlertDialogTitle>
            <AlertDialogDescription>
              Namespaces that inherit the default will be updated. Namespaces with a custom override stay unchanged.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction disabled={busy} onClick={() => void save()}>
              Apply to existing
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
