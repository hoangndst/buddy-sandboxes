import { formatCount } from "@/lib/agent-context";
import { cn } from "@/lib/utils";

export function ByteCounter({ id, bytes, max, className }: { id?: string; bytes: number; max: number; className?: string }) {
  const over = bytes > max;
  return (
    <span id={id} className={cn("shrink-0 font-mono text-xs tabular-nums", over ? "text-destructive" : bytes > max * 0.9 ? "text-warning-foreground" : "text-muted-foreground", className)}>
      {formatCount(bytes)} / {formatCount(max)} bytes
      {over && <span className="sr-only">, over the limit</span>}
    </span>
  );
}
