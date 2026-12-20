import { LoadingHeader } from "@/app/console-loading";
import { Skeleton } from "@/components/ui/skeleton";

export default function ThreadDetailLoading() {
  return (
    <div className="relative flex h-[calc(100svh-1rem)] min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background md:peer-data-[variant=inset]:m-2 md:peer-data-[variant=inset]:ml-0 md:peer-data-[variant=inset]:shadow-sm md:peer-data-[variant=inset]:peer-data-[state=collapsed]:ml-2">
      <LoadingHeader />
      <div
        role="status"
        aria-label="Loading thread"
        className="mx-auto flex min-h-0 w-full max-w-4xl flex-1 flex-col gap-6 px-4 py-4"
      >
        <div className="flex items-center justify-between gap-3 border-b pb-3">
          <div className="flex items-center gap-3">
            <Skeleton className="size-8 shrink-0 rounded-full" />
            <Skeleton className="h-5 w-44" />
            <Skeleton className="h-5 w-20" />
          </div>
          <Skeleton className="h-8 w-20" />
        </div>
        <div className="flex flex-1 flex-col gap-6">
          <div className="flex justify-end">
            <Skeleton className="h-10 w-64 max-w-[75%]" />
          </div>
          <div className="grid gap-2">
            <Skeleton className="h-4 w-3/4" />
            <Skeleton className="h-4 w-2/3" />
            <Skeleton className="h-4 w-1/2" />
          </div>
          <div className="flex justify-end">
            <Skeleton className="h-10 w-48 max-w-[75%]" />
          </div>
          <div className="grid gap-2">
            <Skeleton className="h-4 w-5/6" />
            <Skeleton className="h-4 w-1/2" />
          </div>
        </div>
        <Skeleton className="h-20 w-full" />
      </div>
    </div>
  );
}
