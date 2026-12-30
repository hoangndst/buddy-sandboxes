"use client";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";


import { TableSkeleton } from "@/components/loading-content";
import { LoadError } from "@/components/load-error";
import { useEffect, useMemo, useRef, useState } from "react";
import { reloadAfterSave } from "@/lib/after-save";
import { gatewayClientFetch } from "@/lib/gateway-client";
import { readGatewayError } from "@/lib/gateway-error";
import { DotsThreeIcon, LinkSimple, MagnifyingGlassIcon } from "@phosphor-icons/react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";
import { GithubMark } from "@/components/icons/github-mark";
import { formatRelativeTime } from "@/lib/relative-time";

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
  const [revokeOthersOpen, setRevokeOthersOpen] = useState(false);
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [busy, setBusy] = useState("");
  const [linking, setLinking] = useState(false);
  const notificationShown = useRef(false);
  const pageSize = 10;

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
      if (!response.ok) throw new Error(await readGatewayError(response));
      toast.add({ title: token.current ? "Signed out" : "Token revoked", type: "success" });
      if (token.current) {
        // The token is already revoked, so leave even if the sign-out call fails.
        await fetch("/api/auth/logout", { method: "POST" }).catch(() => undefined);
        window.location.replace("/login");
      } else await reloadAfterSave(refresh);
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

  const sortedTokens = useMemo(() => {
    if (!tokens) return tokens;
    return [...tokens].sort((a, b) => {
      if (Boolean(a.current) !== Boolean(b.current)) return a.current ? -1 : 1;
      const aTime = Date.parse(a.lastUsedAt || a.createdAt) || 0;
      const bTime = Date.parse(b.lastUsedAt || b.createdAt) || 0;
      return bTime - aTime;
    });
  }, [tokens]);

  const term = search.trim().toLowerCase();
  const filteredTokens = useMemo(() => {
    if (!sortedTokens) return sortedTokens;
    if (!term) return sortedTokens;
    return sortedTokens.filter((token) =>
      [token.id, token.clientLabel, token.kind]
        .filter(Boolean)
        .join(" ")
        .toLowerCase()
        .includes(term),
    );
  }, [sortedTokens, term]);

  const revocableOthers = useMemo(
    () => (tokens ?? []).filter((token) => !token.current && (token.kind === "session" || token.kind === "cli")),
    [tokens],
  );

  const pageCount = Math.max(1, Math.ceil((filteredTokens?.length ?? 0) / pageSize));
  const safePage = Math.min(page, pageCount - 1);
  const visibleTokens = filteredTokens?.slice(safePage * pageSize, (safePage + 1) * pageSize);

  async function revokeOtherSessions() {
    if (!revocableOthers.length) return;
    setBusy("all-others");
    let revoked = 0;
    let failed = 0;
    try {
      for (const token of revocableOthers) {
        try {
          const response = await fetch(`/api/gateway/auth/tokens/${encodeURIComponent(token.id)}`, { method: "DELETE" });
          if (response.ok) revoked++;
          else failed++;
        } catch {
          failed++;
        }
      }
      setPage(0);
      if (failed === 0) {
        toast.add({ title: `Revoked ${revoked} ${revoked === 1 ? "session" : "sessions"}`, type: "success" });
      } else {
        toast.add({ title: `Revoked ${revoked}, failed ${failed}`, type: "warning" });
      }
      await reloadAfterSave(refresh);
    } finally {
      setBusy("");
    }
  }

  const retryLoad = () => {
    setTokens(undefined);
    void refresh().catch((cause: unknown) => {
      setTokens(null);
      toast.add({ title: "Could not load API tokens", description: cause instanceof Error ? cause.message : undefined, type: "error" });
    });
  };

  return <div className="flex min-w-0 flex-col gap-8">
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
    <section className="flex flex-col gap-4" aria-labelledby="connected-accounts-title">
      <Card>
        <CardHeader>
          <CardTitle id="connected-accounts-title">Connected accounts</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {externalIdentities === null ? <div className="flex flex-wrap items-center justify-between gap-4">
            <p className="text-sm text-muted-foreground">Could not load connected accounts.</p>
            <Button size="sm" variant="outline" onClick={() => window.location.reload()}>Reload</Button>
          </div> : <div className="flex flex-col gap-4">
            {externalIdentities.map((identity, index) => {
              const isGitHub = identity.provider.toLowerCase() === "github";
              const provider = isGitHub ? "GitHub" : identity.provider.charAt(0).toUpperCase() + identity.provider.slice(1);
              return <div key={`${identity.provider}:${identity.login ?? index}`} className="flex min-w-0 items-center justify-between gap-4">
                <div className="flex min-w-0 items-center gap-3">
                  {isGitHub ? <GithubMark className="size-5 shrink-0" aria-hidden="true" /> : <LinkSimple className="size-5 shrink-0" aria-hidden="true" />}
                  <div className="flex min-w-0 flex-col gap-0.5">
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
                  <p className="font-medium">GitHub</p>
                </div>
                <Button size="sm" variant="outline" disabled={linking} onClick={() => void linkGitHub()}>
                  {linking && <Spinner data-icon="inline-start" />}
                  {linking ? "Opening GitHub" : "Link account"}
                </Button>
              </div>
            </>}
          </div>}
        </CardContent>
      </Card>
    </section>

    <AlertDialog open={revokeOthersOpen} onOpenChange={(open) => { if (!open && !busy) setRevokeOthersOpen(false); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Revoke {revocableOthers.length} other {revocableOthers.length === 1 ? "session" : "sessions"}?</AlertDialogTitle>
            <AlertDialogDescription>Your current browser session will remain signed in.</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={!!busy}>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={!!busy} onClick={() => { setRevokeOthersOpen(false); void revokeOtherSessions(); }}>
              Revoke others
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    <section className="flex min-w-0 flex-col gap-4" aria-labelledby="tokens-table-title">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="tokens-table-title" className="text-sm font-medium">Active sessions and tokens{tokens ? <span className="ml-2 text-xs font-normal tabular-nums text-muted-foreground">{tokens.length}</span> : null}</h2>
        {revocableOthers.length > 0 && (
          <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => setRevokeOthersOpen(true)}>
            {busy === "all-others" && <Spinner data-icon="inline-start" />}
            {busy === "all-others" ? "Revoking" : `Revoke other sessions (${revocableOthers.length})`}
          </Button>
        )}
      </header>
      {tokens && tokens.length > 0 && (
        <InputGroup className="w-full sm:max-w-xs">
          <InputGroupAddon>
            <MagnifyingGlassIcon aria-hidden="true" />
          </InputGroupAddon>
          <InputGroupInput
            type="search"
            aria-label="Search sessions and tokens"
            placeholder="Search sessions and tokens"
            value={search}
            onChange={(event) => {
              setSearch(event.target.value);
              setPage(0);
            }}
          />
        </InputGroup>
      )}
      {tokens === undefined ? <TableSkeleton label="Loading tokens" /> : tokens === null ? <LoadError title="Could not load tokens and sessions" message="Check your connection or retry." onRetry={retryLoad} /> : visibleTokens && visibleTokens.length ? <>
        <div className="flex flex-col gap-3 md:hidden">
          {visibleTokens.map((token) => {
            const canRevoke = token.kind === "session" || token.kind === "cli";
            return (
              <div key={token.id} className="flex flex-col gap-2 rounded-lg border bg-card p-4">
                <div className="flex flex-wrap items-center gap-1.5">
                  <Badge variant="outline">{token.kind}</Badge>
                  {token.current && <Badge variant="secondary">Current</Badge>}
                  {token.clientLabel && <span className="truncate text-sm text-foreground">{token.clientLabel}</span>}
                </div>
                <span className="wrap-anywhere font-mono text-xs text-muted-foreground" title={token.id}>{token.id}</span>
                <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
                  <span title={new Date(token.createdAt).toLocaleString()}>Created {formatRelativeTime(token.createdAt)}</span>
                  <span title={token.lastUsedAt ? new Date(token.lastUsedAt).toLocaleString() : undefined}>Last used {token.lastUsedAt ? formatRelativeTime(token.lastUsedAt) : "Never"}</span>
                </div>
                {canRevoke ? (
                  <Button size="sm" variant="outline" className="w-full" disabled={busy !== ""} onClick={() => setTarget(token)}>
                    {busy === token.id && <Spinner data-icon="inline-start" />}
                    {busy === token.id ? "Revoking" : token.current ? "Sign out" : "Revoke"}
                  </Button>
                ) : (
                  <span className="text-xs text-muted-foreground">Revoke via CLI</span>
                )}
              </div>
            );
          })}
        </div>
        <div className="hidden min-w-0 overflow-x-auto rounded-lg border bg-card md:block">
          <Table className="table-fixed">
            <TableHeader>
              <TableRow>
                <TableHead className="w-full min-w-0">Credential</TableHead>
                <TableHead className="w-24 whitespace-nowrap">Created</TableHead>
                <TableHead className="hidden w-24 whitespace-nowrap lg:table-cell">Last used</TableHead>
                <TableHead className="hidden w-24 whitespace-nowrap xl:table-cell">Expires</TableHead>
                <TableHead className="w-16 text-right"><span className="sr-only">Actions</span></TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {visibleTokens.map((token) => {
                const canRevoke = token.kind === "session" || token.kind === "cli";
                const expires = token.absoluteExpiresAt || token.expiresAt;
                return (
                  <TableRow key={token.id}>
                    <TableCell className="min-w-0">
                      <div className="flex min-w-0 flex-col gap-1">
                        <span className="block truncate font-mono text-xs" title={token.id}>{token.id}</span>
                        <div className="flex flex-wrap items-center gap-1.5">
                          {token.clientLabel && <span className="text-sm text-muted-foreground">{token.clientLabel}</span>}
                          <Badge variant="outline">{token.kind}</Badge>
                          {token.current && <Badge variant="secondary">Current</Badge>}
                          {!canRevoke && <span className="text-xs text-muted-foreground" title="API tokens cannot be revoked from a browser session">Revoke via CLI</span>}
                        </div>
                      </div>
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground" title={new Date(token.createdAt).toLocaleString()}>{formatRelativeTime(token.createdAt)}</TableCell>
                    <TableCell className="hidden whitespace-nowrap text-muted-foreground lg:table-cell" title={token.lastUsedAt ? new Date(token.lastUsedAt).toLocaleString() : undefined}>{token.lastUsedAt ? formatRelativeTime(token.lastUsedAt) : "Never"}</TableCell>
                    <TableCell className="hidden whitespace-nowrap text-muted-foreground xl:table-cell" title={expires ? new Date(expires).toLocaleString() : undefined}>{expires ? formatRelativeTime(expires) : "-"}</TableCell>
                    <TableCell className="text-right">
                      {canRevoke ? (
                        <DropdownMenu>
                          <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={`Actions for ${token.id}`} disabled={busy !== ""} />}>
                            <DotsThreeIcon weight="bold" />
                          </DropdownMenuTrigger>
                          <DropdownMenuContent align="end">
                            <DropdownMenuGroup>
                              <DropdownMenuItem variant="destructive" onClick={() => setTarget(token)}>{token.current ? "Sign out" : "Revoke"}</DropdownMenuItem>
                            </DropdownMenuGroup>
                          </DropdownMenuContent>
                        </DropdownMenu>
                      ) : null}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
        {pageCount > 1 && (
          <div className="flex flex-wrap items-center justify-end gap-2">
            <span aria-live="polite" className="mr-2 text-sm text-muted-foreground">
              Page {safePage + 1} of {pageCount}
            </span>
            <Button variant="outline" size="sm" disabled={safePage === 0} onClick={() => setPage((p) => Math.max(0, p - 1))}>Previous</Button>
            <Button variant="outline" size="sm" disabled={safePage >= pageCount - 1} onClick={() => setPage((p) => Math.min(pageCount - 1, p + 1))}>Next</Button>
          </div>
        )}
      </> : <Empty className="border"><EmptyHeader><EmptyTitle>{term ? "No matching tokens or sessions" : "No active tokens or sessions"}</EmptyTitle></EmptyHeader></Empty>}
    </section>
  </div>;
}
