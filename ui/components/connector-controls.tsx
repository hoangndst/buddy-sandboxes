"use client";

import { StatusBadge } from "@/components/status-badge";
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

export function OAuthStatusBadge({ status }: { status?: string }) {
  if (status === "expired") return <StatusBadge status="pending" label="Expired" />;
  return <StatusBadge status={status || "unknown"} />;
}
