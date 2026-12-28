"use client";

import { StatusBadge } from "@/components/status-badge";
import { statusPresentation } from "@/lib/status";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { cn } from "@/lib/utils";

export type Option = { value: string; label: string };

export function OptionSelect({
  id,
  label,
  value,
  options,
  onChange,
  placeholder = "Choose",
  disabled,
  className,
}: {
  id?: string;
  label?: string;
  value: string;
  options: Option[];
  onChange: (value: string) => void;
  placeholder?: string;
  disabled?: boolean;
  className?: string;
}) {
  return (
    <Select
      items={Object.fromEntries(options.map((option) => [option.value, option.label]))}
      value={value || null}
      disabled={disabled}
      onValueChange={(next) => { if (typeof next === "string" && next) onChange(next); }}
    >
      <SelectTrigger id={id} aria-label={label} className={cn("w-full min-w-0", className)}>
        <SelectValue placeholder={placeholder} className="min-w-0 truncate" />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          {options.map((option) => <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>)}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}

export function OAuthStatusBadge({ status, prefix }: { status?: string; prefix?: boolean }) {
  const shown = status === "expired" ? "pending" : status || "unknown";
  const label = status === "expired" ? "Expired" : statusPresentation(shown).label;
  return <StatusBadge status={shown} label={prefix ? `OAuth ${label.toLowerCase()}` : label} />;
}
