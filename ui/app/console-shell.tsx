import { ConsoleCommandMenu } from "@/components/console-command-menu";
import { RouteBreadcrumb } from "@/components/route-breadcrumb";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { SidebarInset, SidebarTrigger } from "@/components/ui/sidebar";

export function ConsoleShell({ children, breadcrumb, fullWidth = false, flush = false, mainId = true }: {
  children: React.ReactNode;
  breadcrumb?: React.ReactNode;
  fullWidth?: boolean;
  // Lets panes run to the edges of a full-width page.
  flush?: boolean;
  mainId?: boolean;
}) {
  return (
    <SidebarInset className={fullWidth ? "flex h-svh min-h-0 min-w-0 flex-col overflow-hidden md:h-[calc(100svh-1rem)]" : "flex min-h-svh min-w-0 flex-col md:min-h-[calc(100svh-1rem)]"}>
      {mainId && <Button nativeButton={false} variant="outline" size="sm" render={<a href="#main-content" />} className="sr-only focus:not-sr-only focus:fixed focus:top-4 focus:left-4 focus:z-50">Skip to content</Button>}
      <header className="sticky top-0 z-30 flex h-12 min-w-0 shrink-0 items-center justify-between gap-2 border-b bg-background/90 px-4 backdrop-blur-md md:rounded-t-xl">
        <div className="flex min-w-0 items-center gap-3 overflow-x-auto no-scrollbar">
          <SidebarTrigger className="-ml-1 shrink-0" />
          <Separator orientation="vertical" className="data-vertical:h-4 data-vertical:self-auto" />
          {breadcrumb ?? <RouteBreadcrumb />}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <ConsoleCommandMenu />
        </div>
      </header>
      <div id={mainId ? "main-content" : undefined} tabIndex={mainId ? -1 : undefined} data-console-content className={fullWidth ? `flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden outline-none ${flush ? "" : "px-4 py-3 lg:px-6"}` : "mx-auto w-full min-w-0 max-w-[1680px] flex-1 px-4 py-6 outline-none lg:px-8 lg:py-8 2xl:px-10"}>{children}</div>
    </SidebarInset>
  );
}
