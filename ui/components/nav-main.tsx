"use client"

import type { ReactNode } from "react";
import Link from "next/link";
import { NavHighlight } from "@/components/nav-highlight";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible"
import {
  useSidebar,
  SidebarGroup,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuAction,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSub,
  SidebarMenuSubButton,
  SidebarMenuSubItem,
} from "@/components/ui/sidebar"
import { CaretRightIcon } from "@phosphor-icons/react"

export function NavMain({
  label = "Platform",
  items,
}: {
  label?: string;
  items: {
    title: string
    url: string
    icon: ReactNode
    isActive?: boolean
    items?: {
      title: string
      url: string
    }[]
  }[]
}) {
  const { setOpenMobile } = useSidebar()
  return (
    <SidebarGroup>
      <SidebarGroupLabel>{label}</SidebarGroupLabel>
      <SidebarMenu>
        {items.map((item) => {
          const button = (
            <SidebarMenuButton
              tooltip={item.title}
              className="relative transition-colors data-active:bg-transparent data-active:[&_svg]:text-primary"
              render={
                <Link
                  prefetch={false}
                  onNavigate={() => setOpenMobile(false)}
                  href={item.url}
                  aria-current={item.isActive ? "page" : undefined}
                />
              }
              isActive={item.isActive}
            >
              {item.icon}
              <span>{item.title}</span>
            </SidebarMenuButton>
          );
          if (!item.items?.length) {
            return <SidebarMenuItem key={item.title}>{item.isActive && <NavHighlight />}{button}</SidebarMenuItem>;
          }
          return (
            <Collapsible
              key={item.title}
              defaultOpen={item.isActive}
              render={<SidebarMenuItem />}
            >
              {button}
              <CollapsibleTrigger
                render={
                  <SidebarMenuAction className="aria-expanded:rotate-90" />
                }
              >
                <CaretRightIcon />
                <span className="sr-only">Toggle</span>
              </CollapsibleTrigger>
              <CollapsibleContent>
                <SidebarMenuSub>
                  {item.items.map((subItem) => (
                    <SidebarMenuSubItem key={subItem.title}>
                      <SidebarMenuSubButton render={<a href={subItem.url} />}>
                        <span>{subItem.title}</span>
                      </SidebarMenuSubButton>
                    </SidebarMenuSubItem>
                  ))}
                </SidebarMenuSub>
              </CollapsibleContent>
            </Collapsible>
          );
        })}
      </SidebarMenu>
    </SidebarGroup>
  )
}
