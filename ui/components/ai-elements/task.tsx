"use client";
import { ListChecksIcon } from "@phosphor-icons/react";
import { Trace } from "@/components/ui/trace";
import { ActivityStep, type ActivityStepProps } from "./activity-step";
export type TaskStep = { title: string; status: string };
export function Task({
  steps,
  ...props
}: ActivityStepProps & { steps?: TaskStep[] }) {
  const content = steps?.length ? (
    <Trace>
      {steps.map((step, i) => (
        <ActivityStep key={i} {...step} />
      ))}
    </Trace>
  ) : (
    props.children
  );
  return (
    <ActivityStep icon={ListChecksIcon} {...props}>
      {content}
    </ActivityStep>
  );
}
