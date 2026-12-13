"use client";

import { useState } from "react";
import { MarkdownContent } from "@/components/markdown-content";
import { Card, CardContent } from "@/components/ui/card";
import { Field, FieldLabel } from "@/components/ui/field";
import { Textarea } from "@/components/ui/textarea";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";

export function MarkdownField({
  id, label, value, onChange, rows, required,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  rows: number;
  required?: boolean;
}) {
  const [mode, setMode] = useState("edit");

  return (
    <Field className="min-w-0">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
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
      <div hidden={mode !== "edit"}>
        <Textarea
          id={id}
          value={value}
          onChange={(event) => onChange(event.target.value)}
          rows={rows}
          required={required && mode === "edit"}
          className="field-sizing-fixed resize-y font-sans text-base leading-6 md:text-sm"
        />
      </div>
      {mode === "preview" && (
        <Card size="sm" className="min-w-0 sm:max-h-96 sm:overflow-y-auto">
          <CardContent><MarkdownContent content={value} /></CardContent>
        </Card>
      )}
    </Field>
  );
}
