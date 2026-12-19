"use client";
import type { ComponentProps } from "react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
export function Suggestion({
  className,
  ...props
}: ComponentProps<typeof Button>) {
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      className={cn("w-fit", className)}
      {...props}
    />
  );
}
export function Suggestions({ className, ...props }: ComponentProps<"div">) {
  return (
    <div
      role="group"
      aria-label="Suggestions"
      className={cn("flex flex-wrap gap-2", className)}
      {...props}
    />
  );
}
