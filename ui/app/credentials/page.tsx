export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { CredentialsConsole } from "@/app/credentials/credentials-console";

export default function CredentialsPage() {
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Credentials</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Configure model provider and Git credentials for your workspace. Secret values are write-only.</p></header><CredentialsConsole/></div></ConsoleLayout>;
}
