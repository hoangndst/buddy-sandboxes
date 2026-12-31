import { Badge } from "@/components/ui/badge";
import { FieldLegend } from "@/components/ui/field";

export function SectionLegend({ step, title }: { step: number; title: string }) {
  return (
    <FieldLegend className="flex items-center gap-2">
      <Badge variant="secondary" className="font-mono tabular-nums text-primary">{step}</Badge>
      {title}
    </FieldLegend>
  );
}
