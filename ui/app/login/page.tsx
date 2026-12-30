import { LoginForm } from "@/app/login-form";
import { safeReturnTo } from "@/lib/auth-flow";

export const instant = false;

export default async function LoginPage({ searchParams }: PageProps<"/login">) {
  const params = await searchParams;
  const githubError = typeof params.githubError === "string" ? params.githubError : undefined;
  return (
    <main aria-labelledby="login-title" className="flex min-h-svh items-center justify-center p-6">
      <div className="w-full max-w-80">
        <LoginForm returnTo={safeReturnTo(params.returnTo)} githubError={githubError} />
      </div>
    </main>
  );
}
