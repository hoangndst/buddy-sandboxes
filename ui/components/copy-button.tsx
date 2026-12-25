"use client";

import { Copy } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";

export function CopyButton({ value, label }: { value: string; label: string }) {
  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      toast.add({ title: `Copied ${label.toLowerCase()}`, type: "success" });
    } catch {
      toast.add({ title: `Could not copy ${label.toLowerCase()}`, type: "error" });
    }
  }

  return (
    <Button type="button" variant="ghost" size="icon-sm" aria-label={`Copy ${label.toLowerCase()}`} onClick={() => void copy()}>
      <Copy aria-hidden="true" />
    </Button>
  );
}
