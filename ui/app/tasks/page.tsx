export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { TasksConsole } from "@/app/tasks/tasks-console";

export default function TasksPage() {
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><header className="mb-8"><h1 className="text-3xl font-medium tracking-tight">Tasks & executions</h1><p className="mt-3 max-w-prose text-sm text-muted-foreground">Submit agent work, follow its execution attempts, and cancel work that is no longer needed.</p></header><TasksConsole/></div></ConsoleLayout>;
}
