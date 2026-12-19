"use client";
import type { ReactNode } from "react";
import { ShieldCheckIcon, TerminalIcon } from "@phosphor-icons/react";
import {
  Item,
  ItemContent,
  ItemDescription,
  ItemTitle,
  ItemMedia,
  ItemActions,
} from "@/components/ui/item";
export function Confirmation({
  title,
  description,
  icon = "permission",
  children,
  actions,
}: {
  title: ReactNode;
  description?: ReactNode;
  icon?: "command" | "permission";
  children?: ReactNode;
  actions: ReactNode;
}) {
  return (
    <Item variant="outline" size="sm">
      <ItemMedia variant="icon">
        {icon === "command" ? <TerminalIcon /> : <ShieldCheckIcon />}
      </ItemMedia>
      <ItemContent className="min-w-0">
        <ItemTitle className="w-full min-w-0 truncate">{title}</ItemTitle>
        {description && <ItemDescription>{description}</ItemDescription>}
        {children}
      </ItemContent>
      <ItemActions className="shrink-0">{actions}</ItemActions>
    </Item>
  );
}
