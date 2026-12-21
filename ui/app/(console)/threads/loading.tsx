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
        <aside className="flex shrink-0 flex-col border-b md:w-56 md:border-r md:border-b-0">
          <div className="flex items-center justify-between px-3 py-2.5 md:border-b">
            <Skeleton className="h-3.5 w-14" />
            <Skeleton className="size-6" />
          </div>
          <div className="flex gap-1 overflow-hidden px-2 pb-2 md:flex-col md:gap-0.5 md:p-2">
            {[0, 1, 2, 3].map((item) => (
              <div key={item} className="flex shrink-0 items-center gap-2.5 px-2 py-1.5">
                <Skeleton className="size-5 shrink-0 rounded-full" />
                <Skeleton className="hidden h-4 w-24 md:block" />
              </div>
            ))}
          </div>
        </aside>
        <section className="flex min-w-0 flex-1 flex-col">
          <header className="flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3">
            <div className="flex items-center gap-2.5">
              <Skeleton className="size-5 shrink-0 rounded-full" />
              <div className="grid gap-1">
                <Skeleton className="h-4 w-32" />
                <Skeleton className="h-3 w-24" />
              </div>
            </div>
            <Skeleton className="h-8 w-28" />
          </header>
          <div className="flex items-center gap-2 border-b px-4 py-2.5">
            <Skeleton className="h-8 flex-1 sm:max-w-xs" />
            <Skeleton className="h-8 w-44" />
          </div>
          <div className="divide-y">
            {[0, 1, 2, 3, 4].map((row) => (
              <div key={row} className="flex items-center justify-between gap-4 px-4 py-3">
                <div className="grid min-w-0 flex-1 gap-1.5">
                  <Skeleton className="h-4 w-52 max-w-full" />
                  <Skeleton className="h-3 w-32 max-w-full" />
                </div>
                <div className="flex shrink-0 items-center gap-3">
                  <Skeleton className="h-5 w-16" />
                  <Skeleton className="h-3.5 w-8" />
                </div>
              </div>
            ))}
          </div>
        </section>
      </div>
    </div>
  );
}
