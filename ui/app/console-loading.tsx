import { Suspense } from "react";
import { RouteBreadcrumb } from "@/components/route-breadcrumb";
import { SettingsSkeleton, TableSkeleton, TextSkeleton } from "@/components/loading-content";
import { Separator } from "@/components/ui/separator";
import { SidebarTrigger } from "@/components/ui/sidebar";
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
        <div className="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_18rem]">
          <Card><CardContent><TextSkeleton label="Loading content" /></CardContent></Card>
          <Card><CardContent><TableSkeleton label="Loading details" rows={6} /></CardContent></Card>
        </div>
      );
    default:
      return (
        <>
          {view === "overview" && (
            <div className="mb-6 grid items-stretch gap-4 lg:grid-cols-[minmax(0,1fr)_19rem]">
              <Card><CardContent className="grid gap-4">
                <div className="grid grid-cols-2 gap-6">{[0, 1].map((index) => <div key={index} className="grid gap-2"><Skeleton className="h-4 w-24" /><Skeleton className="h-8 w-20" /></div>)}</div>
                <Skeleton className="h-56 w-full" />
              </CardContent></Card>
              <Card className="gap-0 overflow-hidden py-0">
                <div className="ink-panel h-36" />
                <CardContent className="grid gap-4 py-4">{[0, 1, 2, 3, 4].map((index) => <Skeleton key={index} className="h-4 w-full" />)}</CardContent>
              </Card>
            </div>
          )}
          <Card><CardContent><TableSkeleton label="Loading rows" /></CardContent></Card>
        </>
      );
  }
}

export function LoadingHeader() {
  return (
    <>
      <div className="flex h-12 min-w-0 shrink-0 items-center justify-between gap-3 border-b px-4">
        <div className="flex min-w-0 items-center gap-3 overflow-x-auto no-scrollbar">
          <SidebarTrigger className="-ml-1 shrink-0" />
          <Separator
            orientation="vertical"
            className="data-vertical:h-4 data-vertical:self-auto"
          />
          <Suspense fallback={<Skeleton className="h-4 w-24" />}>
            <RouteBreadcrumb />
          </Suspense>
        </div>
        <div className="flex shrink-0 gap-2"><Skeleton className="size-8 sm:w-56" /><Skeleton className="size-8" /></div>
      </div>
    </>
  );
}

export function ConsoleLoading({ view, label }: { view: View; label: string }) {
  const fullWidth = view === "terminal" || view === "execution";
  return (
    <div
      className={cn(
        "relative flex min-w-0 flex-1 flex-col bg-background",
        fullWidth ? "h-svh min-h-0 overflow-hidden" : "min-h-svh",
      )}
    >
      <LoadingHeader />
      <div
        className={cn(
          "flex w-full min-w-0 flex-1 flex-col",
          fullWidth
            ? "min-h-0 overflow-hidden px-4 py-4 lg:px-6"
            : "mx-auto max-w-[1680px] px-4 py-6 lg:px-6",
        )}
      >
        <div
          role="status"
          aria-label={label}
          className={cn("mx-auto w-full", {
            "max-w-7xl": view === "overview" || view === "list" || view === "detail",
            "max-w-3xl": view === "settings",
            "max-w-6xl": view === "form",
            "max-w-5xl": view === "tokens",
          })}
        >
          <div aria-hidden="true">
            <div className="mb-8 flex items-end justify-between gap-4">
              <div className="grid gap-2">
                <Skeleton className="h-7 w-40 max-w-full" />
                {view !== "settings" && view !== "terminal" && view !== "list" && (
                  <Skeleton className="h-4 w-64 max-w-full" />
                )}
              </div>
              {(view === "list" || view === "overview") && (
                <Skeleton className="h-8 w-32 shrink-0" />
              )}
            </div>
            <Content view={view} />
          </div>
        </div>
      </div>
    </div>
  );
}
