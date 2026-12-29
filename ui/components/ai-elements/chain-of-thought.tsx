"use client";
import type { ReactNode } from "react";
import { BrainIcon } from "@phosphor-icons/react";
import { Trace } from "@/components/ui/trace";
import { ActivityStep } from "./activity-step";
export function ChainOfThought({
  title,
  children,
  status,
  defaultOpen,
}: {
  title: string;
  children: ReactNode;
  status?: string;
  defaultOpen?: boolean;
}) {
  return (
    <Trace>
      <ActivityStep
        title={title}
        status={status}
        icon={BrainIcon}
        defaultOpen={defaultOpen}
      >
        <Trace>{children}</Trace>
      </ActivityStep>
    </Trace>
  );
}
