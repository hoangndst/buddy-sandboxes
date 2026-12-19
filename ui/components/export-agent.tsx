"use client";
import { useState } from "react";
import type { Agent } from "@/app/(console)/agents/agent-types";
import { agentYaml } from "@/lib/resource-yaml";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "@/components/ui/toast";
export function ExportAgent({ agent }: { agent: Agent }) {
  const [copied, setCopied] = useState(false);
  const yaml = agentYaml(agent);
  return (
    <Dialog>
      <DialogTrigger render={<Button variant="outline" size="sm" />}>
        Export YAML
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Export {agent.name}</DialogTitle>
        </DialogHeader>
        <Textarea
          aria-label="Agent YAML"
          readOnly
          value={yaml}
          className="min-h-64 font-mono"
        />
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
      </DialogContent>
    </Dialog>
  );
}
