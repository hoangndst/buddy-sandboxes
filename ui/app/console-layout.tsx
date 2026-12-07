import Link from "next/link";
import Image from "next/image";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { getSession } from "@/lib/session";
import { ConsoleNav, ConsoleUserMenu } from "@/app/console-nav";
import { Button } from "@/components/ui/button";
import { Sidebar, SidebarContent, SidebarFooter, SidebarHeader, SidebarInset, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";

export async function ConsoleLayout({ children, breadcrumb, fullWidth = false }: { children: React.ReactNode; breadcrumb?: React.ReactNode; fullWidth?: boolean }) {
  await connection();
  const session = await getSession();
  if (!session.buddyToken || !session.expiresAt) redirect("/login");
  const user = session.identity?.user || session.identity?.username || "Buddy user";
  return <SidebarProvider>
    <Sidebar variant="inset">
      <SidebarHeader>
        <SidebarMenu><SidebarMenuItem><SidebarMenuButton size="lg" render={<Link href="/" aria-label="Buddy Sandboxes home" />}>
          <Image src="/buddy.svg" width={32} height={32} alt="" aria-hidden="true" className="shrink-0 object-contain" />
          <span className="grid text-left"><span className="text-sm font-medium">Buddy Sandboxes</span></span>
        </SidebarMenuButton></SidebarMenuItem></SidebarMenu>
      </SidebarHeader>
      <SidebarContent><ConsoleNav role={session.identity?.role} /></SidebarContent>
      <SidebarFooter><ConsoleUserMenu user={user} namespace={session.identity?.namespace || "Workspace"} /></SidebarFooter>
    </Sidebar>
    <SidebarInset className={fullWidth ? "flex h-[calc(100svh-1rem)] min-h-0 min-w-0 flex-col overflow-hidden" : "flex min-h-svh min-w-0 flex-col"}>
      <Button nativeButton={false} variant="outline" size="sm" render={<a href="#main-content" />} className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4">Skip to content</Button>
      <header className="flex h-16 shrink-0 items-center gap-3 px-4"><SidebarTrigger />{breadcrumb}</header>
      <main id="main-content" className={fullWidth ? "flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden px-4 py-3 lg:px-6" : "mx-auto w-full min-w-0 max-w-[1320px] flex-1 px-4 py-6 lg:px-6"}>{children}</main>
    </SidebarInset>
  </SidebarProvider>;
}
