"use client";

import { useEffect } from "react";
import Link from "next/link";
import { ConsoleShell } from "@/app/console-shell";
import { Buddy } from "@/components/buddy";
import { Button, buttonVariants } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader } from "@/components/ui/empty";

export default function ConsoleError({ error, retry }: { error: unknown; retry: () => void }) {
  useEffect(() => {
    console.error(error);
  }, [error]);

  return (
    <ConsoleShell>
      <Empty role="alert" className="min-h-[70svh]">
        <EmptyHeader className="items-center gap-3">
          <Buddy mood="worried" className="h-32" />
          <h1 className="font-heading text-2xl font-medium tracking-tight text-balance">Could not load this page</h1>
          <EmptyDescription>Something went wrong. Try again.</EmptyDescription>
        </EmptyHeader>
        <EmptyContent className="flex-row flex-wrap justify-center">
          <Button onClick={() => retry()}>Retry</Button>
          <Link className={buttonVariants({ variant: "outline" })} href="/">Back to overview</Link>
        </EmptyContent>
      </Empty>
    </ConsoleShell>
  );
}
