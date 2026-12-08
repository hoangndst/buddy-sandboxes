"use client";

import { useState } from "react";
import { Check, Copy } from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";

export function CopyResponseButton({ content }: { content: string }) {
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState(false);

  async function copyResponse() {
    setError(false);
    try {
      await navigator.clipboard.writeText(content);
      setCopied(true);
    } catch {
      setCopied(false);
      setError(true);
    }
  }

  return (
    <div className="flex flex-wrap items-center justify-end gap-2">
      <Button type="button" variant="outline" size="sm" onClick={() => void copyResponse()}>
        {copied ? <Check data-icon="inline-start" aria-hidden="true" /> : <Copy data-icon="inline-start" aria-hidden="true" />}
        {copied ? "Copied" : "Copy response"}
      </Button>
      {error && <span role="alert" className="text-xs text-destructive">Could not copy response.</span>}
    </div>
  );
}
