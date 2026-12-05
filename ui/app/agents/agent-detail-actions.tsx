"use client";

import Link from "next/link";
import { Button } from "@/components/ui/button";

export function AgentDetailActions({ id }: { id: string }) {
  return <Button nativeButton={false} render={<Link href={`/agents/${encodeURIComponent(id)}/edit`}/>}>Edit agent</Button>;
}
