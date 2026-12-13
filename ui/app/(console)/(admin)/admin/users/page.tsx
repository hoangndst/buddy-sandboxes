export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { AdminUsersConsole } from "@/app/(console)/(admin)/admin/users/users-console";

export default function UsersPage() {
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">User administration</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Create tenant users, manage account access, and issue or revoke their API tokens.</p></header><AdminUsersConsole/></div></ConsoleLayout>;
}
