"use client";

import { Copy } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";

export function CopyResponseButton({ content }: { content: string }) {
  async function copyResponse() {
    try {
      await navigator.clipboard.writeText(content);
      toast.add({ title: "Response copied", type: "success" });
    } catch {
      toast.add({ title: "Could not copy response", type: "error" });
    }
  }

  return (
    <div className="flex flex-wrap items-center justify-end gap-2">
      <Button type="button" variant="outline" size="sm" onClick={() => void copyResponse()}>
        <Copy data-icon="inline-start" aria-hidden="true" />
        Copy response
      </Button>
    </div>
  );
}
