"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import type { Icon } from "@phosphor-icons/react";
import {
  Chats,
  Clock,
  Cube,
  Gear,
  House,
  Key,
  ListChecks,
  MagnifyingGlass,
  Plugs,
  Plus,
  Robot,
  Scroll,
  UserCircle,
} from "@phosphor-icons/react";
import { Button } from "@/components/ui/button";
import {
  Command,
  CommandDialog,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
} from "@/components/ui/command";
import { Kbd } from "@/components/ui/kbd";

type CommandEntry = {
  id: string;
  title: string;
  href: string;
  keywords: string[];
  icon: Icon;
};

type CommandSection = {
  heading: string;
  items: CommandEntry[];
};

// Pages follow the sidebar order in components/app-sidebar.tsx.
const COMMAND_SECTIONS: CommandSection[] = [
  {
    heading: "Workspace",
    items: [
      { id: "overview", title: "Overview", href: "/", keywords: ["home", "dashboard"], icon: House },
      { id: "sandboxes", title: "Sandboxes", href: "/sandboxes", keywords: ["pods", "containers", "compute"], icon: Cube },
      { id: "agents", title: "Agents", href: "/agents", keywords: ["models", "bots"], icon: Robot },
      { id: "threads", title: "Threads", href: "/threads", keywords: ["chat", "conversations"], icon: Chats },
      { id: "skills", title: "Skills", href: "/skills", keywords: ["prompts", "instructions"], icon: Scroll },
      { id: "tasks", title: "Tasks", href: "/tasks", keywords: ["runs", "executions", "jobs"], icon: ListChecks },
      { id: "schedules", title: "Schedules", href: "/schedules", keywords: ["cron", "recurring", "jobs"], icon: Clock },
      { id: "credentials", title: "Credentials", href: "/credentials", keywords: ["secrets", "api keys"], icon: Key },
      { id: "connectors", title: "Connectors", href: "/connectors", keywords: ["apps", "mcp", "catalog"], icon: Plugs },
    ],
  },
  {
    heading: "Quick actions",
    items: [
      { id: "create-sandbox", title: "Create sandbox", href: "/sandboxes/new", keywords: ["new", "sandbox", "pod"], icon: Plus },
      { id: "create-agent", title: "Create agent", href: "/agents/new", keywords: ["new", "agent", "model"], icon: Plus },
      { id: "submit-task", title: "Submit task", href: "/tasks/new", keywords: ["new", "task", "run", "prompt"], icon: Plus },
      { id: "create-schedule", title: "Create schedule", href: "/schedules/new", keywords: ["new", "schedule", "cron"], icon: Plus },
    ],
  },
  {
    heading: "Namespace & account",
    items: [
      { id: "namespace-settings", title: "Namespace settings", href: "/namespace/settings", keywords: ["members", "roles", "workspace"], icon: Gear },
      { id: "audit-log", title: "Audit log", href: "/namespace/audit-log", keywords: ["events", "history", "security"], icon: Scroll },
      { id: "account-settings", title: "Account settings", href: "/account/settings", keywords: ["profile", "user"], icon: UserCircle },
      { id: "tokens", title: "Tokens & sessions", href: "/tokens", keywords: ["pat", "api token", "auth"], icon: Key },
    ],
  },
];

export function ConsoleCommandMenu() {
  const router = useRouter();
  const [open, setOpen] = useState(false);

  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setOpen((prev) => !prev);
      }
    }
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  function navigate(href: string) {
    setOpen(false);
    router.push(href);
  }

  return (
    <>
      <Button
        type="button"
        variant="outline"
        size="icon"
        className="sm:hidden"
        onClick={() => setOpen(true)}
        aria-label="Open command search"
      >
        <MagnifyingGlass aria-hidden="true" />
      </Button>
      <Button
        type="button"
        variant="outline"
        className="hidden min-w-32 justify-start gap-1.5 pr-(--kbd-inset) pl-2 sm:inline-flex"
        onClick={() => setOpen(true)}
        aria-label="Open command search"
      >
        <MagnifyingGlass aria-hidden="true" />
        <span>Search</span>
        <Kbd className="ml-auto h-[calc(var(--control-height)-2*var(--kbd-inset)-2px)] min-w-0 rounded-[max(0px,calc(var(--radius)*0.8-var(--kbd-inset)))] px-1 text-(length:--kbd-size) leading-none">⌘K</Kbd>
      </Button>

      <CommandDialog
        open={open}
        onOpenChange={setOpen}
        title="Command search"
        description="Jump to a console page or quick action."
      >
        <Command>
          <CommandInput placeholder="Jump to page or action…" />
          <CommandList>
            <CommandEmpty>No matching pages or actions.</CommandEmpty>
            {COMMAND_SECTIONS.map((section) => (
              <CommandGroup key={section.heading} heading={section.heading}>
                {section.items.map((item) => (
                  <CommandItem
                    key={item.id}
                    value={item.id}
                    keywords={[item.title, ...item.keywords]}
                    onSelect={() => navigate(item.href)}
                  >
                    <item.icon weight="regular" aria-hidden="true" />
                    <span className="truncate">{item.title}</span>
                    <span data-slot="command-shortcut" className="ml-auto hidden truncate font-mono text-(length:--hint-size) leading-4 text-muted-foreground sm:inline">{item.href}</span>
                  </CommandItem>
                ))}
              </CommandGroup>
            ))}
          </CommandList>
        </Command>
      </CommandDialog>
    </>
  );
}
