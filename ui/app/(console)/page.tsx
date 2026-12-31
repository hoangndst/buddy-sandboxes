import { Suspense } from "react";
import Link from "next/link";
import { redirect } from "next/navigation";
import { connection } from "next/server";
import { PlusIcon } from "@phosphor-icons/react/dist/ssr";
import { ConsoleLayout } from "@/app/console-layout";
import { ConsoleLoading } from "@/app/console-loading";
import { PageHeader } from "@/components/page-header";
import { buttonVariants } from "@/components/ui/button";
import type { OverviewData } from "@/lib/buddy-mood";
import { requireConsoleSession } from "@/lib/console-identity";
import { gatewayGet } from "@/lib/gateway";
import { Overview } from "./overview";

export const instant = false;
export const metadata = { title: "Overview" };

export default function Home() {
  return <Suspense fallback={<ConsoleLoading view="overview" label="Loading overview" />}><OverviewPage /></Suspense>;
}

async function OverviewPage() {
  await connection();
  const session = await requireConsoleSession();
  const namespace = session.activeNamespace || session.identity?.activeNamespace || session.identity?.namespace || "Namespace";
  let overview: OverviewData | null = null;
  try {
    overview = await gatewayGet<OverviewData>("overview");
    if (!overview) redirect("/login");
  } catch (error) {
    if (error && typeof error === "object" && "digest" in error) throw error;
  }
  return (
    <ConsoleLayout>
      <div className="mx-auto w-full max-w-7xl">
        <PageHeader
          title="Overview"
          actions={
            <>
              <Link className={buttonVariants({ variant: "outline" })} href="/tasks/new">Submit task</Link>
              <Link className={buttonVariants()} href="/sandboxes/new"><PlusIcon data-icon="inline-start" aria-hidden="true" />Create sandbox</Link>
            </>
          }
        />
        <Overview initial={overview} namespace={namespace} />
      </div>
    </ConsoleLayout>
  );
}
