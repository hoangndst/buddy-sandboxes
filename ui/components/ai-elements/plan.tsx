"use client";
import { statusPresentation } from "@/lib/status";
import { Trace } from "@/components/ui/trace";
import { Task } from "./task";
export type PlanEntry = { content?: string; step?: string; status: string };
export function Plan({ entries }: { entries: PlanEntry[] }) {
  const completed = entries.filter(
    (e) => statusPresentation(e.status).kind === "success",
  ).length;
  return (
    <Trace>
      <Task
        title="Plan"
        status={
          entries.some((e) => statusPresentation(e.status).kind === "running")
            ? "running"
            : completed === entries.length
              ? "completed"
              : "pending"
        }
        description={`${completed}/${entries.length} completed`}
        steps={entries.map((e) => ({
          title: e.content ?? e.step ?? "Step",
          status: e.status,
        }))}
      />
    </Trace>
  );
}
