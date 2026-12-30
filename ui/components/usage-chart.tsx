"use client";

import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";
import { Ticker } from "@/components/ticker";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { useMotion } from "@/hooks/use-appearance";
import { useMounted } from "@/hooks/use-mounted";
import { formatCompactNumber } from "@/lib/relative-time";

export type ActivityPoint = { timestamp: string; tasks: number; tokens: number };

function hourLabel(value: unknown) {
  const date = new Date(String(value));
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleTimeString([], { hour: "numeric" });
}

// One measure over the last 24 hours, in hourly bars.
export function UsageChart({ data, measure, title }: { data?: ActivityPoint[]; measure: "tasks" | "tokens"; title: string }) {
  // Tick labels use the viewer's time zone, so the plot renders after hydration.
  const mounted = useMounted();
  const motion = useMotion();
  const format = (value: number) => (measure === "tokens" ? formatCompactNumber(value) : value.toLocaleString("en"));
  const total = data?.reduce((sum, point) => sum + (point[measure] ?? 0), 0);
  const config = { [measure]: { label: title, color: "var(--chart-1)" } } satisfies ChartConfig;

  return (
    <Card className="min-w-0 gap-3">
      <CardHeader className="flex items-baseline justify-between gap-3">
        <CardTitle>{title}</CardTitle>
        <p className="text-xs text-muted-foreground">
          <span className="mr-1.5 text-sm font-semibold text-foreground">{total === undefined ? "-" : <Ticker value={format(total)} />}</span>
          last 24 hours
        </p>
      </CardHeader>
      <CardContent className="pr-4 pl-2">
        {!data?.length ? (
          <p className="flex h-40 items-center justify-center text-sm text-muted-foreground">{data ? "No data for this period" : "Unavailable"}</p>
        ) : !mounted ? (
          <div className="h-40" />
        ) : (
          <ChartContainer config={config} className="aspect-auto h-40 w-full" role="img" aria-label={`${title} per hour, last 24 hours`}>
            <BarChart data={data} margin={{ top: 4, right: 0, bottom: 0, left: 0 }} barCategoryGap={2}>
              <CartesianGrid vertical={false} />
              <XAxis dataKey="timestamp" tickLine={false} axisLine={false} tickMargin={6} minTickGap={48} tickFormatter={hourLabel} />
              <YAxis width={40} tickLine={false} axisLine={false} tickCount={3} allowDecimals={false} tickFormatter={(value) => formatCompactNumber(Number(value))} />
              <ChartTooltip
                content={
                  <ChartTooltipContent
                    indicator="line"
                    labelFormatter={hourLabel}
                    formatter={(value) => (
                      <div className="flex w-full items-center justify-between gap-4">
                        <span className="text-muted-foreground">{title}</span>
                        <span className="font-medium tabular-nums">{format(Number(value))}</span>
                      </div>
                    )}
                  />
                }
              />
              <Bar dataKey={measure} fill={`var(--color-${measure})`} radius={[2, 2, 0, 0]} maxBarSize={20} isAnimationActive={motion === "full"} animationDuration={450} animationEasing="ease-out" />
            </BarChart>
          </ChartContainer>
        )}
      </CardContent>
    </Card>
  );
}
