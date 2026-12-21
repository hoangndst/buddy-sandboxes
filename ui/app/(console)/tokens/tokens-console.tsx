"use client";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";


import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { LinkSimple } from "@phosphor-icons/react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Separator } from "@/components/ui/separator";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { GithubMark } from "@/components/icons/github-mark";

type Token = { id: string; kind: string; clientLabel?: string; createdAt: string; expiresAt?: string; absoluteExpiresAt?: string; lastUsedAt?: string; current?: boolean };
type ExternalIdentity = { provider: string; login?: string };

const githubErrors: Record<string, string> = {
  authorization_failed: "GitHub authorization was cancelled or failed.",
  capacity_exhausted: "Registration capacity is temporarily full. Try again shortly.",
  exchange_failed: "Could not finish linking GitHub. Try again.",
};

export function TokensConsole({ externalIdentities, githubLinked, githubError }: { externalIdentities: ExternalIdentity[] | null; githubLinked?: string; githubError?: string }) {
  const [tokens, setTokens] = useState<Token[] | null>();
  const [target, setTarget] = useState<Token | null>(null);
  const [busy, setBusy] = useState("");
  const [linking, setLinking] = useState(false);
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
    gatewayClientFetch("/api/gateway/auth/tokens", { cache: "no-store" }).then(async (response) => {
      if (!response.ok) throw new Error(`Could not load API tokens (${response.status})`);
      return response.json() as Promise<Token[]>;
    }).then((data) => { if (current) setTokens(data); }).catch((cause: unknown) => { if (!current) return; setTokens(null); toast.add({ title: "Could not load API tokens", description: cause instanceof Error ? cause.message : undefined, type: "error" }); });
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

  const hasGitHubIdentity = externalIdentities?.some((identity) => identity.provider.toLowerCase() === "github");

  const retryLoad = () => {
    setTokens(undefined);
    void refresh().catch((cause: unknown) => {
      setTokens(null);
      toast.add({ title: "Could not load API tokens", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
  };

  return <div className="grid gap-8">
    <AlertDialog open={Boolean(target)} onOpenChange={(open) => { if (!open && !busy) setTarget(null); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">{target?.current ? "Sign out of this session?" : "Revoke token?"}</AlertDialogTitle>
            <AlertDialogDescription className="wrap-anywhere">{target?.current ? "You’ll need to sign in again." : <>Clients using {target?.id} will lose access.</>}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={!!busy} onClick={() => { if (target) void revoke(target); setTarget(null); }}>
              {target?.current ? "Sign out" : "Revoke token"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    <section className="grid gap-4" aria-labelledby="connected-accounts-title">
      <header className="grid gap-1">
        <h2 id="connected-accounts-title" className="text-lg font-medium tracking-tight">Connected accounts</h2>
      </header>
      <Card size="sm">
        <CardContent className="grid gap-4">
          {externalIdentities === null ? <div className="flex flex-wrap items-center justify-between gap-4">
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
                    <p className="text-sm text-muted-foreground">Sign in with GitHub.</p>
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
        <h2 id="tokens-table-title" className="text-lg font-medium tracking-tight">Active sessions and tokens</h2>
      </header>
      <Card><CardContent>{tokens === undefined ? <TableSkeleton label="Loading tokens" /> : tokens === null ? <LoadError title="Could not load tokens and sessions" message="Check your connection or retry." onRetry={retryLoad} /> : tokens.length ? <>
        <div className="divide-y md:hidden">
          {tokens.map((token) => {
            const canRevoke = token.kind === "session" || token.kind === "cli";
            return (
              <div key={token.id} className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge variant="outline">{token.kind}</Badge>
                  {token.current && <Badge variant="secondary">Current</Badge>}
                  {token.clientLabel && <span className="truncate text-sm text-foreground">{token.clientLabel}</span>}
                </div>
                <span className="break-all font-mono text-xs text-muted-foreground">{token.id}</span>
                <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
                  <span>Created {new Date(token.createdAt).toLocaleDateString()}</span>
                  <span>Last used {token.lastUsedAt ? new Date(token.lastUsedAt).toLocaleString() : "Never"}</span>
                </div>
                <div className="pt-1">
                  {canRevoke ? (
                    <Button size="sm" variant="outline" className="w-full" disabled={busy !== ""} onClick={() => setTarget(token)}>
                      {busy === token.id ? "Revoking…" : token.current ? "Sign out" : "Revoke"}
                    </Button>
                  ) : (
                    <span className="text-xs text-muted-foreground">Revoke via CLI</span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
        <div className="hidden overflow-x-auto md:block"><Table className="w-full"><TableHeader><TableRow><TableHead>Credential</TableHead><TableHead>Created</TableHead><TableHead>Last used</TableHead><TableHead>Expires</TableHead><TableHead className="text-right">Action</TableHead></TableRow></TableHeader><TableBody>{tokens.map((token) => {
          const canRevoke = token.kind === "session" || token.kind === "cli";
          return <TableRow key={token.id}><TableCell><span className="font-mono text-xs">{token.id}</span>{token.clientLabel && <span className="ml-2 text-sm text-muted-foreground">{token.clientLabel}</span>}<span className="ml-2"><Badge variant="outline">{token.kind}</Badge></span>{token.current && <Badge className="ml-2" variant="secondary">Current</Badge>}</TableCell><TableCell>{new Date(token.createdAt).toLocaleDateString()}</TableCell><TableCell>{token.lastUsedAt ? new Date(token.lastUsedAt).toLocaleString() : "Never"}</TableCell><TableCell>{token.absoluteExpiresAt ? new Date(token.absoluteExpiresAt).toLocaleDateString() : token.expiresAt ? new Date(token.expiresAt).toLocaleDateString() : "-"}</TableCell><TableCell className="text-right">{canRevoke ? <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => setTarget(token)}>{busy === token.id ? "Revoking…" : token.current ? "Sign out" : "Revoke"}</Button> : <span className="text-xs text-muted-foreground" title="API tokens cannot be revoked from a browser session">Revoke via CLI</span>}</TableCell></TableRow>;
        })}</TableBody></Table></div>
      </> : <Empty><EmptyHeader><EmptyTitle>No active tokens or sessions</EmptyTitle></EmptyHeader></Empty>}</CardContent></Card>
    </section>
  </div>;
}
