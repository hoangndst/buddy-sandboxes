import { ProvisioningStatus } from "@/app/auth/provisioning/provisioning-status";

export default function ProvisioningPage() {
  return <main className="flex min-h-svh items-center justify-center p-6">
    <section className="w-full max-w-md" aria-labelledby="provisioning-title">
      <ProvisioningStatus />
    </section>
  </main>;
}
