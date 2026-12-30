import Link from "next/link";
import { Buddy } from "@/components/buddy";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader } from "@/components/ui/card";

export default function ConsoleNotFound() {
  return (
    <main className="fixed inset-0 z-[100] flex min-h-svh items-center justify-center overflow-y-auto bg-background p-4 sm:p-6">
      <Card className="w-full max-w-xl">
        <CardHeader className="justify-items-center gap-4 text-center">
          <Buddy mood="lost" follow className="h-32" />
          <h1 className="font-heading text-page-title">Page not found</h1>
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
