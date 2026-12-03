export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { TokensConsole } from "@/app/tokens/tokens-console";

export default function TokensPage() {
  return <ConsoleLayout><div className="mx-auto w-full max-w-5xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Tokens & sessions</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Review your API tokens and browser sessions. Revoke credentials you no longer use.</p></header><TokensConsole/></div></ConsoleLayout>;
}
