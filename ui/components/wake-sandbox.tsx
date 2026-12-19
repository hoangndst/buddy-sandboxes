"use client";
import { useState } from "react";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { toast } from "@/components/ui/toast";
import { readGatewayError } from "@/lib/gateway-error";
export function WakeSandbox({ name }: { name: string }) {
  const [busy, setBusy] = useState(false);
  const router = useRouter();
  return (
    <Button
      variant="outline"
      size="sm"
      disabled={busy}
      onClick={async () => {
        setBusy(true);
        try {
          const response = await fetch(
            `/api/gateway/sandboxes/${encodeURIComponent(name)}/resume`,
            { method: "POST" },
          );
          if (!response.ok) throw new Error(await readGatewayError(response));
          toast.add({ title: "Waking sandbox...", type: "success" });
          router.refresh();
        } catch (e) {
          toast.add({
            title: "Could not wake sandbox",
            description: String(e),
            type: "error",
          });
        } finally {
          setBusy(false);
        }
      }}
    >
      {busy ? "Waking..." : "Wake / Resume"}
    </Button>
  );
}
