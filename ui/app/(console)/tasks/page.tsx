export const instant = false;

import { ConsoleLayout } from "@/app/console-layout";
import { TasksConsole } from "@/app/(console)/tasks/tasks-console";

export default function TasksPage() {
  return <ConsoleLayout><div className="mx-auto w-full max-w-7xl"><TasksConsole/></div></ConsoleLayout>;
}
