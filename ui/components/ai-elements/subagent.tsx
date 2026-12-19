"use client";
import { RobotIcon } from "@phosphor-icons/react";
import { Trace } from "@/components/ui/trace";
import { ActivityStep } from "./activity-step";
import { Task, type TaskStep } from "./task";
import { MessageResponse } from "./message";
export function Subagent({
  name,
  status,
  task,
  steps,
  response,
}: {
  name: string;
  status?: string;
  task?: string;
  steps?: TaskStep[];
  response?: string;
}) {
  return (
    <ActivityStep title={name} status={status} icon={RobotIcon}>
      <Trace>
        {task && <Task title={task} status={status} steps={steps} />}
      </Trace>
      {response && <MessageResponse>{response}</MessageResponse>}
    </ActivityStep>
  );
}
