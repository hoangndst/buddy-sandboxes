"use client";
import {
  HoverCard,
  HoverCardTrigger,
  HoverCardContent,
} from "@/components/ui/hover-card";
import { Button } from "@/components/ui/button";
import { safeSourceUrl, type Source } from "@/lib/ai-elements";
export function InlineCitation({ source }: { source: Source }) {
  const href = safeSourceUrl(source.url);
  if (!href) return null;
  const host = new URL(href).hostname;
  return (
    <HoverCard>
      <HoverCardTrigger
        delay={10}
        closeDelay={100}
        render={<Button variant="secondary" size="xs" className="w-fit" />}
      >
        {host}
      </HoverCardTrigger>
      <HoverCardContent className="flex w-64 flex-col gap-2">
        <p>{source.title}</p>
        {source.description && <p>{source.description}</p>}
        <a href={href} target="_blank" rel="noreferrer">
          {host}
          <span className="sr-only"> (opens in a new tab)</span>
        </a>
      </HoverCardContent>
    </HoverCard>
  );
}
