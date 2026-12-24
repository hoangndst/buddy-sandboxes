import { LoginForm } from "@/app/login-form";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { safeReturnTo } from "@/lib/auth-flow";
import Image from "next/image";

export const instant = false;

export default async function LoginPage({ searchParams }: PageProps<"/login">) {
  const params = await searchParams;
  const githubError = typeof params.githubError === "string" ? params.githubError : undefined;
  return (
    <main className="grid min-h-svh w-full lg:grid-cols-2">
      <section aria-label="Buddy Sandboxes" className="hidden flex-col justify-center gap-6 bg-sidebar p-10 lg:flex xl:p-16">
        <Image src="/buddy.svg" width={96} height={96} alt="" aria-hidden="true" priority />
        <div className="flex flex-col gap-2">
          <h2 className="text-3xl font-medium tracking-tight">Buddy Sandboxes</h2>
          <p className="text-sm text-muted-foreground">Isolated sandboxes for your agents.</p>
        </div>
        <Card className="max-w-md">
          <CardContent className="flex flex-col gap-2 font-mono">
            <p><span className="text-primary">$</span> buddy-sbx login</p>
            <p className="text-muted-foreground"><span className="text-success-foreground">✓</span> Authenticated</p>
            <p className="mt-2"><span className="text-primary">$</span> buddy-sbx run --image buddy-agent:1.0.1</p>
            <div className="flex items-center justify-between gap-3">
              <span className="truncate text-muted-foreground">sbx-thr-912b29356b190b5c</span>
              <Badge variant="success">Running</Badge>
            </div>
          </CardContent>
        </Card>
      </section>
      <section aria-labelledby="login-title" className="flex items-center justify-center p-6 md:p-10">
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
