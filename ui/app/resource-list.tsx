import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { gatewayGet } from "@/lib/gateway";
import { Card, CardContent } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";

type Row = Record<string, unknown>;

function labelFor(key: string) {
  return key.replace(/([a-z0-9])([A-Z])/g, "$1 $2").replace(/^./, (letter) => letter.toUpperCase());
}

export async function ResourceList({ title, description, endpoint, rowsKey = "items" }: { title: string; description: string; endpoint: string; rowsKey?: string }) {
  await connection();
  let data: Record<string, unknown> | null;
  try {
    data = await gatewayGet<Record<string, unknown>>(endpoint);
  } catch {
    data = { __error: true };
  }
  if (!data) redirect("/login");
  const failed = data.__error === true;
  const rows = failed ? [] : (data[rowsKey] ?? []) as Row[];
  const columns = rows.length ? Object.keys(rows[0]).filter((key) => !["rawBody", "ciphertext", "tokenHash", "passwordHash"].includes(key)).slice(0, 5) : [];
  return (
    <ConsoleLayout>
      <div className="mx-auto w-full max-w-7xl">
        <header className="mb-8">
          <h1 className="text-3xl font-medium tracking-tight">{title}</h1>
          <p className="mt-3 max-w-prose text-sm text-muted-foreground">{description}</p>
        </header>
        <div className="mb-3 flex items-baseline justify-between gap-4">
          <h2 className="text-base font-medium">{failed ? "Could not load records" : "Records"}</h2>
          {!failed && <p className="text-sm text-muted-foreground">{String(data.total ?? rows.length)} total</p>}
        </div>
        {failed ? (
          <Card role="status"><CardContent><Empty><EmptyHeader><EmptyTitle>Data is temporarily unavailable</EmptyTitle><EmptyDescription>Buddy API did not return this resource. Try again in a moment.</EmptyDescription></EmptyHeader></Empty></CardContent></Card>
        ) : rows.length ? (
          <Card className="overflow-x-auto"><CardContent className="p-0"><Table className="min-w-[620px]"><TableHeader><TableRow>{columns.map((key) => <TableHead key={key}>{labelFor(key)}</TableHead>)}</TableRow></TableHeader><TableBody>{rows.map((row, index) => <TableRow key={String(row.id ?? row.name ?? row.service ?? index)}>{columns.map((key) => <TableCell key={key} className="max-w-80 truncate">{typeof row[key] === "object" && row[key] !== null ? <code className="font-mono text-xs">{JSON.stringify(row[key])}</code> : String(row[key] ?? "—")}</TableCell>)}</TableRow>)}</TableBody></Table></CardContent></Card>
        ) : (
          <Card><CardContent><Empty><EmptyHeader><EmptyTitle>Nothing to show yet</EmptyTitle><EmptyDescription>{endpoint === "credentials" ? "Provider credentials are write-only. Add them through the API or a connected workflow." : `There are no ${title.toLowerCase()} available for this account.`}</EmptyDescription></EmptyHeader></Empty></CardContent></Card>
        )}
        <p className="mt-4 text-xs text-muted-foreground">Source: <code className="font-mono">/api/v1/{endpoint}</code></p>
      </div>
    </ConsoleLayout>
  );
}
