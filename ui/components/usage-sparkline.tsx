"use client";
import { Area, AreaChart, XAxis } from "recharts";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { formatCompactNumber } from "@/lib/relative-time";

export type SparklinePoint = { timestamp: string; tasks: number; tokens: number };

// UsageSparkline draws a 24h trend line for one series. Axes are hidden; the label is exposed to assistive tech.
export function UsageSparkline({
  data,
  dataKey,
  label,
}: {
  data: SparklinePoint[];
  dataKey: "tasks" | "tokens";
  label: string;
}) {
  const shortLabel = dataKey === "tasks" ? "Tasks" : "Tokens";
  const config = { [dataKey]: { label: shortLabel, color: "var(--muted-foreground)" } } satisfies ChartConfig;
  return (
    <ChartContainer config={config} className="h-12 w-full" role="img" aria-label={label}>
      <AreaChart data={data} margin={{ top: 4, right: 2, bottom: 2, left: 2 }}>
        <XAxis dataKey="timestamp" hide />
        <ChartTooltip
          cursor={false}
          content={
            <ChartTooltipContent
              indicator="line"
              labelFormatter={(value) => {
                const date = new Date(String(value));
                return Number.isNaN(date.getTime())
                  ? String(value)
                  : date.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
              }}
              formatter={(value) => {
                const num = Number(value);
                const formatted = Number.isNaN(num)
                  ? String(value)
                  : dataKey === "tokens"
                    ? formatCompactNumber(num)
                    : num.toLocaleString();
                return (
                  <div className="flex w-full items-center justify-between gap-4">
                    <span className="text-muted-foreground">{shortLabel}</span>
                    <span className="font-mono font-medium tabular-nums">{formatted}</span>
                  </div>
                );
              }}
            />
          }
        />
        <Area
          dataKey={dataKey}
          type="monotone"
          stroke={`var(--color-${dataKey})`}
          fill={`var(--color-${dataKey})`}
          fillOpacity={0.15}
          strokeWidth={1.5}
          dot={false}
          isAnimationActive={false}
        />
      </AreaChart>
    </ChartContainer>
  );
}
