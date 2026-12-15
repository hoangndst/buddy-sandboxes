import { connection } from "next/server";
import { redirect } from "next/navigation";
import { ConsoleLayout } from "@/app/console-layout";
import { AuditLog } from "@/app/(console)/namespace/audit-log/audit-log";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { getConsoleIdentity } from "@/lib/console-identity";

export const instant = false;

export default async function AdminAuditPage({
  searchParams,
}: {
  searchParams: Promise<{ namespace?: string | string[] }>;
}) {
  await connection();
  const identity = await getConsoleIdentity();
  if (identity?.role !== "admin") redirect("/");
  const { namespace: query } = await searchParams;
  const namespace =
    typeof query === "string" ? query.trim() : identity.activeNamespace || identity.namespace || "";
  const invalid = !!namespace && !/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(namespace);

  return (
    <ConsoleLayout>
      <div className="mx-auto flex w-full min-w-0 max-w-7xl flex-col gap-6">
        <h1 className="text-3xl font-medium tracking-tight">Audit log by namespace</h1>
        <form action="/admin/audit-log" method="get">
          <FieldGroup>
            <Field data-invalid={invalid}>
              <FieldLabel htmlFor="audit-namespace">Namespace ID</FieldLabel>
              <div className="flex gap-2">
                <Input
                  id="audit-namespace"
                  className="min-w-0 max-w-sm"
                  name="namespace"
                  required
                  defaultValue={namespace}
                  aria-invalid={invalid}
                />
                <Button type="submit">View log</Button>
              </div>
              {invalid && <FieldError>Enter a valid namespace ID.</FieldError>}
            </Field>
          </FieldGroup>
        </form>
        {namespace && !invalid && <AuditLog key={namespace} namespace={namespace} />}
      </div>
    </ConsoleLayout>
  );
}
