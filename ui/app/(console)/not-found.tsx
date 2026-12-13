import Image from "next/image";
import Link from "next/link";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader } from "@/components/ui/card";

export default function ConsoleNotFound() {
  return (
    <main className="fixed inset-0 z-[100] flex min-h-svh items-center justify-center overflow-y-auto bg-background p-4 sm:p-6">
      <Card className="w-full max-w-xl">
        <CardHeader className="justify-items-center gap-4 text-center">
          <Image src="/buddy.svg" alt="Buddy mascot" width={128} height={128} priority />
          <Badge variant="outline">404</Badge>
          <h1 className="font-heading text-2xl font-medium tracking-tight">Buddy couldn’t find this page</h1>
          <CardDescription className="max-w-sm">This page may have moved, or the link may be out of date.</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-wrap justify-center gap-2">
          <Button nativeButton={false} render={<Link href="/" />}>Back to overview</Button>
          <Button variant="outline" nativeButton={false} render={<Link href="/sandboxes" />}>View sandboxes</Button>
        </CardContent>
      </Card>
    </main>
  );
}
