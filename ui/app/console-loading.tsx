import { Suspense } from "react";
import { RouteBreadcrumb } from "@/components/route-breadcrumb";
import { SettingsSkeleton, TableSkeleton, TextSkeleton } from "@/components/loading-content";
import { Separator } from "@/components/ui/separator";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { Skeleton } from "@/components/ui/skeleton";
import { Card, CardContent } from "@/components/ui/card";
import { cn } from "@/lib/utils";

type View = "overview" | "list" | "detail" | "form" | "settings" | "terminal" | "execution" | "tokens" | "threads";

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
              <Skeleton className="h-4 w-24" /><Skeleton className="h-(--control-height) w-full" />
            </div>
          ))}
          <Skeleton className="h-28 rounded-lg sm:col-span-2" />
        </div>
      );
    case "threads":
      return (
        <div aria-hidden="true" className="flex min-h-0 flex-1 flex-col md:flex-row">
          <div className="flex shrink-0 flex-col border-b md:w-14 md:border-r md:border-b-0 lg:w-56">
            <div className="hidden h-12 shrink-0 items-center justify-center px-3 md:flex lg:justify-between">
              <Skeleton className="hidden h-3.5 w-12 lg:block" />
              <Skeleton className="size-5 lg:w-12" />
            </div>
            <div className="flex gap-1 overflow-hidden p-2 md:flex-col md:gap-0.5">
              {[0, 1, 2, 3].map((index) => (
                <div key={index} className="flex h-9 shrink-0 items-center gap-2 px-2.5 md:h-8 md:justify-center md:px-0 lg:justify-start lg:px-2.5">
                  <Skeleton className="size-5 shrink-0" />
                  <Skeleton className="h-4 w-24 md:hidden lg:block" />
                </div>
              ))}
            </div>
          </div>
          <div className="flex min-w-0 flex-1 flex-col">
            <div className="shrink-0 border-b">
              <div className="flex min-h-12 flex-col gap-2 px-4 pt-3 pb-1 sm:flex-row sm:items-center sm:justify-between sm:gap-3 sm:py-2 lg:h-14 lg:py-0">
                <div className="flex min-w-0 items-center gap-2.5">
                  <Skeleton className="size-5 shrink-0" />
                  <div className="grid min-w-0 gap-1">
                    <Skeleton className="h-4 w-32 max-w-full" />
                    <Skeleton className="h-3.5 w-56 max-w-full" />
                  </div>
                </div>
                <div className="flex shrink-0 gap-2 *:flex-1 sm:*:flex-none">
                  <Skeleton className="h-7 w-24" />
                  <Skeleton className="h-7 w-24" />
                </div>
              </div>
              <div className="flex flex-col gap-2 px-4 py-2.5 sm:flex-row sm:items-center">
                <Skeleton className="h-(--control-height) w-full sm:max-w-xs sm:flex-1" />
                <Skeleton className="h-(--control-height) w-full shrink-0 sm:w-44" />
              </div>
            </div>
            <div className="divide-y">
              {[0, 1, 2, 3, 4].map((index) => (
                <div key={index} className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-4">
                  <div className="grid min-w-0 flex-1 gap-1.5 py-0.5">
                    <Skeleton className="h-4 w-56 max-w-full" />
                    <Skeleton className="h-3 w-36 max-w-full" />
                  </div>
                  <div className="flex shrink-0 items-center justify-between gap-2.5 sm:justify-end">
                    <Skeleton className="h-4 w-20" />
                    <Skeleton className="h-3.5 w-12" />
                  </div>
                </div>
              ))}
            </div>
          </div>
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
            <div className="mb-8 grid gap-4 lg:grid-cols-[minmax(0,1fr)_20rem]">
              <Card><CardContent className="grid gap-6">
                <div className="grid grid-cols-2 gap-6">{[0, 1].map((index) => <div key={index} className="grid gap-2"><Skeleton className="h-4 w-24" /><Skeleton className="h-(--control-height) w-20" /></div>)}</div>
                <Skeleton className="h-60 rounded-lg w-full" />
              </CardContent></Card>
              <Card className="gap-0 py-0">
                <div className="h-40 border-b bg-secondary/60" />
                <CardContent className="grid gap-5 py-4">{[0, 1, 2, 3, 4].map((index) => <Skeleton key={index} className="h-4 w-full" />)}</CardContent>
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
      <div className="flex h-12 min-w-0 shrink-0 items-center justify-between gap-2 border-b px-4">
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
        <Skeleton className="h-(--control-height) w-(--control-height) shrink-0 sm:w-32" />
      </div>
    </>
  );
}

export function ConsoleLoading({ view, label }: { view: View; label: string }) {
  const fullWidth = view === "terminal" || view === "execution" || view === "threads";
  return (
    <div
      className={cn(
        "relative flex min-w-0 flex-1 flex-col bg-background md:peer-data-[variant=inset]:m-2 md:peer-data-[variant=inset]:ml-0 md:peer-data-[variant=inset]:rounded-xl md:peer-data-[variant=inset]:shadow-sm md:peer-data-[variant=inset]:peer-data-[state=collapsed]:ml-2",
        fullWidth ? "h-svh min-h-0 overflow-hidden md:h-[calc(100svh-1rem)]" : "min-h-svh md:min-h-[calc(100svh-1rem)]",
      )}
    >
      <LoadingHeader />
      {view === "threads" ? <div role="status" aria-label={label} className="flex min-h-0 flex-1 flex-col overflow-hidden"><Content view={view} /></div> : (
      <div
        className={cn(
          "flex w-full min-w-0 flex-1 flex-col",
          fullWidth
            ? "min-h-0 overflow-hidden px-4 py-3 lg:px-6"
            : "mx-auto max-w-[1680px] px-4 py-6 lg:px-8 lg:py-8 2xl:px-10",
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
            <div className="mb-6 flex items-center justify-between gap-4">
              <div className="grid gap-2">
                <Skeleton className="h-(--control-height) w-48 max-w-full" />
                {view !== "settings" && view !== "terminal" && view !== "list" && view !== "overview" && (
                  <Skeleton className="h-4 w-64 max-w-full" />
                )}
              </div>
              {(view === "list" || view === "overview") && (
                <Skeleton className="h-(--control-height) w-32 shrink-0" />
              )}
            </div>
            <Content view={view} />
          </div>
        </div>
      </div>
      )}
    </div>
  );
}
