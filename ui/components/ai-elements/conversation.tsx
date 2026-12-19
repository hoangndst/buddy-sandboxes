"use client";

import { Children, type ComponentProps } from "react";
import {
  MessageScroller,
  MessageScrollerProvider,
  MessageScrollerViewport,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerButton,
} from "@/components/ui/message-scroller";
import {
  Empty,
  EmptyHeader,
  EmptyTitle,
  EmptyDescription,
} from "@/components/ui/empty";
import { cn } from "@/lib/utils";

export type ConversationProps = ComponentProps<typeof MessageScroller>;
export function Conversation({
  className,
  children,
  ...props
}: ConversationProps) {
  return (
    <MessageScrollerProvider autoScroll defaultScrollPosition="end">
      <MessageScroller
        role="log"
        className={cn("flex-1", className)}
        {...props}
      >
        {children}
      </MessageScroller>
    </MessageScrollerProvider>
  );
}
export type ConversationContentProps = ComponentProps<
  typeof MessageScrollerContent
>;
export function ConversationContent({
  children,
  className,
  ...props
}: ConversationContentProps) {
  return (
    <MessageScrollerViewport>
      <MessageScrollerContent className={cn("p-4", className)} {...props}>
        {Children.toArray(children).map((child, index) => (
          <MessageScrollerItem
            key={
              typeof child === "object" && "key" in child ? child.key : index
            }
            messageId={
              typeof child === "object" && "key" in child && child.key != null
                ? String(child.key)
                : String(index)
            }
          >
            {child}
          </MessageScrollerItem>
        ))}
      </MessageScrollerContent>
    </MessageScrollerViewport>
  );
}
export const ConversationScrollButton = MessageScrollerButton;
export function ConversationEmptyState({
  title = "No messages yet",
  description = "Start a conversation to see messages here",
}: {
  title?: string;
  description?: string;
}) {
  return (
    <Empty>
      <EmptyHeader>
        <EmptyTitle>{title}</EmptyTitle>
        <EmptyDescription>{description}</EmptyDescription>
      </EmptyHeader>
    </Empty>
  );
}
