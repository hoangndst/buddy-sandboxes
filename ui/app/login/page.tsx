import { LoginForm } from "@/app/login-form";
import { AppearanceMenu } from "@/components/appearance";
import { Badge } from "@/components/ui/badge";
import { safeReturnTo } from "@/lib/auth-flow";
import Image from "next/image";

export const instant = false;

export default async function LoginPage({ searchParams }: PageProps<"/login">) {
  const params = await searchParams;
  const githubError = typeof params.githubError === "string" ? params.githubError : undefined;
  return (
    <main className="grid min-h-svh w-full lg:grid-cols-[minmax(0,1.1fr)_minmax(0,1fr)]">
      <section aria-label="Buddy Sandboxes" className="ink-panel hidden flex-col justify-between gap-10 overflow-hidden p-10 lg:flex xl:p-14">
        <div className="flex max-w-md flex-col gap-3">
          <h2 className="text-4xl font-semibold tracking-tight text-balance xl:text-5xl">Buddy Sandboxes</h2>
          <p className="text-lg text-muted-foreground">Isolated sandboxes for your agents.</p>
        </div>
        <div className="relative mx-auto w-full max-w-lg pt-56 xl:pt-64">
          <div aria-hidden="true" className="absolute top-0 left-1/2 size-80 -translate-x-1/2 rounded-full bg-sidebar-primary xl:size-96" />
          <Image src="/buddy.svg" width={320} height={320} alt="" aria-hidden="true" priority className="absolute top-6 left-1/2 size-64 -translate-x-1/2 motion-safe:animate-peek xl:size-76" />
          <div className="relative overflow-hidden rounded-xl border bg-sidebar shadow-xl">
            <div aria-hidden="true" className="flex gap-1.5 border-b px-4 py-3">
              <span className="size-2.5 rounded-full bg-sidebar-foreground/25" />
              <span className="size-2.5 rounded-full bg-sidebar-foreground/25" />
              <span className="size-2.5 rounded-full bg-sidebar-foreground/25" />
            </div>
            <div className="flex flex-col gap-2 p-5 font-mono text-sm">
              <p className="w-fit animate-type [animation-delay:700ms]"><span className="text-sidebar-primary">$</span> buddy-sbx login</p>
              <p className="animate-line text-muted-foreground [animation-delay:1700ms]"><span className="text-success">✓</span> Authenticated</p>
              <p className="mt-2 w-fit animate-type [animation-delay:2100ms]"><span className="text-sidebar-primary">$</span> buddy-sbx run --image buddy-agent:1.0.1</p>
              <div className="flex animate-line items-center justify-between gap-3 [animation-delay:3200ms]">
                <span className="truncate text-muted-foreground">sbx-thr-912b29356b190b5c</span>
                <Badge className="bg-success/20 text-sidebar-foreground"><span aria-hidden="true" className="size-2 rounded-full bg-success" />Running</Badge>
              </div>
            </div>
          </div>
        </div>
      </section>
      <section aria-labelledby="login-title" className="relative flex items-center justify-center p-6 md:p-10">
        <AppearanceMenu className="absolute top-4 right-4" />
        <div className="flex w-full max-w-sm flex-col gap-8">
          <div className="flex items-center gap-3 lg:hidden">
            <Image src="/buddy.svg" width={40} height={40} alt="" aria-hidden="true" />
            <span className="font-medium">Buddy Sandboxes</span>
          </div>
          <LoginForm returnTo={safeReturnTo(params.returnTo)} githubError={githubError} />
        </div>
      </section>
    </main>
  );
}
