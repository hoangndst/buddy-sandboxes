"use client";

import Link from "next/link";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";

export function SandboxBreadcrumb({ name, terminal = false, leaf = "Terminal", create = false }: { name?: string; terminal?: boolean; leaf?: string; create?: boolean }) {
  return (
    <Breadcrumb className="min-w-0">
      <BreadcrumbList className="flex-nowrap whitespace-nowrap">
        <BreadcrumbItem className="shrink-0">
          <BreadcrumbLink render={<Link href="/sandboxes"/>}>Sandboxes</BreadcrumbLink>
        </BreadcrumbItem>
        <BreadcrumbSeparator className="shrink-0"/>
        {create ? (
          <BreadcrumbItem className="min-w-0">
            <BreadcrumbPage className="truncate">Create sandbox</BreadcrumbPage>
          </BreadcrumbItem>
        ) : (
          <>
            <BreadcrumbItem className="min-w-0">
              {terminal ? (
                <BreadcrumbLink className="truncate" render={<Link href={`/sandboxes/${encodeURIComponent(name!)}`}/>}>{name}</BreadcrumbLink>
              ) : (
                <BreadcrumbPage className="truncate">{name}</BreadcrumbPage>
              )}
            </BreadcrumbItem>
            {terminal && (
              <>
                <BreadcrumbSeparator className="shrink-0"/>
                <BreadcrumbItem className="shrink-0">
                  <BreadcrumbPage>{leaf}</BreadcrumbPage>
                </BreadcrumbItem>
              </>
            )}
          </>
        )}
      </BreadcrumbList>
    </Breadcrumb>
  );
}
