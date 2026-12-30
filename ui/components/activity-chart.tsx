"use client";

import { useState } from "react";
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";
import { Ticker } from "@/components/ticker";
import { Card, CardContent } from "@/components/ui/card";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { useMotion } from "@/hooks/use-appearance";
import { useMounted } from "@/hooks/use-mounted";
import { formatCompactNumber } from "@/lib/relative-time";

export type ActivityPoint = { timestamp: string; tasks: number; tokens: number };

const measures = [
  { id: "tasks", label: "Tasks (24h)", short: "Tasks", note: "Submitted per hour" },
  { id: "tokens", label: "Tokens (24h)", short: "Tokens", note: "Input, output, and cached" },
] as const;
type Measure = (typeof measures)[number]["id"];

function hourLabel(value: unknown) {
  const date = new Date(String(value));
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleTimeString([], { hour: "numeric" });
}
const format = (measure: Measure, value: number) => (measure === "tokens" ? formatCompactNumber(value) : value.toLocaleString("en"));

// The last 24 hours, one measure at a time, so tasks and tokens never share an axis.
export function ActivityChart({ data }: { data?: ActivityPoint[] }) {
  const [measure, setMeasure] = useState<Measure>("tasks");
  // Tick labels use the viewer's time zone, so the plot renders after hydration.
  const mounted = useMounted();
  const motion = useMotion();
  const active = measures.find((item) => item.id === measure)!;
  const config = { [measure]: { label: active.short, color: "var(--chart-1)" } } satisfies ChartConfig;

  return (
    <Card className="min-w-0 gap-0 py-0">
      <div role="group" aria-label="Activity measure" className="grid grid-cols-2 divide-x border-b">
        {measures.map((item) => {
          const total = data?.reduce((sum, point) => sum + (point[item.id] ?? 0), 0);
          return (
            <button
              key={item.id}
              type="button"
              aria-pressed={item.id === measure}
              onClick={() => setMeasure(item.id)}
              className="group/measure relative flex min-w-0 flex-col items-start px-4 py-3 text-left outline-none after:absolute after:inset-x-0 after:-bottom-px after:h-0.5 after:scale-x-0 after:bg-primary after:transition-transform after:duration-200 hover:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring/40 focus-visible:ring-inset aria-pressed:after:scale-x-100 sm:px-5"
            >
              <span className="text-sm font-medium text-muted-foreground group-aria-pressed/measure:text-foreground">{item.label}</span>
              <strong className="text-3xl/tight font-semibold tracking-tight">{total === undefined ? "-" : <Ticker value={format(item.id, total)} />}</strong>
              <span className="truncate text-xs text-muted-foreground">{item.note}</span>
            </button>
          );
        })}
      </div>
      <CardContent className="flex-1 pt-5 pr-4 pb-3 pl-2">
        {!data?.length ? (
          <p className="flex h-56 items-center justify-center text-sm text-muted-foreground">{data ? "No activity in the last 24 hours" : "Unavailable"}</p>
        ) : !mounted ? (
          <div className="h-56" />
        ) : (
          <ChartContainer config={config} className="aspect-auto h-56 w-full" role="img" aria-label={`${active.short} per hour, last 24 hours`}>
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
                        <span className="text-muted-foreground">{active.short}</span>
                        <span className="font-medium tabular-nums">{format(measure, Number(value))}</span>
                      </div>
                    )}
                  />
                }
              />
              <Bar key={measure} dataKey={measure} fill={`var(--color-${measure})`} radius={[4, 4, 0, 0]} maxBarSize={24} isAnimationActive={motion === "full"} animationDuration={450} animationEasing="ease-out" />
            </BarChart>
          </ChartContainer>
        )}
      </CardContent>
    </Card>
  );
}
