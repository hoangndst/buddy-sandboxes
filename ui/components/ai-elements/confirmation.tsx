"use client";
import type { ReactNode } from "react";
import { ShieldCheckIcon } from "@phosphor-icons/react";
import {
  Item,
  ItemContent,
  ItemTitle,
  ItemMedia,
  ItemActions,
} from "@/components/ui/item";
export function Confirmation({
  title,
  children,
  actions,
}: {
  title: ReactNode;
  children: ReactNode;
  actions: ReactNode;
}) {
  return (
    <Item variant="outline" size="sm">
      <ItemMedia variant="icon">
        <ShieldCheckIcon />
      </ItemMedia>
      <ItemContent>
        <ItemTitle>{title}</ItemTitle>
        {children}
      </ItemContent>
      <ItemActions className="flex-wrap">{actions}</ItemActions>
    </Item>
  );
}
