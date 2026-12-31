import { LoadingHeader } from "@/app/console-loading";
import { Skeleton } from "@/components/ui/skeleton";

export default function ThreadDetailLoading() {
  return (
    <div className="relative flex h-svh md:h-[calc(100svh-1rem)] min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background md:peer-data-[variant=inset]:m-2 md:peer-data-[variant=inset]:ml-0 md:peer-data-[variant=inset]:rounded-xl md:peer-data-[variant=inset]:shadow-sm md:peer-data-[variant=inset]:peer-data-[state=collapsed]:ml-2">
      <LoadingHeader />
      <div
        role="status"
        aria-label="Loading thread"
        className="flex min-h-0 w-full flex-1 flex-col px-4 py-4 lg:px-6"
      >
        <div className="mx-auto w-full max-w-3xl px-1 sm:px-0 lg:max-w-4xl flex shrink-0 items-center justify-between gap-3 border-b pb-3">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <Skeleton className="size-5 shrink-0" />
            <Skeleton className="h-5 w-44 min-w-0" />
            <Skeleton className="hidden h-4 w-20 shrink-0 sm:block" />
          </div>
          <div className="flex shrink-0 gap-2">
            <Skeleton className="h-7 w-8 sm:w-16" />
            <Skeleton className="h-7 w-8 sm:w-20" />
          </div>
        </div>
        <div className="mx-auto w-full max-w-3xl px-1 sm:px-0 lg:max-w-4xl flex min-h-0 flex-1 flex-col gap-5 overflow-hidden py-3">
          {[0, 1].map((turn) => (
            <div key={turn} className="flex flex-col gap-3">
              <Skeleton className="mb-9 h-10 w-64 max-w-[75%] self-end" />
              <Skeleton className="h-4 w-32" />
              <div className="grid gap-2">
                <Skeleton className="h-4 w-3/4" />
                <Skeleton className="h-4 w-2/3" />
              </div>
            </div>
          ))}
        </div>
        <div className="mx-auto w-full max-w-3xl px-1 sm:px-0 lg:max-w-4xl shrink-0 p-1 pt-3">
          <Skeleton className="h-26 rounded-lg w-full" />
        </div>
      </div>
    </div>
  );
}
