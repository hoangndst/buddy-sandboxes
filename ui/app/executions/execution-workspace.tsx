"use client";

import { useState, type ReactNode } from "react";
import { CaretLeft, CaretRight } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { cn } from "cn";

type Detail = { label: string; value: string; wide?: boolean };

export function ExecutionWorkspace({ details, children }: { details: Detail[]; children: ReactNode }) {
  const [detailsOpen, setDetailsOpen] = useState(true);

  return (
    <div className={cn("grid min-h-0 min-w-0 flex-1 grid-cols-1 gap-4 overflow-y-auto lg:grid-rows-1 lg:overflow-hidden", detailsOpen ? "grid-rows-[minmax(20rem,1fr)_auto] lg:grid-cols-[minmax(0,1fr)_18rem]" : "grid-rows-[minmax(20rem,1fr)_auto] lg:grid-cols-[minmax(0,1fr)_2.75rem]")}>
      <div className="flex min-h-0 min-w-0 flex-col gap-4">{children}</div>
      <Collapsible open={detailsOpen} onOpenChange={setDetailsOpen} className="min-w-0">
        <Card className="h-full min-w-0">
          <CardHeader className={cn("flex flex-row items-start justify-between gap-2", !detailsOpen && "justify-center px-1")}>
            {detailsOpen && <div className="min-w-0"><CardTitle>Execution details</CardTitle><CardDescription>Run metadata and result.</CardDescription></div>}
            <CollapsibleTrigger render={<Button type="button" variant="ghost" size="icon-sm" aria-label={detailsOpen ? "Collapse execution details" : "Expand execution details"}/> }>
              {detailsOpen ? <CaretRight aria-hidden="true"/> : <CaretLeft aria-hidden="true"/>}
            </CollapsibleTrigger>
          </CardHeader>
          <CollapsibleContent className="min-h-0 flex-1 overflow-y-auto">
            <CardContent>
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
            </CardContent>
          </CollapsibleContent>
        </Card>
      </Collapsible>
    </div>
  );
}
