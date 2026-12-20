import { SettingsSkeleton, TableSkeleton, TextSkeleton } from "@/components/loading-content";
import { Skeleton } from "@/components/ui/skeleton";
import { Card, CardContent } from "@/components/ui/card";
import { cn } from "@/lib/utils";

type View = "overview" | "list" | "detail" | "form" | "settings" | "terminal" | "execution" | "tokens";

function Content({ view }: { view: View }) {
  switch (view) {
    case "settings":
      return <SettingsSkeleton />;
    case "tokens":
      return (
        <div className="grid gap-8">
          <Card><CardContent className="flex items-center gap-3">
            <Skeleton className="size-8" />
            <Skeleton className="h-4 w-32" />
            <Skeleton className="ml-auto h-5 w-20" />
          </CardContent></Card>
          <Card><CardContent><TableSkeleton label="Loading tokens" /></CardContent></Card>
        </div>
      );
    case "form":
      return (
        <div className="grid gap-6 sm:grid-cols-2">
          {[0, 1, 2, 3].map((field) => (
            <div key={field} className="grid gap-2">
              <Skeleton className="h-4 w-24" /><Skeleton className="h-8 w-full" />
            </div>
          ))}
          <Skeleton className="h-28 sm:col-span-2" />
        </div>
      );
    case "terminal":
      return <TextSkeleton label="Loading terminal" />;
    case "detail":
    case "execution":
      return (
        <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_18rem]">
          <Card><CardContent><TextSkeleton label="Loading content" /></CardContent></Card>
          <Card><CardContent><TableSkeleton label="Loading details" rows={6} /></CardContent></Card>
        </div>
      );
    default:
      return (
        <>
          {view === "overview" && (
            <div className="mb-8 grid gap-4 sm:grid-cols-3">
              {[0, 1, 2].map((index) => (
                <Card key={index}><CardContent className="grid gap-3">
                  <Skeleton className="h-4 w-24" /><Skeleton className="h-8 w-12" /><Skeleton className="h-3 w-2/3" />
                </CardContent></Card>
              ))}
            </div>
          )}
          <Card><CardContent><TableSkeleton label="Loading rows" /></CardContent></Card>
        </>
      );
  }
}

export function ConsoleLoading({ view, label }: { view: View; label: string }) {
  const fullWidth = view === "terminal" || view === "execution";
  return (
    <div
      className={cn(
        "flex w-full min-w-0 flex-1 flex-col",
        fullWidth
          ? "min-h-0 overflow-hidden px-4 py-3 lg:px-6"
          : "mx-auto max-w-[1680px] px-4 py-6 lg:px-8 2xl:px-10",
      )}
    >
      <div
        role="status"
        aria-label={label}
        className={cn("mx-auto w-full", {
          "max-w-3xl": view === "settings" || view === "form",
          "max-w-5xl": view === "tokens",
        })}
      >
        <div aria-hidden="true">
          <div className="mb-6 grid gap-3">
            <Skeleton className="h-9 w-52 max-w-full" />
            {view !== "settings" && view !== "terminal" && (
              <Skeleton className="h-4 w-2/3 max-w-md" />
            )}
          </div>
          <Content view={view} />
        </div>
      </div>
    </div>
  );
}
