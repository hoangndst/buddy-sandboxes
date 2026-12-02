export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { ProfilesConsole } from "@/app/profiles/profiles-console";

export default function ProfilesPage() {
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Agent profiles</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Inspect harness profiles and configure which agent settings tasks use.</p></header><ProfilesConsole/></div></ConsoleLayout>;
}
