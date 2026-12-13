import { requireConsoleSession } from "@/lib/console-identity";
import { ConsoleShell } from "@/app/console-shell";

// Shared layouts persist across navigation. Check the session on each page request.
export async function ConsoleLayout(props: React.ComponentProps<typeof ConsoleShell>) {
  await requireConsoleSession();
  return <ConsoleShell {...props} />;
}
