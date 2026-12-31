"use client";

import Link from "next/link";
import { usePathname, useSearchParams } from "next/navigation";
import { Fragment } from "react";
import { adminResourceTabs, adminSettingsTabs, readQueryValue } from "@/lib/query-state";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";

const labels: Record<string, string> = {
  admin: "Administration",
  namespace: "Namespace",
  settings: "Settings",
  platform: "Platform",
  resources: "Platform resources",
  runtimes: "Runtimes",
  "audit-log": "Audit log",
  threads: "Threads",
  agents: "Agents",
  skills: "Skills",
  credentials: "Credentials",
  connectors: "Connectors",
  edit: "Edit",
  executions: "Executions",
  new: "Create",
  overview: "Overview",
  sandboxes: "Sandboxes",
  sessions: "Sessions",
  tasks: "Tasks",
  schedules: "Schedules",
  quotas: "Tenant quotas",
  instructions: "Instructions",
  terminal: "Terminal",
  tokens: "Tokens & sessions",
  users: "Users",
};

const linkableRoutes = new Set(["/skills", "/threads", "/agents", "/credentials", "/connectors", "/sandboxes", "/tasks", "/schedules", "/tokens", "/admin/resources", "/admin/settings"]);

export function RouteBreadcrumb() {
  const pathname = usePathname();
  const tab = useSearchParams().get("tab");
  const segments = pathname.split("/").filter(Boolean);
  if (!segments.length) segments.push("overview");
  if (pathname === "/admin/resources") {
    segments.push(readQueryValue(tab, adminResourceTabs, "sandboxes"));
  }
  if (pathname === "/admin/settings") {
    segments.push(readQueryValue(tab, adminSettingsTabs, "platform"));
  }
  if (pathname === "/schedules/new") {
    segments[segments.length - 1] = "Create schedule";
  }

  return (
    <Breadcrumb>
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        {segments.map((segment, index) => {
          const href = `/${segments.slice(0, index + 1).join("/")}`;
          const label = (segment === "new" && segments[0] === "sandboxes" ? "Create sandbox" : segment === "new" && segments[0] === "tasks" ? "Submit task" : labels[segment]) ?? decodeURIComponent(segment).replace(/[-_]+/g, " ").replace(/\b\w/g, (letter) => letter.toUpperCase());
          const current = index === segments.length - 1;
          const linkable = linkableRoutes.has(href);

          return (
            <Fragment key={href}>
              {index > 0 && <BreadcrumbSeparator className={index === 1 && segments.length > 2 ? "hidden sm:block" : undefined} />}
              <BreadcrumbItem className={index === 0 && segments.length > 2 ? "hidden sm:inline-flex" : undefined}>
                {current ? (
                  <BreadcrumbPage>{label}</BreadcrumbPage>
                ) : linkable ? (
                  <BreadcrumbLink render={<Link href={href} />}>{label}</BreadcrumbLink>
                ) : (
                  label
                )}
              </BreadcrumbItem>
            </Fragment>
          );
        })}
      </BreadcrumbList>
    </Breadcrumb>
  );
}
