"use client";

import Link from "next/link";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";

export function AgentBreadcrumb({ name, id, leaf }: { name?: string; id?: string; leaf?: string }) {
  return <Breadcrumb><BreadcrumbList><BreadcrumbItem><BreadcrumbLink render={<Link href="/agents"/>}>Agents</BreadcrumbLink></BreadcrumbItem>{name && <><BreadcrumbSeparator/><BreadcrumbItem>{leaf ? <BreadcrumbLink render={<Link href={`/agents/${encodeURIComponent(id ?? name)}`}/>}>{name}</BreadcrumbLink> : <BreadcrumbPage>{name}</BreadcrumbPage>}</BreadcrumbItem></>}{leaf && <><BreadcrumbSeparator/><BreadcrumbItem><BreadcrumbPage>{leaf}</BreadcrumbPage></BreadcrumbItem></>}</BreadcrumbList></Breadcrumb>;
}
