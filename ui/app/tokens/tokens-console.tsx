"use client";

import { useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { LinkSimple } from "@phosphor-icons/react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { GithubMark } from "@/components/icons/github-mark";

type Token = { id: string; kind: string; clientLabel?: string; createdAt: string; expiresAt?: string; absoluteExpiresAt?: string; lastUsedAt?: string; current?: boolean };
type ExternalIdentity = { provider: string; login?: string };
type WhoAmI = { externalIdentities?: ExternalIdentity[] };

const githubErrors: Record<string, string> = {
  authorization_failed: "GitHub authorization was cancelled or failed.",
  capacity_exhausted: "Registration capacity is temporarily full. Try again shortly.",
  exchange_failed: "Could not finish linking GitHub. Try again.",
};

export function TokensConsole({ githubLinked, githubError }: { githubLinked?: string; githubError?: string }) {
  const [tokens, setTokens] = useState<Token[]>([]);
  const [busy, setBusy] = useState("");
  const [linking, setLinking] = useState(false);
  const [externalIdentities, setExternalIdentities] = useState<ExternalIdentity[]>([]);
  const [identityStatus, setIdentityStatus] = useState<"loading" | "ready" | "error">("loading");
  const router = useRouter();
  const notificationShown = useRef(false);

  async function refresh() {
    const response = await gatewayClientFetch("/api/gateway/auth/tokens", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load API tokens (${response.status})`);
    setTokens(await response.json() as Token[]);
  }

  useEffect(() => {
    if (notificationShown.current) return;
    notificationShown.current = true;
    if (githubLinked === "1") toast.add({ title: "GitHub account linked", type: "success" });
    if (githubError) toast.add({ title: "Could not link GitHub", description: githubErrors[githubError] ?? "GitHub account linking failed.", type: "error" });
  }, [githubLinked, githubError]);

  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/auth/whoami", { cache: "no-store", headers: { accept: "application/json" } }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load linked accounts (${response.status})`);
      return response.json() as Promise<WhoAmI>;
    }).then((identity) => {
      if (!current) return;
      setExternalIdentities(Array.isArray(identity.externalIdentities) ? identity.externalIdentities.filter((item) => typeof item.provider === "string" && item.provider.length > 0) : []);
      setIdentityStatus("ready");
    }).catch(() => { if (current) setIdentityStatus("error"); });
    return () => { current = false; };
  }, []);

  useEffect(() => {
    let current = true;
    gatewayClientFetch("/api/gateway/auth/tokens", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load API tokens (${response.status})`);
      return response.json() as Promise<Token[]>;
    }).then((data) => { if (current) setTokens(data); }).catch((cause: unknown) => { if (current) toast.add({ title: "Could not load API tokens", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
    return () => { current = false; };
  }, []);

  async function revoke(token: Token) {
    setBusy(token.id);
    try {
      const response = await fetch(`/api/gateway/auth/tokens/${encodeURIComponent(token.id)}`, { method: "DELETE" });
      if (!response.ok) throw new Error((await response.text()) || `Revoke failed (${response.status})`);
      toast.add({ title: token.current ? "Signed out" : "Token revoked", type: "success" });
      if (token.current) {
        await fetch("/api/auth/logout", { method: "POST" });
        router.replace("/login");
        router.refresh();
      } else await refresh();
    } catch (cause) { toast.add({ title: "Could not revoke token", description: cause instanceof Error ? cause.message : undefined, type: "error" }); }
    finally { setBusy(""); }
  }

  async function linkGitHub() {
    setLinking(true);
    try {
      const response = await fetch("/api/auth/github/start", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ intent: "link", returnTo: "/tokens" }) });
      const result = await response.json();
      if (!response.ok || typeof result.authorizationUrl !== "string") throw new Error(result.error || "Could not start GitHub linking");
      window.location.assign(result.authorizationUrl);
    } catch (cause) {
      toast.add({ title: "Could not link GitHub", description: cause instanceof Error ? cause.message : undefined, type: "error" });
      setLinking(false);
    }
  }

  const hasGitHubIdentity = externalIdentities.some((identity) => identity.provider.toLowerCase() === "github");

  return <div className="grid gap-8">
    <section className="grid gap-4" aria-labelledby="connected-accounts-title">
      <header className="grid gap-1">
        <h2 id="connected-accounts-title" className="text-lg font-medium tracking-tight">Connected accounts</h2>
        <p className="text-sm text-muted-foreground">External identities linked to your Buddy account.</p>
      </header>
      <Card size="sm">
        <CardContent className="grid gap-4">
          {identityStatus === "loading" ? <div className="flex items-center gap-3" aria-label="Loading connected accounts">
            <Skeleton className="size-9" />
            <div className="grid gap-2"><Skeleton className="h-4 w-28" /><Skeleton className="h-3 w-40" /></div>
          </div> : identityStatus === "error" ? <div className="flex flex-wrap items-center justify-between gap-4">
            <p className="text-sm text-muted-foreground">Could not load connected accounts.</p>
            <Button size="sm" variant="outline" onClick={() => window.location.reload()}>Reload</Button>
          </div> : <div className="grid gap-4">
            {externalIdentities.map((identity, index) => {
              const isGitHub = identity.provider.toLowerCase() === "github";
              const provider = isGitHub ? "GitHub" : identity.provider.charAt(0).toUpperCase() + identity.provider.slice(1);
              return <div key={`${identity.provider}:${identity.login ?? index}`} className="flex min-w-0 items-center justify-between gap-4">
                <div className="flex min-w-0 items-center gap-3">
                  {isGitHub ? <GithubMark className="size-5 shrink-0" aria-hidden="true" /> : <LinkSimple className="size-5 shrink-0" aria-hidden="true" />}
                  <div className="grid min-w-0 gap-0.5">
                    <p className="font-medium">{provider}</p>
                    {identity.login && <p className="truncate text-sm text-muted-foreground">{isGitHub ? `@${identity.login}` : identity.login}</p>}
                  </div>
                </div>
                <Badge variant="secondary">Connected</Badge>
              </div>;
            })}
            {!hasGitHubIdentity && <>
              {externalIdentities.length > 0 && <Separator />}
              <div className="flex flex-wrap items-center justify-between gap-4">
                <div className="flex min-w-0 items-center gap-3">
                  <GithubMark className="size-5 shrink-0" aria-hidden="true" />
                  <div className="grid gap-0.5">
                    <p className="font-medium">GitHub</p>
                    <p className="text-sm text-muted-foreground">Link an account to use GitHub sign-in.</p>
                  </div>
                </div>
                <Button size="sm" variant="outline" disabled={linking} onClick={() => void linkGitHub()}>{linking ? "Opening GitHub…" : "Link account"}</Button>
              </div>
            </>}
          </div>}
        </CardContent>
      </Card>
    </section>

    <section className="grid gap-4" aria-labelledby="tokens-table-title">
      <header className="grid gap-1">
        <h2 id="tokens-table-title" className="text-lg font-medium tracking-tight">Tokens and sessions</h2>
        <p className="text-sm text-muted-foreground">Review active credentials and revoke ones you no longer use.</p>
      </header>
      <Card><CardContent>{tokens.length ? <div className="overflow-x-auto"><Table className="min-w-[640px]"><TableHeader><TableRow><TableHead>Credential</TableHead><TableHead>Created</TableHead><TableHead>Last used</TableHead><TableHead>Expires</TableHead><TableHead className="text-right">Action</TableHead></TableRow></TableHeader><TableBody>{tokens.map((token) => {
      const canRevoke = token.kind === "session" || token.kind === "cli";
      return <TableRow key={token.id}><TableCell><span className="font-mono text-xs">{token.id}</span>{token.clientLabel && <span className="ml-2 text-sm text-muted-foreground">{token.clientLabel}</span>}<span className="ml-2"><Badge variant="outline">{token.kind}</Badge></span>{token.current && <Badge className="ml-2" variant="secondary">Current</Badge>}</TableCell><TableCell>{new Date(token.createdAt).toLocaleDateString()}</TableCell><TableCell>{token.lastUsedAt ? new Date(token.lastUsedAt).toLocaleString() : "Never"}</TableCell><TableCell>{token.absoluteExpiresAt ? new Date(token.absoluteExpiresAt).toLocaleDateString() : token.expiresAt ? new Date(token.expiresAt).toLocaleDateString() : "-"}</TableCell><TableCell className="text-right">{canRevoke ? <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void revoke(token)}>{busy === token.id ? "Revoking…" : token.current ? "Sign out" : "Revoke"}</Button> : <span className="text-xs text-muted-foreground" title="API tokens cannot be revoked from a browser session">Revoke via CLI</span>}</TableCell></TableRow>;
    })}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No active credentials</EmptyTitle><EmptyDescription>There are no active tokens or sessions to manage.</EmptyDescription></EmptyHeader></Empty>}{tokens.some((token) => token.kind === "api") && <p className="mt-4 text-xs text-muted-foreground">API tokens cannot be revoked from a browser session. Use the CLI with an API token to revoke them.</p>}</CardContent></Card>
    </section>
  </div>;
}
