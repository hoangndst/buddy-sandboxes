import { LoginForm } from "@/app/login-form";
import Image from "next/image";

export default function LoginPage() {
  return <main className="flex min-h-svh w-full items-center justify-center p-6 md:p-10">
    <section className="w-full max-w-sm" aria-labelledby="login-title">
      <LoginForm>
        <div className="flex items-center gap-3"><Image src="/buddy.svg" width={36} height={36} alt="" aria-hidden="true"/><span className="font-medium">Buddy Sandboxes</span></div>
      </LoginForm>
    </section>
  </main>;
}
