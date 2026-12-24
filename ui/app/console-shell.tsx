import { ConsoleCommandMenu } from "@/components/console-command-menu";
import { RouteBreadcrumb } from "@/components/route-breadcrumb";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { SidebarInset, SidebarTrigger } from "@/components/ui/sidebar";

export function ConsoleShell({ children, breadcrumb, fullWidth = false, mainId = true }: {
  children: React.ReactNode;
  breadcrumb?: React.ReactNode;
  fullWidth?: boolean;
  mainId?: boolean;
}) {
  return (
    <SidebarInset className={fullWidth ? "flex h-[calc(100svh-1rem)] min-h-0 min-w-0 flex-col overflow-hidden" : "flex min-h-svh min-w-0 flex-col"}>
      {mainId && <Button nativeButton={false} variant="outline" size="sm" render={<a href="#main-content" />} className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4">Skip to content</Button>}
      <header className="flex h-14 min-w-0 shrink-0 items-center justify-between gap-2 px-4">
        <div className="flex min-w-0 items-center gap-2 overflow-x-auto no-scrollbar">
          <SidebarTrigger className="-ml-1 shrink-0" />
          <Separator orientation="vertical" className="mr-2 data-vertical:h-4 data-vertical:self-auto" />
          {breadcrumb ?? <RouteBreadcrumb />}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <ConsoleCommandMenu />
        </div>
      </header>
      <Separator />
      <div id={mainId ? "main-content" : undefined} tabIndex={mainId ? -1 : undefined} className={fullWidth ? "flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden px-4 py-3 lg:px-6" : "mx-auto w-full min-w-0 max-w-[1680px] flex-1 px-4 py-6 lg:px-8 2xl:px-10"}>{children}</div>
    </SidebarInset>
  );
}
