"use client";
import { statusPresentation } from "@/lib/status";
import { Trace } from "@/components/ui/trace";
import { Task, type TaskStep } from "./task";
export function Queue({ items }: { items: TaskStep[] }) {
  const done = items.filter(
    (i) => statusPresentation(i.status).kind === "success",
  );
  const todo = items.filter((i) => !done.includes(i));
  return (
    <Trace>
      {todo.length > 0 && (
        <Task title={`${todo.length} to do`} steps={todo} defaultOpen />
      )}
      {done.length > 0 && (
        <Task title={`${done.length} completed`} steps={done} />
      )}
    </Trace>
  );
}
