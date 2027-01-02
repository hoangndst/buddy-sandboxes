"use client";
import { useState, type ComponentProps } from "react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { agentYaml } from "@/lib/resource-yaml";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogDescription,
  DialogFooter,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
export function ExportAgent({
  agent,
  size = "default",
  open,
  onOpenChange,
}: {
  agent: Agent;
  size?: ComponentProps<typeof Button>["size"];
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}) {
  const [copied, setCopied] = useState(false);
  const yaml = agentYaml(agent);
  const controlled = open !== undefined;
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        setCopied(false);
        onOpenChange?.(next);
      }}
    >
      {!controlled && (
        <DialogTrigger render={<Button variant="outline" size={size} />}>
          Export YAML
        </DialogTrigger>
      )}
      <DialogContent className="flex max-h-[calc(100dvh-1.5rem)] min-w-0 flex-col overflow-hidden sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>Export {agent.name}</DialogTitle>
          <DialogDescription>
            Copy this manifest to apply the agent configuration.
          </DialogDescription>
        </DialogHeader>
        <Textarea
          aria-label="Agent YAML"
          readOnly
          value={yaml}
          wrap="soft"
          className="h-[min(55dvh,28rem)] min-h-0 min-w-0 max-w-full resize-none overflow-auto whitespace-pre-wrap break-words field-sizing-fixed font-mono"
        />
        <DialogFooter>
          <Button
            onClick={async () => {
              try {
                await navigator.clipboard.writeText(yaml);
                setCopied(true);
              } catch {
                toast.add({
                  title: "Select and copy the YAML above",
                  type: "error",
                });
              }
            }}
          >
            {copied ? "Copied" : "Copy YAML"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
