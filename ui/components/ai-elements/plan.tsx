import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
export function Plan({
  entries,
}: {
  entries: { content?: string; step?: string; status: string }[];
}) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardTitle>Plan</CardTitle>
      </CardHeader>
      <CardContent>
        <ol className="flex flex-col gap-2">
          {entries.map((step, i) => (
            <li key={i} className="flex items-start gap-2">
              <Badge
                variant={step.status === "completed" ? "secondary" : "outline"}
              >
                {step.status.replaceAll("_", " ")}
              </Badge>
              <span>{step.content ?? step.step}</span>
            </li>
          ))}
        </ol>
      </CardContent>
    </Card>
  );
}
