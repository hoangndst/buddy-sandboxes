import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";

export function TableSkeleton({ label, rows = 4 }: { label: string; rows?: number }) {
  return (
    <div role="status" aria-label={label}>
      <Table aria-hidden="true" className="table-fixed">
        <TableBody>
          {Array.from({ length: rows }, (_, index) => (
            <TableRow key={index}>
              <TableCell className="w-2/5 py-4">
                <Skeleton className={index % 2 ? "h-4 w-2/3" : "h-4 w-4/5"} />
              </TableCell>
              <TableCell><Skeleton className="h-3 w-3/4" /></TableCell>
              <TableCell className="hidden sm:table-cell"><Skeleton className="h-3 w-1/2" /></TableCell>
              <TableCell><Skeleton className="ml-auto h-5 w-16 max-w-full" /></TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

export function TextSkeleton({ label }: { label: string }) {
  return (
    <div role="status" aria-label={label} className="grid gap-3 p-4">
      <Skeleton className="h-3 w-3/4" />
      <Skeleton className="h-3 w-1/2" />
      <Skeleton className="h-3 w-5/6" />
      <Skeleton className="h-3 w-2/3" />
    </div>
  );
}

export function ControlSkeleton({ label, id }: { label: string; id?: string }) {
  return (
    <div role="status" aria-label={label}>
      {id ? <input id={id} disabled readOnly tabIndex={-1} aria-hidden="true" className="sr-only" /> : null}
      <Skeleton className="h-(--control-height) w-full" />
    </div>
  );
}

export function SettingsSkeleton() {
  return (
    <div className="grid gap-5">
      <Card><CardContent className="grid gap-4">
        <Skeleton className="h-4 w-28" />
        <div className="flex gap-3"><Skeleton className="h-(--control-height) flex-1" /><Skeleton className="h-(--control-height) w-20" /></div>
        <Skeleton className="h-3 w-1/2" />
      </CardContent></Card>
      <Card><CardContent><TableSkeleton label="Loading settings" rows={3} /></CardContent></Card>
    </div>
  );
}
