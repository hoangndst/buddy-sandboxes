"use client";

import { useState } from "react";
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";
import { ChartBarIcon } from "@phosphor-icons/react";
import { RollingNumber } from "@/components/rolling-number";
import { Card, CardContent } from "@/components/ui/card";
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from "@/components/ui/chart";
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useHydrated, useMotionAllowed } from "@/hooks/use-motion";
import { useAppearance } from "@/hooks/use-appearance";
import { preferences } from "@/lib/appearance";
import type { ActivityPoint } from "@/lib/buddy-mood";
import { formatCompactNumber } from "@/lib/relative-time";

const measures = [
  { id: "tasks", label: "Tasks (24h)", short: "Tasks", note: "Submitted" },
  { id: "tokens", label: "Tokens (24h)", short: "Tokens", note: "Input, output, and cached" },
] as const;
type Measure = (typeof measures)[number]["id"];

function hourLabel(value: unknown) {
  const date = new Date(String(value));
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleTimeString([], { hour: "numeric" });
}

const format = (measure: Measure, value: number) => (measure === "tokens" ? formatCompactNumber(value) : value.toLocaleString("en"));

// The last 24 hours of activity. Tasks and tokens have different scales, so one shows at a time.
export function ActivityChart({ data, unavailable = false }: { data?: ActivityPoint[]; unavailable?: boolean }) {
  const [measure, setMeasure] = useState<Measure>("tasks");
  // Hour labels depend on the viewer's time zone.
  const hydrated = useHydrated();
  const animate = useMotionAllowed();
  const { chartBarRadius: barRadius } = useAppearance(preferences.style);
  const active = measures.find((item) => item.id === measure) ?? measures[0];
  const config = { [measure]: { label: active.short, color: "var(--chart-series)" } } satisfies ChartConfig;
  const total = (id: Measure) => (data ?? []).reduce((sum, point) => sum + (point[id] ?? 0), 0);
  const quiet = !data?.length || total(measure) === 0;

  return (
    <Card className="min-w-0 gap-0 py-0">
      <Tabs value={measure} onValueChange={(value) => setMeasure(value as Measure)} className="flex-1 gap-0">
        <TabsList variant="line" aria-label="Activity measure" className="grid w-full grid-cols-2 gap-0 divide-x border-b p-0 group-data-horizontal/tabs:h-auto">
          {measures.map((item) => (
            <TabsTrigger
              key={item.id}
              value={item.id}
              className="h-auto min-w-0 flex-col rounded-none items-start justify-start gap-1 px-4 py-3.5 text-left font-normal whitespace-normal hover:bg-muted/40 focus-visible:ring-inset sm:px-5"
            >
              <span className="text-xs font-medium">{item.label}</span>
              <strong className="font-mono text-2xl/tight font-normal text-foreground tabular-nums sm:text-3xl/tight">
                {unavailable ? "-" : <RollingNumber value={format(item.id, total(item.id))} />}
              </strong>
              <span className="text-xs text-muted-foreground">{item.note}</span>
            </TabsTrigger>
          ))}
        </TabsList>
        <TabsContent value={measure} className="flex min-h-64 flex-col">
          <CardContent className="flex flex-1 flex-col pt-5 pr-4 pb-3 pl-2 sm:pr-5">
            {quiet ? (
              <Empty>
                <EmptyHeader>
                  <EmptyMedia variant="icon"><ChartBarIcon aria-hidden="true" /></EmptyMedia>
                  <EmptyTitle>{unavailable ? "Activity is unavailable" : `No ${active.short.toLowerCase()} in the last 24 hours`}</EmptyTitle>
                </EmptyHeader>
              </Empty>
            ) : !hydrated ? (
              <div className="min-h-56 flex-1" />
            ) : (
              <ChartContainer config={config} className="aspect-auto min-h-56 w-full flex-1" role="group" aria-label={`${active.short} per hour, last 24 hours`}>
                <BarChart data={data} margin={{ top: 4, right: 0, bottom: 0, left: 0 }} barCategoryGap="18%">
                  <CartesianGrid vertical={false} />
                  <XAxis dataKey="timestamp" tickLine={false} axisLine={false} tickMargin={8} minTickGap={36} tickFormatter={hourLabel} />
                  <YAxis width={44} tickLine={false} axisLine={false} tickCount={4} allowDecimals={false} tickFormatter={(value) => formatCompactNumber(Number(value))} />
                  <ChartTooltip
                    content={
                      <ChartTooltipContent
                        indicator="line"
                        labelFormatter={hourLabel}
                        formatter={(value) => (
                          <div className="flex w-full items-center justify-between gap-4">
                            <span className="text-muted-foreground">{active.short}</span>
                            <span className="font-mono font-medium tabular-nums">{format(measure, Number(value))}</span>
                          </div>
                        )}
                      />
                    }
                  />
                  <Bar dataKey={measure} fill={`var(--color-${measure})`} maxBarSize={24} radius={[barRadius, barRadius, 0, 0]} isAnimationActive={animate} animationDuration={500} animationEasing="ease-out" />
                </BarChart>
              </ChartContainer>
            )}
          </CardContent>
        </TabsContent>
      </Tabs>
    </Card>
  );
}
