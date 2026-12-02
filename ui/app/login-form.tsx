"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

export function LoginForm({ children }: { children: React.ReactNode }) {
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const router = useRouter();

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      const response = await fetch("/api/auth/login", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ token }) });
      const result = await response.json();
      if (!response.ok) throw new Error(result.error || "Sign in failed");
      setToken("");
      router.replace("/");
      router.refresh();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : "Sign in failed");
    } finally {
      setBusy(false);
    }
  }

  return <Card className="w-full">
    <CardHeader>{children}<CardTitle id="login-title" className="mt-4">Sign in</CardTitle><CardDescription>Enter your Buddy API token.</CardDescription></CardHeader>
    <CardContent><form onSubmit={submit}><FieldGroup><Field><FieldLabel htmlFor="token">API token</FieldLabel><Input id="token" name="token" type="password" autoComplete="off" required value={token} onChange={(event) => setToken(event.target.value)} placeholder="bbt_…" /></Field>{error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}<Field><Button className="w-full" type="submit" disabled={busy}>{busy ? "Signing in…" : "Sign in"}</Button></Field></FieldGroup></form></CardContent>
  </Card>;
}
