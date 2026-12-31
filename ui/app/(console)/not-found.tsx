import Link from "next/link";
import { ConsoleShell } from "@/app/console-shell";
import { Buddy } from "@/components/buddy";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader } from "@/components/ui/empty";

export default function ConsoleNotFound() {
  return (
    <ConsoleShell>
      <Empty className="min-h-[70svh]">
        <EmptyHeader className="items-center gap-3">
          <Buddy mood="lost" label="Buddy mascot" interactive className="h-36" />
          <Badge variant="outline">404</Badge>
          <h1 className="font-heading text-2xl font-medium tracking-tight text-balance">Buddy couldn’t find this page</h1>
          <EmptyDescription>This page may have moved, or the link may be out of date.</EmptyDescription>
        </EmptyHeader>
        <EmptyContent className="flex-row flex-wrap justify-center">
          <Link className={buttonVariants()} href="/">Back to overview</Link>
          <Link className={buttonVariants({ variant: "outline" })} href="/sandboxes">View sandboxes</Link>
        </EmptyContent>
      </Empty>
    </ConsoleShell>
  );
}
