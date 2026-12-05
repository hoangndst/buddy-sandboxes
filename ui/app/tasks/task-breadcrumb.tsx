"use client";

import Link from "next/link";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";

export function TaskBreadcrumb({ workspaceName }: { workspaceName: string }) {
  return <Breadcrumb><BreadcrumbList><BreadcrumbItem><BreadcrumbLink render={<Link href="/tasks"/>}>Tasks</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/><BreadcrumbItem><BreadcrumbPage>{workspaceName}</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>;
}
