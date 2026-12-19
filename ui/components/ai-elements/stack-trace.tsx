"use client";
import { StackIcon } from "@phosphor-icons/react";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { ActivityStep } from "./activity-step";
export function StackTrace({ stack }: { stack: string }) {
  const [error, ...frames] = stack.split("\n");
  return (
    <ActivityStep
      title={error || "Stack trace"}
      status="error"
      icon={StackIcon}
      defaultOpen
    >
      <CodeBlock size="sm" variant="destructive">
        <CodeBlockContent wrap className="max-h-64">
          {frames.join("\n") || stack}
        </CodeBlockContent>
      </CodeBlock>
    </ActivityStep>
  );
}
