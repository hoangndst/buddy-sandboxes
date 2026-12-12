import { LoginForm } from "@/app/login-form";
import { safeReturnTo } from "@/lib/auth-flow";
import Image from "next/image";

export const instant = false;

export default async function LoginPage({ searchParams }: PageProps<"/login">) {
  const params = await searchParams;
  const githubError = typeof params.githubError === "string" ? params.githubError : undefined;
  return <main className="flex min-h-svh w-full items-center justify-center p-6 md:p-10">
    <section className="w-full max-w-sm" aria-labelledby="login-title">
      <LoginForm returnTo={safeReturnTo(params.returnTo)} githubError={githubError}>
        <div className="flex w-full items-center justify-center gap-3 text-center"><Image src="/buddy.svg" width={40} height={40} alt="" aria-hidden="true"/><span className="font-medium">Buddy Sandboxes</span></div>
      </LoginForm>
    </section>
  </main>;
}
