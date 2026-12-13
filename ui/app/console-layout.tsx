import { getConsoleIdentity, namespaceDisplayName } from "@/lib/console-identity";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { getSession } from "@/lib/session";
import { AppSidebar } from "@/components/app-sidebar";
import { RouteBreadcrumb } from "@/components/route-breadcrumb";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";
import { TooltipProvider } from "@/components/ui/tooltip";

export async function ConsoleLayout({ children, breadcrumb, fullWidth = false }: { children: React.ReactNode; breadcrumb?: React.ReactNode; fullWidth?: boolean }) {
  await connection();
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt) redirect("/login");
  const identity = await getConsoleIdentity() ?? session.identity;
  const namespace = identity?.activeNamespace || session.activeNamespace || identity?.namespace || "Namespace";
  const user = identity?.user || identity?.username || "Buddy user";
  return <TooltipProvider><SidebarProvider>
    <AppSidebar
      key={namespace}
      role={identity?.role}
      user={user}
      namespace={namespace}
      namespaceRole={identity?.activeNamespaceRole}
      namespaceLabel={namespaceDisplayName(identity, namespace) || namespace}
      namespaces={identity?.namespaces ?? []}
    />
    <SidebarInset className={fullWidth ? "flex h-[calc(100svh-1rem)] min-h-0 min-w-0 flex-col overflow-hidden" : "flex min-h-svh min-w-0 flex-col"}>
      <Button nativeButton={false} variant="outline" size="sm" render={<a href="#main-content" />} className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4">Skip to content</Button>
      <header className="flex h-16 shrink-0 items-center gap-2"><div className="flex items-center gap-2 px-4"><SidebarTrigger className="-ml-1"/><Separator orientation="vertical" className="mr-2 data-vertical:h-4 data-vertical:self-auto"/>{breadcrumb ?? <RouteBreadcrumb/>}</div></header>
      <main key={session.activeNamespace} id="main-content" className={fullWidth ? "flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden px-4 py-3 lg:px-6" : "mx-auto w-full min-w-0 max-w-[1320px] flex-1 px-4 py-6 lg:px-6"}>{children}</main>
    </SidebarInset>
  </SidebarProvider></TooltipProvider>;
}
