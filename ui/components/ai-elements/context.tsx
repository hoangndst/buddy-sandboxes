"use client";
import { GaugeIcon } from "@phosphor-icons/react";
import {
  HoverCard,
  HoverCardContent,
  HoverCardTrigger,
} from "@/components/ui/hover-card";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import { Table, TableBody, TableRow, TableCell } from "@/components/ui/table";
export type ContextProps = {
  inputTokens?: number;
  outputTokens?: number;
  cachedTokens?: number;
  contextUsed?: number;
  contextWindow?: number;
  costMicrocents?: number;
};
export function Context({
  inputTokens = 0,
  outputTokens = 0,
  cachedTokens = 0,
  contextUsed = 0,
  contextWindow,
  costMicrocents,
}: ContextProps) {
  const percent = contextWindow
    ? Math.min(
        100,
        Math.max(0, Math.round((contextUsed / contextWindow) * 100)),
      )
    : undefined;
  return (
    <HoverCard>
      <HoverCardTrigger
        delay={10}
        closeDelay={100}
        render={<Button variant="ghost" size="xs" className="w-fit" />}
      >
        <GaugeIcon data-icon="inline-start" />
        {percent == null
          ? `${inputTokens + outputTokens + cachedTokens} tokens`
          : `${percent}% context`}
      </HoverCardTrigger>
      <HoverCardContent className="w-64">
        <Table>
          <TableBody>
            {[
              ["Input tokens", inputTokens],
              ["Output tokens", outputTokens],
              ["Cached tokens", cachedTokens],
              ...(costMicrocents != null
                ? [
                    [
                      "Cost",
                      new Intl.NumberFormat("en-US", {
                        style: "currency",
                        currency: "USD",
                        maximumFractionDigits: 5,
                      }).format(costMicrocents / 1e8),
                    ],
                  ]
                : []),
            ].map(([label, value]) => (
              <TableRow key={label}>
                <TableCell>{label}</TableCell>
                <TableCell>{value}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        {percent != null && (
          <Progress value={percent} aria-label="Context used" />
        )}
      </HoverCardContent>
    </HoverCard>
  );
}
