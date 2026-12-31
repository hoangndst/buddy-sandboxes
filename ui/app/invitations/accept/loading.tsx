import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

export default function Loading() {
  return (
    <main className="mx-auto grid min-h-svh w-full max-w-md content-center px-4 py-10">
      <Card role="status" aria-label="Verifying invitation">
        <CardContent className="grid gap-4">
          <Skeleton className="h-6 w-2/3" />
          <Skeleton className="h-4 w-full" />
          <Skeleton className="h-4 w-1/2" />
          <Skeleton className="h-(--control-height) w-full" />
        </CardContent>
      </Card>
    </main>
  );
}
