"use client";

import { useState, type ReactNode } from "react";
import { usePathname, useSearchParams } from "next/navigation";
import { CaretRight, Info } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle, SheetTrigger } from "@/components/ui/sheet";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { cn } from "cn";

type Detail = { label: string; value: ReactNode; wide?: boolean };
type ExecutionTab = "activity" | "response" | "logs" | "verification";

export function ExecutionWorkspace({
  details,
  defaultTab,
  hasVerificationOutput,
  activity,
  response,
  logs,
  verification,
}: {
  details: Detail[];
  defaultTab: ExecutionTab;
  hasVerificationOutput: boolean;
  activity: ReactNode;
  response: ReactNode;
  logs: ReactNode;
  verification?: ReactNode;
}) {
  const [detailsOpen, setDetailsOpen] = useState(true);
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const availableTabs: ExecutionTab[] = hasVerificationOutput
    ? ["activity", "response", "logs", "verification"]
    : ["activity", "response", "logs"];
  const selectedTab = availableTabs.find((tab) => tab === searchParams.get("tab")) ?? defaultTab;

  function changeTab(value: string) {
    if (!availableTabs.includes(value as ExecutionTab)) return;
    const params = new URLSearchParams(searchParams.toString());
    if (value === defaultTab) params.delete("tab");
    else params.set("tab", value);
    const query = params.toString();
    window.history.pushState(null, "", query ? `${pathname}?${query}` : pathname);
  }

  return (
    <Collapsible
      open={detailsOpen}
      onOpenChange={setDetailsOpen}
      className={cn(
        "grid min-h-0 min-w-0 flex-1 grid-cols-1 grid-rows-[auto_minmax(18rem,1fr)] gap-x-4 gap-y-2 overflow-y-auto lg:grid-rows-[auto_minmax(0,1fr)] lg:overflow-hidden",
        detailsOpen ? "lg:grid-cols-[minmax(0,1fr)_18rem]" : "lg:grid-cols-1",
      )}
    >
      <Tabs value={selectedTab} onValueChange={changeTab} className="contents">
        <div className="col-span-full flex min-w-0 items-center justify-between gap-2">
          <TabsList className="min-w-0 max-w-full shrink overflow-x-auto">
            <TabsTrigger value="activity">Activity</TabsTrigger>
            <TabsTrigger value="response">Response</TabsTrigger>
            <TabsTrigger value="logs">Logs</TabsTrigger>
            {hasVerificationOutput && <TabsTrigger value="verification">Verification</TabsTrigger>}
          </TabsList>
          <div className="shrink-0">
            <Sheet>
              <SheetTrigger render={<Button type="button" variant="outline" size="sm" className="lg:hidden" />}>
                <Info data-icon="inline-start" aria-hidden="true" />
                Details
              </SheetTrigger>
              <SheetContent className="w-[min(24rem,calc(100vw-1rem))] max-w-none overflow-y-auto p-0 sm:max-w-none">
                <SheetHeader className="border-b">
                  <SheetTitle>Execution details</SheetTitle>
                  <SheetDescription>Run metadata and result.</SheetDescription>
                </SheetHeader>
                <div className="p-4">
                  <ExecutionDetailTable details={details} />
                </div>
              </SheetContent>
            </Sheet>
            {!detailsOpen && (
              <CollapsibleTrigger render={<Button type="button" variant="outline" size="sm" className="hidden lg:inline-flex" />}>
                <Info data-icon="inline-start" aria-hidden="true" />
                Details
              </CollapsibleTrigger>
            )}
          </div>
        </div>
        <TabsContent value="activity" className="col-start-1 row-start-2 flex min-h-0 min-w-0 flex-col">
          <Card className="flex min-h-[18rem] min-w-0 flex-1 flex-col">
            <CardContent className="min-h-0 min-w-0 flex-1 overflow-auto p-4">
              {activity}
            </CardContent>
          </Card>
        </TabsContent>
        <TabsContent value="response" className="col-start-1 row-start-2 flex min-h-0 min-w-0 flex-col">{response}</TabsContent>
        <TabsContent value="logs" className="col-start-1 row-start-2 flex min-h-0 min-w-0 flex-col">{logs}</TabsContent>
        {hasVerificationOutput && (
          <TabsContent value="verification" className="col-start-1 row-start-2 flex min-h-0 min-w-0 flex-col">{verification}</TabsContent>
        )}
      </Tabs>
      {detailsOpen && (
        <CollapsibleContent className="hidden min-h-0 min-w-0 overflow-hidden lg:col-start-2 lg:row-start-2 lg:block">
          <aside className="h-full min-w-0">
            <Card className="flex h-full min-h-0 min-w-0 flex-col">
              <CardHeader className="flex flex-row items-start justify-between gap-2">
                <div className="min-w-0"><CardTitle>Execution details</CardTitle></div>
                <CollapsibleTrigger render={<Button type="button" variant="ghost" size="icon-sm" aria-label="Collapse execution details" />}>
                  <CaretRight aria-hidden="true" />
                </CollapsibleTrigger>
              </CardHeader>
              <div className="min-h-0 flex-1 overflow-y-auto">
                <CardContent><ExecutionDetailTable details={details} /></CardContent>
              </div>
            </Card>
          </aside>
        </CollapsibleContent>
      )}
    </Collapsible>
  );
}

function ExecutionDetailTable({ details }: { details: Detail[] }) {
  return (
    <Table className="table-fixed">
      <TableBody>
        {details.map(({ label, value, wide }) => (
          <TableRow key={label}>
            <TableCell className={cn("w-1/2 pl-0 text-muted-foreground", wide && "align-top")}>{label}</TableCell>
            <TableCell className="w-1/2 min-w-0 whitespace-normal break-words pr-0 text-right [overflow-wrap:anywhere]">{value}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}
