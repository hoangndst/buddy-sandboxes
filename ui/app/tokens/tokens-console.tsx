"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { toast } from "@/components/ui/toast";

type Token = { id: string; kind: string; createdAt: string; expiresAt?: string; absoluteExpiresAt?: string; lastUsedAt?: string; current?: boolean };

export function TokensConsole() {
  const [tokens, setTokens] = useState<Token[]>([]);
  const [busy, setBusy] = useState("");
  const router = useRouter();

  async function refresh() {
    const response = await fetch("/api/gateway/auth/tokens", { cache: "no-store" });
    if (!response.ok) throw new Error(`Could not load API tokens (${response.status})`);
    setTokens(await response.json() as Token[]);
  }

  useEffect(() => {
    let current = true;
    fetch("/api/gateway/auth/tokens", { cache: "no-store" }).then(async (response) => {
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

  return <Card><CardContent>{tokens.length ? <div className="overflow-x-auto"><Table className="min-w-[640px]"><TableHeader><TableRow><TableHead>Credential</TableHead><TableHead>Created</TableHead><TableHead>Last used</TableHead><TableHead>Expires</TableHead><TableHead className="text-right">Action</TableHead></TableRow></TableHeader><TableBody>{tokens.map((token) => {
    const canRevoke = token.kind === "session";
    return <TableRow key={token.id}><TableCell><span className="font-mono text-xs">{token.id}</span><span className="ml-2"><Badge variant="outline">{token.kind}</Badge></span>{token.current && <Badge className="ml-2" variant="secondary">Current</Badge>}</TableCell><TableCell>{new Date(token.createdAt).toLocaleDateString()}</TableCell><TableCell>{token.lastUsedAt ? new Date(token.lastUsedAt).toLocaleString() : "Never"}</TableCell><TableCell>{token.absoluteExpiresAt ? new Date(token.absoluteExpiresAt).toLocaleDateString() : token.expiresAt ? new Date(token.expiresAt).toLocaleDateString() : "-"}</TableCell><TableCell className="text-right">{canRevoke ? <Button size="sm" variant="outline" disabled={busy !== ""} onClick={() => void revoke(token)}>{busy === token.id ? "Revoking…" : token.current ? "Sign out" : "Revoke"}</Button> : <span className="text-xs text-muted-foreground" title="API tokens cannot be revoked from a browser session">Revoke via CLI</span>}</TableCell></TableRow>;
  })}</TableBody></Table></div> : <Empty><EmptyHeader><EmptyTitle>No active API tokens</EmptyTitle><EmptyDescription>There are no active tokens to manage.</EmptyDescription></EmptyHeader></Empty>}{tokens.some((token) => token.kind !== "session") && <p className="mt-4 text-xs text-muted-foreground">Browser sessions can only revoke session credentials. Use the CLI with an API token to revoke API credentials.</p>}</CardContent></Card>;
}
