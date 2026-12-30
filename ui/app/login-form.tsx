"use client";

import { useEffect, useRef, useState } from "react";
import { Buddy } from "@/components/buddy";
import { GithubMark } from "@/components/icons/github-mark";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldSeparator } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { toast } from "@/components/ui/toast";

const githubMessages: Record<string, string> = {
  authorization_failed: "GitHub sign-in failed. Try again.",
  capacity_exhausted: "Registration capacity is temporarily full. Try again shortly.",
  exchange_failed: "Could not finish GitHub sign-in. Try again.",
  session_failed: "GitHub sign-in finished, but the Buddy session could not be saved.",
};

export function LoginForm({ returnTo = "/", githubError }: { returnTo?: string; githubError?: string }) {
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const [githubBusy, setGithubBusy] = useState(false);
  const [failed, setFailed] = useState(Boolean(githubError));
  const [typingToken, setTypingToken] = useState(false);
  const notificationShown = useRef(false);

  useEffect(() => {
    if (notificationShown.current) return;
    notificationShown.current = true;
    if (githubError) toast.add({ title: "GitHub sign-in", description: githubMessages[githubError] ?? "GitHub sign-in could not be completed.", type: "error" });
  }, [githubError]);

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setBusy(true);
    try {
      setFailed(false);
      const response = await fetch("/api/auth/login", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ token }) });
      const result = await response.json();
      if (!response.ok) throw new Error(result.error || "Sign in failed");
      setToken("");
      window.location.replace(returnTo.startsWith("/") && !returnTo.startsWith("//") ? returnTo : "/");
    } catch (cause) {
      setFailed(true);
      toast.add({ title: "Sign in failed", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    } finally {
      setBusy(false);
    }
  }

  async function continueWithGitHub() {
    setGithubBusy(true);
    try {
      const response = await fetch("/api/auth/github/start", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ intent: "login", returnTo }) });
      const result = await response.json();
      if (!response.ok || typeof result.authorizationUrl !== "string") throw new Error(result.error || "Could not start GitHub sign-in");
      window.location.assign(result.authorizationUrl);
    } catch (cause) {
      setFailed(true);
      toast.add({ title: "Could not start GitHub sign-in", description: cause instanceof Error ? cause.message : undefined, type: "error" });
      setGithubBusy(false);
    }
  }

  // Buddy looks away while a token is on screen.
  const mood = busy || githubBusy ? "working" : typingToken ? "shy" : failed ? "worried" : "idle";

  return (
    <form onSubmit={submit}>
      <FieldGroup>
        <div className="flex flex-col items-start gap-1">
          <Buddy mood={mood} crop="head" follow className="mb-3 size-16" />
          <h1 id="login-title" className="text-page-title">Sign in to Buddy Sandboxes</h1>
          <FieldDescription className="text-sm">Use your GitHub account to access your namespaces.</FieldDescription>
        </div>
        <Field>
          <Button type="button" disabled={githubBusy || busy} onClick={() => void continueWithGitHub()}>
            {githubBusy ? <Spinner data-icon="inline-start" /> : <GithubMark data-icon="inline-start" aria-hidden="true" />}
            {githubBusy ? "Connecting to GitHub…" : "Continue with GitHub"}
          </Button>
        </Field>
        <FieldSeparator>or use a token</FieldSeparator>
        <Field>
          <FieldLabel htmlFor="token">Buddy config token</FieldLabel>
          <Input id="token" onFocus={() => setTypingToken(true)} onBlur={() => setTypingToken(false)} name="token" type="password" autoComplete="off" required value={token} onChange={(event) => setToken(event.target.value)} placeholder="bbt_…" />
        </Field>
        <Field>
          <Button type="submit" variant="outline" disabled={busy || githubBusy}>
            {busy && <Spinner data-icon="inline-start" />}
            {busy ? "Signing in…" : "Sign in with token"}
          </Button>
        </Field>
        <FieldDescription>
          Using the CLI? Run <code className="font-mono text-foreground">buddy-sbx login</code> and approve the request in your browser.
        </FieldDescription>
      </FieldGroup>
    </form>
  );
}
