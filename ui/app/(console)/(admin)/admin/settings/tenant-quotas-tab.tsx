"use client";

import { useEffect, useMemo, useState } from "react";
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
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldLabel } from "@/components/ui/field";
import { Progress, ProgressValue } from "@/components/ui/progress";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { ProhibitIcon } from "@phosphor-icons/react";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { atHardLimit, usagePercent } from "@/lib/k8s-quantity";
import {
  QUOTA_KEYS,
  changedPolicyPatch,
  draftFromPolicy,
  draftsEqual,
  emptyPolicyDraft,
  policyFromDraft,
  quotaLabel,
  type NamespacePolicy,
  type PolicyDraft,
} from "@/lib/tenant-policy";
import { TenantPolicyFields } from "./tenant-policy-fields";

export function TenantQuotasTab({
  namespaces,
  defaultConfigured,
}: {
  namespaces: string[];
  defaultConfigured: boolean;
}) {
  const options = useMemo(
    () => namespaces.map((value) => ({ value, label: value })),
    [namespaces],
  );
  const [namespace, setNamespace] = useState(
    () => namespaces.find((name) => name.startsWith("buddy-")) || namespaces[0] || "",
  );
  const selectedNamespace =
    namespace && namespaces.includes(namespace)
      ? namespace
      : namespaces.find((name) => name.startsWith("buddy-")) || namespaces[0] || "";
  const [policy, setPolicy] = useState<NamespacePolicy | null>();
  const [status, setStatus] = useState<"idle" | "missing" | "unavailable" | "error">("idle");
  const [error, setError] = useState("");
  const [draft, setDraft] = useState<PolicyDraft>(emptyPolicyDraft());
  const [baseline, setBaseline] = useState<PolicyDraft>(emptyPolicyDraft());
  const [busy, setBusy] = useState(false);
  const [resetOpen, setResetOpen] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    void Promise.resolve()
      .then(async () => {
        if (!selectedNamespace) {
          setPolicy(null);
          return;
        }
        setPolicy(undefined);
        setStatus("idle");
        setError("");
        const response = await gatewayClientFetch(
          `/api/gateway/admin/namespaces/${encodeURIComponent(selectedNamespace)}/policy`,
          { cache: "no-store", signal: controller.signal },
        );
        if (response.status === 404) {
          setPolicy(null);
          setStatus("missing");
          return;
        }
        if (response.status === 503) {
          setPolicy(null);
          setStatus("unavailable");
          setError(await readGatewayError(response));
          return;
        }
        if (!response.ok) throw new Error(await readGatewayError(response));
        const data = (await response.json()) as NamespacePolicy;
        if (controller.signal.aborted) return;
        setPolicy(data);
        const next = draftFromPolicy(data.policy);
        setDraft(next);
        setBaseline(next);
      })
      .catch((cause) => {
        if (controller.signal.aborted) return;
        setPolicy(null);
        setStatus("error");
        setError(cause instanceof Error ? cause.message : String(cause));
      });
    return () => controller.abort();
  }, [selectedNamespace]);

  const usageKeys = useMemo(() => {
    if (!policy) return [];
    const keys = new Set<string>([
      ...QUOTA_KEYS,
      ...Object.keys(policy.usage ?? {}),
      ...Object.keys(policy.hard ?? {}),
    ]);
    return Array.from(keys).filter((key) => policy.usage?.[key] || policy.hard?.[key] || policy.policy.resourceQuota?.[key]);
  }, [policy]);

  async function saveOverride() {
    if (!policy) return;
    const patch = changedPolicyPatch(policy.policy, policyFromDraft(draft));
    if (!Object.keys(patch).length) return;
    setBusy(true);
    try {
      const response = await gatewayClientFetch(
        `/api/gateway/admin/namespaces/${encodeURIComponent(selectedNamespace)}/policy`,
        {
          method: "PATCH",
          headers: { "content-type": "application/json" },
          body: JSON.stringify(patch),
        },
      );
      if (!response.ok) throw new Error(await readGatewayError(response));
      const updated = (await response.json()) as NamespacePolicy;
      setPolicy(updated);
      const next = draftFromPolicy(updated.policy);
      setDraft(next);
      setBaseline(next);
      toast.add({ title: "Tenant quota override saved", type: "success" });
    } catch (cause) {
      toast.add({
        title: "Could not save override",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  async function resetPolicy() {
    setResetOpen(false);
    setBusy(true);
    try {
      const response = await gatewayClientFetch(
        `/api/gateway/admin/namespaces/${encodeURIComponent(selectedNamespace)}/policy`,
        { method: "DELETE" },
      );
      if (!response.ok) throw new Error(await readGatewayError(response));
      const updated = (await response.json()) as NamespacePolicy;
      setPolicy(updated);
      const next = draftFromPolicy(updated.policy);
      setDraft(next);
      setBaseline(next);
      toast.add({ title: "Tenant quota reset to default", type: "success" });
    } catch (cause) {
      toast.add({
        title: "Could not reset tenant quota",
        description: cause instanceof Error ? cause.message : undefined,
        type: "error",
      });
    } finally {
      setBusy(false);
    }
  }

  if (!namespaces.length) {
    return (
      <Empty className="border">
        <EmptyHeader>
          <EmptyTitle>No namespaces</EmptyTitle>
          <EmptyDescription>User accounts did not return any namespaces.</EmptyDescription>
        </EmptyHeader>
      </Empty>
    );
  }

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <div className="flex flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-end sm:justify-between">
        <Field className="w-full sm:max-w-xs">
          <FieldLabel htmlFor="tenant-quota-namespace">Namespace</FieldLabel>
          <Select
            items={options}
            value={selectedNamespace || null}
            onValueChange={(value) => {
              if (value) setNamespace(value);
            }}
          >
            <SelectTrigger id="tenant-quota-namespace" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {options.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </Field>
        {policy ? (
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant={policy.customOverride ? "secondary" : "muted"}>
              {policy.customOverride ? "Custom override" : "Inherits default"}
            </Badge>
            {(policy.policyVersion || policy.updatedAt) && (
              <p className="text-xs text-muted-foreground">
                {[
                  policy.policyVersion ? `Policy ${policy.policyVersion}` : "",
                  policy.updatedAt ? `Updated ${new Date(policy.updatedAt).toLocaleString()}` : "",
                ]
                  .filter(Boolean)
                  .join(". ")}
              </p>
            )}
          </div>
        ) : null}
      </div>

      {policy === undefined ? (
        <Skeleton className="h-64 rounded-lg w-full" aria-label="Loading tenant quota" />
      ) : status === "missing" ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ProhibitIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>Not a managed tenant namespace</EmptyTitle>
            <EmptyDescription>Quota policy is available only for managed personal namespaces.</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : status === "unavailable" || status === "error" || !policy ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyTitle>
              {status === "unavailable" ? "Tenant policy management is unavailable" : "Could not load tenant quota"}
            </EmptyTitle>
            {error ? <EmptyDescription>{error}</EmptyDescription> : null}
          </EmptyHeader>
        </Empty>
      ) : (
        <>
          {usageKeys.length > 0 && (policy.usage || policy.hard) ? (
            <Card>
              <CardHeader>
                <CardTitle>Usage against hard limits</CardTitle>
              </CardHeader>
              <CardContent>
                <div className="min-w-0 overflow-x-auto rounded-lg border">
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>Resource</TableHead>
                        <TableHead>Used / Hard limit</TableHead>
                        <TableHead className="hidden sm:table-cell">Utilization</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {usageKeys.map((key) => {
                        const used = policy.usage?.[key];
                        const hard = policy.hard?.[key] ?? policy.policy.resourceQuota?.[key];
                        const percent = usagePercent(used, hard);
                        const full = atHardLimit(used, hard);
                        return (
                          <TableRow key={key}>
                            <TableCell className="whitespace-normal">
                              <span className="inline-flex flex-wrap items-center gap-2">
                                {quotaLabel(key)}
                                {full ? <Badge variant="warning">At hard limit</Badge> : null}
                              </span>
                            </TableCell>
                            <TableCell className="font-mono tabular-nums">
                              {used ?? "-"} / {hard ?? "-"}
                            </TableCell>
                            <TableCell className="hidden sm:table-cell">
                              {percent === null ? (
                                "-"
                              ) : (
                                <Progress value={percent} className="min-w-32">
                                  <ProgressValue />
                                </Progress>
                              )}
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </div>
              </CardContent>
            </Card>
          ) : null}

          <Card>
            <CardHeader>
              <CardTitle>Policy</CardTitle>
            </CardHeader>
            <CardContent>
              <TenantPolicyFields idPrefix="namespace-policy" draft={draft} onChange={setDraft} disabled={busy} />
            </CardContent>
            <CardFooter className="flex-wrap justify-end gap-2">
              {policy.customOverride ? (
                <Button
                  type="button"
                  variant="outline"
                  disabled={busy || !defaultConfigured}
                  onClick={() => setResetOpen(true)}
                >
                  Reset to default
                </Button>
              ) : null}
              <Button type="button" disabled={busy || draftsEqual(draft, baseline)} onClick={() => void saveOverride()}>
                {busy && <Spinner data-icon="inline-start" />}
                Save override
              </Button>
            </CardFooter>
          </Card>
        </>
      )}

      <AlertDialog open={resetOpen} onOpenChange={(open) => { if (!open && !busy) setResetOpen(false); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Reset tenant quota to default?</AlertDialogTitle>
            <AlertDialogDescription>
              This clears the custom override and restores the default tenant policy.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction disabled={busy} onClick={() => void resetPolicy()}>
              Reset to default
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
