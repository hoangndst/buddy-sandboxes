"use client";

import { useState } from "react";
import { CheckCircle, ShieldWarning, XCircle } from "@phosphor-icons/react";
import { REGEXP_ONLY_DIGITS_AND_CHARS } from "input-otp";
import { cn } from "@/lib/utils";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { InputOTP, InputOTPGroup, InputOTPSeparator, InputOTPSlot } from "@/components/ui/input-otp";
import { toast } from "@/components/ui/toast";

type Inspection = {
  clientLabel: string;
  clientLabelVerified: boolean;
  requestedAt: string;
  expiresAt: string;
  credentialKind: string;
  credentialLifetimeSeconds: number;
  account: { displayName: string; role: string; namespace: string };
  permissions: string[];
  providerCredentialsIncluded: boolean;
};

const formatCode = (value: string) => {
  const compact = value.replace(/[^a-z\d]/gi, "").slice(0, 12).toUpperCase();
  return compact.match(/.{1,4}/g)?.join("-") ?? "";
};

export function DeviceApproval({ initialCode = "" }: { initialCode?: string }) {
  const [code, setCode] = useState(formatCode(initialCode).replaceAll("-", ""));
  const [details, setDetails] = useState<Inspection | null>(null);
  const [busy, setBusy] = useState("");
  const [finished, setFinished] = useState<"approved" | "denied" | "">("");

  async function inspect(value = code) {
    const userCode = formatCode(value);
    if (userCode.replaceAll("-", "").length !== 12) {
      toast.add({ title: "Enter the 12-character device code", type: "error" });
      return;
    }
    setBusy("inspect"); setDetails(null); setFinished("");
    try {
      const response = await fetch("/api/gateway/auth/device/authorizations/inspect", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ userCode }) });
      if (response.status === 404) throw new Error("Invalid or expired code. Check the code shown by buddy-sbx.");
      const result = await response.json().catch(() => null);
      if (!response.ok) throw new Error(result?.error || result?.message || "Could not inspect this request");
      setCode(userCode.replaceAll("-", "")); setDetails(result as Inspection);
    } catch (cause) { toast.add({ title: "Could not verify device code", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(""); }
  }

  async function decide(action: "approve" | "deny") {
    setBusy(action);
    try {
      const response = await fetch(`/api/gateway/auth/device/authorizations/${action}`, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ userCode: formatCode(code) }) });
      if (!response.ok) {
        const result = await response.json().catch(() => null);
        throw new Error(response.status === 404 ? "This device code expired or was already used." : result?.error || result?.message || `Could not ${action} this request`);
      }
      setFinished(action === "approve" ? "approved" : "denied"); setDetails(null);
      toast.add({ title: action === "approve" ? "CLI access approved" : "CLI request denied", type: "success" });
    } catch (cause) { toast.add({ title: `Could not ${action} CLI access`, description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(""); }
  }

  const reviewing = Boolean(details);
  const lifetimeDays = details ? Math.round(details.credentialLifetimeSeconds / 86400) : 0;
  return <div className={cn("mx-auto grid w-full gap-8", reviewing ? "max-w-4xl" : "max-w-2xl")}>
    <header className="grid justify-items-center gap-3 text-center">
      <p className="text-sm font-medium text-muted-foreground">Buddy CLI</p>
      <h1 className="text-3xl font-semibold tracking-tight sm:text-4xl">Connect your terminal</h1>
      <p className="max-w-prose text-muted-foreground text-pretty">Enter the one-time code from <span className="font-mono text-foreground">buddy-sbx</span>, then review what this device is requesting.</p>
    </header>
    <Card className="w-full">
      <CardHeader className={cn(reviewing ? "items-start text-left" : "items-center text-center")}>
        <CardTitle>{finished ? "Request complete" : details ? "Review access request" : "Enter your device code"}</CardTitle>
        <CardDescription>{finished ? "You can return to your terminal." : details ? "Confirm the account and access before authorizing this CLI." : "The code is shown in the terminal where you ran buddy-sbx login."}</CardDescription>
        {details && <Badge variant="outline" className="font-mono tabular-nums">{formatCode(code)}</Badge>}
      </CardHeader>
      <CardContent className={cn("grid gap-6", reviewing ? "text-left" : "text-center")}>
        {finished ? <Alert className="justify-items-center text-center">
          <div className="flex justify-center"><CheckCircle className="size-5" aria-hidden="true" /></div>
          <AlertTitle>{finished === "approved" ? "CLI access approved" : "Request denied"}</AlertTitle>
          <AlertDescription>{finished === "approved" ? "Return to your terminal. The CLI will finish signing in automatically." : "The CLI will not receive access to your Buddy account."}</AlertDescription>
        </Alert> : details ? <>
          <div className="grid gap-8 lg:grid-cols-[minmax(0,1fr)_minmax(15rem,0.7fr)]">
            <section className="grid content-start gap-5" aria-label="Device and account details">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="grid gap-1">
                  <h2 className="font-medium">{details.clientLabel}</h2>
                  <p className="text-sm text-muted-foreground">Device name supplied by the requesting CLI</p>
                </div>
                <Badge variant={details.clientLabelVerified ? "secondary" : "outline"}>{details.clientLabelVerified ? "Verified device" : "Unverified device"}</Badge>
              </div>
              <dl className="grid gap-x-6 gap-y-5 rounded-lg bg-muted/30 p-4 text-sm sm:grid-cols-2">
                <div><dt className="text-muted-foreground">Account</dt><dd className="mt-1 font-medium">{details.account.displayName} <span className="font-normal text-muted-foreground">({details.account.role})</span></dd></div>
                <div><dt className="text-muted-foreground">Namespace</dt><dd className="mt-1 break-all font-mono">{details.account.namespace}</dd></div>
                <div><dt className="text-muted-foreground">Credential</dt><dd className="mt-1">{details.credentialKind} token</dd></div>
                <div><dt className="text-muted-foreground">Lifetime</dt><dd className="mt-1 tabular-nums">{lifetimeDays} days</dd></div>
                <div><dt className="text-muted-foreground">Requested</dt><dd className="mt-1 tabular-nums">{new Date(details.requestedAt).toLocaleString()}</dd></div>
                <div><dt className="text-muted-foreground">Expires</dt><dd className="mt-1 tabular-nums">{new Date(details.expiresAt).toLocaleString()}</dd></div>
              </dl>
            </section>
            <aside className="grid content-start gap-5">
              <section className="grid content-start gap-3" aria-labelledby="device-permissions-title">
                <h2 id="device-permissions-title" className="text-sm font-medium">Permissions requested</h2>
                <ul className="grid gap-2 text-sm">{details.permissions.map((permission) => <li key={permission}><Badge variant="secondary" className="whitespace-normal text-left">{permission}</Badge></li>)}</ul>
              </section>
              <Alert variant={details.providerCredentialsIncluded ? "destructive" : "default"}>
                <ShieldWarning aria-hidden="true" />
                <AlertTitle>{details.providerCredentialsIncluded ? "Provider credentials included" : "Provider credentials excluded"}</AlertTitle>
                <AlertDescription>{details.providerCredentialsIncluded ? "This request includes provider credentials. Approve only if you intended to share them." : "No GitHub or repository credentials will be shared with the CLI."}</AlertDescription>
              </Alert>
            </aside>
          </div>
        </> : <form onSubmit={(event) => { event.preventDefault(); void inspect(); }} className="grid justify-items-center gap-4">
          <FieldGroup>
            <Field className="items-center text-center">
              <FieldLabel className="mx-auto w-full justify-center text-center" htmlFor="device-code">One-time code</FieldLabel>
              <InputOTP id="device-code" aria-label="12-character device code" autoComplete="one-time-code" containerClassName="mx-auto flex w-full max-w-full flex-col items-center gap-2 sm:flex-row sm:flex-wrap sm:justify-center" maxLength={12} pattern={REGEXP_ONLY_DIGITS_AND_CHARS} value={code} onChange={(value) => setCode(value.toUpperCase())} onPaste={(event) => {
                const pastedCode = formatCode(event.clipboardData.getData("text")).replaceAll("-", "");
                if (pastedCode) {
                  event.preventDefault();
                  setCode(pastedCode);
                }
              }} disabled={busy !== ""}>
                <InputOTPGroup className="max-sm:[&_[data-slot=input-otp-slot]]:size-8">
                  <InputOTPSlot index={0} />
                  <InputOTPSlot index={1} />
                  <InputOTPSlot index={2} />
                  <InputOTPSlot index={3} />
                </InputOTPGroup>
                <InputOTPSeparator />
                <InputOTPGroup className="max-sm:[&_[data-slot=input-otp-slot]]:size-8">
                  <InputOTPSlot index={4} />
                  <InputOTPSlot index={5} />
                  <InputOTPSlot index={6} />
                  <InputOTPSlot index={7} />
                </InputOTPGroup>
                <InputOTPSeparator />
                <InputOTPGroup className="max-sm:[&_[data-slot=input-otp-slot]]:size-8">
                  <InputOTPSlot index={8} />
                  <InputOTPSlot index={9} />
                  <InputOTPSlot index={10} />
                  <InputOTPSlot index={11} />
                </InputOTPGroup>
              </InputOTP>
              <FieldDescription className="mx-auto text-center">Codes expire after a short time and can only be used once.</FieldDescription>
            </Field>
          </FieldGroup>
          <Button className="mx-auto min-w-36" type="submit" disabled={busy !== ""}>{busy === "inspect" ? "Checking request…" : "Continue"}</Button>
        </form>}
      </CardContent>
      {details && <CardFooter className="justify-between gap-3">
        <Button variant="ghost" size="sm" disabled={busy !== ""} onClick={() => setDetails(null)}>Change code</Button>
        <div className="flex gap-2">
          <Button variant="outline" disabled={busy !== ""} onClick={() => void decide("deny")}><XCircle data-icon="inline-start" aria-hidden="true"/>{busy === "deny" ? "Denying…" : "Deny"}</Button>
          <Button disabled={busy !== ""} onClick={() => void decide("approve")}>{busy === "approve" ? "Approving…" : "Approve CLI"}</Button>
        </div>
      </CardFooter>}
    </Card>
  </div>;
}
