"use client"

import type { ComponentPropsWithoutRef, ReactNode } from "react"

import {
  useSidebar,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from "@/components/ui/sidebar"
import { NavHighlight } from "@/components/nav-highlight"
import Link from "next/link"

export function NavSecondary({
  label,
  items,
  ...props
}: {
  label?: string
  items: {
    title: string
    url: string
    icon: ReactNode
    isActive?: boolean
  }[]
} & ComponentPropsWithoutRef<typeof SidebarGroup>) {
  const { setOpenMobile } = useSidebar()
  return (
    <SidebarGroup {...props}>
      {label && <SidebarGroupLabel>{label}</SidebarGroupLabel>}
      <SidebarGroupContent>
        <SidebarMenu>
          {items.map((item) => (
            <SidebarMenuItem key={item.title}>
              {item.isActive && <NavHighlight />}
              <SidebarMenuButton size="sm" render={<Link onNavigate={() => setOpenMobile(false)} href={item.url} aria-current={item.isActive ? "page" : undefined} />} isActive={item.isActive} className="data-active:bg-transparent">
                {item.icon}
                <span>{item.title}</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          ))}
        </SidebarMenu>
      </SidebarGroupContent>
    </SidebarGroup>
  )
}
