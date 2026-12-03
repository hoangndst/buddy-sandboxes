"use client";

import Link from "next/link";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";

export function SandboxBreadcrumb({ name, terminal = false, leaf = "Terminal", create = false }: { name?: string; terminal?: boolean; leaf?: string; create?: boolean }) {
  return <Breadcrumb><BreadcrumbList><BreadcrumbItem><BreadcrumbLink render={<Link href="/sandboxes"/>}>Sandboxes</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator/>{create ? <BreadcrumbItem><BreadcrumbPage>Create sandbox</BreadcrumbPage></BreadcrumbItem> : <><BreadcrumbItem>{terminal ? <BreadcrumbLink render={<Link href={`/sandboxes/${encodeURIComponent(name!)}`}/>}>{name}</BreadcrumbLink> : <BreadcrumbPage>{name}</BreadcrumbPage>}</BreadcrumbItem>{terminal && <><BreadcrumbSeparator/><BreadcrumbItem><BreadcrumbPage>{leaf}</BreadcrumbPage></BreadcrumbItem></>}</>}</BreadcrumbList></Breadcrumb>;
}
