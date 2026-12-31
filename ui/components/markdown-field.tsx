"use client";

import { useState, type ReactNode } from "react";
import { ByteCounter } from "@/components/byte-counter";
import { MarkdownContent } from "@/components/markdown-content";
import { Card, CardContent } from "@/components/ui/card";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { formatCount } from "@/lib/agent-context";
import { utf8Bytes } from "@/lib/bytes";
import { cn } from "@/lib/utils";

export function MarkdownField({
  id, label, value, onChange, rows, required, placeholder, description, error, maxBytes, savedValue, action, disabled, formatPreview, editorClassName, previewClassName,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  rows: number;
  required?: boolean;
  placeholder?: string;
  description?: ReactNode;
  error?: string;
  // UTF-8 limit for the trimmed value.
  maxBytes?: number;
  // An unchanged saved value may exceed the limit, because it is not sent again.
  savedValue?: string;
  action?: ReactNode;
  disabled?: boolean;
  formatPreview?: (value: string) => string;
  editorClassName?: string;
  previewClassName?: string;
}) {
  const [mode, setMode] = useState("edit");
  const bytes = maxBytes ? utf8Bytes(value.trim()) : 0;
  const over = Boolean(maxBytes && bytes > maxBytes) && value.trim() !== savedValue?.trim();
  const problem = error || (over && maxBytes ? `Remove ${formatCount(bytes - maxBytes)} bytes to save.` : "");
  const describedBy = [description && `${id}-description`, maxBytes && `${id}-bytes`, problem && `${id}-error`].filter(Boolean).join(" ") || undefined;

  return (
    <Field className="min-w-0" data-invalid={Boolean(problem) || undefined}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <div className="flex flex-wrap items-center gap-2">
          {mode === "edit" && action}
          <ToggleGroup
            aria-label={label + " view"}
            variant="outline"
            spacing={0}
            value={[mode]}
            onValueChange={([next]) => { if (next) setMode(next); }}
          >
            <ToggleGroupItem value="edit">Edit</ToggleGroupItem>
            <ToggleGroupItem value="preview">Preview</ToggleGroupItem>
          </ToggleGroup>
        </div>
      </div>
      {description && <FieldDescription id={`${id}-description`} className="-mt-1 wrap-anywhere">{description}</FieldDescription>}
      <div hidden={mode !== "edit"}>
        <Textarea
          id={id}
          value={value}
          onChange={(event) => onChange(event.target.value)}
          rows={rows}
          required={required && mode === "edit"}
          placeholder={placeholder}
          disabled={disabled}
          aria-invalid={Boolean(problem) || undefined}
          aria-describedby={describedBy}
          className={cn("field-sizing-fixed resize-y font-sans text-base leading-6 md:text-sm", placeholder && "placeholder:text-muted-foreground/70", editorClassName)}
        />
      </div>
      {mode === "preview" && (
        <Card size="sm" className={cn("min-w-0 sm:max-h-96 sm:overflow-y-auto", previewClassName)}>
          <CardContent><MarkdownContent content={formatPreview && value.trim() ? formatPreview(value) : value} /></CardContent>
        </Card>
      )}
      {(maxBytes || problem) && (
        <div className="-mt-1 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
          {problem && <FieldError id={`${id}-error`} className="w-auto">{problem}</FieldError>}
          {maxBytes && <ByteCounter id={`${id}-bytes`} bytes={bytes} max={maxBytes} className="ml-auto" />}
        </div>
      )}
    </Field>
  );
}
