"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { Fragment } from "react";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";

const labels: Record<string, string> = {
  admin: "Administration",
  resources: "Platform resources",
  runtimes: "Runtimes",
  "audit-log": "Audit log",
  agents: "Agents",
  credentials: "Credentials",
  edit: "Edit",
  executions: "Executions",
  new: "Create",
  overview: "Overview",
  sandboxes: "Sandboxes",
  sessions: "Sessions",
  tasks: "Tasks",
  terminal: "Terminal",
  tokens: "Tokens & sessions",
  users: "Users",
};

const linkableRoutes = new Set(["/agents", "/credentials", "/sandboxes", "/tasks", "/tokens"]);

export function RouteBreadcrumb() {
  const pathname = usePathname();
  const segments = pathname.split("/").filter(Boolean);
  if (!segments.length) segments.push("overview");

  return (
    <Breadcrumb>
      <BreadcrumbList>
        {segments.map((segment, index) => {
          const href = `/${segments.slice(0, index + 1).join("/")}`;
          const label = (segment === "new" && segments[0] === "sandboxes" ? "Create sandbox" : labels[segment]) ?? decodeURIComponent(segment).replace(/[-_]+/g, " ").replace(/\b\w/g, (letter) => letter.toUpperCase());
          const current = index === segments.length - 1;
          const linkable = linkableRoutes.has(href);

          return (
            <Fragment key={href}>
              {index > 0 && <BreadcrumbSeparator />}
              <BreadcrumbItem>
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
