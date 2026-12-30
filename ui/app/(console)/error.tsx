"use client";

import { useEffect } from "react";
import { ConsoleShell } from "@/app/console-shell";
import { LoadError } from "@/components/load-error";
import { nextPageRetry, type PageRetry } from "@/lib/page-retry";

// Each retry mounts this component again, so the count of failures lives outside it.
let failures: PageRetry = { count: 0, at: 0 };

export default function ConsoleError({ error, retry }: { error: unknown; retry: () => void }) {
  useEffect(() => {
    console.error(error);
    const next = nextPageRetry(failures, Date.now());
    failures = next;
    const timer = window.setTimeout(retry, next.delay);
    return () => window.clearTimeout(timer);
  }, [error, retry]);

  return (
    <ConsoleShell>
      <LoadError title="Could not load this page" message="It tries again by itself, or you can retry now." onRetry={retry} />
    </ConsoleShell>
  );
}
