import { LoadingHeader } from "@/app/console-loading";
import { Skeleton } from "@/components/ui/skeleton";

export default function ThreadsLoading() {
  return (
    <div className="relative flex h-[calc(100svh-1rem)] min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background md:peer-data-[variant=inset]:m-2 md:peer-data-[variant=inset]:ml-0 md:peer-data-[variant=inset]:shadow-sm md:peer-data-[variant=inset]:peer-data-[state=collapsed]:ml-2">
      <LoadingHeader />
      <div
        role="status"
        aria-label="Loading threads"
        className="flex min-h-0 flex-1 flex-col overflow-hidden px-4 py-3 md:flex-row lg:px-6"
      >
        <aside className="flex shrink-0 flex-col gap-2 border-b p-3 md:w-64 md:border-r md:border-b-0">
          <div className="flex items-center justify-between px-1">
            <Skeleton className="h-4 w-16" />
            <Skeleton className="size-6" />
          </div>
          <div className="flex gap-2 overflow-hidden md:flex-col">
            {[0, 1, 2, 3].map((item) => (
              <div key={item} className="flex shrink-0 items-center gap-2.5 p-2">
                <Skeleton className="size-7 shrink-0 rounded-full" />
                <div className="hidden min-w-0 flex-1 gap-1 md:grid">
                  <Skeleton className="h-3.5 w-28" />
                  <Skeleton className="h-3 w-16" />
                </div>
              </div>
            ))}
          </div>
        </aside>
        <section className="flex min-w-0 flex-1 flex-col gap-4 p-4 lg:p-6">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="grid gap-1.5">
              <Skeleton className="h-6 w-40" />
              <Skeleton className="h-3.5 w-28" />
            </div>
            <Skeleton className="h-8 w-28" />
          </div>
          <div className="flex items-center gap-2">
            <Skeleton className="h-8 flex-1" />
            <Skeleton className="h-8 w-44" />
          </div>
          <div className="divide-y border-y">
            {[0, 1, 2, 3, 4].map((row) => (
              <div key={row} className="flex items-center gap-3 py-3">
                <Skeleton className="size-8 shrink-0 rounded-full" />
                <div className="grid min-w-0 flex-1 gap-1.5">
                  <Skeleton className="h-4 w-56 max-w-full" />
                  <Skeleton className="h-3 w-36 max-w-full" />
                </div>
                <Skeleton className="h-5 w-16 shrink-0" />
              </div>
            ))}
          </div>
        </section>
      </div>
    </div>
  );
}
