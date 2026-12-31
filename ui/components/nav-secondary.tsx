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
import Link from "next/link"
import { NavHighlight } from "@/components/nav-highlight"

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
              <SidebarMenuButton className="relative transition-colors data-active:bg-transparent data-active:[&_svg]:text-primary" render={<Link prefetch={false} onNavigate={() => setOpenMobile(false)} href={item.url} aria-current={item.isActive ? "page" : undefined} />} isActive={item.isActive}>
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
