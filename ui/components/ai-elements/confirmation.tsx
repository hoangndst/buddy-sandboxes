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
    <Item
      variant="outline"
      size="sm"
      className="min-w-0 max-w-full flex-col items-stretch overflow-hidden sm:flex-row sm:flex-wrap sm:items-start"
    >
      <div className="flex min-w-0 flex-1 items-start gap-2.5 overflow-hidden">
        <ItemMedia variant="icon" className="shrink-0 self-start">
          {icon === "command" ? <TerminalIcon /> : <ShieldCheckIcon />}
        </ItemMedia>
        <ItemContent className="min-w-0 flex-1 overflow-hidden">
          <ItemTitle className="block w-full min-w-0 line-clamp-none whitespace-normal break-all wrap-anywhere">
            {title}
          </ItemTitle>
          {description && <ItemDescription>{description}</ItemDescription>}
          {children}
        </ItemContent>
      </div>
      <ItemActions className="flex shrink-0 flex-wrap items-center justify-end gap-2">
        {actions}
      </ItemActions>
    </Item>
  );
}
