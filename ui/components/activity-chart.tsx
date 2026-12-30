"use client";

import { useState } from "react";
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";
import { Card, CardContent } from "@/components/ui/card";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { Skeleton } from "@/components/ui/skeleton";
import { useMounted } from "@/hooks/use-mounted";
import { formatCompactNumber } from "@/lib/relative-time";
import { cn } from "@/lib/utils";

export type ActivityPoint = { timestamp: string; tasks: number; tokens: number };

type Metric = "tasks" | "tokens";

const metrics: { id: Metric; label: string; note: string; chartLabel: string }[] = [
  { id: "tasks", label: "Tasks (24h)", note: "Submitted per hour", chartLabel: "Tasks per hour, last 24 hours" },
  { id: "tokens", label: "Tokens (24h)", note: "Input, output, and cached", chartLabel: "Tokens per hour, last 24 hours" },
];

function hourLabel(value: unknown) {
  const date = new Date(String(value));
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleTimeString([], { hour: "numeric" });
}

function metricValue(metric: Metric, value: number) {
  return metric === "tokens" ? formatCompactNumber(value) : value.toLocaleString("en");
}

// ActivityChart shows one 24h series at a time, so tasks and tokens never share an axis.
export function ActivityChart({ data, failed = false }: { data: ActivityPoint[]; failed?: boolean }) {
  const [metric, setMetric] = useState<Metric>("tasks");
  // Tick labels use the viewer's time zone, so the plot renders after hydration.
  const mounted = useMounted();
  const active = metrics.find((item) => item.id === metric) ?? metrics[0];
  const shortLabel = metric === "tasks" ? "Tasks" : "Tokens";
  const config = { [metric]: { label: shortLabel, color: "var(--chart-1)" } } satisfies ChartConfig;

  return (
    <Card className="min-w-0 gap-0 py-0">
      <div role="group" aria-label="Activity metric" className="grid grid-cols-2 divide-x border-b">
        {metrics.map((item) => {
          const total = data.reduce((sum, point) => sum + (point[item.id] ?? 0), 0);
          const selected = item.id === metric;
          return (
            <button
              key={item.id}
              type="button"
              aria-pressed={selected}
              onClick={() => setMetric(item.id)}
              className={cn(
                "relative flex min-w-0 cursor-pointer flex-col items-start gap-0.5 px-5 py-4 text-left transition-colors outline-none hover:bg-muted/50 focus-visible:ring-[3px] focus-visible:ring-ring/35 focus-visible:ring-inset",
                "after:absolute after:inset-x-0 after:-bottom-px after:h-0.5 after:bg-primary after:scale-x-0 after:transition-transform after:duration-300 aria-pressed:after:scale-x-100",
              )}
            >
              <span className={cn("text-sm font-medium", !selected && "text-muted-foreground")}>{item.label}</span>
              <strong className="animate-value text-3xl/tight font-semibold tracking-tight tabular-nums">{failed ? "-" : metricValue(item.id, total)}</strong>
              <span className="text-xs text-muted-foreground">{item.note}</span>
            </button>
          );
        })}
      </div>
      <CardContent className="px-3 pt-5 pb-3 sm:px-5">
        {failed || !data.length ? (
          <p className="flex h-56 items-center justify-center text-sm text-muted-foreground">No activity data to show.</p>
        ) : !mounted ? (
          <Skeleton className="h-56 w-full" />
        ) : (
          <ChartContainer config={config} className="aspect-auto h-56 w-full" role="img" aria-label={active.chartLabel}>
            <BarChart data={data} margin={{ top: 4, right: 0, bottom: 0, left: 0 }} barCategoryGap={3}>
              <CartesianGrid vertical={false} />
              <XAxis dataKey="timestamp" tickLine={false} axisLine={false} tickMargin={8} minTickGap={40} tickFormatter={hourLabel} />
              <YAxis width={44} tickLine={false} axisLine={false} tickCount={4} allowDecimals={false} tickFormatter={(value) => formatCompactNumber(Number(value))} />
              <ChartTooltip
                content={
                  <ChartTooltipContent
                    indicator="line"
                    labelFormatter={hourLabel}
                    formatter={(value) => (
                      <div className="flex w-full items-center justify-between gap-4">
                        <span className="text-muted-foreground">{shortLabel}</span>
                        <span className="font-medium tabular-nums">{metricValue(metric, Number(value))}</span>
                      </div>
                    )}
                  />
                }
              />
              <Bar dataKey={metric} fill={`var(--color-${metric})`} radius={[4, 4, 0, 0]} maxBarSize={24} animationDuration={600} animationEasing="ease-out" />
            </BarChart>
          </ChartContainer>
        )}
      </CardContent>
    </Card>
  );
}
