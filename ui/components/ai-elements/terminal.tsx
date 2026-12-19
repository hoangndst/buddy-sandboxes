"use client";
import { TerminalWindowIcon } from "@phosphor-icons/react";
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block";
import { ActivityStep } from "./activity-step";
export function Terminal({
  command,
  output,
  status,
  defaultOpen,
}: {
  command: string;
  output?: string;
  status?: string;
  defaultOpen?: boolean;
}) {
  return (
    <ActivityStep
      title={command}
      status={status}
      icon={TerminalWindowIcon}
      defaultOpen={defaultOpen}
    >
      {output != null && (
        <CodeBlock
          size="sm"
          variant={
            status === "failed" || status === "error"
              ? "destructive"
              : "default"
          }
        >
          <CodeBlockContent wrap className="max-h-64">
            {output}
          </CodeBlockContent>
        </CodeBlock>
      )}
    </ActivityStep>
  );
}
